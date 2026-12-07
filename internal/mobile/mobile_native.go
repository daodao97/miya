package mobile

import (
	"runtime"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/widgets"
)

func (m *App) Font(size float32) float32 {
	if m.textScale > 0 {
		return size * m.textScale
	}
	return size
}

// Phone controls have a generous hit area independently of the icon size.
// Text controls grow with Dynamic Type rather than keeping a fixed height.
// They dim as a finger lands, as UIKit's buttons do, and fade back once
// it lifts.
func (m *App) phoneButton() ui.Element {
	b := m.phoneButtonBase()
	pressDim(b)
	return b
}

// phoneButtonBase is phoneButton without its press feedback, for controls
// that answer a finger otherwise: a row whose fill shows the touch, as a
// table view's cell, or a card or a round button that shrinks under it.
func (m *App) phoneButtonBase() ui.Element {
	// TODO(mygo 1.0): .TextColor(m.Pal.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.ButtonBase().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start), s.Gap(8), s.MinWidth(44), s.MinHeight(44), s.Padding(0, 10, 0, 10), s.Radius(10), s.TextColor(m.Pal.ink), s.FontSize(m.Font(15)))
}

// phoneCard is a tappable card or round button: it shrinks a little under
// a finger and springs back, as iOS's touch controls do.
func (m *App) phoneCard() ui.Element {
	return widgets.PressScale(m.phoneButtonBase())
}

// pressDimFade is how far a pressed button fades, to UIKit's highlight.
const pressDimFade = 0.35

// pressState is what pressDim keeps of a button between frames.
type pressState struct{ posed, pressed bool }

// pressDim dims b at once while it is pressed, and fades it back once let
// go, as a UIKit button's highlight. It poses the button only while the
// press shows, so that the many buttons at rest cost nothing.
func pressDim(b ui.Element) {
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	st := ui.Local(b, "miya-press-dim", func() pressState { return pressState{} })
	pressed := b.Pressed() && !b.IsDisabled()
	if pressed || st.posed {
		p := s.Transform{}
		if pressed {
			// Not posed the frame before, it shows dimmed at once.
			p.Fade = pressDimFade
		}
		b.AnimatePose(p, ui.Animation{Duration: widgets.FadeIn})
	}
	// Keep posing it until the fade back has played out: an element left
	// unposed jumps to rest.
	st.posed = pressed || st.posed && (st.pressed || b.Transitioning())
	st.pressed = pressed
}

// The switch track stays compact inside a full-height finger target, matching
// UISwitch proportions, knob elevation, and haptics.
func (m *App) PhoneSwitch(on *bool, label string) ui.Element {
	sw := ui.SwitchBase(on).Style(s.Width(51), s.Height(44), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Label(label)
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	if sw.Changed() {
		mobileFeedback(mygo.Haptics.Light)
	}
	target := float32(0)
	if *on {
		target = 1
	}
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
	pos := sw.Animate("knob", target, 160*time.Millisecond)
	offTrack := s.RGBA(120, 120, 128, 0.16)
	if m.Dark {
		offTrack = s.RGBA(120, 120, 128, 0.32)
	}
	background := offTrack.Mix(m.Pal.ok, pos)
	sw.Children(func() {
		// TODO(mygo 1.0): .Background(background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(51), s.Height(31), s.Radius(16), s.Background(background)).Children(func() {
			// TODO(mygo 1.0): .Left(2 + 20*pos) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Position(s.Absolute), s.Top(2), s.Left(2+20*pos), s.Width(27), s.Height(27), s.Radius(14), s.Background(s.RGB(255, 255, 255)), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: s.RGBA(0, 0, 0, 0.24)}))
		})
	})
	return sw
}

// Authorization choices use color to distinguish an available action from
// disabled native buttons, including in dark appearance.
func (m *App) ApprovalButton(key, label string, primary, disabled bool) ui.Element {
	p := m.Pal
	bg, fg := m.groupedSurface(), p.ink
	if primary {
		bg, fg = p.link, s.RGB(255, 255, 255)
	}
	if disabled {
		bg, fg = p.line, p.muted
	}
	// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := m.phoneButton().Disabled(disabled).Style(s.MinHeight(46), s.Padding(11, 16), s.Radius(mobileRadiusCard), s.Background(bg), s.Justify(s.Center)).Label(label)
	if !primary && !disabled {
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		b.Border(0.5, p.sep)
	}
	b.Children(func() {
		// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.FontSize(m.Font(15)), s.FontWeight(600), s.TextColor(fg))
	})
	return b
}

func mobileFeedback(play func()) {
	if runtime.GOOS == "ios" {
		play()
	}
}
