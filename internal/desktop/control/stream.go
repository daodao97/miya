package control

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"miya/internal/desktop"
	"miya/internal/desktoprtc"
	"miya/internal/desktopudp"
	"miya/internal/desktopvideo"
)

// Frames have a bounded receive window. Slow links cannot accumulate seconds
// of screenshots ahead of the viewer, and input travels in the other direction.
const streamFrameCredits = 4

// At 60 Hz four frames cover only 67 ms of Wi-Fi jitter and receiver
// backpressure. Keep the video window below the 30 Hz JPEG window (133 ms).
const videoFrameCredits = 7
const streamTimeout = 5 * time.Second
const streamFrameInterval = time.Second / 30
const streamRefreshInterval = time.Second
const streamProtocol = "miya.frames.v2"

var streamQualityTiers = [...]struct {
	scale         float64
	motionQuality int
	sharpQuality  int
	motionCap     int
	minEdge       int
}{
	{1.00, 84, 90, 2560, 1280},
	{0.82, 78, 85, 1920, 1280},
	{0.65, 70, 78, 1440, 1024},
}

type streamQuality struct {
	level, slow, fast int
}

func (q *streamQuality) observe(wait time.Duration) bool {
	prev := q.level
	if wait >= 180*time.Millisecond {
		q.fast = 0
		q.slow++
		if q.slow >= 4 {
			q.level = min(q.level+1, len(streamQualityTiers)-1)
			q.slow = 0
		}
		return q.level != prev
	}
	if wait < 90*time.Millisecond {
		q.slow = 0
		q.fast++
		if q.fast >= 10 {
			q.level = max(0, q.level-1)
			q.fast = 0
		}
		return q.level != prev
	}
	q.slow, q.fast = 0, 0
	return false
}

func (q *streamQuality) sharpOptions(target desktop.FrameOptions) desktop.FrameOptions {
	tier := streamQualityTiers[q.level]
	reqEdge := target.MaxEdge
	if reqEdge <= 0 {
		reqEdge = DefaultStreamMaxEdge
	}
	reqQuality := target.Quality
	if reqQuality <= 0 {
		reqQuality = DefaultStreamQuality
	}
	if target.DataSaver {
		reqEdge, reqQuality = min(reqEdge, 1280), min(reqQuality, 72)
	}
	scaled := int(math.Round(float64(reqEdge) * tier.scale))
	floor := min(reqEdge, tier.minEdge)
	edge := max(MinFrameEdge, min(MaxFrameEdge, max(floor, scaled)))
	quality := max(50, min(90, min(reqQuality, tier.sharpQuality)))
	target.MaxEdge, target.Quality = edge, quality
	return target
}

func (q *streamQuality) motionOptions(target desktop.FrameOptions) desktop.FrameOptions {
	sharp := q.sharpOptions(target)
	tier := streamQualityTiers[q.level]
	sharp.MaxEdge = min(sharp.MaxEdge, tier.motionCap)
	sharp.Quality = min(sharp.Quality, tier.motionQuality)
	return sharp
}

type streamTarget struct {
	mu       sync.Mutex
	options  desktop.FrameOptions
	bitrate  int
	forceKey bool
	changed  bool
	decode   time.Duration
	reported time.Time
}

func (t *streamTarget) set(opts desktop.FrameOptions) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	opts.Codec = t.options.Codec
	if t.options == opts {
		return false
	}
	t.options = opts
	t.changed = true
	return true
}

func (t *streamTarget) peek() (desktop.FrameOptions, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	opts := t.options
	opts.TargetBitrate = t.bitrate
	opts.ForceKeyFrame = t.forceKey
	return opts, t.changed
}

func (t *streamTarget) take() (desktop.FrameOptions, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	changed := t.changed
	t.changed = false
	opts := t.options
	opts.TargetBitrate = t.bitrate
	opts.ForceKeyFrame = t.forceKey
	return opts, changed
}

func (t *streamTarget) setBitrate(bps int) {
	t.mu.Lock()
	t.bitrate = bps
	t.mu.Unlock()
}

func (t *streamTarget) requestKeyFrame() {
	t.mu.Lock()
	t.forceKey = true
	t.mu.Unlock()
}

func (t *streamTarget) clearKeyFrame() {
	t.mu.Lock()
	t.forceKey = false
	t.mu.Unlock()
}

// Expire old decoder feedback so a slow device can recover after a pause.
func (t *streamTarget) report(elapsed time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.decode, t.reported = elapsed, time.Now()
}

func (t *streamTarget) congestion(fps int) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if time.Since(t.reported) < 2500*time.Millisecond && t.decode > time.Second/time.Duration(fps) {
		return 180 * time.Millisecond
	}
	return 0
}

