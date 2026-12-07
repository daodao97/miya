package widgets

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
// ScrollbarsWhileScrolling shows the list's scrollbar only while it moves,
// instead of on hover, and keeps it briefly after scrolling stops.
// It returns the bound *ui.ScrollState so callers can follow Y() and MaxY().
func ScrollbarsWhileScrolling(list ui.Element) *ui.ScrollState {
	c := ui.Current()
	st := ui.NewScrollState()
	list.TrackScroll(st)
	visible := ui.NewSignal(false)
	var lastY, lastMaxY float32
	var cancel func()
	ui.Watch(func() [2]float32 {
		return [2]float32{st.Y(), st.MaxY()}
	}, func(pos, _ [2]float32) {
		y, maxY := pos[0], pos[1]
		moved := lastMaxY > 0 && y != lastY
		lastY, lastMaxY = y, maxY
		if moved {
			visible.Set(true)
			if cancel != nil {
				cancel()
			}
			cancel = c.After(600*time.Millisecond, func() {
				visible.Set(false)
			})
		}
	})
	ui.Effect(func() {
		v := visible.Get()
		list.Scrollbars(v).KeepScrollbars(v)
	})
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	return st
}
