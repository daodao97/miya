package mobile

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/imagepicker"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	phonetransfer "miya/internal/phone/transfer"
	"miya/internal/textutil"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// composerMode is what the composer shows in place of its text: the text,
// the strip of agents and models or of permissions, or the effort bar. The
// draft stays as it was; choosing puts the text back.
type composerMode int

const (
	composeText composerMode = iota
	composeModels
	composePermissions
	composeEffort
)

// inComposer reports whether a request is answered in the composer: an
// approval, with its options in a list. Questions, forms and taking over
// the desktop keep their cards and pages.
func inComposer(a interaction.Request) bool {
	switch a.Kind() {
	case interaction.Questions, interaction.Form, interaction.DesktopControl:
		return false
	}
	return true
}

// composerRequest is the approval the open conversation waits on that the
// composer answers, and how many more wait after it.
func (m *App) composerRequest() (interaction.Request, int, bool) {
	var first interaction.Request
	found, more := false, 0
	for _, a := range m.ApprovalsFor(m.Viewer.Current().ServerID) {
		if !inComposer(a) {
			continue
		}
		if found {
			more++
			continue
		}
		first, found = a, true
	}
	return first, more, found
}

// requestPanel is an approval at the top of the composer: what is asked and
// its options in a list. What is written below answers it too: sending it
// denies the request and tells the agent what to do instead.
func (m *App) requestPanel(a interaction.Request, more int) {
	p := m.Pal
	id := string(a.ID)
	l := m.lookOf(a)
	pending := m.ApprovalPending[id]
	ui.Column().Key("request:"+id).Style(style.Width(style.Fill), style.Padding(8, 6, 2, 0), style.Gap(10)).Children(func() {
		m.requestHeader(l, p.surface)
		m.approvalBody(l.view, p.Bg, true)
		ui.Column().Key("options").Style(style.Width(style.Fill)).Children(func() {
			option := func(key, icon, label string) bool {
				// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
				b := m.phoneButton().Style(style.Width(style.Fill), style.MinHeight(46), style.Padding(0, 4, 0, 4), style.Gap(12)).Label(label).Disabled(pending)
				b.Children(func() {
					widgets.Icon(icon, 18, p.muted)
					// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(label).Style(style.FontSize(m.Font(16)), style.TextColor(p.ink), style.Grow(1), style.MinWidth(0))
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				return b.Clicked()
			}
			if option("allow", "check", tr("Allow once")) {
				m.submitApproval(a, interaction.Response{Action: interaction.Allow}, false)
			}
			// The line starts where the options' words do.
			ui.Row().Key("rule").Style(style.Width(style.Fill), style.Padding(0, 0, 0, 34)).Children(func() {
				// TODO(mygo 1.0): .Background(p.sep) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Grow(1), style.Height(0.5), style.Background(p.sep))
			})
			if option("deny", "x", tr("Deny")) {
				m.submitApproval(a, interaction.Response{Action: interaction.Decline}, false)
			}
		})
		m.requestError(id)
		if more > 0 {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf(tr("%d more requests after this one"), more).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
		}
		// TODO(mygo 1.0): hairline no longer takes a context: give the key to the element it makes with .Key
		m.hairline()
	})
}

// denyAndReply denies the request the composer shows and sends the draft
// into the running turn, telling the agent what to do instead.
func (m *App) denyAndReply(a interaction.Request) {
	m.submitApproval(a, interaction.Response{Action: interaction.Decline}, false)
	m.sendFromComposer(true)
}

// wheelItemWidth is how wide one choice of the wheel is at least: as wide
// as the longest of a list, the wheel rests with one in its middle.
const wheelItemWidth = 116

// The panel and the effort bar put the text back this long after a choice,
// unless the person goes on choosing.
const choiceSettle = 900 * time.Millisecond

// wheelSnapSettle is how long the dial rests off-center before gliding onto
// the nearest choice's mark, for touch pans and flings that do not trigger
// ScrollSnap themselves.
const wheelSnapSettle = 150 * time.Millisecond

// wheelSnap is how the dial glides onto the nearest choice's mark.
var wheelSnap = ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond}}

// wheelItem is one choice of the wheel.
type wheelItem struct{ key, label string }

