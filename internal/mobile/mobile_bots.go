package mobile

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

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
func (m *App) drawerBots(c *ui.Context) {
	p := m.Pal
	ui.Column(c).FillWidth().Margin(0, 0, 14, 0).Transition(widgets.Follow).Children(func() {
		ui.Row(c.Key("bots-heading")).FillWidth().AlignItems(ui.Center).Padding(0, 0, 0, 10).Margin(0, 0, 4, 0).Children(func() {
			ui.Text(c, tr("Bots")).FontSize(m.Font(13)).FontWeight(500).TextColor(p.muted).Grow(1)
			addBtn := m.phoneButtonBase(c.Key("add-bot")).Size(36, 36).Radius(10).AlignItems(ui.Center).Justify(ui.Center).Label(tr("New bot")).Transition(widgets.HoverColors)
			if addBtn.Pressed() {
				addBtn.Background(p.surface)
			}
			addBtn.Children(func() {
				widgets.Icon(c, "plus", 18, p.muted)
			})
			if addBtn.Clicked() {
				m.openNewBotMobile()
			}
		})
		for _, v := range m.State.Bots {
			v := v
			active := m.Selected == v.HomePath
			ui.Row(c.Key("drawer-bot:"+v.ID)).FillWidth().AlignItems(ui.Center).Transition(widgets.RowMotion).Children(func() {
				row := m.phoneButtonBase(c.Key("open")).Grow(1).MinWidth(0).MinHeight(44).Padding(0, 10).Gap(10).Radius(10).Label(v.Name).Transition(widgets.HoverColors)
				if row.Pressed() || active {
					row.Background(p.surface)
				}
				iconName := "user-circle"
				iconColor := p.ink
				if v.Paused {
					iconName = "player-pause"
					iconColor = p.muted
				}
				row.Children(func() {
					widgets.Icon(c, iconName, 19, iconColor)
					nameEl := ui.Text(c, v.Name).FontSize(m.Font(15)).FontWeight(500).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					if v.Paused {
						nameEl.TextColor(p.muted)
					}
					var waiting, running, unread bool
					for _, thread := range m.State.BotThreads[v.HomePath] {
						waiting = waiting || m.waitingForReply(thread)
						running = running || thread.Busy && !thread.Loading
						unread = unread || !thread.Busy && !thread.Loading && m.completionUnread(thread)
					}
					if waiting || running || unread {
						ui.Row(c.Key("status")).Width(16).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							switch {
							case waiting:
								widgets.SidebarWaitingDot(c.Key("waiting"), m.Dark, v.Name)
							case running:
								ui.Spinner(c.Key("running")).Size(15, 15).Label(tr("Working…"))
							case unread:
								widgets.SidebarUnreadDot(c.Key("unread"), m.Dark, v.Name)
							}
						})
					}
				})
				if row.Clicked() {
					m.openBotChat(v, false)
				}
				cfg := m.phoneButtonBase(c.Key("cfg")).Size(36, 36).Radius(10).AlignItems(ui.Center).Justify(ui.Center).Label(tr("Bot settings")).Transition(widgets.HoverColors)
				if cfg.Pressed() {
					cfg.Background(p.surface)
				}
				cfg.Children(func() {
					widgets.Icon(c, "settings", 18, p.muted)
				})
				if cfg.Clicked() {
					m.openBotDetailMobile(v.ID)
					m.OpenDrawerPage("/bots")
				}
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

func (m *App) mobileBotPill(c *ui.Context, label string, fg, bg ui.Color) {
	ui.Row(c).Height(22).PaddingX(9).Radius(11).AlignItems(ui.Center).Shrink(0).Background(bg).Children(func() {
		ui.Text(c, label).FontSize(min(m.Font(12), 14)).FontWeight(500).TextColor(fg).SingleLine()
	})
}

func (m *App) mobileBotBanner(c *ui.Context, key, icon, text string, fg, bg ui.Color) {
	ui.Row(c.Key(key)).FillWidth().Padding(11, 14).Gap(8).AlignItems(ui.Center).Radius(mobileRadiusGroup).Background(bg).Transition(widgets.Reveal).Children(func() {
		widgets.Icon(c, icon, 16, fg)
		ui.Text(c, text).FontSize(m.Font(14)).TextColor(fg).Grow(1).MinWidth(0).Wrap()
	})
}

func (m *App) botsPage(c *ui.Context) {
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
	m.navBar(c, navBarOptions{
		Path:          "/bots",
		Title:         title,
		Subtitle:      subtitle,
		TrailingCount: 1,
		Trailing: func() {
			if b.Mode == "detail" && b.Detail != nil {
				if m.navAction(c, "bot-open-chat", tr("Open chat"), "message-circle").Clicked() {
					m.openBotChat(b.Detail.Bot, false)
				}
			} else if b.Mode == "create" {
				if m.navAction(c, "bot-cancel", tr("Cancel"), "x").Clicked() {
					b.Mode = ""
					b.Err = ""
					b.StatusNote = ""
					m.Home()
				}
			} else {
				if m.navAction(c, "new-bot", tr("New bot"), "plus").Disabled(!m.Connected || !m.State.BotsSupported).Clicked() {
					m.openNewBotMobile()
				}
			}
		},
	})
	m.settingsBody(c, func() {
		if !m.Connected {
			m.settingsGroup(c.Key("bots-offline"), "", "", func() {
				ui.Text(c, tr("Connect to your desktop to manage bots.")).Padding(16).FontSize(m.Font(15)).TextColor(p.muted).Wrap()
			})
			return
		}
		if !m.State.BotsSupported {
			m.settingsGroup(c.Key("bots-unsupported"), "", "", func() {
				ui.Text(c, tr("Update the desktop app to use bots.")).Padding(16).FontSize(m.Font(15)).TextColor(p.muted).Wrap()
			})
			return
		}
		if b.Err != "" {
			m.mobileBotBanner(c, "mbot-err", "alert-circle", b.Err, p.danger, p.danger.Alpha(0.12))
		}
		if b.StatusNote != "" {
			m.mobileBotBanner(c, "mbot-note", "check", b.StatusNote, p.ok, p.ok.Alpha(0.12))
		}
		switch b.Mode {
		case "create":
			m.mobileBotCreateView(c)
		case "detail":
			m.mobileBotDetailView(c)
		default:
			m.mobileBotsListView(c)
		}
	})
}

func (m *App) mobileBotsListView(c *ui.Context) {
	p := m.Pal
	if len(m.State.Bots) == 0 {
		m.settingsGroup(c.Key("no-bots"), "", "", func() {
			ui.Column(c).FillWidth().Padding(20, 16).Gap(6).Children(func() {
				ui.Text(c, tr("No bots yet")).FontSize(m.Font(16)).FontWeight(600)
				ui.Text(c, tr("Create a bot to keep persistent instructions and memory in Markdown and delegate tasks across all registered projects.")).FontSize(m.Font(14)).TextColor(p.muted).LineHeight(1.45).Wrap()
			})
		})
		return
	}
	m.settingsGroup(c.Key("bots-list-group"), tr("Bots"), "", func() {
		for i, v := range m.State.Bots {
			v := v
			if i > 0 {
				m.settingsSeparator(c)
			}
			row := m.settingsButton(c.Key("mbot:"+v.ID), v.Name).Gap(12)
			row.Children(func() {
				widgets.Icon(c, "user-circle", 22, p.ink)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, v.Name).FontSize(m.Font(16)).FontWeight(500).SingleLine().Ellipsis("…")
						if v.Paused {
							m.mobileBotPill(c, tr("Paused"), p.warn, p.warn.Alpha(0.14))
						}
					})
					if v.Purpose != "" {
						ui.Text(c, v.Purpose).FontSize(m.Font(13)).TextColor(p.muted).MaxLines(2)
					}
				})
				widgets.Icon(c, "chevron-right", 14, p.muted)
			})
			if row.Clicked() {
				m.openBotDetailMobile(v.ID)
			}
		}
	})
}

