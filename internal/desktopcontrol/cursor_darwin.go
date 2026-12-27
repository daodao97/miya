//go:build darwin && !ios

package desktopcontrol

import (
	"crypto/sha256"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

// Transmit a fixed name only, never an application's custom cursor pixels.
func cursorDigest(cursor objc.ID) [32]byte {
	data := cursor.Send(sel("image")).Send(sel("TIFFRepresentation"))
	size := objc.Send[uint](data, sel("length"))
	if size == 0 || size > 1<<20 {
		return [32]byte{}
	}
	ptr := objc.Send[unsafe.Pointer](data, sel("bytes"))
	if ptr == nil {
		return [32]byte{}
	}
	return sha256.Sum256(unsafe.Slice((*byte)(ptr), size))
}

var cursorNames = sync.OnceValue(func() map[[32]byte]string {
	names := map[[32]byte]string{}
	for selector, shape := range map[string]string{
		"IBeamCursor": "text", "pointingHandCursor": "pointer", "crosshairCursor": "crosshair",
		"resizeLeftRightCursor": "resize-horizontal", "resizeUpDownCursor": "resize-vertical",
	} {
		if digest := cursorDigest(class("NSCursor").Send(sel(selector))); digest != [32]byte{} {
			names[digest] = shape
		}
	}
	return names
})

func CursorShape() string {
	if load() != nil {
		return ""
	}
	var shape string
	withPool(func() {
		c := class("NSCursor")
		if objc.Send[bool](c, sel("respondsToSelector:"), sel("currentSystemCursor")) {
			shape = cursorNames()[cursorDigest(c.Send(sel("currentSystemCursor")))]
		}
	})
	if shape == "" {
		return "default"
	}
	return shape
}
