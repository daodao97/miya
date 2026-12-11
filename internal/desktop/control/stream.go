package control

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"miya/internal/desktop"
)

// Frames have a bounded receive window. Slow links cannot accumulate seconds
// of screenshots ahead of the viewer, and input travels in the other direction.
const streamFrameCredits = 4
const streamTimeout = 5 * time.Second
const streamFrameInterval = time.Second / 30
const streamRefreshInterval = time.Second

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
	scaled := int(math.Round(float64(reqEdge) * tier.scale))
	floor := min(reqEdge, tier.minEdge)
	edge := max(MinFrameEdge, min(MaxFrameEdge, max(floor, scaled)))
	quality := max(50, min(90, min(reqQuality, tier.sharpQuality)))
	return desktop.FrameOptions{MaxEdge: edge, Quality: quality}
}

func (q *streamQuality) motionOptions(target desktop.FrameOptions) desktop.FrameOptions {
	sharp := q.sharpOptions(target)
	tier := streamQualityTiers[q.level]
	return desktop.FrameOptions{
		MaxEdge: min(sharp.MaxEdge, tier.motionCap),
		Quality: min(sharp.Quality, tier.motionQuality),
	}
}

type streamTarget struct {
	mu      sync.Mutex
	options desktop.FrameOptions
	changed bool
}

func (t *streamTarget) set(opts desktop.FrameOptions) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.options == opts {
		return false
	}
	t.options = opts
	t.changed = true
	return true
}

func (t *streamTarget) take() (desktop.FrameOptions, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	changed := t.changed
	t.changed = false
	return t.options, changed
}

func parseStreamOptions(raw []byte) (desktop.FrameOptions, bool) {
	fields := strings.Fields(string(raw))
	if len(fields) != 2 {
		return desktop.FrameOptions{}, false
	}
	edge, edgeErr := strconv.Atoi(fields[0])
	quality, qualityErr := strconv.Atoi(fields[1])
	if edgeErr != nil || qualityErr != nil || edge < MinFrameEdge || edge > MaxFrameEdge || quality < 50 || quality > 90 {
		return desktop.FrameOptions{}, false
	}
	return desktop.FrameOptions{MaxEdge: edge, Quality: quality}, true
}

type StreamNotice struct {
	HTTPError
	Input bool `json:"input,omitempty"`
}

type FrameStream struct{ conn *websocket.Conn }

func (c *Client) OpenFrameStream(ctx context.Context) (*FrameStream, error) {
	return c.OpenFrameStreamWithOptions(ctx, desktop.FrameOptions{})
}

func (c *Client) OpenFrameStreamWithOptions(ctx context.Context, options desktop.FrameOptions) (*FrameStream, error) {
	url := "ws://desktop" + Prefix + "/stream"
	if options.MaxEdge >= MinFrameEdge && options.MaxEdge <= MaxFrameEdge && options.Quality >= 50 && options.Quality <= 90 {
		url = fmt.Sprintf("%s?maxEdge=%d&quality=%d", url, options.MaxEdge, options.Quality)
	}
	conn, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPClient: c.http,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + c.token}},
	})
	if err != nil {
		if resp != nil {
			return nil, &HTTPError{Status: resp.StatusCode, Message: tr("Unable to connect to your Mac. Check that it is online and retry.")}
		}
		return nil, err
	}
	conn.SetReadLimit(desktopClientMaxBody)
	return &FrameStream{conn}, nil
}

func (s *FrameStream) Close() { _ = s.conn.CloseNow() }

func (s *FrameStream) Receive(ctx context.Context) ([]byte, *StreamNotice, error) {
	kind, data, err := s.conn.Read(ctx)
	if err != nil {
		return nil, nil, err
	}
	if kind == websocket.MessageBinary {
		if err := s.conn.Write(ctx, websocket.MessageText, []byte("ack")); err != nil {
			return nil, nil, err
		}
		return data, nil, nil
	}
	var notice StreamNotice
	if err := json.Unmarshal(data, &notice); err != nil {
		return nil, nil, err
	}
	return nil, &notice, nil
}

func (s *FrameStream) SendInput(ctx context.Context, in desktop.Input, display desktop.Display) error {
	if err := in.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(desktopInputRequest{Input: in, DisplayID: display.ID, DisplayUUID: display.UUID})
	if err != nil {
		return err
	}
	return s.conn.Write(ctx, websocket.MessageText, data)
}

