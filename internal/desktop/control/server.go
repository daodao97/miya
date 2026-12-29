// Package control lets a paired phone see and operate this Mac: the HTTP
// server that leases the desktop or one window to the phone, and the client
// the phone uses.
package control

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"miya/internal/desktop"
	"miya/internal/desktopudp"
)

const Prefix = "/.miya-desktop/v1"
const desktopControlIdleTimeout = 30 * time.Minute

type desktopLease struct {
	virtual        desktop.Display
	releaseVirtual func()
	token          string
	ctx            context.Context
	active         bool
	expires        time.Time
	lastFrame      time.Time
	capturedAt     time.Time
	lastInput      time.Time
	stop           func() bool
	idleTimer      *time.Timer
	window         *desktop.Window // nil means explicitly requested full desktop
	onAction       func(desktop.Window, desktop.Action, []desktop.Window)
	actionPending  bool
	lastWake       time.Time
	// pick lets a lease opened from the phone menu choose any window or the
	// full desktop. Authorization leases stay bound to their window.
	pick                 bool
	unlocking            bool
	launching            bool
	privacy              desktop.Privacy
	display              *desktop.Display
	displayInputRequired bool
	streamCancel         context.CancelFunc
	streamCtx            context.Context
	dragging             bool
	dragX, dragY         float64
	dragWindow           *desktop.Window
	dragDisplay          *desktop.Display
}

// desktopNative is what remote control needs from the operating system:
// internal/desktop in the app, fakes in tests.
type Native struct {
	CreateVirtualDisplay func(context.Context, int, int) (desktop.Display, func(), error)
	ResizeVirtualDisplay func(context.Context, uint32, int, int) (desktop.Display, error)
	Authorize            func() error
	Capture              func() ([]byte, error)
	Input                func(desktop.Input) error
	Windows              func() ([]desktop.Window, error)
	Apps                 func() ([]desktop.Application, error)
	OpenApp              func(context.Context, string) error
	Privacy              func(context.Context) (desktop.Privacy, error)
	Displays             func() ([]desktop.Display, error)
	CaptureDisplay       func(desktop.Display) ([]byte, error)
	InputDisplay         func(desktop.Display, desktop.Input) error
	CaptureWindow        func(desktop.Window) ([]byte, error)
	NewFrameSource       func(*desktop.Display, *desktop.Window) desktop.FrameSource
	CursorShape          func() string
	CaptureFrame         func(context.Context, *desktop.Display, *desktop.Window, desktop.FrameOptions) ([]byte, error)
	InputWindow          func(desktop.Window, desktop.Input) error
	FocusWindow          func(desktop.Window) error
	Dialog               func(desktop.Window) (desktop.Dialog, error)
	PressAction          func(desktop.Window, string) error
	Wake                 func() error
	// locked reports the console lock screen; nil disables remote unlock.
	Locked func() (bool, error)
}

type Server struct {
	mu          sync.Mutex
	work        sync.Mutex
	privacyWork sync.Mutex
	lease       *desktopLease
	now         func() time.Time // nil uses the real clock; tests advance lease time
	OnRevoke    func(token string)
	UDPHub      *desktopudp.Hub
	Native
}

func (d *Server) leaseTime() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

func (d *Server) Open(ctx context.Context) (string, error) {
	return d.OpenWindow(ctx, nil)
}

func (d *Server) OpenWindow(ctx context.Context, window *desktop.Window) (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if old := d.lease; old != nil && old.ctx.Err() == nil && d.leaseTime().Before(old.expires) {
		return "", errors.New("Another remote desktop view is still open. End that control session first.")
	}
	if old := d.lease; old != nil {
		d.revokeLocked(old)
	}
	// The phone connection owns the lease. Reading frames (including a
	// minimized view) keeps it alive; a fixed deadline would end live viewing.
	leaseCtx, cancel := context.WithCancel(ctx)
	l := &desktopLease{token: hex.EncodeToString(raw[:]), ctx: leaseCtx, expires: d.leaseTime().Add(desktopControlIdleTimeout)}
	if window != nil {
		copy := *window
		l.window = &copy
	}
	l.stop = context.AfterFunc(leaseCtx, func() { d.Revoke(l.token) })
	l.idleTimer = time.AfterFunc(desktopControlIdleTimeout, func() { d.expireLease(l) })
	// Release both cancellation tracking and the idle timer on manual close.
	stop := l.stop
	l.stop = func() bool { result := stop(); l.idleTimer.Stop(); cancel(); return result }
	d.lease = l
	return l.token, nil
}