func parseStreamOptions(raw []byte) (desktop.FrameOptions, bool) {
	fields := strings.Fields(string(raw))
	var opts desktop.FrameOptions
	switch len(fields) {
	case 2: // legacy client
	case 4:
		var hideErr, saverErr error
		opts.HideCursor, hideErr = strconv.ParseBool(fields[2])
		opts.DataSaver, saverErr = strconv.ParseBool(fields[3])
		if hideErr != nil || saverErr != nil {
			return desktop.FrameOptions{}, false
		}
	default:
		return desktop.FrameOptions{}, false
	}
	edge, edgeErr := strconv.Atoi(fields[0])
	quality, qualityErr := strconv.Atoi(fields[1])
	if edgeErr != nil || qualityErr != nil || edge < MinFrameEdge || edge > MaxFrameEdge || quality < 50 || quality > 90 {
		return desktop.FrameOptions{}, false
	}
	opts.MaxEdge, opts.Quality = edge, quality
	return opts, true
}

type StreamNotice struct {
	HTTPError
	Input       bool   `json:"input,omitempty"`
	Heartbeat   bool   `json:"heartbeat,omitempty"`
	Cursor      string `json:"cursor,omitempty"`
	UDPFallback bool   `json:"udpFallback,omitempty"`
}

// Called under Server.mu whenever a target changes.
func (l *desktopLease) cancelStream() {
	if l.streamCancel != nil {
		l.streamCancel()
		l.streamCancel = nil
	}
}

