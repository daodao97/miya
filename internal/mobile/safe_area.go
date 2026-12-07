package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func safeAreaPadding(insets ui.Reader[ui.Insets]) s.Attr {
	return s.Dynamic(func() s.Attr {
		a := insets.Get()
		return s.Padding(a.Top, a.Right, a.Bottom, a.Left)
	})
}

// safeArea is the room the system's chrome takes from the window, which
// ui.Context.SafeArea returns as four values, kept as one for the views
// that pass it around.
type safeArea struct{ Top, Right, Bottom, Left float32 }

func safeAreaOf() safeArea {
	insets := ui.Current().SafeArea().Get()
	return safeArea{insets.Top, insets.Right, insets.Bottom, insets.Left}
}
