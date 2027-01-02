package mobile

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentpolicy "miya/internal/agent/policy"
	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/interaction"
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
	Feed          widgets.WorkFeed
	Track         widgets.TrackDraft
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

	Group         widgets.GroupDraft
	NewName       string
	NewAvatar     string
	NewPurpose    string
	NewAgent      string
	NewProfileID  string
	NewPolicy     string
	templatesOpen bool

	Detail           *bot.Detail
	EditName         string
	EditAgent        string
	EditPolicy       string
	EditLookOn       bool
	EditLookSchedule string
	EditLookFocus    string
	SoulText         string
	MemoryText       string
	NewRuleText      string

	// Channel editor fields
	bot.ChannelForm
}

func (m *App) sendBotRequest(req phoneproto.BotRequest) bool {
	if !m.Connected || m.Conn == nil || !m.State.BotsSupported {
		m.Bots.Loading = false
		m.Bots.Saving = false
		m.Bots.PendingID = ""
		return false
	}
	raw, err := json.Marshal(req)
	if err != nil {
		m.Bots.Loading = false
		m.Bots.Saving = false
		m.Bots.PendingID = ""
		return false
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
	return true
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

func (m *App) chatBot(path string) bot.View {
	// A delegated run may execute inside the group directory. It keeps
	// the normal project UI and must never speak as the group itself.
	if m.Open != 0 && m.Viewer.Current().IsDelegatedRun() {
		return bot.View{}
	}
	if path != "" {
		for _, b := range m.State.Bots {
			if b.HomePath == path {
				return b
			}
		}
	}
	return bot.View{}
}

// The /thread page stays mounted when switching between a project and
// a bot using the same model. Keep this distinction in the editor's key.
type botComposer struct {
	id             string
	group, mention bool
}

func (m *App) botComposer() botComposer {
	b := m.chatBot(m.ComposerProject())
	cap := m.State.Collaboration
	return botComposer{
		id:      b.ID,
		group:   len(b.Members) > 0,
		mention: b.ID != "" && !b.Paused && cap != nil && cap.Version >= 1 && cap.BotGroups,
	}
}

func (m *App) openBotChat(v bot.View, fresh bool) {
	m.Menu = false
	if fresh {
		m.sendBotRequest(phoneproto.BotRequest{Action: "new-chat", ID: v.ID})
	} else if v.HomeServerID != "" {
		for _, t := range m.State.BotThreads[v.HomePath] {
			if t.ServerID == v.HomeServerID && (v.HomeAgent == "" || model.ThreadAgent(t) == v.HomeAgent) && (v.ProfileID == "" || model.ThreadProfileID(t) == v.ProfileID) {
				m.OpenThread(t)
				return
			}
		}
	}
	ag := v.Agent
	if ag == "" {
		ag = m.composerAgent()
	}
	// Bot homes are intentionally absent from the project picker. Pin
	// the new thread to its bot rather than falling back to the active repo.
	m.StartConversation(v.HomePath, ag)
	m.Title, m.NewProject, m.NewProfileID = v.Name, v.HomePath, v.ProfileID
	m.OpenDrawerPage("/thread")
}

func (m *App) openNewBotMobile() {
	b := &m.Bots
	b.Mode = "create"
	b.Group = widgets.GroupDraft{}
	b.NewName = ""
	b.NewAvatar = ""
	b.NewPurpose = ""
	b.templatesOpen = false
	b.NewAgent = m.composerAgent()
	b.NewProfileID = ""
	if len(m.State.Profiles) > 0 && b.NewAgent != "" {
		b.NewProfileID = m.composerProfileID(b.NewAgent)
	}
	b.NewPolicy = "on-request"
	b.Err = ""
	b.StatusNote = ""
	m.OpenDrawerPage("/bots")
}

// drawerBots lists configured bots directly in the mobile drawer (mirroring
// the desktop sidebar): tapping a bot opens its chat directly, and bot
// settings are available from the chat navigation bar's top-right gear button.
func (m *App) drawerBots() {

	p := m.Pal
	ui.Column().Style(style.Width(style.Fill), style.Margin(0, 0, 4, 0)).Style(widgets.Follow).Children(func() {
		ui.Row().Key("bots-heading").Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(0, 0, 0, 10), style.Margin(0, 0, 0, 0)).Children(func() {
			ui.Text(tr("Bots")).Style(style.FontSize(m.Font(13)), style.FontWeight(500), style.TextColor(p.muted), style.Grow(1))
			for _, entry := range []struct{ mode, icon, label string }{
				{"messages", "message-circle", tr("Messages")},
				{"items", "list-check", tr("Work items")},
			} {
				btn := m.phoneButtonBase().Key("inbox-"+entry.mode).Label(entry.label).Style(style.Width(44), style.Height(44), style.Padding(0), style.Radius(mobileRadiusControl), style.Align(style.Center), style.Justify(style.Center)).Style(widgets.HoverColors)
				btn.Style(style.Pressed(style.Background(p.surface)))
				btn.Children(func() {
					widgets.Icon(entry.icon, 18, p.muted)
				}).OnClick(func() {
					m.Bots.Mode = entry.mode
					m.Bots.Err, m.Bots.StatusNote = "", ""
					m.Bots.Feed.Reset()
					m.OpenDrawerPage("/bots")
				})
			}
			addBtn := m.phoneButtonBase().Style(style.Width(44), style.Height(44), style.Padding(0), style.Radius(mobileRadiusControl), style.Align(style.Center), style.Justify(style.Center)).Label(tr("New bot")).Style(widgets.HoverColors)
			addBtn.Style(style.Pressed(style.Background(p.surface)))
			addBtn.Children(func() {
				widgets.Icon("plus", 18, p.muted)
			})
			addBtn.OnClick(func() {
				defer m.Refresh()
				m.openNewBotMobile()
			})
		})
		for _, v := range m.State.Bots {
			active := m.Selected == v.HomePath
			ui.Row().Key("drawer-bot:"+v.ID).Style(style.Width(style.Fill), style.Align(style.Center)).Style(widgets.RowMotion).Children(func() {
				row := m.phoneButtonBase().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(44), style.Padding(0, 10), style.Gap(10), style.Radius(10)).Label(v.Name).Style(widgets.HoverColors)
				row.Style(style.Pressed(style.Background(p.line)))
				if active {
					row.Style(style.Background(p.surface))
				}
				row.Children(func() {
					if v.Paused {
						widgets.Icon("player-pause", 19, p.muted)
					} else {
						widgets.BotAvatarView(v, 28)
					}
					nameEl := ui.Text(v.Name).Style(style.FontSize(m.Font(15)), style.FontWeight(500), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					if v.Paused {
						nameEl.Style(style.TextColor(p.muted))
					}
					var waiting, running, unread, ready bool
					for _, thread := range m.State.BotThreads[v.HomePath] {
						waiting = waiting || m.waitingForReply(thread)
						running = running || thread.Busy && !thread.Loading
						unread = unread || !thread.Busy && !thread.Loading && m.completionUnread(thread)
						ready = ready || m.State.Collaboration.ResultReady(m.State.ReferenceSource, thread)
					}
					if ready && !waiting && !running {
						ui.Text(tr("Result ready")).Style(style.FontSize(m.Font(12)), style.TextColor(p.muted), style.NoShrink(true), style.SingleLine(true))
					}
					if waiting || running || unread {
						ui.Row().Key("status").Style(style.Width(16), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
							switch {
							case waiting:
								widgets.SidebarWaitingDot(m.Dark, v.Name)
							case running:
								widgets.RunningDot(15, m.Pal.link).Key("running").Label(tr("Working…"))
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
			})
		}
	})
}

func (m *App) openBotDetailMobile(id string) {
	if m.Bots.SelectedID != id {
		m.Bots.Tab = mobileBotTabGeneral
		m.Bots.ChannelEditing = false
		m.Bots.Detail = nil
	}
	m.Bots.Mode = "detail"
	m.Bots.SelectedID = id
	m.Bots.ConfirmDelete = ""
	m.Bots.Err = ""
	m.Bots.StatusNote = ""
	m.Bots.Loading = true
	m.sendBotRequest(phoneproto.BotRequest{Action: "detail", ID: id})
}

func (m *App) mobileBotPill(label string, fg, bg style.Color) {
	ui.Row().Style(style.Height(22), style.Padding(0, 9, 0, 9), style.Radius(11), style.Align(style.Center), style.NoShrink(true), style.Background(bg)).Children(func() {
		ui.Text(label).Style(style.FontSize(min(m.Font(12), 14)), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true))
	})
}

func (m *App) mobileBotBanner(key, icon, text string, fg, bg style.Color) {
	ui.Row().Key(key).Style(style.Width(style.Fill), style.Padding(11, 14), style.Gap(8), style.Align(style.Center), style.Radius(mobileRadiusGroup), style.Background(bg)).Style(widgets.Reveal).Children(func() {
		widgets.Icon(icon, 16, fg)
		ui.Text(text).Style(style.FontSize(m.Font(14)), style.TextColor(fg), style.Grow(1), style.MinWidth(0))
	})
}

func (m *App) botsPage() {
	b := &m.Bots
	ui.Dynamic(func() {
		m.revision().Get()
		m.botsHeader()
	})
	// A different bot, tab or screen starts at the top. Updates within
	// that screen replace just the rows inside its scroll container.
	type screen struct {
		mode, id string
		tab      int
	}
	ui.DynamicOn(func() screen {
		m.revision().Get()
		return screen{b.Mode, b.SelectedID, b.Tab}
	}, func(screen) {
		m.settingsBody(func() {
			ui.Dynamic(func() {
				m.revision().Get()
				m.botsContent()
			})
		})
	})
}

func (m *App) botsHeader() {
	if m.Router().Path() == "/bots" && m.Open != 0 && !m.Router().Transitioning() {
		m.leave()
	}
	b := &m.Bots
	if (b.Loading || b.Saving) && !b.RequestedAt.IsZero() && time.Since(b.RequestedAt) > 15*time.Second {
		b.Loading = false
		b.Saving = false
		b.PendingID = ""
		b.Err = tr("Request timed out. Try again.")
	}
	title := tr("Bots")
	subtitle := ""
	var detailBot bot.View
	if b.Mode == "create" {
		title = tr("New bot")
	} else if b.Mode == "detail" {
		if b.Detail != nil {
			detailBot = b.Detail.Bot
		} else if b.SelectedID != "" {
			for _, v := range m.State.Bots {
				if v.ID == b.SelectedID {
					detailBot = v
					break
				}
			}
		}
		if detailBot.ID != "" {
			title = detailBot.Name
			if detailBot.Agent != "" {
				subtitle = model.AgentName(detailBot.Agent)
			}
			if detailBot.Paused {
				if subtitle != "" {
					subtitle += " · " + tr("Paused")
				} else {
					subtitle = tr("Paused")
				}
			}
		}
	}
	trailingCount := 1
	if b.Mode == "items" {
		trailingCount = 2
	}
	m.navBar(navBarOptions{
		Path:          "/bots",
		Title:         title,
		Subtitle:      subtitle,
		TrailingCount: trailingCount,
		Trailing: func() {
			if b.Mode == "detail" && detailBot.ID != "" {
				m.navAction("bot-open-chat", tr("Open chat"), "message-circle").OnClick(func() {
					defer m.Refresh()
					m.openBotChat(detailBot, false)
				})
			} else if b.Mode == "create" {
				m.navAction("bot-cancel", tr("Cancel"), "x").OnClick(func() {
					defer m.Refresh()
					b.Mode = ""
					b.Err = ""
					b.StatusNote = ""
					m.Home()
				})
			} else {
				if b.Mode == "items" {
					m.navAction("refresh-work", tr("Refresh"), "refresh").Disabled(!m.Connected || b.Feed.Loading()).OnClick(func() {
						defer m.Refresh()
						b.Feed.Reload()
					})
				}
				m.navAction("new-bot", tr("New bot"), "plus").Disabled(!m.Connected || !m.State.BotsSupported).OnClick(func() {
					defer m.Refresh()
					m.openNewBotMobile()
				})
			}
		},
	})
}

func (m *App) botsContent() {
	b, p := &m.Bots, m.Pal
	if !m.Connected {
		m.settingsGroup("", "", func() {
			ui.Text(tr("Connect to your desktop to manage bots.")).Style(style.Padding(16), style.FontSize(m.Font(15)), style.TextColor(p.muted))
		})
		return
	}
	if !m.State.BotsSupported {
		m.settingsGroup("", "", func() {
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
	case "messages", "items":
		m.botInbox()
	case "create":
		m.mobileBotCreateView()
	case "detail":
		m.mobileBotDetailView()
	default:
		m.mobileBotsListView()
	}
}

func (m *App) mobileBotsListView() {
	p := m.Pal
	if len(m.State.Bots) == 0 {
		m.settingsGroup("", "", func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(20, 16), style.Gap(6)).Children(func() {
				ui.Text(tr("No bots yet")).Style(style.FontSize(m.Font(16)), style.FontWeight(600))
				ui.Text(tr("Create a bot to keep persistent instructions and memory in Markdown and delegate tasks across all registered projects.")).Style(style.FontSize(m.Font(14)), style.TextColor(p.muted), style.LineHeight(1.45))
			})
		})
		return
	}
	m.settingsGroup(tr("Bots"), "", func() {
		for i, v := range m.State.Bots {
			if i > 0 {
				m.settingsSeparator()
			}
			row := m.settingsButton(v.Name).Style(style.Gap(12))
			row.Children(func() {
				if v.Paused {
					widgets.Icon("player-pause", 22, p.muted)
				} else {
					widgets.BotAvatarView(v, 30)
				}
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
						ui.Text(v.Name).Style(style.FontSize(m.Font(16)), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
						if v.Paused {
							m.mobileBotPill(tr("Paused"), p.warn, p.warn.Alpha(0.14))
						}
					})
					if v.Purpose != "" {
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

// Presets are optional. Keep the name and mission in reach even on a
// narrow phone with large text, and show full descriptions on request.
func (m *App) mobileBotTemplates(name, purpose *ui.Signal[string]) {
	b := &m.Bots
	open := widgets.ValueSignal(&b.templatesOpen)
	m.settingsGroup("", tr("Optional presets to prefill name and mission."), func() {
		toggle := m.settingsButton(tr("Starter templates")).Key("templates").Role(ui.RoleDisclosure).Expanded(open.Get).Disabled(b.Saving)
		toggle.Children(func() {
			widgets.Icon("stack-2", 20, m.Pal.muted)
			ui.Text(tr("Starter templates")).Style(style.FontSize(m.Font(17)), style.Grow(1), style.MinWidth(0))
			widgets.Turn(widgets.Icon("chevron-right", 14, m.Pal.muted), open, 90)
		}).OnClick(func() { open.Set(!open.Peek()) })
		ui.Show(open.Get, func() {
			ui.Column().Key("template-list").Style(style.Width(style.Fill), widgets.Disclosure).Children(func() {
				for i, tpl := range widgets.BotRoleTemplates() {
					if i == 0 {
						m.settingsSeparator()
					} else {
						m.insetSeparatorAt(16 + 28 + 12)
					}
					active := func() bool {
						return strings.TrimSpace(name.Get()) == tpl.Name && strings.TrimSpace(purpose.Get()) == tpl.Purpose
					}
					row := m.settingsButton(tpl.Name).Key(tpl.ID).Description(tpl.Purpose).Checked(active).Style(style.Gap(12)).Disabled(b.Saving)
					row.Children(func() {
						widgets.BotAvatarBySpec(tpl.Avatar, tpl.Name, tpl.Name, false, false, 28, m.Pal.surface, m.Pal.ink)
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text(tpl.Name).Style(style.FontSize(m.Font(16)), style.FontWeight(500), style.TextColor(m.Pal.ink))
							ui.Text(tpl.Purpose).Style(style.FontSize(m.Font(13)), style.TextColor(m.Pal.muted), widgets.ProseBody(1.35))
						})
						ui.Show(active, func() { widgets.Icon("check", 18, m.Pal.link) })
					}).OnClick(func() {
						// Refresh recreates the field bindings. Set their source
						// together before replacing the current controls.
						b.NewName, b.NewPurpose, b.NewAvatar = tpl.Name, tpl.Purpose, tpl.Avatar
						b.templatesOpen = false
						m.Refresh()
					})
				}
			})
		})
	})
}

func (m *App) mobileBotCreateView() {
	b := &m.Bots
	if m.State.Collaboration != nil && m.State.Collaboration.BotGroups {
		b.Group.Draw(m.State.Bots, &b.NewName, b.Saving, m.Font(15), m.Refresh)
	}
	name, purpose := widgets.ValueSignal(&b.NewName), widgets.ValueSignal(&b.NewPurpose)
	if b.Group.Mode == "" {
		m.mobileBotTemplates(name, purpose)
	}
	nameHint := tr("For example, Scout")
	purposeHint := tr("Optional: what this bot is for and how it should work")
	if m.textScale > 1.3 {
		// The visible labels stay above the inputs. Keep examples from
		// overflowing a single line at accessibility sizes.
		nameHint, purposeHint = "", tr("Optional")
	}
	m.settingsGroup(tr("Identity"), tr("Written to SOUL.md as the bot's starting mission."), func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
			ui.Text(tr("Name")).Style(style.FontSize(m.Font(13)), style.TextColor(m.Pal.muted))
			m.mobileInputSignal("mbot-name", name, tr("Name"), nameHint, true)
		})
		m.settingsSeparator()
		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
			ui.Text(tr("Purpose")).Style(style.FontSize(m.Font(13)), style.TextColor(m.Pal.muted))
			m.mobileTextAreaSignal("mbot-purpose", purpose, tr("Purpose"), purposeHint, 3, 6, true)
		})
		m.settingsSeparator()
		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
			ui.Text(tr("Avatar")).Style(style.FontSize(m.Font(13)), style.TextColor(m.Pal.muted))
			widgets.BotAvatarPicker(b.NewAvatar, b.NewName, b.NewName, b.Group.Mode != "", false, b.Saving, true, func(av string) {
				b.NewAvatar = av
				m.Refresh()
			})
		})
	})

	m.mobileBotAgentGroup(b.NewAgent, b.Saving, func(id string) {
		b.NewAgent = id
		b.NewProfileID = ""
	})
	m.mobileBotProfileGroup(b.NewAgent, b.NewProfileID, b.Saving, func(pid string) {
		b.NewProfileID = pid
	})

	m.mobileBotPermissionGroup(agentpolicy.Normalize(b.NewPolicy), b.Saving, func(pol string) {
		b.NewPolicy = pol
	})

	ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
		m.primaryActionButton("mbot-create", b.Group.SubmitLabel(), func() bool {
			return b.Saving || b.NewAgent == "" || b.Group.MissingMembers() || strings.TrimSpace(name.Get()) == ""
		}).OnClick(func() {
			defer m.Refresh()
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{
				Action: "create",
				Create: &bot.CreateInput{
					Name:    b.NewName,
					Avatar:  b.NewAvatar,
					Purpose: b.NewPurpose,
					Members: b.Group.Members, Starters: b.Group.Starters(b.NewName),
					Agent:     b.NewAgent,
					ProfileID: b.NewProfileID,
					Policy:    agentpolicy.Normalize(b.NewPolicy),
				},
			})
		})
		m.secondaryActionButton("mbot-cancel", tr("Cancel"), b.Saving).OnClick(func() {
			defer m.Refresh()
			b.Mode = ""
			m.Home()
		})
	})
}

