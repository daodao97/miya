package transfer

import (
	"bytes"
	"image"
	"image/jpeg"
	_ "image/png"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"

	"miya/internal/remote"
)

const (
	// WeakNetworkCompressThreshold triggers client-side downscaling/JPEG
	// recompression for large raw camera photos or Retina PNG screenshots sent
	// over remote/cellular tunnels, shrinking multi-megabyte uploads by 10-40x.
	WeakNetworkCompressThreshold = 1_200_000
	WeakNetworkMaxEdge           = 2048
	WeakNetworkJPEGQuality       = 82
)

// ReadImagesForLink reads message attachments and, when optimizeRemote is true,
// downscales large raster images off the UI thread so weak cellular links do
// not stall uploading 8-10 MB uncompressed screenshots.
func ReadImagesForLink(paths []string, optimizeRemote bool) ([]remote.Image, error) {
	imgs, err := ReadImages(paths)
	if err != nil || !optimizeRemote {
		return imgs, err
	}
	for i := range imgs {
		if IsVideo(imgs[i].Name) || len(imgs[i].Data) < WeakNetworkCompressThreshold {
			continue
		}
		if compressed, name, ok := compressLargeImage(imgs[i].Name, imgs[i].Data); ok {
			imgs[i].Data = compressed
			imgs[i].Name = name
		}
	}
	return imgs, nil
}

func compressLargeImage(name string, raw []byte) ([]byte, string, bool) {
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil || src == nil {
		return nil, "", false
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, "", false
	}
	dstImg := src
	if maxEdge := max(w, h); maxEdge > WeakNetworkMaxEdge {
		scale := float64(WeakNetworkMaxEdge) / float64(maxEdge)
		nw := max(1, int(float64(w)*scale+0.5))
		nh := max(1, int(float64(h)*scale+0.5))
		scaled := image.NewRGBA(image.Rect(0, 0, nw, nh))
		draw.ApproxBiLinear.Scale(scaled, scaled.Bounds(), src, b, draw.Over, nil)
		dstImg = scaled
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dstImg, &jpeg.Options{Quality: WeakNetworkJPEGQuality}); err != nil {
		return nil, "", false
	}
	if out.Len() == 0 || out.Len() >= (len(raw)*4)/5 {
		return nil, "", false
	}
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".jpg" && ext != ".jpeg" {
		base := strings.TrimSuffix(name, filepath.Ext(name))
		if base == "" {
			base = "image"
		}
		name = base + ".jpg"
	}
	return out.Bytes(), name, true
}