// keepAwake lights a sleeping display before capture and keeps it lit while
// an operator polls. It only declares user activity; once polling stops the
// Mac's own idle sleep resumes. A failure surfaces as the capture error.
func (d *Server) keepAwake(l *desktopLease, force bool) {
	if d.Wake == nil {
		return
	}
	d.mu.Lock()
	due := force || time.Since(l.lastWake) >= 5*time.Second
	if due {
		l.lastWake = time.Now()
	}
	d.mu.Unlock()
	if due {
		_ = d.Wake()
	}
}

// allowPick lets a lease opened from the phone menu choose any shareable
// window or the full desktop. Authorization leases never get it.
func (d *Server) AllowPick(token string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if l := d.valid(token); l != nil {
		l.pick = true
	}
}

func (d *Server) Revoke(token string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.lease != nil && subtle.ConstantTimeCompare([]byte(d.lease.token), []byte(token)) == 1 {
		d.revokeLocked(d.lease)
	}
}

func (d *Server) releaseDragLocked(l *desktopLease) {
	if !l.dragging {
		return
	}
	in := desktop.Input{Kind: "dragEnd", X: l.dragX, Y: l.dragY}
	w, disp := l.dragWindow, l.dragDisplay
	l.dragging, l.dragWindow, l.dragDisplay = false, nil, nil
	go func() {
		switch {
		case w != nil && d.InputWindow != nil:
			_ = d.InputWindow(*w, in)
		case disp != nil && d.InputDisplay != nil:
			_ = d.InputDisplay(*disp, in)
		case d.Input != nil:
			_ = d.Input(in)
		}
	}()
}

func (d *Server) revokeLocked(l *desktopLease) {
	d.releaseDragLocked(l)
	d.lease = nil
	l.stop()
	if l.releaseVirtual != nil {
		go l.releaseVirtual()
		l.releaseVirtual = nil
	}
	if l.privacy != nil {
		go l.privacy.Close()
	}
	if d.OnRevoke != nil {
		token := l.token
		onRevoke := d.OnRevoke
		go onRevoke(token)
	}
}

// Check the current deadline under the same lock as renewal. A timer already
// firing when a frame arrives must not revoke a lease that was just extended.
func (d *Server) expireLease(l *desktopLease) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.lease != l {
		return
	}
	l.idleTimer.Stop()
	if remaining := l.expires.Sub(d.leaseTime()); remaining > 0 && l.ctx.Err() == nil {
		l.idleTimer = time.AfterFunc(remaining, func() { d.expireLease(l) })
		return
	}
	d.revokeLocked(l)
}

func (d *Server) valid(token string) *desktopLease {
	l := d.lease
	if token == "" || l == nil || subtle.ConstantTimeCompare([]byte(l.token), []byte(token)) != 1 || l.ctx.Err() != nil || !d.leaseTime().Before(l.expires) {
		return nil
	}
	return l
}

