package mobile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"image"
	"image/jpeg"
	"net/http"
	"time"

	"miya/internal/desktop"
	"miya/internal/uiruntime"
)

func (p *MobileDesktopPage) stopStreaming() {
	if p.streamCancel != nil {
		p.streamCancel()
	}
	p.stream, p.streamCtx, p.streamCancel, p.streamOptsCh = nil, nil, nil, nil
	p.lastStreamOpts = desktop.FrameOptions{}
	p.lastStreamOptsAt = time.Time{}
}

func (m *App) syncDesktopStreamOptions(p *MobileDesktopPage, immediate bool) {
	if p == nil || !p.Active || p.Floating || !p.streamOptions || p.stream == nil || p.streamCtx == nil || p.streamOptsCh == nil {
		return
	}
	opts := p.streamFrameOptions()
	if opts == p.lastStreamOpts {
		return
	}
	now := time.Now()
	if !immediate && !p.lastStreamOptsAt.IsZero() && now.Sub(p.lastStreamOptsAt) < 120*time.Millisecond {
		return
	}
	p.lastStreamOpts = opts
	p.lastStreamOptsAt = now
	// Latest-wins single-slot channel preserves strict option ordering so an
	// earlier resolution update can never overtake a newer zoom/resize update.
	select {
	case <-p.streamOptsCh:
	default:
	}
	select {
	case p.streamOptsCh <- opts:
	default:
	}
}

func (m *App) startDesktopStream(p *MobileDesktopPage) {
	ctx, cancel := context.WithCancel(p.Ctx)
	optsCh := make(chan desktop.FrameOptions, 1)
	p.streamCtx, p.streamCancel, p.streamOptsCh = ctx, cancel, optsCh
	initialOpts := p.streamFrameOptions()
	p.lastStreamOpts, p.lastStreamOptsAt = initialOpts, time.Now()
	client, gen := p.Client, p.gen
	apply := func(f func()) {
		if ctx.Err() != nil {
			return
		}
		m.onMain(gen, func() {
			if p.streamCtx == ctx && ctx.Err() == nil && m.DesktopPage == p && p.Active {
				f()
			}
		})
	}
	go func() {
		everConnected := false
		defer apply(func() {
			p.stopStreaming()
			p.Queue = nil
			if !everConnected {
				// Host rejected or does not support streaming: stay on HTTP polling.
				p.Image = nil
				p.frameStream = false
				m.DesktopPoll(p)
				return
			}
			// Transient disconnect after frames already arrived: keep the last
			// frame visible, fall back to polling briefly, and retry streaming.
			p.streamRetryAt = time.Now().Add(2 * time.Second)
			m.DesktopPoll(p)
		})
		dialCtx, stop := context.WithTimeout(ctx, 8*time.Second)
		stream, err := client.OpenFrameStreamWithOptions(dialCtx, initialOpts)
		stop()
		if err != nil {
			return
		}
		defer stream.Close()
		optsDone := make(chan struct{})
		optsCtx, stopOpts := context.WithCancel(ctx)
		go func() {
			defer close(optsDone)
			for {
				select {
				case <-optsCtx.Done():
					return
				case opts := <-optsCh:
					writeCtx, cancel := context.WithTimeout(optsCtx, 2*time.Second)
					_ = stream.SetOptions(writeCtx, opts)
					cancel()
				}
			}
		}()
		defer func() { stopOpts(); <-optsDone }()
		var previousHash [32]byte
		var haveFrame bool
		for {
			readCtx, done := context.WithTimeout(ctx, 10*time.Second)
			data, notice, err := stream.Receive(readCtx)
			done()
			if err != nil {
				return
			}
			var decoded image.Image
			var hash [32]byte
			if notice == nil {
				everConnected = true
				hash = sha256.Sum256(data)
				if haveFrame && hash == previousHash {
					continue
				}
				decoded, err = jpeg.Decode(bytes.NewReader(data))
				if err != nil {
					return
				}
				previousHash, haveFrame = hash, true
			} else if !notice.Input {
				haveFrame = false
			}
			// Backpressure keeps a busy UI from accumulating decoded frames.
			applied := make(chan struct{})
			apply(func() {
				defer close(applied)
				switch {
				case notice == nil:
					firstBind := p.stream == nil
					p.stream = stream
					bitmap := uiruntime.UpdateStreamBitmap(p.Image, decoded)
					m.applyDesktopFrame(p, hash, bitmap, false, nil)
					if firstBind {
						m.syncDesktopStreamOptions(p, true)
					}
				case notice.Input:
					if notice.Status == http.StatusGone {
						m.DesktopFinish(p, notice.Message)
					} else if notice.Status != http.StatusTooManyRequests {
						p.Status = notice.Message
					}
				default:
					m.applyDesktopFrame(p, hash, nil, notice.Status == http.StatusLocked, &notice.HTTPError)
				}
			})
			select {
			case <-ctx.Done():
				return
			case <-applied:
			}
		}
	}()
}