func (d *Server) serveStream(w http.ResponseWriter, r *http.Request, l *desktopLease) {
	d.mu.Lock()
	if d.valid(l.token) != l || !l.active || !l.pick || d.CaptureFrame == nil {
		d.mu.Unlock()
		http.Error(w, "Desktop stream unavailable", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(l.ctx, cancel)()
	l.cancelStream()
	d.releaseDragLocked(l)
	l.streamCancel, l.streamCtx = cancel, ctx
	window, display := l.window, l.display
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if l.streamCtx == ctx {
			d.releaseDragLocked(l)
			l.streamCtx, l.streamCancel = nil, nil
		}
	}()
	initialOpts := desktop.FrameOptions{MaxEdge: DefaultStreamMaxEdge, Quality: DefaultStreamQuality}
	if parsed, ok := frameOptions(r.URL.Query()); ok && parsed.MaxEdge > 0 {
		initialOpts = parsed
	}
	target := &streamTarget{options: initialOpts}
	wake := make(chan struct{}, 1)

	protocols, sockets := d.streamProtocols(r, window == nil)
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: protocols})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	var peer *desktoprtc.Peer
	if conn.Subprotocol() == rtcProtocol {
		peer, err = connectMedia(ctx, conn, sockets, true)
		if err != nil {
			return
		}
		defer peer.Close()
	}
	modern := conn.Subprotocol() != ""
	if codec := r.URL.Query().Get("codec"); modern && window == nil && (codec == desktopvideo.H264 || codec == desktopvideo.HEVC) {
		target.options.Codec = codec
	}
	var udpHost *desktopudp.HostSession
	var closeUDPHost func()
	if conn.Subprotocol() == udpProtocol {
		udpHost, closeUDPHost, err = d.connectUDPHost(ctx, conn, l, display, window, target, wake, cancel)
		if err != nil {
			return
		}
		defer func() {
			if closeUDPHost != nil {
				closeUDPHost()
			}
		}()
	}
	var source desktop.FrameSource
	if window == nil && d.NewFrameSource != nil {
		source = d.NewFrameSource(display, window)
	}
	if source != nil {
		defer source.Close()
	}
	conn.SetReadLimit(32 << 10)
	windowSize := streamFrameCredits
	if source != nil && target.options.Codec != "" && !target.options.DataSaver {
		windowSize = videoFrameCredits
	}
	credits := make(chan struct{}, windowSize)
	for range windowSize {
		credits <- struct{}{}
	}
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		defer cancel()
		d.readStreamInput(ctx, conn, l, display, window, credits, target, wake)
	}()
	defer func() { cancel(); <-readerDone }()

	metricsRoute := "websocket"
	if udpHost != nil {
		metricsRoute = "udp-fec"
	} else if peer != nil {
		metricsRoute = "webrtc"
	}
	metrics := newStreamMetrics(metricsRoute)
	var profile streamQuality
	var lastData []byte
	var lastHash [32]byte
	var lastSent, lastChange time.Time
	var motion bool
	var changes int
	var cursor string
	var lastCursorRead time.Time
	creditTimer := time.NewTimer(streamTimeout)
	defer creditTimer.Stop()
	for ctx.Err() == nil {
		waiting := time.Now()
		creditTimer.Reset(streamTimeout)
		select {
		case <-ctx.Done():
			return
		case <-creditTimer.C:
			return
		case <-credits:
			creditTimer.Stop()
		}
		started := time.Now()
		drainStreamWake(wake)
		req, changed := target.take()
		if changed {
			motion, changes = false, 0
			cursor = ""
			configureUDPHostBounds(udpHost, req.DataSaver)
		}
		if udpHost != nil && !udpHost.Healthy(udpHealthTimeout) {
			if closeUDPHost != nil {
				closeUDPHost()
				closeUDPHost = nil
			}
			udpHost = nil
			target.setBitrate(0)
			target.requestKeyFrame()
			req, _ = target.take()
			for range windowSize {
				returnStreamCredit(credits)
			}
			if !writeNotice(ctx, conn, StreamNotice{UDPFallback: true}) {
				return
			}
		}
		sharp := profile.sharpOptions(req)
		opts := sharp
		if motion {
			opts = profile.motionOptions(req)
		}
		fps := opts.FPS()
		interval := time.Second / time.Duration(fps)
		if !d.work.TryLock() {
			returnStreamCredit(credits)
			if !waitStreamOrWake(ctx, interval, wake, nil) {
				return
			}
			continue
		}
		data, locked, failure := d.captureStreamFrame(ctx, l, display, window, opts, source)
		d.work.Unlock()
		if ctx.Err() != nil {
			return
		}
		if locked || failure != nil {
			d.mu.Lock()
			if l.streamCtx == ctx {
				l.capturedAt = time.Time{}
				d.releaseDragLocked(l)
			}
			d.mu.Unlock()
			// Never reuse pixels or delta references across a lock or capture failure.
			if source != nil {
				source.Close()
			}
			lastData, lastSent = nil, time.Time{}
			motion, changes = false, 0
			returnStreamCredit(credits)
			if locked {
				failure = &HTTPError{Status: http.StatusLocked}
			}
			if !writeStreamNotice(ctx, conn, *failure, false) || failure.Status == 409 || failure.Status == 410 {
				return
			}
			if !Wait(ctx, 750*time.Millisecond) {
				return
			}
			continue
		}
		video := desktopvideo.IsVideo(data)
		var hash [32]byte
		if len(data) > 0 && !video {
			hash = sha256.Sum256(data)
		}
		fresh := len(data) > 0 && (opts.ForceKeyFrame || video || lastData == nil || hash != lastHash)
		var ready <-chan struct{}
		if fresh {
			if opts.ForceKeyFrame {
				target.clearKeyFrame()
			}
			writeStart := time.Now()
			var err error
			if udpHost != nil {
				writeCtx, stop := context.WithTimeout(ctx, streamTimeout)
				err = udpHost.SendFrame(writeCtx, data, desktopvideo.IsKeyFrame(data), !video)
				stop()
				if err == nil {
					returnStreamCredit(credits)
				} else {
					// Seamlessly fall back to WebSocket if UDP socket closed mid-stream.
					if closeUDPHost != nil {
						closeUDPHost()
						closeUDPHost = nil
					}
					udpHost = nil
					target.setBitrate(0)
					for range windowSize {
						returnStreamCredit(credits)
					}
					if !writeNotice(ctx, conn, StreamNotice{UDPFallback: true}) {
						return
					}
					writeCtx2, stop2 := context.WithTimeout(ctx, streamTimeout)
					err = writeFrame(writeCtx2, conn, peer, data)
					stop2()
				}
			} else {
				writeCtx, stop := context.WithTimeout(ctx, streamTimeout)
				err = writeFrame(writeCtx, conn, peer, data)
				stop()
			}
			if err != nil {
				return
			}
			now := time.Now()
			lastData, lastHash, lastSent, lastChange = data, hash, now, now
			metrics.record(len(data), writeStart.Sub(started), now.Sub(writeStart), target)
			if video {
				// The encoder keeps a stable size across motion/idle transitions.
				motion, changes = false, 0
			} else if !motion {
				changes++
				motion = changes >= 3 && profile.motionOptions(req) != sharp
			}
			profile.observe(max(started.Sub(waiting), now.Sub(writeStart), target.congestion(fps)))
		} else {
			changes = 0
			if lastData != nil && time.Since(lastSent) >= streamRefreshInterval {
				if modern {
					if !writeNotice(ctx, conn, StreamNotice{Heartbeat: true}) {
						return
					}
					if udpHost != nil {
						returnStreamCredit(credits)
					}
				} else {
					writeCtx, stop := context.WithTimeout(ctx, streamTimeout)
					err := conn.Write(writeCtx, websocket.MessageBinary, lastData)
					stop()
					if err != nil {
						return
					}
				}
				lastSent = time.Now()
			} else {
				returnStreamCredit(credits)
			}
			if motion && time.Since(lastChange) >= 100*time.Millisecond {
				// Re-encode the latest held buffer once at text quality.
				motion = false
				continue
			}
			if source != nil {
				ready = source.Changes()
			}
			if !motion && ready != nil {
				// New native buffers wake us immediately. Still check lease, lock,
				// capture health and display identity even when nothing changes.
				interval = streamRefreshInterval
			} else if !motion && time.Since(lastChange) > 500*time.Millisecond {
				interval = 250 * time.Millisecond
			}
			if !lastSent.IsZero() {
				interval = min(interval, lastSent.Add(streamRefreshInterval).Sub(started))
			}
		}
		// Native capture already enforces its frame interval. Avoid a second
		// timer racing the next buffer and halving the effective frame rate.
		if source != nil && source.Changes() != nil && lastData != nil && desktopvideo.IsVideo(lastData) {
			ready = source.Changes()
			interval = lastSent.Add(streamRefreshInterval).Sub(started)
			if !opts.DataSaver && time.Since(lastChange) < 235*time.Millisecond {
				interval = min(interval, lastChange.Add(235*time.Millisecond).Sub(started))
			}
		}
		if modern && opts.HideCursor && window == nil && d.CursorShape != nil && (cursor == "" || time.Since(lastCursorRead) >= 40*time.Millisecond) {
			lastCursorRead = time.Now()
			if next := d.CursorShape(); next != "" && next != cursor {
				if !writeNotice(ctx, conn, StreamNotice{Cursor: next}) {
					return
				}
				cursor = next
			}
		}
		if remaining := time.Until(started.Add(interval)); remaining > 0 && !waitStreamOrWake(ctx, remaining, wake, ready) {
			return
		}
	}
}

