package mobile

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentpolicy "miya/internal/agent/policy"
	"miya/internal/bot"
	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

const (
	mobileBotTabGeneral = iota
	mobileBotTabMemory
	mobileBotTabAutomations
	mobileBotTabChannels
)

type MobileBots struct {
	Mode          string // "", "create", "detail"
	Tab           int    // mobileBotTabGeneral..mobileBotTabChannels
	SelectedID    string
	PendingID     string
	Loading       bool
	Saving        bool
	RequestedAt   time.Time
	Err           string
	StatusNote    string
	ConfirmDelete string

	NewName    string
	NewPurpose string
	NewAgent   string
	NewPolicy  string

	Detail           *bot.Detail
	EditName         string
	EditAgent        string
	EditPolicy       string
	EditLookOn       bool
	EditLookSchedule string
	EditLookFocus    string
	SoulText         string
	MemoryText       string

	// Channel editor fields
	ChannelEditing  bool
	ChanID          string
	ChanKind        string
	ChanLabel       string
	ChanBaseURL     string
	ChanEnabled     bool
	ChanChats       string
	ChanUsers       string
	ChanAccess      string
	ChanSessionMode string
	ChanBotToken    string
	ChanAppToken    string
}

func (m *App) sendBotRequest(req phoneproto.BotRequest) {
	if !m.Connected || m.Conn == nil || !m.State.BotsSupported {
		return
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return
	}
	reqID := textutil.NewID()
	m.Bots.PendingID = reqID
	m.Bots.RequestedAt = time.Now()
	m.Bots.Err = ""
	m.Bots.StatusNote = ""
	conn, gen := m.Conn, m.Generation
	go func() {
		if err := conn.Send(remote.Request{Op: "bots", RequestID: reqID, Bot: raw}); err != nil {
			m.onMain(gen, func() {
				if m.Conn == conn && m.Bots.PendingID == reqID {
					m.Bots.Loading = false
					m.Bots.Saving = false
					m.Bots.Err = err.Error()
				}
			})
		}
	}()
}

func (m *App) applyMobileBotDetail(d bot.Detail) {
	copyDetail := d
	m.Bots.Detail = &copyDetail
	m.Bots.EditName = d.Bot.Name
	m.Bots.EditAgent = d.Bot.Agent
	m.Bots.EditPolicy = d.Bot.Policy
	m.Bots.EditLookOn = d.LookAround.Enabled
	m.Bots.EditLookSchedule = d.LookAround.Schedule
	if m.Bots.EditLookSchedule == "" {
		m.Bots.EditLookSchedule = bot.DefaultLookAroundCron
	}
	m.Bots.EditLookFocus = d.LookAround.Focus
	m.Bots.SoulText = d.Soul
	m.Bots.MemoryText = d.Memory
}

func (m *App) ReceiveBots(raw json.RawMessage, message string) {
	var reply phoneproto.BotReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		m.Bots.Loading = false
		m.Bots.Saving = false
		m.Bots.Err = tr("Failed to read bot response")
		return
	}
	if m.Bots.PendingID != "" && reply.RequestID != "" && reply.RequestID != m.Bots.PendingID {
		return
	}
	m.Bots.Loading = false
	m.Bots.Saving = false
	if message != "" {
		m.Bots.Err = message
		return
	}
	if reply.Bots != nil {
		m.State.Bots = reply.Bots
	}
	if reply.Detail != nil {
		m.applyMobileBotDetail(*reply.Detail)
	}
	switch reply.Action {
	case "create":
		if reply.Bot != nil {
			m.Bots.Mode = ""
			m.openBotChat(*reply.Bot, false)
		}
	case "update", "save-files", "look-around":
		m.Bots.StatusNote = tr("Saved")
	case "save-channel":
		m.Bots.ChannelEditing = false
		m.Bots.ChanBotToken = ""
		m.Bots.ChanAppToken = ""
		m.Bots.StatusNote = tr("Saved channel")
	case "delete-channel":
		m.Bots.StatusNote = tr("Saved")
	case "look-now":
		m.Bots.StatusNote = tr("Started Look around check")
	case "tidy-memory":
		if reply.Tidy != nil && reply.Tidy.Changed {
			m.Bots.StatusNote = tr("Tidied MEMORY.md")
		} else {
			m.Bots.StatusNote = tr("MEMORY.md is already tidy")
		}
	case "undo-memory":
		m.Bots.StatusNote = tr("Restored previous MEMORY.md")
	case "delete":
		m.Bots.Detail = nil
		m.Bots.ConfirmDelete = ""
		m.Bots.Mode = ""
		m.Home()
	}
}

func (m *App) openBotChat(v bot.View, fresh bool) {
	m.Menu = false
	if fresh {
		m.sendBotRequest(phoneproto.BotRequest{Action: "new-chat", ID: v.ID})
	} else if v.HomeServerID != "" {
		for _, t := range m.State.BotThreads[v.HomePath] {
			if t.ServerID == v.HomeServerID && (v.HomeAgent == "" || model.ThreadAgent(t) == v.HomeAgent) {
				m.OpenThread(t)
				return
			}
		}
	}
	ag := v.Agent
	if ag == "" {
		ag = m.composerAgent()
	}
	m.StartConversation(v.HomePath, ag)
	m.Title = v.Name
}

func (m *App) openNewBotMobile() {
	b := &m.Bots
	b.Mode = "create"
	b.NewName = ""
	b.NewPurpose = ""
	b.NewAgent = m.composerAgent()
	b.NewPolicy = "on-request"
	b.Err = ""
	b.StatusNote = ""
	m.OpenDrawerPage("/bots")
}

