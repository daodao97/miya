package desktopudp

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const (
	bindRetryInterval    = 55 * time.Millisecond
	reliableRetryRTO     = 45 * time.Millisecond
	reliableMaxUDPAge    = 1200 * time.Millisecond
	maxRedundantReliable = 3
	feedbackInterval      = 250 * time.Millisecond
	keepaliveInterval     = 900 * time.Millisecond
	maxFrameBufferedBytes = 4 << 20  // 4 MiB max buffered shards for one frame
	maxSessionShardBytes  = 16 << 20 // 16 MiB aggregate buffered shards across in-flight frames
)

func maxBytesForFrame(totalLen uint32, blockCount int) int {
	limit := int(totalLen)*2 + blockCount*(MinParityShards+1)*MaxShardPayload
	if limit > maxFrameBufferedBytes {
		return maxFrameBufferedBytes
	}
	return limit
}

type rxBlockState struct {
	dataShards   int
	parityShards int
	shardLen     int
	shards       [][]byte
	recvCount    int
	dataMask     uint64
	parityMask   uint32
	highestIdx   int
	lastNackAt   time.Time
	nackCount    int
	done         bool
}

type rxFrameState struct {
	frameID       uint32
	totalLen      uint32
	flags         uint8
	blockCount    int
	blocks        []rxBlockState
	doneBlocks    int
	bufferedBytes int
	firstArrival  time.Time
	sendMicros    uint64
}

type reliableItem struct {
	seq     uint64
	payload []byte
	sentAt  time.Time
}

// ViewerSession binds an encrypted UDP datagram socket to a host desktop stream,
// reassembles Cauchy RS-FEC-protected frames across out-of-order 5G bursts,
// requests fast tail repair via NACK and keyframe recovery via PLI, reports
// 250 ms telemetry for 5G congestion control, and dispatches split superseding
// move/cumulative-scroll/redundant-reliable input events.
type ViewerSession struct {
	conn  net.Conn
	token [TokenSize]byte

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	boundCh   chan struct{}
	boundOnce sync.Once

	writeMu sync.Mutex

	rxMu               sync.Mutex
	frames             map[uint32]*rxFrameState
	totalBufferedBytes int
	lastDeliveredFrame uint32
	highestSeenFrame   uint32
	srtt               time.Duration
	lastFrameSendUs    uint64
	lastFrameRecvAt    time.Time
	delayGradMicros    int32
	latestEchoSendUs   uint64
	latestEchoArrival  time.Time
	intervalRecvShards uint32
	intervalMaxIdxSum  uint32
	recoveredFrames    uint16
	droppedFrames      uint16
	decodeAvgMicros    atomic.Uint32

	readyFrames chan []byte
	lastInbound atomic.Int64
	videoGap    atomic.Bool

	inputMu          sync.Mutex
	moveSeq          uint64
	scrollSeq        uint64
	totalScrollX     int64
	totalScrollY     int64
	lastScrollEv     ScrollEvent
	scrollTailEchoes int
	relSeq           uint64
	ackedRelSeq  uint64
	unacked      []reliableItem
	onFallbackIn func(rawJSON []byte)
}

