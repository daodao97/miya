package mobile

import (
	"context"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/imagepicker"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/profile"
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
			option := func(key, icon, label string, action interaction.Action, remember bool) {
				b := m.phoneButton().Style(style.Width(style.Fill), style.MinHeight(46), style.Padding(0, 4, 0, 4), style.Gap(12)).Label(label).Disabled(pending)
				b.Children(func() {
					widgets.Icon(icon, 18, p.muted)
					ui.Text(label).Style(style.FontSize(m.Font(16)), style.TextColor(p.ink), style.Grow(1), style.MinWidth(0))
				})
				b.Key(key).OnClick(func() {
					defer m.Refresh()
					m.submitApproval(a, interaction.Response{Action: action, Remember: remember}, remember)
				})
			}
			rule := func(key string) {
				// The line starts where the options' words do.
				ui.Row().Key(key).Style(style.Width(style.Fill), style.Padding(0, 0, 0, 34)).Children(func() {
					color := p.sep
					ui.Box().Style(style.Grow(1), style.Height(1)).Draw(func(pt *ui.Painter, r ui.Rect) {
						h := float32(1)
						if sc := pt.Scale(); sc > 1 {
							h = 1 / sc
						}
						pt.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, color, 0)
					})
				})
			}
			option("allow", "check", tr("Allow once"), interaction.Allow, false)
			if a.AllowSession {
				rule("rule-remember")
				option("always-allow", "shield-check", tr("Always allow in this conversation"), interaction.Allow, true)
			}
			rule("rule")
			option("deny", "x", tr("Deny"), interaction.Decline, false)
		})
		m.requestError(id)
		if more > 0 {
			ui.Textf(tr("%d more requests after this one"), more).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.FontFeatures("tnum"))
		}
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

// The effort bar and tapped wheel choices put the text back this long after
// a choice, unless the person goes on choosing.
const choiceSettle = 900 * time.Millisecond

// wheelCloseSettle is how long the choice wheel stays open after sliding onto
// a choice, leaving room to read the name and keep sliding before returning
// to the text input.
const wheelCloseSettle = 2500 * time.Millisecond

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
	paired := m.activeAgentDevice()
	ui.Column().Key("panel").Style(style.Width(style.Fill), style.Gap(12), style.Padding(6, 4, 0, 0)).Children(func() {
		if paired.ID == "" {
			m.attachmentTiles()
		}
		if paired.ID == "" && m.compose == composePermissions {
			o := m.SendOptions(agent)
			var items []wheelItem
			current := 0
			for i, choice := range mobilePermissionChoices() {
				items = append(items, wheelItem{choice.value, choice.label})
				if choice.value == o.Policy {
					current = i
				}
			}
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
				if paired.ID != "" && m.paired.loading {
					ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Padding(8, 6)).Children(func() {
						ui.Spinner().Style(style.FontSize(m.Font(13)))
						ui.Text(tr("Loading agents…")).Style(style.FontSize(m.Font(14)), style.TextColor(p.muted))
					})
				} else if paired.ID != "" && m.paired.problem != "" {
					ui.Text(m.paired.problem).Style(style.FontSize(m.Font(13)), style.TextColor(p.danger), style.Padding(8, 6))
				} else {
					ui.Text(tr("Connect to your desktop to select a model")).Style(style.FontSize(m.Font(14)), style.TextColor(p.muted), style.Padding(8, 6))
				}
			} else {
				m.choiceWheel(agent, items, current, func(i int) {
					o.Model, o.Effort = models[i].Value, models[i].DefaultEffort
					m.setOptions(agent, o)
				})
			}
		}
		if paired.ID != "" {
			m.pairedComposerInfo(paired)
		} else {
			m.profileStrip(agent)
		}
		if m.chatBot(m.ComposerProject()).ID != "" && m.compose == composeModels {
			if levels, at := m.effortLevels(agent); len(levels) > 0 {
				effort := ""
				if at >= 0 {
					effort = levels[at]
				}
				b := m.phoneButton().Style(style.Width(style.Fill), style.Padding(0, 6)).Label(tr("Reasoning effort"))
				b.Children(func() {
					ui.Text(tr("Reasoning effort")).Style(style.FontSize(m.Font(15)), style.TextColor(p.ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					ui.Text(mobileEffortLabel(effort)).Style(style.FontSize(m.Font(15)), style.TextColor(p.muted))
					widgets.Icon("chevron-right", 16, p.muted)
				})
				b.OnClick(func() {
					m.compose, m.effort = composeEffort, effortState{}
					m.Refresh()
				})
			}
		}
		m.panelTools(agent)
	})
}