// drawerBots lists configured bots directly in the mobile drawer (mirroring
// the desktop sidebar): tapping a bot opens its chat directly, and the
// aligned trailing gear button opens its settings detail page.
func (m *App) drawerBots() {

	p := m.Pal
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Style(style.Width(style.Fill), style.Margin(0, 0, 14, 0)).Style(widgets.Follow).Children(func() {
		ui.Row().Key("bots-heading").Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(0, 0, 0, 10), style.Margin(0, 0, 4, 0)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Bots")).Style(style.FontSize(m.Font(13)), style.FontWeight(500), style.TextColor(p.muted), style.Grow(1))
			// TODO(mygo 1.0): phoneButtonBase no longer takes a context: give the key to the element it makes with .Key
			addBtn := m.phoneButtonBase().Style(style.Width(36), style.Height(36), style.Radius(10), style.Align(style.Center), style.Justify(style.Center)).Label(tr("New bot")).Style(widgets.HoverColors)
			// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
			addBtn.Style(style.Pressed(style.Background(p.surface)))
			addBtn.Children(func() {
				widgets.Icon("plus", 18, p.muted)
			})
			addBtn.OnClick(func() {
				defer m.Refresh()
				m.openNewBotMobile()
			})
		})
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, v := range m.State.Bots {
			v := v
			active := m.Selected == v.HomePath
			ui.Row().Key("drawer-bot:"+v.ID).Style(style.Width(style.Fill), style.Align(style.Center)).Style(widgets.RowMotion).Children(func() {
				// TODO(mygo 1.0): phoneButtonBase no longer takes a context: give the key to the element it makes with .Key
				row := m.phoneButtonBase().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(44), style.Padding(0, 10), style.Gap(10), style.Radius(10)).Label(v.Name).Style(widgets.HoverColors)
				// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
				row.Style(style.Pressed(style.Background(p.line)))
				if active {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					row.Style(style.Background(p.surface))
				}
				iconName := "user-circle"
				iconColor := p.ink
				if v.Paused {
					iconName = "player-pause"
					iconColor = p.muted
				}
				row.Children(func() {
					widgets.Icon(iconName, 19, iconColor)
					// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					nameEl := ui.Text(v.Name).Style(style.FontSize(m.Font(15)), style.FontWeight(500), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					if v.Paused {
						// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
						nameEl.Style(style.TextColor(p.muted))
					}
					var waiting, running, unread bool
					for _, thread := range m.State.BotThreads[v.HomePath] {
						waiting = waiting || m.waitingForReply(thread)
						running = running || thread.Busy && !thread.Loading
						unread = unread || !thread.Busy && !thread.Loading && m.completionUnread(thread)
					}
					if waiting || running || unread {
						ui.Row().Key("status").Style(style.Width(16), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
							switch {
							case waiting:
								// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
								widgets.SidebarWaitingDot(m.Dark, v.Name)
							case running:
								ui.Spinner().Key("running").Style(style.Width(15), style.Height(15)).Label(tr("Working…"))
							case unread:
								widgets.SidebarUnreadDot(m.Dark, v.Name)
							}
						})
					}
				})
				row.OnClick(func() {
					defer m.Refresh()
					m.openBotChat(v, false)
				})
				// TODO(mygo 1.0): phoneButtonBase no longer takes a context: give the key to the element it makes with .Key
				cfg := m.phoneButtonBase().Style(style.Width(36), style.Height(36), style.Radius(10), style.Align(style.Center), style.Justify(style.Center)).Label(tr("Bot settings")).Style(widgets.HoverColors)
				// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
				cfg.Style(style.Pressed(style.Background(p.surface)))
				cfg.Children(func() {
					widgets.Icon("settings", 18, p.muted)
				})
				cfg.OnClick(func() {
					defer m.Refresh()
					m.openBotDetailMobile(v.ID)
					m.OpenDrawerPage("/bots")
				})
			})
		}
	})
}

func (m *App) openBotDetailMobile(id string) {
	if m.Bots.SelectedID != id {
		m.Bots.Tab = mobileBotTabGeneral
		m.Bots.ChannelEditing = false
	}
	m.Bots.Mode = "detail"
	m.Bots.SelectedID = id
	m.Bots.Detail = nil
	m.Bots.ConfirmDelete = ""
	m.Bots.Err = ""
	m.Bots.StatusNote = ""
	m.Bots.Loading = true
	m.sendBotRequest(phoneproto.BotRequest{Action: "detail", ID: id})
}

func (m *App) mobileBotAgents() []string {
	var out []string
	seen := map[string]bool{}
	for _, opt := range m.State.Agents {
		if id := opt.Agent; id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return model.Backends
	}
	return out
}

func (m *App) mobileBotPill(label string, fg, bg style.Color) {
	ui.Row().Style(style.Height(22), style.Padding(0, 9, 0, 9), style.Radius(11), style.Align(style.Center), style.NoShrink(true), style.Background(bg)).Children(func() {
		// TODO(mygo 1.0): .FontSize(min(m.Font(12), 14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.FontSize(min(m.Font(12), 14)), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true))
	})
}

func (m *App) mobileBotBanner(key, icon, text string, fg, bg style.Color) {
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Row().Key(key).Style(style.Width(style.Fill), style.Padding(11, 14), style.Gap(8), style.Align(style.Center), style.Radius(mobileRadiusGroup), style.Background(bg)).Style(widgets.Reveal).Children(func() {
		widgets.Icon(icon, 16, fg)
		// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(text).Style(style.FontSize(m.Font(14)), style.TextColor(fg), style.Grow(1), style.MinWidth(0))
	})
}