// composerPanel is the composer opened from its agent, in place: the photo
// library and what is attached, numbered in order; a wheel of the agent's
// models, or behind the shield its permission modes; and the agents of a
// new conversation, files and the shield along the bottom. The agent, where
// it was, puts the text back.
func (m *App) composerPanel(agent string) {
	p := m.Pal
	ui.Column().Key("panel").Style(style.Width(style.Fill), style.Gap(12), style.Padding(6, 4, 0, 0)).Children(func() {
		m.attachmentTiles()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.compose == composePermissions {
			o := m.SendOptions(agent)
			var items []wheelItem
			current := 0
			for i, choice := range mobilePermissionChoices() {
				items = append(items, wheelItem{choice.value, choice.label})
				if choice.value == o.Policy {
					current = i
				}
			}
			// TODO(mygo 1.0): choiceWheel no longer takes a context: give the key to the element it makes with .Key
			m.choiceWheel(agent, items, current, func(i int) {
				o.Policy = items[i].key
				m.setOptions(agent, o)
			})
		} else {
			a, o := m.agentOptions(agent), m.SendOptions(agent)
			models := stripModels(a.Models, o.Model)
			var items []wheelItem
			current := 0
			for i, model := range models {
				items = append(items, wheelItem{model.Value, textutil.FirstNonEmpty(mobileModelLabel(model), tr("Not set"))})
				if model.Value == o.Model {
					current = i
				}
			}
			if len(items) == 0 {
				// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Connect to your desktop to select a model")).Style(style.FontSize(m.Font(14)), style.TextColor(p.muted), style.Padding(8, 6))
			} else {
				// TODO(mygo 1.0): choiceWheel no longer takes a context: give the key to the element it makes with .Key
				m.choiceWheel(agent, items, current, func(i int) {
					o.Model, o.Effort = models[i].Value, models[i].DefaultEffort
					m.setOptions(agent, o)
				})
			}
		}
		m.panelTools(agent)
	})
}

// attachmentTiles are the photo library and what is attached, a numbered
// tile each in the order chosen, then the library's newest; tapping an
// attached one takes it out. The row dims away at its end.
func (m *App) attachmentTiles() {
	p := m.Pal
	const tile = 100
	m.loadRecent()
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	row := ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill)).Key("tiles").Transition(m.crossFade())
	fadeX(row, 0, 0.1)
	row.Children(func() {
		ui.Row().Style(style.Gap(10)).Children(func() {
			// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): .Background(m.raised()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			library := m.phoneButton().Style(style.Width(tile), style.Height(tile), style.Padding(0), style.Radius(22), style.Background(m.raised()), style.Direction(style.Vertical), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Label(tr("Photo library"))
			library.Children(func() {
				widgets.Icon("photo", 30, p.ink.Alpha(0.6))
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.ink.Alpha(0.6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Photos")).Style(style.FontSize(m.Font(15)), style.TextColor(p.ink.Alpha(0.6)))
			})
			library.OnClick(func() {
				m.addPhotos()
			})
			recent := map[string]bool{}
			for _, path := range m.recent.picked {
				recent[path] = true
			}
			for i, path := range m.Images {
				if recent[path] {
					continue // numbered on its library tile
				}
				// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): .Background(m.raised()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Transition(ui.ElementTransition{Match: attachmentCard{path}, Animation: &morphSpring}) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, ui.Animate(&ui.Transition{…}), or the style s.Dynamic(func() s.Attr {…})
				t := m.phoneButton().Style(style.Width(tile), style.Height(tile), style.Padding(0), style.Radius(22), style.Background(m.raised()), style.Overflow(style.Clip), style.Justify(style.Center), style.Align(style.Center), ui.Animate(&ui.Transition{Animation: morphSpring, Position: true, Size: true, Colors: true, Shadow: true, Match: attachmentCard{path}})).Label(fmt.Sprintf(tr("Remove attachment %d"), i+1))

				t.Children(func() {
					m.attachmentFace(path, tile)
					m.tileMark(i + 1)
				})
				t.OnClick(func() {
					m.removeImage(i)
				})
			}
			for _, it := range m.recent.items {
				m.recentTile(it, tile)
			}
		})
	})
}

