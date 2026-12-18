//go:build darwin && !ios

package desktop

import (
	"context"

	dc "miya/internal/desktopcontrol"
)

func VirtualDisplayAvailable() bool { return dc.VirtualDisplayAvailable() }

func CreateVirtualDisplay(ctx context.Context, width, height int) (Display, func(), error) {
	d, release, err := dc.CreateVirtualDisplay(ctx, width, height)
	if err != nil {
		return Display{}, nil, desktopError(err)
	}
	return Display{ID: d.ID, UUID: d.UUID, Name: d.Name, Width: d.PixelWidth, Height: d.PixelHeight, Virtual: true}, release, nil
}

func ResizeVirtualDisplay(ctx context.Context, id uint32, width, height int) (Display, error) {
	d, err := dc.ResizeVirtualDisplay(ctx, id, width, height)
	if err != nil {
		return Display{}, desktopError(err)
	}
	return Display{ID: d.ID, UUID: d.UUID, Name: d.Name, Width: d.PixelWidth, Height: d.PixelHeight, Virtual: true}, nil
}
