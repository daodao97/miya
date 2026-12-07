package widgets

import (
	"time"

	s "github.com/egoist/mygo/style"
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
//	panel.AttachedOrigin().Style(widgets.PopoverMotion)
var PopoverMotion = s.Of(
	s.Enter(s.Opacity(0), s.Scale(0.96), s.Y(-4)),
	s.Exit(s.Opacity(0), s.Scale(0.98)),
	ui.Animate(&ui.Transition{
		Animation:    SpringQuick,
		ExitDuration: FadeOut,
		ExitEase:     ui.EaseOut,
		Flip:         true,
		Opacity:      true,
		Pose:         true,
		Shadow:       true,
	}),
)

// DialogMotion gives a DialogBase its motion: the backdrop, and the panel
// in it, fade in as the panel settles from a little smaller, and fade out
// together. Call this from the DialogBase's function, before building the panel.
func DialogMotion(backdrop, panel ui.Element) {
	panel.Style(
		s.Enter(s.Opacity(0), s.Scale(0.96), s.Y(6)),
		s.Exit(s.Opacity(0)),
		ui.Animate(&ui.Transition{
			Animation:    SpringSheet,
			ExitDuration: FadeOut,
			ExitEase:     ui.EaseOut,
			Opacity:      true,
			Pose:         true,
			Shadow:       true,
		}),
	)
}

// EnterPose brings e in from pose the first time it is built, and leaves
// it at its place afterwards, as a sheet or a card arriving in a parent
// that is itself new, where an Enter style does not play.
func EnterPose(e ui.Element, from s.Transform, a ui.Animation) {
	t := ui.NewAnimated(0, a)
	t.Set(1)
	e.Style(s.Pose(func() s.Transform {
		k := t.Get()
		if k == 1 {
			return s.Transform{}
		}
		var out s.Transform
		out.X = from.X * (1 - k)
		out.Y = from.Y * (1 - k)
		out.Z = from.Z * (1 - k)
		out.Rotate = from.Rotate * (1 - k)
		if from.Scale != 0 {
			out.Scale = from.Scale + (1-from.Scale)*k
		}
		if from.ScaleX != 0 {
			out.ScaleX = from.ScaleX + (1-from.ScaleX)*k
		}
		if from.ScaleY != 0 {
			out.ScaleY = from.ScaleY + (1-from.ScaleY)*k
		}
		return out
	}))
}

// Disclosure is the motion of what a disclosure shows: the section grows
// open from its top and fades in, and closes back up, as an outline
// view's rows. Give it to the element shown while open, in a parent that
// stays. What follows it in its column slides with it only with a
// transition of its own, Follow or RowMotion, on the same spring; without
// one it jumps to its place, so give it to the siblings after the section,
// and to the section's column where that column's siblings follow it.
var Disclosure = s.Of(
	s.Enter(s.Opacity(0), s.Collapse(true)),
	s.Exit(s.Opacity(0), s.Collapse(true)),
	ui.Animate(&ui.Transition{
		Animation: SpringSmooth,
		Opacity:   true,
		Shadow:    true,
	}),
)

// Follow moves an element to where the layout puts it on the spring of
// Disclosure and RowMotion, so that it slides as something before it opens,
// closes, comes or goes, rather than jumping there. Moving with a scroll
// or a resized window is not a change and does not animate.
var Follow = ui.Animate(&ui.Transition{Animation: SpringSmooth, Position: true})

// RowMotion is a row of a list built in a Column: rows added grow in,
// rows removed collapse, and the rest slide to their places, as a
// table view's rows. Give it to every row, so that each slides as those
// before it change. Rows of a ui.List do not take it; their parts can.
var RowMotion = s.Of(
	s.Enter(s.Opacity(0), s.Collapse(true)),
	s.Exit(s.Opacity(0), s.Collapse(true)),
	ui.Animate(&ui.Transition{
		Animation: SpringSmooth,
		Position:  true,
		Opacity:   true,
	}),
)

// Reveal is something appearing where it stands, as a banner, a card or a
// hint: it rises a little as it fades in, and fades away in place. It
// takes no room on its way out, so put it where what follows may move.
var Reveal = s.Of(
	s.Enter(s.Opacity(0), s.Y(6)),
	s.Exit(s.Opacity(0)),
	ui.Animate(&ui.Transition{
		Animation:    SpringSmooth,
		ExitDuration: FadeOut,
		Opacity:      true,
		Pose:         true,
		Shadow:       true,
	}),
)

// FoldReveal is what a fold shows inside a row of a ui.List, as a tool
// call's details in a message: it rises in as Reveal does, and goes at
// once as the fold closes. A list does not glide its rows as one of them
// grows, so a section collapsing there would fade over the rows that
// already moved up into its place.
var FoldReveal = s.Of(
	s.Enter(s.Opacity(0), s.Y(6)),
	ui.Animate(&ui.Transition{
		Animation: SpringSmooth,
		Opacity:   true,
		Pose:      true,
		Shadow:    true,
	}),
)

// CrossFade is a view taking another's place in the same slot, as a page
// of settings or another conversation: the old fades out under the new
// fading in, neither moving. Key each by what it shows, in a parent that
// stays, so that a change of key crosses them.
var CrossFade = s.Of(
	s.Enter(s.Opacity(0)),
	s.Exit(s.Opacity(0)),
	ui.Animate(&ui.Transition{
		Animation:    ui.Animation{Duration: FadeIn, Ease: ui.EaseOut},
		ExitDuration: FadeOut,
		Opacity:      true,
		Shadow:       true,
	}),
)

// PaneFadeIn is a pane beside the page opening, as a sidebar or an
// inspector: it fades in at its place, its width following the layout at
// once so that nothing lags a divider's drag. It goes at once: the page
// takes its room in the same frame, and a copy fading under the page
// would show through it.
var PaneFadeIn = s.Of(
	s.Enter(s.Opacity(0)),
	ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: FadeIn, Ease: ui.EaseOut},
		Opacity:   true,
		Shadow:    true,
	}),
)

