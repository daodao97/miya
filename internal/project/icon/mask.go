package icon

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	nsgosvg "github.com/nsgo-dev/nsgo/image/svg"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const canvas = 128

var scanSlots = make(chan struct{}, 4)

type Graphic struct {
	Image    image.Image
	Template bool
}

// Load returns the first usable candidate, already cropped for a small icon slot.
func Load(ctx context.Context, path, name string) *Graphic {
	select {
	case scanSlots <- struct{}{}:
		defer func() { <-scanSlots }()
	case <-ctx.Done():
		return nil
	}
	root, err := projectRoot(path)
	if err != nil {
		return nil
	}
	defer root.Close()

	if graphic := decodeGraphic(readFile(root, Override, maxSVG, true), ".svg"); graphic != nil {
		return graphic
	}
	for _, item := range candidates(ctx, root, name) {
		if ctx.Err() != nil {
			return nil
		}
		data := readFile(root, item.path, fileLimit(item.path), true)
		if graphic := decodeGraphic(data, strings.ToLower(filepath.Ext(item.path))); graphic != nil {
			return graphic
		}
	}
	return nil
}

// Mask is the monochrome representation understood by older clients.
func (g *Graphic) Mask() *image.Alpha {
	switch pixels := g.Image.(type) {
	case *image.Alpha:
		return pixels
	case *image.RGBA:
		return monochrome(pixels)
	}
	return nil
}

func decodeGraphic(data []byte, extension string) *Graphic {
	if len(data) == 0 {
		return nil
	}
	if extension == ".svg" {
		parsed, err := core.ParseSVG(data)
		if err != nil {
			return nil
		}
		w, h := parsed.Size()
		if !(w > 0 && h > 0) || max(w, h)/min(w, h) > 2.5 {
			return nil
		}
		img, err := nsgosvg.Rasterize(data, canvas, canvas)
		if err != nil || img == nil {
			return nil
		}
		return prepareGraphic(img)
	}
	if extension == ".ico" {
		if picture := decodeICO(data); picture != nil {
			return rasterGraphic(picture)
		}
		return nil
	}
	if extension == ".icns" {
		data = icnsPNG(data)
	}

	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || !validPNGSize(config.Width, config.Height) {
		return nil
	}
	picture, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return rasterGraphic(picture)
}

func rasterGraphic(picture image.Image) *Graphic {
	w, h := picture.Bounds().Dx(), picture.Bounds().Dy()
	if !validPNGSize(w, h) {
		return nil
	}
	scale := float64(canvas) / float64(max(w, h))
	w, h = int(math.Round(float64(w)*scale)), int(math.Round(float64(h)*scale))
	small := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(small, small.Bounds(), picture, picture.Bounds(), draw.Src, nil)
	return prepareGraphic(small)
}

// Modern ICNS files carry PNG pictures at several sizes. Pick the largest
// usable one without relying on the host operating system's decoder.
func icnsPNG(data []byte) []byte {
	if len(data) < 8 || string(data[:4]) != "icns" || uint64(binary.BigEndian.Uint32(data[4:8])) != uint64(len(data)) {
		return nil
	}
	var best []byte
	bestSide := 0
	for offset := 8; offset+8 <= len(data); {
		size := uint64(binary.BigEndian.Uint32(data[offset+4 : offset+8]))
		if size < 8 || size > uint64(len(data)-offset) {
			break
		}
		end := offset + int(size)
		chunk := data[offset+8 : end]
		if config, err := png.DecodeConfig(bytes.NewReader(chunk)); err == nil && validPNGSize(config.Width, config.Height) {
			if side := min(config.Width, config.Height); side > bestSide {
				best, bestSide = chunk, side
			}
		}
		offset = end
	}
	return best
}

func validPNGSize(w, h int) bool {
	return min(w, h) >= 16 && max(w, h) <= 4096 && float64(max(w, h))/float64(min(w, h)) <= 2.5
}

func alphaMask(src *image.RGBA) *image.Alpha {
	mask := image.NewAlpha(src.Bounds())
	for y := range src.Bounds().Dy() {
		for x := range src.Bounds().Dx() {
			mask.Pix[mask.PixOffset(x, y)] = src.RGBAAt(x, y).A
		}
	}
	return mask
}

func prepareGraphic(src *image.RGBA) *Graphic {
	mask := alphaMask(src)
	box, count := maskBounds(mask)
	if !usableShape(box, count) {
		return nil
	}
	if hasDistinctColors(src, box) {
		pixels := image.NewRGBA(image.Rectangle{Max: box.Size()})
		draw.Draw(pixels, pixels.Bounds(), src, box.Min, draw.Src)
		return &Graphic{Image: pixels}
	}
	if solid(mask, box, count) {
		return nil
	}
	return &Graphic{Image: cropMask(mask, box), Template: true}
}

