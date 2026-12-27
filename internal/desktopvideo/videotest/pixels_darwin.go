//go:build darwin && !ios

// Package videotest generates CoreVideo buffers for hardware tests.
package videotest

import (
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
)

func coreVideo(t testing.TB) uintptr {
	t.Helper()
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreVideo.framework/CoreVideo", purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { purego.Dlclose(lib) })
	return lib
}

// syntheticBuffer uses only generated pixels; it never needs a screen or TCC.
func syntheticBuffer(t testing.TB, lib uintptr, w, h int, format uint32, fill func(uintptr)) uintptr {
	t.Helper()
	var create func(uintptr, int, int, uint32, uintptr, *uintptr) int32
	var cvLock, cvUnlock func(uintptr, uint) int32
	var cfRelease func(uintptr)
	purego.RegisterLibFunc(&create, lib, "CVPixelBufferCreate")
	purego.RegisterLibFunc(&cvLock, lib, "CVPixelBufferLockBaseAddress")
	purego.RegisterLibFunc(&cvUnlock, lib, "CVPixelBufferUnlockBaseAddress")
	purego.RegisterLibFunc(&cfRelease, lib, "CFRelease")
	var pixel uintptr
	if status := create(0, w, h, format, 0, &pixel); status != 0 {
		t.Fatalf("CVPixelBufferCreate %d", status)
	}
	t.Cleanup(func() { cfRelease(pixel) })
	if status := cvLock(pixel, 0); status != 0 {
		t.Fatal(status)
	}
	defer cvUnlock(pixel, 0)
	fill(pixel)
	return pixel
}

// BGRA generates a two-tone test pattern.
func BGRA(t testing.TB, w, h int, red byte) uintptr {
	lib := coreVideo(t)
	return syntheticBuffer(t, lib, w, h, 0x42475241, func(pixel uintptr) {
		var base func(uintptr) *byte
		var stride func(uintptr) int
		purego.RegisterLibFunc(&base, lib, "CVPixelBufferGetBaseAddress")
		purego.RegisterLibFunc(&stride, lib, "CVPixelBufferGetBytesPerRow")
		row := stride(pixel)
		buf := unsafe.Slice(base(pixel), h*row)
		for y := range h {
			for x := range w {
				i := y*row + 4*x
				buf[i], buf[i+1], buf[i+2], buf[i+3] = 40, 60, red, 255
				if x > w/2 {
					buf[i] = 205
				}
			}
		}
	})
}

// Scroll1080 generates a sequence of eight moving 1080p NV12 frames.
func Scroll1080(t testing.TB) [8]uintptr {
	const w, h = 1920, 1080
	lib := coreVideo(t)
	var cvAddress func(uintptr, int) *byte
	var cvStride, cvRows func(uintptr, int) int
	purego.RegisterLibFunc(&cvAddress, lib, "CVPixelBufferGetBaseAddressOfPlane")
	purego.RegisterLibFunc(&cvStride, lib, "CVPixelBufferGetBytesPerRowOfPlane")
	purego.RegisterLibFunc(&cvRows, lib, "CVPixelBufferGetHeightOfPlane")
	var frames [8]uintptr
	for i := range frames {
		frames[i] = syntheticBuffer(t, lib, w, h, 0x34323076, func(buf uintptr) {
			for plane := range 2 {
				stride := cvStride(buf, plane)
				rows := cvRows(buf, plane)
				data := unsafe.Slice(cvAddress(buf, plane), rows*stride)
				for y := range rows {
					row := data[y*stride:]
					for x := range w {
						row[x] = 128
						if plane == 0 {
							row[x] = 16 + byte((x^(y+7*i))%220)
						}
					}
				}
			}
		})
	}
	return frames
}
