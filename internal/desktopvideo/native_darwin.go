package desktopvideo

import (
	"fmt"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// CMTime is passed by value to VideoToolbox.
type cmTime struct {
	_     structs.HostLayout
	value int64
	scale int32
	flags uint32
	epoch int64
}

type binding struct {
	name string
	dst  any
}

// Resolve functions and exported CF constants separately. Encoder-only
// constants are never required on iOS.
func bind(symbols ...binding) error {
	for _, s := range symbols {
		p, err := purego.Dlsym(purego.RTLD_DEFAULT, s.name)
		if err != nil || p == 0 {
			return fmt.Errorf("%w: %s", ErrUnsupported, s.name)
		}
		if out, ok := s.dst.(*uintptr); ok {
			*out = **(**uintptr)(unsafe.Pointer(&p))
		} else {
			purego.RegisterFunc(s.dst, p)
		}
	}
	return nil
}

var (
	cfRelease         func(uintptr)
	cfTrue, cfFalse   uintptr
	cvWidth, cvHeight func(uintptr) int
)

var loadCommon = sync.OnceValue(func() error {
	for _, name := range []string{"CoreFoundation", "Foundation", "CoreVideo", "CoreMedia", "VideoToolbox"} {
		path := "/System/Library/Frameworks/" + name + ".framework/" + name
		if _, err := purego.Dlopen(path, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			return fmt.Errorf("%w: %s", ErrUnsupported, name)
		}
	}
	return bind(
		binding{"CFRelease", &cfRelease},
		binding{"kCFBooleanTrue", &cfTrue},
		binding{"kCFBooleanFalse", &cfFalse},
		binding{"CVPixelBufferGetWidth", &cvWidth},
		binding{"CVPixelBufferGetHeight", &cvHeight},
	)
})

func number(value int) uintptr {
	return uintptr(objc.ID(objc.GetClass("NSNumber")).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("initWithInt:"), int32(value)))
}

func dictionary(key, value uintptr) uintptr {
	return uintptr(objc.ID(objc.GetClass("NSDictionary")).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("initWithObjects:forKeys:count:"), &value, &key, uint(1)))
}

func nativeError(op string, status int32) error {
	return fmt.Errorf("desktopvideo: %s (OSStatus %d)", op, status)
}

func validSize(w, h int) bool {
	return w > 0 && h > 0 && w <= maxEdge && h <= maxEdge
}
