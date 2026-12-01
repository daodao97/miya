package mobile

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// The composer's look, as a phone's own controls draw: a surface a step
// lighter than the page with a faint edge, monochrome glyphs, and changes
// that move rather than cut.

// composerSurface is the composer's fill: a step lighter than the page.
func (m *App) composerSurface() ui.Color {
	if m.Pal.Bg == DarkPalette.Bg {
		return ui.Hex("#222224")
	}
	return m.Pal.surface
}

// composerEdge is the hairline around the composer, which lifts it off the
// page.
func (m *App) composerEdge() ui.Color {
	if m.Pal.Bg == DarkPalette.Bg {
		return ui.RGBA(255, 255, 255, 0.075)
	}
	return ui.RGBA(0, 0, 0, 0.06)
}

// raised is a fill a step lighter than the composer: a tile or a chosen
// glyph's disc.
func (m *App) raised() ui.Color {
	return m.composerSurface().Mix(m.Pal.ink, 0.07)
}

// morphTime is how long after what the composer shows changes its box
// and its parts move: long enough for the spring to rest.
const morphTime = 450 * time.Millisecond

// morphSpring is the composer's change: quick, with a touch of bounce, as
// a phone's own sheets and menus move.
var morphSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.12}}

// composerMorph is how the composer's box changes as it opens and closes:
// its place and its size on one spring, so that it grows up from its
// bottom, which stays on the page's. Only then: as the page lays out
// again, as the keyboard comes, the box is where it goes at once.
func (m *App) composerMorph(c *ui.Context) ui.ElementTransition {
	if c.Now().Before(m.morphUntil) {
		c.After(m.morphUntil.Sub(c.Now()))
		return ui.ElementTransition{Animation: &morphSpring}
	}
	return ui.ElementTransition{Duration: -1}
}

// crossFade is how what the composer shows comes and goes as it changes:
// each fades through a little blur where it stands, and moves no other
// way. Only a change of what it shows fades in; what is there as the page
// opens is there at once, to be touched at once.
func (m *App) crossFade() ui.ElementTransition {
	t := ui.ElementTransition{
		// Shadows alone, which these have none of: nothing else animates,
		// as their place and size follow the layout at once.
		Shadows:      true,
		Exit:         &ui.Motion{Opacity: 0, Blur: 2},
		Duration:     180 * time.Millisecond,
		ExitDuration: 120 * time.Millisecond,
	}
	if m.morphing {
		t.Enter = &ui.Motion{Opacity: 0, Blur: 2}
	}
	return t
}

// noteCompose notes, once a frame, whether what the composer shows changed
// since the frame before: what comes in then fades in, and the box moves.
func (m *App) noteCompose(c *ui.Context) {
	m.morphing = m.compose != m.shownCompose
	if m.morphing {
		m.morphUntil = c.Now().Add(morphTime)
	}
	m.shownCompose = m.compose
}

// attachmentCard is a match identity: an attachment's tile in the panel and
// its card in the stack are one, and fly from one to the other.
type attachmentCard struct{ path string }

// fadeX fades a row that scrolls sideways out at its ends, start and end
// as fractions of its width: what goes on past them dims away rather than
// being cut.
func fadeX(e ui.Element, start, end float32) ui.Element {
	black := ui.RGB(0, 0, 0)
	stops := []ui.GradientStop{{Color: black, At: 0}, {Color: black, At: 1 - end}, {Color: ui.Transparent, At: 1}}
	if start > 0 {
		stops = []ui.GradientStop{{Color: ui.Transparent, At: 0}, {Color: black, At: start}, {Color: black, At: 1 - end}, {Color: ui.Transparent, At: 1}}
	}
	return e.MaskLinearGradient(ui.LinearGradient{Angle: 90, Stops: stops})
}
