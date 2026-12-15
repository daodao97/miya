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
