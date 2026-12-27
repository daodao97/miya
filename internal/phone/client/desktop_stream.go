package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"image"
	"image/png"
	"math"
	"net/http"
	"time"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/desktopvideo"
	"miya/internal/phone/desktopview"
)

const (
	desktopFirstFrameTimeout = 5 * time.Second
	desktopStreamReadTimeout = 10 * time.Second
	desktopStreamRetries     = 3
)

type desktopStreamState struct {
	failures       int
	noHEVC, noH264 bool
}

func (s desktopStreamState) exhausted() bool { return s.failures > desktopStreamRetries }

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
	p.CursorShape = ""
	if p.streamCancel != nil {
		p.streamCancel()
	}
	p.stream, p.streamCtx, p.streamCancel, p.streamOptsCh = nil, nil, nil, nil
	p.lastStreamOpts = desktop.FrameOptions{}
	p.lastStreamOptsAt = time.Time{}
}

func (p *MobileDesktopPage) streamFrameOptions() desktop.FrameOptions {
	if p.Floating {
		return desktop.FrameOptions{MaxEdge: 640, Quality: 70, DataSaver: true, HideCursor: false}
	}
	edge, quality := control.DefaultStreamMaxEdge, 90
	if p.View.W > 0 && p.View.H > 0 {
		zoom := max(float32(1), p.Zoom)
		pixels := int(math.Ceil(float64(max(p.View.W, p.View.H) * zoom * 3)))
		edge = max(1920, pixels)
		edge = ((edge + 127) / 128) * 128
		edge = max(control.MinFrameEdge, min(control.MaxFrameEdge, edge))
	}
	if p.DataSaver {
		edge, quality = min(edge, 1280), min(quality, 72)
	}
	return desktop.FrameOptions{
		MaxEdge:    edge,
		Quality:    quality,
		DataSaver:  p.DataSaver,
		HideCursor: p.Trackpad && !p.Floating,
	}
}

func (m *Client) SyncDesktopStreamOptions(p *MobileDesktopPage, immediate bool) {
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
	select {
	case <-p.streamOptsCh:
	default:
	}
	select {
	case p.streamOptsCh <- opts:
	default:
	}
}

func (m *Client) DesktopSetDataSaver(p *MobileDesktopPage, on bool) {
	if p == nil || p.DataSaver == on {
		return
	}
	p.DataSaver = on
	path := m.desktopPrefsFile()
	if path != "" {
		go func() { _ = control.WriteDataSaver(path, on) }()
	}
	m.SyncDesktopStreamOptions(p, true)
}

func rasterToFrame(img image.Image) (*desktopview.Frame, []byte, error) {
	b := img.Bounds()
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, nil, err
	}
	data := buf.Bytes()
	return &desktopview.Frame{Data: data, Width: float32(b.Dx()), Height: float32(b.Dy())}, data, nil
}

func (m *Client) desktopStreamLost(p *MobileDesktopPage, err error, failedCodec string, stable bool) {
	p.stopStreaming()
	switch control.Status(err) {
	case http.StatusGone:
		m.DesktopFinish(p, err.Error())
		return
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
		http.StatusMethodNotAllowed, http.StatusUpgradeRequired, http.StatusNotImplemented:
		p.frameStream = false
	default:
		switch failedCodec {
		case desktopvideo.HEVC:
			p.streamState.noHEVC = true
		case desktopvideo.H264:
			p.streamState.noH264 = true
		}
		if stable {
			p.streamState.failures = 0
		}
		p.streamState.failures++
		if !p.streamState.exhausted() {
			p.streamRetryAt = time.Now().Add(time.Second << (p.streamState.failures - 1))
		}
	}
	m.DesktopPoll(p)
}

func (m *Client) startDesktopStream(p *MobileDesktopPage) {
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
	post := func(f func()) {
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
		dial, release := context.WithTimeout(ctx, 8*time.Second)
		stream, err := open(dial, initialOpts)
		release()
		var firstFrame, lastGood time.Time
		var failedCodec string
		defer func() {
			stable := !firstFrame.IsZero() && lastGood.Sub(firstFrame) >= desktopStreamReadTimeout
			post(func() { m.desktopStreamLost(p, err, failedCodec, stable) })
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
					writeCtx, wCancel := context.WithTimeout(optsCtx, 2*time.Second)
					_ = stream.SetOptions(writeCtx, opts)
					wCancel()
				}
			}
		}()
		defer func() { stopOpts(); <-optsDone }()

		var pictures desktopvideo.PictureDecoder
		defer pictures.Close()
		var previous [32]byte
		haveFrame := false
		var decodeTime time.Duration
		var decodedFrames int
		lastReport := time.Now()
		firstDeadline := lastReport.Add(desktopFirstFrameTimeout)

		for ctx.Err() == nil {
			deadline := firstDeadline
			if deadline.IsZero() {
				deadline = time.Now().Add(desktopStreamReadTimeout)
			}
			readCtx, stop := context.WithDeadline(ctx, deadline)
			data, notice, readErr := stream.Receive(readCtx)
			stop()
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
			var frame desktopview.ImageSource
			var frameData []byte
			decodeStart := time.Now()
			if notice == nil {
				lastGood = decodeStart
				if desktopvideo.IsVideo(data) {
					if stream.TakeVideoDiscontinuity() {
						pictures.Close()
					}
					img, hash, decErr := pictures.Decode(data, initialOpts.Codec != "")
					if decErr != nil {
						if stream.HasUDP() && !firstFrame.IsZero() && !desktopvideo.IsKeyFrame(data) {
							stream.RequestKeyFrame()
							continue
						}
						failedCodec = initialOpts.Codec
						err = decErr
						return
					}
					if img == nil {
						continue
					}
					if haveFrame && previous == hash {
						continue
					}
					var encErr error
					frame, frameData, encErr = rasterToFrame(img)
					if encErr != nil {
						err = encErr
						return
					}
					previous, haveFrame = hash, true
				} else {
					hash := sha256.Sum256(data)
					if haveFrame && previous == hash {
						continue
					}
					img, decErr := desktopview.DecodeImage(data)
					if decErr != nil {
						err = decErr
						return
					}
					frame, frameData, previous, haveFrame = img, data, hash, true
				}
				if firstFrame.IsZero() {
					firstFrame = decodeStart
				}
				firstDeadline = time.Time{}
			} else if !notice.Input && notice.Cursor == "" {
				pictures.Close()
				haveFrame = false
				if firstDeadline.IsZero() || notice.Status == http.StatusLocked {
					firstDeadline = time.Now().Add(desktopFirstFrameTimeout)
				}
			}
			applied := make(chan struct{})
			post(func() {
				defer close(applied)
				switch {
				case notice == nil:
					firstBind := p.stream == nil
					p.stream = stream
					m.ReceiveDesktopFrame(p, frameData, frame, false, nil)
					if firstBind {
						m.SyncDesktopStreamOptions(p, true)
					}
				case notice.Cursor != "":
					p.CursorShape = notice.Cursor
				case !notice.Input:
					m.ReceiveDesktopFrame(p, nil, nil, notice.Status == http.StatusLocked, &notice.HTTPError)
				case notice.Status == http.StatusGone:
					m.DesktopFinish(p, notice.Message)
				case notice.Status != http.StatusTooManyRequests:
					p.Status = notice.Message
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