func (m *App) profileStrip(agent string) {
	if len(m.State.Profiles) == 0 || agent == "" {
		return
	}
	p := m.Pal
	usable := m.usableProfiles(agent)
	activePID := m.composerProfileID(agent)
	activeView, hasActive := m.profileView(activePID)
	show := len(usable) > 1 || (activePID != "" && activePID != profile.LegacyID(agent))
	if !show {
		return
	}
	if m.threadSwitchLocked() {
		unhealthy := !hasActive || activeView.Archived || !activeView.Enabled || !activeView.Usable
		color := p.muted
		if unhealthy {
			color = widgets.Danger
		}
		label := m.profileLabel(activePID)
		if label == "" {
			label = tr("Default")
		}
		ui.Row().Key("bound-profile").Style(style.Width(style.Fill), style.Padding(0, 6), style.Align(style.Center), style.Gap(6)).Children(func() {
			widgets.Icon("lock", 13, color)
			ui.Text(tr("Profile")+": "+label).Style(style.FontSize(m.Font(13)), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"))
		})
		return
	}
	row := ui.ScrollView().Key("profile-strip").Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Height(48), style.NoShrink(true), m.crossFade())
	row.Children(func() {
		ui.Row().Style(style.Gap(8), style.Padding(2, 2), style.Align(style.Center)).Children(func() {
			for _, v := range usable {
				selected := v.ID == activePID
				label := textutil.FirstNonEmpty(v.Name, v.ID)
				b := m.phoneButton().Key("mprofile:"+v.ID).Style(style.MinHeight(44), style.Padding(0, 14), style.Radius(22), style.NoShrink(true)).Label(label).Role(ui.RoleRadio).Checked(selected)
				if selected {
					b.Style(style.Background(m.raised()))
				} else {
					b.Style(style.BorderWidth(1), style.BorderColor(p.sep))
				}
				b.Children(func() {
					color := p.muted
					if selected {
						color = p.ink
					}
					ui.Text(label).Style(style.FontSize(m.Font(13)), style.TextColor(color), style.SingleLine(true))
				})
				b.OnClick(func() {
					defer m.Refresh()
					if m.Open == 0 {
						m.NewProfileID = v.ID
					} else {
						m.SwitchThreadID = m.Open
						m.SwitchAgent = v.Agent
						m.SwitchProfileID = v.ID
					}
				})
			}
		})
	})
}