func (m *App) mobileBotCreateView(c *ui.Context) {
	b := &m.Bots
	m.settingsGroup(c.Key("create-identity"), tr("Identity"), tr("Written to SOUL.md as the bot's starting mission."), func() {
		ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
			ui.Text(c, tr("Name")).FontSize(m.Font(13)).TextColor(m.Pal.muted)
			m.mobileInput(c, "mbot-name", &b.NewName, tr("Name"), tr("For example, Scout"), true)
		})
		m.settingsSeparator(c)
		ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
			ui.Text(c, tr("Purpose")).FontSize(m.Font(13)).TextColor(m.Pal.muted)
			m.mobileTextArea(c, "mbot-purpose", &b.NewPurpose, tr("Purpose"), tr("Optional: what this bot is for and how it should work"), 3, 6, true)
		})
	})

	m.mobileBotAgentGroup(c.Key("create-agent"), b.NewAgent, b.Saving, func(id string) {
		b.NewAgent = id
	})

	m.mobileBotPermissionGroup(c.Key("create-policy"), agentpolicy.Normalize(b.NewPolicy), b.Saving, func(pol string) {
		b.NewPolicy = pol
	})

	ui.Column(c).FillWidth().Gap(10).Children(func() {
		if m.primaryActionButton(c, "mbot-create", tr("Create bot"), b.Saving || strings.TrimSpace(b.NewName) == "").Clicked() {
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
		}
		if m.secondaryActionButton(c, "mbot-cancel", tr("Cancel"), b.Saving).Clicked() {
			b.Mode = ""
			m.Home()
		}
	})
}