// Use the original artwork when tinting would erase an intentional second
// color or tone, including the foreground on an opaque app-icon background.
func hasDistinctColors(src *image.RGBA, box image.Rectangle) bool {
	var pixels []color.NRGBA
	var channels [3][]uint8
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			rgba := src.RGBAAt(x, y)
			if rgba.A < 192 {
				continue
			}
			pixel := color.NRGBAModel.Convert(rgba).(color.NRGBA)
			pixels = append(pixels, pixel)
			channels[0] = append(channels[0], pixel.R)
			channels[1] = append(channels[1], pixel.G)
			channels[2] = append(channels[2], pixel.B)
		}
	}
	if len(pixels) == 0 {
		return false
	}
	for _, values := range channels {
		slices.Sort(values)
	}
	mid := len(pixels) / 2
	base := color.NRGBA{R: channels[0][mid], G: channels[1][mid], B: channels[2][mid]}
	different := 0
	for _, pixel := range pixels {
		if colorDistance(pixel, base) > 35 {
			different++
		}
	}
	return different >= max(5, len(pixels)/50)
}

func monochrome(src *image.RGBA) *image.Alpha {
	mask := alphaMask(src)
	box, count := maskBounds(mask)
	if box.Empty() {
		return nil
	}
	if solid(mask, box, count) {
		removeBackground(src, mask, box)
		box, count = maskBounds(mask)
	}
	if !usableShape(box, count) || solid(mask, box, count) {
		return nil
	}
	return cropMask(mask, box)
}

func usableShape(box image.Rectangle, count int) bool {
	w, h := box.Dx(), box.Dy()
	return min(w, h) > 0 && max(w, h) >= canvas/4 && count >= 80 && float64(max(w, h))/float64(min(w, h)) <= 2.2
}

func cropMask(mask *image.Alpha, box image.Rectangle) *image.Alpha {
	cropped := image.NewAlpha(image.Rectangle{Max: box.Size()})
	draw.Draw(cropped, cropped.Bounds(), mask, box.Min, draw.Src)
	return cropped
}

func solid(mask *image.Alpha, box image.Rectangle, count int) bool {
	if count*100 <= 72*box.Dx()*box.Dy() {
		return false
	}
	inner := box.Inset(min(box.Dx(), box.Dy()) / 6)
	holes := 0
	for y := inner.Min.Y; y < inner.Max.Y; y++ {
		for x := inner.Min.X; x < inner.Max.X; x++ {
			if mask.AlphaAt(x, y).A < 64 {
				holes++
			}
		}
	}
	return holes*100 < 3*inner.Dx()*inner.Dy()
}

func maskBounds(mask *image.Alpha) (image.Rectangle, int) {
	var box image.Rectangle
	count := 0
	for y := range mask.Bounds().Dy() {
		for x := range mask.Bounds().Dx() {
			if mask.Pix[mask.PixOffset(x, y)] >= 96 {
				box = box.Union(image.Rect(x, y, x+1, y+1))
				count++
			}
		}
	}
	return box, count
}

// An opaque app icon typically has a plate beneath the actual mark. Estimate
// its color from the outer band, then keep pixels that differ from that band.
func removeBackground(src *image.RGBA, mask *image.Alpha, box image.Rectangle) {
	band := max(2, min(box.Dx(), box.Dy())/12)
	inside := box.Inset(band)
	var border []color.NRGBA
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			pixel := src.RGBAAt(x, y)
			if !image.Pt(x, y).In(inside) && pixel.A >= 224 {
				border = append(border, color.NRGBAModel.Convert(pixel).(color.NRGBA))
			}
		}
	}
	if len(border) == 0 {
		return
	}
	channels := [3][]uint8{}
	for _, pixel := range border {
		channels[0] = append(channels[0], pixel.R)
		channels[1] = append(channels[1], pixel.G)
		channels[2] = append(channels[2], pixel.B)
	}
	for _, values := range channels {
		slices.Sort(values)
	}
	background := color.NRGBA{
		R: channels[0][len(border)/2],
		G: channels[1][len(border)/2],
		B: channels[2][len(border)/2],
	}
	distances := make([]float64, len(border))
	for i, pixel := range border {
		distances[i] = colorDistance(pixel, background)
	}
	slices.Sort(distances)
	cut := max(32, distances[len(distances)*4/5]+12)
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			pixel := color.NRGBAModel.Convert(src.RGBAAt(x, y)).(color.NRGBA)
			distance := colorDistance(pixel, background)
			strength := min(1, max(0, (distance-cut)/32))
			mask.Pix[mask.PixOffset(x, y)] = uint8(strength * float64(pixel.A))
		}
	}
}

func colorDistance(a, b color.NRGBA) float64 {
	r, g, blue := float64(a.R)-float64(b.R), float64(a.G)-float64(b.G), float64(a.B)-float64(b.B)
	return math.Sqrt(r*r + g*g + blue*blue)
}
