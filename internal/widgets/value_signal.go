package widgets

import "github.com/egoist/mygo/ui"

// ValueSignal binds a widget to a draft in the view model. The draft is the
// value read by save and submit handlers, and the signal owns the widget's
// edits for the lifetime of the view.
//
// Do not read *value inside OnChange: OnChange runs inside the input event's
// reactive batch before Watch flushes *value. Read signal.Peek() instead (or
// use ui.NewSignal directly when no backing field is needed).
func ValueSignal[T comparable](value *T) *ui.Signal[T] {
	signal := ui.NewSignal(*value)
	ui.Watch(signal.Get, func(next, _ T) {
		*value = next
	})
	return signal
}