func (d *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		http.Error(w, "Remote control ended or disconnected. Return to the conversation to reopen it.", http.StatusGone)
		return
	}
	d.mu.Lock()
	l := d.valid(token)
	if l != nil && r.Context().Err() == nil {
		l.expires = d.leaseTime().Add(desktopControlIdleTimeout)
	}
	d.mu.Unlock()
	if l == nil {
		http.Error(w, "Remote control ended or disconnected. Return to the conversation to reopen it.", http.StatusGone)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, Prefix)
	if path == "/stop" && r.Method == http.MethodPost {
		d.Revoke(token)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if path == "/session" && r.Method == http.MethodGet {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.valid(token) != l {
			http.Error(w, "Remote control ended", 410)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Session{
			WindowOnly: l.window != nil, Window: l.window, Pick: l.pick,
			Apps: l.pick && d.Apps != nil && d.OpenApp != nil, Privacy: l.pick && d.Privacy != nil,
			VirtualDisplay: l.pick && d.displaysAvailable() && d.CreateVirtualDisplay != nil,
			Displays:       l.pick && d.displaysAvailable(), Display: l.display,
			InteractiveFrames: l.pick && d.CaptureFrame != nil,
			FrameStream:       l.pick && d.CaptureFrame != nil,
			StreamOptions:     l.pick && d.CaptureFrame != nil,
		})
		return
	}
	if path == "/stream" && r.Method == http.MethodGet {
		d.serveStream(w, r, l)
		return
	}
	if path == "/actions" || path == "/action" {
		d.serveWindowActions(w, r, token, l, path == "/action")
		return
	}
	if path == "/apps" || path == "/launch" {
		d.serveApplications(w, r, token, l, path == "/launch")
		return
	}
	if path == "/focus" {
		d.serveFocusWindow(w, r, token, l)
		return
	}
	if path == "/privacy" {
		d.servePrivacy(w, r, token, l)
		return
	}
	if path == "/virtual-display" {
		d.serveVirtualDisplay(w, r, l)
		return
	}
	if path == "/displays" || path == "/display" {
		d.serveDisplays(w, r, token, l, path == "/display")
		return
	}
	if path != "/frame" && path != "/start" && path != "/input" && path != "/windows" && path != "/select" && path != "/thumbnail" && path != "/unlock" {
		http.NotFound(w, r)
		return
	}
	get := path == "/frame" || path == "/windows" || path == "/thumbnail"
	if (get && r.Method != http.MethodGet) || (!get && r.Method != http.MethodPost) {
		http.Error(w, "Method not allowed", 405)
		return
	}
	// Image capture may wait on ScreenCaptureKit. Keep clicks and typing on
	// their own path so a slow frame never holds the input channel hostage.
	if path != "/input" && path != "/unlock" {
		if !d.work.TryLock() {
			http.Error(w, "The desktop is busy. Try again later.", http.StatusTooManyRequests)
			return
		}
		defer d.work.Unlock()
	}
	d.mu.Lock()
	if d.valid(token) != l {
		d.mu.Unlock()
		http.Error(w, "Remote control ended", 410)
		return
	}
	active := l.active
	pick := l.pick
	var display *desktop.Display
	if l.display != nil {
		copy := *l.display
		display = &copy
	}
	var window *desktop.Window
	if l.window != nil {
		copy := *l.window
		window = &copy
	}
	d.mu.Unlock()
	if path == "/thumbnail" {
		d.serveThumbnail(w, r, l, pick)
		return
	}
	if path == "/windows" || path == "/select" {
		if window == nil && !pick {
			http.Error(w, "Window control is not enabled in this view", 400)
			return
		}
		windows, err := d.Windows()
		if err != nil {
			http.Error(w, err.Error(), 403)
			return
		}
		if path == "/windows" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(windows)
			return
		}
		var selected desktop.Window
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&selected) != nil {
			http.Error(w, "Invalid window", 400)
			return
		}
		// Window 0 is the full desktop, offered only to menu leases.
		if pick && selected.ID == 0 && selected.PID == 0 {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.valid(token) != l {
				http.Error(w, "Remote control ended", 410)
				return
			}
			if l.unlocking {
				http.Error(w, "Unlocking Mac. Please wait.", 409)
				return
			}
			d.releaseDragLocked(l)
			l.cancelStream()
			l.window = nil
			l.display, l.displayInputRequired = nil, false
			l.active = false
			l.capturedAt = time.Time{}
			l.lastFrame = time.Time{}
			w.WriteHeader(204)
			return
		}
		for _, candidate := range windows {
			if candidate.ID != selected.ID || candidate.PID != selected.PID {
				continue
			}
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.valid(token) != l {
				http.Error(w, "Remote control ended", 410)
				return
			}
			if l.actionPending || l.unlocking {
				http.Error(w, "Checking the authorization result. Please wait.", 409)
				return
			}
			d.releaseDragLocked(l)
			l.cancelStream()
			l.window = &candidate
			l.display, l.displayInputRequired = nil, false
			l.active = false
			l.capturedAt = time.Time{}
			l.lastFrame = time.Time{}
			w.WriteHeader(204)
			return
		}
		http.Error(w, "The window closed. Refresh the list.", 404)
		return
	}
	if path == "/start" {
		if err := d.Authorize(); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		d.keepAwake(l, true)
		if window != nil && window.ID == 0 {
			http.Error(w, "Select a target window first", 409)
			return
		}
		if window == nil && d.displaysAvailable() {
			selected, err := d.resolveDisplay(display)
			if err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
			display = &selected
		}
		d.mu.Lock()
		if d.valid(token) != l {
			d.mu.Unlock()
			http.Error(w, "Remote control ended", 410)
			return
		}
		l.cancelStream()
		l.active = true
		l.display = display
		d.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !active {
		http.Error(w, "Confirm that you want to start remote control first", http.StatusForbidden)
		return
	}
	if path == "/unlock" {
		d.serveUnlock(w, r, token, l, window, pick)
		return
	}
	if path == "/frame" {
		query := r.URL.Query()
		options, ok := frameOptions(query)
		if !ok {
			http.Error(w, "Invalid frame options", http.StatusBadRequest)
			return
		}
		interval := FrameInterval
		if query.Get("interactive") == "1" && pick && d.CaptureFrame != nil &&
			options.MaxEdge > 0 && options.MaxEdge <= InteractiveFrameMaxEdge {
			interval = InteractiveFrameInterval
		}
		d.mu.Lock()
		now := time.Now()
		tooSoon := now.Sub(l.lastFrame) < interval
		if !tooSoon {
			l.lastFrame = now
		}
		d.mu.Unlock()
		if tooSoon {
			http.Error(w, "Too many requests", 429)
			return
		}
		data, locked, captureErr := d.captureFrame(r.Context(), l, display, window, options, pick, nil)
		if locked {
			w.Header().Set(desktopLockedHeader, "1")
		}
		if captureErr != nil {
			http.Error(w, captureErr.Message, captureErr.Status)
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Second))
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(data)
		return
	}
	var request desktopInputRequest
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "Invalid operation", 400)
		return
	}
	if failure := d.performInput(r.Context(), l, display, window, request); failure != nil {
		http.Error(w, failure.Message, failure.Status)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Busy reports whether a phone holds a live lease.
func (d *Server) Busy() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lease != nil && d.valid(d.lease.token) != nil
}

// SetOnAction sends the window actions of token's lease to f, if the lease
// is live.
func (d *Server) SetOnAction(token string, f func(desktop.Window, desktop.Action, []desktop.Window)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if l := d.valid(token); l != nil {
		l.onAction = f
	}
}

// Holds reports whether token names a live lease.
func (d *Server) Holds(token string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.valid(token) != nil
}

// Capturing reports whether the current lease streams the screen.
func (d *Server) Capturing() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lease != nil && d.lease.active
}

// LeaseDone is closed when the current lease ends; nil without one.
func (d *Server) LeaseDone() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.lease == nil {
		return nil
	}
	return d.lease.ctx.Done()
}

// SetLeaseWindow binds the current lease to window, or to the full desktop
// when nil, as the phone's menu does. Tests use it to set up a lease.
func (d *Server) SetLeaseWindow(window *desktop.Window) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.lease != nil {
		d.lease.window = window
	}
}

// HoldWork takes the lock desktop actions run under until the returned func
// is called. Tests use it to keep the desktop busy.
func (d *Server) HoldWork() (release func()) {
	d.work.Lock()
	return d.work.Unlock
}
