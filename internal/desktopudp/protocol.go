package desktopudp

import (
	"encoding/binary"
	"errors"
	"time"
)

const (
	wireMagic byte = 0x4d // 'M'

	pktBind          byte = 0x01
	pktBindAck       byte = 0x02
	pktKeepalive     byte = 0x03
	pktVideoShard    byte = 0x10
	pktNACK          byte = 0x11
	pktPLI           byte = 0x12
	pktFeedback      byte = 0x13
	pktInputMove     byte = 0x20
	pktInputReliable byte = 0x21
	pktInputAck      byte = 0x22
	pktInputScroll   byte = 0x23

	TokenSize        = 16
	MaxFrameBytes    = 2 << 20
	MaxFrameBlocks   = 32
	MaxFrameQueue    = 12 // 12-frame cellular burst queue
	RecentFrameCache = 8  // Recent encoded frames retained on host for fast NACK repair

	FlagKeyFrame uint8 = 1 << 0
	FlagJPEG     uint8 = 1 << 1

	videoHeaderSize    = 26 // 2 (magic+type) + 4 frameID + 4 totalLen + 1 flags + 1 blockIdx + 1 blockCnt + 1 k + 1 m + 1 shardIdx + 2 shardLen + 8 sendMicros
	nackPacketSize     = 22 // 2 + 4 frameID + 1 blockIdx + 1 need + 8 dataMask + 4 parityMask + 2 reserved
	feedbackPacketSize = 30 // 2 + 8 echoMicros + 4 holdMicros + 2 recv + 2 exp + 2 recFrames + 2 dropFrames + 4 gradMicros + 4 decodeMicros
)

var (
	errShortPacket = errors.New("desktopudp: short or malformed packet")
	errFrameTooBig = errors.New("desktopudp: frame exceeds 2 MiB limit")
)

var epochStart = time.Now()

func monotonicMicros() uint64 {
	d := time.Since(epochStart)
	if d <= 0 {
		return 1
	}
	return uint64(d.Microseconds())
}

type videoShardHeader struct {
	frameID      uint32
	totalLen     uint32
	flags        uint8
	blockIdx     uint8
	blockCount   uint8
	dataShards   uint8
	parityShards uint8
	shardIdx     uint8
	shardLen     uint16
	sendMicros   uint64
}

func encodeVideoShardHeader(dst []byte, h videoShardHeader) {
	dst[0] = wireMagic
	dst[1] = pktVideoShard
	binary.BigEndian.PutUint32(dst[2:6], h.frameID)
	binary.BigEndian.PutUint32(dst[6:10], h.totalLen)
	dst[10] = h.flags
	dst[11] = h.blockIdx
	dst[12] = h.blockCount
	dst[13] = h.dataShards
	dst[14] = h.parityShards
	dst[15] = h.shardIdx
	binary.BigEndian.PutUint16(dst[16:18], h.shardLen)
	binary.BigEndian.PutUint64(dst[18:26], h.sendMicros)
}

func decodeVideoShardHeader(pkt []byte) (videoShardHeader, []byte, error) {
	if len(pkt) < videoHeaderSize || pkt[0] != wireMagic || pkt[1] != pktVideoShard {
		return videoShardHeader{}, nil, errShortPacket
	}
	h := videoShardHeader{
		frameID:      binary.BigEndian.Uint32(pkt[2:6]),
		totalLen:     binary.BigEndian.Uint32(pkt[6:10]),
		flags:        pkt[10],
		blockIdx:     pkt[11],
		blockCount:   pkt[12],
		dataShards:   pkt[13],
		parityShards: pkt[14],
		shardIdx:     pkt[15],
		shardLen:     binary.BigEndian.Uint16(pkt[16:18]),
		sendMicros:   binary.BigEndian.Uint64(pkt[18:26]),
	}
	if h.frameID == 0 || h.totalLen == 0 || h.totalLen > MaxFrameBytes ||
		h.blockCount == 0 || h.blockIdx >= h.blockCount ||
		h.dataShards == 0 || h.dataShards > MaxDataShards ||
		h.parityShards > MaxParityShards ||
		int(h.shardIdx) >= int(h.dataShards)+int(h.parityShards) ||
		h.shardLen == 0 || h.shardLen > MaxShardPayload ||
		len(pkt)-videoHeaderSize != int(h.shardLen) {
		return videoShardHeader{}, nil, errShortPacket
	}
	maxBlocks := min(MaxFrameBlocks, (int(h.totalLen)+MaxShardPayload-1)/MaxShardPayload)
	if int(h.blockCount) > maxBlocks {
		return videoShardHeader{}, nil, errShortPacket
	}
	return h, pkt[videoHeaderSize:], nil
}

type nackRequest struct {
	frameID    uint32
	blockIdx   uint8
	need       uint8
	dataMask   uint64 // bit i == 1 means data shard i already received
	parityMask uint32 // bit r == 1 means parity shard r already received
}