// attachmentFace is what an attachment shows on a tile or a card: the
// photo, or a mark for a video or a file.
func (m *App) attachmentFace(path string, size float32) {
	if phonetransfer.IsVideo(path) {
		widgets.Icon("player-play", 26, m.Pal.ink.Alpha(0.6))
	} else if img := widgets.CachedImage(path); img != nil {
		// Filling the card at any size, as it flies between the stack and
		// the panel.
		ui.Image(img).Fit(ui.Cover).Key("img").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0))
	} else {
		widgets.Icon("file", 24, m.Pal.ink.Alpha(0.6))
	}
}

// tileMark is the mark at a tile's corner: an empty ring to choose it,
// an iOS blue numbered badge once chosen.
func (m *App) tileMark(number int) {
	mark := ui.Row().Key("mark").Style(style.Position(style.Absolute), style.Top(8), style.Right(8), style.Width(26), style.Height(26), style.Radius(13), style.Justify(style.Center), style.Align(style.Center))
	if number <= 0 {
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		mark.Border(2, style.RGBA(255, 255, 255, 0.92)).Shadow(0, 1, 3, 0, style.RGBA(0, 0, 0, 0.3))
		return
	}
	// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	mark.Background(m.Pal.link).Border(1.5, style.RGB(255, 255, 255)).Shadow(0, 1, 4, 0, style.RGBA(0, 0, 0, 0.25)).Children(func() {
		// TODO(mygo 1.0): .FontSize(min(m.Font(13), 16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(fmt.Sprint(number)).Style(style.FontSize(min(m.Font(13), 16)), style.FontWeight(700), style.TextColor(style.RGB(255, 255, 255)))
	})
}