func (d *Server) captureStreamFrame(ctx context.Context, l *desktopLease, display *desktop.Display, window *desktop.Window, options desktop.FrameOptions, source desktop.FrameSource) ([]byte, bool, *HTTPError) {
	d.mu.Lock()
	if d.valid(l.token) != l || !l.active || ctx.Err() != nil {
		d.mu.Unlock()
		return nil, false, &HTTPError{Status: 410, Message: "Remote control ended"}
	}
	l.expires = d.leaseTime().Add(desktopControlIdleTimeout)
	l.lastFrame = time.Now()
	d.mu.Unlock()
	captureCtx, stop := context.WithTimeout(ctx, streamTimeout)
	defer stop()
	return d.captureFrame(captureCtx, l, display, window, options, true, source)
}

func (d *Server) readStreamInput(ctx context.Context, conn *websocket.Conn, l *desktopLease, display *desktop.Display, window *desktop.Window, credits chan struct{}, target *streamTarget, wake chan struct{}) {
	for {
		kind, data, err := conn.Read(ctx)
		if err != nil || kind != websocket.MessageText {
			return
		}
		if bytes.Equal(data, []byte("ack")) {
			returnStreamCredit(credits)
			continue
		}
		if after, ok := bytes.CutPrefix(data, []byte("decode ")); ok && conn.Subprotocol() != "" {
			if us, err := strconv.Atoi(string(after)); err == nil && us >= 0 && us <= 10_000_000 {
				target.report(time.Duration(us) * time.Microsecond)
			}
			continue
		}
		if after, ok := bytes.CutPrefix(data, []byte("opts ")); ok {
			if opts, valid := parseStreamOptions(after); valid && target.set(opts) {
				notifyStreamWake(wake)
			}
			continue
		}
		var request desktopInputRequest
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
			return
		}
		failure := d.performInput(ctx, l, display, window, request)
		if failure != nil && failure.Status == 429 && Wait(ctx, 12*time.Millisecond) {
			failure = d.performInput(ctx, l, display, window, request)
		}
		if failure == nil || failure.Status == http.StatusLocked {
			notifyStreamWake(wake)
		}
		if failure != nil && (!writeStreamNotice(ctx, conn, *failure, true) || failure.Status == 410) {
			return
		}
	}
}

func notifyStreamWake(wake chan struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}

func drainStreamWake(wake <-chan struct{}) {
	select {
	case <-wake:
	default:
	}
}

func waitStreamOrWake(ctx context.Context, d time.Duration, wake, ready <-chan struct{}) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-wake:
		return true
	case <-ready:
		return true
	case <-timer.C:
		return true
	}
}

func returnStreamCredit(credits chan struct{}) {
	select {
	case credits <- struct{}{}:
	default:
	}
}

func writeStreamNotice(ctx context.Context, conn *websocket.Conn, failure HTTPError, input bool) bool {
	return writeNotice(ctx, conn, StreamNotice{HTTPError: failure, Input: input})
}
func writeNotice(ctx context.Context, conn *websocket.Conn, notice StreamNotice) bool {
	data, _ := json.Marshal(notice)
	writeCtx, cancel := context.WithTimeout(ctx, streamTimeout)
	defer cancel()
	return conn.Write(writeCtx, websocket.MessageText, data) == nil
}
