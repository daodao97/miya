package uiruntime

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"

	"miya/internal/desktopvideo"
)

func TestStreamBitmapVideoAndStill(t *testing.T) {
	video := &desktopvideo.NV12{
		Width: 3, Height: 3, BT709: true,
		Strides: [3]int{4, 4}, Planes: [3][]byte{make([]byte, 12), make([]byte, 8)},
	}
	frame := streamYUV(video)
	if frame.Format != ui.NV12 || frame.Matrix != ui.BT709 || frame.FullRange || frame.Strides != video.Strides {
		t.Fatalf("unexpected video metadata: %+v", frame)
	}
	for plane := range 2 {
		if &frame.Planes[plane][0] != &video.Planes[plane][0] {
			t.Fatal("video plane copied on UI thread")
		}
	}
	bitmap := UpdateStreamBitmap(nil, video)
	still := image.NewYCbCr(image.Rect(0, 0, 8, 6), image.YCbCrSubsampleRatio420)
	if frame := streamYUV(still); frame.Format != ui.I420 || frame.Matrix != ui.BT601 || !frame.FullRange {
		t.Fatalf("unexpected JPEG metadata: %+v", frame)
	}
	for _, img := range []image.Image{still, video, image.NewRGBA(image.Rect(0, 0, 4, 2)), video} {
		if UpdateStreamBitmap(bitmap, img) != bitmap {
			t.Fatal("bitmap not reused")
		}
		if w, h := bitmap.Size(); w != img.Bounds().Dx() || h != img.Bounds().Dy() {
			t.Fatalf("size=%dx%d, want %v", w, h, img.Bounds())
		}
	}
}