// attachmentTiles are the photo library and what is attached, a numbered
// tile each in the order chosen, then the library's newest; tapping an
// attached one takes it out. The row dims away at its end.
func (m *App) attachmentTiles() {
	p := m.Pal
	const tile = 100
	m.loadRecent()
	row := ui.ScrollView().Key("tiles").Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX),
		style.Width(style.Fill), style.Height(tile), style.NoShrink(true), m.crossFade())
	fadeX(row, 0, 0.1)
	row.Children(func() {
		ui.Row().Style(style.Gap(10)).Children(func() {
			library := m.phoneButton().Style(style.Width(tile), style.Height(tile), style.NoShrink(true), style.Padding(0),
				style.Radius(22), style.Background(m.raised()), style.Direction(style.Vertical), style.Justify(style.Center),
				style.Align(style.Center), style.Gap(8)).Label(tr("Photo library"))
			library.Children(func() {
				widgets.Icon("photo", 30, p.ink.Alpha(0.6))
				ui.Text(tr("Photos")).Style(style.FontSize(m.Font(15)), style.TextColor(p.ink.Alpha(0.6)))
			})
			library.OnClick(m.addPhotos)

			files := ui.NewMemoFunc(func() []string {
				m.revision().Get()
				var paths []string
				for _, path := range m.Images {
					if !slices.ContainsFunc(m.recent.items, func(it imagepicker.Item) bool { return m.recent.picked[it.ID] == path }) {
						paths = append(paths, path)
					}
				}
				return paths
			}, slices.Equal[[]string])
			ui.For(files, func(path string) string { return path }, func(path string) {
				number := ui.NewMemo(func() int {
					m.revision().Get()
					return slices.Index(m.Images, path) + 1
				})
				b := m.phoneButton().Style(style.Width(tile), style.Height(tile), style.NoShrink(true), style.Padding(0),
					style.Radius(22), style.Background(m.raised()), style.Overflow(style.Clip), style.Justify(style.Center), style.Align(style.Center),
					ui.Animate(&ui.Transition{Animation: morphSpring, Position: true, Size: true, Colors: true, Shadow: true, Match: attachmentCard{path}})).
					Label(func() string { return fmt.Sprintf(tr("Remove attachment %d"), number.Get()) })
				b.Children(func() {
					m.attachmentFace(path)
					ui.DynamicOn(number.Get, m.tileMark)
				})
				b.OnClick(func() {
					m.removeImage(slices.Index(m.Images, path))
					m.Refresh()
				})
			})

			recent := ui.NewMemoFunc(func() []imagepicker.Item {
				m.revision().Get()
				return m.recent.items
			}, slices.Equal[[]imagepicker.Item])
			ui.For(recent, func(it imagepicker.Item) string { return it.ID }, func(it imagepicker.Item) {
				m.recentTile(it, tile)
			})
			if runtime.GOOS == "ios" {
				ui.Show(func() bool { return len(recent.Get()) == 0 }, func() {
					ui.Text(func() string {
						m.revision().Get()
						switch {
						case m.recent.loading:
							return tr("Loading…")
						case m.recent.problem != "":
							return m.recent.problem
						case m.recent.access == imagepicker.Denied:
							return tr("Allow photo access in Settings to show recent photos.")
						default:
							return tr("No recent photos")
						}
					}).Style(style.Width(170), style.NoShrink(true), style.FontSize(m.Font(13)), style.TextColor(p.muted))
				})
			}
		})
	})
}

// attachmentFace is what an attachment shows on a tile or a card: the
// photo, or a mark for a video or a file.
func (m *App) attachmentFace(path string) {
	if phonetransfer.IsVideo(path) {
		widgets.Icon("player-play", 26, m.Pal.ink.Alpha(0.6))
		return
	}
	preview := ui.NewAsync(nil, func(ctx context.Context, _ string) (ui.ImageSource, error) {
		return composerPhoto(ctx, path), nil
	})
	fallback := func() { widgets.Icon("photo", 24, m.Pal.ink.Alpha(0.6)) }
	ui.Loading(fallback, func() {
		ui.Show(func() bool { return preview.Get() != nil }, func() {
			ui.Image(preview.Get).Fit(ui.Cover).Key("img").
				Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0))
		}, fallback)
	})
}

// tileMark is the mark at a tile's corner: an empty ring to choose it,
// an iOS blue numbered badge once chosen.
func (m *App) tileMark(number int) {
	mark := ui.Row().Key("mark").Style(style.Position(style.Absolute), style.Top(8), style.Right(8), style.Width(26), style.Height(26), style.Radius(13), style.Justify(style.Center), style.Align(style.Center))
	if number <= 0 {
		mark.Style(style.BorderWidth(2), style.BorderColor(style.RGBA(255, 255, 255, 0.92))).Style(style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: style.RGBA(0, 0, 0, 0.3)}))
		return
	}
	mark.Style(style.Background(widgets.ActionFill)).Style(style.BorderWidth(1.5), style.BorderColor(style.RGB(255, 255, 255))).Style(style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 4, Spread: 0, Color: style.RGBA(0, 0, 0, 0.25)})).Children(func() {
		ui.Text(fmt.Sprint(number)).Style(style.FontSize(min(m.Font(13), 16)), style.FontWeight(700), style.TextColor(widgets.OnAction))
	})
}

