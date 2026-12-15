//go:build darwin && !ios

package desktopcontrol

import (
	"context"
	"errors"
	"testing"

	"github.com/ebitengine/purego/objc"
)

// Inspect descriptors and modes only. No CGVirtualDisplay is instantiated,
// even when this test runs on macOS with the private classes available.
func TestVirtualDisplayConfig(t *testing.T) {
	if !VirtualDisplayAvailable() {
		t.Skip("virtual display API unavailable")
	}
	withPool(func() {
		for _, size := range [][2]int{{480, 1040}, {1920, 900}} {
			w, h := size[0], size[1]
			desc, settings := virtualConfig(w, h)
			if desc == 0 || settings == 0 {
				t.Fatal("failed to prepare virtual display descriptor")
			}
			defer desc.Send(sel("release"))
			defer settings.Send(sel("release"))
			get := func(o objc.ID, name string) objc.SEL {
				t.Helper()
				s := sel(name)
				if !objc.Send[bool](o, sel("respondsToSelector:"), s) {
					t.Skipf("cannot inspect %s", name)
				}
				return s
			}
			if objc.Send[uint32](desc, get(desc, "serialNumber")) == 0 || objc.Send[uint32](desc, get(desc, "vendorID")) == 0 || desc.Send(get(desc, "queue")) == 0 {
				t.Fatal("missing monitor identity or output queue")
			}
			if int(objc.Send[uint32](desc, get(desc, "maxPixelsWide"))) != w*2 || int(objc.Send[uint32](desc, get(desc, "maxPixelsHigh"))) != h*2 || objc.Send[uint32](settings, get(settings, "hiDPI")) != 1 {
				t.Fatal("incorrect backing pixels")
			}
			mode := settings.Send(get(settings, "modes")).Send(sel("firstObject"))
			if mode == 0 || int(objc.Send[uint32](mode, get(mode, "width"))) != w || int(objc.Send[uint32](mode, get(mode, "height"))) != h || objc.Send[float64](mode, get(mode, "refreshRate")) != 60 {
				t.Fatal("incorrect virtual display mode")
			}
			mm := objc.Send[physicalSize](desc, get(desc, "sizeInMillimeters"))
			if mm.width <= 0 || mm.height <= 0 {
				t.Fatal("missing physical size")
			}
		}
	})
}

func TestVirtualDisplayNoCreationOnInvalidRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, close, err := CreateVirtualDisplay(ctx, 512, 1024); !errors.Is(err, context.Canceled) || close != nil {
		t.Fatal("accepted a cancelled request")
	}
	for _, size := range [][2]int{{479, 1024}, {901, 1080}, {1921, 480}, {-1, 0}} {
		if _, close, err := CreateVirtualDisplay(context.Background(), size[0], size[1]); !errors.Is(err, ErrDisplayUnavailable) || close != nil {
			t.Fatalf("accepted invalid dimensions %v", size)
		}
	}
}
