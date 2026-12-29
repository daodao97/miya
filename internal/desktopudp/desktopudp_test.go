package desktopudp

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCauchyRSFEC25PercentRandomAndBurstErasures(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 99))
	for _, tc := range []struct {
		k, m int
	}{
		{1, 2},
		{4, 2},
		{16, 6},  // 27% parity
		{32, 12}, // 27% parity
		{64, 22}, // 25.5% parity
	} {
		orig := make([][]byte, tc.k)
		shards := make([][]byte, tc.k+tc.m)
		for i := range tc.k {
			buf := make([]byte, MaxShardPayload)
			for j := range buf {
				buf[j] = byte(rng.UintN(256))
			}
			orig[i] = append([]byte(nil), buf...)
			shards[i] = buf
		}
		for r := range tc.m {
			shards[tc.k+r] = make([]byte, MaxShardPayload)
		}
		if err := EncodeFEC(shards[:tc.k], shards[tc.k:]); err != nil {
			t.Fatalf("EncodeFEC(%d,%d): %v", tc.k, tc.m, err)
		}

		// Erase exactly m shards (mixing contiguous bursts and random drops).
		perm := rng.Perm(tc.k + tc.m)
		for idx := range tc.m {
			shards[perm[idx]] = nil
		}
		if err := ReconstructFEC(shards, tc.k, tc.m, MaxShardPayload); err != nil {
			t.Fatalf("ReconstructFEC(%d,%d) failed with %d erasures: %v", tc.k, tc.m, tc.m, err)
		}
		for i := range tc.k {
			if !bytes.Equal(shards[i], orig[i]) {
				t.Fatalf("ReconstructFEC(%d,%d) data shard %d mismatch", tc.k, tc.m, i)
			}
		}
	}
}

func Test5GSawtoothJitterResistanceVsRealCongestion(t *testing.T) {
	cc := NewCongestionController(6_000_000, MinBitrate, MaxBitrate)
	nowUs := uint64(1_000_000)

	// 1. Simulate 5G HARQ sawtooth jitter (+65ms, -60ms alternating) + 20% pre-FEC
	// shard loss that is 100% recovered by FEC (DroppedFrames == 0).
	sawtoothGrads := []int32{65_000, -60_000, 58_000, -55_000, 62_000, -60_000}
	for i, grad := range sawtoothGrads {
		nowUs += 250_000
		cc.Observe(Feedback{
			EchoSendMicros:      nowUs - 42_000,
			HoldMicros:          2_000,
			RecvShards:          80,
			ExpectedShards:      100, // 20% pre-FEC wireless loss
			RecoveredFrames:     15,
			DroppedFrames:       0, // RS-FEC recovered 100% of frames!
			DelayGradientMicros: grad,
			DecodeAvgMicros:     6_000,
		}, nowUs, 60)
		if cc.TargetBitrate() != 6_000_000 {
			t.Fatalf("step %d: 5G sawtooth jitter falsely slashed bitrate to %d", i, cc.TargetBitrate())
		}
	}
	if cc.PreFECLoss() < 0.15 {
		t.Fatalf("expected tracked pre-FEC loss >= 0.15 for adaptive parity, got %.2f", cc.PreFECLoss())
	}

	// 2. Simulate real router queue buildup (+160ms sustained trendline) -> must step down!
	for range 4 {
		nowUs += 250_000
		cc.Observe(Feedback{
			EchoSendMicros:      nowUs - 180_000,
			RecvShards:          95,
			ExpectedShards:      100,
			RecoveredFrames:     15,
			DroppedFrames:       0,
			DelayGradientMicros: 160_000,
			DecodeAvgMicros:     6_000,
		}, nowUs, 60)
	}
	reduced := cc.TargetBitrate()
	if reduced >= 6_000_000 {
		t.Fatalf("sustained queue buildup did not reduce bitrate: got %d", reduced)
	}

	// 3. Clean intervals must wait for upward hysteresis (6 intervals) before increasing.
	for step := 1; step <= 8; step++ {
		nowUs += 250_000
		cc.Observe(Feedback{
			EchoSendMicros:      nowUs - 35_000,
			RecvShards:          100,
			ExpectedShards:      100,
			RecoveredFrames:     15,
			DroppedFrames:       0,
			DelayGradientMicros: 0,
			DecodeAvgMicros:     5_000,
		}, nowUs, 60)
		if step < 5 && cc.TargetBitrate() > reduced {
			t.Fatalf("probed upward too aggressively at step %d without hysteresis", step)
		}
	}
	if cc.TargetBitrate() <= reduced {
		t.Fatalf("clean link did not recover bitrate after hysteresis: %d <= %d", cc.TargetBitrate(), reduced)
	}
}