// SwapFade is a small piece of content changing in place, as a label or a
// button's icon: through a short blur, the old drifting up and the new up
// into place.
var SwapFade = s.Of(
	s.Enter(s.Opacity(0), s.Y(3), s.Blur(2)),
	s.Exit(s.Opacity(0), s.Y(-3), s.Blur(2)),
	ui.Animate(&ui.Transition{
		Animation:    ui.Animation{Duration: FadeIn, Ease: ui.EaseOut},
		ExitDuration: FadeOut,
		Opacity:      true,
		Pose:         true,
		Shadow:       true,
	}),
)

// HoverColors fades an element's fill and border as hover or selection
// changes them, rather than switching them at once.
var HoverColors = ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: HoverFade, Ease: ui.EaseOut}})

// Turn rotates e by deg while open is true, springing back to 0 when false.
// open may be a bool, func() bool, or ui.Reader[bool].
func Turn(e ui.Element, open any, deg float32) ui.Element {
	switch v := open.(type) {
	case bool:
		target := float32(0)
		if v {
			target = deg
		}
		return e.Style(s.Rotate(target), ui.Animate(&ui.Transition{Animation: SpringQuick, Pose: true}))
	case func() bool:
		return e.Style(s.Rotate(func() float32 {
			if v() {
				return deg
			}
			return 0
		}), ui.Animate(&ui.Transition{Animation: SpringQuick, Pose: true}))
	case ui.Reader[bool]:
		return e.Style(s.Rotate(func() float32 {
			if v.Get() {
				return deg
			}
			return 0
		}), ui.Animate(&ui.Transition{Animation: SpringQuick, Pose: true}))
	default:
		panic("widgets.Turn: open must be bool, func() bool, or ui.Reader[bool]")
	}
}

// PressScale shrinks e a little while it is pressed and springs it back
// once let go, as a touch control on iOS answers a finger.
func PressScale(e ui.Element) ui.Element {
	return e.Style(s.Pressed(s.Scale(0.96)), ui.Animate(&ui.Transition{Animation: SpringQuick, Pose: true}))
}
