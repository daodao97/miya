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
	return ui.ButtonBase().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start), s.Gap(8), s.MinWidth(44), s.MinHeight(44), s.Padding(0, 10, 0, 10), s.Radius(10), s.TextColor(m.Pal.ink), s.FontSize(m.Font(15)))
}

// phoneCard is a tappable card or round button: it shrinks a little under
// a finger and springs back, as iOS's touch controls do.
func (m *App) phoneCard() ui.Element {
	return widgets.PressScale(m.phoneButtonBase())
}

// pressDimFade is how far a pressed button fades, to UIKit's highlight.
const pressDimFade = 0.35

func pressDim(button ui.Element) {
	opacity := ui.NewAnimated(1, ui.Animation{Duration: widgets.FadeIn, Ease: ui.Linear})
	button.Style(ui.LiveOpacity(opacity.Get))
	button.OnPress(func(down bool) {
		if down {
			opacity.Jump(1 - pressDimFade)
		} else {
			opacity.Set(1)
		}
	})
}

// The switch track stays compact inside a full-height finger target, matching
// UISwitch proportions, knob elevation, and haptics.
func (m *App) PhoneSwitch(on *bool, label string) ui.Element {
	value := ui.NewSignal(*on)
	sw := ui.SwitchBase(value).Style(s.Width(51), s.Height(44), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center)).Label(label)
	sw.OnChange(func() {
		*on = value.Peek()
		mobileFeedback(mygo.Haptics.Light)
	})
	pos := ui.NewAnimated(0, ui.Animation{Duration: 160 * time.Millisecond})
	if *on {
		pos.Jump(1)
	}
	ui.Watch(value.Get, func(on, _ bool) {
		if on {
			pos.Set(1)
		} else {
			pos.Set(0)
		}
	})
	offTrack := s.RGBA(120, 120, 128, 0.16)
	if m.Dark {
		offTrack = s.RGBA(120, 120, 128, 0.32)
	}
	background := func() s.Color { return offTrack.Mix(m.Pal.ok, pos.Get()) }
	sw.Children(func() {
		ui.Box().Style(s.Width(51), s.Height(31), s.Radius(16), s.Background(background)).Children(func() {
			ui.Box().Style(s.Position(s.Absolute), s.Top(2), s.Left(func() float32 { return 2 + 20*pos.Get() }), s.Width(27), s.Height(27), s.Radius(14), s.Background(s.RGB(255, 255, 255)), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: s.RGBA(0, 0, 0, 0.24)}))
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
	b := m.phoneButton().Disabled(disabled).Style(s.MinHeight(46), s.Padding(11, 16), s.Radius(mobileRadiusCard), s.Background(bg), s.Justify(s.Center)).Label(label)
	if !primary && !disabled {
		b.Style(s.BorderWidth(0.5), s.BorderColor(p.sep))
	}
	b.Children(func() {
		ui.Text(label).Style(s.FontSize(m.Font(15)), s.FontWeight(600), s.TextColor(fg))
	})
	return b
}

func mobileFeedback(play func()) {
	if runtime.GOOS == "ios" {
		play()
	}
}