func (m *App) mobileBotAgentGroup(c *ui.Context, selected string, disabled bool, pick func(string)) {
	agents := m.mobileBotAgents()
	m.settingsGroup(c, tr("Default agent"), "", func() {
		ui.Column(c).FillWidth().Role(ui.RoleRadioGroup).Label(tr("Default agent")).Children(func() {
			for i, id := range agents {
				id := id
				if i > 0 {
					m.settingsSeparator(c)
				}
				row := m.settingsButton(c.Key("ag:"+id), model.AgentName(id)).Gap(12).Role(ui.RoleRadio).Checked(selected == id).Disabled(disabled)
				row.Children(func() {
					widgets.AgentIcon(c, id, 20)
					ui.Text(c, model.AgentName(id)).FontSize(m.Font(16)).Grow(1).MinWidth(0).Wrap()
					if selected == id {
						widgets.Icon(c, "check", 18, m.Pal.link)
					}
				})
				if row.Clicked() && selected != id {
					pick(id)
				}
			}
		})
	})
}

func (m *App) mobileBotPermissionGroup(c *ui.Context, selected string, disabled bool, pick func(string)) {
	p := m.Pal
	choices := []struct {
		value, title, detail, icon string
		warn                       bool
	}{
		{"on-request", tr("Ask when needed"), tr("Always ask before editing external files or accessing the internet"), "hand-stop", false},
		{"on-failure", tr("Automatic approval"), tr("Request approval only for detected risky actions"), "shield", false},
		{"never", tr("Full access"), tr("Unrestricted access to the internet and any file on your computer"), "shield-exclamation", true},
	}
	m.settingsGroup(c, tr("Permission mode"), tr("Controls whether this bot asks for approval before running commands or editing files."), func() {
		ui.Column(c).FillWidth().Role(ui.RoleRadioGroup).Label(tr("Permission mode")).Children(func() {
			for i, ch := range choices {
				ch := ch
				if i > 0 {
					m.settingsSeparator(c)
				}
				row := m.settingsButton(c.Key("pol:"+ch.value), ch.title).Gap(12).Role(ui.RoleRadio).Checked(selected == ch.value).Disabled(disabled)
				iconColor, titleColor := p.muted, p.ink
				if ch.warn {
					iconColor, titleColor = p.warn, p.warn
				}
				row.Children(func() {
					widgets.Icon(c, ch.icon, 20, iconColor)
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, ch.title).FontSize(m.Font(16)).TextColor(titleColor).Wrap()
						ui.Text(c, ch.detail).FontSize(m.Font(13)).TextColor(p.muted).LineHeight(1.35).Wrap()
					})
					if selected == ch.value {
						widgets.Icon(c, "check", 18, p.link)
					}
				})
				if row.Clicked() && selected != ch.value {
					pick(ch.value)
				}
			}
		})
	})
}

func (m *App) mobileBotDetailView(c *ui.Context) {
	b := &m.Bots
	p := m.Pal
	if b.Loading && b.Detail == nil {
		ui.Row(c).FillWidth().Gap(10).Padding(16, 4).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c)
			ui.Text(c, tr("Loading…")).FontSize(m.Font(15)).TextColor(p.muted)
		})
		return
	}
	if b.Detail == nil {
		return
	}
	d := b.Detail

	if next, changed := m.mobileSegmented(c, "mbot-tabs", tr("Bot settings"), b.Tab, false,
		tr("General"), tr("Memory"), tr("Routines"), tr("Channels")); changed {
		b.Tab = next
		b.Err = ""
		b.StatusNote = ""
	}

	ui.Column(c.Key(fmt.Sprint("mbot-pane:", d.Bot.ID, ":", b.Tab))).FillWidth().Gap(22).Transition(widgets.CrossFade).Children(func() {
		switch b.Tab {
		case mobileBotTabMemory:
			m.mobileBotMemoryTab(c, d)
		case mobileBotTabAutomations:
			m.mobileBotAutomationsTab(c, d)
		case mobileBotTabChannels:
			m.mobileBotChannelsTab(c, d)
		default:
			m.mobileBotGeneralTab(c, d)
		}
	})
}

