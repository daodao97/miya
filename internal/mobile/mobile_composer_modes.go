package mobile

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/imagepicker"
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
func (m *App) requestPanel(c *ui.Context, a interaction.Request, more int) {
	p := m.Pal
	id := string(a.ID)
	l := m.lookOf(a)
	pending := m.ApprovalPending[id]
	ui.Column(c.Key("request:"+id)).FillWidth().Padding(8, 6, 2, 0).Gap(10).Children(func() {
		m.requestHeader(c, l, p.surface)
		m.approvalBody(c, l.view, p.Bg, true)
		ui.Column(c.Key("options")).FillWidth().Children(func() {
			option := func(key, icon, label string) bool {
				b := m.phoneButton(c.Key(key)).FillWidth().MinHeight(46).PaddingX(4).Gap(12).Label(label).Disabled(pending)
				b.Children(func() {
					widgets.Icon(c, icon, 18, p.muted)
					ui.Text(c, label).FontSize(m.Font(16)).TextColor(p.ink).Grow(1).MinWidth(0)
				})
				return b.Clicked()
			}
			if option("allow", "check", tr("Allow once")) {
				m.submitApproval(a, interaction.Response{Action: interaction.Allow}, false)
			}
			// The line starts where the options' words do.
			ui.Row(c.Key("rule")).FillWidth().Padding(0, 0, 0, 34).Children(func() {
				ui.Box(c).Grow(1).Height(0.5).Background(p.sep)
			})
			if option("deny", "x", tr("Deny")) {
				m.submitApproval(a, interaction.Response{Action: interaction.Decline}, false)
			}
		})
		m.requestError(c, id)
		if more > 0 {
			ui.Text(c, fmt.Sprintf(tr("%d more requests after this one"), more)).FontSize(m.Font(13)).TextColor(p.muted)
		}
		m.hairline(c.Key("divider"))
	})
}

// denyAndReply denies the request the composer shows and sends the draft
// into the running turn, telling the agent what to do instead.
func (m *App) denyAndReply(c *ui.Context, a interaction.Request) {
	m.submitApproval(a, interaction.Response{Action: interaction.Decline}, false)
	m.sendFromComposer(c, true)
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
func (m *App) composerPanel(c *ui.Context, agent string) {
	p := m.Pal
	ui.Column(c.Key("panel")).FillWidth().Gap(12).Padding(6, 4, 0, 0).Children(func() {
		m.attachmentTiles(c)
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
			m.choiceWheel(c.Key("permissions"), agent, items, current, func(i int) {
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
				ui.Text(c, tr("Connect to your desktop to select a model")).FontSize(m.Font(14)).TextColor(p.muted).Padding(8, 6)
			} else {
				m.choiceWheel(c.Key("models"), agent, items, current, func(i int) {
					o.Model, o.Effort = models[i].Value, models[i].DefaultEffort
					m.setOptions(agent, o)
				})
			}
		}
		m.panelTools(c, agent)
	})
}

// attachmentTiles are the photo library and what is attached, a numbered
// tile each in the order chosen, then the library's newest; tapping an
// attached one takes it out. The row dims away at its end.
func (m *App) attachmentTiles(c *ui.Context) {
	p := m.Pal
	const tile = 100
	m.loadRecent(c)
	row := ui.ScrollHorizontal(c.Key("tiles")).FillWidth().Transition(m.crossFade())
	fadeX(row, 0, 0.1)
	row.Children(func() {
		ui.Row(c).Gap(10).Children(func() {
			library := m.phoneButton(c.Key("library")).Size(tile, tile).Padding(0).Radius(22).Background(m.raised()).
				Column().Justify(ui.Center).AlignItems(ui.Center).Gap(8).Label(tr("Photo library"))
			library.Children(func() {
				widgets.Icon(c, "photo", 30, p.ink.Alpha(0.6))
				ui.Text(c, tr("Photos")).FontSize(m.Font(15)).TextColor(p.ink.Alpha(0.6))
			})
			if library.Clicked() {
				m.addPhotos()
			}
			recent := map[string]bool{}
			for _, path := range m.recent.picked {
				recent[path] = true
			}
			for i, path := range m.Images {
				if recent[path] {
					continue // numbered on its library tile
				}
				t := m.phoneButton(c.Key("tile:"+path)).Size(tile, tile).Padding(0).Radius(22).Background(m.raised()).Clip().
					Justify(ui.Center).AlignItems(ui.Center).Label(fmt.Sprintf(tr("Remove attachment %d"), i+1)).
					Transition(ui.ElementTransition{Match: attachmentCard{path}, Animation: &morphSpring})
				t.Children(func() {
					m.attachmentFace(c, path, tile)
					m.tileMark(c, i+1)
				})
				if t.Clicked() {
					m.removeImage(i)
				}
			}
			for _, it := range m.recent.items {
				m.recentTile(c, it, tile)
			}
		})
	})
}

// attachmentFace is what an attachment shows on a tile or a card: the
// photo, or a mark for a video or a file.
func (m *App) attachmentFace(c *ui.Context, path string, size float32) {
	if phonetransfer.IsVideo(path) {
		widgets.Icon(c, "player-play", 26, m.Pal.ink.Alpha(0.6))
	} else if img := widgets.CachedImage(path); img != nil {
		// Filling the card at any size, as it flies between the stack and
		// the panel.
		ui.Image(c.Key("img"), img).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover)
	} else {
		widgets.Icon(c, "file", 24, m.Pal.ink.Alpha(0.6))
	}
}

