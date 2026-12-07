package icon

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const MaxPreviewBytes = 128 << 10

// DecodePreview reads the small PNG shared by the host and its clients.
func DecodePreview(data []byte, template bool) *Graphic {
	if len(data) == 0 || len(data) > MaxPreviewBytes {
		return nil
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width > canvas || config.Height > canvas {
		return nil
	}
	pixels, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return &Graphic{Image: pixels, Template: template}
}

// Bitmap gives a cropped project graphic the same visual treatment on each client.
func (g *Graphic) Bitmap(tint s.Color) *ui.Bitmap {
	bounds := g.Image.Bounds()
	side := max(bounds.Dx(), bounds.Dy())
	if g.Template {
		side = (side*16 + 13) / 14
	}
	pixels := image.NewRGBA(image.Rect(0, 0, side, side))
	offset := image.Pt((side-bounds.Dx())/2, (side-bounds.Dy())/2)
	target := image.Rectangle{Min: offset, Max: offset.Add(bounds.Size())}
	if g.Template {
		ink := image.NewUniform(color.NRGBA{R: tint.R, G: tint.G, B: tint.B, A: tint.A})
		draw.DrawMask(pixels, target, ink, image.Point{}, g.Image, bounds.Min, draw.Src)
	} else {
		draw.Draw(pixels, target, g.Image, bounds.Min, draw.Src)
	}
	return ui.NewBitmap(pixels)
}