func (m *App) mobileBotGeneralTab(c *ui.Context, d *bot.Detail) {
	b := &m.Bots
	p := m.Pal

	// Primary quick action — single IM chat entry
	if m.primaryActionButton(c, "mopen-chat", tr("Open chat"), false).Clicked() {
		m.openBotChat(d.Bot, false)
	}

	if len(d.Attention) > 0 {
		m.mobileBotAttentionGroup(c, d)
	}

	// Profile & runtime
	nameDirty := strings.TrimSpace(b.EditName) != "" && strings.TrimSpace(b.EditName) != d.Bot.Name
	m.settingsGroup(c.Key("mbot-profile"), tr("Profile & runtime"), tr("Temporarily stops new turns, Look around checks, and external channels for this bot."), func() {
		ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
			ui.Text(c, tr("Name")).FontSize(m.Font(13)).TextColor(p.muted)
			m.mobileInput(c, "medit-name", &b.EditName, tr("Name"), tr("Name"), true)
		})
		if nameDirty {
			m.settingsSeparator(c)
			if m.settingsAction(c.Key("msave-name"), tr("Save")).Disabled(b.Saving).Clicked() {
				name := strings.TrimSpace(b.EditName)
				b.Saving = true
				m.sendBotRequest(phoneproto.BotRequest{
					Action: "update",
					Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Name: &name},
				})
			}
		}
		m.settingsSeparator(c)
		ui.Column(c).FillWidth().Padding(12, 16).Gap(4).Children(func() {
			ui.Text(c, tr("Home folder")).FontSize(m.Font(13)).TextColor(p.muted)
			ui.Text(c, d.Bot.HomePath).Font(widgets.MonoFont).FontSize(m.Font(12)).TextColor(p.muted).Wrap()
		})
		m.settingsSeparator(c)
		paused := d.Bot.Paused
		if m.settingsSwitchRow(c, "mpause", tr("Pause bot"), &paused, tr("Pause bot"), b.Saving) {
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{
				Action: "update",
				Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Paused: &paused},
			})
		}
	})

	m.mobileBotAgentGroup(c.Key("mbot-agent"), d.Bot.Agent, b.Saving, func(id string) {
		b.Saving = true
		b.EditAgent = id
		m.sendBotRequest(phoneproto.BotRequest{
			Action: "update",
			Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Agent: &id},
		})
	})

	m.mobileBotPermissionGroup(c.Key("mbot-policy"), agentpolicy.Normalize(d.Bot.Policy), b.Saving, func(pol string) {
		b.Saving = true
		b.EditPolicy = pol
		m.sendBotRequest(phoneproto.BotRequest{
			Action: "update",
			Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Policy: &pol},
		})
	})

	// Danger zone
	m.settingsGroup(c.Key("mbot-danger"), tr("Danger zone"), tr("Resetting clears chat context while keeping SOUL.md and MEMORY.md. Deleting permanently removes this bot and its files."), func() {
		resetRow := m.settingsButton(c.Key("mreset-chat"), tr("Reset conversation")).Disabled(b.Saving)
		resetRow.Children(func() {
			ui.Text(c, tr("Reset conversation")).FontSize(m.Font(17)).TextColor(p.warn)
		})
		if resetRow.Clicked() {
			m.openBotChat(d.Bot, true)
		}
		m.settingsSeparator(c)
		if b.ConfirmDelete == d.Bot.ID {
			ui.Text(c, tr("Delete this bot and its home folder?")).Padding(14, 16).FontSize(m.Font(14)).TextColor(p.danger).Wrap()
			m.settingsSeparator(c)
			confirm := m.settingsButton(c.Key("mconfirm-del"), tr("Confirm delete")).Disabled(b.Saving)
			confirm.Children(func() {
				ui.Text(c, tr("Confirm delete")).FontSize(m.Font(17)).FontWeight(600).TextColor(p.danger)
			})
			if confirm.Clicked() {
				b.Saving = true
				m.sendBotRequest(phoneproto.BotRequest{Action: "delete", ID: d.Bot.ID, RemoveFiles: true})
			}
			m.settingsSeparator(c)
			if m.settingsAction(c.Key("mcancel-del"), tr("Cancel")).Disabled(b.Saving).Clicked() {
				b.ConfirmDelete = ""
			}
		} else {
			del := m.settingsButton(c.Key("mdelete"), tr("Delete bot")).Disabled(b.Saving)
			del.Children(func() {
				ui.Text(c, tr("Delete bot")).FontSize(m.Font(17)).TextColor(p.danger)
			})
			if del.Clicked() {
				b.ConfirmDelete = d.Bot.ID
			}
		}
	})
}

