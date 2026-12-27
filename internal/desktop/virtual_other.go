//go:build !darwin || ios

package desktop

import "context"

func VirtualDisplayAvailable() bool { return false }

func CreateVirtualDisplay(context.Context, int, int) (Display, func(), error) {
	return Display{}, nil, Authorize()
}

func ResizeVirtualDisplay(context.Context, uint32, int, int) (Display, error) {
	return Display{}, Authorize()
}