// lossyDatagramConn simulates an unreliable, out-of-order cellular UDP link
// preserving message boundaries with configurable packet loss and jitter.
type lossyDatagramConn struct {
	inbox        chan []byte
	peerInbox    chan []byte
	lossPermille atomic.Int32 // 250 = 25% packet loss
	rngMu        sync.Mutex
	rng          *rand.Rand
	readDeadNs   atomic.Int64
	closed       chan struct{}
	once         sync.Once
}

func newLossyDatagramPair(lossPercent int, seed uint64) (*lossyDatagramConn, *lossyDatagramConn) {
	qA := make(chan []byte, 2048)
	qB := make(chan []byte, 2048)
	a := &lossyDatagramConn{
		inbox: qA, peerInbox: qB,
		rng:    rand.New(rand.NewPCG(seed, seed^0xabcdef)),
		closed: make(chan struct{}),
	}
	b := &lossyDatagramConn{
		inbox: qB, peerInbox: qA,
		rng:    rand.New(rand.NewPCG(seed+1, seed^0x123456)),
		closed: make(chan struct{}),
	}
	a.lossPermille.Store(int32(lossPercent * 10))
	b.lossPermille.Store(int32(lossPercent * 10))
	return a, b
}

func (c *lossyDatagramConn) Write(p []byte) (int, error) {
	select {
	case <-c.closed:
		return 0, net.ErrClosed
	default:
	}
	// Never drop initial bind handshake in deterministic test setup if loss==0,
	// otherwise apply configured random packet loss + 20% out-of-order delay!
	loss := int(c.lossPermille.Load())
	c.rngMu.Lock()
	roll := c.rng.IntN(1000)
	reorder := c.rng.IntN(100) < 20
	jitterMs := c.rng.IntN(6) + 1
	c.rngMu.Unlock()

	if roll < loss {
		return len(p), nil // Simulated cellular packet drop!
	}
	msg := append([]byte(nil), p...)
	deliver := func() {
		select {
		case c.peerInbox <- msg:
		default:
		}
	}
	if reorder {
		time.AfterFunc(time.Duration(jitterMs)*time.Millisecond, deliver)
	} else {
		deliver()
	}
	return len(p), nil
}

func (c *lossyDatagramConn) Read(p []byte) (int, error) {
	var timeoutCh <-chan time.Time
	var timer *time.Timer
	if dl := c.readDeadNs.Load(); dl > 0 {
		rem := time.Until(time.Unix(0, dl))
		if rem <= 0 {
			return 0, os.ErrDeadlineExceeded
		}
		timer = time.NewTimer(rem)
		timeoutCh = timer.C
	}
	select {
	case <-c.closed:
		if timer != nil {
			timer.Stop()
		}
		return 0, net.ErrClosed
	case <-timeoutCh:
		return 0, os.ErrDeadlineExceeded
	case msg := <-c.inbox:
		if timer != nil {
			timer.Stop()
		}
		return copy(p, msg), nil
	}
}

func (c *lossyDatagramConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}
func (c *lossyDatagramConn) LocalAddr() net.Addr              { return &net.UDPAddr{} }
func (c *lossyDatagramConn) RemoteAddr() net.Addr             { return &net.UDPAddr{} }
func (c *lossyDatagramConn) SetDeadline(t time.Time) error    { return c.SetReadDeadline(t) }
func (c *lossyDatagramConn) SetWriteDeadline(time.Time) error { return nil }
func (c *lossyDatagramConn) SetReadDeadline(t time.Time) error {
	if t.IsZero() {
		c.readDeadNs.Store(0)
	} else {
		c.readDeadNs.Store(t.UnixNano())
	}
	return nil
}