func (m *App) mobileBotAttentionGroup(c *ui.Context, d *bot.Detail) {
	p := m.Pal
	m.settingsGroup(c.Key("mbot-attention"), tr("Needs you"), "", func() {
		for i, att := range d.Attention {
			att := att
			if i > 0 {
				m.settingsSeparator(c)
			}
			row := m.settingsButton(c.Key(fmt.Sprint("att:", i)), att.Title).Gap(12)
			row.Children(func() {
				widgets.Icon(c, "alert-circle", 18, p.warn)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, att.Title).FontSize(m.Font(15)).FontWeight(500).Wrap()
					if att.Detail != "" {
						ui.Text(c, att.Detail).FontSize(m.Font(13)).TextColor(p.muted).MaxLines(2)
					}
				})
				if att.ThreadID != 0 || att.Automation != "" {
					widgets.Icon(c, "chevron-right", 14, p.muted)
				}
			})
			if row.Clicked() {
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
			}
		}
	})
}

func (m *App) mobileBotMemoryTab(c *ui.Context, d *bot.Detail) {
	b := &m.Bots
	p := m.Pal

	m.settingsGroup(c.Key("mbot-soul"), "SOUL.md", tr("Loaded at the start of every chat and whenever it changes on disk."), func() {
		ui.Box(c).FillWidth().Padding(14, 16).Children(func() {
			m.mobileTextArea(c, "msoul", &b.SoulText, "SOUL.md", "", 6, 14, true).Font(widgets.MonoFont).FontSize(m.Font(13))
		})
		m.settingsSeparator(c)
		if m.settingsAction(c.Key("msave-soul"), tr("Save")).Disabled(b.Saving).Clicked() {
			b.Saving = true
			s := b.SoulText
			m.sendBotRequest(phoneproto.BotRequest{Action: "save-files", Files: &bot.FilesUpdate{ID: d.Bot.ID, Soul: &s}})
		}
	})

	tidyFooter := tr("Durable dated facts maintained across chats. Never store API keys or passwords here.")
	if d.MemoryTidy.LastSummary != "" {
		tidyFooter = d.MemoryTidy.LastSummary + "\n" + tidyFooter
	}
	m.settingsGroup(c.Key("mbot-memory"), "MEMORY.md", tidyFooter, func() {
		ui.Box(c).FillWidth().Padding(14, 16).Children(func() {
			m.mobileTextArea(c, "mmem", &b.MemoryText, "MEMORY.md", "", 6, 14, true).Font(widgets.MonoFont).FontSize(m.Font(13))
		})
		m.settingsSeparator(c)
		autoTidy := d.MemoryTidy.Enabled
		if m.settingsSwitchRow(c, "mauto-tidy", tr("Nightly auto-tidy"), &autoTidy, tr("Nightly auto-tidy"), b.Saving) {
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{
				Action: "update",
				Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, MemoryTidy: &autoTidy},
			})
		}
		m.settingsSeparator(c)
		if m.settingsAction(c.Key("msave-mem"), tr("Save")).Disabled(b.Saving).Clicked() {
			b.Saving = true
			mem := b.MemoryText
			m.sendBotRequest(phoneproto.BotRequest{Action: "save-files", Files: &bot.FilesUpdate{ID: d.Bot.ID, Memory: &mem}})
		}
		m.settingsSeparator(c)
		if m.settingsAction(c.Key("mtidy-mem"), tr("Tidy now")).Disabled(b.Saving).Clicked() {
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{Action: "tidy-memory", ID: d.Bot.ID})
		}
		if d.Bot.CanUndoMem {
			m.settingsSeparator(c)
			if m.settingsAction(c.Key("mundo-mem"), tr("Undo")).Disabled(b.Saving).Clicked() {
				b.Saving = true
				m.sendBotRequest(phoneproto.BotRequest{Action: "undo-memory", ID: d.Bot.ID})
			}
		}
	})

	if len(d.MemoryTopics) > 0 || len(d.Skills) > 0 {
		m.settingsGroup(c.Key("mbot-extra-files"), tr("Topic files"), "", func() {
			if len(d.MemoryTopics) > 0 {
				ui.Column(c).FillWidth().Padding(12, 16).Gap(6).Children(func() {
					ui.Text(c, tr("Topic files")).FontSize(m.Font(13)).TextColor(p.muted)
					ui.Row(c).Wrap().Gap(6).Children(func() {
						for _, topic := range d.MemoryTopics {
							m.mobileBotPill(c, topic, p.muted, p.surface)
						}
					})
				})
			}
			if len(d.MemoryTopics) > 0 && len(d.Skills) > 0 {
				m.settingsSeparator(c)
			}
			if len(d.Skills) > 0 {
				ui.Column(c).FillWidth().Padding(12, 16).Gap(6).Children(func() {
					ui.Text(c, tr("Bot skills")).FontSize(m.Font(13)).TextColor(p.muted)
					ui.Row(c).Wrap().Gap(6).Children(func() {
						for _, sk := range d.Skills {
							m.mobileBotPill(c, sk, p.muted, p.surface)
						}
					})
				})
			}
		})
	}
}