func (m *App) botsPage() {
	if m.Open != 0 && !m.Router().Transitioning() {
		m.leave()
	}
	b := &m.Bots
	if (b.Loading || b.Saving) && time.Since(b.RequestedAt) > 15*time.Second {
		b.Loading = false
		b.Saving = false
		b.Err = tr("Request timed out. Try again.")
	}
	p := m.Pal
	title := tr("Bots")
	subtitle := ""
	if b.Mode == "create" {
		title = tr("New bot")
	} else if b.Mode == "detail" && b.Detail != nil {
		title = b.Detail.Bot.Name
		if b.Detail.Bot.Agent != "" {
			subtitle = model.AgentName(b.Detail.Bot.Agent)
		}
		if b.Detail.Bot.Paused {
			if subtitle != "" {
				subtitle += " · " + tr("Paused")
			} else {
				subtitle = tr("Paused")
			}
		}
	}
	m.navBar(navBarOptions{
		Path:          "/bots",
		Title:         title,
		Subtitle:      subtitle,
		TrailingCount: 1,
		Trailing: func() {
			if b.Mode == "detail" && b.Detail != nil {
				m.navAction("bot-open-chat", tr("Open chat"), "message-circle").OnClick(func() {
					defer m.Refresh()
					m.openBotChat(b.Detail.Bot, false)
				})
			} else if b.Mode == "create" {
				// TODO(mygo 1.0): this handler changes b.Mode, b.Err, b.StatusNote, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				m.navAction("bot-cancel", tr("Cancel"), "x").OnClick(func() {
					defer m.Refresh()
					b.Mode = ""
					b.Err = ""
					b.StatusNote = ""
					m.Home()
				})
			} else {
				m.navAction("new-bot", tr("New bot"), "plus").Disabled(!m.Connected || !m.State.BotsSupported).OnClick(func() {
					defer m.Refresh()
					m.openNewBotMobile()
				})
			}
		},
	})
	m.settingsBody(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !m.Connected {
			// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
			m.settingsGroup("", "", func() {
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Connect to your desktop to manage bots.")).Style(style.Padding(16), style.FontSize(m.Font(15)), style.TextColor(p.muted))
			})
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !m.State.BotsSupported {
			// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
			m.settingsGroup("", "", func() {
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Update the desktop app to use bots.")).Style(style.Padding(16), style.FontSize(m.Font(15)), style.TextColor(p.muted))
			})
			return
		}
		if b.Err != "" {
			m.mobileBotBanner("mbot-err", "alert-circle", b.Err, p.danger, p.danger.Alpha(0.12))
		}
		if b.StatusNote != "" {
			m.mobileBotBanner("mbot-note", "check", b.StatusNote, p.ok, p.ok.Alpha(0.12))
		}
		switch b.Mode {
		case "create":
			m.mobileBotCreateView()
		case "detail":
			m.mobileBotDetailView()
		default:
			m.mobileBotsListView()
		}
	})
}

func (m *App) mobileBotsListView() {
	p := m.Pal
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(m.State.Bots) == 0 {
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup("", "", func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(20, 16), style.Gap(6)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("No bots yet")).Style(style.FontSize(m.Font(16)), style.FontWeight(600))
				// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Create a bot to keep persistent instructions and memory in Markdown and delegate tasks across all registered projects.")).Style(style.FontSize(m.Font(14)), style.TextColor(p.muted), style.LineHeight(1.45))
			})
		})
		return
	}
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup(tr("Bots"), "", func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, v := range m.State.Bots {
			v := v
			if i > 0 {
				m.settingsSeparator()
			}
			// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
			row := m.settingsButton(v.Name).Style(style.Gap(12))
			row.Children(func() {
				widgets.Icon("user-circle", 22, p.ink)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
						// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(v.Name).Style(style.FontSize(m.Font(16)), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
						if v.Paused {
							m.mobileBotPill(tr("Paused"), p.warn, p.warn.Alpha(0.14))
						}
					})
					if v.Purpose != "" {
						// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(v.Purpose).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.MaxLines(2))
					}
				})
				widgets.Icon("chevron-right", 14, p.muted)
			})
			row.OnClick(func() {
				defer m.Refresh()
				m.openBotDetailMobile(v.ID)
			})
		}
	})
}

func (m *App) mobileBotCreateView() {
	b := &m.Bots
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup(tr("Identity"), tr("Written to SOUL.md as the bot's starting mission."), func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(m.Pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Name")).Style(style.FontSize(m.Font(13)), style.TextColor(m.Pal.muted))
			m.mobileInput("mbot-name", &b.NewName, tr("Name"), tr("For example, Scout"), true)
		})
		m.settingsSeparator()
		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(m.Pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Purpose")).Style(style.FontSize(m.Font(13)), style.TextColor(m.Pal.muted))
			m.mobileTextArea("mbot-purpose", &b.NewPurpose, tr("Purpose"), tr("Optional: what this bot is for and how it should work"), 3, 6, true)
		})
	})

	// TODO(mygo 1.0): mobileBotAgentGroup no longer takes a context: give the key to the element it makes with .Key
	m.mobileBotAgentGroup(b.NewAgent, b.Saving, func(id string) {
		b.NewAgent = id
	})

	// TODO(mygo 1.0): mobileBotPermissionGroup no longer takes a context: give the key to the element it makes with .Key
	m.mobileBotPermissionGroup(agentpolicy.Normalize(b.NewPolicy), b.Saving, func(pol string) {
		b.NewPolicy = pol
	})

	ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
		// TODO(mygo 1.0): this handler changes b.Saving, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		m.primaryActionButton("mbot-create", tr("Create bot"), b.Saving || strings.TrimSpace(b.NewName) == "").OnClick(func() {
			defer m.Refresh()
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{
				Action: "create",
				Create: &bot.CreateInput{
					Name:    b.NewName,
					Purpose: b.NewPurpose,
					Agent:   b.NewAgent,
					Policy:  agentpolicy.Normalize(b.NewPolicy),
				},
			})
		})
		// TODO(mygo 1.0): this handler changes b.Mode, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		m.secondaryActionButton("mbot-cancel", tr("Cancel"), b.Saving).OnClick(func() {
			defer m.Refresh()
			b.Mode = ""
			m.Home()
		})
	})
}