// choiceWheel is a dial of choices over a ruler: each as wide as its
// name, the one in the middle over a fixed pointer, the ruler and the
// names scrolling under it and dimming away at the ends. Resting with one
// in the middle chooses it, with a tick as each passes; tapping one turns
// the dial to it. The text comes back a moment after a choice.
func (m *App) choiceWheel(agent string, items []wheelItem, current int, pick func(int)) {
	c := ui.Current()
	if len(items) == 0 {
		return
	}
	p := m.Pal
	s := &m.wheel
	width := s.width
	if width <= 0 {
		width = c.Root().Bounds().W - 24 - 22
	}
	size := m.Font(17)
	// Where each name's middle is along the row of names, and the scroll
	// that puts it over the pointer.
	widths := make([]float32, len(items))
	centers := make([]float32, len(items))
	at0 := float32(0)
	for i, it := range items {
		// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
		w, _ := c.MeasureText(0, ui.Span{Text: it.label, Style: style.FontSize(size)})
		widths[i] = float32(math.Round(float64(min(w+40, width*0.7))))
		centers[i] = at0 + widths[i]/2
		at0 += widths[i]
	}
	scrollOf := func(i int) float32 { return centers[i] - centers[0] }
	kind := fmt.Sprintf("%d:%s", m.compose, agent)
	if s.kind != kind {
		// Opened, or turned to another list: rest on the choice in use.
		s.kind, s.applied, s.passing = kind, current, current
		s.snapAt, s.closeAt = time.Time{}, time.Time{}
		// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
		s.scroll = ui.ScrollState{X: scrollOf(current)}
		s.lastX = s.scroll.X
	}
	at := 0
	for i := range items {
		if math.Abs(float64(s.scroll.X-scrollOf(i))) < math.Abs(float64(s.scroll.X-scrollOf(at))) {
			at = i
		}
	}
	if at != s.passing {
		// A tick as each choice passes the pointer, as a picker's.
		mobileFeedback(mygo.Haptics.Selection)
		s.passing = at
	}
	target := scrollOf(at)
	if s.scroll.MaxX > 0 {
		target = min(target, s.scroll.MaxX)
	}
	scrolling := s.scroll.Scrolling()
	moving := math.Abs(float64(s.scroll.X-s.lastX)) >= 0.05
	onChoice := math.Abs(float64(s.scroll.X-target)) < 0.5
	s.lastX = s.scroll.X
	now := c.Now()
	if scrolling || moving || onChoice {
		s.snapAt = time.Time{}
	} else {
		// Touch panning and flinging stop wherever the finger or deceleration
		// ends; glide onto the nearest choice's mark once still.
		if s.snapAt.IsZero() {
			s.snapAt = now.Add(wheelSnapSettle)
		}
		if left := s.snapAt.Sub(now); left > 0 {
			// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
			c.After(left)
		} else {
			s.snapAt = time.Time{}
			s.scroll.ScrollTo(target, 0, wheelSnap)
			scrolling = true
		}
	}
	// At rest: on a choice, and still since the frame before. A glide's
	// last stretch takes long to end; a finger holding the dial moves it.
	settled := onChoice && !moving
	if !settled && (scrolling || moving) {
		// The dial turning tells the build nothing: look again next frame
		// until it rests.
		// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
		c.AnimationFrame()
	}
	if settled && at != s.applied {
		s.applied = at
		pick(at)
		s.closeAt = now.Add(choiceSettle)
	}
	if !s.closeAt.IsZero() {
		if !settled {
			s.closeAt = now.Add(choiceSettle)
		} else if left := s.closeAt.Sub(now); left > 0 {
			// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
			c.After(left)
		} else {
			s.closeAt = time.Time{}
			m.compose = composeText
			// Changed while building the panel: build the text now.
			c.AnimationFrame()
		}
	}
	const labelH, rulerH = 30, 26
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Key("wheel").Style(style.Width(style.Fill), style.Height(labelH+rulerH+4)).Transition(m.crossFade()).Children(func() {
		dial := ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Height(style.Fill)).Key("dial").TrackScroll(&s.scroll).ScrollSnap(style.SnapMandatory)
		if w := dial.LayoutBounds().W; w > 0 {
			if math.Abs(float64(w-s.width)) >= 0.5 {
				s.width = w
				c.AnimationFrame()
			}
			width = w
		}
		fadeX(dial, 0.14, 0.14)
		lead, trail := max(0, width/2-widths[0]/2), max(0, width/2-widths[len(items)-1]/2)
		dial.Children(func() {
			row := ui.Row().Style(style.Height(style.Fill), style.Align(style.Start))
			// The ruler, under the names and past them to the ends: a
			// small tick every few points, a taller one under each name.
			row.Draw(func(pt *ui.Painter, r ui.Rect) {
				base := r.Y + labelH + rulerH - 2
				// In step with the first name's tick, from the row's start.
				first := r.X + lead + centers[0]
				for x := first - float32(math.Floor(float64((first-r.X)/20)))*20; x < r.X+r.W; x += 20 {
					pt.Fill(ui.Rect{X: x - 0.75, Y: base - 7, W: 1.5, H: 7}, p.ink.Alpha(0.22), 0.75)
				}
				for i := range items {
					x := r.X + lead + centers[i]
					pt.Fill(ui.Rect{X: x - 1, Y: base - 15, W: 2, H: 15}, p.ink.Alpha(0.38), 1)
				}
			})
			row.Children(func() {
				// TODO(mygo 1.0): .Width(lead) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Key("lead").Style(style.Width(lead), style.NoShrink(true))
				for i, item := range items {
					chosen := i == at
					color := p.ink.Alpha(0.4)
					if chosen {
						color = p.ink
					}
					// TODO(mygo 1.0): .Width(widths[i]) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					b := ui.ButtonBase().Key(item.key).Style(style.Width(widths[i]), style.Height(labelH+rulerH), style.NoShrink(true), style.Direction(style.Vertical), style.Align(style.Center), style.Justify(style.Start), style.SnapAlignX(style.Center)).Label(item.label).Role(ui.RoleRadio).Checked(chosen)
					b.Children(func() {
						// TODO(mygo 1.0): .FontSize(size) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .MaxWidth(widths[i] - 12) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(item.label).Style(style.FontSize(size), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(widths[i]-12))
					})
					// TODO(mygo 1.0): this handler changes s.snapAt, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					b.OnClick(func() {
						s.snapAt = time.Time{}
						s.scroll.ScrollTo(scrollOf(i), 0, ui.Smooth)
						c.AnimationFrame()
					})
				}
				// TODO(mygo 1.0): .Width(trail) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Key("trail").Style(style.Width(trail), style.NoShrink(true))
			})
		})
		// The pointer, fixed in the middle over the ruler.
		// TODO(mygo 1.0): .Left(width/2 - 1.25) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(p.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Key("pointer").Style(style.Position(style.Absolute), style.Left(width/2-1.25), style.Top(labelH-2), style.Width(2.5), style.Height(rulerH+2), style.Radius(1.25), style.Background(p.ink)).PassThrough(true)
	})
}