func (m *App) mobileBotAutomationsTab(c *ui.Context, d *bot.Detail) {
	b := &m.Bots
	p := m.Pal

	if len(d.Attention) > 0 {
		m.mobileBotAttentionGroup(c, d)
	}

	m.settingsGroup(c.Key("mbot-look"), tr("Look around & automations"), tr("Scheduled read-only scan across registered projects; never edits files or sends external messages."), func() {
		lookOn := b.EditLookOn
		if m.settingsSwitchRow(c, "mlook-toggle", tr("Scheduled Look around"), &lookOn, tr("Scheduled Look around"), b.Saving) {
			b.EditLookOn = lookOn
		}
		m.settingsSeparator(c)
		ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
			ui.Text(c, tr("Schedule (cron)")).FontSize(m.Font(13)).TextColor(p.muted)
			m.mobileInput(c, "mlook-cron", &b.EditLookSchedule, tr("Schedule (cron)"), bot.DefaultLookAroundCron, true).Font(widgets.MonoFont).FontSize(m.Font(14))
		})
		m.settingsSeparator(c)
		ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
			ui.Text(c, tr("Focus")).FontSize(m.Font(13)).TextColor(p.muted)
			m.mobileInput(c, "mlook-focus", &b.EditLookFocus, tr("Focus"), tr("Optional: what to watch for"), true)
		})
		m.settingsSeparator(c)
		if m.settingsAction(c.Key("mlook-save"), tr("Save")).Disabled(b.Saving).Clicked() {
			b.Saving = true
			sched, focus := b.EditLookSchedule, b.EditLookFocus
			m.sendBotRequest(phoneproto.BotRequest{
				Action:     "look-around",
				LookAround: &bot.LookAroundUpdate{ID: d.Bot.ID, Enabled: b.EditLookOn, Schedule: &sched, Focus: &focus},
			})
		}
		m.settingsSeparator(c)
		if m.settingsAction(c.Key("mlook-now"), tr("Look now")).Disabled(b.Saving || d.Bot.Paused).Clicked() {
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{Action: "look-now", ID: d.Bot.ID})
		}
	})

	if len(d.Automations) > 0 {
		m.settingsGroup(c.Key("mbot-autos"), tr("Automations"), "", func() {
			for i, a := range d.Automations {
				a := a
				if i > 0 {
					m.settingsSeparator(c)
				}
				row := m.settingsButton(c.Key("mauto:"+a.ID), a.Name).Gap(12)
				row.Children(func() {
					widgets.Icon(c, "clock", 18, p.muted)
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, a.Name).FontSize(m.Font(15)).FontWeight(500).SingleLine().Ellipsis("…")
						if a.ScheduleText != "" {
							ui.Text(c, a.ScheduleText).FontSize(m.Font(13)).TextColor(p.muted).SingleLine().Ellipsis("…")
						}
					})
					switch {
					case a.Running:
						m.mobileBotPill(c, tr("Running"), p.link, p.link.Alpha(0.14))
					case !a.Enabled:
						m.mobileBotPill(c, tr("Paused"), p.muted, p.surface)
					default:
						m.mobileBotPill(c, tr("Enabled"), p.ok, p.ok.Alpha(0.14))
					}
				})
				if row.Clicked() {
					m.OpenDrawerPage("/automations")
				}
			}
		})
	}

	if len(d.Threads) > 0 {
		m.settingsGroup(c.Key("mbot-threads"), tr("Conversations"), "", func() {
			for i, th := range d.Threads {
				th := th
				if i > 0 {
					m.settingsSeparator(c)
				}
				row := m.settingsButton(c.Key(fmt.Sprint("mth:", th.ID)), th.Title).Gap(10)
				row.Children(func() {
					widgets.Icon(c, "message-circle", 17, p.muted)
					ui.Text(c, th.Title).FontSize(m.Font(15)).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					if th.IsHome {
						m.mobileBotPill(c, tr("Home chat"), p.muted, p.surface)
					}
					widgets.Icon(c, "chevron-right", 14, p.muted)
				})
				if row.Clicked() {
					for _, t := range m.State.BotThreads[d.Bot.HomePath] {
						if t.ID == th.ID {
							m.OpenThread(t)
							return
						}
					}
					m.openBotChat(d.Bot, false)
				}
			}
		})
	}

	if len(d.ActiveTasks) > 0 {
		m.settingsGroup(c.Key("mbot-tasks"), tr("Delegated work"), "", func() {
			for i, task := range d.ActiveTasks {
				if i > 0 {
					m.settingsSeparator(c)
				}
				ui.Row(c.Key("mtask:"+task.ID)).FillWidth().MinHeight(48).Padding(10, 16).Gap(10).AlignItems(ui.Center).Children(func() {
					widgets.Icon(c, "stack-2", 16, p.muted)
					ui.Text(c, task.Title).FontSize(m.Font(15)).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					m.mobileBotPill(c, task.State, p.muted, p.surface)
				})
			}
		})
	}
}

