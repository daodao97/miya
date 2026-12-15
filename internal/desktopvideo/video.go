// Package desktopvideo transports one VideoToolbox access unit per ordered
// message. JPEG can be interleaved with video without losing decoder state.
package desktopvideo

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
)

const (
	H264 = "h264"
	HEVC = "hevc"

	avc1 = 0x61766331
	hvc1 = 0x68766331

	maxPacket = 2 << 20
	maxEdge   = 4096
)

var (
	ErrUnsupported = errors.New("desktopvideo: hardware codec unavailable")
	errPacket      = errors.New("desktopvideo: invalid video packet")
)

func fourCC(codec string) uint32 {
	switch codec {
	case H264:
		return avc1
	case HEVC:
		return hvc1
	}
	return 0
}

// The 4-byte codec tag is followed by the parameter set count (zero for
// predicted frames), the parameter sets and the compressed sample. All NAL
// units use a big-endian 4-byte length, just as in a native sample buffer.
func IsVideo(packet []byte) bool {
	if len(packet) < 5 {
		return false
	}
	tag := binary.BigEndian.Uint32(packet)
	return tag == avc1 || tag == hvc1
}

func IsKeyFrame(packet []byte) bool {
	return IsVideo(packet) && packet[4] > 0
}

type accessUnit struct {
	tag    uint32
	sets   [][]byte
	sample []byte
}

func unpack(packet []byte) (accessUnit, error) {
	if !IsVideo(packet) || len(packet) > maxPacket {
		return accessUnit{}, errPacket
	}
	u := accessUnit{tag: binary.BigEndian.Uint32(packet)}
	count := int(packet[4])
	if count != 0 && ((u.tag == avc1 && count != 2) || (u.tag == hvc1 && count != 3)) {
		return accessUnit{}, errPacket
	}
	for p := packet[5:]; len(p) > 0; {
		if len(p) < 5 {
			return accessUnit{}, errPacket
		}
		n := int(binary.BigEndian.Uint32(p))
		if n < 1 || n > len(p)-4 || p[4]&0x80 != 0 || (u.tag == hvc1 && n < 2) {
			return accessUnit{}, errPacket
		}
		if len(u.sets) < count {
			idx := byte(len(u.sets))
			if (u.tag == avc1 && p[4]&31 != 7+idx) || (u.tag == hvc1 && p[4]>>1 != 32+idx) {
				return accessUnit{}, errPacket
			}
			u.sets = append(u.sets, p[4:4+n])
		} else if u.sample == nil {
			u.sample = p
		}
		p = p[4+n:]
	}
	if u.sample == nil {
		return accessUnit{}, errPacket
	}
	return u, nil
}

// NV12 owns both planes. They remain valid when another frame is decoded or
// the decoder is closed. The renderer uploads them directly to the GPU.
type NV12 struct {
	Width, Height    int
	Planes           [3][]byte
	Strides          [3]int
	BT709, FullRange bool
}

func (p *NV12) Bounds() image.Rectangle { return image.Rect(0, 0, p.Width, p.Height) }
func (p *NV12) ColorModel() color.Model { return color.RGBAModel }

func (p *NV12) At(x, y int) color.Color {
	if !image.Pt(x, y).In(p.Bounds()) {
		return color.RGBA{}
	}
	luma := float64(p.Planes[0][y*p.Strides[0]+x])
	i := y/2*p.Strides[1] + (x &^ 1)
	cb, cr := float64(p.Planes[1][i])-128, float64(p.Planes[1][i+1])-128
	if !p.FullRange {
		luma, cb, cr = (luma-16)*(255.0/219), cb*(255.0/224), cr*(255.0/224)
	}
	channel := func(x float64) byte { return byte(min(255, max(0, x+0.5))) }
	if p.BT709 {
		return color.RGBA{channel(luma + 1.5748*cr), channel(luma - 0.187324*cb - 0.468124*cr), channel(luma + 1.8556*cb), 255}
	}
	return color.RGBA{channel(luma + 1.402*cr), channel(luma - 0.344136*cb - 0.714136*cr), channel(luma + 1.772*cb), 255}
}
