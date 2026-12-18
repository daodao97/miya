package mobile

import (
	"context"
	"image"
	"net/http"
	"time"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/desktopvideo"
	"miya/internal/uiruntime"
)

const (
	desktopFirstFrameTimeout = 5 * time.Second
	desktopStreamReadTimeout = 10 * time.Second
	desktopStreamRetries     = 3
)

// Keep failures scoped to the current target. A rejected codec must not
// prevent the next attempt from trying a simpler codec or plain JPEG.
type desktopStreamState struct {
	failures       int
	noHEVC, noH264 bool
}

func (s desktopStreamState) exhausted() bool { return s.failures > desktopStreamRetries }

// Never switch transports in the middle of an HTTP gesture. In particular,
// the release at the end of a drag must go out on the same transport.
func (p *MobileDesktopPage) canStartDesktopStream() bool {
	return !p.streamState.exhausted() && (p.streamCtx != nil ||
		!p.Sending && len(p.Queue) == 0 && !p.pointer.active && !p.gesture.active)
}

func (s desktopStreamState) codec() string {
	if !s.noHEVC && desktopvideo.CanDecode(desktopvideo.HEVC) {
		return desktopvideo.HEVC
	}
	if !s.noH264 && desktopvideo.CanDecode(desktopvideo.H264) {
		return desktopvideo.H264
	}
	return ""
}

func (p *MobileDesktopPage) stopStreaming() {
	p.cursorShape = ""
	if p.streamCancel != nil {
		p.streamCancel()
	}
	p.stream, p.streamCtx, p.streamCancel, p.streamOptsCh = nil, nil, nil, nil
	p.lastStreamOpts = desktop.FrameOptions{}
	p.lastStreamOptsAt = time.Time{}
}

