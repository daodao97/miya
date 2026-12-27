//go:build darwin && !ios

package desktopcontrol

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"structs"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const virtualName = "Miya"

type physicalSize struct {
	_             structs.HostLayout
	width, height float64
}

var (
	globalQueue                     func(int, uint) uintptr
	setPhysicalSize                 func(objc.ID, objc.SEL, physicalSize)
	newDisplayMode                  func(objc.ID, objc.SEL, uint32, uint32, float64) objc.ID
	displayMirrored                 func(uint32) uint32
	copyDisplayMode                 func(uint32) uintptr
	modePixelWidth, modePixelHeight func(uintptr) int

	activeVirtualMu sync.Mutex
	activeVirtual   = make(map[uint32]objc.ID)
)

// These four CoreGraphics classes are not part of the public SDK. Probe
// every non-public message and its ABI before exposing the experiment.
// This path never instantiates a display or changes the window server.
var loadVirtualDisplay = sync.OnceValue(func() bool {
	if !available() {
		return false
	}
	var method func(objc.ID, objc.SEL) uintptr
	var encoding func(uintptr) string
	for _, symbol := range []struct {
		name string
		fn   any
	}{
		{"class_getInstanceMethod", &method}, {"method_getTypeEncoding", &encoding},
		{"dispatch_get_global_queue", &globalQueue},
		{"objc_msgSend", &setPhysicalSize}, {"objc_msgSend", &newDisplayMode},
		{"CGDisplayIsInMirrorSet", &displayMirrored},
		{"CGDisplayCopyDisplayMode", &copyDisplayMode},
		{"CGDisplayModeGetPixelWidth", &modePixelWidth},
		{"CGDisplayModeGetPixelHeight", &modePixelHeight},
	} {
		p, err := purego.Dlsym(purego.RTLD_DEFAULT, symbol.name)
		if err != nil || p == 0 {
			return false
		}
		purego.RegisterFunc(symbol.fn, p)
	}
	for name, selectors := range map[string]map[string]string{
		"CGVirtualDisplayDescriptor": {
			"setQueue:": "v24@0:8@16", "setName:": "v24@0:8@16",
			"setVendorID:": "v20@0:8I16", "setProductID:": "v20@0:8I16",
			"setSerialNumber:":  "v20@0:8I16",
			"setMaxPixelsWide:": "v20@0:8I16", "setMaxPixelsHigh:": "v20@0:8I16",
			"setSizeInMillimeters:": "v32@0:8{CGSize=dd}16",
		},
		"CGVirtualDisplayMode":     {"initWithWidth:height:refreshRate:": "@32@0:8I16I20d24"},
		"CGVirtualDisplaySettings": {"setHiDPI:": "v20@0:8I16", "setModes:": "v24@0:8@16"},
		"CGVirtualDisplay":         {"initWithDescriptor:": "@24@0:8@16", "displayID": "I16@0:8", "applySettings:": "B24@0:8@16"},
	} {
		cls := class(name)
		if cls == 0 {
			return false
		}
		for selector, want := range selectors {
			m := method(cls, sel(selector))
			if m == 0 || encoding(m) != want {
				return false
			}
		}
	}
	return globalQueue(0, 0) != 0
})

func VirtualDisplayAvailable() bool { return loadVirtualDisplay() }

// virtualConfig returns retained objects. It has no effect on the desktop
// until a CGVirtualDisplay is initialized with the descriptor.
func virtualConfig(width, height int) (objc.ID, objc.ID) {
	mode := newDisplayMode(class("CGVirtualDisplayMode").Send(sel("alloc")), sel("initWithWidth:height:refreshRate:"), uint32(width), uint32(height), 60)
	if mode == 0 {
		return 0, 0
	}
	defer mode.Send(sel("release"))
	settings := class("CGVirtualDisplaySettings").Send(sel("new"))
	desc := class("CGVirtualDisplayDescriptor").Send(sel("new"))
	if desc == 0 || settings == 0 {
		desc.Send(sel("release"))
		settings.Send(sel("release"))
		return 0, 0
	}
	settings.Send(sel("setHiDPI:"), uint32(1))
	settings.Send(sel("setModes:"), class("NSArray").Send(sel("arrayWithObject:"), mode))

	// Distinct serials prevent a new lease inheriting an old display UUID.
	var serial [4]byte
	rand.Read(serial[:])
	desc.Send(sel("setQueue:"), globalQueue(0, 0))
	desc.Send(sel("setName:"), nsString(virtualName))
	desc.Send(sel("setVendorID:"), uint32(0x3539)) // three-letter vendor MIY
	desc.Send(sel("setProductID:"), uint32(1))
	desc.Send(sel("setSerialNumber:"), max(1, binary.NativeEndian.Uint32(serial[:])))
	desc.Send(sel("setMaxPixelsWide:"), uint32(2*width))
	desc.Send(sel("setMaxPixelsHigh:"), uint32(2*height))
	const mmPerPoint = 25.4 / 110
	setPhysicalSize(desc, sel("setSizeInMillimeters:"), physicalSize{width: float64(width) * mmPerPoint, height: float64(height) * mmPerPoint})
	return desc, settings
}