func TestEndToEnd25PercentLossVideoNACKScrollAndOrderedInput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	hub := NewHub()
	tokenHex, waitHostConn, cleanupToken, err := hub.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupToken()

	// Start with 25% bidirectional packet loss + 20% out-of-order jitter!
	clientConn, serverSide := newLossyDatagramPair(25, 20261218)
	go hub.Accept(serverSide)

	var (
		inputMu        sync.Mutex
		reliableGot    []string
		scrollTotalX   int
		scrollTotalY   int
		latestMoveJSON string
	)
	reliableDone := make(chan struct{}, 1)
	scrollDone := make(chan struct{}, 1)

	hostReady := make(chan *HostSession, 1)
	hostErrCh := make(chan error, 1)
	go func() {
		hc, werr := waitHostConn(ctx)
		if werr != nil {
			hostErrCh <- werr
			return
		}
		hostReady <- NewHostSession(ctx, hc, 6_000_000, HostHandlers{
			OnMoveInput: func(raw []byte) {
				inputMu.Lock()
				latestMoveJSON = string(raw)
				inputMu.Unlock()
			},
			OnScroll: func(dx, dy int, _, _ float64, _ uint32, _ string) {
				inputMu.Lock()
				scrollTotalX += dx
				scrollTotalY += dy
				done := scrollTotalY == 750 && scrollTotalX == -120
				inputMu.Unlock()
				if done {
					select {
					case scrollDone <- struct{}{}:
					default:
					}
				}
			},
			OnReliableInput: func(raw []byte) {
				inputMu.Lock()
				reliableGot = append(reliableGot, string(raw))
				done := len(reliableGot) == 6
				inputMu.Unlock()
				if done {
					select {
					case reliableDone <- struct{}{}:
					default:
					}
				}
			},
		})
	}()

	viewer, err := ConnectViewer(ctx, clientConn, tokenHex, nil)
	if err != nil {
		t.Fatalf("ConnectViewer under 25%% loss: %v", err)
	}
	defer viewer.Close()

	var host *HostSession
	select {
	case werr := <-hostErrCh:
		t.Fatalf("waitHostConn: %v", werr)
	case host = <-hostReady:
	case <-ctx.Done():
		t.Fatal("timed out waiting for HostSession")
	}
	defer host.Close()

	// Prime host FEC parity estimator to ~25% loss as real 250ms feedback does.
	host.handleFeedback(Feedback{RecvShards: 75, ExpectedShards: 100, RecoveredFrames: 10})

	// 1. Send 8 frames (including multi-block 160 KB keyframes and 35 KB P-frames)
	// over the 25% lossy + out-of-order link; verify frames reconstruct intact!
	const sentFrames = 8
	expectedFrames := make([][]byte, sentFrames)
	for i := range sentFrames {
		size := 35_000
		if i == 0 || i == 4 {
			size = 160_000 // Multi-block keyframe (~148 data shards across 3 blocks)
		}
		payload := bytes.Repeat([]byte{byte(i + 1), 0x5a, byte(i * 17)}, size/3+1)[:size]
		expectedFrames[i] = payload
		if err := host.SendFrame(ctx, payload, i == 0 || i == 4, i == 0); err != nil {
			t.Fatalf("SendFrame %d: %v", i, err)
		}
		time.Sleep(12 * time.Millisecond)
	}

	recovered := 0
	frameDeadline, stopFrame := context.WithTimeout(ctx, 3*time.Second)
	defer stopFrame()
	for recovered < sentFrames {
		got, rerr := viewer.ReceiveFrame(frameDeadline)
		if rerr != nil {
			break
		}
		for _, want := range expectedFrames {
			if bytes.Equal(got, want) {
				recovered++
				break
			}
		}
	}
	// With adaptive Cauchy RS-FEC (~42% parity) + fast NACK (need+1) under 25%
	// packet loss, virtually all frames must arrive bit-exact!
	if recovered < sentFrames-1 {
		t.Fatalf("recovered only %d/%d frames under 25%% bidirectional loss", recovered, sentFrames)
	}

	// 2. Test cumulative 2D scroll across 25% loss: send 15 swipe increments
	// summing to (dx=-120, dy=+750); ViewerSession's automatic spaced tail-echoes
	// deliver exact cumulative displacement without manual nudges!
	for range 15 {
		if err := viewer.SendScroll(-8, 50, 0.5, 0.5, 1, "disp-1"); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-scrollDone:
	case <-time.After(1500 * time.Millisecond):
		inputMu.Lock()
		gx, gy := scrollTotalX, scrollTotalY
		inputMu.Unlock()
		t.Fatalf("cumulative scroll did not converge to (-120, 750) under 25%% loss: got (%d, %d)", gx, gy)
	}

	// 3. Test reliable ordered clicks/drags/keys under 25% bidirectional loss:
	// all 6 events MUST arrive in exact order 0..5 with zero duplicates or gaps!
	wantReliable := make([]string, 6)
	for i := range 6 {
		msg := fmt.Sprintf(`{"kind":"key","seq":%d}`, i)
		wantReliable[i] = msg
		if err := viewer.SendReliable([]byte(msg)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-reliableDone:
	case <-ctx.Done():
		inputMu.Lock()
		t.Fatalf("reliable inputs incomplete under 25%% loss: got %v, want %v", reliableGot, wantReliable)
		inputMu.Unlock()
	}
	inputMu.Lock()
	for i := range wantReliable {
		if reliableGot[i] != wantReliable[i] {
			t.Fatalf("reliable order mismatch at %d: got %v, want %v", i, reliableGot, wantReliable)
		}
	}
	inputMu.Unlock()

	// 4. Test superseding move input.
	for i := 1; i <= 5; i++ {
		_ = viewer.SendMove([]byte(fmt.Sprintf(`{"x":0.%d}`, i)))
	}
	time.Sleep(30 * time.Millisecond)
	inputMu.Lock()
	gotMove := latestMoveJSON
	inputMu.Unlock()
	if gotMove == "" {
		t.Fatal("no superseding move delivered")
	}
}