func (m *App) syncDesktopStreamOptions(p *MobileDesktopPage, immediate bool) {
	if p == nil || !p.Active || !p.streamOptions || p.stream == nil || p.streamCtx == nil || p.streamOptsCh == nil {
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

// Drop gestures and queued input on loss. Without a fresh frame, even a
// successful HTTP input would act on stale screen content.
func (p *MobileDesktopPage) clearStreamFrame() {
	p.Queue, p.Image, p.ImageHash = nil, nil, [32]byte{}
	p.pointer, p.gesture = desktopPointer{seq: p.pointer.seq + 1}, desktopGesture{}
	p.lastTap, p.Taps, p.modifier = time.Time{}, nil, ""
	p.scrollX, p.scrollY = 0, 0
}

func (m *App) desktopStreamLost(p *MobileDesktopPage, err error, failedCodec string, stable bool) {
	p.stopStreaming()
	p.clearStreamFrame()
	p.pollRecoverStreak = 0
	switch control.Status(err) {
	case http.StatusGone:
		m.DesktopFinish(p, err.Error())
		return
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
		http.StatusMethodNotAllowed, http.StatusUpgradeRequired, http.StatusNotImplemented:
		// Older hosts and leases without stream permission stay on polling.
		p.frameStream = false
	default:
		state := &p.streamState
		switch failedCodec {
		case desktopvideo.HEVC:
			state.noHEVC = true
		case desktopvideo.H264:
			state.noH264 = true
		}
		if stable {
			state.failures = 0
		}
		state.failures++
		if !state.exhausted() {
			p.streamRetryAt = time.Now().Add(time.Second << (state.failures - 1))
		}
	}
	p.Status = tr("Waiting for Mac…")
	m.DesktopPoll(p)
}

func (m *App) applyStreamNotice(p *MobileDesktopPage, notice *control.StreamNotice) {
	switch {
	case notice.Cursor != "":
		p.cursorShape = notice.Cursor
	case notice.Input:
		if notice.Status == http.StatusGone {
			m.DesktopFinish(p, notice.Message)
		} else if notice.Status != http.StatusTooManyRequests {
			p.Status = notice.Message
		}
	default:
		p.clearStreamFrame()
		m.applyDesktopFrame(p, [32]byte{}, nil, notice.Status == http.StatusLocked, &notice.HTTPError)
	}
}

func (m *App) startDesktopStream(p *MobileDesktopPage) {
	ctx, cancel := context.WithCancel(p.Ctx)
	optsCh := make(chan desktop.FrameOptions, 1)
	p.streamCtx, p.streamCancel, p.streamOptsCh = ctx, cancel, optsCh
	initialOpts := p.streamFrameOptions()
	p.lastStreamOpts, p.lastStreamOptsAt = initialOpts, time.Now()
	state, allowVideo := p.streamState, !p.WindowOnly && p.Window.ID == 0
	client, gen := p.Client, p.gen
	open := client.OpenFrameStreamWithOptions
	if allowVideo && p.Conn != nil && p.Conn.Transport() == "lan" && state.failures == 0 {
		open = client.OpenLANFrameStream
	}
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
		if allowVideo {
			initialOpts.Codec = state.codec()
		}
		dialCtx, stop := context.WithTimeout(ctx, 8*time.Second)
		stream, err := open(dialCtx, initialOpts)
		stop()
		var firstFrame, lastGood time.Time
		var failedCodec string
		defer func() {
			// A peer that sends a single frame then immediately drops must
			// still consume its retry budget.
			stable := !firstFrame.IsZero() && lastGood.Sub(firstFrame) >= desktopStreamReadTimeout
			apply(func() { m.desktopStreamLost(p, err, failedCodec, stable) })
		}()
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
		var pictures desktopvideo.PictureDecoder
		defer pictures.Close()
		var decodeTime time.Duration
		var decodedFrames int
		lastReport := time.Now()
		// Cursor and keepalive messages are independent of the picture.
		// Neither may extend the deadline for the first usable frame.
		firstDeadline := lastReport.Add(desktopFirstFrameTimeout)
		for {
			deadline := firstDeadline
			if deadline.IsZero() {
				deadline = time.Now().Add(desktopStreamReadTimeout)
			}
			readCtx, done := context.WithDeadline(ctx, deadline)
			data, notice, readErr := stream.Receive(readCtx)
			done()
			if readErr != nil {
				err = readErr
				return
			}
			if notice != nil && notice.Heartbeat {
				if firstDeadline.IsZero() {
					lastGood = time.Now()
				}
				if notice.Cursor == "" {
					continue
				}
			}
			var decoded image.Image
			var hash [32]byte
			decodeStart := time.Now()
			if notice == nil {
				lastGood = decodeStart
				if stream.TakeVideoDiscontinuity() {
					pictures.Close()
				}
				decoded, hash, err = pictures.Decode(data, initialOpts.Codec != "")
				if err != nil {
					if stream.HasUDP() && !firstFrame.IsZero() && desktopvideo.IsVideo(data) && !desktopvideo.IsKeyFrame(data) {
						stream.RequestKeyFrame()
						err = nil
						continue
					}
					if desktopvideo.IsVideo(data) {
						failedCodec = initialOpts.Codec
					}
					return
				}
				if decoded == nil {
					continue
				}
				if firstFrame.IsZero() {
					firstFrame = decodeStart
				}
				firstDeadline = time.Time{}
			} else if !notice.Input && notice.Cursor == "" {
				pictures.Close()
				// A locked Mac sends explicit status updates instead of
				// pictures. Give it a full first-frame window after unlocking.
				if firstDeadline.IsZero() || notice.Status == http.StatusLocked {
					firstDeadline = time.Now().Add(desktopFirstFrameTimeout)
				}
			}
			// Backpressure keeps a busy UI from accumulating decoded frames.
			applied := make(chan struct{})
			apply(func() {
				defer close(applied)
				if notice != nil {
					m.applyStreamNotice(p, notice)
					return
				}
				firstBind := p.stream == nil
				p.stream = stream
				bitmap := uiruntime.UpdateStreamBitmap(p.Image, decoded)
				m.applyDesktopFrame(p, hash, bitmap, false, nil)
				if firstBind {
					m.syncDesktopStreamOptions(p, true)
				}
			})
			select {
			case <-ctx.Done():
				return
			case <-applied:
			}
			if notice == nil {
				decodeTime += time.Since(decodeStart)
				decodedFrames++
				if time.Since(lastReport) >= time.Second {
					reportCtx, stopReport := context.WithTimeout(ctx, 2*time.Second)
					err = stream.ReportDecode(reportCtx, decodeTime/time.Duration(decodedFrames))
					stopReport()
					if err != nil {
						return
					}
					lastReport, decodeTime, decodedFrames = time.Now(), 0, 0
				}
			}
		}
	}()
}
