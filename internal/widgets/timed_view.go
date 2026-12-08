package widgets

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// TimedView rebuilds a component when its next deadline arrives. The
// deadline belongs to that component and is canceled when it is replaced.
func TimedView(track func(), view func(after func(time.Duration))) {
	ctx := ui.Current()
	revision := ui.NewSignal[uint64](0)
	var cancel func()
	var due time.Time
	clear := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(clear)
	after := func(delay time.Duration) {
		at := ctx.Now().Add(delay)
		if cancel != nil {
			if !at.Before(due) {
				return
			}
			cancel()
		}
		due = at
		cancel = ctx.After(delay, func() {
			cancel = nil
			revision.Update(func(v uint64) uint64 { return v + 1 })
		})
	}
	if track != nil {
		ui.Effect(func() {
			track()
			revision.Set(revision.Peek() + 1)
		})
	}
	ui.DynamicOn(revision.Get, func(_ uint64) {
		clear()
		view(after)
	})
}