func TestZeroLossEarlyFECCompletionReportsZeroLossAndPreservesBitrate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	hub := NewHub()
	tokenHex, waitHost, cleanup, err := hub.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	cSide, sSide := newLossyDatagramPair(0, 12345)
	go hub.Accept(sSide)

	hostCh := make(chan *HostSession, 1)
	go func() {
		hc, werr := waitHost(ctx)
		if werr == nil {
			hostCh <- NewHostSession(ctx, hc, 6_000_000, HostHandlers{})
		}
	}()

	viewer, err := ConnectViewer(ctx, cSide, tokenHex, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	host := <-hostCh
	defer host.Close()

	payload := bytes.Repeat([]byte("LAN-FRAME-"), 2000) // 20 KB -> ~19 data shards + 3 parity shards
	for i := range 25 {
		if err := host.SendFrame(ctx, payload, i == 0, false); err != nil {
			t.Fatal(err)
		}
		if _, err := viewer.ReceiveFrame(ctx); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Millisecond)
	}

	if got := host.TargetBitrate(); got < 5_500_000 {
		t.Fatalf("0%% loss link collapsed bitrate due to uncounted trailing parity shards: got %d bps", got)
	}
}

func TestHandleScrollInputClampsExtremeAndOverflowDeltas(t *testing.T) {
	cSide, sSide := newLossyDatagramPair(0, 4242)
	defer cSide.Close()
	var (
		mu       sync.Mutex
		calls    int
		sumX     int
		sumY     int
		doneCh   = make(chan struct{}, 2)
		expected = 10
	)
	host := NewHostSession(context.Background(), sSide, 6_000_000, HostHandlers{
		OnScroll: func(dx, dy int, _, _ float64, _ uint32, _ string) {
			mu.Lock()
			calls++
			sumX += dx
			sumY += dy
			c := calls
			mu.Unlock()
			if c == expected {
				doneCh <- struct{}{}
			}
		},
	})
	defer host.Close()

	// Packet 1: extreme initial baseline jump (MaxInt64 / MinInt64) must clamp to ±10000 in <=10 steps.
	if _, err := cSide.Write(encodeScrollPacket(ScrollEvent{Seq: 1, TotalX: math.MaxInt64, TotalY: math.MinInt64})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-doneCh:
	case <-time.After(time.Second):
		t.Fatal("handleScrollInput wedged or did not deliver clamped steps")
	}
	mu.Lock()
	if calls != 10 || sumX != 10000 || sumY != -10000 {
		t.Fatalf("packet 1: calls=%d sum=(%d,%d), want 10 (10000,-10000)", calls, sumX, sumY)
	}
	expected = 20
	mu.Unlock()

	// Packet 2: opposite extreme (MinInt64 - MaxInt64 would overflow signed int64) must clamp cleanly.
	if _, err := cSide.Write(encodeScrollPacket(ScrollEvent{Seq: 2, TotalX: math.MinInt64, TotalY: math.MaxInt64})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-doneCh:
	case <-time.After(time.Second):
		t.Fatal("handleScrollInput wedged on overflow delta")
	}
	mu.Lock()
	if calls != 20 || sumX != 0 || sumY != 0 {
		t.Fatalf("packet 2: calls=%d sum=(%d,%d), want 20 (0,0)", calls, sumX, sumY)
	}
	mu.Unlock()
}