func (m *App) mobileBotAgentGroup(selected string, disabled bool, pick func(string)) {
	agents := m.mobileBotAgents()
	m.settingsGroup(tr("Default agent"), "", func() {
		ui.Column().Style(style.Width(style.Fill)).Role(ui.RoleRadioGroup).Label(tr("Default agent")).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, id := range agents {
				id := id
				if i > 0 {
					m.settingsSeparator()
				}
				// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
				row := m.settingsButton(model.AgentName(id)).Style(style.Gap(12)).Role(ui.RoleRadio).Checked(selected == id).Disabled(disabled)
				row.Children(func() {
					widgets.AgentIcon(id, 20)
					// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(model.AgentName(id)).Style(style.FontSize(m.Font(16)), style.Grow(1), style.MinWidth(0))
					if selected == id {
						widgets.Icon("check", 18, m.Pal.link)
					}
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				row.OnClick(func() {
					defer m.Refresh()
					if selected != id {
						pick(id)
					}
				})
			}
		})
	})
}

func (m *App) mobileBotPermissionGroup(selected string, disabled bool, pick func(string)) {
	p := m.Pal
	choices := []struct {
		value, title, detail, icon string
		warn                       bool
	}{
		{"on-request", tr("Ask when needed"), tr("Always ask before editing external files or accessing the internet"), "hand-stop", false},
		{"on-failure", tr("Automatic approval"), tr("Request approval only for detected risky actions"), "shield", false},
		{"never", tr("Full access"), tr("Unrestricted access to the internet and any file on your computer"), "shield-exclamation", true},
	}
	m.settingsGroup(tr("Permission mode"), tr("Controls whether this bot asks for approval before running commands or editing files."), func() {
		ui.Column().Style(style.Width(style.Fill)).Role(ui.RoleRadioGroup).Label(tr("Permission mode")).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, ch := range choices {
				ch := ch
				if i > 0 {
					m.settingsSeparator()
				}
				// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
				row := m.settingsButton(ch.title).Style(style.Gap(12)).Role(ui.RoleRadio).Checked(selected == ch.value).Disabled(disabled)
				iconColor, titleColor := p.muted, p.ink
				if ch.warn {
					iconColor, titleColor = p.warn, p.warn
				}
				row.Children(func() {
					widgets.Icon(ch.icon, 20, iconColor)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(titleColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(ch.title).Style(style.FontSize(m.Font(16)), style.TextColor(titleColor))
						// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(ch.detail).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.LineHeight(1.35))
					})
					if selected == ch.value {
						widgets.Icon("check", 18, p.link)
					}
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				row.OnClick(func() {
					defer m.Refresh()
					if selected != ch.value {
						pick(ch.value)
					}
				})
			}
		})
	})
}

func (m *App) mobileBotDetailView() {
	b := &m.Bots
	p := m.Pal
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if b.Loading && b.Detail == nil {
		ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Padding(16, 4), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
			ui.Spinner()
			// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Loading…")).Style(style.FontSize(m.Font(15)), style.TextColor(p.muted))
		})
		return
	}
	if b.Detail == nil {
		return
	}
	d := b.Detail

	m.mobileSegmented("mbot-tabs", tr("Bot settings"), b.Tab, false,
		func(next int) {
			b.Tab = next
			b.Err = ""
			b.StatusNote = ""
		}, tr("General"), tr("Memory"), tr("Routines"), tr("Channels"))

	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Key(fmt.Sprint("mbot-pane:", d.Bot.ID, ":", b.Tab)).Style(style.Width(style.Fill), style.Gap(22)).Style(widgets.CrossFade).Children(func() {
		switch b.Tab {
		case mobileBotTabMemory:
			m.mobileBotMemoryTab(d)
		case mobileBotTabAutomations:
			m.mobileBotAutomationsTab(d)
		case mobileBotTabChannels:
			m.mobileBotChannelsTab(d)
		default:
			m.mobileBotGeneralTab(d)
		}
	})
}

