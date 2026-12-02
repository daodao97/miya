package mobile

import (
	"runtime"
	"time"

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
func (m *App) phoneButton(c *ui.Context) ui.Element {
	b := m.phoneButtonBase(c)
	pressDim(b)
	return b
}

// phoneButtonBase is phoneButton without its press feedback, for controls
// that answer a finger otherwise: a row whose fill shows the touch, as a
// table view's cell, or a card or a round button that shrinks under it.
func (m *App) phoneButtonBase(c *ui.Context) ui.Element {
	return ui.ButtonBase(c).Row().AlignItems(ui.Center).Justify(ui.Start).Gap(8).
		MinWidth(44).MinHeight(44).PaddingX(10).Radius(10).TextColor(m.Pal.ink).FontSize(m.Font(15))
}

// phoneCard is a tappable card or round button: it shrinks a little under
// a finger and springs back, as iOS's touch controls do.
func (m *App) phoneCard(c *ui.Context) ui.Element {
	return widgets.PressScale(m.phoneButtonBase(c))
}

// pressDimFade is how far a pressed button fades, to UIKit's highlight.
const pressDimFade = 0.35

// pressState is what pressDim keeps of a button between frames.
type pressState struct{ posed, pressed bool }

// pressDim dims b at once while it is pressed, and fades it back once let
// go, as a UIKit button's highlight. It poses the button only while the
// press shows, so that the many buttons at rest cost nothing.
func pressDim(b ui.Element) {
	st := ui.Local(b, "miya-press-dim", func() pressState { return pressState{} })
	pressed := b.Pressed() && !b.IsDisabled()
	if pressed || st.posed {
		p := ui.Pose{}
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

// The switch track stays compact inside a full-height finger target.
func (m *App) PhoneSwitch(c *ui.Context, on *bool, label string) ui.Element {
	sw := ui.SwitchBase(c, on).Size(51, 44).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).Label(label)
	target := float32(0)
	if *on {
		target = 1
	}
	pos := sw.Animate("knob", target, 140*time.Millisecond)
	background := m.Pal.line.Mix(m.Pal.ok, pos)
	sw.Children(func() {
		ui.Box(c).Size(51, 31).Radius(16).Background(background).Children(func() {
			ui.Box(c).Absolute().Top(2).Left(2+20*pos).Size(27, 27).Radius(14).Background(ui.RGB(255, 255, 255))
		})
	})
	return sw
}

// Authorization choices use color to distinguish an available action from
// disabled native buttons, including in dark appearance.
func (m *App) ApprovalButton(c *ui.Context, key, label string, primary, disabled bool) ui.Element {
	p := m.Pal
	bg, fg := p.Bg, p.ink
	if primary {
		bg, fg = p.link, p.Bg
	}
	if disabled {
		bg, fg = p.line, p.muted
	}
	b := m.phoneButton(c.Key(key)).Disabled(disabled).MinHeight(44).Padding(10, 16).Radius(22).
		Background(bg).Border(1, p.line).Justify(ui.Center).Label(label)
	if primary && !disabled {
		b.Border(1, bg)
	}
	b.Children(func() { ui.Text(c, label).FontSize(m.Font(14)).FontWeight(600).TextColor(fg) })
	return b
}

func mobileFeedback(play func()) {
	if runtime.GOOS == "ios" {
		play()
	}
}