// panelTools are the panel's bottom row: the agents of a new conversation
// spread along it, the one in use on a disc where the composer's agent
// was, which closes the panel; files and the shield at the end, the shield
// amber while the agent may do anything.
func (m *App) panelTools(agent string) {
	p := m.Pal
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Row().Key("tools").Style(style.Width(style.Fill), style.MinHeight(52), style.Align(style.Center)).Transition(m.crossFade()).Children(func() {
		agents := []string{agent}
		if m.Open == 0 {
			// Only a new conversation chooses its agent.
			agents = nil
			for _, d := range m.agentDescriptors() {
				agents = append(agents, d.ID)
			}
		}
		for _, id := range agents {
			// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
			b := m.phoneButton().Style(style.Width(52), style.Height(52), style.Padding(0), style.Radius(26), style.Justify(style.Center)).Label(agentmeta.For(id).Name)
			if id == agent {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(m.raised())
			} else {
				// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
				b.Style(ui.LiveOpacity(0.55))
			}
			b.Children(func() { widgets.AgentIcon(id, 26) })
			// TODO(mygo 1.0): this handler changes m.NewAgent, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			b.OnClick(func() {
				if id == agent {
					m.compose = composeText
				} else {
					m.NewAgent = id
					m.wheel.kind = ""
				}
			})
			if len(agents) > 1 {
				ui.Spacer().Key("gap:" + id)
			}
		}
		ui.Spacer()
		// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
		files := m.phoneButton().Style(style.Width(48), style.Height(48), style.Padding(0), style.Justify(style.Center)).Label(tr("Choose files"))
		files.Children(func() { widgets.Icon("paperclip", 26, p.ink.Alpha(0.6)) })
		files.OnClick(func() {
			m.addFiles()
		})
		color := p.ink.Alpha(0.6)
		if m.SendOptions(agent).Policy == "never" {
			// Full access is the mode to notice.
			color = style.Hex("#e8a948")
		} else if m.compose == composePermissions {
			color = p.ink
		}
		// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
		perm := m.phoneButton().Style(style.Width(48), style.Height(48), style.Padding(0), style.Justify(style.Center)).Label(tr("Permission mode"))
		perm.Children(func() { widgets.Icon("shield", 28, color) })
		// TODO(mygo 1.0): this handler changes m.compose, m.wheel.kind, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		perm.OnClick(func() {
			if m.compose == composePermissions {
				m.compose = composeModels
			} else {
				m.compose = composePermissions
			}
			m.wheel.kind = ""
		})
	})
}

// stripModels shows a single entry when the inherited and explicit models
// have the same label.
func stripModels(models []phoneproto.ModelOption, current string) []phoneproto.ModelOption {
	if len(models) == 0 {
		return nil
	}
	defaultLabel := mobileModelLabel(mobileSelectedModel(phoneproto.AgentOptions{Models: models}, ""))
	showInherited := current == "" || mobileModelLabel(mobileSelectedModel(phoneproto.AgentOptions{Models: models}, current)) != defaultLabel
	var out []phoneproto.ModelOption
	for _, model := range models {
		if defaultLabel != "" && mobileModelLabel(model) == defaultLabel && (model.Value == "") != showInherited {
			continue
		}
		out = append(out, model)
	}
	return out
}

// effortLevels are the efforts the bar offers, the model's own but not
// thinking at all, and the one in use among them, -1 for the agent's own
// default.
func (m *App) effortLevels(agent string) ([]string, int) {
	o := m.SendOptions(agent)
	options := m.agentOptions(agent)
	selected := mobileSelectedModel(options, o.Model)
	if len(selected.Efforts) == 0 {
		// The agent's default model, which its list may not name: the
		// efforts of the first model that has them.
		for _, model := range options.Models {
			if len(model.Efforts) > 0 {
				selected.Efforts = model.Efforts
				break
			}
		}
	}
	var efforts []string
	for _, e := range selected.Efforts {
		if e != "" && e != "off" && e != "none" {
			efforts = append(efforts, e)
		}
	}
	current := textutil.FirstNonEmpty(o.Effort, selected.DefaultEffort)
	// -1: the agent's own default, which names no level.
	at := -1
	for i, e := range efforts {
		if e == current {
			at = i
		}
	}
	return efforts, at
}