// ConnectViewer binds conn using tokenHex (from the authenticated WebSocket
// handshake) within ctx's deadline and starts background frame reassembly,
// NACK/reorder timers, feedback reporting, and reliable input retransmission.
func ConnectViewer(parent context.Context, conn net.Conn, tokenHex string, onFallbackInput func(rawJSON []byte)) (*ViewerSession, error) {
	rawToken, err := hex.DecodeString(tokenHex)
	if err != nil || len(rawToken) != TokenSize {
		_ = conn.Close()
		return nil, errors.New("desktopudp: invalid stream token")
	}
	pctx, cancel := context.WithCancel(context.Background())
	if parent != nil {
		context.AfterFunc(parent, cancel)
	}
	v := &ViewerSession{
		conn:         conn,
		ctx:          pctx,
		cancel:       cancel,
		done:         make(chan struct{}),
		boundCh:      make(chan struct{}),
		frames:       make(map[uint32]*rxFrameState),
		srtt:         45 * time.Millisecond,
		readyFrames:  make(chan []byte, MaxFrameQueue),
		onFallbackIn: onFallbackInput,
	}
	copy(v.token[:], rawToken)
	go v.readLoop()

	bindCtx := parent
	if bindCtx == nil {
		var stop context.CancelFunc
		bindCtx, stop = context.WithTimeout(pctx, 2200*time.Millisecond)
		defer stop()
	}
	var bindPkt [2 + TokenSize]byte
	bindPkt[0] = wireMagic
	bindPkt[1] = pktBind
	copy(bindPkt[2:], v.token[:])

	if err := v.writeRaw(bindPkt[:]); err != nil {
		_ = v.Close()
		return nil, err
	}
	ticker := time.NewTicker(bindRetryInterval)
	defer ticker.Stop()
	bindStart := time.Now()
	for {
		select {
		case <-v.boundCh:
			if rtt := time.Since(bindStart); rtt > time.Millisecond && rtt < time.Second {
				v.rxMu.Lock()
				v.srtt = rtt
				v.rxMu.Unlock()
			}
			go v.maintenanceLoop()
			return v, nil
		case <-v.done:
			return nil, net.ErrClosed
		case <-bindCtx.Done():
			_ = v.Close()
			return nil, bindCtx.Err()
		case <-ticker.C:
			_ = v.writeRaw(bindPkt[:])
		}
	}
}

func (v *ViewerSession) Close() error {
	v.cancel()
	err := v.conn.Close()
	<-v.done
	return err
}

func (v *ViewerSession) Done() <-chan struct{} { return v.done }

// Healthy reports whether inbound UDP packets arrived within maxSilence.
func (v *ViewerSession) Healthy(maxSilence time.Duration) bool {
	last := v.lastInbound.Load()
	return last > 0 && time.Since(time.Unix(0, last)) <= maxSilence
}

func (v *ViewerSession) ReportDecode(avg time.Duration) {
	v.decodeAvgMicros.Store(uint32(max(0, avg.Microseconds())))
}

// Frames exposes the reconstructed 12-frame burst queue channel so callers can
// multiplex UDP media frames alongside ordered WebSocket control notices.
func (v *ViewerSession) Frames() <-chan []byte {
	return v.readyFrames
}

// RequestKeyFrame sends an immediate Picture Loss Indication (PLI) over UDP.
func (v *ViewerSession) RequestKeyFrame() {
	if v != nil {
		_ = v.writeRaw([]byte{wireMagic, pktPLI})
	}
}

// TakeVideoGap reports whether an inter-coded video frame was skipped since the
// last keyframe, letting hardware decoders reset cleanly without corrupt macroblocks.
func (v *ViewerSession) TakeVideoGap() bool {
	return v != nil && v.videoGap.Swap(false)
}

