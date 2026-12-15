package desktopui

import (
	"context"
	"net/http"
	"time"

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
			frame, hash, err := pictures.Decode(data, opts.Codec != "")
			if err != nil {
				return
			}
			if frame == nil {
				continue
			}
			applied := make(chan struct{})
			apply(func() {
				defer close(applied)
				bitmap := uiruntime.UpdateStreamBitmap(p.image, frame)
				p.receiveFrame(bitmap, hash, false, nil)
			})
			select {
			case <-ctx.Done():
				return
			case <-applied:
			}
		}
	}()
}
