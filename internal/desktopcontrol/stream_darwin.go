//go:build darwin && !ios

package desktopcontrol

import (
	"context"
	"fmt"
	"math"
	"structs"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// The output object and all selectors live for the lifetime of the process.
// Per-session state is removed before releasing the native objects, so late
// callbacks never publish buffers into a replacement session.
var (
	outputs                 sync.Map // objc.ID -> *DisplayStream
	outputClass             objc.Class
	statusKey, scaleKey     objc.ID
	sampleAttachments       func(uintptr, bool) objc.ID
	sampleBufferImage       func(uintptr) uintptr
	retainCF                func(uintptr) uintptr
	pixelWidth, pixelHeight func(uintptr) uint
	pixelCGImage            func(uintptr, uintptr, *objc.ID) int32
)

var loadStream = sync.OnceValue(func() error {
	if err := loadCapture(); err != nil {
		return err
	}
	for _, fw := range []string{"CoreMedia", "CoreVideo", "VideoToolbox"} {
		if _, err := purego.Dlopen("/System/Library/Frameworks/"+fw+".framework/"+fw, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			return err
		}
	}
	for _, b := range []struct {
		name string
		ptr  any
	}{
		{"CMSampleBufferGetSampleAttachmentsArray", &sampleAttachments},
		{"CMSampleBufferGetImageBuffer", &sampleBufferImage},
		{"CFRetain", &retainCF},
		{"CVPixelBufferGetWidth", &pixelWidth},
		{"CVPixelBufferGetHeight", &pixelHeight},
		{"VTCreateCGImageFromCVPixelBuffer", &pixelCGImage},
	} {
		fn, err := purego.Dlsym(purego.RTLD_DEFAULT, b.name)
		if err != nil {
			return err
		}
		purego.RegisterFunc(b.ptr, fn)
	}
	var err error
	if statusKey, err = constID(purego.RTLD_DEFAULT, "SCStreamFrameInfoStatus"); err != nil {
		return err
	}
	if scaleKey, err = constID(purego.RTLD_DEFAULT, "SCStreamFrameInfoScaleFactor"); err != nil {
		return err
	}
	outputClass, err = objc.RegisterClass("MiyaScreenOutput", objc.GetClass("NSObject"), []*objc.Protocol{objc.GetProtocol("SCStreamOutput"), objc.GetProtocol("SCStreamDelegate")}, nil, []objc.MethodDef{
		{Cmd: sel("stream:didOutputSampleBuffer:ofType:"), Fn: screenSample},
		{Cmd: sel("stream:didStopWithError:"), Fn: screenStopped},
	})
	return err
})

type DisplayStream struct {
	alive          time.Time
	display        Display
	output, stream objc.ID
	ready          chan struct{}
	mu             sync.Mutex
	latest         uintptr // retained CVPixelBuffer, never a queue of stale frames
	dirty, closed  bool
	err            error
}

func (s *DisplayStream) Changes() <-chan struct{} { return s.ready }

func (s *DisplayStream) publish(buf uintptr, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.err != nil {
		return
	}
	if s.latest != 0 {
		cfRelease(s.latest)
		s.latest = 0
	}
	if buf != 0 {
		s.latest = retainCF(buf)
	}
	s.err, s.dirty = err, true
	s.alive = time.Now()
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

func screenStopped(id objc.ID, _ objc.SEL, _ objc.ID, e objc.ID) {
	if v, ok := outputs.Load(id); ok {
		v.(*DisplayStream).publish(0, nativeFailure(ErrCapture, e))
	}
}

func screenSample(id objc.ID, _ objc.SEL, _ objc.ID, sample uintptr, kind int) {
	v, ok := outputs.Load(id)
	if !ok || kind != 0 || sample == 0 {
		return
	}
	s := v.(*DisplayStream)
	a := sampleAttachments(sample, false)
	if a == 0 || objc.Send[uint](a, sel("count")) == 0 {
		return
	}
	status := a.Send(sel("objectAtIndex:"), uint(0)).Send(sel("objectForKey:"), statusKey)
	if status == 0 {
		return
	}
	switch objc.Send[int](status, sel("integerValue")) {
	case 0, 4: // complete, started
		if buf := sampleBufferImage(sample); buf != 0 {
			if s.display.VirtualHiDPI {
				scale := a.Send(sel("objectAtIndex:"), uint(0)).Send(sel("objectForKey:"), scaleKey)
				if scale == 0 || objc.Send[float64](scale, sel("doubleValue")) != 2 {
					s.publish(0, ErrDisplayUnavailable)
					return
				}
			}
			s.publish(buf, nil)
		}
	case 1: // idle, no change
		s.mu.Lock()
		s.alive = time.Now()
		s.mu.Unlock()
	default: // blank, suspended or stopped: invalidate even the last buffer
		s.publish(0, ErrCapture)
	}
}

// Use the current SCDisplay, never a numeric ID on its own.
func shareDisplay(ctx context.Context, d Display) (objc.ID, error) {
	type result struct {
		display objc.ID
		err     error
	}
	ch := make(chan result)
	withPool(func() {
		cb := objc.NewBlock(func(_ objc.Block, content, e objc.ID) {
			r := result{err: ErrDisplayUnavailable}
			if content == 0 || e != 0 {
				r.err = nativeFailure(ErrShareableContent, e)
			} else if ctx.Err() == nil && displayMatches(d.ID, d.UUID) {
				ds := content.Send(sel("displays"))
				for i := range objc.Send[uint](ds, sel("count")) {
					v := ds.Send(sel("objectAtIndex:"), i)
					if objc.Send[uint32](v, sel("displayID")) == d.ID {
						r = result{display: v.Send(sel("retain"))}
						break
					}
				}
			}
			select {
			case ch <- r:
			case <-ctx.Done():
				r.display.Send(sel("release"))
			}
		})
		defer cb.Release()
		class("SCShareableContent").Send(sel("getShareableContentExcludingDesktopWindows:onScreenWindowsOnly:completionHandler:"), false, true, cb)
	})
	select {
	case r := <-ch:
		return r.display, r.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

type frameTime struct {
	_         structs.HostLayout
	Value     int64
	Timescale int32
	Flags     uint32
	Epoch     int64
}

func OpenDisplayStream(ctx context.Context, d Display, edge, fps int, hideCursor, video bool) (*DisplayStream, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := loadStream(); err != nil {
		return nil, err
	}
	if !cgPreflightScreenCaptureAccess() {
		return nil, ErrScreenRecording
	}
	display, err := shareDisplay(ctx, d)
	if err != nil {
		return nil, err
	}
	s := &DisplayStream{display: d, ready: make(chan struct{}, 1)}
	started := make(chan error, 1)
	withPool(func() {
		defer display.Send(sel("release"))
		filter := class("SCContentFilter").Send(sel("alloc")).Send(sel("initWithDisplay:excludingWindows:"), display, class("NSArray").Send(sel("array")))
		defer filter.Send(sel("release"))
		config := class("SCStreamConfiguration").Send(sel("new"))
		defer config.Send(sel("release"))
		width, height := objc.Send[int](display, sel("width")), objc.Send[int](display, sel("height"))
		if filter == 0 || config == 0 || width <= 0 || height <= 0 {
			err = ErrCapture
			return
		}
		scale := math.Min(float64(edge)/float64(max(width, height)), captureScale(filter, d))
		config.Send(sel("setWidth:"), uint(max(2, int(float64(width)*scale)&^1)))
		config.Send(sel("setHeight:"), uint(max(2, int(float64(height)*scale)&^1)))
		config.Send(sel("setShowsCursor:"), !hideCursor)
		config.Send(sel("setQueueDepth:"), int(4))
		config.Send(sel("setMinimumFrameInterval:"), frameTime{Value: 1, Timescale: int32(fps), Flags: 1})
		if video {
			config.Send(sel("setPixelFormat:"), uint32(0x34323076))
		} // NV12 video range
		s.output = objc.ID(outputClass).Send(sel("new"))
		s.stream = class("SCStream").Send(sel("alloc")).Send(sel("initWithFilter:configuration:delegate:"), filter, config, s.output)
		outputs.Store(s.output, s)
		var e objc.ID
		if s.stream == 0 || !objc.Send[bool](s.stream, sel("addStreamOutput:type:sampleHandlerQueue:error:"), s.output, int(0), uintptr(0), &e) {
			err = nativeFailure(ErrCapture, e)
			return
		}
		cb := objc.NewBlock(func(_ objc.Block, e objc.ID) {
			if e != 0 {
				started <- nativeFailure(ErrCapture, e)
			} else {
				started <- nil
			}
		})
		defer cb.Release()
		s.stream.Send(sel("startCaptureWithCompletionHandler:"), cb)
	})
	if err == nil {
		select {
		case err = <-started:
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Read invokes encode off the SCStream callback queue. The buffer remains
// valid through this call only. force is used for a final sharp JPEG.
func (s *DisplayStream) Read(ctx context.Context, force bool, encode func(uintptr, int, int, bool) ([]byte, error)) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !displayMatches(s.display.ID, s.display.UUID) {
		return nil, ErrDisplayUnavailable
	}
	if !cgPreflightScreenCaptureAccess() {
		return nil, ErrScreenRecording
	}
	s.mu.Lock()
	if s.latest == 0 && s.err == nil && !s.closed {
		s.mu.Unlock()
		timer := time.NewTimer(1500 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-s.ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return nil, fmt.Errorf("%w: first frame timeout", ErrCapture)
		}
		s.mu.Lock()
	}
	select {
	case <-s.ready:
	default:
	}
	if s.err != nil || s.closed {
		err := s.err
		s.mu.Unlock()
		if err == nil {
			err = ErrCapture
		}
		return nil, err
	}
	// A dead delegate must not keep input enabled indefinitely by renewing
	// the lease from cached pixels. Verify through the snapshot fallback.
	if time.Since(s.alive) > 6*time.Second {
		s.mu.Unlock()
		return nil, ErrCapture
	}
	if !s.dirty && !force {
		s.mu.Unlock()
		return nil, nil
	}
	fresh := s.dirty
	buf := retainCF(s.latest)
	s.dirty = false
	s.mu.Unlock()
	defer cfRelease(buf)
	return encode(buf, int(pixelWidth(buf)), int(pixelHeight(buf)), fresh)
}

func JPEGBuffer(buf uintptr, quality float64) ([]byte, error) {
	var img objc.ID
	if pixelCGImage(buf, 0, &img) != 0 || img == 0 {
		return nil, ErrEncoding
	}
	defer cfRelease(uintptr(img))
	var data []byte
	var err error
	withPool(func() { data, err = jpegImage(img, quality) })
	return data, err
}

func (s *DisplayStream) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.latest != 0 {
		cfRelease(s.latest)
		s.latest = 0
	}
	s.mu.Unlock()
	outputs.Delete(s.output)
	withPool(func() {
		s.stream.Send(sel("stopCaptureWithCompletionHandler:"), uintptr(0))
		s.stream.Send(sel("release"))
		s.output.Send(sel("release"))
	})
}
