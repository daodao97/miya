//go:build darwin && !ios

package desktop

import (
	"context"
	"errors"
	"strings"
	"time"

	dc "miya/internal/desktopcontrol"
)

func Available() bool { return dc.Available() }

func Authorize() error {
	if !Available() {
		return permissionError(3)
	}
	// Screen Recording first, then Accessibility: the error names the first
	// missing one, after the system was asked for it.
	for i, p := range []struct {
		allowed func() (bool, error)
		request func() bool
	}{{dc.ScreenRecordingAllowed, dc.RequestScreenRecording}, {dc.AccessibilityAllowed, dc.RequestAccessibility}} {
		ok, err := p.allowed()
		if err != nil {
			return err
		}
		if !ok {
			p.request()
			return permissionError(i + 1)
		}
	}
	return nil
}

func desktopError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, dc.ErrUnsupported):
		return permissionError(3)
	case errors.Is(err, dc.ErrScreenRecording):
		return permissionError(1)
	case errors.Is(err, dc.ErrAccessibility):
		return permissionError(2)
	case errors.Is(err, dc.ErrWindowUnavailable):
		return ErrWindowUnavailable
	case errors.Is(err, dc.ErrDisplayUnavailable):
		return ErrDisplayUnavailable
	case errors.Is(err, context.DeadlineExceeded):
		return permissionError(8)
	case errors.Is(err, dc.ErrShareableContent):
		return captureError(5, err.Error())
	case errors.Is(err, dc.ErrCapture):
		return captureError(7, err.Error())
	case errors.Is(err, dc.ErrEncoding):
		return permissionError(9)
	}
	return err
}

func ScreenLocked() (bool, error) { return dc.Locked() }
func WakeDisplay() error {
	if err := dc.Wake(); err != nil {
		return permissionError(12)
	}
	return nil
}

func Capture() ([]byte, error) {
	ds, err := dc.Displays()
	if err != nil {
		return nil, desktopError(err)
	}
	for _, d := range ds {
		if d.Main {
			return captureTarget(d, dc.Window{})
		}
	}
	return nil, permissionError(13)
}

func captureTarget(d dc.Display, w dc.Window) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	opts := dc.CaptureOptions{MaxDimension: 1600, Quality: 0.65}
	data, err := captureJPEG(ctx, d, w, opts)
	if err != nil {
		return nil, err
	}
	if len(data) > 2<<20 {
		return nil, permissionError(10)
	}
	return data, nil
}

