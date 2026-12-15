//go:build darwin && !ios

package desktopvideo

import (
	"bytes"
	"image"
	"os"
	"testing"

	"miya/internal/desktopvideo/videotest"
)

func TestVideoToolboxRoundTrip(t *testing.T) {
	if os.Getenv("MIYA_VIDEO_TEST") != "1" {
		t.Skip("set MIYA_VIDEO_TEST=1 to require a hardware encoder and decoder")
	}
	for _, codec := range []string{H264, HEVC} {
		t.Run(codec, func(t *testing.T) {
			if !CanDecode(codec) {
				t.Fatalf("no %s hardware decoder: %v", codec, loadDecoder())
			}
			d := NewDecoder()
			defer d.Close()
			for _, w := range []int{640, 960} {
				e, err := NewEncoder(codec, w, 360, 60, 3_000_000)
				if err != nil {
					t.Fatal(err)
				}
				defer e.Close()
				var first *NV12
				var saved []byte
				for i := range 6 {
					red := byte(128 + i*10)
					pixel := videotest.BGRA(t, w, 360, red)
					force := i == 4
					packet, err := e.Encode(pixel, force)
					if err != nil {
						t.Fatalf("encode %d: %v", i, err)
					}
					t.Logf("%dx360 frame %d %d bytes key=%t", w, i, len(packet), IsKeyFrame(packet))
					if !IsVideo(packet) || IsKeyFrame(packet) != (i == 0 || force) {
						t.Fatalf("unexpected frame %d", i)
					}
					img, err := d.Decode(packet)
					if err != nil {
						t.Fatalf("decode %d: %v", i, err)
					}
					if img.Bounds() != image.Rect(0, 0, w, 360) {
						t.Fatalf("bounds %v", img.Bounds())
					}
					r, g, b, _ := img.At(32, 32).RGBA()
					if delta := int(r>>8) - int(red); delta > 16 || delta < -16 || g>>8 > 82 || b>>8 > 64 {
						t.Fatalf("wrong colors %d %d %d, red want %d", r>>8, g>>8, b>>8, red)
					}
					if i == 0 {
						first = img.(*NV12)
						saved = bytes.Clone(first.Planes[0])
					}
					if !bytes.Equal(first.Planes[0], saved) {
						t.Fatal("previous image was mutated")
					}
					if force || i == 1 {
						fresh := NewDecoder()
						_, err = fresh.Decode(packet)
						fresh.Close()
						if (err == nil) != force {
							t.Fatalf("independent decode: frame %d, err=%v", i, err)
						}
					}
				}
				e.Close()
			}
		})
	}
}

// Exercise the same NV12 input and output formats as a live desktop. The
// timings exclude capture, network transport and drawing.
func BenchmarkVideoToolbox1080p(b *testing.B) {
	const w, h = 1920, 1080
	for _, codec := range []string{H264, HEVC} {
		b.Run(codec, func(b *testing.B) {
			if !CanDecode(codec) {
				b.Skip("hardware decoder unavailable")
			}
			e, err := NewEncoder(codec, w, h, 60, 10_000_000)
			if err != nil {
				b.Skip(err)
			}
			defer e.Close()
			d := NewDecoder()
			defer d.Close()
			frames := videotest.Scroll1080(b)
			b.ReportAllocs()
			var total, bytesSent int
			for b.Loop() {
				packet, err := e.Encode(frames[total%len(frames)], false)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := d.Decode(packet); err != nil {
					b.Fatal(err)
				}
				bytesSent += len(packet)
				total++
			}
			b.ReportMetric(float64(bytesSent)/float64(total), "bytes/frame")
		})
	}
}