// choiceWheel is a dial of choices over a ruler: each as wide as its
// name, the one in the middle over a fixed pointer, the ruler and the
// names scrolling under it and dimming away at the ends. Resting with one
// in the middle chooses it, with a tick as each passes; tapping one turns
// the dial to it. The text comes back a moment after a choice.
func (m *App) choiceWheel(agent string, items []wheelItem, current int, pick func(int)) {
	if len(items) == 0 {
		return
	}
	c := ui.Current()
	p := m.Pal
	s := &m.wheel
	width := max(1, c.Size().Peek().Width-46)
	size := m.Font(17)
	widths, centers := make([]float32, len(items)), make([]float32, len(items))
	x := float32(0)
	for i, it := range items {
		w := c.ShapeText(it.label, style.FontSize(size), 0).Width
		widths[i] = float32(math.Round(float64(min(w+40, width*0.7))))
		centers[i] = x + widths[i]/2
		x += widths[i]
	}
	scrollOf := func(i int) float32 { return centers[i] - centers[0] }
	s.kind = fmt.Sprintf("%d:%s", m.compose, agent)
	s.width = width
	s.applied, s.passing = current, current
	s.scroll = *ui.NewScrollState()
	s.scroll.ScrollTo(scrollOf(current), 0)
	selection := ui.NewSignal(current)
	var cancelSnap, cancelClose func()
	var closeAfter time.Duration
	stopSnap := func() {
		if cancelSnap != nil {
			cancelSnap()
			cancelSnap = nil
		}
	}
	stopClose := func() {
		if cancelClose != nil {
			cancelClose()
			cancelClose = nil
		}
	}
	scheduleClose := func(delay time.Duration) {
		stopClose()
		cancelClose = c.After(delay, func() {
			m.compose = composeText
			m.Refresh()
		})
	}
	ui.OnCleanup(func() { stopSnap(); stopClose() })
	commit := func(i int, delay time.Duration) {
		if i != s.applied {
			s.applied = i
			pick(i)
		}
		scheduleClose(delay)
	}
	type motion struct {
		x, max    float32
		scrolling bool
	}
	ui.Watch(func() motion {
		return motion{s.scroll.X(), s.scroll.MaxX(), s.scroll.Scrolling()}
	}, func(value, _ motion) {
		at := 0
		for i := range items {
			if math.Abs(float64(value.x-scrollOf(i))) < math.Abs(float64(value.x-scrollOf(at))) {
				at = i
			}
		}
		if at != s.passing {
			s.passing = at
			selection.Set(at)
			mobileFeedback(mygo.Haptics.Selection)
		}
		stopSnap()
		if value.scrolling {
			if cancelClose != nil {
				stopClose()
				closeAfter = wheelCloseSettle
			}
			return
		}
		if value.max <= 0 {
			return
		}
		target := min(scrollOf(at), value.max)
		if math.Abs(float64(value.x-target)) > 0.5 {
			cancelSnap = c.After(wheelSnapSettle, func() { s.scroll.ScrollTo(target, 0, wheelSnap) })
			return
		}
		if at != s.applied {
			closeAfter = 0
			commit(at, wheelCloseSettle)
		} else if closeAfter > 0 {
			delay := closeAfter
			closeAfter = 0
			scheduleClose(delay)
		}
	})
	const labelH, rulerH = 30, 26
	ui.Column().Key("wheel").Style(style.Width(style.Fill), style.Height(labelH+rulerH+4)).Style(m.crossFade()).
		OnPressInside(func() {
			closeAfter = 0
			stopSnap()
			stopClose()
		}).Children(func() {
		dial := ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Height(style.Fill)).Key("dial").TrackScroll(&s.scroll).ScrollSnap(style.SnapMandatory)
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
				ui.Box().Key("lead").Style(style.Width(lead), style.NoShrink(true))
				for i, item := range items {
					chosen := func() bool { return selection.Get() == i }
					color := func() style.Color {
						if chosen() {
							return p.ink
						}
						return p.ink.Alpha(0.4)
					}
					b := ui.ButtonBase().Key(item.key).Style(style.Width(widths[i]), style.Height(labelH+rulerH), style.NoShrink(true), style.Direction(style.Vertical), style.Align(style.Center), style.Justify(style.Start), style.SnapAlignX(style.Center)).Label(item.label).Role(ui.RoleRadio).Checked(chosen)
					b.Children(func() {
						ui.Text(item.label).Style(style.FontSize(size), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(widths[i]-12))
					})
					b.OnClick(func() {
						if i != s.applied {
							s.applied = i
							pick(i)
						}
						target := scrollOf(i)
						if maxX := s.scroll.MaxX(); maxX > 0 {
							target = min(target, maxX)
						}
						if math.Abs(float64(s.scroll.X()-target)) <= 0.5 {
							closeAfter = 0
							scheduleClose(choiceSettle)
							return
						}
						closeAfter = choiceSettle
						s.scroll.ScrollTo(target, 0, wheelSnap)
					})
				}
				ui.Box().Key("trail").Style(style.Width(trail), style.NoShrink(true))
			})
		})
		// The pointer, fixed in the middle over the ruler.
		ui.Box().Key("pointer").Style(style.Position(style.Absolute), style.Left(width/2-1.25), style.Top(labelH-2), style.Width(2.5), style.Height(rulerH+2), style.Radius(1.25), style.Background(p.ink)).PassThrough(true)
	})
}

