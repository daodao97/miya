package transfer

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestReadImagesForLinkDownscalesLargeRemotePhotoAndPreservesLAN(t *testing.T) {
	// Generate an incompressible ~4.5 MB high-resolution noisy PNG image (2200x1500).
	const w, h = 2200, 1500
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var seed uint32 = 0x12345678
	for y := range h {
		for x := range w {
			seed = seed*1664525 + 1013904223
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(seed >> 24),
				G: uint8(seed >> 16),
				B: uint8(seed >> 8),
				A: 255,
			})
		}
	}
	path := filepath.Join(t.TempDir(), "camera-shot.png")
	var rawBuf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&rawBuf, img); err != nil {
		t.Fatal(err)
	}
	if rawBuf.Len() <= WeakNetworkCompressThreshold {
		t.Fatalf("generated test PNG too small: %d bytes", rawBuf.Len())
	}
	if err := os.WriteFile(path, rawBuf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	lanImgs, err := ReadImagesForLink([]string{path}, false)
	if err != nil || len(lanImgs) != 1 {
		t.Fatalf("LAN ReadImagesForLink: %v", err)
	}
	if len(lanImgs[0].Data) != rawBuf.Len() || lanImgs[0].Name != "camera-shot.png" {
		t.Fatalf("LAN altered original attachment: len=%d name=%q", len(lanImgs[0].Data), lanImgs[0].Name)
	}

	remoteImgs, err := ReadImagesForLink([]string{path}, true)
	if err != nil || len(remoteImgs) != 1 {
		t.Fatalf("Remote ReadImagesForLink: %v", err)
	}
	if len(remoteImgs[0].Data) >= rawBuf.Len()/2 || remoteImgs[0].Name != "camera-shot.jpg" {
		t.Fatalf("Remote did not compress oversized PNG: compressed=%d raw=%d name=%q", len(remoteImgs[0].Data), rawBuf.Len(), remoteImgs[0].Name)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(remoteImgs[0].Data))
	if err != nil {
		t.Fatalf("decode compressed image: %v", err)
	}
	if max(cfg.Width, cfg.Height) != WeakNetworkMaxEdge {
		t.Fatalf("compressed dimensions = %dx%d, want maxEdge %d", cfg.Width, cfg.Height, WeakNetworkMaxEdge)
	}
}
