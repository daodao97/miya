package desktopudp

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// HostHandlers delivers inbound viewer input, PLI keyframe requests, and
// congestion/decode telemetry to the desktop stream loop.
type HostHandlers struct {
	OnMoveInput     func(rawJSON []byte)
	OnReliableInput func(rawJSON []byte)
	OnScroll        func(dx, dy int, x, y float64, displayID uint32, displayUUID string)
	OnPLI           func()
	OnBitrate       func(targetBitrate int, srtt time.Duration, lossRate float64)
	OnDecode        func(decodeAvg time.Duration)
}

type cachedFECBlock struct {
	dataShards   int
	parityShards int
	shardLen     int
	flags        uint8
	totalLen     uint32
	blockCount   uint8
	shards       [][]byte // len = dataShards + parityShards
	lastRepairAt time.Time
}

type cachedFrame struct {
	frameID uint32
	blocks  []cachedFECBlock
}

// HostSession sends Reed-Solomon FEC-protected video/JPEG frames over a bound
// encrypted UDP datagram socket, repairs overtaken packets via NACK (with
// need + 1 spare shards), adapts target bitrate via 5G-aware GCC, and receives
// split superseding/reliable viewer input.
type HostSession struct {
	conn     net.Conn
	handlers HostHandlers
	cc       *CongestionController

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	writeMu sync.Mutex

	cacheMu     sync.Mutex
	frameSeq    uint32
	cache       [RecentFrameCache]cachedFrame
	cacheCursor int
	lossRate    float64

	inputMu            sync.Mutex
	lastMoveSeq        uint64
	lastScrollSeq      uint64
	hasScrollBaseline  bool
	appliedScrollX     int64
	appliedScrollY     int64
	expectedRelSeq     uint64
	pendingReliable    map[uint64][]byte
	lastInboundUnixNs  atomic.Int64
	forceKeyFrameFlag  atomic.Bool
}

func NewHostSession(parent context.Context, conn net.Conn, initialBitrate int, handlers HostHandlers) *HostSession {
	if initialBitrate <= 0 {
		initialBitrate = DefaultBitrate
	}
	ctx, cancel := context.WithCancel(parent)
	s := &HostSession{
		conn:            conn,
		handlers:        handlers,
		cc:              NewCongestionController(initialBitrate, MinBitrate, MaxBitrate),
		ctx:             ctx,
		cancel:          cancel,
		done:            make(chan struct{}),
		lossRate:        0.12, // warm-start 12% FEC redundancy until first 250ms feedback arrives
		expectedRelSeq:  1,
		pendingReliable: make(map[uint64][]byte),
	}
	s.lastInboundUnixNs.Store(time.Now().UnixNano())
	go s.readLoop()
	return s
}

func (s *HostSession) Close() error {
	s.cancel()
	err := s.conn.Close()
	<-s.done
	return err
}

func (s *HostSession) Done() <-chan struct{} { return s.done }

// Healthy reports whether the viewer has sent UDP packets (feedback, keepalive,
// or input) within maxSilence, detecting asymmetric UDP black-holes promptly.
func (s *HostSession) Healthy(maxSilence time.Duration) bool {
	if s == nil {
		return false
	}
	last := s.lastInboundUnixNs.Load()
	return last > 0 && time.Since(time.Unix(0, last)) <= maxSilence
}

// TakeForceKeyFrame atomically consumes any pending PLI keyframe request.
func (s *HostSession) TakeForceKeyFrame() bool {
	return s != nil && s.forceKeyFrameFlag.Swap(false)
}

func (s *HostSession) TargetBitrate() int {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	return s.cc.TargetBitrate()
}

func (s *HostSession) SetBitrateBounds(minBps, maxBps int) {
	s.cacheMu.Lock()
	s.cc.SetBounds(minBps, maxBps)
	s.cacheMu.Unlock()
}

