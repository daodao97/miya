package desktopvideo

import (
	"bytes"
	"image/color"
	"testing"
)

func TestPacketValidation(t *testing.T) {
	avc := []byte("avc1\x02\x00\x00\x00\x01\x67\x00\x00\x00\x01\x68\x00\x00\x00\x01\x65")
	hevc := []byte("hvc1\x03\x00\x00\x00\x02\x40\x01\x00\x00\x00\x02\x42\x01\x00\x00\x00\x02\x44\x01\x00\x00\x00\x02\x26\x01")
	for _, p := range [][]byte{avc, hevc} {
		u, err := unpack(p)
		if err != nil || !IsVideo(p) || !IsKeyFrame(p) || len(u.sets) != int(p[4]) {
			t.Fatalf("bad video classification %x: %v", p, err)
		}
		for n := range len(p) {
			if _, err := unpack(p[:n]); err == nil {
				t.Errorf("accepted %d-byte truncation of %x", n, p)
			}
		}
		delta := append(append(bytes.Clone(p[:4]), 0), u.sample...)
		if _, err := unpack(delta); err != nil || IsKeyFrame(delta) {
			t.Fatalf("bad predicted frame classification %x: %v", delta, err)
		}
	}
	if IsVideo([]byte{255, 216, 255, 224, 0}) || CanDecode("jpeg") {
		t.Fatal("JPEG identified as video")
	}
	for _, bad := range [][]byte{
		[]byte("avc1\x01"), []byte("avc1\x00\xff\xff\xff\xff\x01"), []byte("avc1\x00\x00\x00\x00\x00\x01"),
		append(bytes.Clone(avc), 0), append(bytes.Clone(hevc), make([]byte, maxPacket)...),
	} {
		if _, err := unpack(bad); err == nil {
			t.Errorf("accepted invalid packet of length %d", len(bad))
		}
	}
}

func TestNV12PixelRangeAndStride(t *testing.T) {
	img := &NV12{Width: 3, Height: 3, Strides: [3]int{4, 4}, Planes: [3][]byte{
		{16, 235, 0, 0, 0, 0, 0, 0, 0, 0, 81, 0}, {128, 128, 0, 0, 0, 0, 90, 240},
	}}
	if img.At(0, 0) != (color.RGBA{0, 0, 0, 255}) || img.At(1, 0) != (color.RGBA{255, 255, 255, 255}) || img.At(2, 2) != (color.RGBA{254, 0, 0, 255}) {
		t.Fatalf("incorrect conversion: %v, %v, %v", img.At(0, 0), img.At(1, 0), img.At(2, 2))
	}
	img.BT709, img.FullRange = true, true
	if img.At(0, 0) != (color.RGBA{16, 16, 16, 255}) || img.At(3, 3) != (color.RGBA{}) {
		t.Fatal("incorrect full-range conversion or bounds")
	}
}
