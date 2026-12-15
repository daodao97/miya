//go:build darwin && !ios

package control

import (
	"context"
	"image"
	"os"
	"slices"
	"testing"
	"time"

	"miya/internal/desktop"
	"miya/internal/desktopvideo"
)

// Changes the system display layout. Only run with explicit permission.
func TestLiveVirtualDisplay(t *testing.T) {
	if os.Getenv("MIYA_DESKTOP_VIRTUAL_PROBE") != "1" {
		t.Skip("opt-in temporary extended display")
	}
	before, err := desktop.Displays()
	if err != nil || len(before) == 0 {
		t.Fatalf("display inventory: %v", err)
	}
	d, token, _, _ := displayTestDesktop(t)
	d.Displays = desktop.Displays
	d.CreateVirtualDisplay = desktop.CreateVirtualDisplay
	d.CaptureFrame = desktop.CaptureFrame
	d.NewFrameSource = desktop.NewFrameSource
	d.Locked = desktop.ScreenLocked
	c := pairedTLS(t, d, token)
	defer c.CloseIdleConnections()
	defer func() {
		d.Revoke(token)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			ds, err := desktop.Displays()
			if err == nil && slices.EqualFunc(before, ds, func(a, b desktop.Display) bool {
				return a.ID == b.ID && a.UUID == b.UUID && a.Main == b.Main && a.Width == b.Width && a.Height == b.Height
			}) {
				t.Log("original display set and main display restored")
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Error("display set changed after revocation")
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	const w, h = 800, 1732
	v, err := c.CreateVirtualDisplay(ctx, w, h)
	if err != nil {
		t.Fatal(err)
	}
	if v.Main || !v.Virtual || v.Width != 2*w || v.Height != 2*h {
		t.Fatalf("unexpected display %dx%d", v.Width, v.Height)
	}
	selected, err := c.SelectDisplay(ctx, v)
	if err != nil || !selected.Virtual || selected.Width != v.Width || selected.Height != v.Height || !sameDesktopDisplay(&v, &selected) {
		t.Fatalf("select: %v", err)
	}
	t.Logf("created %dx%d points, %dx%d pixels, selection reports %dx%d", w, h, v.Width, v.Height, selected.Width, selected.Height)
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	stream, err := c.OpenFrameStreamWithOptions(ctx, desktop.FrameOptions{MaxEdge: 2 * h, Quality: 88, Codec: desktopvideo.HEVC, HideCursor: true})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	packet, notice, err := stream.Receive(ctx)
	if err != nil || notice != nil || !desktopvideo.IsKeyFrame(packet) {
		t.Fatalf("expected key frame: %v %v", notice, err)
	}
	var dec desktopvideo.PictureDecoder
	defer dec.Close()
	img, _, err := dec.Decode(packet, true)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, w*2, h*2) {
		t.Fatalf("decoded bounds: %v", img.Bounds())
	}
	t.Logf("decoded %v", img.Bounds())
}
