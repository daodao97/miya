package control

import (
	"bytes"
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"miya/internal/desktop"
	"miya/internal/desktopudp"
)

type testLossyPacketConn struct {
	inbox, peer  chan []byte
	lossPermille atomic.Int32
	readDeadline atomic.Int64
	rngMu        sync.Mutex
	rng          *rand.Rand
	closed       chan struct{}
	once         sync.Once
}

func newTestLossyPacketPair(lossPercent int, seed uint64) (*testLossyPacketConn, *testLossyPacketConn) {
	qA := make(chan []byte, 2048)
	qB := make(chan []byte, 2048)
	a := &testLossyPacketConn{
		inbox:  qA,
		peer:   qB,
		rng:    rand.New(rand.NewPCG(seed, seed^0x5151)),
		closed: make(chan struct{}),
	}
	b := &testLossyPacketConn{
		inbox:  qB,
		peer:   qA,
		rng:    rand.New(rand.NewPCG(seed+9, seed^0x9191)),
		closed: make(chan struct{}),
	}
	a.lossPermille.Store(int32(lossPercent * 10))
	b.lossPermille.Store(int32(lossPercent * 10))
	return a, b
}

func (c *testLossyPacketConn) Write(p []byte) (int, error) {
	select {
	case <-c.closed:
		return 0, net.ErrClosed
	default:
	}
	loss := int(c.lossPermille.Load())
	c.rngMu.Lock()
	drop := c.rng.IntN(1000) < loss
	reorder := c.rng.IntN(100) < 15
	delay := time.Duration(c.rng.IntN(5)+1) * time.Millisecond
	c.rngMu.Unlock()
	if drop {
		return len(p), nil
	}
	cp := append([]byte(nil), p...)
	deliver := func() {
		select {
		case c.peer <- cp:
		default:
		}
	}
	if reorder {
		time.AfterFunc(delay, deliver)
	} else {
		deliver()
	}
	return len(p), nil
}

func (c *testLossyPacketConn) Read(p []byte) (int, error) {
	var timer *time.Timer
	var timeoutCh <-chan time.Time
	if dl := c.readDeadline.Load(); dl > 0 {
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
	case pkt := <-c.inbox:
		if timer != nil {
			timer.Stop()
		}
		return copy(p, pkt), nil
	}
}

func (c *testLossyPacketConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}
func (c *testLossyPacketConn) LocalAddr() net.Addr              { return &net.UDPAddr{} }
func (c *testLossyPacketConn) RemoteAddr() net.Addr             { return &net.UDPAddr{} }
func (c *testLossyPacketConn) SetDeadline(t time.Time) error    { return c.SetReadDeadline(t) }
func (c *testLossyPacketConn) SetWriteDeadline(time.Time) error { return nil }
func (c *testLossyPacketConn) SetReadDeadline(t time.Time) error {
	if t.IsZero() {
		c.readDeadline.Store(0)
	} else {
		c.readDeadline.Store(t.UnixNano())
	}
	return nil
}