// panelTools are the panel's bottom row: the agents of a new conversation
// spread along it, the one in use on a disc where the composer's agent
// was, which closes the panel; files and the shield at the end, the shield
// amber while the agent may do anything.
func (m *App) panelTools(agent string) {
	p := m.Pal
	ui.Row().Key("tools").Style(style.Width(style.Fill), style.MinHeight(52), style.Align(style.Center)).Style(m.crossFade()).Children(func() {
		ui.For(func() []string {
			m.revision().Get()
			if m.threadSwitchLocked() {
				return []string{agent}
			}
			return m.availableAgentIDs()
		}, func(id string) string { return id }, func(id string) {
			b := m.phoneButton().Style(style.Width(52), style.Height(52), style.Padding(0), style.Radius(26), style.Justify(style.Center)).Label(agentmeta.For(id).Name)
			if id == agent {
				b.Style(style.Background(m.raised()))
			} else {
				b.Style(ui.LiveOpacity(0.55))
			}
			b.Children(func() { widgets.AgentIcon(id, 26) })
			b.OnClick(func() {
				defer m.Refresh()
				if id == agent {
					m.compose = composeText
				} else if m.Open == 0 {
					m.NewAgent = id
					m.NewProfileID = ""
					m.wheel.kind = ""
				} else {
					m.SwitchThreadID = m.Open
					m.SwitchAgent = id
					m.SwitchProfileID = ""
					m.wheel.kind = ""
				}
			})
			ui.Show(func() bool {
				m.revision().Get()
				return !m.threadSwitchLocked() && len(m.availableAgentIDs()) > 1
			}, func() { ui.Spacer().Key("gap:" + id) })
		})
		ui.Spacer()
		if m.activeAgentDevice().ID != "" {
			return
		}
		files := m.phoneButton().Style(style.Width(48), style.Height(48), style.Padding(0), style.Justify(style.Center)).Label(tr("Choose files"))
		files.Children(func() { widgets.Icon("paperclip", 26, p.ink.Alpha(0.6)) })
		files.OnClick(func() {
			defer m.Refresh()
			m.addFiles()
		})
		color := p.ink.Alpha(0.6)
		if m.SendOptions(agent).Policy == "never" {
			// Full access is the mode to notice.
			color = p.warn
		} else if m.compose == composePermissions {
			color = p.ink
		}
		perm := m.phoneButton().Style(style.Width(48), style.Height(48), style.Padding(0), style.Justify(style.Center)).Label(tr("Permission mode"))
		perm.Children(func() { widgets.Icon("shield", 28, color) })
		perm.OnClick(func() {
			defer m.Refresh()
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
		c.After(0, func() { m.compose = composeText; m.Refresh() })
		return
	}
	s.level, s.started = at, true
	level := ui.NewSignal(at)
	value := ui.NewSignal(float64(max(0, at)))
	// Reserve one stable column so changing the label never moves the track
	// under a finger, including when the bar opens on AUTO. Keep as much
	// track as XHIGH leaves even for longer names like PERSISTENT.
	pitch := m.Font(2.2)
	labelW := dotWidth(effortCode(""), pitch)
	for _, effort := range efforts {
		labelW = max(labelW, dotWidth(effortCode(effort), pitch))
	}
	labelW = min(labelW, dotWidth("XHIGH", pitch), c.Size().Peek().Width/5)
	shown := func() string {
		if index := level.Get(); index >= 0 {
			return efforts[index]
		}
		return ""
	}
	closeBar := func() { *s = effortState{}; m.compose = composeText; m.Refresh() }
	var stop func()
	cancel := func() {
		if stop != nil {
			stop()
			stop = nil
		}
	}
	ui.OnCleanup(cancel)
	scheduleClose := func() {
		cancel()
		s.closeAt = c.Now().Add(choiceSettle)
		stop = c.After(choiceSettle, closeBar)
	}
	ui.Row().Key("effort-bar").Style(style.Width(style.Fill), style.MinHeight(44), style.Align(style.Center), style.Gap(8), style.Margin(0, -6, 0, 0)).Children(func() {
		label := m.phoneButton().Style(style.MinHeight(44), style.Padding(0), style.NoShrink(true), style.Width(labelW), style.Justify(style.Center)).
			Label(func() string { return mobileEffortLabel(shown()) }).OnClick(closeBar)
		label.Children(func() {
			ui.Dynamic(func() {
				dotLabel(effortCode(shown()), pitch, labelW, p.ink.Alpha(0.85)).Label(mobileEffortLabel(shown()))
			})
		})
		levels := len(efforts)
		track := ui.SliderBase(value, 0, float64(max(1, levels-1))).Key("track").
			Style(style.Grow(1), style.MinWidth(0), style.Height(44)).
			Role(ui.RoleSlider).Label(tr("Reasoning effort")).Value(func() string { return mobileEffortLabel(shown()) })
		track.Style(style.PaddingX(func() float32 { return track.Size().Get().Width / float32(2*levels) }))
		track.OnPress(func(held bool) {
			s.dragging = held
			s.closeAt = time.Time{}
			cancel()
			if !held {
				// Let go: the head settles on the level in use.
				value.Set(float64(max(0, s.level)))
				scheduleClose()
			}
		})
		track.OnChange(func() {
			to := max(0, min(levels-1, int(math.Round(value.Peek()))))
			if to != s.level {
				s.level = to
				level.Set(to)
				mobileFeedback(mygo.Haptics.Selection)
				m.setEffort(agent, efforts[to])
			}
			if !s.dragging {
				scheduleClose()
			}
		})
		ui.Effect(func() {
			value.Get()
			track.Repaint()
		})
		track.Draw(func(pt *ui.Painter, r ui.Rect) {
			pos := value.Peek()
			s.value = pos
			s.width = r.W
			now := pt.Now()
			t := 0.0
			if !pt.ReduceMotion() {
				t = float64(now.UnixNano()%1e12) / 1e9
				if !s.painted.IsZero() {
					// The flow goes on from where it was, at the speed of
					// where the head is now.
					s.travel += now.Sub(s.painted).Seconds() * effortSpeed(pos)
				}
				s.painted = now
				pt.AnimationFrame()
			}
			drawEffortFlow(pt, r, pos, levels, s.travel, t, p.ink, p.muted.Alpha(0.5))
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
			defer m.Refresh()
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
func (m *App) attachmentStack(images []string) {
	const card = 66
	n := len(images)
	shown := min(n, 3)
	b := m.phoneButton().Style(style.Width(card+40), style.Height(card+22), style.Padding(0), style.NoShrink(true), style.Margin(6, 0, 0, 2)).
		Label(fmt.Sprintf(tr("%d attachments"), n))
	b.Children(func() {
		// The newest in front and upright, the ones before it fanned out
		// behind it, each turned and set further right.
		for k := shown - 1; k >= 0; k-- {
			path := images[n-1-k]
			angle := []float32{-3, 9, 18}[k]
			left := []float32{6, 20, 32}[k]
			ui.Row().Key("card:"+path).Style(style.Position(style.Absolute), style.Left(left), style.Top(10), style.Width(card), style.Height(card), style.Radius(14), style.Overflow(style.Clip), style.Background(m.raised()), style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 12, Spread: 0, Color: style.RGBA(0, 0, 0, 0.4)}), ui.Animate(&ui.Transition{Animation: morphSpring, Position: true, Size: true, Colors: true, Shadow: true, Match: attachmentCard{path}}), style.Justify(style.Center), style.Align(style.Center)).Style(style.Rotate(angle)).
				Children(func() { m.attachmentFace(path) })
		}
		if n > 1 {
			ui.Row().Key("count").Style(style.Position(style.Absolute), style.Top(0), style.Left(card-6), style.Width(26), style.Height(26), style.Radius(13), style.Background(widgets.ActionFill), style.BorderWidth(1.5), style.BorderColor(style.RGB(255, 255, 255)), style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 4, Spread: 0, Color: style.RGBA(0, 0, 0, 0.25)}), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
				ui.Text(fmt.Sprint(n)).Style(style.FontSize(min(m.Font(13), 16)), style.FontWeight(700), style.TextColor(widgets.OnAction))
			})
		}
	})
	b.OnClick(func() {
		defer m.Refresh()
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
	problem   string
	items     []imagepicker.Item
	picked    map[string]string
	exporting map[string]bool
	list      func(context.Context, imagepicker.RecentOptions) ([]imagepicker.Item, imagepicker.Access, error)
	export    func(context.Context, string) (string, error)
}

// loadRecent lists the library's newest items, asking for it the first
// time, at most every half minute while the panel opens.
func (m *App) loadRecent() {
	c := ui.Current()
	r := &m.recent
	if r.loading || r.access != imagepicker.Denied && r.problem == "" &&
		!r.asked.IsZero() && c.Now().Sub(r.asked) < 30*time.Second {
		return
	}
	r.loading, r.asked = true, c.Now()
	list := r.list
	if list == nil {
		list = imagepicker.Recent
	}
	go func() {
		items, access, err := list(context.Background(), imagepicker.RecentOptions{Kind: imagepicker.Any, Limit: 30, Size: 88})
		uiruntime.RunOnMain(func() {
			defer m.Refresh()
			r.loading = false
			if err != nil {
				r.problem = tr("Unable to open photos: ") + err.Error()
				return
			}
			r.problem = ""
			r.access, r.items = access, items
		})
	}()
}

// recentTile is one of the library's newest items: tapping it attaches it,
// numbered in the order chosen; tapping it again takes it out.
func (m *App) recentTile(it imagepicker.Item, tile float32) {
	r := &m.recent
	picked := ui.NewMemo(func() int {
		m.revision().Get()
		return slices.Index(m.Images, r.picked[it.ID]) + 1
	})
	exporting := func() bool {
		m.revision().Get()
		return r.exporting[it.ID]
	}
	label := func() string {
		if number := picked.Get(); number > 0 {
			return fmt.Sprintf(tr("Remove attachment %d"), number)
		}
		if it.Video {
			return tr("Attach video")
		}
		return tr("Attach photo")
	}
	b := m.phoneButton().Style(style.Width(tile), style.Height(tile), style.NoShrink(true), style.Padding(0),
		style.Radius(22), style.Background(m.raised()), style.Overflow(style.Clip), style.Justify(style.Center)).
		Style(style.Dynamic(func() style.Attr {
			if picked.Get() == 0 {
				return style.Attr{}
			}
			return ui.Animate(&ui.Transition{Match: attachmentCard{r.picked[it.ID]}, Animation: morphSpring, Position: true, Size: true})
		})).Label(label).Disabled(exporting)
	b.Children(func() {
		m.attachmentFace(it.Thumbnail)
		if it.Video {
			d := int(it.Duration + 0.5)
			ui.Textf("%d:%02d", d/60, d%60).Key("duration").Style(style.Position(style.Absolute), style.Left(10), style.Bottom(8), style.FontSize(12), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(style.Hex("#ffffff")), style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: style.RGBA(0, 0, 0, 0.5)}))
		}
		ui.Show(exporting, func() {
			ui.Row().Key("mark").Style(style.Position(style.Absolute), style.Top(8), style.Right(8), style.Width(26), style.Height(26), style.Radius(13), style.Background(style.RGBA(0, 0, 0, 0.45)), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
				ui.Spinner().Style(style.FontSize(11), style.TextColor(style.Hex("#ffffff")))
			})
		}, func() { ui.DynamicOn(picked.Get, m.tileMark) })
	})
	b.OnClick(func() {
		defer m.Refresh()
		if at := slices.Index(m.Images, r.picked[it.ID]); at >= 0 {
			m.removeImage(at)
			delete(r.picked, it.ID)
			return
		}
		if r.exporting[it.ID] {
			return
		}
		if r.exporting == nil {
			r.exporting, r.picked = map[string]bool{}, map[string]string{}
		}
		r.exporting[it.ID] = true
		epoch, sendID := m.composerEpoch, m.nextSendID
		export := r.export
		if export == nil {
			export = imagepicker.Export
		}
		go func() {
			path, err := export(context.Background(), it.ID)
			uiruntime.RunOnMain(func() {
				defer m.Refresh()
				delete(r.exporting, it.ID)
				if m.composerEpoch != epoch || m.nextSendID != sendID {
					if path != "" {
						go os.Remove(path)
					}
					return
				}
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
	})
}