func CaptureFrame(ctx context.Context, display *Display, window *Window, options FrameOptions) ([]byte, error) {
	var d dc.Display
	var w dc.Window
	switch {
	case window != nil:
		if window.ID == 0 || window.PID <= 0 {
			return nil, ErrWindowUnavailable
		}
		w = nativeWindow(*window)
	case display != nil:
		d = dc.Display{ID: display.ID, UUID: display.UUID, VirtualHiDPI: display.Virtual}
	default:
		var err error
		d, err = displayInfo(Display{})
		if err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	opts := dc.CaptureOptions{MaxDimension: options.MaxEdge, Quality: float64(options.Quality) / 100, NativePixels: true, HideCursor: options.HideCursor}
	data, err := captureJPEG(ctx, d, w, opts)
	if err != nil || len(data) <= 2<<20 {
		return data, err
	}
	// Detailed content can exceed the wire limit even on a fast link; step down
	// gently first so zoomed Retina views retain legible text under 2 MiB.
	if opts.MaxDimension > 2560 || opts.Quality > .78 {
		retry := dc.CaptureOptions{MaxDimension: min(opts.MaxDimension, 2880), Quality: min(opts.Quality, .78), NativePixels: true, HideCursor: options.HideCursor}
		if data, err = captureJPEG(ctx, d, w, retry); err != nil || len(data) <= 2<<20 {
			return data, err
		}
	}
	opts.MaxDimension = min(opts.MaxDimension, 1920)
	opts.Quality = min(opts.Quality, .68)
	data, err = captureJPEG(ctx, d, w, opts)
	if len(data) > 2<<20 {
		return nil, permissionError(10)
	}
	return data, err
}

func captureJPEG(ctx context.Context, d dc.Display, w dc.Window, opts dc.CaptureOptions) ([]byte, error) {
	if w.ID != 0 {
		data, err := dc.CaptureWindow(ctx, w, opts)
		return data, desktopError(err)
	}
	data, err := dc.CaptureDisplay(ctx, d, opts)
	return data, desktopError(err)
}

func isSystemAuthApp(bundleID string) bool {
	switch bundleID {
	case "com.apple.SecurityAgent",
		"com.apple.CoreServicesUIAgent",
		"com.apple.UserNotificationCenter",
		"com.apple.LocalAuthentication.UIAgent",
		"com.apple.authorizationhost":
		return true
	}
	return false
}

func filterWindows(ws []dc.Window) []Window {
	// Track PIDs that already expose at least one titled normal window so we can
	// drop untitled backing/helper windows from the same app (e.g. Electron/Lark).
	hasTitled := make(map[int]bool, len(ws))
	for _, w := range ws {
		if w.Title != "" && w.Bounds.Width >= 80 && w.Bounds.Height >= 40 && w.Layer <= 8 {
			hasTitled[w.PID] = true
		}
	}
	out := []Window{}
	for _, w := range ws {
		if w.Bounds.Width < 80 || w.Bounds.Height < 40 {
			continue
		}
		switch w.BundleID {
		case "com.apple.dock", "com.apple.systemuiserver", "com.apple.controlcenter", "com.apple.notificationcenterui", "com.apple.WindowManager":
			continue
		}
		auth := isSystemAuthApp(w.BundleID)
		if !auth {
			// Skip background/accessory agents (e.g. menu-bar helpers, HUD daemons)
			// and high-layer overlays above modal panels (kCGModalPanelWindowLevel = 8).
			if !w.RegularApp || w.Layer > 8 {
				continue
			}
			// Drop untitled helper/popover windows when the app already has real
			// titled windows, or when the untitled window is a floating layer/tiny box.
			if w.Title == "" && (hasTitled[w.PID] || w.Layer > 0 || w.Bounds.Width < 200 || w.Bounds.Height < 120) {
				continue
			}
		}
		name, title := w.App, w.Title
		if name == "" {
			name = "App"
		}
		if title == "" {
			title = name
		}
		out = append(out, Window{ID: w.ID, PID: w.PID, App: name, Title: title, BundleID: w.BundleID})
		if len(out) >= 100 {
			break
		}
	}
	return out
}

func Windows() ([]Window, error) {
	ws, err := dc.Windows()
	if err != nil {
		return nil, desktopError(err)
	}
	return filterWindows(ws), nil
}

func nativeWindow(w Window) dc.Window { return dc.Window{ID: w.ID, PID: w.PID} }

func windowInfo(w Window) (dc.Window, error) {
	if w.ID == 0 || w.PID <= 0 {
		return dc.Window{}, ErrWindowUnavailable
	}
	ws, err := dc.Windows()
	if err != nil {
		return dc.Window{}, desktopError(err)
	}
	for _, v := range ws {
		if v.ID == w.ID && v.PID == w.PID {
			return v, nil
		}
	}
	return dc.Window{}, ErrWindowUnavailable
}

func CaptureWindow(w Window) ([]byte, error) {
	if w.ID == 0 || w.PID <= 0 {
		return nil, ErrWindowUnavailable
	}
	return captureTarget(dc.Display{}, nativeWindow(w))
}

func WindowDialog(w Window) (Dialog, error) {
	window, err := windowInfo(w)
	if err != nil {
		return Dialog{}, err
	}
	d, err := dc.ReadDialog(window)
	if err != nil {
		return Dialog{}, desktopError(err)
	}
	out := Dialog{Title: d.Title, Message: d.Message, Actions: []Action{}}
	for _, a := range d.Actions {
		b := a.Bounds
		action := Action{ID: a.Label, Label: a.Label, Enabled: a.Enabled, Cancel: a.Cancel, Default: a.Default}
		if b.Width > 0 && b.Height > 0 && window.Bounds.Width > 0 && window.Bounds.Height > 0 {
			action.X = (b.X - window.Bounds.X) / window.Bounds.Width
			action.Y = (b.Y - window.Bounds.Y) / window.Bounds.Height
			action.Width = b.Width / window.Bounds.Width
			action.Height = b.Height / window.Bounds.Height
		}
		out.Actions = append(out.Actions, action)
	}
	return out, nil
}

func PressWindowAction(w Window, label string) error {
	return desktopError(dc.Press(nativeWindow(w), label))
}

func FocusWindow(w Window) error {
	if w.PID <= 0 {
		return ErrWindowUnavailable
	}
	return desktopError(dc.FocusWindow(nativeWindow(w)))
}

var darwinKeyCodes = map[string]uint16{
	"a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9,
	"b": 11, "q": 12, "w": 13, "e": 14, "r": 15, "y": 16, "t": 17,
	"1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23, "9": 25, "7": 26, "8": 28, "0": 29,
	"o": 31, "u": 32, "i": 34, "p": 35, "enter": 36, "l": 37, "j": 38, "k": 40,
	"n": 45, "m": 46, "tab": 48, "space": 49, "backspace": 51, "escape": 53,
	"home": 115, "pageUp": 116, "delete": 117, "end": 119, "pageDown": 121,
	"left": 123, "right": 124, "down": 125, "up": 126,
}

func inputAtBounds(in Input, b dc.Rect) dc.Input {
	kinds := map[string]dc.InputKind{
		"click": dc.Click, "doubleClick": dc.DoubleClick, "rightClick": dc.RightClick,
		"drag": dc.Drag, "dragStart": dc.DragStart, "dragMove": dc.DragMove, "dragEnd": dc.DragEnd,
		"scroll": dc.Scroll, "text": dc.Text, "key": dc.Key, "move": dc.Move,
	}
	modsMap := map[string]dc.Modifiers{"command": dc.Command, "control": dc.Control, "shift": dc.Shift, "option": dc.Option}
	var mods dc.Modifiers
	if in.Modifier != "" {
		for _, m := range strings.Split(in.Modifier, ",") {
			mods |= modsMap[m]
		}
	}
	return dc.Input{Kind: kinds[in.Kind], X: b.X + in.X*(b.Width-1), Y: b.Y + in.Y*(b.Height-1), ToX: b.X + in.ToX*(b.Width-1), ToY: b.Y + in.ToY*(b.Height-1), DeltaX: in.DeltaX, DeltaY: in.DeltaY, Text: in.Text, KeyCode: darwinKeyCodes[in.Key], Modifiers: mods}
}

func SendInput(in Input) error { return sendInput(Window{}, Display{}, in) }
func SendWindowInput(w Window, in Input) error {
	if w.ID == 0 || w.PID <= 0 {
		return ErrWindowUnavailable
	}
	return sendInput(w, Display{}, in)
}

func sendInput(w Window, d Display, in Input) error {
	if err := in.Validate(); err != nil {
		return err
	}
	if w.ID != 0 {
		window, err := windowInfo(w)
		if err != nil {
			return err
		}
		return desktopError(dc.PostToWindow(window, inputAtBounds(in, window.Bounds)))
	}
	display, err := displayInfo(d)
	if err != nil {
		return err
	}
	return desktopError(dc.PostToDisplay(display, inputAtBounds(in, display.Bounds)))
}