func (m *App) mobileBotChannelsTab(c *ui.Context, d *bot.Detail) {
	b := &m.Bots
	p := m.Pal

	m.settingsGroup(c.Key("mbot-channels"), tr("External channels"), tr("Credentials are stored locally with 0600 permissions and never written to bots.json or synced to state snapshots."), func() {
		if len(d.Channels) == 0 {
			ui.Column(c).FillWidth().Padding(16).Gap(4).Children(func() {
				ui.Text(c, tr("No external channels configured")).FontSize(m.Font(15)).FontWeight(500)
				ui.Text(c, tr("Connect outbound to Telegram or Slack Socket Mode with no open port. Only listed user IDs can ask this bot.")).FontSize(m.Font(13)).TextColor(p.muted).LineHeight(1.4).Wrap()
			})
		} else {
			for i, ch := range d.Channels {
				ch := ch
				if i > 0 {
					m.settingsSeparator(c)
				}
				ui.Column(c.Key("mch:"+ch.ID)).FillWidth().Padding(14, 16).Gap(8).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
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
						ui.Text(c, title).FontSize(m.Font(16)).FontWeight(500).SingleLine().Ellipsis("…")
						m.mobileBotPill(c, platform, p.muted, p.surface)
						switch ch.SessionMode {
						case bot.SessionModeShared:
							m.mobileBotPill(c, tr("Shared chat"), p.muted, p.surface)
						case bot.SessionModePerChat:
							m.mobileBotPill(c, tr("Per chat"), p.muted, p.surface)
						default:
							m.mobileBotPill(c, tr("Auto"), p.muted, p.surface)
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
						m.mobileBotPill(c, ch.State, fg, bg)
					})
					watchChats := ch.WatchChatLabels()
					if !ch.HasChatScope() && len(ch.AllowedUsers) == 0 {
						ui.Text(c, tr("Watch chats and Who can ask are both empty: all external messages are blocked.")).FontSize(m.Font(13)).TextColor(p.warn).Wrap()
					} else {
						if len(watchChats) > 0 {
							ui.Text(c, tr("Watch chats: ")+strings.Join(watchChats, ", ")).FontSize(m.Font(13)).TextColor(p.muted).Wrap()
						}
						if len(ch.AllowedUsers) > 0 {
							ui.Text(c, tr("Who can ask: ")+strings.Join(ch.AllowedUsers, ", ")).FontSize(m.Font(13)).TextColor(p.muted).Wrap()
						}
					}
					if ch.Error != "" {
						ui.Text(c, ch.Error).FontSize(m.Font(13)).TextColor(p.danger).MaxLines(2)
					}
					ui.Row(c).FillWidth().Gap(16).Padding(2, 0, 0, 0).Children(func() {
						editBtn := m.phoneButtonBase(c.Key("medit-ch:"+ch.ID)).MinHeight(34).Padding(4, 2).Disabled(b.Saving)
						editBtn.Children(func() { ui.Text(c, tr("Edit")).FontSize(m.Font(15)).TextColor(p.link) })
						if editBtn.Clicked() {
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
						}
						remBtn := m.phoneButtonBase(c.Key("mdel-ch:"+ch.ID)).MinHeight(34).Padding(4, 2).Disabled(b.Saving)
						remBtn.Children(func() { ui.Text(c, tr("Remove")).FontSize(m.Font(15)).TextColor(p.danger) })
						if remBtn.Clicked() {
							b.Saving = true
							m.sendBotRequest(phoneproto.BotRequest{Action: "delete-channel", ID: d.Bot.ID, ChannelID: ch.ID})
						}
					})
				})
			}
		}
		if !b.ChannelEditing {
			m.settingsSeparator(c)
			if m.settingsAction(c.Key("madd-ch"), tr("Add channel")).Disabled(b.Saving).Clicked() {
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
			}
		}
	})

	if b.ChannelEditing {
		formTitle := tr("Add channel")
		if b.ChanID != "" {
			formTitle = tr("Edit channel")
		}
		formFooter := tr("Set Watch chats to only follow specific chats/channels, or Who can ask to allow specific user IDs. Leaving both empty blocks everyone.")
		if b.ChanKind == bot.ChannelKindWebot {
			formFooter = tr("Use /group/<name> or /dm/<name> in the URL, or fill Watch chats, to follow specific chats; others are silently ignored. Groups respond only when @-mentioned.")
		}
		m.settingsGroup(c.Key("mbot-ch-form"), formTitle, formFooter, func() {
			ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
				ui.Text(c, tr("Platform")).FontSize(m.Font(13)).TextColor(p.muted)
				kindIdx := 0
				switch b.ChanKind {
				case bot.ChannelKindSlack:
					kindIdx = 1
				case bot.ChannelKindWebot:
					kindIdx = 2
				}
				if next, changed := m.mobileSegmented(c, "mch-kind", tr("Platform"), kindIdx, b.Saving, "Telegram", "Slack", "WeChat"); changed {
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
				}
			})
			m.settingsSeparator(c)
			enabled := b.ChanEnabled
			if m.settingsSwitchRow(c, "mch-enabled", tr("Enabled"), &enabled, tr("Enabled"), b.Saving) {
				b.ChanEnabled = enabled
			}
			m.settingsSeparator(c)
			ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
				ui.Text(c, tr("Session routing")).FontSize(m.Font(13)).TextColor(p.muted)
				modeIdx := 0
				switch b.ChanSessionMode {
				case bot.SessionModeShared:
					modeIdx = 1
				case bot.SessionModePerChat:
					modeIdx = 2
				}
				if next, changed := m.mobileSegmented(c, "mch-session", tr("Session routing"), modeIdx, b.Saving, tr("Auto"), tr("Shared chat"), tr("Per chat")); changed {
					switch next {
					case 1:
						b.ChanSessionMode = bot.SessionModeShared
					case 2:
						b.ChanSessionMode = bot.SessionModePerChat
					default:
						b.ChanSessionMode = bot.SessionModeAuto
					}
				}
			})
			m.settingsSeparator(c)
			ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
				ui.Text(c, tr("Label")).FontSize(m.Font(13)).TextColor(p.muted)
				m.mobileInput(c, "mch-label", &b.ChanLabel, tr("Label"), tr("Optional display label"), true)
			})
			if b.ChanKind == bot.ChannelKindWebot {
				m.settingsSeparator(c)
				ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
					ui.Text(c, tr("Webot API URL")).FontSize(m.Font(13)).TextColor(p.muted)
					m.mobileInput(c, "mch-base-url", &b.ChanBaseURL, tr("Webot API URL"), bot.DefaultWebotURL, true).Font(widgets.MonoFont).FontSize(m.Font(14))
				})
			}
			m.settingsSeparator(c)
			tokenLabel := tr("Bot token")
			tokenPlaceholder := tr("Telegram token or Slack xoxb- token (leave empty to keep existing).")
			if b.ChanKind == bot.ChannelKindWebot {
				tokenLabel = tr("API key")
				tokenPlaceholder = tr("Webot WX_WECHAT_API_KEY (leave empty to keep existing).")
			}
			ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
				ui.Text(c, tokenLabel).FontSize(m.Font(13)).TextColor(p.muted)
				m.mobileInput(c, "mch-bot-token", &b.ChanBotToken, tokenLabel, tokenPlaceholder, true).Password()
			})
			if b.ChanKind == bot.ChannelKindSlack {
				m.settingsSeparator(c)
				ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
					ui.Text(c, tr("Slack app-level token")).FontSize(m.Font(13)).TextColor(p.muted)
					m.mobileInput(c, "mch-app-token", &b.ChanAppToken, tr("Slack app-level token"), "xapp-…", true).Password()
				})
			}
			m.settingsSeparator(c)
			chatsPlaceholder := "-1001234567890"
			usersPlaceholder := "123456789"
			if b.ChanKind == bot.ChannelKindWebot {
				chatsPlaceholder = tr("e.g. Ops Group, 12345@chatroom, WeChat ID, nickname, wxid_...")
				usersPlaceholder = tr("WeChat ID, nickname, or wxid_...")
			}
			ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
				ui.Text(c, tr("Watch chats")).FontSize(m.Font(13)).TextColor(p.muted)
				m.mobileInput(c, "mch-chats", &b.ChanChats, tr("Watch chats"), chatsPlaceholder, true)
			})
			m.settingsSeparator(c)
			ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
				ui.Text(c, tr("Who can ask")).FontSize(m.Font(13)).TextColor(p.muted)
				m.mobileInput(c, "mch-users", &b.ChanUsers, tr("Who can ask"), usersPlaceholder, true)
			})
		})
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			if m.primaryActionButton(c, "mch-save", tr("Save channel"), b.Saving).Clicked() {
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
			}
			if m.secondaryActionButton(c, "mch-cancel", tr("Cancel"), b.Saving).Clicked() {
				b.ChannelEditing = false
			}
		})
	}
}