// CreateVirtualDisplay creates a temporary, extended HiDPI desktop. The
// creation context ends with the request. On success the lease owns release.
func CreateVirtualDisplay(ctx context.Context, width, height int) (Display, func(), error) {
	if err := ctx.Err(); err != nil {
		return Display{}, nil, err
	}
	if min(width, height) < 480 || min(width, height) > 900 || max(width, height) > 1920 {
		return Display{}, nil, ErrDisplayUnavailable
	}
	if !VirtualDisplayAvailable() {
		return Display{}, nil, ErrUnsupported
	}
	main := cgMainDisplayID()
	var screen objc.ID
	var id uint32
	withPool(func() {
		desc, settings := virtualConfig(width, height)
		if desc == 0 {
			return
		}
		defer desc.Send(sel("release"))
		defer settings.Send(sel("release"))
		if ctx.Err() != nil {
			return
		}
		maxPixels := uint32(2 * max(width, height))
		desc.Send(sel("setMaxPixelsWide:"), maxPixels)
		desc.Send(sel("setMaxPixelsHigh:"), maxPixels)
		screen = class("CGVirtualDisplay").Send(sel("alloc")).Send(sel("initWithDescriptor:"), desc)
		if screen != 0 && objc.Send[bool](screen, sel("applySettings:"), settings) {
			id = objc.Send[uint32](screen, sel("displayID"))
		}
	})
	release := sync.OnceFunc(func() {
		if id != 0 {
			activeVirtualMu.Lock()
			delete(activeVirtual, id)
			activeVirtualMu.Unlock()
		}
		if screen != 0 {
			withPool(func() { screen.Send(sel("release")) })
		}
	})
	if id == 0 || id == main {
		release()
		if err := ctx.Err(); err != nil {
			return Display{}, nil, err
		}
		return Display{}, nil, ErrDisplayUnavailable
	}
	activeVirtualMu.Lock()
	activeVirtual[id] = screen
	activeVirtualMu.Unlock()
	// WindowServer registers the screen asynchronously. Wait for its actual
	// backing pixels and logical bounds instead of changing any display modes.
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			release()
			return Display{}, nil, ctx.Err()
		}
		if d, ok := virtualReady(id, main, width, height); ok && ctx.Err() == nil {
			return d, release, nil
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

func virtualReady(id, main uint32, width, height int) (Display, bool) {
	if cgMainDisplayID() != main || !cgDisplayIsActive(id) || displayMirrored(id) != 0 {
		return Display{}, false
	}
	b := cgDisplayBounds(id)
	if b.W != float64(width) || b.H != float64(height) {
		return Display{}, false
	}
	// A background host can see the new display bounds before its mode
	// cache knows this ID. The capture delegate also checks the backing
	// scale on the actual frame, before it can be sent to the viewer.
	if mode := copyDisplayMode(id); mode != 0 {
		defer cfRelease(mode)
		if modePixelWidth(mode) != 2*width || modePixelHeight(mode) != 2*height {
			return Display{}, false
		}
	}
	uuid := displayUUID(id)
	return Display{ID: id, UUID: uuid, Name: virtualName, Bounds: Rect{b.X, b.Y, b.W, b.H}, PixelWidth: 2 * width, PixelHeight: 2 * height}, uuid != ""
}

// ResizeVirtualDisplay updates the HiDPI mode of an active virtual display in
// place (keeping its displayID and UUID intact across phone portrait/landscape
// rotations so open macOS windows stay on the phone's virtual desktop).
func ResizeVirtualDisplay(ctx context.Context, id uint32, width, height int) (Display, error) {
	if err := ctx.Err(); err != nil {
		return Display{}, err
	}
	if id == 0 || min(width, height) < 480 || min(width, height) > 900 || max(width, height) > 1920 {
		return Display{}, ErrDisplayUnavailable
	}
	if !VirtualDisplayAvailable() {
		return Display{}, ErrUnsupported
	}
	activeVirtualMu.Lock()
	screen := activeVirtual[id]
	activeVirtualMu.Unlock()
	if screen == 0 {
		return Display{}, ErrDisplayUnavailable
	}
	main := cgMainDisplayID()
	var applied bool
	withPool(func() {
		mode := newDisplayMode(class("CGVirtualDisplayMode").Send(sel("alloc")), sel("initWithWidth:height:refreshRate:"), uint32(width), uint32(height), 60)
		if mode == 0 {
			return
		}
		defer mode.Send(sel("release"))
		settings := class("CGVirtualDisplaySettings").Send(sel("new"))
		if settings == 0 {
			return
		}
		defer settings.Send(sel("release"))
		settings.Send(sel("setHiDPI:"), uint32(1))
		settings.Send(sel("setModes:"), class("NSArray").Send(sel("arrayWithObject:"), mode))
		applied = objc.Send[bool](screen, sel("applySettings:"), settings)
	})
	if !applied {
		return Display{}, ErrDisplayUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return Display{}, ctx.Err()
		}
		if d, ok := virtualReady(id, main, width, height); ok && ctx.Err() == nil {
			return d, nil
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}
