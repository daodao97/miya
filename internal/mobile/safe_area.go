package mobile

import "github.com/egoist/mygo/ui"

// safeArea is the room the system's chrome takes from the window, which
// ui.Context.SafeArea returns as four values, kept as one for the views
// that pass it around.
type safeArea struct{ Top, Right, Bottom, Left float32 }

func safeAreaOf() safeArea {
	c := ui.Current()
	// TODO(mygo 1.0): c.SafeArea() returns a ui.Reader[ui.Insets] in 1.0: read it with Get in a binding to follow it
	top, right, bottom, left := c.SafeArea()
	return safeArea{top, right, bottom, left}
}
