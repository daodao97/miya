package widgets

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Miya's motion follows AppKit's and UIKit's: springs that do not bounce,
// or barely, for things that move; short fades for things that only come
// and go; and nothing that makes the person wait. Every surface takes its
// motion from here, so that a popover in the composer and one in the
// sidebar open alike. While the system asks for less motion, MyGo keeps
// the fades and drops the movement.

// SpringQuick moves small things: a chevron turning, a control's knob, a
// badge. SwiftUI's .snappy at 0.3 s.
var SpringQuick = ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.1}}

// SpringSmooth moves layout: a section opening, a panel sliding in, rows
// making room. SwiftUI's .smooth, a little quicker, as AppKit's animator
// moves split views.
var SpringSmooth = ui.Animation{Spring: ui.SpringOptions{Duration: 380 * time.Millisecond}}

// SpringSheet brings a dialog or a sheet in: quick, settling with the
// slightest give, as a macOS sheet or an iOS form sheet.
var SpringSheet = ui.Animation{Spring: ui.SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0.08}}

// Fade durations: things appear a little more slowly than they go.
const (
	FadeIn  = 180 * time.Millisecond
	FadeOut = 120 * time.Millisecond
	// HoverFade is how long a hover or selection fill takes to change.
	HoverFade = 120 * time.Millisecond
)

// PopoverMotion is a popover's or a menu's panel coming out of its anchor:
// it grows from the edge nearest the anchor as it fades in, and fades away
// quickly. Use it on a panel attached to an anchor, which PopoverBase's
// is, together with AttachedOrigin:
//
//	panel.AttachedOrigin().Transition(widgets.PopoverMotion)
var PopoverMotion = ui.ElementTransition{
	Animation:    &SpringQuick,
	Enter:        &ui.Motion{Opacity: 0, Scale: 0.96, Y: -4, Flip: true},
	Exit:         &ui.Motion{Opacity: 0, Scale: 0.98},
	ExitDuration: FadeOut,
	ExitEase:     ui.EaseOut,
	// Its place follows the anchor at once; only coming and going moves.
	Shadows: true,
}