func (s *FrameStream) SetOptions(ctx context.Context, options desktop.FrameOptions) error {
	if options.MaxEdge <= 0 || options.Quality <= 0 {
		return nil
	}
	edge := max(MinFrameEdge, min(MaxFrameEdge, options.MaxEdge))
	quality := max(50, min(90, options.Quality))
	return s.conn.Write(ctx, websocket.MessageText, fmt.Appendf(nil, "opts %d %d", edge, quality))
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
	l.streamCancel = cancel
	window, display := l.window, l.display
	d.mu.Unlock()

	initialOpts := desktop.FrameOptions{MaxEdge: DefaultStreamMaxEdge, Quality: DefaultStreamQuality}
	if parsed, ok := frameOptions(r.URL.Query()); ok && parsed.MaxEdge > 0 {
		initialOpts = parsed
	}
	target := &streamTarget{options: initialOpts}
	wake := make(chan struct{}, 1)

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(32 << 10)
	credits := make(chan struct{}, streamFrameCredits)
	for range streamFrameCredits {
		credits <- struct{}{}
	}
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		defer cancel()
		d.readStreamInput(ctx, conn, l, display, window, credits, target, wake)
	}()
	defer func() { cancel(); <-readerDone }()

	var profile streamQuality
	var lastSharpHash, lastMotionHash [32]byte
	var haveSharpHash, haveMotionHash bool
	var lastSentData []byte
	var lastSent, lastActivity time.Time
	var inMotion bool
	var consecutiveChanges, stillMotionTicks int
	creditTimer := time.NewTimer(streamTimeout)
	creditTimer.Stop()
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
		req, reqChanged := target.take()
		if reqChanged {
			inMotion = false
			consecutiveChanges, stillMotionTicks = 0, 0
			haveSharpHash, haveMotionHash = false, false
			lastActivity = started
		}
		sharpOpts := profile.sharpOptions(req)
		motionOpts := profile.motionOptions(req)
		if sharpOpts == motionOpts {
			inMotion = false
		}
		captureOpts := sharpOpts
		if inMotion {
			captureOpts = motionOpts
		}
		interval := streamFrameInterval
		if !d.work.TryLock() {
			returnStreamCredit(credits)
		} else {
			data, locked, failure := d.captureStreamFrame(ctx, l, display, window, captureOpts)
			d.work.Unlock()
			if ctx.Err() != nil {
				return
			}
			if locked || failure != nil {
				lastSent, lastSentData = time.Time{}, nil
				haveSharpHash, haveMotionHash = false, false
				inMotion, consecutiveChanges, stillMotionTicks = false, 0, 0
				returnStreamCredit(credits)
				interval = 750 * time.Millisecond
				if locked {
					failure = &HTTPError{Status: http.StatusLocked}
				}
				if !writeStreamNotice(ctx, conn, *failure, false) || failure.Status == 409 || failure.Status == 410 {
					return
				}
			} else {
				hash := sha256.Sum256(data)
				sendPayload := func(payload []byte) bool {
					writeStart := time.Now()
					writeCtx, stop := context.WithTimeout(ctx, streamTimeout)
					err := conn.Write(writeCtx, websocket.MessageBinary, payload)
					stop()
					if err != nil {
						return false
					}
					now := time.Now()
					lastSent, lastSentData = now, payload
					if profile.observe(max(started.Sub(waiting), now.Sub(writeStart))) {
						haveSharpHash = false
					}
					return true
				}
				if inMotion {
					if haveMotionHash && hash == lastMotionHash {
						stillMotionTicks++
						if stillMotionTicks >= 3 {
							inMotion = false
							consecutiveChanges, stillMotionTicks = 0, 0
							returnStreamCredit(credits)
							interval = 0
						} else if len(lastSentData) > 0 && time.Since(lastSent) >= streamRefreshInterval {
							if !sendPayload(lastSentData) {
								return
							}
						} else {
							returnStreamCredit(credits)
						}
					} else {
						stillMotionTicks = 0
						lastMotionHash, haveMotionHash = hash, true
						lastActivity = time.Now()
						if !sendPayload(data) {
							return
						}
					}
				} else {
					if haveSharpHash && hash == lastSharpHash {
						consecutiveChanges = 0
						if len(lastSentData) > 0 && time.Since(lastSent) >= streamRefreshInterval {
							if !sendPayload(lastSentData) {
								return
							}
						} else {
							returnStreamCredit(credits)
						}
					} else {
						lastSharpHash, haveSharpHash = hash, true
						lastActivity = time.Now()
						consecutiveChanges++
						if !sendPayload(data) {
							return
						}
						if consecutiveChanges >= 3 && sharpOpts != motionOpts {
							inMotion = true
							haveMotionHash = false
							stillMotionTicks = 0
						}
					}
				}
			}
		}
		if interval > 0 {
			if !inMotion && consecutiveChanges == 0 && sharpOpts.MaxEdge > DefaultStreamMaxEdge && !lastActivity.IsZero() && time.Since(lastActivity) > 500*time.Millisecond {
				interval = 2 * streamFrameInterval
			}
			if remaining := time.Until(started.Add(interval)); remaining > 0 && !waitStreamOrWake(ctx, remaining, wake) {
				return
			}
		}
	}
}

func (d *Server) captureStreamFrame(ctx context.Context, l *desktopLease, display *desktop.Display, window *desktop.Window, options desktop.FrameOptions) ([]byte, bool, *HTTPError) {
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
	return d.captureFrame(captureCtx, l, display, window, options, true)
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

func waitStreamOrWake(ctx context.Context, d time.Duration, wake <-chan struct{}) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-wake:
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
	data, _ := json.Marshal(StreamNotice{HTTPError: failure, Input: input})
	writeCtx, cancel := context.WithTimeout(ctx, streamTimeout)
	defer cancel()
	return conn.Write(writeCtx, websocket.MessageText, data) == nil
}
