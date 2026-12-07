package widgets

import "github.com/egoist/mygo/ui"

// ViewportInput joins pointer, wheel, pinch and keyboard input for a viewport
// that hands local gestures and remote input off to the same state machine.
type ViewportInput struct {
	Kind                ui.InputKind
	X, Y, DX, DY, Scale float32
	Button, Clicks      int
	Key                 ui.Key
	Mods                ui.Modifiers
	Text                string
	Canceled            bool
}

const (
	ViewportMove ui.InputKind = 64 + iota
	ViewportScroll
	ViewportZoom
)

func BindViewportInput(el ui.Element, handle func(ViewportInput) bool) ui.Element {
	el.OnPointer(func(e ui.PointerEvent) {
		kind := ViewportMove
		switch e.Kind {
		case ui.PointerPress:
			kind = ui.InputPointerDown
		case ui.PointerRelease, ui.PointerCancel:
			kind = ui.InputPointerUp
		}
		handle(ViewportInput{Kind: kind, X: e.X, Y: e.Y, Button: e.Button, Clicks: e.Clicks, Mods: e.Mods, Canceled: e.Kind == ui.PointerCancel})
	})
	el.OnPointerMove(func(x, y float32) {
		handle(ViewportInput{Kind: ViewportMove, X: x, Y: y, Button: -1})
	})
	el.OnScroll(func(e ui.ScrollEvent) bool {
		return handle(ViewportInput{Kind: ViewportScroll, X: e.X, Y: e.Y, DX: e.DX, DY: e.DY, Mods: e.Mods})
	})
	el.OnPinch(func(e ui.Pinch) {
		handle(ViewportInput{Kind: ViewportZoom, X: e.X, Y: e.Y, Scale: e.Scale})
	})
	return el.OnKey(func(e ui.KeyEvent) bool {
		return handle(ViewportInput{Kind: ui.InputKeyDown, Key: e.Key, Mods: e.Mods})
	})
}