// ReceiveFrame returns the next reconstructed frame from the 12-frame burst queue.
func (v *ViewerSession) ReceiveFrame(ctx context.Context) ([]byte, error) {
	select {
	case data := <-v.readyFrames:
		return data, nil
	case <-v.done:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// SendMove dispatches a pointer move or dragMove immediately without waiting
// for earlier moves; stale packets are superseded by sequence number on arrival.
func (v *ViewerSession) SendMove(rawJSON []byte) error {
	if len(rawJSON) == 0 || len(rawJSON) > MaxShardPayload {
		return errShortPacket
	}
	v.inputMu.Lock()
	v.moveSeq++
	seq := v.moveSeq
	v.inputMu.Unlock()

	pkt := make([]byte, 12+len(rawJSON))
	pkt[0] = wireMagic
	pkt[1] = pktInputMove
	binary.BigEndian.PutUint64(pkt[2:10], seq)
	binary.BigEndian.PutUint16(pkt[10:12], uint16(len(rawJSON)))
	copy(pkt[12:], rawJSON)
	return v.writeRaw(pkt)
}

// SendScroll updates cumulative 2D scroll displacement and transmits the state
// immediately (plus one spaced micro-redundant follow-up handled by subsequent
// touches or maintenance), guaranteeing zero lost scroll distance across drops.
func (v *ViewerSession) SendScroll(dx, dy int, x, y float64, displayID uint32, displayUUID string) error {
	v.inputMu.Lock()
	v.scrollSeq++
	v.totalScrollX += int64(dx)
	v.totalScrollY += int64(dy)
	ev := ScrollEvent{
		Seq:         v.scrollSeq,
		TotalX:      v.totalScrollX,
		TotalY:      v.totalScrollY,
		X:           x,
		Y:           y,
		DisplayID:   displayID,
		DisplayUUID: displayUUID,
	}
	v.lastScrollEv = ev
	if dx != 0 || dy != 0 {
		v.scrollTailEchoes = 2
	}
	v.inputMu.Unlock()
	return v.writeRaw(encodeScrollPacket(ev))
}

// SendReliable queues a click, drag boundary, key, or text event with redundant
// in-packet history (carrying up to 3 unacknowledged events) and fast 45 ms RTO
// retransmission so key-up or dragEnd never overtakes key-down or dragStart.
func (v *ViewerSession) SendReliable(rawJSON []byte) error {
	if len(rawJSON) == 0 || len(rawJSON) > MaxShardPayload {
		return errShortPacket
	}
	v.inputMu.Lock()
	v.relSeq++
	item := reliableItem{
		seq:     v.relSeq,
		payload: append([]byte(nil), rawJSON...),
		sentAt:  time.Now(),
	}
	v.unacked = append(v.unacked, item)
	pkt := v.buildReliablePacketLocked()
	v.inputMu.Unlock()
	return v.writeRaw(pkt)
}

func (v *ViewerSession) buildReliablePacketLocked() []byte {
	n := len(v.unacked)
	if n == 0 {
		return nil
	}
	// Always include the oldest unacknowledged item (to unblock ordered head)
	// plus up to the newest (maxRedundantReliable - 1) items!
	var indices []int
	if n <= maxRedundantReliable {
		for i := range n {
			indices = append(indices, i)
		}
	} else {
		indices = append(indices, 0)
		for i := n - (maxRedundantReliable - 1); i < n; i++ {
			indices = append(indices, i)
		}
	}

	buf := make([]byte, 3, 256)
	buf[0] = wireMagic
	buf[1] = pktInputReliable
	count := 0
	for _, idx := range indices {
		it := v.unacked[idx]
		if len(buf)+10+len(it.payload) > MaxShardPayload+64 && count > 0 {
			break
		}
		var hdr [10]byte
		binary.BigEndian.PutUint64(hdr[0:8], it.seq)
		binary.BigEndian.PutUint16(hdr[8:10], uint16(len(it.payload)))
		buf = append(buf, hdr[:]...)
		buf = append(buf, it.payload...)
		count++
	}
	buf[2] = byte(count)
	return buf
}

func (v *ViewerSession) writeRaw(pkt []byte) error {
	if len(pkt) == 0 {
		return nil
	}
	v.writeMu.Lock()
	defer v.writeMu.Unlock()
	_ = v.conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, err := v.conn.Write(pkt)
	return err
}

func (v *ViewerSession) readLoop() {
	defer close(v.done)
	defer v.cancel()
	buf := make([]byte, 2048)
	for {
		n, err := v.conn.Read(buf)
		if err != nil {
			return
		}
		if n < 2 || buf[0] != wireMagic {
			continue
		}
		v.lastInbound.Store(time.Now().UnixNano())
		pkt := buf[:n]
		switch pkt[1] {
		case pktBindAck:
			if n == 2+TokenSize && bytes.Equal(pkt[2:2+TokenSize], v.token[:]) {
				v.boundOnce.Do(func() { close(v.boundCh) })
			}
		case pktKeepalive:
			// Downlink keepalive received; Healthy() timestamp updated above.
		case pktInputAck:
			if n >= 10 {
				acked := binary.BigEndian.Uint64(pkt[2:10])
				v.handleInputAck(acked)
			}
		case pktVideoShard:
			if hdr, shard, err := decodeVideoShardHeader(pkt); err == nil {
				v.handleVideoShard(hdr, shard)
			}
		}
	}
}

func (v *ViewerSession) handleInputAck(acked uint64) {
	v.inputMu.Lock()
	defer v.inputMu.Unlock()
	if acked <= v.ackedRelSeq {
		return
	}
	v.ackedRelSeq = acked
	trim := 0
	for trim < len(v.unacked) && v.unacked[trim].seq <= acked {
		v.unacked[trim] = reliableItem{}
		trim++
	}
	if trim > 0 {
		v.unacked = v.unacked[trim:]
	}
}

func (v *ViewerSession) handleVideoShard(hdr videoShardHeader, shard []byte) {
	now := time.Now()
	var nacks []nackRequest
	var sendPLI bool

	v.rxMu.Lock()
	// Update one-way inter-frame delay gradient & echo timestamp for feedback.
	if hdr.sendMicros > v.latestEchoSendUs {
		if v.lastFrameSendUs > 0 && hdr.sendMicros > v.lastFrameSendUs {
			sendDeltaUs := int64(hdr.sendMicros - v.lastFrameSendUs)
			recvDeltaUs := now.Sub(v.lastFrameRecvAt).Microseconds()
			grad := recvDeltaUs - sendDeltaUs
			if grad > -2_000_000 && grad < 2_000_000 {
				v.delayGradMicros = int32(grad)
			}
		}
		v.lastFrameSendUs = hdr.sendMicros
		v.lastFrameRecvAt = now
		v.latestEchoSendUs = hdr.sendMicros
		v.latestEchoArrival = now
	}

	if hdr.frameID <= v.lastDeliveredFrame {
		// Trailing parity or slightly reordered shards from a frame that already
		// completed early (after receiving K of K+M shards) still arrived over the
		// wire; count them so pre-FEC loss does not mistake early completion for loss.
		if v.lastDeliveredFrame-hdr.frameID <= 4 {
			v.intervalRecvShards++
		}
		v.rxMu.Unlock()
		return
	}
	if hdr.frameID > v.highestSeenFrame {
		v.highestSeenFrame = hdr.frameID
	}

	fs := v.frames[hdr.frameID]
	if fs == nil {
		// Bound in-flight frame map across multi-frame reorder windows (+2..+6).
		if len(v.frames) >= MaxFrameQueue {
			nacks, sendPLI = v.expireOldFramesLocked(now, true)
		}
		fs = &rxFrameState{
			frameID:      hdr.frameID,
			totalLen:     hdr.totalLen,
			flags:        hdr.flags,
			blockCount:   int(hdr.blockCount),
			blocks:       make([]rxBlockState, int(hdr.blockCount)),
			firstArrival: now,
			sendMicros:   hdr.sendMicros,
		}
		v.frames[hdr.frameID] = fs
	}
	if int(hdr.blockIdx) >= len(fs.blocks) || fs.totalLen != hdr.totalLen || fs.blockCount != int(hdr.blockCount) {
		v.rxMu.Unlock()
		return
	}
	blk := &fs.blocks[hdr.blockIdx]
	total := int(hdr.dataShards) + int(hdr.parityShards)
	if blk.shards == nil {
		blk.dataShards = int(hdr.dataShards)
		blk.parityShards = int(hdr.parityShards)
		blk.shardLen = int(hdr.shardLen)
		blk.shards = make([][]byte, total)
		blk.highestIdx = -1
		v.intervalMaxIdxSum += uint32(total)
	}
	idx := int(hdr.shardIdx)
	if idx >= len(blk.shards) || blk.shardLen != int(hdr.shardLen) {
		v.rxMu.Unlock()
		return
	}
	if len(blk.shards[idx]) == 0 {
		shardBytes := len(shard)
		if fs.bufferedBytes+shardBytes > maxBytesForFrame(fs.totalLen, fs.blockCount) {
			v.rxMu.Unlock()
			return
		}
		if v.totalBufferedBytes+shardBytes > maxSessionShardBytes {
			expNacks, expPLI := v.expireOldFramesLocked(now, true)
			nacks = append(nacks, expNacks...)
			sendPLI = sendPLI || expPLI
			if v.frames[hdr.frameID] != fs || v.totalBufferedBytes+shardBytes > maxSessionShardBytes {
				v.rxMu.Unlock()
				for _, nr := range nacks {
					pkt := encodeNACK(nr)
					_ = v.writeRaw(pkt[:])
				}
				if sendPLI {
					_ = v.writeRaw([]byte{wireMagic, pktPLI})
				}
				return
			}
		}
		blk.shards[idx] = append([]byte(nil), shard...)
		fs.bufferedBytes += shardBytes
		v.totalBufferedBytes += shardBytes
		blk.recvCount++
		v.intervalRecvShards++
		if idx < blk.dataShards {
			blk.dataMask |= uint64(1) << idx
		} else {
			pIdx := idx - blk.dataShards
			if pIdx < 32 {
				blk.parityMask |= uint32(1) << pIdx
			}
		}
		if idx > blk.highestIdx {
			blk.highestIdx = idx
		}
	}

	// Reconstruct block immediately once any K shards (data + parity) have arrived!
	if !blk.done && blk.recvCount >= blk.dataShards {
		missingData := 0
		for i := range blk.dataShards {
			if len(blk.shards[i]) != blk.shardLen {
				missingData++
			}
		}
		if err := ReconstructFEC(blk.shards, blk.dataShards, blk.parityShards, blk.shardLen); err == nil {
			addedBytes := missingData * blk.shardLen
			fs.bufferedBytes += addedBytes
			v.totalBufferedBytes += addedBytes
			blk.done = true
			fs.doneBlocks++
		}
	} else if !blk.done && blk.nackCount == 0 && blk.highestIdx+1-blk.recvCount >= blk.parityShards && blk.highestIdx >= blk.dataShards {
		// Immediate overtaken NACK: enough shards were already overtaken that FEC
		// parity alone may run out before the tail arrives — ask for fast repair now!
		blk.lastNackAt = now
		blk.nackCount = 1
		need := uint8(max(1, blk.dataShards-blk.recvCount))
		nacks = append(nacks, nackRequest{
			frameID:    fs.frameID,
			blockIdx:   hdr.blockIdx,
			need:       need,
			dataMask:   blk.dataMask,
			parityMask: blk.parityMask,
		})
	}

	// Also trigger overtaken NACK on older incomplete frames when a newer frame overtakes them.
	moreNacks, morePLI := v.checkReorderAndDeliverLocked(now)
	nacks = append(nacks, moreNacks...)
	sendPLI = sendPLI || morePLI
	v.rxMu.Unlock()

	for _, nr := range nacks {
		pkt := encodeNACK(nr)
		_ = v.writeRaw(pkt[:])
	}
	if sendPLI {
		_ = v.writeRaw([]byte{wireMagic, pktPLI})
	}
}

func (v *ViewerSession) deleteFrameLocked(id uint32) {
	if fs := v.frames[id]; fs != nil {
		v.totalBufferedBytes -= fs.bufferedBytes
		if v.totalBufferedBytes < 0 {
			v.totalBufferedBytes = 0
		}
		delete(v.frames, id)
	}
}

func (v *ViewerSession) reorderHoldLocked() time.Duration {
	hold := max(MinReorderHold, v.srtt*3/2)
	return min(MaxReorderHold, hold)
}

func (v *ViewerSession) expireOldFramesLocked(now time.Time, forceOldest bool) (nacks []nackRequest, needPLI bool) {
	hold := v.reorderHoldLocked()
	var ids []uint32
	for id := range v.frames {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for idx, id := range ids {
		fs := v.frames[id]
		if fs.doneBlocks == fs.blockCount {
			continue
		}
		frameHold := hold
		if fs.blockCount > 1 {
			frameHold = max(frameHold, 110*time.Millisecond)
		}
		overtakenFrames := v.highestSeenFrame - id
		expired := now.Sub(fs.firstArrival) >= frameHold || overtakenFrames > 6 || (forceOldest && idx == 0)
		if expired {
			v.deleteFrameLocked(id)
			v.droppedFrames++
			// Always emit PLI when a frame expires so static 0-fps screens (both
			// HEVC/H.264 and JPEG) re-send immediately instead of waiting for motion.
			needPLI = true
			if (fs.flags & FlagJPEG) == 0 {
				v.videoGap.Store(true)
			}
			if id > v.lastDeliveredFrame {
				v.lastDeliveredFrame = id
			}
			continue
		}
		// Fast tail NACK when overtaken by a subsequent frame or past 35% of hold window,
		// with up to 2 retries spaced by >=22ms in case an uplink NACK packet dropped.
		nackRetryGap := max(22*time.Millisecond, v.srtt/2)
		if overtakenFrames >= 1 || now.Sub(fs.firstArrival) >= max(14*time.Millisecond, hold/3) {
			for bIdx := range fs.blocks {
				blk := &fs.blocks[bIdx]
				canNack := blk.nackCount == 0 || (blk.nackCount < 3 && now.Sub(blk.lastNackAt) >= nackRetryGap)
				if !blk.done && canNack && blk.shards != nil && blk.recvCount < blk.dataShards {
					blk.lastNackAt = now
					blk.nackCount++
					nacks = append(nacks, nackRequest{
						frameID:    id,
						blockIdx:   uint8(bIdx),
						need:       uint8(blk.dataShards - blk.recvCount),
						dataMask:   blk.dataMask,
						parityMask: blk.parityMask,
					})
				}
			}
		}
	}
	return nacks, needPLI
}

func (v *ViewerSession) checkReorderAndDeliverLocked(now time.Time) (nacks []nackRequest, needPLI bool) {
	nacks, needPLI = v.expireOldFramesLocked(now, false)
	hold := v.reorderHoldLocked()

	// If a complete KeyFrame or independent JPEG arrived ahead of an incomplete
	// older frame that has already waited past half the reorder hold window,
	// jump straight to the fresh KeyFrame/JPEG for minimal tap-to-photon latency.
	var ids []uint32
	for id := range v.frames {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	for _, id := range ids {
		fs := v.frames[id]
		if fs == nil {
			continue
		}
		if fs.doneBlocks < fs.blockCount {
			jumped := false
			if now.Sub(fs.firstArrival) >= hold/2 {
				for _, laterID := range ids {
					if laterID <= id {
						continue
					}
					later := v.frames[laterID]
					if later != nil && later.doneBlocks == later.blockCount && (later.flags&(FlagKeyFrame|FlagJPEG)) != 0 {
						jumped = true
						break
					}
				}
			}
			if !jumped {
				// Hold ordered P-frames within the bounded multi-frame reorder window!
				break
			}
			v.deleteFrameLocked(id)
			v.droppedFrames++
			continue
		}

		// Frame is 100% reconstructed! Assemble contiguous bytes and push to 12-frame burst queue.
		out := make([]byte, 0, fs.totalLen)
		for bIdx := range fs.blocks {
			blk := &fs.blocks[bIdx]
			for dIdx := range blk.dataShards {
				rem := int(fs.totalLen) - len(out)
				if rem <= 0 {
					break
				}
				take := min(rem, len(blk.shards[dIdx]))
				out = append(out, blk.shards[dIdx][:take]...)
			}
		}
		v.deleteFrameLocked(id)
		v.lastDeliveredFrame = id
		v.recoveredFrames++

		if len(out) == int(fs.totalLen) {
			if (fs.flags & (FlagKeyFrame | FlagJPEG)) != 0 {
				v.videoGap.Store(false)
			}
			v.enqueueReadyFrame(out, (fs.flags&FlagJPEG) != 0)
		}
	}
	return nacks, needPLI
}

func (v *ViewerSession) enqueueReadyFrame(frame []byte, isJPEG bool) {
	select {
	case v.readyFrames <- frame:
	default:
		// 12-frame burst queue full (UI temporarily busy): for independent JPEGs,
		// drop the oldest queued frame; for inter-coded video, request a fresh PLI.
		select {
		case <-v.readyFrames:
		default:
		}
		if !isJPEG {
			go func() { _ = v.writeRaw([]byte{wireMagic, pktPLI}) }()
		}
		select {
		case v.readyFrames <- frame:
		default:
		}
	}
}

func (v *ViewerSession) maintenanceLoop() {
	retransTick := time.NewTicker(reliableRetryRTO)
	feedbackTick := time.NewTicker(feedbackInterval)
	keepaliveTick := time.NewTicker(keepaliveInterval)
	defer retransTick.Stop()
	defer feedbackTick.Stop()
	defer keepaliveTick.Stop()

	for {
		select {
		case <-v.done:
			return

		case now := <-retransTick.C:
			// 1. Check frame reorder hold expirations and tail NACKs.
			v.rxMu.Lock()
			var nacks []nackRequest
			var sendPLI bool
			if len(v.frames) > 0 {
				nacks, sendPLI = v.checkReorderAndDeliverLocked(now)
			}
			v.rxMu.Unlock()
			for _, nr := range nacks {
				pkt := encodeNACK(nr)
				_ = v.writeRaw(pkt[:])
			}
			if sendPLI {
				_ = v.writeRaw([]byte{wireMagic, pktPLI})
			}

			// 2. Retransmit unacknowledged reliable input events or hand off expired ones to WebSocket fallback,
			// plus send up to 2 spaced tail echoes of cumulative scroll so flick endings survive 25% packet loss.
			v.inputMu.Lock()
			var pkt []byte
			var scrollEcho []byte
			var fallbacks [][]byte
			if v.scrollTailEchoes > 0 {
				v.scrollTailEchoes--
				v.scrollSeq++
				ev := v.lastScrollEv
				ev.Seq = v.scrollSeq
				v.lastScrollEv = ev
				scrollEcho = encodeScrollPacket(ev)
			}
			if len(v.unacked) > 0 {
				kept := v.unacked[:0]
				for _, it := range v.unacked {
					if now.Sub(it.sentAt) >= reliableMaxUDPAge && v.onFallbackIn != nil {
						fallbacks = append(fallbacks, it.payload)
						continue
					}
					kept = append(kept, it)
				}
				v.unacked = kept
				if len(v.unacked) > 0 {
					pkt = v.buildReliablePacketLocked()
				}
			}
			cb := v.onFallbackIn
			v.inputMu.Unlock()
			if len(scrollEcho) > 0 {
				_ = v.writeRaw(scrollEcho)
			}
			if len(pkt) > 0 {
				_ = v.writeRaw(pkt)
			}
			for _, raw := range fallbacks {
				cb(raw)
			}

		case now := <-feedbackTick.C:
			v.rxMu.Lock()
			needInitialPLI := v.lastDeliveredFrame == 0 && len(v.frames) == 0
			hasTraffic := v.intervalMaxIdxSum > 0 || v.recoveredFrames > 0 || v.droppedFrames > 0
			var fb Feedback
			if hasTraffic {
				var holdUs uint32
				if v.latestEchoSendUs > 0 && !v.latestEchoArrival.IsZero() {
					holdUs = uint32(max(0, now.Sub(v.latestEchoArrival).Microseconds()))
				}
				recvShards := min(v.intervalRecvShards, v.intervalMaxIdxSum)
				fb = Feedback{
					EchoSendMicros:      v.latestEchoSendUs,
					HoldMicros:          holdUs,
					RecvShards:          uint16(min(65535, recvShards)),
					ExpectedShards:      uint16(min(65535, v.intervalMaxIdxSum)),
					RecoveredFrames:     v.recoveredFrames,
					DroppedFrames:       v.droppedFrames,
					DelayGradientMicros: v.delayGradMicros,
					DecodeAvgMicros:     v.decodeAvgMicros.Load(),
				}
				v.intervalRecvShards = 0
				v.intervalMaxIdxSum = 0
				v.recoveredFrames = 0
				v.droppedFrames = 0
				v.delayGradMicros = 0
			}
			v.rxMu.Unlock()
			if hasTraffic {
				pkt := encodeFeedback(fb)
				_ = v.writeRaw(pkt[:])
			}
			if needInitialPLI {
				_ = v.writeRaw([]byte{wireMagic, pktPLI})
			}

		case <-keepaliveTick.C:
			_ = v.writeRaw([]byte{wireMagic, pktKeepalive})
		}
	}
}