func (m *App) mobileBotAgentGroup(selected string, disabled bool, pick func(string)) {
	agents := m.availableAgentIDs()
	m.settingsGroup(tr("Default agent"), "", func() {
		ui.Column().Style(style.Width(style.Fill)).Role(ui.RoleRadioGroup).Label(tr("Default agent")).Children(func() {
			for i, id := range agents {
				if i > 0 {
					m.settingsSeparator()
				}
				row := m.settingsButton(model.AgentName(id)).Style(style.Gap(12)).Role(ui.RoleRadio).Checked(selected == id).Disabled(disabled)
				row.Children(func() {
					widgets.AgentIcon(id, 20)
					ui.Text(model.AgentName(id)).Style(style.FontSize(m.Font(16)), style.Grow(1), style.MinWidth(0))
					if selected == id {
						widgets.Icon("check", 18, m.Pal.link)
					}
				})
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

func (m *App) mobileBotProfileGroup(agentID, selectedProfileID string, disabled bool, pick func(string)) {
	if agentID == "" || len(m.State.Profiles) == 0 {
		return
	}
	usable := m.usableProfiles(agentID)
	cur := strings.TrimSpace(selectedProfileID)
	if len(usable) <= 1 && (cur == "" || cur == profile.LegacyID(agentID)) {
		return
	}
	effective := cur
	if effective == "" {
		effective = m.defaultProfileID(agentID)
	}
	m.settingsGroup(tr("Profile"), tr("Pins this bot to a specific profile so changing default profiles does not switch its account or provider."), func() {
		ui.Column().Style(style.Width(style.Fill)).Role(ui.RoleRadioGroup).Label(tr("Profile")).Children(func() {
			for i, v := range usable {
				if i > 0 {
					m.settingsSeparator()
				}
				label := textutil.FirstNonEmpty(v.Name, v.ID)
				row := m.settingsButton(label).Style(style.Gap(12)).Role(ui.RoleRadio).Checked(effective == v.ID).Disabled(disabled)
				row.Children(func() {
					ui.Text(label).Style(style.FontSize(m.Font(16)), style.Grow(1), style.MinWidth(0))
					if effective == v.ID {
						widgets.Icon("check", 18, m.Pal.link)
					}
				})
				row.OnClick(func() {
					defer m.Refresh()
					if effective != v.ID {
						pick(v.ID)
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
			for i, ch := range choices {
				if i > 0 {
					m.settingsSeparator()
				}
				row := m.settingsButton(ch.title).Style(style.Gap(12)).Role(ui.RoleRadio).Checked(selected == ch.value).Disabled(disabled)
				iconColor, titleColor := p.muted, p.ink
				if ch.warn {
					iconColor, titleColor = p.warn, p.warn
				}
				row.Children(func() {
					widgets.Icon(ch.icon, 20, iconColor)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(ch.title).Style(style.FontSize(m.Font(16)), style.TextColor(titleColor))
						ui.Text(ch.detail).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.LineHeight(1.35))
					})
					if selected == ch.value {
						widgets.Icon("check", 18, p.link)
					}
				})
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
	if b.SelectedID != "" && !b.Loading && b.Err == "" && (b.Detail == nil || b.Detail.Bot.ID != b.SelectedID) && m.Connected && m.Conn != nil && m.State.BotsSupported {
		m.openBotDetailMobile(b.SelectedID)
	}
	if b.Loading && b.Detail == nil {
		widgets.TimedView(nil, func(after func(time.Duration)) {
			if !b.RequestedAt.IsZero() {
				if rem := 15*time.Second - time.Since(b.RequestedAt); rem > 0 {
					after(rem)
				} else {
					b.Loading = false
					b.Saving = false
					b.PendingID = ""
					b.Err = tr("Request timed out. Try again.")
					m.Refresh()
					return
				}
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Padding(16, 4), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
				ui.Spinner()
				ui.Text(tr("Loading…")).Style(style.FontSize(m.Font(15)), style.TextColor(p.muted))
			})
		})
		return
	}
	if b.Detail == nil {
		if b.SelectedID != "" && m.Connected && m.State.BotsSupported {
			m.secondaryActionButton("mbot-retry", tr("Retry"), false).OnClick(func() {
				defer m.Refresh()
				m.openBotDetailMobile(b.SelectedID)
			})
		}
		return
	}
	d := b.Detail

	m.mobileSegmented("mbot-tabs", tr("Bot settings"), b.Tab, false,
		func(next int) {
			b.Tab = next
			b.Err = ""
			b.StatusNote = ""
		}, tr("General"), tr("Memory"), tr("Routines"), tr("Channels"))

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

	if len(d.Bot.Members) > 0 {
		widgets.GroupMembers(m.State.Bots, d.Bot.Members, b.Saving, m.Font(15), func(next []string) {
			if len(next) == 0 {
				b.Err = tr("Keep at least one group member.")
				m.Refresh()
				return
			}
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{Action: "update", Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Members: &next}})
			m.Refresh()
		})
	}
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
	m.settingsGroup(tr("Profile & runtime"), tr("Temporarily stops new turns, Look around checks, and external channels for this bot."), func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
			ui.Text(tr("Name")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
			m.mobileInput("medit-name", &b.EditName, tr("Name"), tr("Name"), true)
		})
		if nameDirty {
			m.settingsSeparator()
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
			ui.Text(tr("Home folder")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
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
		m.settingsSeparator()
		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
			ui.Text(tr("Avatar")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
			widgets.BotAvatarPicker(d.Bot.Avatar, d.Bot.Name, d.Bot.Name, len(d.Bot.Members) > 0, d.Bot.Builtin, b.Saving, true, func(av string) {
				if b.Saving || d.Bot.Avatar == av {
					return
				}
				val := av
				b.Saving = true
				m.sendBotRequest(phoneproto.BotRequest{
					Action: "update",
					Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Avatar: &val},
				})
				m.Refresh()
			})
		})
	})

	m.mobileBotAgentGroup(d.Bot.Agent, b.Saving, func(id string) {
		b.Saving = true
		b.EditAgent = id
		defPID := m.defaultProfileID(id)
		m.sendBotRequest(phoneproto.BotRequest{
			Action: "update",
			Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Agent: &id, ProfileID: &defPID},
		})
	})
	m.mobileBotProfileGroup(d.Bot.Agent, d.Bot.ProfileID, b.Saving, func(pid string) {
		b.Saving = true
		m.sendBotRequest(phoneproto.BotRequest{
			Action: "update",
			Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, ProfileID: &pid},
		})
	})
	m.mobileBotModelGroup(d)

	m.mobileBotPermissionGroup(agentpolicy.Normalize(d.Bot.Policy), b.Saving, func(pol string) {
		b.Saving = true
		b.EditPolicy = pol
		m.sendBotRequest(phoneproto.BotRequest{
			Action: "update",
			Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Policy: &pol},
		})
	})

	// Danger zone
	m.settingsGroup(tr("Danger zone"), tr("Resetting clears chat context while keeping SOUL.md and MEMORY.md. Deleting permanently removes this bot and its files."), func() {
		resetRow := m.settingsButton(tr("Reset conversation")).Disabled(b.Saving)
		resetRow.Children(func() {
			ui.Text(tr("Reset conversation")).Style(style.FontSize(m.Font(17)), style.TextColor(p.warn))
		})
		resetRow.OnClick(func() {
			defer m.Refresh()
			m.openBotChat(d.Bot, true)
		})
		m.settingsSeparator()
		if b.ConfirmDelete == d.Bot.ID {
			ui.Text(tr("Delete this bot and its home folder?")).Style(style.Padding(14, 16), style.FontSize(m.Font(14)), style.TextColor(p.danger))
			m.settingsSeparator()
			confirm := m.settingsButton(tr("Confirm delete")).Disabled(b.Saving)
			confirm.Children(func() {
				ui.Text(tr("Confirm delete")).Style(style.FontSize(m.Font(17)), style.FontWeight(600), style.TextColor(p.danger))
			})
			confirm.OnClick(func() {
				defer m.Refresh()
				b.Saving = true
				m.sendBotRequest(phoneproto.BotRequest{Action: "delete", ID: d.Bot.ID, RemoveFiles: true})
			})
			m.settingsSeparator()
			m.settingsAction(tr("Cancel")).Disabled(b.Saving).OnClick(func() {
				defer m.Refresh()
				b.ConfirmDelete = ""
			})
		} else {
			del := m.settingsButton(tr("Delete bot")).Disabled(b.Saving)
			del.Children(func() {
				ui.Text(tr("Delete bot")).Style(style.FontSize(m.Font(17)), style.TextColor(p.danger))
			})
			del.OnClick(func() {
				defer m.Refresh()
				b.ConfirmDelete = d.Bot.ID
			})
		}
	})
}

func (m *App) mobileBotModelGroup(d *bot.Detail) {
	b := &m.Bots
	var models []string
	var efforts []string
	for _, ag := range m.State.Agents {
		if ag.Agent != d.Bot.Agent {
			continue
		}
		for _, opt := range ag.Models {
			if strings.TrimSpace(opt.Value) != "" && !slices.Contains(models, opt.Value) {
				models = append(models, opt.Value)
			}
			for _, ef := range opt.Efforts {
				if strings.TrimSpace(ef) != "" && !slices.Contains(efforts, ef) {
					efforts = append(efforts, ef)
				}
			}
		}
	}
	if len(models) == 0 && len(efforts) == 0 && d.Bot.Model == "" && d.Bot.Effort == "" {
		return
	}
	if len(models) > 0 || d.Bot.Model != "" {
		choices := append([]string{""}, models...)
		if d.Bot.Model != "" && !slices.Contains(choices, d.Bot.Model) {
			choices = append(choices, d.Bot.Model)
		}
		m.settingsGroup(tr("Model"), tr("Optional model override for this bot (for example, a faster model for routing and chat)."), func() {
			ui.Column().Style(style.Width(style.Fill)).Role(ui.RoleRadioGroup).Label(tr("Model")).Children(func() {
				for i, id := range choices {
					id := id
					if i > 0 {
						m.settingsSeparator()
					}
					label := tr("Default")
					if id != "" {
						label = id
					}
					row := m.settingsButton(label).Style(style.Gap(12)).Role(ui.RoleRadio).Checked(d.Bot.Model == id).Disabled(b.Saving)
					row.Children(func() {
						ui.Text(label).Style(style.FontSize(m.Font(15)), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						if d.Bot.Model == id {
							widgets.Icon("check", 18, m.Pal.link)
						}
					})
					row.OnClick(func() {
						defer m.Refresh()
						if d.Bot.Model != id {
							val := id
							b.Saving = true
							m.sendBotRequest(phoneproto.BotRequest{
								Action: "update",
								Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Model: &val},
							})
						}
					})
				}
			})
		})
	}
	if len(efforts) > 0 || d.Bot.Effort != "" {
		choices := append([]string{""}, efforts...)
		if d.Bot.Effort != "" && !slices.Contains(choices, d.Bot.Effort) {
			choices = append(choices, d.Bot.Effort)
		}
		m.settingsGroup(tr("Thinking"), tr("Controls reasoning depth for this bot's own chat turns."), func() {
			ui.Column().Style(style.Width(style.Fill)).Role(ui.RoleRadioGroup).Label(tr("Thinking")).Children(func() {
				for i, ef := range choices {
					ef := ef
					if i > 0 {
						m.settingsSeparator()
					}
					label := tr("Default")
					if ef != "" {
						label = tr(ef)
					}
					row := m.settingsButton(label).Style(style.Gap(12)).Role(ui.RoleRadio).Checked(d.Bot.Effort == ef).Disabled(b.Saving)
					row.Children(func() {
						ui.Text(label).Style(style.FontSize(m.Font(15)), style.Grow(1), style.MinWidth(0))
						if d.Bot.Effort == ef {
							widgets.Icon("check", 18, m.Pal.link)
						}
					})
					row.OnClick(func() {
						defer m.Refresh()
						if d.Bot.Effort != ef {
							val := ef
							b.Saving = true
							m.sendBotRequest(phoneproto.BotRequest{
								Action: "update",
								Update: &bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Effort: &val},
							})
						}
					})
				}
			})
		})
	}
}

func (m *App) mobileBotAttentionGroup(d *bot.Detail) {
	p := m.Pal
	m.settingsGroup(tr("Needs you"), "", func() {
		for i, att := range d.Attention {
			if i > 0 {
				m.settingsSeparator()
			}
			row := m.settingsButton(att.Title).Style(style.Gap(12))
			row.Children(func() {
				widgets.Icon("alert-circle", 18, p.warn)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(att.Title).Style(style.FontSize(m.Font(15)), style.FontWeight(500))
					if att.Detail != "" {
						ui.Text(att.Detail).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.MaxLines(2))
					}
				})
				if att.ThreadID != 0 || att.Automation != "" {
					widgets.Icon("chevron-right", 14, p.muted)
				}
			})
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

	m.settingsGroup("SOUL.md", tr("Loaded at the start of every chat and whenever it changes on disk."), func() {
		ui.Box().Style(style.Width(style.Fill), style.Padding(14, 16)).Children(func() {
			m.mobileTextArea("msoul", &b.SoulText, "SOUL.md", "", 6, 14, true).Style(style.Font(widgets.MonoFont), style.FontSize(m.Font(13)))
		})
		m.settingsSeparator()
		m.settingsAction(tr("Save")).Disabled(b.Saving).OnClick(func() {
			defer m.Refresh()
			b.Saving = true
			s := b.SoulText
			m.sendBotRequest(phoneproto.BotRequest{Action: "save-files", Files: &bot.FilesUpdate{ID: d.Bot.ID, Soul: &s}})
		})
	})

	m.settingsGroup(tr("Standing rules"), tr("Ongoing preferences saved in RULES.md. The bot can also add or remove rules during chat."), func() {
		for i, r := range d.Rules {
			i, r := i, r
			if i > 0 {
				m.settingsSeparator()
			}
			ui.Row().Key(fmt.Sprintf("mrule:%d:%s", i, r)).Style(style.Width(style.Fill), style.MinHeight(52), style.Padding(8, 12, 8, 16), style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Text(fmt.Sprintf("%d.", i+1)).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.FontFeatures("tnum"), style.NoShrink(true))
				ui.Text(r).Style(style.FontSize(m.Font(15)), style.TextColor(p.ink), style.Grow(1), style.MinWidth(0))
				del := m.phoneButtonBase().Key(fmt.Sprintf("mdel-rule:%d", i)).Label(tr("Remove")).Disabled(b.Saving).Style(style.Width(44), style.Height(44), style.Align(style.Center), style.Justify(style.Center))
				del.Children(func() { widgets.Icon("x", 16, p.muted) })
				del.OnClick(func() {
					defer m.Refresh()
					b.Saving = true
					next := make([]string, 0, len(d.Rules)-1)
					next = append(next, d.Rules[:i]...)
					next = append(next, d.Rules[i+1:]...)
					m.sendBotRequest(phoneproto.BotRequest{Action: "save-files", Files: &bot.FilesUpdate{ID: d.Bot.ID, Rules: &next}})
				})
			})
		}
		if len(d.Rules) > 0 {
			m.settingsSeparator()
		}
		newRule := widgets.ValueSignal(&b.NewRuleText)
		ui.Column().Style(style.Width(style.Fill), style.Padding(12, 16), style.Gap(8)).Children(func() {
			m.mobileInputSignal("mnew-rule", newRule, tr("Standing rules"), tr("Add a standing preference (e.g. Always lead with conclusions)…"), true)
		})
		m.settingsSeparator()
		m.settingsAction(tr("Add")).Disabled(func() bool { return b.Saving || strings.TrimSpace(newRule.Get()) == "" }).OnClick(func() {
			defer m.Refresh()
			text := strings.TrimSpace(b.NewRuleText)
			if text == "" {
				return
			}
			b.NewRuleText = ""
			b.Saving = true
			next := append(slices.Clone(d.Rules), text)
			m.sendBotRequest(phoneproto.BotRequest{Action: "save-files", Files: &bot.FilesUpdate{ID: d.Bot.ID, Rules: &next}})
		})
	})

	tidyFooter := tr("Durable dated facts maintained across chats. Never store API keys or passwords here.")
	if d.MemoryTidy.LastSummary != "" {
		tidyFooter = d.MemoryTidy.LastSummary + "\n" + tidyFooter
	}
	m.settingsGroup("MEMORY.md", tidyFooter, func() {
		ui.Box().Style(style.Width(style.Fill), style.Padding(14, 16)).Children(func() {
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
		m.settingsAction(tr("Save")).Disabled(b.Saving).OnClick(func() {
			defer m.Refresh()
			b.Saving = true
			mem := b.MemoryText
			m.sendBotRequest(phoneproto.BotRequest{Action: "save-files", Files: &bot.FilesUpdate{ID: d.Bot.ID, Memory: &mem}})
		})
		m.settingsSeparator()
		m.settingsAction(tr("Tidy now")).Disabled(b.Saving).OnClick(func() {
			defer m.Refresh()
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{Action: "tidy-memory", ID: d.Bot.ID})
		})
		if d.Bot.CanUndoMem {
			m.settingsSeparator()
			m.settingsAction(tr("Undo")).Disabled(b.Saving).OnClick(func() {
				defer m.Refresh()
				b.Saving = true
				m.sendBotRequest(phoneproto.BotRequest{Action: "undo-memory", ID: d.Bot.ID})
			})
		}
	})

	if len(d.MemoryTopics) > 0 || len(d.Skills) > 0 {
		m.settingsGroup(tr("Topic files"), "", func() {
			if len(d.MemoryTopics) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Padding(12, 16), style.Gap(6)).Children(func() {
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

	m.settingsGroup(tr("Look around & automations"), tr("Scheduled read-only scan across registered projects; never edits files or sends external messages."), func() {
		lookOn := b.EditLookOn
		m.settingsSwitchRow("mlook-toggle", tr("Scheduled Look around"), &lookOn, tr("Scheduled Look around"), b.Saving, func() {
			b.EditLookOn = lookOn
		})
		m.settingsSeparator()
		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
			ui.Text(tr("Schedule (cron)")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
			m.mobileInput("mlook-cron", &b.EditLookSchedule, tr("Schedule (cron)"), bot.DefaultLookAroundCron, true).Style(style.Font(widgets.MonoFont), style.FontSize(m.Font(14)))
		})
		m.settingsSeparator()
		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
			ui.Text(tr("Focus")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
			m.mobileInput("mlook-focus", &b.EditLookFocus, tr("Focus"), tr("Optional: what to watch for"), true)
		})
		m.settingsSeparator()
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
		m.settingsAction(tr("Look now")).Disabled(b.Saving || d.Bot.Paused).OnClick(func() {
			defer m.Refresh()
			b.Saving = true
			m.sendBotRequest(phoneproto.BotRequest{Action: "look-now", ID: d.Bot.ID})
		})
	})

	if len(d.Automations) > 0 {
		m.settingsGroup(tr("Automations"), "", func() {
			for i, a := range d.Automations {
				if i > 0 {
					m.settingsSeparator()
				}
				row := m.settingsButton(a.Name).Style(style.Gap(12))
				row.Children(func() {
					widgets.Icon("clock", 18, p.muted)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(a.Name).Style(style.FontSize(m.Font(15)), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
						if a.ScheduleText != "" {
							ui.Text(a.ScheduleText).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
					switch {
					case a.Running:
						m.mobileBotPill(tr("Running"), widgets.LinkInk, p.link.Alpha(0.14))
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

	if len(d.Threads) > 0 {
		m.settingsGroup(tr("Conversations"), "", func() {
			for i, th := range d.Threads {
				if i > 0 {
					m.settingsSeparator()
				}
				row := m.settingsButton(th.Title).Style(style.Gap(10))
				row.Children(func() {
					widgets.Icon("message-circle", 17, p.muted)
					ui.Text(th.Title).Style(style.FontSize(m.Font(15)), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					if th.IsHome {
						m.mobileBotPill(tr("Home chat"), p.muted, p.surface)
					}
					widgets.Icon("chevron-right", 14, p.muted)
				})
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

	if len(d.ActiveTasks) > 0 {
		m.settingsGroup(tr("Delegated work"), "", func() {
			for i, task := range d.ActiveTasks {
				if i > 0 {
					m.settingsSeparator()
				}
				ui.Row().Key("mtask:"+task.ID).Style(style.Width(style.Fill), style.MinHeight(48), style.Padding(10, 16), style.Gap(10), style.Align(style.Center)).Children(func() {
					widgets.Icon("stack-2", 16, p.muted)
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

	m.settingsGroup(tr("External channels"), tr("Credentials are stored locally with 0600 permissions and never written to bots.json or synced to state snapshots."), func() {
		if len(d.Channels) == 0 {
			ui.Column().Style(style.Width(style.Fill), style.Padding(16), style.Gap(4)).Children(func() {
				ui.Text(tr("No external channels configured")).Style(style.FontSize(m.Font(15)), style.FontWeight(500))
				ui.Text(tr("Connect outbound to Telegram or Slack Socket Mode with no open port. Only listed user IDs can ask this bot.")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.LineHeight(1.4))
			})
		} else {
			for i, ch := range d.Channels {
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
							fg, bg = widgets.LinkInk, p.link.Alpha(0.14)
						case "error":
							fg, bg = p.danger, p.danger.Alpha(0.14)
						}
						m.mobileBotPill(ch.State, fg, bg)
					})
					watchChats := ch.WatchChatLabels()
					if !ch.HasChatScope() && len(ch.AllowedUsers) == 0 {
						ui.Text(tr("Watch chats and Who can ask are both empty: all external messages are blocked.")).Style(style.FontSize(m.Font(13)), style.TextColor(p.warn))
					} else {
						if len(watchChats) > 0 {
							ui.Text(tr("Watch chats: ")+strings.Join(watchChats, ", ")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
						}
						if len(ch.AllowedUsers) > 0 {
							ui.Text(tr("Who can ask: ")+strings.Join(ch.AllowedUsers, ", ")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
						}
					}
					if ch.Error != "" {
						ui.Text(ch.Error).Style(style.FontSize(m.Font(13)), style.TextColor(p.danger), style.MaxLines(2))
					}
					ui.Row().Style(style.Width(style.Fill), style.Gap(16), style.Padding(2, 0, 0, 0)).Children(func() {
						editBtn := m.phoneButtonBase().Style(style.MinHeight(44), style.Padding(4, 2)).Disabled(b.Saving)
						editBtn.Children(func() {
							ui.Text(tr("Edit")).Style(style.FontSize(m.Font(15)), style.TextColor(widgets.LinkInk))
						})
						editBtn.OnClick(func() {
							defer m.Refresh()
							b.StartEditChannel(ch)
						})
						remBtn := m.phoneButtonBase().Style(style.MinHeight(44), style.Padding(4, 2)).Disabled(b.Saving)
						remBtn.Children(func() {
							ui.Text(tr("Remove")).Style(style.FontSize(m.Font(15)), style.TextColor(p.danger))
						})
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
			m.settingsAction(tr("Add channel")).Disabled(b.Saving).OnClick(func() {
				defer m.Refresh()
				b.StartAddChannel()
			})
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
		m.settingsGroup(formTitle, formFooter, func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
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
				ui.Text(tr("Label")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
				m.mobileInput("mch-label", &b.ChanLabel, tr("Label"), tr("Optional display label"), true)
			})
			if b.ChanKind == bot.ChannelKindWebot {
				m.settingsSeparator()
				ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
					ui.Text(tr("Webot API URL")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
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
				ui.Text(tokenLabel).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
				m.mobileInput("mch-bot-token", &b.ChanBotToken, tokenLabel, tokenPlaceholder, true).Password(true)
			})
			if b.ChanKind == bot.ChannelKindSlack {
				m.settingsSeparator()
				ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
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
				ui.Text(tr("Watch chats")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
				m.mobileInput("mch-chats", &b.ChanChats, tr("Watch chats"), chatsPlaceholder, true)
			})
			m.settingsSeparator()
			ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
				ui.Text(tr("Who can ask")).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted))
				m.mobileInput("mch-users", &b.ChanUsers, tr("Who can ask"), usersPlaceholder, true)
			})
		})
		ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
			m.primaryActionButton("mch-save", tr("Save channel"), b.Saving).OnClick(func() {
				defer m.Refresh()
				b.Saving = true
				in := b.ChannelSaveInput(d.Bot.ID)
				m.sendBotRequest(phoneproto.BotRequest{
					Action:  "save-channel",
					Channel: &in,
				})
			})
			m.secondaryActionButton("mch-cancel", tr("Cancel"), b.Saving).OnClick(func() {
				defer m.Refresh()
				b.ChannelEditing = false
			})
		})
	}
}

func (m *App) inboxPalette() widgets.InboxPalette {
	p := m.Pal
	return widgets.InboxPalette{
		Surface:     m.groupedSurface(),
		Subtle:      m.groupedFieldBackground(true),
		Border:      p.line,
		ControlLine: p.line,
		Sep:         p.sep,
		Hover:       style.Transparent,
		Pressed:     p.line,
		Ink:         p.ink,
		Muted:       p.muted,
		Faint:       p.muted,
		Accent:      p.link,
		ActionFill:  widgets.ActionFill,
		Link:        widgets.LinkInk,
		AccentInk:   widgets.OnAction,
		OK:          p.ok,
		Warn:        p.warn,
		Danger:      p.danger,
	}
}

func (m *App) botInbox() {
	b := &m.Bots
	tab := 0
	if b.Mode == "items" {
		tab = 1
	}
	pal := m.inboxPalette()
	ui.Column().Style(style.Width(style.Fill), style.Gap(18)).Children(func() {
		m.mobileSegmented("bot-inbox", tr("Bots"), tab, false, func(i int) {
			b.Mode = []string{"messages", "items"}[i]
		}, tr("Messages"), tr("Work items"))
		waitingReason := func(t model.Thread) string {
			return m.State.Waiting[appmodel.DesktopUnreadKey(t)]
		}
		ui.Column().Key("mbot-inbox:"+b.Mode).Style(style.Width(style.Fill), style.MinWidth(0), widgets.CrossFade).Children(func() {
			if b.Mode == "messages" {
				widgets.InboxView{
					Bots:          m.State.Bots,
					Threads:       func(path string) []model.Thread { return m.State.BotThreads[path] },
					Source:        m.State.ReferenceSource,
					Collaboration: m.State.Collaboration,
					Waiting:       m.waitingForReply,
					WaitingReason: waitingReason,
					Unread:        m.completionUnread,
					Open:          m.OpenThread,
					Start:         func(v bot.View) { m.openBotChat(v, false); m.Refresh() },
					NewBot:        m.openNewBotMobile,
					Palette:       pal,
					Mobile:        true,
					Dark:          m.Dark,
					Font:          m.Font(16),
				}.Messages()
				return
			}
			waiting := m.allWaitingThreads()
			b.Feed.Draw(widgets.WorkView{
				Source:             m.State.ReferenceSource,
				AutomationRevision: m.State.AutomationRevision,
				Capability:         m.State.Collaboration,
				Call:               m.collaborationCall,
				Refresh:            m.Refresh,
				OpenRef: func(raw string) {
					if ref, ok := model.ParseThreadURL(raw); ok {
						if th, _, ok := m.referencedThread(ref); ok {
							m.OpenThread(th)
							return
						}
					}
					b.Err = tr("Conversation unavailable")
					m.Refresh()
				},
				OpenGit: func(project string) {
					if !m.isAuthorizedPhoneProject(project) {
						b.Err = tr("Access denied")
						m.Refresh()
						return
					}
					m.openProjectGit(project)
				},
				OpenArtifact:  m.openWorkArtifact,
				Open:          m.OpenThread,
				Waiting:       waiting,
				WaitingReason: waitingReason,
				Approvals:     m.State.Approvals,
				ApprovalPending: func(req interaction.Request) bool {
					return m.ApprovalPending[string(req.ID)]
				},
				ApprovalError: func(req interaction.Request) string {
					return m.FormErrors[string(req.ID)]
				},
				AnswerRequest: func(req interaction.Request, resp interaction.Response) {
					m.submitApproval(req, resp, false)
				},
				Palette: pal,
				Mobile:        true,
				Font:          m.Font(16),
				OpenAutomation: func(id string) {
					m.Autos.Detail, m.Autos.InstructionsOpen = id, false
					m.loadPhoneAutomations()
					m.Router().Push("/automation")
					m.Refresh()
				},
				SaveAsAutomation: func() func(appmodel.WorkItem) {
					if !m.State.AutomationCreate {
						return nil
					}
					return m.OpenAutomationDraftFromWorkItem
				}(),
			})
		})
	})
}

func (m *App) isAuthorizedPhoneProject(project string) bool {
	if project == "" {
		return false
	}
	clean := filepath.Clean(project)
	for _, p := range m.State.Projects {
		if p.Path != "" && filepath.Clean(p.Path) == clean {
			return true
		}
	}
	return false
}

// openWorkArtifact opens a server-validated deliverable strictly through the
// registered-project file server (os.OpenRoot), never the arbitrary remote-file
// endpoint.
func (m *App) openWorkArtifact(art appmodel.WorkArtifact) error {
	if art.Status != "ready" {
		switch art.Status {
		case "missing":
			return errors.New(tr("File missing"))
		case "outside":
			return errors.New(tr("Outside workspace"))
		default:
			return errors.New(tr("Access denied"))
		}
	}
	if art.Project == "" || art.RelPath == "" || !m.isAuthorizedPhoneProject(art.Project) {
		return errors.New(tr("Access denied"))
	}
	rel := filepath.FromSlash(art.RelPath)
	if !filepath.IsLocal(rel) {
		return errors.New(tr("Outside workspace"))
	}
	if !m.Connected || m.Conn == nil {
		return errors.New(tr("Not connected to desktop"))
	}
	m.openProjectFile(art.Project, filepath.ToSlash(rel))
	return nil
}
