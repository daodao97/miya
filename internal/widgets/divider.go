package widgets

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ResizeDivider follows the pointer in window coordinates, so resizing the
// pane does not move the coordinate system used by the active drag.
func ResizeDivider(divider ui.Element, marginRight float32, resize func(float32)) {
	dragging := ui.NewSignal(false)
	hovered := ui.NewSignal(false)
	var previous float32
	divider.OnHover(hovered.Set).OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				previous = ev.Window.X
				dragging.Set(true)
			}
		case ui.PointerMove:
			if dragging.Peek() {
				delta := ev.Window.X - previous
				previous = ev.Window.X
				resize(delta)
			}
		case ui.PointerCancel, ui.PointerRelease:
			dragging.Set(false)
		}
	}).Children(func() {
		ui.Box().Style(s.Width(1), s.Height(s.Fill), s.Margin(0, marginRight, 0, 0), s.Background(func() s.Color {
			if hovered.Get() || dragging.Get() {
				return Muted
			}
			return Line
		}))
	})
}
