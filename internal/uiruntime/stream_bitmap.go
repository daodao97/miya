package uiruntime

import (
	"image"

	"github.com/egoist/mygo/ui"

	"miya/internal/desktopvideo"
)

// UpdateStreamBitmap reuses the GPU texture across frames. Call it on the UI
// thread after decoding the JPEG or video frame off-thread.
func UpdateStreamBitmap(old ui.ImageSource, decoded image.Image) *ui.Bitmap {
	bitmap, _ := old.(*ui.Bitmap)
	if frame := streamYUV(decoded); frame != nil {
		if bitmap == nil {
			bitmap = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
		}
		bitmap.UpdateYUV(frame)
		return bitmap
	}
	if bitmap == nil {
		return ui.NewBitmap(decoded)
	}
	bitmap.Update(decoded)
	return bitmap
}

func streamYUV(decoded image.Image) *ui.YUVImage {
	switch yuv := decoded.(type) {
	case *desktopvideo.NV12:
		matrix := ui.BT601
		if yuv.BT709 {
			matrix = ui.BT709
		}
		return &ui.YUVImage{
			Format: ui.NV12, Width: yuv.Width, Height: yuv.Height,
			Planes: yuv.Planes, Strides: yuv.Strides,
			Matrix: matrix, FullRange: yuv.FullRange,
		}
	case *image.YCbCr:
		if yuv.SubsampleRatio == image.YCbCrSubsampleRatio420 {
			return &ui.YUVImage{
				Format: ui.I420, Width: yuv.Rect.Dx(), Height: yuv.Rect.Dy(),
				Planes: [3][]byte{yuv.Y, yuv.Cb, yuv.Cr}, Strides: [3]int{yuv.YStride, yuv.CStride, yuv.CStride},
				Matrix: ui.BT601, FullRange: true,
			}
		}
	}
	return nil
}