// SendFrame fragments data into <=1088-byte shards, computes adaptive Cauchy
// RS-FEC parity shards (min_parity = 2), caches the shards for fast NACK
// repair, and writes all shards over the datagram socket.
func (s *HostSession) SendFrame(ctx context.Context, data []byte, keyFrame, isJPEG bool) error {
	if len(data) == 0 || len(data) > MaxFrameBytes {
		return errFrameTooBig
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}

	s.cacheMu.Lock()
	s.frameSeq++
	frameID := s.frameSeq
	loss := s.lossRate
	s.cacheMu.Unlock()

	var flags uint8
	if keyFrame {
		flags |= FlagKeyFrame
	}
	if isJPEG {
		flags |= FlagJPEG
	}

	totalShards := (len(data) + MaxShardPayload - 1) / MaxShardPayload
	blockCount := (totalShards + MaxDataShards - 1) / MaxDataShards
	if blockCount > 255 {
		return errFrameTooBig
	}

	blocks := make([]cachedFECBlock, blockCount)
	offset := 0
	for b := range blockCount {
		remBytes := len(data) - offset
		remBlocks := blockCount - b
		// Distribute bytes evenly across blocks so every block gets fair FEC protection.
		blockBytes := (remBytes + remBlocks - 1) / remBlocks
		k := max(1, min(MaxDataShards, (blockBytes+MaxShardPayload-1)/MaxShardPayload))
		if b == blockCount-1 {
			blockBytes = remBytes
			k = max(1, (blockBytes+MaxShardPayload-1)/MaxShardPayload)
		} else {
			blockBytes = min(remBytes, k*MaxShardPayload)
		}
		shardLen := max(1, (blockBytes+k-1)/k)
		if shardLen > MaxShardPayload {
			shardLen = MaxShardPayload
		}
		m := ParityCount(k, loss)

		allShards := make([][]byte, k+m)
		for i := range k {
			sh := make([]byte, shardLen)
			if offset < len(data) {
				take := min(shardLen, len(data)-offset)
				copy(sh, data[offset:offset+take])
				offset += take
			}
			allShards[i] = sh
		}
		for r := range m {
			allShards[k+r] = make([]byte, shardLen)
		}
		if err := EncodeFEC(allShards[:k], allShards[k:]); err != nil {
			return err
		}
		blocks[b] = cachedFECBlock{
			dataShards:   k,
			parityShards: m,
			shardLen:     shardLen,
			flags:        flags,
			totalLen:     uint32(len(data)),
			blockCount:   uint8(blockCount),
			shards:       allShards,
		}
	}

	s.cacheMu.Lock()
	s.cache[s.cacheCursor] = cachedFrame{frameID: frameID, blocks: blocks}
	s.cacheCursor = (s.cacheCursor + 1) % RecentFrameCache
	s.cacheMu.Unlock()

	sendMicros := monotonicMicros()
	pktBuf := make([]byte, videoHeaderSize+MaxShardPayload)
	for bIdx, blk := range blocks {
		total := blk.dataShards + blk.parityShards
		for sIdx := range total {
			if ctx.Err() != nil || s.ctx.Err() != nil {
				return errors.New("desktopudp: send canceled")
			}
			hdr := videoShardHeader{
				frameID:      frameID,
				totalLen:     blk.totalLen,
				flags:        blk.flags,
				blockIdx:     uint8(bIdx),
				blockCount:   blk.blockCount,
				dataShards:   uint8(blk.dataShards),
				parityShards: uint8(blk.parityShards),
				shardIdx:     uint8(sIdx),
				shardLen:     uint16(blk.shardLen),
				sendMicros:   sendMicros,
			}
			wireLen := videoHeaderSize + blk.shardLen
			if err := s.writeVideoShard(pktBuf[:wireLen], hdr, blk.shards[sIdx]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *HostSession) writeVideoShard(scratch []byte, hdr videoShardHeader, shard []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	encodeVideoShardHeader(scratch[:videoHeaderSize], hdr)
	copy(scratch[videoHeaderSize:], shard)
	_ = s.conn.SetWriteDeadline(time.Now().Add(1500 * time.Millisecond))
	_, err := s.conn.Write(scratch)
	return err
}

func (s *HostSession) writeRaw(pkt []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, err := s.conn.Write(pkt)
	return err
}

func (s *HostSession) readLoop() {
	defer close(s.done)
	defer s.cancel()
	buf := make([]byte, 2048)
	for {
		n, err := s.conn.Read(buf)
		if err != nil {
			return
		}
		if n < 2 || buf[0] != wireMagic {
			continue
		}
		s.lastInboundUnixNs.Store(time.Now().UnixNano())
		pkt := buf[:n]
		switch pkt[1] {
		case pktBind:
			// Duplicate bind packet before client saw BindAck: re-acknowledge idempotently.
			if n == 2+TokenSize {
				var ack [2 + TokenSize]byte
				ack[0] = wireMagic
				ack[1] = pktBindAck
				copy(ack[2:], pkt[2:2+TokenSize])
				_ = s.writeRaw(ack[:])
			}
		case pktKeepalive:
			// Reply keepalive echo so viewer knows downlink UDP is alive during static 0-fps intervals.
			_ = s.writeRaw([]byte{wireMagic, pktKeepalive})
		case pktPLI:
			s.forceKeyFrameFlag.Store(true)
			if s.handlers.OnPLI != nil {
				s.handlers.OnPLI()
			}
		case pktNACK:
			if req, err := decodeNACK(pkt); err == nil {
				s.handleNACK(req)
			}
		case pktFeedback:
			if fb, err := decodeFeedback(pkt); err == nil {
				s.handleFeedback(fb)
			}
		case pktInputMove:
			s.handleMoveInput(pkt)
		case pktInputScroll:
			s.handleScrollInput(pkt)
		case pktInputReliable:
			s.handleReliableInput(pkt)
		}
	}
}

func (s *HostSession) handleNACK(req nackRequest) {
	if req.need == 0 {
		return
	}
	var toSend []struct {
		hdr   videoShardHeader
		shard []byte
	}

	now := time.Now()
	s.cacheMu.Lock()
	minGap := max(8*time.Millisecond, s.cc.SRTT()/2)
	for i := range RecentFrameCache {
		cf := &s.cache[i]
		if cf.frameID != req.frameID || int(req.blockIdx) >= len(cf.blocks) {
			continue
		}
		blk := &cf.blocks[req.blockIdx]
		if !blk.lastRepairAt.IsZero() && now.Sub(blk.lastRepairAt) < minGap {
			break
		}
		blk.lastRepairAt = now
		// Send spare unreceived shards (~1.35x need + 1) so even when 25% of
		// repair packets drop on the downlink, reconstruction finishes in 1 RTT.
		spare := max(1, (int(req.need)+2)/3+1)
		budget := int(req.need) + spare
		sendMicros := monotonicMicros()
		for dIdx := 0; dIdx < blk.dataShards && len(toSend) < budget; dIdx++ {
			if (req.dataMask & (uint64(1) << dIdx)) == 0 {
				toSend = append(toSend, struct {
					hdr   videoShardHeader
					shard []byte
				}{
					hdr: videoShardHeader{
						frameID:      req.frameID,
						totalLen:     blk.totalLen,
						flags:        blk.flags,
						blockIdx:     req.blockIdx,
						blockCount:   blk.blockCount,
						dataShards:   uint8(blk.dataShards),
						parityShards: uint8(blk.parityShards),
						shardIdx:     uint8(dIdx),
						shardLen:     uint16(blk.shardLen),
						sendMicros:   sendMicros,
					},
					shard: blk.shards[dIdx],
				})
			}
		}
		for pIdx := 0; pIdx < blk.parityShards && len(toSend) < budget; pIdx++ {
			if (req.parityMask & (uint32(1) << pIdx)) == 0 {
				toSend = append(toSend, struct {
					hdr   videoShardHeader
					shard []byte
				}{
					hdr: videoShardHeader{
						frameID:      req.frameID,
						totalLen:     blk.totalLen,
						flags:        blk.flags,
						blockIdx:     req.blockIdx,
						blockCount:   blk.blockCount,
						dataShards:   uint8(blk.dataShards),
						parityShards: uint8(blk.parityShards),
						shardIdx:     uint8(blk.dataShards + pIdx),
						shardLen:     uint16(blk.shardLen),
						sendMicros:   sendMicros,
					},
					shard: blk.shards[blk.dataShards+pIdx],
				})
			}
		}
		break
	}
	s.cacheMu.Unlock()

	if len(toSend) == 0 {
		return
	}
	scratch := make([]byte, videoHeaderSize+MaxShardPayload)
	for _, item := range toSend {
		_ = s.writeVideoShard(scratch[:videoHeaderSize+len(item.shard)], item.hdr, item.shard)
	}
}

func (s *HostSession) handleFeedback(fb Feedback) {
	nowMicros := monotonicMicros()
	s.cacheMu.Lock()
	target := s.cc.Observe(fb, nowMicros, 60)
	s.lossRate = s.cc.PreFECLoss()
	srtt := s.cc.SRTT()
	loss := s.lossRate
	s.cacheMu.Unlock()

	if fb.DecodeAvgMicros > 0 && fb.DecodeAvgMicros <= 10_000_000 && s.handlers.OnDecode != nil {
		s.handlers.OnDecode(time.Duration(fb.DecodeAvgMicros) * time.Microsecond)
	}
	if s.handlers.OnBitrate != nil {
		s.handlers.OnBitrate(target, srtt, loss)
	}
}

func (s *HostSession) handleMoveInput(pkt []byte) {
	if len(pkt) < 12 {
		return
	}
	seq := binary.BigEndian.Uint64(pkt[2:10])
	jLen := int(binary.BigEndian.Uint16(pkt[10:12]))
	if jLen <= 0 || len(pkt) != 12+jLen {
		return
	}
	s.inputMu.Lock()
	if seq <= s.lastMoveSeq {
		s.inputMu.Unlock()
		return
	}
	s.lastMoveSeq = seq
	raw := append([]byte(nil), pkt[12:12+jLen]...)
	s.inputMu.Unlock()
	if s.handlers.OnMoveInput != nil {
		s.handlers.OnMoveInput(raw)
	}
}

const maxScrollDeltaPerPacket int64 = 10000 // at most 10 steps of ±1000 per packet

func clampedScrollDelta(total, applied int64) int64 {
	if total >= applied {
		diff := uint64(total) - uint64(applied)
		if diff > uint64(maxScrollDeltaPerPacket) {
			return maxScrollDeltaPerPacket
		}
		return int64(diff)
	}
	diff := uint64(applied) - uint64(total)
	if diff > uint64(maxScrollDeltaPerPacket) {
		return -maxScrollDeltaPerPacket
	}
	return -int64(diff)
}

func (s *HostSession) handleScrollInput(pkt []byte) {
	ev, err := decodeScrollPacket(pkt)
	if err != nil || ev.Seq == 0 {
		return
	}
	s.inputMu.Lock()
	if ev.Seq <= s.lastScrollSeq {
		s.inputMu.Unlock()
		return
	}
	s.lastScrollSeq = ev.Seq
	var dx, dy int64
	if !s.hasScrollBaseline {
		// First scroll packet carries its own initial displacement from (0, 0).
		s.hasScrollBaseline = true
		dx = clampedScrollDelta(ev.TotalX, 0)
		dy = clampedScrollDelta(ev.TotalY, 0)
	} else {
		dx = clampedScrollDelta(ev.TotalX, s.appliedScrollX)
		dy = clampedScrollDelta(ev.TotalY, s.appliedScrollY)
	}
	s.appliedScrollX = ev.TotalX
	s.appliedScrollY = ev.TotalY
	s.inputMu.Unlock()

	if (dx != 0 || dy != 0) && s.handlers.OnScroll != nil {
		// Split large cumulative jumps (>1000 after burst recovery) into valid bounded steps.
		for dx != 0 || dy != 0 {
			stepX := int(max(-1000, min(1000, dx)))
			stepY := int(max(-1000, min(1000, dy)))
			dx -= int64(stepX)
			dy -= int64(stepY)
			s.handlers.OnScroll(stepX, stepY, ev.X, ev.Y, ev.DisplayID, ev.DisplayUUID)
		}
	}
}

func (s *HostSession) handleReliableInput(pkt []byte) {
	if len(pkt) < 3 {
		return
	}
	count := int(pkt[2])
	if count <= 0 || count > 8 {
		return
	}
	pos := 3
	var toRun [][]byte

	s.inputMu.Lock()
	for range count {
		if pos+10 > len(pkt) {
			break
		}
		seq := binary.BigEndian.Uint64(pkt[pos : pos+8])
		jLen := int(binary.BigEndian.Uint16(pkt[pos+8 : pos+10]))
		pos += 10
		if jLen <= 0 || pos+jLen > len(pkt) {
			break
		}
		payload := pkt[pos : pos+jLen]
		pos += jLen
		if seq < s.expectedRelSeq {
			continue
		}
		if seq > s.expectedRelSeq+64 {
			continue
		}
		if _, exists := s.pendingReliable[seq]; !exists {
			s.pendingReliable[seq] = append([]byte(nil), payload...)
		}
	}
	for {
		nextPayload, ok := s.pendingReliable[s.expectedRelSeq]
		if !ok {
			break
		}
		delete(s.pendingReliable, s.expectedRelSeq)
		s.expectedRelSeq++
		toRun = append(toRun, nextPayload)
	}
	acked := s.expectedRelSeq - 1
	s.inputMu.Unlock()

	for _, raw := range toRun {
		if s.handlers.OnReliableInput != nil {
			s.handlers.OnReliableInput(raw)
		}
	}
	if acked > 0 {
		var ackPkt [10]byte
		ackPkt[0] = wireMagic
		ackPkt[1] = pktInputAck
		binary.BigEndian.PutUint64(ackPkt[2:10], acked)
		_ = s.writeRaw(ackPkt[:])
	}
}