func encodeNACK(n nackRequest) [nackPacketSize]byte {
	var b [nackPacketSize]byte
	b[0] = wireMagic
	b[1] = pktNACK
	binary.BigEndian.PutUint32(b[2:6], n.frameID)
	b[6] = n.blockIdx
	b[7] = n.need
	binary.BigEndian.PutUint64(b[8:16], n.dataMask)
	binary.BigEndian.PutUint32(b[16:20], n.parityMask)
	return b
}

func decodeNACK(pkt []byte) (nackRequest, error) {
	if len(pkt) < nackPacketSize || pkt[0] != wireMagic || pkt[1] != pktNACK {
		return nackRequest{}, errShortPacket
	}
	return nackRequest{
		frameID:    binary.BigEndian.Uint32(pkt[2:6]),
		blockIdx:   pkt[6],
		need:       pkt[7],
		dataMask:   binary.BigEndian.Uint64(pkt[8:16]),
		parityMask: binary.BigEndian.Uint32(pkt[16:20]),
	}, nil
}

func encodeFeedback(fb Feedback) [feedbackPacketSize]byte {
	var b [feedbackPacketSize]byte
	b[0] = wireMagic
	b[1] = pktFeedback
	binary.BigEndian.PutUint64(b[2:10], fb.EchoSendMicros)
	binary.BigEndian.PutUint32(b[10:14], fb.HoldMicros)
	binary.BigEndian.PutUint16(b[14:16], fb.RecvShards)
	binary.BigEndian.PutUint16(b[16:18], fb.ExpectedShards)
	binary.BigEndian.PutUint16(b[18:20], fb.RecoveredFrames)
	binary.BigEndian.PutUint16(b[20:22], fb.DroppedFrames)
	binary.BigEndian.PutUint32(b[22:26], uint32(fb.DelayGradientMicros))
	binary.BigEndian.PutUint32(b[26:30], fb.DecodeAvgMicros)
	return b
}

func decodeFeedback(pkt []byte) (Feedback, error) {
	if len(pkt) < feedbackPacketSize || pkt[0] != wireMagic || pkt[1] != pktFeedback {
		return Feedback{}, errShortPacket
	}
	return Feedback{
		EchoSendMicros:      binary.BigEndian.Uint64(pkt[2:10]),
		HoldMicros:          binary.BigEndian.Uint32(pkt[10:14]),
		RecvShards:          binary.BigEndian.Uint16(pkt[14:16]),
		ExpectedShards:      binary.BigEndian.Uint16(pkt[16:18]),
		RecoveredFrames:     binary.BigEndian.Uint16(pkt[18:20]),
		DroppedFrames:       binary.BigEndian.Uint16(pkt[20:22]),
		DelayGradientMicros: int32(binary.BigEndian.Uint32(pkt[22:26])),
		DecodeAvgMicros:     binary.BigEndian.Uint32(pkt[26:30]),
	}, nil
}

// ScrollEvent represents a cumulative 2D scroll state along with the current
// normalized cursor coordinates (X, Y in [0, 1]) and optional target display.
type ScrollEvent struct {
	Seq         uint64
	TotalX      int64
	TotalY      int64
	X           float64
	Y           float64
	DisplayID   uint32
	DisplayUUID string
}

func encodeScrollPacket(ev ScrollEvent) []byte {
	uuidBytes := []byte(ev.DisplayUUID)
	if len(uuidBytes) > 128 {
		uuidBytes = uuidBytes[:128]
	}
	b := make([]byte, 2+8+8+8+8+8+4+1+len(uuidBytes))
	b[0] = wireMagic
	b[1] = pktInputScroll
	binary.BigEndian.PutUint64(b[2:10], ev.Seq)
	binary.BigEndian.PutUint64(b[10:18], uint64(ev.TotalX))
	binary.BigEndian.PutUint64(b[18:26], uint64(ev.TotalY))
	binary.BigEndian.PutUint64(b[26:34], mathFloat64bits(ev.X))
	binary.BigEndian.PutUint64(b[34:42], mathFloat64bits(ev.Y))
	binary.BigEndian.PutUint32(b[42:46], ev.DisplayID)
	b[46] = byte(len(uuidBytes))
	copy(b[47:], uuidBytes)
	return b
}

func decodeScrollPacket(pkt []byte) (ScrollEvent, error) {
	if len(pkt) < 47 || pkt[0] != wireMagic || pkt[1] != pktInputScroll {
		return ScrollEvent{}, errShortPacket
	}
	uLen := int(pkt[46])
	if len(pkt) != 47+uLen {
		return ScrollEvent{}, errShortPacket
	}
	return ScrollEvent{
		Seq:         binary.BigEndian.Uint64(pkt[2:10]),
		TotalX:      int64(binary.BigEndian.Uint64(pkt[10:18])),
		TotalY:      int64(binary.BigEndian.Uint64(pkt[18:26])),
		X:           mathFloat64frombits(binary.BigEndian.Uint64(pkt[26:34])),
		Y:           mathFloat64frombits(binary.BigEndian.Uint64(pkt[34:42])),
		DisplayID:   binary.BigEndian.Uint32(pkt[42:46]),
		DisplayUUID: string(pkt[47 : 47+uLen]),
	}, nil
}
