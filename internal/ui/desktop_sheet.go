package desktopui

import (
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// nativeSheetSpec describes a desktop modal form dialog that presents as a real
// AppKit sheet (beginSheet with mygo.VibrancySheet) on macOS and falls back to
// an in-window ui.DialogBase on other platforms or in headless tests where no
// native parent window is attached.
type nativeSheetSpec struct {
	Key         string
	Title       string
	Width       int
	Height      int
	Padding     float32
	Gap         float32
	Parent      func() *mygo.Window
	Open        func() bool
	Close       func()
	Content     func(close func())
	FallbackBox func(box ui.Element)
}

func (app *App) nativeSheetParent(spec nativeSheetSpec) *mygo.Window {
	if spec.Parent != nil {
		if w := spec.Parent(); w != nil && !w.IsDestroyed() {
			return w
		}
	}
	w := app.hostWindow()
	if w != nil && !w.IsDestroyed() {
		return w
	}
	return nil
}

func (app *App) nativeSheetOptions(parent *mygo.Window, spec nativeSheetSpec, onClose func()) mygo.WindowOptions {
	w, h := spec.Width, spec.Height
	if w <= 0 {
		w = 520
	}
	if h <= 0 {
		h = 420
	}
	return mygo.WindowOptions{
		Parent:            parent,
		Modal:             true,
		Title:             spec.Title,
		Width:             w,
		Height:            h,
		UseContentSize:    true,
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		DisableResize:     true,
		DisableFullScreen: true,
		Vibrancy:          mygo.VibrancySheet,
		BackgroundColor:   windowBackground(app),
		Content:           ui.View(func() { app.renderNativeSheet(spec, onClose) }),
	}
}

func (app *App) renderNativeSheet(spec nativeSheetSpec, onClose func()) {
	c := ui.Current()
	widgets.UseInterfaceLanguage()
	app.bindWindowTheme(c)
	ui.Shortcut(0, ui.KeyEscape, func() {
		if onClose != nil {
			onClose()
		}
	})
	pad := spec.Padding
	if pad <= 0 {
		pad = 22
	}
	gap := spec.Gap
	if gap <= 0 {
		gap = 14
	}
	c.Root().Key(spec.Key).Role(ui.RoleDialog).Label(spec.Title).Style(
		s.Direction(s.Vertical),
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(pad),
		s.Gap(gap),
		s.TextColor(widgets.Ink),
		s.Background(func() s.Color {
			if c.Vibrancy().Get() && !c.Preferences().ReduceTransparency {
				return s.Transparent
			}
			return widgets.Panel
		}),
	).Children(func() {
		spec.Content(func() {
			if onClose != nil {
				onClose()
			}
		})
	})
}

func (app *App) nativeModalSheet(spec nativeSheetSpec) {
	canNative := func() bool {
		return runtime.GOOS == "darwin" && !app.Mobile && app.nativeSheetParent(spec) != nil
	}

	var sheetWin *mygo.Window
	nativeActive := ui.NewSignal(false)

	closeNative := func() {
		if sheetWin != nil {
			w := sheetWin
			sheetWin = nil
			nativeActive.Set(false)
			if !w.IsDestroyed() {
				w.Close()
			}
		}
	}

	ui.OnCleanup(closeNative)

	ui.Watch(func() bool {
		app.revSignal().Get()
		return spec.Open()
	}, func(want, _ bool) {
		if want {
			if sheetWin != nil || !canNative() {
				return
			}
			parent := app.nativeSheetParent(spec)
			if parent == nil {
				return
			}
			var w *mygo.Window
			w = mygo.NewWindow(app.nativeSheetOptions(parent, spec, func() {
				if w != nil && !w.IsDestroyed() {
					w.Close()
				}
			}))
			sheetWin = w
			nativeActive.Set(true)
			remove := uiruntime.AddCompanionWindow(w)
			w.OnClosed(func() {
				remove()
				if sheetWin == w {
					sheetWin = nil
					nativeActive.Set(false)
				}
				if spec.Open() {
					spec.Close()
					app.Bump()
				}
			})
			return
		}
		closeNative()
	})

	fallbackOpen := ui.NewSignal(spec.Open() && !canNative())
	ui.Watch(func() bool {
		app.revSignal().Get()
		return spec.Open() && !nativeActive.Get() && !canNative()
	}, func(v, _ bool) { fallbackOpen.Set(v) })
	ui.Watch(fallbackOpen.Get, func(v, _ bool) {
		if !v && spec.Open() && !nativeActive.Peek() {
			spec.Close()
			app.Bump()
		}
	})

	ui.DialogBase(fallbackOpen, func(backdrop, box ui.Element) {
		widgets.DialogMotion(backdrop, box)
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, 0.30)))
		if spec.Key != "" {
			box.Key(spec.Key)
		}
		box.Label(spec.Title)
		if spec.FallbackBox != nil {
			spec.FallbackBox(box)
		} else {
			w := float32(spec.Width)
			if w <= 0 {
				w = 520
			}
			pad := spec.Padding
			if pad <= 0 {
				pad = 22
			}
			gap := spec.Gap
			if gap <= 0 {
				gap = 14
			}
			box.Style(
				s.Direction(s.Vertical),
				s.Width(w),
				s.MaxWidth(s.Percent(92)),
				s.MaxHeight(s.Percent(88)),
				s.Padding(pad),
				s.Gap(gap),
				s.Background(widgets.Panel),
				s.BorderWidth(1),
				s.BorderColor(widgets.Border),
				s.Radius(14),
				s.Shadow(s.BoxShadow{Y: 18, Blur: 48, Color: s.RGBA(0, 0, 0, 0.22)}),
				s.TextColor(widgets.Ink),
			)
		}
		spec.Content(func() { fallbackOpen.Set(false) })
	})
}
