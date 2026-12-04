//go:build darwin && !ios

package desktopui

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var loadTerminalInputSource = sync.OnceValues(func() (func() func(), error) {
	carbon, err := purego.Dlopen("/System/Library/Frameworks/Carbon.framework/Carbon", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	foundation, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}

	var copyCurrent, copyLayout func() uintptr
	var selectSource func(uintptr) int32
	var equal func(uintptr, uintptr) bool
	var release func(uintptr)
	for _, symbol := range []struct {
		lib  uintptr
		name string
		fn   any
	}{
		{carbon, "TISCopyCurrentKeyboardInputSource", &copyCurrent},
		{carbon, "TISCopyCurrentASCIICapableKeyboardLayoutInputSource", &copyLayout},
		{carbon, "TISSelectInputSource", &selectSource},
		{foundation, "CFEqual", &equal},
		{foundation, "CFRelease", &release},
	} {
		address, err := purego.Dlsym(symbol.lib, symbol.name)
		if err != nil {
			return nil, err
		}
		purego.RegisterFunc(symbol.fn, address)
	}
	return func() func() {
		previous := copyCurrent()
		if previous == 0 {
			return nil
		}
		layout := copyLayout()
		if layout == 0 {
			release(previous)
			return nil
		}
		if equal(previous, layout) || selectSource(layout) != 0 {
			release(layout)
			release(previous)
			return nil
		}
		return func() {
			defer release(previous)
			defer release(layout)
			// Leave a newer choice intact if the user or macOS already
			// switched input sources after we selected the terminal layout.
			if current := copyCurrent(); current != 0 {
				defer release(current)
				if equal(current, layout) {
					selectSource(previous)
				}
			}
		}
	}, nil
})

func selectTerminalInputSource() func() {
	app := objc.ID(objc.GetClass("NSRunningApplication")).Send(objc.RegisterName("currentApplication"))
	if !objc.Send[bool](app, objc.RegisterName("isActive")) {
		return nil
	}
	if switchSource, err := loadTerminalInputSource(); err == nil {
		return switchSource()
	}
	return nil
}
