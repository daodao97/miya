package icon

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"slices"

	"golang.org/x/image/bmp"
)

func decodeICO(data []byte) image.Image {
	le := binary.LittleEndian
	if len(data) < 6 || le.Uint32(data[:4]) != 0x00010000 {
		return nil
	}
	count := int(le.Uint16(data[4:6]))
	if count == 0 || count > 64 || 6+16*count > len(data) {
		return nil
	}
	type frame struct {
		data    []byte
		w, h    int
		quality int
	}
	var frames []frame
	for i := range count {
		entry := data[6+16*i : 6+16*(i+1)]
		w, h := int(entry[0]), int(entry[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		offset, size := uint64(le.Uint32(entry[12:])), uint64(le.Uint32(entry[8:]))
		if offset < uint64(6+16*count) || offset+size > uint64(len(data)) {
			continue
		}
		quality := 64*min(w, h) + min(32, int(le.Uint16(entry[6:8])))
		frames = append(frames, frame{data[offset : offset+size], w, h, quality})
	}
	slices.SortStableFunc(frames, func(a, b frame) int { return b.quality - a.quality })
	for _, frame := range frames {
		config, err := png.DecodeConfig(bytes.NewReader(frame.data))
		if err == nil {
			if config.Width == frame.w && config.Height == frame.h {
				if pixels, err := png.Decode(bytes.NewReader(frame.data)); err == nil {
					return pixels
				}
			}
		} else if pixels := decodeICOBitmap(frame.data, frame.w, frame.h); pixels != nil {
			return pixels
		}
	}
	return nil
}

// ICO stores uncompressed bitmaps without the BMP file header and with a
// separate one-bit transparency mask. Reuse the BMP decoder for the colors.
func decodeICOBitmap(dib []byte, w, h int) image.Image {
	le := binary.LittleEndian
	if len(dib) < 40 || le.Uint32(dib) != 40 || le.Uint32(dib[4:8]) != uint32(w) ||
		le.Uint32(dib[8:12]) != uint32(h*2) || le.Uint16(dib[12:14]) != 1 || le.Uint32(dib[16:20]) != 0 {
		return nil
	}
	bits := int(le.Uint16(dib[14:16]))
	offset := 40
	switch bits {
	case 1, 2, 4, 8:
		colors := le.Uint32(dib[32:36])
		if colors == 0 {
			colors = 1 << bits
		}
		if colors > 1<<bits {
			return nil
		}
		offset += int(colors) * 4
	case 24, 32:
	default:
		return nil
	}
	stride := ((w*bits + 31) / 32) * 4
	end := offset + stride*h
	if end > len(dib) {
		return nil
	}
	file := make([]byte, 14+end)
	copy(file[:2], "BM")
	le.PutUint32(file[2:6], uint32(len(file)))
	le.PutUint32(file[10:14], uint32(14+offset))
	copy(file[14:], dib[:end])
	le.PutUint32(file[22:26], uint32(h))
	pixels, err := bmp.Decode(bytes.NewReader(file))
	if err != nil {
		return nil
	}

	useAlpha := false
	if bits == 32 {
		for i := offset + 3; i < end; i += 4 {
			if dib[i] != 0 {
				useAlpha = true
				break
			}
		}
	}
	maskStride := ((w + 31) / 32) * 4
	hasMask := end+maskStride*h <= len(dib)
	result := image.NewNRGBA(pixels.Bounds())
	for y := range h {
		row := h - 1 - y
		for x := range w {
			pixel := color.NRGBAModel.Convert(pixels.At(x, y)).(color.NRGBA)
			if useAlpha {
				pixel.A = dib[offset+row*stride+x*4+3]
			} else if hasMask && dib[end+row*maskStride+x/8]&(0x80>>uint(x%8)) != 0 {
				pixel.A = 0
			}
			result.SetNRGBA(x, y, pixel)
		}
	}
	return result
}
