package desktopui

import (
	"context"
	"net/http"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktopvideo"
	"miya/internal/uiruntime"
)

func (p *peerDesktop) stopStreaming() {
	if p.streamCancel != nil {
		p.streamCancel()
	}
	p.stream, p.streamCtx, p.streamCancel = nil, nil, nil
}

func (p *peerDesktop) startStreaming() {
	leaseCtx, client := p.ctx, p.client
	display := p.display.ID != 0
	ctx, cancel := context.WithCancel(leaseCtx)
	p.streamCtx, p.streamCancel = ctx, cancel
	p.image = nil
	p.bump()
	apply := func(f func()) {
		p.apply(leaseCtx, func() {
			if p.streamCtx == ctx {
				f()
			}
		})
	}
	go func() {
		defer apply(func() {
			p.stopStreaming()
			p.discardInput()
			p.image = nil
			p.session.FrameStream = false
			p.bump()
			p.poll()
		})
		dialCtx, stop := context.WithTimeout(ctx, 8*time.Second)
		var opts desktop.FrameOptions
		if display {
			if desktopvideo.CanDecode(desktopvideo.HEVC) {
				opts.Codec = desktopvideo.HEVC
			} else if desktopvideo.CanDecode(desktopvideo.H264) {
				opts.Codec = desktopvideo.H264
			}
		}
		stream, err := client.OpenFrameStreamWithOptions(dialCtx, opts)
		stop()
		if err != nil {
			return
		}
		defer stream.Close()
		apply(func() { p.stream = stream })
		var pictures desktopvideo.PictureDecoder
		defer pictures.Close()
		var firstFrame time.Time
		var decodeTime time.Duration
		var decodedFrames int
		lastReport := time.Now()
		for {
			readCtx, done := context.WithTimeout(ctx, 10*time.Second)
			data, notice, err := stream.Receive(readCtx)
			done()
			if err != nil {
				return
			}
			if notice != nil {
				if notice.Heartbeat || notice.Cursor != "" {
					continue
				}
				if !notice.Input {
					pictures.Close()
				}
				apply(func() {
					if notice.Input {
						p.showError(&notice.HTTPError)
					} else if notice.Status == http.StatusLocked {
						p.receiveFrame(nil, [32]byte{}, true, nil)
					} else {
						p.receiveFrame(nil, [32]byte{}, false, &notice.HTTPError)
					}
				})
				continue
			}
			if stream.TakeVideoDiscontinuity() {
				pictures.Close()
			}
			decodeStart := time.Now()
			frame, hash, err := pictures.Decode(data, opts.Codec != "")
			if err != nil {
				if stream.HasUDP() && !firstFrame.IsZero() && desktopvideo.IsVideo(data) && !desktopvideo.IsKeyFrame(data) {
					stream.RequestKeyFrame()
					continue
				}
				return
			}
			if frame == nil {
				continue
			}
			if firstFrame.IsZero() {
				firstFrame = decodeStart
			}
			applied := make(chan struct{})
			apply(func() {
				defer close(applied)
				oldW, oldH := ui.ImageSize(p.image)
				bitmap := uiruntime.UpdateStreamBitmap(p.image, frame)
				newW, newH := ui.ImageSize(bitmap)
				p.receiveFrame(bitmap, hash, false, nil)
				if p.zoom > 1 && (oldW != newW || oldH != newH) {
					p.bumpViewport()
				}
			})
			select {
			case <-ctx.Done():
				return
			case <-applied:
			}
			decodeTime += time.Since(decodeStart)
			decodedFrames++
			if time.Since(lastReport) >= time.Second {
				reportCtx, stopReport := context.WithTimeout(ctx, 2*time.Second)
				reportErr := stream.ReportDecode(reportCtx, decodeTime/time.Duration(decodedFrames))
				stopReport()
				if reportErr != nil {
					return
				}
				lastReport, decodeTime, decodedFrames = time.Now(), 0, 0
			}
		}
	}()
}
