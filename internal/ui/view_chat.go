package desktopui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/bot"
	"miya/internal/widgets"
)

type composerMode struct {
	im, group, mentions bool
}

func (app *App) chatView() {
	ui.Show(func() bool { return app.C.Current().ID == 0 }, func() {
		type homeKey struct {
			cwd, agent, botID string
			device            string
			workspaces        int
			botsRevision      uint64
		}
		ui.DynamicOn(func() homeKey {
			app.track()
			key := homeKey{cwd: app.C.State().Cwd, agent: app.C.CurrentAgent()}
			key.device = app.C.CurrentAgentDevice().ID
			if app.WorkspaceHub != nil {
				key.workspaces = len(app.WorkspaceHub.Store.Items)
			}
			if b, ok := app.chatBot(); ok {
				key.botID, key.botsRevision = b.ID, app.C.State().BotsRevision
			}
			return key
		}, func(homeKey) { app.home() })
	}, func() {
		app.MessageList(app.C.Current)
	})
	type composerKey struct {
		thread     int
		project    string
		agent      string
		profile    string
		profileSig string
		fontSize   float32
		mode       composerMode
	}
	ui.DynamicOn(func() composerKey {
		app.track()
		b, inBot := app.workspaceBot()
		inBot = inBot && !app.C.Current().IsDelegatedRun()
		key := composerKey{
			thread:     app.C.Current().ID,
			project:    app.C.State().Cwd,
			agent:      app.C.CurrentAgent(),
			profile:    app.C.CurrentProfileID(),
			profileSig: app.composerProfileSignature(),
			fontSize:   widgets.DesktopMessageFontSize(),
			mode:       composerMode{im: inBot, group: len(b.Members) > 0},
		}
		if inBot {
			cap := app.C.CollaborationCapabilities()
			key.mode.mentions = cap != nil && cap.BotGroups && len(bot.EligibleRoles(app.C.State().Bots(), b.HomePath)) > 0
		}
		return key
	}, func(key composerKey) { app.composerArea(key.mode) })
}

func (app *App) composerProfileSignature() string {
	if d := app.C.CurrentAgentDevice(); d.ID != "" {
		caps := app.C.CurrentAgentControls().Caps()
		return fmt.Sprintf("%s/%s/%t/%t", d.ID, d.ProfileID, caps.Models, caps.Effort)
	}
	agent := app.C.CurrentAgent()
	views := app.C.ProfileViews()
	if len(views) == 0 {
		return ""
	}
	var b strings.Builder
	for _, v := range views {
		if v.Agent != agent {
			continue
		}
		fmt.Fprintf(&b, "%s\x1f%s\x1f%t\x1f%t\x1f%t\x1f%s\x1f%s\x1f%s\x1e",
			v.ID, v.Name, v.Enabled, v.Archived, v.Usable, v.AuthMode, v.ProviderName, v.Reason)
	}
	return b.String()
}

func (app *App) home() {

	if b, ok := app.chatBot(); ok {
		widgets.BotWelcomeInteractive(b, app.C.State().Bots(), 14, false, func(prompt string) {
			app.C.RememberDraft(prompt)
			app.focusComposer = true
			app.Bump()
		})
		if len(b.Members) == 0 {
			widgets.Quiet().Key("open-bot-detail").Style(s.AlignSelf(s.Center), s.Height(32), s.Margin(0, 0, 12, 0), s.PaddingX(12), s.Gap(6)).Children(func() {
				widgets.Icon("file-text", 14, widgets.Muted)
				ui.Text(tr("SOUL.md & MEMORY.md")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
			}).OnClick(func() { defer app.Bump(); app.ShowBotDetail(b.ID) })
		}
		return
	}
	ui.Column().Style(s.Grow(1), s.MinHeight(100), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(0, 0, 36, 0)).Children(func() {
		if id := app.C.CurrentAgent(); id != "" {
			widgets.AgentIcon(id, 46)
		}
		ui.Text(tr("Let’s build")).Style(widgets.DisplayTitle(28))
		app.homeProjectPicker()
		if !app.C.RemoteHost() && app.WorkspaceHub != nil && (len(app.WorkspaceHub.Store.Items) > 1 || app.C.CurrentAgentDevice().ID != "") {
			app.agentDevicePicker(true)
		}
	})
}

func (app *App) homeProjectPicker() {

	open := app.boundBool(func() bool { return app.projectMenuOpen }, func(value bool) { app.projectMenuOpen = value })
	pick := widgets.Quiet().Key("pick-project").Style(s.Height(38)).Style(s.PaddingX(12)).Style(s.Radius(10)).Style(widgets.HoverColors)
	pick.Children(func() {
		ui.Text(app.project()).Style(s.FontSize(22), s.FontWeight(500), s.LetterSpacing(-0.33), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
		widgets.Turn(widgets.Icon("chevron-down", 16, widgets.Faint).Key("chevron"), app.projectMenuOpen, 180)
	})
	pick.OnClick(func() {
		defer app.Bump()
		if len(app.C.State().Projects()) == 0 {
			app.OpenProjectDialog()
		} else {
			open.Set(!open.Peek())
		}
	})
	ui.PopoverBase(pick, open, func(panel ui.Element) {
		panel.Style(s.Width(260), s.Padding(6), s.Gap(2), s.Background(widgets.Canvas), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Radius(12), s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: widgets.Shadow}), widgets.PopoverMotion)
		ui.Text(tr("Projects")).Style(widgets.EyebrowLabel(11), s.FontWeight(600), s.TextColor(widgets.Faint), s.Padding(5, 9, 4, 9))
		ui.ScrollView().Key("home-project-list").Style(s.Width(s.Fill), s.MaxHeight(240)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Dynamic(func() {
					for _, p := range app.C.State().Projects() {
						selected := p.Path == app.Workspace
						item := widgets.Quiet().Key("pick:" + p.Path).Style(s.Width(s.Fill)).Style(s.Height(34)).Style(s.Gap(8)).Style(widgets.HoverColors)
						if selected {
							item.Style(s.Background(widgets.SelectedBg))
						}
						item.Children(func() {
							app.sidebarProjectIcon(p)
							ui.Text(p.Name).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
							if selected {
								widgets.Icon("check", 14, widgets.Accent)
							}
						})
						item.OnClick(func() {
							defer app.Bump()
							open.Set(false)
							if !selected {
								app.selectProject(p)
							}
						})
					}
				})
			})
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(4, 4), s.Background(widgets.Line))
		add := widgets.Quiet().Key("add-project-item").Style(s.Width(s.Fill)).Style(s.Height(32)).Style(s.Gap(8)).Style(widgets.HoverColors)
		add.Children(func() {
			widgets.Icon("folder-plus", 15, widgets.Muted)
			ui.Text(tr("Add project…")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
		})
		add.OnClick(func() {
			defer app.Bump()
			open.Set(false)
			app.OpenProjectDialog()
		})
	}, ui.Placement{Side: ui.SideBottom, Offset: 6, Align: s.Center})
}
