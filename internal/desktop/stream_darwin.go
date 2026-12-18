//go:build darwin && !ios

package desktop

import (
	"context"
	"errors"
	"time"

	dc "miya/internal/desktopcontrol"
	"miya/internal/desktopvideo"
)

// Window leases must always use the exact window ID/PID snapshot path.
// A display stream has no way to extend a window authorization.
func NewFrameSource(display *Display, window *Window) FrameSource {
	if window != nil {
		return nil
	}
	return &liveDisplay{target: display}
}

type liveDisplay struct {
	target      *Display
	native      *dc.DisplayStream
	encoder     *desktopvideo.Encoder
	last        FrameOptions
	jpegOnly    bool
	retryAt     time.Time
	retryDelay  time.Duration
	lastEncoded time.Time
}

func (s *liveDisplay) Close() {
	if s.native != nil {
		s.native.Close()
		s.native = nil
	}
	if s.encoder != nil {
		s.encoder.Close()
		s.encoder = nil
	}
	s.lastEncoded = time.Time{}
}

func (s *liveDisplay) Changes() <-chan struct{} {
	if s.native == nil {
		return nil
	}
	return s.native.Changes()
}

func (s *liveDisplay) Next(ctx context.Context, opts FrameOptions) ([]byte, error) {
	if time.Now().Before(s.retryAt) {
		return CaptureFrame(ctx, s.target, nil, opts)
	}
	if s.jpegOnly {
		opts.Codec = ""
	}
	if opts.MaxEdge != s.last.MaxEdge || opts.HideCursor != s.last.HideCursor || opts.DataSaver != s.last.DataSaver || opts.Codec != s.last.Codec {
		s.Close()
	}
	fps := opts.FPS()
	if s.native == nil {
		var d dc.Display
		if s.target == nil {
			primary, err := displayInfo(Display{})
			if err != nil {
				return nil, err
			}
			d = primary
		} else {
			d = dc.Display{ID: s.target.ID, UUID: s.target.UUID, VirtualHiDPI: s.target.Virtual}
		}
		openCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		stream, err := dc.OpenDisplayStream(openCtx, d, opts.MaxEdge, fps, opts.HideCursor, opts.Codec != "")
		cancel()
		if err != nil {
			return s.poll(ctx, opts, err)
		}
		s.native = stream
	}
	// After motion, sharpen text exactly once without another screen capture.
	refineDelay := 150 * time.Millisecond
	if opts.Codec != "" && !s.jpegOnly {
		refineDelay = 220 * time.Millisecond
	}
	refine := !opts.DataSaver && !s.lastEncoded.IsZero() && time.Since(s.lastEncoded) >= refineDelay
	force := refine || opts.ForceKeyFrame || s.last.Quality != opts.Quality
	s.last = opts
	s.last.ForceKeyFrame = false
	data, err := s.native.Read(ctx, force, func(buf uintptr, width, height int, fresh bool) ([]byte, error) {
		if opts.Codec != "" && !s.jpegOnly {
			bitrate := opts.TargetBitrate
			if bitrate <= 0 {
				bitrate = max(2_500_000, min(18_000_000, width*height*4))
				if opts.DataSaver {
					bitrate = 2_000_000
				}
			}
			var err error
			if s.encoder == nil {
				s.encoder, err = desktopvideo.NewEncoder(opts.Codec, width, height, fps, bitrate)
				if err != nil && opts.Codec == desktopvideo.HEVC {
					s.encoder, err = desktopvideo.NewEncoder(desktopvideo.H264, width, height, fps, bitrate)
				}
			} else {
				encodeBps := bitrate
				if refine && !fresh {
					// Static text sharpening pass: encode a high-detail P-frame instead
					// of injecting a 500 KB full-frame JPEG spike into a video stream.
					encodeBps = min(24_000_000, bitrate*3/2)
				}
				_ = s.encoder.SetBitrate(encodeBps)
			}
			if err == nil && s.encoder != nil {
				key := opts.ForceKeyFrame || (!refine && !s.lastEncoded.IsZero() && time.Since(s.lastEncoded) > 3*time.Second)
				packet, encodeErr := s.encoder.Encode(buf, key)
				if refine && !fresh && s.encoder != nil {
					_ = s.encoder.SetBitrate(bitrate)
				}
				if encodeErr == nil && len(packet) > 0 && len(packet) <= 2<<20 {
					if refine && !fresh {
						s.lastEncoded = time.Time{}
					} else {
						s.lastEncoded = time.Now()
					}
					return packet, nil
				}
				s.encoder.Close()
				s.encoder = nil
			}
			// Encoder failures are local. Keep the existing authenticated stream.
			s.jpegOnly = true
		}
		if refine && !fresh {
			s.lastEncoded = time.Time{}
		}
		return dc.JPEGBuffer(buf, float64(opts.Quality)/100)
	})
	if err != nil {
		return s.poll(ctx, opts, err)
	}
	s.retryAt, s.retryDelay = time.Time{}, 0
	if len(data) > 2<<20 {
		return CaptureFrame(ctx, s.target, nil, opts)
	}
	return data, ctx.Err()
}

func (s *liveDisplay) poll(ctx context.Context, opts FrameOptions, err error) ([]byte, error) {
	s.Close()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, dc.ErrDisplayUnavailable) || errors.Is(err, dc.ErrScreenRecording) {
		return nil, desktopError(err)
	}
	// A suspended or silent delegate may recover without a new lease.
	// Keep serving fresh snapshots while backing off failed stream opens.
	s.retryDelay = min(30*time.Second, max(3*time.Second, 2*s.retryDelay))
	s.retryAt = time.Now().Add(s.retryDelay)
	return CaptureFrame(ctx, s.target, nil, opts)
}

func CursorShape() string { return dc.CursorShape() }
