package desktopvideo

import (
	"bytes"
	"errors"
	"image"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

const (
	videoRange = 0x34323076 // 420v
	fullRange  = 0x34323066 // 420f
)

type dimensions struct {
	_             structs.HostLayout
	width, height int32
}

var (
	vtSupported         func(uint32) bool
	vtDecoderCreate     func(uintptr, uintptr, uintptr, uintptr, uintptr, *uintptr) int32
	vtDecoderInvalidate func(uintptr)
	vtDecode            func(uintptr, uintptr, uint32, uintptr, objc.Block) int32
	cmAVCFormat         func(uintptr, int, **byte, *int, int32, *uintptr) int32
	cmHEVCFormat        func(uintptr, int, **byte, *int, int32, uintptr, *uintptr) int32
	cmDimensions        func(uintptr) dimensions
	cmBlockCreate       func(uintptr, uintptr, int, uintptr, uintptr, int, int, uint32, *uintptr) int32
	cmReplace           func(*byte, uintptr, int, int) int32
	cmSampleCreate      func(uintptr, uintptr, uintptr, int, int, uintptr, int, *int, *uintptr) int32

	hardwareDecoder, formatKey, matrixKey, matrix601 uintptr

	cvFormat         func(uintptr) uint32
	cvLock, cvUnlock func(uintptr, uint) int32
	cvAddress        func(uintptr, int) *byte
	cvStride, cvRows func(uintptr, int) int
	cvAttachment     func(uintptr, uintptr, uintptr) uintptr
	cfEqual          func(uintptr, uintptr) bool
)

var loadDecoder = sync.OnceValue(func() error {
	if err := loadCommon(); err != nil {
		return err
	}
	return bind(
		binding{"VTIsHardwareDecodeSupported", &vtSupported},
		binding{"VTDecompressionSessionCreate", &vtDecoderCreate},
		binding{"VTDecompressionSessionInvalidate", &vtDecoderInvalidate},
		binding{"VTDecompressionSessionDecodeFrameWithOutputHandler", &vtDecode},
		binding{"kVTVideoDecoderSpecification_RequireHardwareAcceleratedVideoDecoder", &hardwareDecoder},
		binding{"CMVideoFormatDescriptionCreateFromH264ParameterSets", &cmAVCFormat},
		binding{"CMVideoFormatDescriptionCreateFromHEVCParameterSets", &cmHEVCFormat},
		binding{"CMVideoFormatDescriptionGetDimensions", &cmDimensions},
		binding{"CMBlockBufferCreateWithMemoryBlock", &cmBlockCreate},
		binding{"CMBlockBufferReplaceDataBytes", &cmReplace},
		binding{"CMSampleBufferCreateReady", &cmSampleCreate},
		binding{"kCVPixelBufferPixelFormatTypeKey", &formatKey},
		binding{"CVPixelBufferGetPixelFormatType", &cvFormat},
		binding{"CVPixelBufferLockBaseAddress", &cvLock},
		binding{"CVPixelBufferUnlockBaseAddress", &cvUnlock},
		binding{"CVPixelBufferGetBaseAddressOfPlane", &cvAddress},
		binding{"CVPixelBufferGetBytesPerRowOfPlane", &cvStride},
		binding{"CVPixelBufferGetHeightOfPlane", &cvRows},
		binding{"CVBufferCopyAttachment", &cvAttachment},
		binding{"kCVImageBufferYCbCrMatrixKey", &matrixKey},
		binding{"kCVImageBufferYCbCrMatrix_ITU_R_601_4", &matrix601},
		binding{"CFEqual", &cfEqual},
	)
})

func CanDecode(codec string) bool {
	tag := fourCC(codec)
	return tag != 0 && loadDecoder() == nil && vtSupported(tag)
}

// Decoder belongs to one ordered stream. Serialize calls, including Close.
type Decoder struct {
	session, format uintptr
	tag             uint32
	header          []byte
}

func NewDecoder() *Decoder { return &Decoder{} }

func (d *Decoder) Close() {
	if d.session != 0 {
		vtDecoderInvalidate(d.session)
		cfRelease(d.session)
	}
	if d.format != 0 {
		cfRelease(d.format)
	}
	*d = Decoder{}
}

func (d *Decoder) configure(u accessUnit, header []byte) error {
	if len(u.sets) == 0 {
		if d.session == 0 || d.tag != u.tag {
			return errors.New("desktopvideo: key frame required")
		}
		return nil
	}
	if bytes.Equal(d.header, header) {
		return nil
	}
	d.Close()
	var pointers [3]*byte
	var sizes [3]int
	for i, p := range u.sets {
		pointers[i] = &p[0]
		sizes[i] = len(p)
	}
	var status int32
	if u.tag == avc1 {
		status = cmAVCFormat(0, len(u.sets), &pointers[0], &sizes[0], 4, &d.format)
	} else {
		status = cmHEVCFormat(0, len(u.sets), &pointers[0], &sizes[0], 4, 0, &d.format)
	}
	if status != 0 {
		return nativeError("format description", status)
	}
	size := cmDimensions(d.format)
	if !validSize(int(size.width), int(size.height)) {
		return errPacket
	}
	spec := dictionary(hardwareDecoder, cfTrue)
	defer cfRelease(spec)
	pixelFormat := number(videoRange)
	defer cfRelease(pixelFormat)
	attrs := dictionary(formatKey, pixelFormat)
	defer cfRelease(attrs)
	if status := vtDecoderCreate(0, d.format, spec, attrs, 0, &d.session); status != 0 {
		return nativeError("create decoder", status)
	}
	d.tag = u.tag
	d.header = bytes.Clone(header)
	return nil
}

func (d *Decoder) Decode(packet []byte) (image.Image, error) {
	img, err := d.decode(packet)
	if err != nil {
		// A missing or damaged reference picture invalidates predicted frames.
		d.Close()
		return nil, err
	}
	return img, nil
}

func (d *Decoder) decode(packet []byte) (*NV12, error) {
	u, err := unpack(packet)
	if err != nil {
		return nil, err
	}
	if err := loadDecoder(); err != nil {
		return nil, err
	}
	if err := d.configure(u, packet[:len(packet)-len(u.sample)]); err != nil {
		return nil, err
	}
	var block, sample uintptr
	n := len(u.sample)
	if status := cmBlockCreate(0, 0, n, 0, 0, 0, n, 1, &block); status != 0 {
		return nil, nativeError("allocate sample", status)
	}
	defer cfRelease(block)
	if status := cmReplace(&u.sample[0], block, 0, n); status != 0 {
		return nil, nativeError("copy sample", status)
	}
	if status := cmSampleCreate(0, block, d.format, 1, 0, 0, 1, &n, &sample); status != 0 {
		return nil, nativeError("create sample", status)
	}
	defer cfRelease(sample)
	type result struct {
		img *NV12
		err error
	}
	done := make(chan result, 1)
	handler := objc.NewBlock(func(_ objc.Block, status int32, _ uint32, pixel uintptr, _, _ cmTime) {
		if status != 0 || pixel == 0 {
			done <- result{err: nativeError("decoded image", status)}
			return
		}
		img, err := copyPicture(pixel)
		done <- result{img, err}
	})
	defer handler.Release()
	// Neither asynchronous nor temporal processing is allowed: VideoToolbox
	// calls the output handler before returning.
	if status := vtDecode(d.session, sample, 0, 0, handler); status != 0 {
		return nil, nativeError("decode", status)
	}
	select {
	case r := <-done:
		return r.img, r.err
	default:
		return nil, errors.New("desktopvideo: decoder dropped frame")
	}
}

func copyPicture(pixel uintptr) (*NV12, error) {
	w, h := cvWidth(pixel), cvHeight(pixel)
	format := cvFormat(pixel)
	if !validSize(w, h) || (format != videoRange && format != fullRange) {
		return nil, errPacket
	}
	if status := cvLock(pixel, 1); status != 0 {
		return nil, nativeError("lock pixel buffer", status)
	}
	defer cvUnlock(pixel, 1)
	img := &NV12{Width: w, Height: h, FullRange: format == fullRange, BT709: true}
	if m := cvAttachment(pixel, matrixKey, 0); m != 0 {
		img.BT709 = !cfEqual(m, matrix601)
		cfRelease(m)
	}
	for plane := range 2 {
		p := cvAddress(pixel, plane)
		stride, rows := cvStride(pixel, plane), cvRows(pixel, plane)
		if p == nil || stride < w || stride > 2*maxEdge || stride%2 != 0 || rows != (h+plane)/(1+plane) {
			return nil, errPacket
		}
		img.Strides[plane] = stride
		img.Planes[plane] = bytes.Clone(unsafe.Slice(p, stride*rows))
	}
	return img, nil
}
