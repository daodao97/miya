package mobile

import (
	"math"
	"time"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
)

type desktopFrameQuality struct {
	reduction  int
	fast, slow int
}

var desktopFrameLevels = [...]struct {
	scale   float64
	quality int
}{
	{1, 90},
	{.85, 82},
	{.7, 70},
	{.5, 55},
}

// Apply the caps on the phone too, including for hosts that understand only
// JPEG dimensions and quality. The floating preview has no local cursor.
func (p *MobileDesktopPage) requestFrameOptions(edge, quality int) desktop.FrameOptions {
	if p.DataSaver {
		edge, quality = min(edge, 1280), min(quality, 72)
	}
	return desktop.FrameOptions{
		MaxEdge: edge, Quality: quality, DataSaver: p.DataSaver,
		HideCursor: p.Trackpad && !p.Floating,
	}
}

func (p *MobileDesktopPage) frameOptions() desktop.FrameOptions {
	view, zoom := p.View, max(1, p.Zoom)
	if p.Floating {
		view, zoom = p.float.view, 1
	}
	width, height := desktopFitSize(p.Image, view)
	if width <= 0 || height <= 0 || p.frameScale <= 0 {
		if p.DataSaver || p.Trackpad && !p.Floating {
			return p.requestFrameOptions(control.DefaultStreamMaxEdge, control.DefaultStreamQuality)
		}
		return desktop.FrameOptions{}
	}
	level := desktopFrameLevels[p.frameQuality.reduction]
	pixels := float64(max(width, height)*zoom*p.frameScale) * level.scale
	edge := max(control.MinFrameEdge, min(control.MaxFrameEdge, int(math.Ceil(pixels))))
	return p.requestFrameOptions(edge, level.quality)
}

func (p *MobileDesktopPage) streamFrameOptions() desktop.FrameOptions {
	if p.Floating {
		return desktop.FrameOptions{MaxEdge: 640, Quality: 70, DataSaver: true, HideCursor: false}
	}
	view, zoom := p.View, max(1, p.Zoom)
	scale := p.frameScale
	if scale <= 0 {
		scale = 3
	}
	width, height := desktopFitSize(p.Image, view)
	if width <= 0 || height <= 0 {
		width, height = view.W, view.H
	}
	if width <= 0 || height <= 0 {
		return p.requestFrameOptions(control.DefaultStreamMaxEdge, 90)
	}
	pixels := int(math.Ceil(float64(max(width, height) * zoom * scale)))
	// Keep at least 1920px headroom at 1x so 3x Retina displays avoid >2x
	// downscale aliasing while staying sharp as a pinch begins.
	edge := max(1920, pixels)
	edge = ((edge + 127) / 128) * 128
	edge = max(control.MinFrameEdge, min(control.MaxFrameEdge, edge))
	return p.requestFrameOptions(edge, 90)
}

func (q *desktopFrameQuality) observe(elapsed time.Duration, err error) {
	status := control.Status(err)
	switch {
	case (status == 0 || status == 503) && elapsed >= 650*time.Millisecond:
		q.fast = 0
		q.slow++
		if q.slow >= 2 {
			q.reduction = min(q.reduction+1, len(desktopFrameLevels)-1)
			q.slow = 0
		}
	case err == nil && elapsed < 350*time.Millisecond:
		q.slow = 0
		q.fast++
		// Probe upward more slowly to avoid oscillating on a marginal link.
		if q.fast >= 8 {
			q.reduction = max(q.reduction-1, 0)
			q.fast = 0
		}
	case status != 429 && status != 423:
		q.fast, q.slow = 0, 0
	}
}