// tileMark is the mark at a tile's corner: an empty ring to choose it,
// an iOS blue numbered badge once chosen.
func (m *App) tileMark(c *ui.Context, number int) {
	mark := ui.Row(c.Key("mark")).Absolute().Top(8).Right(8).Size(26, 26).Radius(13).Justify(ui.Center).AlignItems(ui.Center)
	if number <= 0 {
		mark.Border(2, ui.RGBA(255, 255, 255, 0.92)).Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.3))
		return
	}
	mark.Background(m.Pal.link).Border(1.5, ui.RGB(255, 255, 255)).Shadow(0, 1, 4, 0, ui.RGBA(0, 0, 0, 0.25)).Children(func() {
		ui.Text(c, fmt.Sprint(number)).FontSize(min(m.Font(13), 16)).FontWeight(700).TextColor(ui.RGB(255, 255, 255))
	})
}

// choiceWheel is a dial of choices over a ruler: each as wide as its
// name, the one in the middle over a fixed pointer, the ruler and the
// names scrolling under it and dimming away at the ends. Resting with one
// in the middle chooses it, with a tick as each passes; tapping one turns
// the dial to it. The text comes back a moment after a choice.
func (m *App) choiceWheel(c *ui.Context, agent string, items []wheelItem, current int, pick func(int)) {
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
		w, _ := c.MeasureText(0, ui.Span{Text: it.label, Size: size})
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
			c.After(left)
		} else {
			s.closeAt = time.Time{}
			m.compose = composeText
			// Changed while building the panel: build the text now.
			c.AnimationFrame()
		}
	}
	const labelH, rulerH = 30, 26
	ui.Column(c.Key("wheel")).FillWidth().Height(labelH + rulerH + 4).Transition(m.crossFade()).Children(func() {
		dial := ui.ScrollHorizontal(c.Key("dial")).FillWidth().FillHeight().TrackScroll(&s.scroll).ScrollSnap(ui.SnapMandatory)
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
			row := ui.Row(c).FillHeight().AlignItems(ui.Start)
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
				ui.Box(c.Key("lead")).Width(lead).Shrink(0)
				for i, item := range items {
					chosen := i == at
					color := p.ink.Alpha(0.4)
					if chosen {
						color = p.ink
					}
					b := ui.ButtonBase(c.Key(item.key)).Width(widths[i]).Height(labelH + rulerH).Shrink(0).Column().AlignItems(ui.Center).Justify(ui.Start).
						SnapAlignX(ui.Center).Label(item.label).Role(ui.RoleRadio).Checked(chosen)
					b.Children(func() {
						ui.Text(c, item.label).FontSize(size).TextColor(color).SingleLine().Ellipsis("…").MaxWidth(widths[i] - 12)
					})
					if b.Clicked() {
						s.snapAt = time.Time{}
						s.scroll.ScrollTo(scrollOf(i), 0, ui.Smooth)
						c.AnimationFrame()
					}
				}
				ui.Box(c.Key("trail")).Width(trail).Shrink(0)
			})
		})
		// The pointer, fixed in the middle over the ruler.
		ui.Box(c.Key("pointer")).Absolute().Left(width/2-1.25).Top(labelH-2).Size(2.5, rulerH+2).Radius(1.25).Background(p.ink).PassThrough()
	})
}

