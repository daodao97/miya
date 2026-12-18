package desktopui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentmeta "miya/internal/agent/catalog"
	agentusage "miya/internal/agent/quota"
	"miya/internal/prefs"
	"miya/internal/widgets"
)

func (s *accountView) subscriptionSettings() {
	app, cc := s.app, s.app.C
	d := app.EnsureUsage()
	data, action := cc.State().AccountState, cc.State().AccountReset
	ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
		title, help := tr("Local subscriptions"), tr("Refreshes every 3 minutes using the supported CLI accounts signed in on this computer.")
		if cc.RemoteHost() {
			title, help = tr("Server subscriptions"), tr("Refreshes every 3 minutes using the supported CLI accounts signed in on the server.")
		}
		widgets.SettingsHeader(title, help, func() {
			ui.Button(tr("Refresh")).Label(tr("Refresh subscription quota")).Disabled(d.Busy || data.Loading || data.Refreshing || action.Busy).OnClick(func() {
				cc.RefreshAccount()
				app.refreshUsage()
			})
		})
		for _, provider := range agentmeta.Usage() {
			agent := provider.UsageID
			readings := d.readingsForAgent(agent)
			if provider.UsageReset {
				r := readings[0]
				// Keep the richer connected-account view (including extra credits).
				// The standalone reading remains available without a chat connection.
				if data.Identity != nil || len(r.Windows) == 0 && !d.showUsageResetSection(r) {
					ui.Text(tr("Codex account")).Style(style.FontSize(13), style.FontWeight(600), style.Padding(0, 2, 0, 2))
					AccountDetails(data)
					if data.Identity != nil && data.Identity.Type == "chatgpt" {
						ResetCreditCard(data, action, cc.State().Ready(), cc.AskAccountReset, cc.CancelAccountReset, cc.ConfirmAccountReset)
					}
					for _, extra := range readings[1:] {
						app.subscriptionUsageCardForReading(extra)
					}
					continue
				}
			}
			for _, item := range readings {
				app.subscriptionUsageCardForReading(item)
			}
		}
	})
}

func (app *App) usageMenuBarSettings() {
	d := app.EnsureUsage()
	ui.Column().Style(style.Width(style.Fill), style.Gap(20)).Children(func() {
		widgets.SettingsGroup(tr("Menu bar"), tr("With Automatic and Agent selected, the menu bar rotates through agents with quota data every 5 minutes."),
			func() {
				widgets.SettingSwitch("usage-tray", tr("Menu bar usage"), tr("Show subscription quota in the menu bar."), !d.Prefs.Hidden, false, func(show bool) {
					d.Prefs.Hidden = !show
					value := "on"
					if !show {
						value = "off"
					}
					prefs.Save("usageTray", value)
					app.syncUsageTray()
				})
			},
			func() {
				widgets.SettingRow(tr("Account to show"), "", func() {
					agents := append([]string{""}, usageAgents()...)
					opts := make([]widgets.Option[string], len(agents))
					opts[0] = widgets.Option[string]{Value: "", Label: tr("Automatic")}
					for i, id := range agents[1:] {
						opts[i+1] = widgets.Option[string]{Value: id, Label: agentusage.AgentName(id)}
					}
					widgets.SegmentedOption("tray-account", d.Prefs.Agent, opts, func(el ui.Element) { el.Label(tr("Tray account")) }, func(next string) {
						d.Prefs.Agent = next
						prefs.Save("usageTrayAgent", d.Prefs.Agent)
						app.syncUsageTray()
					})
				})
			},
			func() {
				widgets.SettingRow(tr("Icon"), "", func() {
					opts := []widgets.Option[bool]{
						{Value: false, Label: "Miya"},
						{Value: true, Label: tr("Agent")},
					}
					widgets.SegmentedOption("tray-icon", d.Prefs.AgentIcon, opts, func(el ui.Element) { el.Label(tr("Tray icon")) }, func(next bool) {
						d.Prefs.AgentIcon = next
						value := "miya"
						if next {
							value = "agent"
						}
						prefs.Save("usageTrayIcon", value)
						app.syncUsageTray()
					})
				})
			})
	})
}

func (app *App) subscriptionUsageCard(agent string) {
	app.subscriptionUsageCardForReading(app.EnsureUsage().reading(agent))
}

func (app *App) subscriptionUsageCardForReading(r agentusage.Reading) {
	c := ui.Current()
	d := app.EnsureUsage()
	agent := r.Agent
	_, palette := app.usageTheme()
	title := agentusage.AgentName(agent)
	if r.ProfileName != "" && r.ProfileName != title {
		title += " · " + r.ProfileName
	}
	widgets.SettingsCard().Style(style.Gap(14)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			widgets.AgentIcon(agentmeta.UsageFor(agent).ID, 18)
			ui.Text(title).Style(style.Grow(1), style.FontSize(14), style.FontWeight(600))
			if r.Plan != "" {
				badge(r.Plan)
			}
		})
		if r.Account != "" {
			ui.Text(r.Account).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…")).Tooltip(r.Account).Selectable()
		}
		if agentmeta.UsageFor(agent).UsageReset && d.ResetOpen && sameUsageReading(d.resetReading, r) {
			app.usageResetConfirmation(r)
			return
		}
		if len(r.Windows) == 0 && !d.showUsageResetSection(r) {
			usagePanelEmpty(r, d.Busy)
		}
		for _, w := range r.Windows {
			usagePanelWindow(w, palette)
		}
		if agentmeta.UsageFor(agent).UsageReset {
			app.usageResetSection(r, false)
		}
		ui.Text(UsagePanelStatus(r, d.Busy, c.Now())).Style(style.FontSize(11), style.TextColor(widgets.Muted))
	})
}