// effortBar is the composer turned into its effort, in place: the level in
// dot-matrix on the left, and a track where dots flow up to it, denser,
// faster and longer the higher it is, the levels past it small dots.
// Pressing or dragging along it chooses; the text comes back a moment
// after, and the level puts it back at once.
func (m *App) effortBar(agent string) {
	c := ui.Current()
	p := m.Pal
	s := &m.effort
	efforts, at := m.effortLevels(agent)
	if len(efforts) == 0 {
		m.compose = composeText
		// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
		c.AnimationFrame()
		return
	}
	if !s.started || s.level >= len(efforts) {
		s.level, s.started = at, true
	}
	s.now = c.Now()
	if !s.dragging {
		// At rest the head is on the level in use (none, AUTO, at its start).
		s.value = float64(max(0, s.level))
	}
	// The level shown: none lit while it is the agent's own default.
	shown := ""
	if s.level >= 0 {
		shown = efforts[s.level]
	}
	// The bar goes a moment after a level is chosen.
	if !s.closeAt.IsZero() {
		if left := s.closeAt.Sub(c.Now()); left > 0 {
			// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
			c.After(left)
		} else {
			*s = effortState{}
			m.compose = composeText
			c.AnimationFrame()
			return
		}
	}
	// The label's slot is as wide as the longest level, so the track keeps
	// its place as the level changes.
	labelW := float32(0)
	for _, e := range efforts {
		labelW = max(labelW, dotWidth(effortCode(e), m.Font(2.2)))
	}
	ui.Row().Key("effort-bar").Style(style.Width(style.Fill), style.MinHeight(44), style.Align(style.Center), style.Gap(18), style.Padding(0, 0, 0, 12), style.Margin(0, -6, 0, 0)).Children(func() {
		// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
		label := m.phoneButton().Style(style.MinHeight(44), style.Padding(0), style.NoShrink(true), style.Width(labelW)).Label(mobileEffortLabel(shown))
		label.Children(func() {
			dotLabel(effortCode(shown), m.Font(2.2), p.ink.Alpha(0.85)).Label(mobileEffortLabel(shown))
		})
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
		if label.Clicked() {
			*s = effortState{}
			m.compose = composeText
			return
		}
		// The track is a slider over the levels: a finger on it moves the
		// head, the level under it is the one chosen (a tick each time it
		// changes), and the bar goes a moment after the finger lets go or a
		// tap chooses.
		levels := len(efforts)
		hi := float64(max(1, levels-1))
		// TODO(mygo 1.0): ui.SliderBase takes a signal in 1.0, not a pointer: keep s.value in a *ui.Signal and pass it
		track := ui.SliderBase(&s.value, 0, hi).Key("track").Style(style.Grow(1), style.MinWidth(0), style.Height(44)).
			Role(ui.RoleSlider).Label(tr("Reasoning effort")).Value(mobileEffortLabel(shown))
		if w := track.LayoutBounds().W; w > 0 {
			// Each level's place is the middle of its part of the track.
			// TODO(mygo 1.0): .PaddingX is an attribute now: put s.PaddingX(…) in the element's Style, given a signal or a function of the state
			track.PaddingX(w / float32(2*levels))
		}
		// A finger holds the track while it is pressed, even where the head
		// can go no further and the value stops changing.
		// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
		// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
		held := track.Dragging() || track.Pressed()
		if held {
			s.dragging, s.closeAt = true, time.Time{}
		}
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if track.Changed() {
			to := max(0, min(levels-1, int(math.Round(s.value))))
			if to != s.level {
				s.level = to
				mobileFeedback(mygo.Haptics.Selection)
				m.setEffort(agent, efforts[to])
			}
			if !s.dragging {
				s.closeAt = s.now.Add(choiceSettle) // a tap chose it
			}
		}
		if s.dragging && !held {
			// Let go: the head settles on the level in use.
			s.dragging = false
			s.value = float64(s.level)
			s.closeAt = s.now.Add(choiceSettle)
		}
		reduce := c.Preferences().ReduceMotion
		track.Draw(func(pt *ui.Painter, r ui.Rect) {
			s.width = r.W
			now := pt.Now()
			t := 0.0
			if !reduce {
				t = float64(now.UnixNano()%1e12) / 1e9
				if !s.painted.IsZero() {
					// The flow goes on from where it was, at the speed of
					// where the head is now.
					s.travel += now.Sub(s.painted).Seconds() * effortSpeed(s.value)
				}
				s.painted = now
				pt.AnimationFrame()
			}
			drawEffortFlow(pt, r, s.value, levels, s.travel, t, p.ink, p.muted.Alpha(0.5))
		})
	})
}