func (m *App) mobileBotGeneralTab(d *bot.Detail) {
	b := &m.Bots
	p := m.Pal

	// Primary quick action — single IM chat entry
	m.primaryActionButton("mopen-chat", tr("Open chat"), false).OnClick(func() {
		defer m.Refresh()
		m.openBotChat(d.Bot, false)
	})

	if len(d.Attention) > 0 {
		m.mobileBotAttentionGroup(d)
	}

	// Profile & runtime
	nameDirty := strings.TrimSpace(b.EditName) != "" && strings.TrimSpace(b.EditName) != d.Bot.Name
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup(tr("Profile & runtime"), tr("Temporarily stops new turns, Look around checks, and external channels for this bot."), func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Name")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
			m.mobileInput("medit-name", &b.EditName, tr("Name"), tr("Name"), true)
		})
		if nameDirty {
			m.settingsSeparator()
			// TODO(mygo 1.0): this handler changes b.Saving, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			// TODO(mygo 1.0): settingsAction no longer takes a context: give the key to the element it makes with .Key
			m.settingsAction(tr("Save")).Disabled(b.Saving).OnClick(func() {
				defer m.Refresh()
				name := strings.TrimSpace(b.EditName)
				b.Saving = true
				m.sendBotRequest(phoneproto.BotRequest{
					Action: "update",
					Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Name: &name},
				})
			})
		}
		m.settingsSeparator()
		ui.Column().Style(style.Width(style.Fill), style.Padding(12, 16), style.Gap(4)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Home folder")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
			// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(d.Bot.HomePath).Style(style.Font(widgets.MonoFont), style.FontSize(m.Font(12)), style.TextColor(p.muted))
		})
		m.settingsSeparator()
		paused := d.Bot.Paused
		m.settingsSwitchRow("mpause", tr("Pause bot"), &paused, tr("Pause bot"), b.Saving, func() {
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{
				Action: "update",
				Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Paused: &paused},
			})
		})
	})

	// TODO(mygo 1.0): mobileBotAgentGroup no longer takes a context: give the key to the element it makes with .Key
	m.mobileBotAgentGroup(d.Bot.Agent, b.Saving, func(id string) {
		b.Saving = true
		b.EditAgent = id
		m.sendBotRequest(phoneproto.BotRequest{
			Action: "update",
			Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Agent: &id},
		})
	})

	// TODO(mygo 1.0): mobileBotPermissionGroup no longer takes a context: give the key to the element it makes with .Key
	m.mobileBotPermissionGroup(agentpolicy.Normalize(d.Bot.Policy), b.Saving, func(pol string) {
		b.Saving = true
		b.EditPolicy = pol
		m.sendBotRequest(phoneproto.BotRequest{
			Action: "update",
			Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Policy: &pol},
		})
	})

	// Danger zone
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup(tr("Danger zone"), tr("Resetting clears chat context while keeping SOUL.md and MEMORY.md. Deleting permanently removes this bot and its files."), func() {
		// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
		resetRow := m.settingsButton(tr("Reset conversation")).Disabled(b.Saving)
		resetRow.Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.warn) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Reset conversation")).Style(style.FontSize(m.Font(17)), style.TextColor(p.warn))
		})
		resetRow.OnClick(func() {
			defer m.Refresh()
			m.openBotChat(d.Bot, true)
		})
		m.settingsSeparator()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if b.ConfirmDelete == d.Bot.ID {
			// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Delete this bot and its home folder?")).Style(style.Padding(14, 16), style.FontSize(m.Font(14)), style.TextColor(p.danger))
			m.settingsSeparator()
			// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
			confirm := m.settingsButton(tr("Confirm delete")).Disabled(b.Saving)
			confirm.Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Confirm delete")).Style(style.FontSize(m.Font(17)), style.FontWeight(600), style.TextColor(p.danger))
			})
			confirm.OnClick(func() {
				defer m.Refresh()
				b.Saving = true
				m.sendBotRequest(phoneproto.BotRequest{Action: "delete", ID: d.Bot.ID, RemoveFiles: true})
			})
			m.settingsSeparator()
			// TODO(mygo 1.0): this handler changes b.ConfirmDelete, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			// TODO(mygo 1.0): settingsAction no longer takes a context: give the key to the element it makes with .Key
			m.settingsAction(tr("Cancel")).Disabled(b.Saving).OnClick(func() {
				defer m.Refresh()
				b.ConfirmDelete = ""
			})
		} else {
			// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
			del := m.settingsButton(tr("Delete bot")).Disabled(b.Saving)
			del.Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Delete bot")).Style(style.FontSize(m.Font(17)), style.TextColor(p.danger))
			})
			del.OnClick(func() {
				defer m.Refresh()
				b.ConfirmDelete = d.Bot.ID
			})
		}
	})
}

func (m *App) mobileBotAttentionGroup(d *bot.Detail) {
	p := m.Pal
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup(tr("Needs you"), "", func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, att := range d.Attention {
			att := att
			if i > 0 {
				m.settingsSeparator()
			}
			// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
			row := m.settingsButton(att.Title).Style(style.Gap(12))
			row.Children(func() {
				widgets.Icon("alert-circle", 18, p.warn)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(att.Title).Style(style.FontSize(m.Font(15)), style.FontWeight(500))
					if att.Detail != "" {
						// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(att.Detail).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.MaxLines(2))
					}
				})
				if att.ThreadID != 0 || att.Automation != "" {
					widgets.Icon("chevron-right", 14, p.muted)
				}
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
			row.OnClick(func() {
				defer m.Refresh()
				if att.ThreadID != 0 {
					for _, th := range m.State.BotThreads[d.Bot.HomePath] {
						if th.ID == att.ThreadID {
							m.OpenThread(th)
							return
						}
					}
					m.openBotChat(d.Bot, false)
				} else if att.Automation != "" {
					m.OpenDrawerPage("/automations")
				}
			})
		}
	})
}

func (m *App) mobileBotMemoryTab(d *bot.Detail) {
	b := &m.Bots
	p := m.Pal

	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup("SOUL.md", tr("Loaded at the start of every chat and whenever it changes on disk."), func() {
		ui.Box().Style(style.Width(style.Fill), style.Padding(14, 16)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			m.mobileTextArea("msoul", &b.SoulText, "SOUL.md", "", 6, 14, true).Style(style.Font(widgets.MonoFont), style.FontSize(m.Font(13)))
		})
		m.settingsSeparator()
		// TODO(mygo 1.0): this handler changes b.Saving, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		// TODO(mygo 1.0): settingsAction no longer takes a context: give the key to the element it makes with .Key
		m.settingsAction(tr("Save")).Disabled(b.Saving).OnClick(func() {
			defer m.Refresh()
			b.Saving = true
			s := b.SoulText
			m.sendBotRequest(phoneproto.BotRequest{Action: "save-files", Files: &bot.FilesUpdate{ID: d.Bot.ID, Soul: &s}})
		})
	})

	tidyFooter := tr("Durable dated facts maintained across chats. Never store API keys or passwords here.")
	if d.MemoryTidy.LastSummary != "" {
		tidyFooter = d.MemoryTidy.LastSummary + "\n" + tidyFooter
	}
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup("MEMORY.md", tidyFooter, func() {
		ui.Box().Style(style.Width(style.Fill), style.Padding(14, 16)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			m.mobileTextArea("mmem", &b.MemoryText, "MEMORY.md", "", 6, 14, true).Style(style.Font(widgets.MonoFont), style.FontSize(m.Font(13)))
		})
		m.settingsSeparator()
		autoTidy := d.MemoryTidy.Enabled
		m.settingsSwitchRow("mauto-tidy", tr("Nightly auto-tidy"), &autoTidy, tr("Nightly auto-tidy"), b.Saving, func() {
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{
				Action: "update",
				Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, MemoryTidy: &autoTidy},
			})
		})
		m.settingsSeparator()
		// TODO(mygo 1.0): settingsAction no longer takes a context: give the key to the element it makes with .Key
		m.settingsAction(tr("Save")).Disabled(b.Saving).OnClick(func() {
			defer m.Refresh()
			b.Saving = true
			mem := b.MemoryText
			m.sendBotRequest(phoneproto.BotRequest{Action: "save-files", Files: &bot.FilesUpdate{ID: d.Bot.ID, Memory: &mem}})
		})
		m.settingsSeparator()
		// TODO(mygo 1.0): settingsAction no longer takes a context: give the key to the element it makes with .Key
		m.settingsAction(tr("Tidy now")).Disabled(b.Saving).OnClick(func() {
			defer m.Refresh()
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{Action: "tidy-memory", ID: d.Bot.ID})
		})
		if d.Bot.CanUndoMem {
			m.settingsSeparator()
			// TODO(mygo 1.0): settingsAction no longer takes a context: give the key to the element it makes with .Key
			m.settingsAction(tr("Undo")).Disabled(b.Saving).OnClick(func() {
				defer m.Refresh()
				b.Saving = true
				m.sendBotRequest(phoneproto.BotRequest{Action: "undo-memory", ID: d.Bot.ID})
			})
		}
	})

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.MemoryTopics) > 0 || len(d.Skills) > 0 {
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup(tr("Topic files"), "", func() {
			if len(d.MemoryTopics) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Padding(12, 16), style.Gap(6)).Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Topic files")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
					ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
						for _, topic := range d.MemoryTopics {
							m.mobileBotPill(topic, p.muted, p.surface)
						}
					})
				})
			}
			if len(d.MemoryTopics) > 0 && len(d.Skills) > 0 {
				m.settingsSeparator()
			}
			if len(d.Skills) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Padding(12, 16), style.Gap(6)).Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Bot skills")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
					ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
						for _, sk := range d.Skills {
							m.mobileBotPill(sk, p.muted, p.surface)
						}
					})
				})
			}
		})
	}
}

