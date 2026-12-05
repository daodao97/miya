package widgets

import (
	"time"

	"github.com/egoist/mygo/ui"
)

type scrollActivity struct {
	position ui.ScrollState
	lastY    float32
	lastMaxY float32
	until    time.Time
}

// ScrollbarsWhileScrolling shows the list's scrollbar only while it moves,
// instead of on hover, and keeps it briefly after scrolling stops.
// It also reports the distance to the end and whether the offset advanced
// while the scroll range stayed the same.
func ScrollbarsWhileScrolling(c *ui.Context, list ui.Element) (remaining float32, towardEnd bool) {
	s := ui.Local(list, "scrollbars-while-scrolling", func() scrollActivity { return scrollActivity{} })
	list.TrackScroll(&s.position)
	now := c.Now()
	y, maxY := s.position.Y, s.position.MaxY
	if s.lastMaxY > 0 && y != s.lastY {
		s.until = now.Add(600 * time.Millisecond)
	}
	towardEnd = maxY > 0 && maxY == s.lastMaxY && y > s.lastY
	s.lastY, s.lastMaxY = y, maxY
	visible := now.Before(s.until)
	list.Scrollbars(visible).KeepScrollbars(visible)
	if visible {
		c.After(s.until.Sub(now))
	}
	return maxY - y, towardEnd
}