// setEffort chooses effort e for agent, as the settings page does.
func (m *App) setEffort(agent, e string) {
	o := m.SendOptions(agent)
	o.Effort = e
	m.setOptions(agent, o)
}

// effortState is the effort bar's: the level shown, and when the text comes
// back after a choice.
type effortState struct {
	// started: level was set from the effort in use as the bar opened.
	started bool
	level   int
	// closeAt is when the bar goes, once a level is chosen; dragging, that a
	// finger holds the track; now, the frame clock the times are kept on.
	closeAt  time.Time
	dragging bool
	now      time.Time
	// value is the head's place along the track, in levels; width the
	// track's width as it last painted.
	value float64
	width float32
	// travel is how far the dots have flowed, as of painted.
	travel  float64
	painted time.Time
}

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
// wheelState is the choice wheel's: where it is turned, and was the frame
// before, the list it shows, the choice made last, and when the text comes
// back after it.
type wheelState struct {
	scroll  ui.ScrollState
	lastX   float32
	width   float32
	kind    string
	applied int
	// passing is the choice in the middle as the dial last showed.
	passing int
	snapAt  time.Time
	closeAt time.Time
}

// addFiles attaches photos and videos chosen in Files.
func (m *App) addFiles() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Multiple: true, Filters: []mygo.FileFilter{{Name: tr("Photos and videos"), Extensions: []string{"png", "jpg", "jpeg", "gif", "webp", "heic", "heif", "mp4", "mov", "m4v"}}}})
		uiruntime.RunOnMain(func() {
			if err != nil {
				m.SendErr = tr("Unable to open files: ") + err.Error()
				return
			}
			before := len(m.Images)
			m.attachPicked(paths)
			if len(m.Images) > before && (m.compose == composeModels || m.compose == composePermissions) {
				m.compose = composeText
			}
		})
	}()
}

// attachmentStack is what is attached, over the text: the photos fanned in
// a small stack, the count on its corner. Tapping it opens the panel,
// where each can be taken out.
func (m *App) attachmentStack(agent string) {
	const card = 66
	n := len(m.Images)
	shown := min(n, 3)
	// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
	b := m.phoneButton().Style(style.Width(card+40), style.Height(card+22), style.Padding(0), style.NoShrink(true), style.Margin(6, 0, 0, 2)).
		Label(fmt.Sprintf(tr("%d attachments"), n))
	b.Children(func() {
		// The newest in front and upright, the ones before it fanned out
		// behind it, each turned and set further right.
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for k := shown - 1; k >= 0; k-- {
			path := m.Images[n-1-k]
			angle := []float32{-3, 9, 18}[k]
			left := []float32{6, 20, 32}[k]
			// TODO(mygo 1.0): .Left(left) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(m.raised()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Transition(ui.ElementTransition{Match: attachmentCard{path}, Animation: &morphSpring}) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, ui.Animate(&ui.Transition{…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
			ui.Row().Key("card:"+path).Style(style.Position(style.Absolute), style.Left(left), style.Top(10), style.Width(card), style.Height(card), style.Radius(14), style.Overflow(style.Clip), style.Background(m.raised()), style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 12, Spread: 0, Color: style.RGBA(0, 0, 0, 0.4)}), ui.Animate(&ui.Transition{Animation: morphSpring, Position: true, Size: true, Colors: true, Shadow: true, Match: attachmentCard{path}}), style.Justify(style.Center), style.Align(style.Center)).Rotate(angle).
				Children(func() { m.attachmentFace(path, card) })
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if n > 1 {
			// TODO(mygo 1.0): .Background(m.Pal.link) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Key("count").Style(style.Position(style.Absolute), style.Top(0), style.Left(card-6), style.Width(26), style.Height(26), style.Radius(13), style.Background(m.Pal.link), style.BorderWidth(1.5), style.BorderColor(style.RGB(255, 255, 255)), style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 4, Spread: 0, Color: style.RGBA(0, 0, 0, 0.25)}), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .FontSize(min(m.Font(13), 16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(fmt.Sprint(n)).Style(style.FontSize(min(m.Font(13), 16)), style.FontWeight(700), style.TextColor(style.RGB(255, 255, 255)))
			})
		}
	})
	// TODO(mygo 1.0): this handler changes m.compose, m.wheel.kind, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	b.OnClick(func() {
		m.compose, m.wheel.kind = composeModels, ""
	})
}