func (m *App) mobileBotAutomationsTab(d *bot.Detail) {
	b := &m.Bots
	p := m.Pal

	if len(d.Attention) > 0 {
		m.mobileBotAttentionGroup(d)
	}

	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup(tr("Look around & automations"), tr("Scheduled read-only scan across registered projects; never edits files or sends external messages."), func() {
		lookOn := b.EditLookOn
		m.settingsSwitchRow("mlook-toggle", tr("Scheduled Look around"), &lookOn, tr("Scheduled Look around"), b.Saving, func() {
			b.EditLookOn = lookOn
		})
		m.settingsSeparator()
		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Schedule (cron)")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
			// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			m.mobileInput("mlook-cron", &b.EditLookSchedule, tr("Schedule (cron)"), bot.DefaultLookAroundCron, true).Style(style.Font(widgets.MonoFont), style.FontSize(m.Font(14)))
		})
		m.settingsSeparator()
		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Focus")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
			m.mobileInput("mlook-focus", &b.EditLookFocus, tr("Focus"), tr("Optional: what to watch for"), true)
		})
		m.settingsSeparator()
		// TODO(mygo 1.0): this handler changes b.Saving, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		// TODO(mygo 1.0): settingsAction no longer takes a context: give the key to the element it makes with .Key
		m.settingsAction(tr("Save")).Disabled(b.Saving).OnClick(func() {
			defer m.Refresh()
			b.Saving = true
			sched, focus := b.EditLookSchedule, b.EditLookFocus
			m.sendBotRequest(phoneproto.BotRequest{
				Action:     "look-around",
				LookAround: &bot.LookAroundUpdate{ID: d.Bot.ID, Enabled: b.EditLookOn, Schedule: &sched, Focus: &focus},
			})
		})
		m.settingsSeparator()
		// TODO(mygo 1.0): settingsAction no longer takes a context: give the key to the element it makes with .Key
		m.settingsAction(tr("Look now")).Disabled(b.Saving || d.Bot.Paused).OnClick(func() {
			defer m.Refresh()
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{Action: "look-now", ID: d.Bot.ID})
		})
	})

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.Automations) > 0 {
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup(tr("Automations"), "", func() {
			for i, a := range d.Automations {
				a := a
				if i > 0 {
					m.settingsSeparator()
				}
				// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
				row := m.settingsButton(a.Name).Style(style.Gap(12))
				row.Children(func() {
					widgets.Icon("clock", 18, p.muted)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(a.Name).Style(style.FontSize(m.Font(15)), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
						if a.ScheduleText != "" {
							// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(a.ScheduleText).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
					switch {
					case a.Running:
						m.mobileBotPill(tr("Running"), p.link, p.link.Alpha(0.14))
					case !a.Enabled:
						m.mobileBotPill(tr("Paused"), p.muted, p.surface)
					default:
						m.mobileBotPill(tr("Enabled"), p.ok, p.ok.Alpha(0.14))
					}
				})
				row.OnClick(func() {
					defer m.Refresh()
					m.OpenDrawerPage("/automations")
				})
			}
		})
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.Threads) > 0 {
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup(tr("Conversations"), "", func() {
			for i, th := range d.Threads {
				th := th
				if i > 0 {
					m.settingsSeparator()
				}
				// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
				row := m.settingsButton(th.Title).Style(style.Gap(10))
				row.Children(func() {
					widgets.Icon("message-circle", 17, p.muted)
					// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(th.Title).Style(style.FontSize(m.Font(15)), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					if th.IsHome {
						m.mobileBotPill(tr("Home chat"), p.muted, p.surface)
					}
					widgets.Icon("chevron-right", 14, p.muted)
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
				row.OnClick(func() {
					defer m.Refresh()
					for _, t := range m.State.BotThreads[d.Bot.HomePath] {
						if t.ID == th.ID {
							m.OpenThread(t)
							return
						}
					}
					m.openBotChat(d.Bot, false)
				})
			}
		})
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.ActiveTasks) > 0 {
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup(tr("Delegated work"), "", func() {
			for i, task := range d.ActiveTasks {
				if i > 0 {
					m.settingsSeparator()
				}
				ui.Row().Key("mtask:"+task.ID).Style(style.Width(style.Fill), style.MinHeight(48), style.Padding(10, 16), style.Gap(10), style.Align(style.Center)).Children(func() {
					widgets.Icon("stack-2", 16, p.muted)
					// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(task.Title).Style(style.FontSize(m.Font(15)), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					m.mobileBotPill(task.State, p.muted, p.surface)
				})
			}
		})
	}
}

func (m *App) mobileBotChannelsTab(d *bot.Detail) {
	b := &m.Bots
	p := m.Pal

	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup(tr("External channels"), tr("Credentials are stored locally with 0600 permissions and never written to bots.json or synced to state snapshots."), func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(d.Channels) == 0 {
			ui.Column().Style(style.Width(style.Fill), style.Padding(16), style.Gap(4)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("No external channels configured")).Style(style.FontSize(m.Font(15)), style.FontWeight(500))
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Connect outbound to Telegram or Slack Socket Mode with no open port. Only listed user IDs can ask this bot.")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.LineHeight(1.4))
			})
		} else {
			for i, ch := range d.Channels {
				ch := ch
				if i > 0 {
					m.settingsSeparator()
				}
				ui.Column().Key("mch:"+ch.ID).Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
						platform := "Telegram"
						switch ch.Kind {
						case bot.ChannelKindSlack:
							platform = "Slack"
						case bot.ChannelKindWebot:
							platform = "WeChat"
						}
						title := platform
						if ch.Label != "" {
							title = ch.Label
						}
						// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(title).Style(style.FontSize(m.Font(16)), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
						m.mobileBotPill(platform, p.muted, p.surface)
						switch ch.SessionMode {
						case bot.SessionModeShared:
							m.mobileBotPill(tr("Shared chat"), p.muted, p.surface)
						case bot.SessionModePerChat:
							m.mobileBotPill(tr("Per chat"), p.muted, p.surface)
						default:
							m.mobileBotPill(tr("Auto"), p.muted, p.surface)
						}
						fg, bg := p.muted, p.surface
						switch ch.State {
						case "connected":
							fg, bg = p.ok, p.ok.Alpha(0.14)
						case "connecting":
							fg, bg = p.link, p.link.Alpha(0.14)
						case "error":
							fg, bg = p.danger, p.danger.Alpha(0.14)
						}
						m.mobileBotPill(ch.State, fg, bg)
					})
					watchChats := ch.WatchChatLabels()
					if !ch.HasChatScope() && len(ch.AllowedUsers) == 0 {
						// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.warn) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(tr("Watch chats and Who can ask are both empty: all external messages are blocked.")).Style(style.FontSize(m.Font(13)), style.TextColor(p.warn))
					} else {
						if len(watchChats) > 0 {
							// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(tr("Watch chats: ")+strings.Join(watchChats, ", ")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
						}
						if len(ch.AllowedUsers) > 0 {
							// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(tr("Who can ask: ")+strings.Join(ch.AllowedUsers, ", ")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
						}
					}
					if ch.Error != "" {
						// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(ch.Error).Style(style.FontSize(m.Font(13)), style.TextColor(p.danger), style.MaxLines(2))
					}
					ui.Row().Style(style.Width(style.Fill), style.Gap(16), style.Padding(2, 0, 0, 0)).Children(func() {
						// TODO(mygo 1.0): phoneButtonBase no longer takes a context: give the key to the element it makes with .Key
						editBtn := m.phoneButtonBase().Style(style.MinHeight(34), style.Padding(4, 2)).Disabled(b.Saving)
						editBtn.Children(func() {
							// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(p.link) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(tr("Edit")).Style(style.FontSize(m.Font(15)), style.TextColor(p.link))
						})
						// TODO(mygo 1.0): this handler changes b.ChannelEditing, b.ChanID, b.ChanKind, b.ChanLabel, b.ChanBaseURL, b.ChanEnabled, b.ChanChats, b.ChanUsers, b.ChanAccess, b.ChanSessionMode, b.ChanBotToken, b.ChanAppToken, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						editBtn.OnClick(func() {
							defer m.Refresh()
							b.ChannelEditing = true
							b.ChanID = ch.ID
							b.ChanKind = ch.Kind
							b.ChanLabel = ch.Label
							b.ChanBaseURL = ch.BaseURL
							b.ChanEnabled = ch.Enabled
							b.ChanChats = strings.Join(ch.AllowedChats, ", ")
							b.ChanUsers = strings.Join(ch.AllowedUsers, ", ")
							b.ChanAccess = ch.Access
							b.ChanSessionMode = ch.SessionMode
							if b.ChanSessionMode == "" {
								b.ChanSessionMode = bot.SessionModeAuto
							}
							b.ChanBotToken = ""
							b.ChanAppToken = ""
						})
						// TODO(mygo 1.0): phoneButtonBase no longer takes a context: give the key to the element it makes with .Key
						remBtn := m.phoneButtonBase().Style(style.MinHeight(34), style.Padding(4, 2)).Disabled(b.Saving)
						remBtn.Children(func() {
							// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(p.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(tr("Remove")).Style(style.FontSize(m.Font(15)), style.TextColor(p.danger))
						})
						// TODO(mygo 1.0): this handler changes b.Saving, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						remBtn.OnClick(func() {
							defer m.Refresh()
							b.Saving = true
							m.sendBotRequest(phoneproto.BotRequest{Action: "delete-channel", ID: d.Bot.ID, ChannelID: ch.ID})
						})
					})
				})
			}
		}
		if !b.ChannelEditing {
			m.settingsSeparator()
			// TODO(mygo 1.0): settingsAction no longer takes a context: give the key to the element it makes with .Key
			m.settingsAction(tr("Add channel")).Disabled(b.Saving).OnClick(func() {
				defer m.Refresh()
				b.ChannelEditing = true
				b.ChanID = ""
				b.ChanKind = bot.ChannelKindTelegram
				b.ChanLabel = ""
				b.ChanBaseURL = ""
				b.ChanEnabled = true
				b.ChanChats = ""
				b.ChanUsers = ""
				b.ChanAccess = bot.DefaultChannelAccess
				b.ChanSessionMode = bot.SessionModeAuto
				b.ChanBotToken = ""
				b.ChanAppToken = ""
			})
		}
	})

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if b.ChannelEditing {
		formTitle := tr("Add channel")
		if b.ChanID != "" {
			formTitle = tr("Edit channel")
		}
		formFooter := tr("Set Watch chats to only follow specific chats/channels, or Who can ask to allow specific user IDs. Leaving both empty blocks everyone.")
		if b.ChanKind == bot.ChannelKindWebot {
			formFooter = tr("Use /group/<name> or /dm/<name> in the URL, or fill Watch chats, to follow specific chats; others are silently ignored. Groups respond only when @-mentioned.")
		}
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup(formTitle, formFooter, func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Platform")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
				kindIdx := 0
				switch b.ChanKind {
				case bot.ChannelKindSlack:
					kindIdx = 1
				case bot.ChannelKindWebot:
					kindIdx = 2
				}
				m.mobileSegmented("mch-kind", tr("Platform"), kindIdx, b.Saving, func(next int) {
					switch next {
					case 1:
						b.ChanKind = bot.ChannelKindSlack
					case 2:
						b.ChanKind = bot.ChannelKindWebot
						if b.ChanBaseURL == "" {
							b.ChanBaseURL = bot.DefaultWebotURL
						}
					default:
						b.ChanKind = bot.ChannelKindTelegram
					}
				}, "Telegram", "Slack", "WeChat")
			})
			m.settingsSeparator()
			enabled := b.ChanEnabled
			m.settingsSwitchRow("mch-enabled", tr("Enabled"), &enabled, tr("Enabled"), b.Saving, func() {
				b.ChanEnabled = enabled
			})
			m.settingsSeparator()
			ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Session routing")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
				modeIdx := 0
				switch b.ChanSessionMode {
				case bot.SessionModeShared:
					modeIdx = 1
				case bot.SessionModePerChat:
					modeIdx = 2
				}
				m.mobileSegmented("mch-session", tr("Session routing"), modeIdx, b.Saving, func(next int) {
					switch next {
					case 1:
						b.ChanSessionMode = bot.SessionModeShared
					case 2:
						b.ChanSessionMode = bot.SessionModePerChat
					default:
						b.ChanSessionMode = bot.SessionModeAuto
					}
				}, tr("Auto"), tr("Shared chat"), tr("Per chat"))
			})
			m.settingsSeparator()
			ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Label")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
				m.mobileInput("mch-label", &b.ChanLabel, tr("Label"), tr("Optional display label"), true)
			})
			if b.ChanKind == bot.ChannelKindWebot {
				m.settingsSeparator()
				ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Webot API URL")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
					// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					m.mobileInput("mch-base-url", &b.ChanBaseURL, tr("Webot API URL"), bot.DefaultWebotURL, true).Style(style.Font(widgets.MonoFont), style.FontSize(m.Font(14)))
				})
			}
			m.settingsSeparator()
			tokenLabel := tr("Bot token")
			tokenPlaceholder := tr("Telegram token or Slack xoxb- token (leave empty to keep existing).")
			if b.ChanKind == bot.ChannelKindWebot {
				tokenLabel = tr("API key")
				tokenPlaceholder = tr("Webot WX_WECHAT_API_KEY (leave empty to keep existing).")
			}
			ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tokenLabel).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
				m.mobileInput("mch-bot-token", &b.ChanBotToken, tokenLabel, tokenPlaceholder, true).Password(true)
			})
			if b.ChanKind == bot.ChannelKindSlack {
				m.settingsSeparator()
				ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Slack app-level token")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
					m.mobileInput("mch-app-token", &b.ChanAppToken, tr("Slack app-level token"), "xapp-…", true).Password(true)
				})
			}
			m.settingsSeparator()
			chatsPlaceholder := "-1001234567890"
			usersPlaceholder := "123456789"
			if b.ChanKind == bot.ChannelKindWebot {
				chatsPlaceholder = tr("e.g. Ops Group, 12345@chatroom, WeChat ID, nickname, wxid_...")
				usersPlaceholder = tr("WeChat ID, nickname, or wxid_...")
			}
			ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Watch chats")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
				m.mobileInput("mch-chats", &b.ChanChats, tr("Watch chats"), chatsPlaceholder, true)
			})
			m.settingsSeparator()
			ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Who can ask")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
				m.mobileInput("mch-users", &b.ChanUsers, tr("Who can ask"), usersPlaceholder, true)
			})
		})
		ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
			m.primaryActionButton("mch-save", tr("Save channel"), b.Saving).OnClick(func() {
				defer m.Refresh()
				b.Saving = true
				var chats []string
				for _, part := range strings.FieldsFunc(b.ChanChats, func(r rune) bool { return r == ',' || r == '，' }) {
					if s := strings.TrimSpace(part); s != "" {
						chats = append(chats, s)
					}
				}
				var users []string
				for _, part := range strings.FieldsFunc(b.ChanUsers, func(r rune) bool { return r == ',' || r == '，' }) {
					if s := strings.TrimSpace(part); s != "" {
						users = append(users, s)
					}
				}
				m.sendBotRequest(phoneproto.BotRequest{
					Action: "save-channel",
					Channel: &bot.ChannelSaveInput{
						BotID:        d.Bot.ID,
						ChannelID:    b.ChanID,
						Kind:         b.ChanKind,
						Label:        b.ChanLabel,
						BaseURL:      b.ChanBaseURL,
						Enabled:      b.ChanEnabled,
						AllowedChats: chats,
						AllowedUsers: users,
						Access:       b.ChanAccess,
						SessionMode:  b.ChanSessionMode,
						BotToken:     b.ChanBotToken,
						AppToken:     b.ChanAppToken,
					},
				})
			})
			m.secondaryActionButton("mch-cancel", tr("Cancel"), b.Saving).OnClick(func() {
				defer m.Refresh()
				b.ChannelEditing = false
			})
		})
	}
}