func TestVideoShardHeaderAndSessionMemoryBounds(t *testing.T) {
	makePkt := func(hdr videoShardHeader) []byte {
		pkt := make([]byte, videoHeaderSize+int(hdr.shardLen))
		encodeVideoShardHeader(pkt[:videoHeaderSize], hdr)
		return pkt
	}
	// Reject blockCount > ceil(totalLen/MaxShardPayload).
	if _, _, err := decodeVideoShardHeader(makePkt(videoShardHeader{
		frameID: 1, totalLen: 100, blockIdx: 0, blockCount: 2, dataShards: 1, parityShards: 2, shardIdx: 0, shardLen: 100,
	})); err == nil {
		t.Fatal("accepted blockCount exceeding ceil(totalLen/MaxShardPayload)")
	}
	// Reject blockCount > MaxFrameBlocks (32) even for MaxFrameBytes.
	if _, _, err := decodeVideoShardHeader(makePkt(videoShardHeader{
		frameID: 1, totalLen: MaxFrameBytes, blockIdx: 0, blockCount: 33, dataShards: 64, parityShards: 32, shardIdx: 0, shardLen: MaxShardPayload,
	})); err == nil {
		t.Fatal("accepted blockCount > MaxFrameBlocks")
	}

	// Verify ViewerSession caps per-frame and per-session buffered shard bytes.
	cSide, sSide := newLossyDatagramPair(0, 9999)
	defer cSide.Close()
	defer sSide.Close()
	v := &ViewerSession{
		conn:        cSide,
		frames:      make(map[uint32]*rxFrameState),
		srtt:        45 * time.Millisecond,
		readyFrames: make(chan []byte, MaxFrameQueue),
	}
	// Attempt to amplify a tiny 1-byte frame with 64 data + 32 parity max-sized shards.
	payload := make([]byte, MaxShardPayload)
	for sIdx := range 96 {
		hdr := videoShardHeader{
			frameID: 1, totalLen: 1, blockIdx: 0, blockCount: 1,
			dataShards: 64, parityShards: 32, shardIdx: uint8(sIdx), shardLen: MaxShardPayload, sendMicros: 100,
		}
		v.handleVideoShard(hdr, payload)
	}
	v.rxMu.Lock()
	fs := v.frames[1]
	gotFrameBytes := 0
	if fs != nil {
		gotFrameBytes = fs.bufferedBytes
	}
	gotTotalBytes := v.totalBufferedBytes
	v.rxMu.Unlock()
	if maxAllowed := maxBytesForFrame(1, 1); gotFrameBytes > maxAllowed || gotTotalBytes > maxSessionShardBytes {
		t.Fatalf("buffered bytes exceeded cap: frame=%d (max %d), total=%d (max %d)", gotFrameBytes, maxAllowed, gotTotalBytes, maxSessionShardBytes)
	}
}