// panelTools are the panel's bottom row: the agents of a new conversation
// spread along it, the one in use on a disc where the composer's agent
// was, which closes the panel; files and the shield at the end, the shield
// amber while the agent may do anything.
func (m *App) panelTools(c *ui.Context, agent string) {
	p := m.Pal
	ui.Row(c.Key("tools")).FillWidth().MinHeight(52).AlignItems(ui.Center).Transition(m.crossFade()).Children(func() {
		agents := []string{agent}
		if m.Open == 0 {
			// Only a new conversation chooses its agent.
			agents = nil
			for _, d := range m.agentDescriptors() {
				agents = append(agents, d.ID)
			}
		}
		for _, id := range agents {
			b := m.phoneButton(c.Key("agent:"+id)).Size(52, 52).Padding(0).Radius(26).Justify(ui.Center).Label(agentmeta.For(id).Name)
			if id == agent {
				b.Background(m.raised())
			} else {
				b.Opacity(0.55)
			}
			b.Children(func() { widgets.AgentIcon(c, id, 26) })
			if b.Clicked() {
				if id == agent {
					m.compose = composeText
				} else {
					m.NewAgent = id
					m.wheel.kind = ""
				}
			}
			if len(agents) > 1 {
				ui.Spacer(c.Key("gap:" + id))
			}
		}
		ui.Spacer(c)
		files := m.phoneButton(c.Key("files")).Size(48, 48).Padding(0).Justify(ui.Center).Label(tr("Choose files"))
		files.Children(func() { widgets.Icon(c, "paperclip", 26, p.ink.Alpha(0.6)) })
		if files.Clicked() {
			m.addFiles()
		}
		color := p.ink.Alpha(0.6)
		if m.SendOptions(agent).Policy == "never" {
			// Full access is the mode to notice.
			color = ui.Hex("#e8a948")
		} else if m.compose == composePermissions {
			color = p.ink
		}
		perm := m.phoneButton(c.Key("permissions")).Size(48, 48).Padding(0).Justify(ui.Center).Label(tr("Permission mode"))
		perm.Children(func() { widgets.Icon(c, "shield", 28, color) })
		if perm.Clicked() {
			if m.compose == composePermissions {
				m.compose = composeModels
			} else {
				m.compose = composePermissions
			}
			m.wheel.kind = ""
		}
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
func (m *App) effortBar(c *ui.Context, agent string) {
	p := m.Pal
	s := &m.effort
	efforts, at := m.effortLevels(agent)
	if len(efforts) == 0 {
		m.compose = composeText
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
	ui.Row(c.Key("effort-bar")).FillWidth().MinHeight(44).AlignItems(ui.Center).Gap(18).Padding(0, 0, 0, 12).Margin(0, -6, 0, 0).Children(func() {
		label := m.phoneButton(c.Key("effort-label")).MinHeight(44).Padding(0).Shrink(0).Width(labelW).Label(mobileEffortLabel(shown))
		label.Children(func() {
			dotLabel(c, effortCode(shown), m.Font(2.2), p.ink.Alpha(0.85)).Label(mobileEffortLabel(shown))
		})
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
		track := ui.SliderBase(c.Key("track"), &s.value, 0, hi).Grow(1).MinWidth(0).Height(44).
			Role(ui.RoleSlider).Label(tr("Reasoning effort")).Value(mobileEffortLabel(shown))
		if w := track.LayoutBounds().W; w > 0 {
			// Each level's place is the middle of its part of the track.
			track.PaddingX(w / float32(2*levels))
		}
		// A finger holds the track while it is pressed, even where the head
		// can go no further and the value stops changing.
		held := track.Dragging() || track.Pressed()
		if held {
			s.dragging, s.closeAt = true, time.Time{}
		}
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
func (m *App) attachmentStack(c *ui.Context, agent string) {
	const card = 66
	n := len(m.Images)
	shown := min(n, 3)
	b := m.phoneButton(c.Key("stack")).Size(card+40, card+22).Padding(0).Shrink(0).Margin(6, 0, 0, 2).
		Label(fmt.Sprintf(tr("%d attachments"), n))
	b.Children(func() {
		// The newest in front and upright, the ones before it fanned out
		// behind it, each turned and set further right.
		for k := shown - 1; k >= 0; k-- {
			path := m.Images[n-1-k]
			angle := []float32{-3, 9, 18}[k]
			left := []float32{6, 20, 32}[k]
			ui.Row(c.Key("card:"+path)).Absolute().Left(left).Top(10).Size(card, card).Radius(14).Clip().
				Background(m.raised()).Shadow(0, 4, 12, 0, ui.RGBA(0, 0, 0, 0.4)).Rotate(angle).
				Transition(ui.ElementTransition{Match: attachmentCard{path}, Animation: &morphSpring}).
				Justify(ui.Center).AlignItems(ui.Center).Children(func() { m.attachmentFace(c, path, card) })
		}
		if n > 1 {
			ui.Row(c.Key("count")).Absolute().Top(0).Left(card-6).Size(26, 26).Radius(13).Background(m.Pal.link).
				Border(1.5, ui.RGB(255, 255, 255)).Shadow(0, 1, 4, 0, ui.RGBA(0, 0, 0, 0.25)).
				Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprint(n)).FontSize(min(m.Font(13), 16)).FontWeight(700).TextColor(ui.RGB(255, 255, 255))
			})
		}
	})
	if b.Clicked() {
		m.compose, m.wheel.kind = composeModels, ""
	}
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
func (m *App) loadRecent(c *ui.Context) {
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
func (m *App) recentTile(c *ui.Context, it imagepicker.Item, tile float32) {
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
	b := m.phoneButton(c.Key("recent:"+it.ID)).Size(tile, tile).Padding(0).Radius(22).Background(m.raised()).Clip().Label(label).Disabled(r.exporting[it.ID])
	if at >= 0 {
		b.Transition(ui.ElementTransition{Match: attachmentCard{path}, Animation: &morphSpring})
	}
	b.Children(func() {
		if img := widgets.CachedImage(it.Thumbnail); img != nil {
			ui.Image(c.Key("img"), img).Size(tile, tile).Fit(ui.Cover)
		}
		if it.Video {
			d := int(it.Duration + 0.5)
			ui.Text(c.Key("duration"), fmt.Sprintf("%d:%02d", d/60, d%60)).Absolute().Left(10).Bottom(8).FontSize(12).FontWeight(600).TextColor(ui.Hex("#ffffff")).
				Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.5))
		}
		if r.exporting[it.ID] {
			ui.Row(c.Key("mark")).Absolute().Top(8).Right(8).Size(26, 26).Radius(13).Background(ui.RGBA(0, 0, 0, 0.45)).
				Justify(ui.Center).AlignItems(ui.Center).Children(func() { ui.Spinner(c).FontSize(11).TextColor(ui.Hex("#ffffff")) })
		} else {
			m.tileMark(c, at+1)
		}
	})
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
