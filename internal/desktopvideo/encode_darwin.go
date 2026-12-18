//go:build darwin && !ios

package desktopvideo

import (
	"encoding/binary"
	"errors"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

type parameterSetFunc func(uintptr, int, **byte, *int, *int, *int32) int32

var (
	vtEncoderCreate     func(uintptr, int32, int32, uint32, uintptr, uintptr, uintptr, uintptr, uintptr, *uintptr) int32
	vtEncoderInvalidate func(uintptr)
	vtSet               func(uintptr, uintptr, uintptr) int32
	vtEncode            func(uintptr, uintptr, cmTime, cmTime, uintptr, uintptr, objc.Block) int32
	vtComplete          func(uintptr, cmTime) int32

	hardwareEncoder, forceKey, realTime, reorder, frameRate, averageBitRate, notSync uintptr

	cmData, cmFormat func(uintptr) uintptr
	cmLength         func(uintptr) int
	cmCopy           func(uintptr, int, int, *byte) int32
	cmAttachments    func(uintptr, bool) uintptr
	cfArrayValue     func(uintptr, int) uintptr
	cfContains       func(uintptr, uintptr) bool
	avcSet, hevcSet  parameterSetFunc
)

var loadEncoder = sync.OnceValue(func() error {
	if err := loadCommon(); err != nil {
		return err
	}
	return bind(
		binding{"VTCompressionSessionCreate", &vtEncoderCreate},
		binding{"VTCompressionSessionInvalidate", &vtEncoderInvalidate},
		binding{"VTCompressionSessionEncodeFrameWithOutputHandler", &vtEncode},
		binding{"VTCompressionSessionCompleteFrames", &vtComplete},
		binding{"VTSessionSetProperty", &vtSet},
		binding{"kVTVideoEncoderSpecification_RequireHardwareAcceleratedVideoEncoder", &hardwareEncoder},
		binding{"kVTEncodeFrameOptionKey_ForceKeyFrame", &forceKey},
		binding{"kVTCompressionPropertyKey_RealTime", &realTime},
		binding{"kVTCompressionPropertyKey_AllowFrameReordering", &reorder},
		binding{"kVTCompressionPropertyKey_ExpectedFrameRate", &frameRate},
		binding{"kVTCompressionPropertyKey_AverageBitRate", &averageBitRate},
		binding{"CMSampleBufferGetDataBuffer", &cmData},
		binding{"CMSampleBufferGetFormatDescription", &cmFormat},
		binding{"CMSampleBufferGetSampleAttachmentsArray", &cmAttachments},
		binding{"kCMSampleAttachmentKey_NotSync", &notSync},
		binding{"CFArrayGetValueAtIndex", &cfArrayValue},
		binding{"CFDictionaryContainsKey", &cfContains},
		binding{"CMBlockBufferGetDataLength", &cmLength},
		binding{"CMBlockBufferCopyDataBytes", &cmCopy},
		binding{"CMVideoFormatDescriptionGetH264ParameterSetAtIndex", &avcSet},
		binding{"CMVideoFormatDescriptionGetHEVCParameterSetAtIndex", &hevcSet},
	)
})

// Encoder belongs to one ordered stream. Serialize calls, including Close.
type Encoder struct {
	session            uintptr
	tag                uint32
	width, height, fps int
	bitrate            int
	index              int64
}

// NewEncoder requires a hardware encoder. The caller can fall back to JPEG if
// the codec, requested size or a hardware session is unavailable.
func NewEncoder(codec string, width, height, fps, bitrate int) (*Encoder, error) {
	tag := fourCC(codec)
	if tag == 0 || !validSize(width, height) || fps < 1 || fps > 120 || bitrate < 1 || bitrate > 1<<30 {
		return nil, ErrUnsupported
	}
	if err := loadEncoder(); err != nil {
		return nil, err
	}
	e := &Encoder{tag: tag, width: width, height: height, fps: fps, bitrate: bitrate}
	spec := dictionary(hardwareEncoder, cfTrue)
	defer cfRelease(spec)
	if status := vtEncoderCreate(0, int32(width), int32(height), tag, spec, 0, 0, 0, 0, &e.session); status != 0 {
		return nil, nativeError("create encoder", status)
	}
	rate, bps := number(fps), number(bitrate)
	defer cfRelease(rate)
	defer cfRelease(bps)
	for _, prop := range [][2]uintptr{{realTime, cfTrue}, {reorder, cfFalse}, {frameRate, rate}, {averageBitRate, bps}} {
		if status := vtSet(e.session, prop[0], prop[1]); status != 0 {
			e.Close()
			return nil, nativeError("configure encoder", status)
		}
	}
	return e, nil
}

func (e *Encoder) Close() {
	if e.session != 0 {
		vtEncoderInvalidate(e.session)
		cfRelease(e.session)
		e.session = 0
	}
}

// SetBitrate updates the live hardware compression target bitrate in place
// without tearing down the VideoToolbox session or forcing an IDR reset.
func (e *Encoder) SetBitrate(bitrate int) error {
	if e == nil || e.session == 0 || bitrate < 1 || bitrate > 1<<30 {
		return ErrUnsupported
	}
	if e.bitrate > 0 {
		diff := bitrate - e.bitrate
		if diff < 0 {
			diff = -diff
		}
		if diff*100 < e.bitrate*6 {
			return nil
		}
	}
	bps := number(bitrate)
	defer cfRelease(bps)
	if status := vtSet(e.session, averageBitRate, bps); status != 0 {
		return nativeError("set encoder bitrate", status)
	}
	e.bitrate = bitrate
	return nil
}

// Encode borrows a CVPixelBuffer until it returns. The encoder has one
// in-flight frame and never queues stale pictures behind a slow viewer.
func (e *Encoder) Encode(pixelBuffer uintptr, forceKeyFrame bool) ([]byte, error) {
	if e.session == 0 || pixelBuffer == 0 || cvWidth(pixelBuffer) != e.width || cvHeight(pixelBuffer) != e.height {
		return nil, errors.New("desktopvideo: invalid encoder or pixel buffer size")
	}
	var props uintptr
	if forceKeyFrame || e.index%int64(10*e.fps) == 0 {
		props = dictionary(forceKey, cfTrue)
		defer cfRelease(props)
	}
	type result struct {
		packet []byte
		err    error
	}
	done := make(chan result, 1)
	handler := objc.NewBlock(func(_ objc.Block, status int32, _ uint32, sample uintptr) {
		if status != 0 || sample == 0 {
			done <- result{err: nativeError("encoded sample", status)}
			return
		}
		packet, err := pack(e.tag, sample)
		done <- result{packet, err}
	})
	defer handler.Release()
	stamp := cmTime{value: e.index, scale: int32(e.fps), flags: 1}
	e.index++
	if status := vtEncode(e.session, pixelBuffer, stamp, cmTime{}, props, 0, handler); status != 0 {
		return nil, nativeError("encode", status)
	}
	// CompleteFrames waits for this exact timestamp, including asynchronous
	// hardware output, without flushing future frames.
	if status := vtComplete(e.session, stamp); status != 0 {
		return nil, nativeError("complete frame", status)
	}
	select {
	case r := <-done:
		if r.err == nil && props != 0 && !IsKeyFrame(r.packet) {
			return nil, errors.New("desktopvideo: encoder did not produce a key frame")
		}
		return r.packet, r.err
	default:
		return nil, errors.New("desktopvideo: encoder dropped frame")
	}
}

func pack(tag uint32, sample uintptr) ([]byte, error) {
	block := cmData(sample)
	if block == 0 {
		return nil, errPacket
	}
	n := cmLength(block)
	if n <= 0 || n > maxPacket-5 {
		return nil, errPacket
	}
	packet := make([]byte, 5, n+256)
	binary.BigEndian.PutUint32(packet, tag)
	attachments := cmAttachments(sample, false)
	if attachments == 0 || !cfContains(cfArrayValue(attachments, 0), notSync) {
		format := cmFormat(sample)
		if format == 0 {
			return nil, errPacket
		}
		get, count := avcSet, 2
		if tag == hvc1 {
			get, count = hevcSet, 3
		}
		packet[4] = byte(count)
		for i := range count {
			var p *byte
			var size, total int
			var length int32
			if status := get(format, i, &p, &size, &total, &length); status != 0 || p == nil || size <= 0 || size > maxPacket-len(packet)-n-4 || length != 4 || total < count {
				return nil, errPacket
			}
			packet = binary.BigEndian.AppendUint32(packet, uint32(size))
			packet = append(packet, unsafe.Slice(p, size)...)
		}
	}
	offset := len(packet)
	packet = append(packet, make([]byte, n)...)
	if status := cmCopy(block, 0, n, &packet[offset]); status != 0 {
		return nil, nativeError("copy sample", status)
	}
	return packet, nil
}