// DialogMotion gives a DialogBase its motion: the backdrop, and the panel
// in it, fade in as the panel settles from a little smaller, and fade out
// together. A panel in a DialogBase cannot take a Transition of its own,
// as the backdrop around it is new in the frame it opens, so it is posed:
// call this from the DialogBase's function, before building the panel.
func DialogMotion(c *ui.Context, backdrop, panel ui.Element) {
	backdrop.Transition(ui.ElementTransition{
		Duration:     FadeIn,
		ExitDuration: FadeOut,
		Enter:        &ui.Motion{Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
		// Its colors may change while it shows, as a palette's results
		// load; nothing else of it moves.
		Shadows: true,
	})
	EnterPose(c, panel, ui.Pose{Scale: 0.96, Y: 6}, SpringSheet)
}

// EnterPose brings e in from pose the first time it is built, and leaves
// it at its place afterwards, as a sheet or a card arriving in a parent
// that is itself new, where an ElementTransition's Enter does not play.
func EnterPose(c *ui.Context, e ui.Element, from ui.Pose, a ui.Animation) {
	entered := ui.Local(e, "miya-entered", func() bool { return false })
	p := ui.Pose{}
	if !*entered {
		p, *entered = from, true
		c.Invalidate()
	}
	e.AnimatePose(p, a)
}

// Disclosure is the motion of what a disclosure shows: the section grows
// open from its top and fades in, and closes back up, as an outline
// view's rows. Give it to the element shown while open, in a parent that
// stays. What follows it in its column slides with it only with a
// transition of its own, Follow or RowMotion, on the same spring; without
// one it jumps to its place, so give it to the siblings after the section,
// and to the section's column where that column's siblings follow it.
var Disclosure = ui.ElementTransition{
	Animation: &SpringSmooth,
	Enter:     &ui.Motion{Opacity: 0, Collapse: true},
	Exit:      &ui.Motion{Opacity: 0, Collapse: true},
	Shadows:   true,
}

// Follow moves an element to where the layout puts it on the spring of
// Disclosure and RowMotion, so that it slides as something before it opens,
// closes, comes or goes, rather than jumping there. Moving with a scroll
// or a resized window is not a change and does not animate.
var Follow = ui.ElementTransition{Animation: &SpringSmooth, Position: true}

// RowMotion is a row of a list built in a Column: rows added grow in,
// rows removed collapse, and the rest slide to their places, as a
// table view's rows. Give it to every row, so that each slides as those
// before it change. Rows of a ui.List do not take it; their parts can.
var RowMotion = ui.ElementTransition{
	Animation: &SpringSmooth,
	Position:  true,
	Enter:     &ui.Motion{Opacity: 0, Collapse: true},
	Exit:      &ui.Motion{Opacity: 0, Collapse: true},
}

// Reveal is something appearing where it stands, as a banner, a card or a
// hint: it rises a little as it fades in, and fades away in place. It
// takes no room on its way out, so put it where what follows may move.
var Reveal = ui.ElementTransition{
	Animation:    &SpringSmooth,
	Enter:        &ui.Motion{Opacity: 0, Y: 6},
	Exit:         &ui.Motion{Opacity: 0},
	ExitDuration: FadeOut,
	Shadows:      true,
}

// FoldReveal is what a fold shows inside a row of a ui.List, as a tool
// call's details in a message: it rises in as Reveal does, and goes at
// once as the fold closes. A list does not glide its rows as one of them
// grows, so a section collapsing there would fade over the rows that
// already moved up into its place.
var FoldReveal = ui.ElementTransition{
	Animation: &SpringSmooth,
	Enter:     &ui.Motion{Opacity: 0, Y: 6},
	Shadows:   true,
}

// CrossFade is a view taking another's place in the same slot, as a page
// of settings or another conversation: the old fades out under the new
// fading in, neither moving. Key each by what it shows, in a parent that
// stays, so that a change of key crosses them.
var CrossFade = ui.ElementTransition{
	Duration:     FadeIn,
	ExitDuration: FadeOut,
	Enter:        &ui.Motion{Opacity: 0},
	Exit:         &ui.Motion{Opacity: 0},
	Shadows:      true,
}

// PaneFadeIn is a pane beside the page opening, as a sidebar or an
// inspector: it fades in at its place, its width following the layout at
// once so that nothing lags a divider's drag. It goes at once: the page
// takes its room in the same frame, and a copy fading under the page
// would show through it.
var PaneFadeIn = ui.ElementTransition{
	Duration: FadeIn,
	Enter:    &ui.Motion{Opacity: 0},
	Shadows:  true,
}

// SwapFade is a small piece of content changing in place, as a label or a
// button's icon: through a short blur, the old drifting up and the new up
// into place.
var SwapFade = ui.ElementTransition{
	Duration:     FadeIn,
	ExitDuration: FadeOut,
	Enter:        &ui.Motion{Opacity: 0, Y: 3, Blur: 2},
	Exit:         &ui.Motion{Opacity: 0, Y: -3, Blur: 2},
	Shadows:      true,
}

// HoverColors fades an element's fill and border as hover or selection
// changes them, rather than switching them at once.
var HoverColors = ui.ElementTransition{Colors: true, Duration: HoverFade}

// SlideIn returns the motion of a panel coming in from an edge of the
// window, as an inspector or a drawer: dx and dy say where it comes from,
// as -1 from the left or 1 from the bottom. It slides in by its own size.
func SlideIn(dx, dy float32) ui.ElementTransition {
	m := &ui.Motion{Opacity: 1, XPercent: dx * 100, YPercent: dy * 100}
	return ui.ElementTransition{Animation: &SpringSmooth, Enter: m, Exit: m, Shadows: true}
}

// Turn returns the angle of a disclosure chevron, turning on a spring to
// deg while open and back to 0, and rotates e by it.
func Turn(e ui.Element, open bool, deg float32) ui.Element {
	target := float32(0)
	if open {
		target = deg
	}
	return e.Rotate(e.AnimateTo("miya-turn", target, SpringQuick))
}

// PressScale shrinks e a little while it is pressed and springs it back
// once let go, as a touch control on iOS answers a finger.
func PressScale(e ui.Element) ui.Element {
	p := ui.Pose{}
	if e.Pressed() {
		p = ui.Pose{Scale: 0.96}
	}
	e.AnimatePose(p, SpringQuick)
	return e
}