// recentState is the library's newest photos and videos the panel offers:
// what the person let it read, the items, and the attachment each one
// chosen became, by item.
type recentState struct {
	asked     time.Time
	loading   bool
	access    imagepicker.Access
	items     []imagepicker.Item
	picked    map[string]string
	exporting map[string]bool
}

// loadRecent lists the library's newest items, asking for it the first
// time, at most every half minute while the panel opens.
func (m *App) loadRecent() {
	c := ui.Current()
	r := &m.recent
	if r.loading || !r.asked.IsZero() && c.Now().Sub(r.asked) < 30*time.Second {
		return
	}
	r.loading, r.asked = true, c.Now()
	go func() {
		items, access, err := imagepicker.Recent(context.Background(), imagepicker.RecentOptions{Kind: imagepicker.Any, Limit: 30, Size: 88})
		uiruntime.RunOnMain(func() {
			r.loading = false
			if err != nil {
				// Elsewhere than iOS: the library tile alone.
				r.access, r.items = imagepicker.Denied, nil
				return
			}
			r.access, r.items = access, items
		})
	}()
}

// recentTile is one of the library's newest items: tapping it attaches it,
// numbered in the order chosen; tapping it again takes it out.
func (m *App) recentTile(it imagepicker.Item, tile float32) {
	r := &m.recent
	at := -1
	path, picked := r.picked[it.ID]
	if picked {
		at = slices.Index(m.Images, path)
	}
	label := tr("Attach photo")
	if it.Video {
		label = tr("Attach video")
	}
	if at >= 0 {
		label = fmt.Sprintf(tr("Remove attachment %d"), at+1)
	}
	// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): .Background(m.raised()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := m.phoneButton().Style(style.Width(tile), style.Height(tile), style.Padding(0), style.Radius(22), style.Background(m.raised()), style.Overflow(style.Clip)).Label(label).Disabled(r.exporting[it.ID])
	if at >= 0 {
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
		b.Transition(ui.ElementTransition{Match: attachmentCard{path}, Animation: &morphSpring})
	}
	b.Children(func() {
		if img := widgets.CachedImage(it.Thumbnail); img != nil {
			ui.Image(img).Fit(ui.Cover).Key("img").Style(style.Width(tile), style.Height(tile))
		}
		if it.Video {
			d := int(it.Duration + 0.5)
			ui.Textf("%d:%02d", d/60, d%60).Key("duration").Style(style.Position(style.Absolute), style.Left(10), style.Bottom(8), style.FontSize(12), style.FontWeight(600), style.TextColor(style.Hex("#ffffff")), style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: style.RGBA(0, 0, 0, 0.5)}))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if r.exporting[it.ID] {
			ui.Row().Key("mark").Style(style.Position(style.Absolute), style.Top(8), style.Right(8), style.Width(26), style.Height(26), style.Radius(13), style.Background(style.RGBA(0, 0, 0, 0.45)), style.Justify(style.Center), style.Align(style.Center)).Children(func() { ui.Spinner().Style(style.FontSize(11), style.TextColor(style.Hex("#ffffff"))) })
		} else {
			m.tileMark(at + 1)
		}
	})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if !b.Clicked() {
		return
	}
	if at >= 0 {
		m.removeImage(at)
		return
	}
	if r.exporting == nil {
		r.exporting, r.picked = map[string]bool{}, map[string]string{}
	}
	r.exporting[it.ID] = true
	go func() {
		path, err := imagepicker.Export(context.Background(), it.ID)
		uiruntime.RunOnMain(func() {
			delete(r.exporting, it.ID)
			if err != nil {
				m.SendErr = tr("Unable to open photos: ") + err.Error()
				return
			}
			before := len(m.Images)
			m.attachPicked([]string{path})
			if len(m.Images) > before {
				r.picked[it.ID] = path
			}
		})
	}()
}
