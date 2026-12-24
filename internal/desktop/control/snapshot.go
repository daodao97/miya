package control

import (
	"context"
	"errors"
	"net/http"
	"time"

	"miya/internal/desktop"
)

// LeaseSnapshot captures the current remote desktop target and image for
// host-side consumers such as ephemeral desktop voice commands.
type LeaseSnapshot struct {
	Image      []byte
	WindowOnly bool
	Window     *desktop.Window
	Display    *desktop.Display
	Virtual    bool
	Locked     bool
}

// CaptureLeaseSnapshot grabs a single high-clarity frame of the target leased
// by token without interfering with interactive input handling.
func (d *Server) CaptureLeaseSnapshot(ctx context.Context, token string) (LeaseSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for !d.work.TryLock() {
		select {
		case <-ctx.Done():
			return LeaseSnapshot{}, ctx.Err()
		case <-time.After(15 * time.Millisecond):
		}
	}
	defer d.work.Unlock()

	d.mu.Lock()
	l := d.valid(token)
	if l == nil {
		d.mu.Unlock()
		return LeaseSnapshot{}, &HTTPError{Status: http.StatusGone, Message: "Remote control ended"}
	}
	pick := l.pick
	virtual := l.virtual.ID != 0 && l.display != nil && l.display.ID == l.virtual.ID
	var display *desktop.Display
	if l.display != nil {
		copy := *l.display
		display = &copy
	}
	var window *desktop.Window
	if l.window != nil && (l.window.ID != 0 || l.window.PID != 0) {
		copy := *l.window
		window = &copy
	}
	windowOnly := l.window != nil && !pick
	d.mu.Unlock()

	if window == nil && d.Capture == nil && d.CaptureFrame == nil && d.CaptureDisplay == nil {
		return LeaseSnapshot{}, errors.New("Desktop capture is unavailable")
	}

	opts := desktop.FrameOptions{MaxEdge: InteractiveFrameMaxEdge, Quality: 85}
	if d.CaptureFrame == nil {
		opts = desktop.FrameOptions{}
	}
	data, locked, captureErr := d.captureFrame(ctx, l, display, window, opts, pick, nil)
	if captureErr != nil {
		return LeaseSnapshot{WindowOnly: windowOnly, Window: window, Display: display, Virtual: virtual, Locked: locked}, captureErr
	}
	return LeaseSnapshot{
		Image:      data,
		WindowOnly: windowOnly,
		Window:     window,
		Display:    display,
		Virtual:    virtual,
		Locked:     locked,
	}, nil
}