func TestDesktopUDPStreamUnder25PercentLossAndCoalescedInput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	d, token, _ := mockDesktop(t)
	d.AllowPick(token)
	d.UDPHub = desktopudp.NewHub()
	d.CursorShape = func() string { return "pointingHand" }

	var scene atomic.Int32
	var locked atomic.Bool
	d.Locked = func() (bool, error) { return locked.Load(), nil }

	payload0 := bytes.Repeat([]byte("MIYA-UDP-FEC-FRAME-0-"), 5000) // ~105 KB multi-block frame
	payload1 := bytes.Repeat([]byte("MIYA-UDP-FEC-FRAME-1-"), 1800) // ~37.8 KB frame
	d.CaptureFrame = func(context.Context, *desktop.Display, *desktop.Window, desktop.FrameOptions) ([]byte, error) {
		if scene.Load() == 0 {
			return payload0, nil
		}
		return payload1, nil
	}

	var (
		inMu        sync.Mutex
		totalScroll int
		clicks      []float64
		lastMoveX   float64
	)
	scrollDone := make(chan struct{}, 1)
	clicksDone := make(chan struct{}, 1)
	d.Input = func(in desktop.Input) error {
		inMu.Lock()
		defer inMu.Unlock()
		switch in.Kind {
		case "move":
			lastMoveX = in.X
		case "scroll":
			totalScroll += in.DeltaY
			if totalScroll == 360 {
				select {
				case scrollDone <- struct{}{}:
				default:
				}
			}
		case "click":
			clicks = append(clicks, in.X)
			if len(clicks) == 3 {
				select {
				case clicksDone <- struct{}{}:
				default:
				}
			}
		}
		return nil
	}

	client := testDesktopClient(t, d, token)
	client.SetUDPDialer(func(context.Context) (net.Conn, error) {
		cSide, sSide := newTestLossyPacketPair(25, 20261218)
		go d.ServeUDP(sSide)
		return cSide, nil
	})
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}

	stream, err := client.OpenFrameStreamWithOptions(ctx, desktop.FrameOptions{MaxEdge: 1920, Quality: 85, HideCursor: true})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.HasUDP() {
		t.Fatalf("expected negotiated UDP+FEC stream, got subprotocol=%q", stream.conn.Subprotocol())
	}

	// Receive initial 105 KB multi-block frame + cursor shape notice under 25% packet loss.
	var gotFrame0, gotCursor bool
	for !(gotFrame0 && gotCursor) {
		data, notice, err := stream.Receive(ctx)
		if err != nil {
			t.Fatalf("Receive initial: %v", err)
		}
		if notice != nil {
			if notice.Cursor == "pointingHand" {
				gotCursor = true
			}
			continue
		}
		if bytes.Equal(data, payload0) {
			gotFrame0 = true
		}
	}

	// Burst rapid >100Hz moves, 12 cumulative scroll ticks (12 * 30 = 360), and 3 ordered clicks
	// without waiting between events (testing both 25% loss recovery and host 10ms rate-limit coalescing!).
	for i := 1; i <= 8; i++ {
		if err := stream.SendInput(ctx, desktop.Input{Kind: "move", X: float64(i) * 0.1, Y: 0.5}, desktop.Display{}); err != nil {
			t.Fatal(err)
		}
	}
	for range 12 {
		if err := stream.SendInput(ctx, desktop.Input{Kind: "scroll", X: 0.5, Y: 0.5, DeltaY: 30}, desktop.Display{}); err != nil {
			t.Fatal(err)
		}
	}
	wantClicks := []float64{0.2, 0.5, 0.8}
	for _, cx := range wantClicks {
		if err := stream.SendInput(ctx, desktop.Input{Kind: "click", X: cx, Y: 0.5}, desktop.Display{}); err != nil {
			t.Fatal(err)
		}
	}

	select {
	case <-scrollDone:
	case <-ctx.Done():
		inMu.Lock()
		got := totalScroll
		inMu.Unlock()
		t.Fatalf("cumulative scroll under 25%% loss + 10ms host rate limit: got %d, want 360", got)
	}

	select {
	case <-clicksDone:
	case <-ctx.Done():
		t.Fatal("timed out waiting for 3 ordered clicks over 25% lossy UDP")
	}
	inMu.Lock()
	if len(clicks) != 3 || clicks[0] != 0.2 || clicks[1] != 0.5 || clicks[2] != 0.8 {
		t.Fatalf("ordered clicks mismatch: got %v, want %v", clicks, wantClicks)
	}
	if lastMoveX <= 0 {
		t.Fatalf("expected move input to reach host, lastMoveX=%v", lastMoveX)
	}
	inMu.Unlock()

	// Advance scene and verify next frame + lock notice multiplex cleanly.
	scene.Store(1)
	for {
		data, notice, err := stream.Receive(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if notice == nil && bytes.Equal(data, payload1) {
			break
		}
	}
	locked.Store(true)
	for {
		data, notice, err := stream.Receive(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if data == nil && notice != nil && notice.Status == http.StatusLocked {
			break
		}
	}
}

func TestDesktopUDPBlockedDialFallsBackToWebSocketAndMidStreamFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	d, token, _ := mockDesktop(t)
	d.AllowPick(token)
	d.UDPHub = desktopudp.NewHub()
	var seq atomic.Int32
	d.CaptureFrame = func(context.Context, *desktop.Display, *desktop.Window, desktop.FrameOptions) ([]byte, error) {
		return []byte{byte(seq.Add(1))}, nil
	}

	// 1. Firewall blocks UDP dial completely: OpenFrameStreamWithOptions falls back to WebSocket on same lease.
	client := testDesktopClient(t, d, token)
	client.SetUDPDialer(func(context.Context) (net.Conn, error) {
		return nil, errors.New("udp port blocked by firewall")
	})
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	wsStream, err := client.OpenFrameStreamWithOptions(ctx, desktop.FrameOptions{MaxEdge: 1280, Quality: 75})
	if err != nil {
		t.Fatalf("fallback OpenFrameStreamWithOptions failed: %v", err)
	}
	if wsStream.HasUDP() {
		t.Fatal("expected WebSocket fallback when UDP dial fails")
	}
	data, notice, err := wsStream.Receive(ctx)
	if err != nil || notice != nil || len(data) != 1 {
		t.Fatalf("WebSocket fallback receive: data=%v notice=%+v err=%v", data, notice, err)
	}
	wsStream.Close()

	// 2. Mid-stream UDP socket closure falls back live to WebSocket without dropping the stream!
	var sConn *testLossyPacketConn
	client.SetUDPDialer(func(context.Context) (net.Conn, error) {
		cSide, sSide := newTestLossyPacketPair(0, 42)
		sConn = sSide
		go d.ServeUDP(sSide)
		return cSide, nil
	})
	liveStream, err := client.OpenFrameStreamWithOptions(ctx, desktop.FrameOptions{MaxEdge: 1280, Quality: 75})
	if err != nil {
		t.Fatal(err)
	}
	defer liveStream.Close()
	if !liveStream.HasUDP() {
		t.Fatal("expected UDP stream before mid-stream cut")
	}
	if _, _, err := liveStream.Receive(ctx); err != nil {
		t.Fatal(err)
	}
	// Cut the host UDP socket mid-stream so SendFrame fails and switches to WebSocket!
	_ = sConn.Close()
	for range 3 {
		frame, notice, err := liveStream.Receive(ctx)
		if err != nil {
			t.Fatalf("stream dropped instead of live WebSocket fallback: %v", err)
		}
		if notice != nil && !notice.Heartbeat {
			t.Fatalf("unexpected spurious notice during live UDP fallback: %+v", notice)
		}
		if len(frame) == 1 && !liveStream.HasUDP() {
			return
		}
	}
	t.Fatal("expected live stream to continue delivering frames on WebSocket after UDP cut")
}
