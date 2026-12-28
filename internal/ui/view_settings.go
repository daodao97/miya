package desktopui

import (
	"fmt"
	"math"
	"miya/internal/prefs"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent"
	"miya/internal/agent/account"
	"miya/internal/agent/login"
	tokenusage "miya/internal/chat/usage"
	"miya/internal/processenv"
	svcclient "miya/internal/service/client"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// paneTab identifies a page in a desktop settings toolbar.
type paneTab struct{ title, icon string }

// The Settings panes, in toolbar order.
const (
	GeneralSettingsTab = iota
	AgentsSettingsTab
	AccountSettingsTab
	UsageSettingsTab
	PhoneSettingsTab
	MemorySettingsTab
	ExtensionsSettingsTab
	AdvancedSettingsTab
)

func settingsPanes() []paneTab {
	return []paneTab{
		GeneralSettingsTab:    {tr("General"), "settings"},
		AgentsSettingsTab:     {tr("Agents"), "terminal-2"},
		AccountSettingsTab:    {tr("Account"), "user-circle"},
		UsageSettingsTab:      {tr("Usage"), "chart-bar"},
		PhoneSettingsTab:      {tr("Connections"), "devices"},
		MemorySettingsTab:     {tr("Memory"), "bulb"},
		ExtensionsSettingsTab: {tr("Extensions"), "stack-2"},
		AdvancedSettingsTab:   {tr("Advanced"), "server"},
	}
}

// Remote control lets the phone drive this Mac, so it sits with Phone;
// the shared webhook endpoint sits with the background service.
const (
	webhookSettingsTab       = AdvancedSettingsTab
	remoteControlSettingsTab = PhoneSettingsTab
)

// The tabs remain reachable while a long pane scrolls. Each tab owns its
// scroll view so a new pane opens at the top and live refreshes keep its place.
func (app *App) settingsView() {
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Align(style.Center)).Children(func() {
		app.settingsToolbar()
		ui.DynamicOn(func() int {
			app.revSignal().Get()
			return app.SettingsTab
		}, func(tab int) {
			scroll := ui.ScrollView().Key(tab).Role(ui.RoleTabPanel).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), widgets.CrossFade)
			scroll.Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(20, 24, 32, 24)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.MaxWidth(widgets.ReadableContentWidth), style.MinWidth(0), style.Gap(26)).Children(func() {
						ui.Dynamic(func() {
							app.track()
							app.settingsPane(tab)
						})
					})
				})
			})
			widgets.ScrollbarsWhileScrolling(scroll)
		})
	})
}

func (app *App) settingsPane(tab int) {
	switch tab {
	case AgentsSettingsTab:
		app.agentsPane()
	case AccountSettingsTab:
		app.account.view()
	case UsageSettingsTab:
		app.usageStatsView()
	case PhoneSettingsTab:
		app.phoneSettings()
		app.remoteControlSettings()
	case MemorySettingsTab:
		app.memoryView()
	case ExtensionsSettingsTab:
		app.extensionSettings(false)
	case AdvancedSettingsTab:
		app.ServiceSettings()
		app.webhookSettings()
		if runtime.GOOS == "darwin" {
			app.browserSettings()
		}
	default:
		app.generalSettings()
	}
}

func (app *App) settingsToolbar() {
	app.paneToolbar("settings-tabs", tr("Settings"), settingsPanes(), func() int { return app.SettingsTab }, nil, func(tab int) {
		app.SettingsTab = tab
		app.prepareSettingsTab()
	})
	ui.Box().Style(style.Width(style.Fill), style.Height(1), style.NoShrink(true), style.Background(widgets.Line))
}

// Keep pointer, keyboard and accessibility selection in sync, including when
// a shortcut changes the selected pane from outside this toolbar.
func (app *App) paneToolbar(key, label string, panes []paneTab, current func() int, badge func(int), choose func(int)) {
	selected := ui.NewSignal(current())
	ui.Watch(func() int {
		app.revSignal().Get()
		return current()
	}, func(tab, _ int) { selected.Set(tab) })
	tabs := ui.TabsBase(selected)
	tabs.List.Key(key).Label(label).Style(
		style.Width(style.Fill), style.MaxWidth(min(widgets.ReadableContentWidth+24, float32(len(panes))*100)),
		style.Wrap(true), style.Justify(style.Center), style.Gap(3), style.Padding(6, 12, 10, 12),
	).Children(func() {
		for i, pane := range panes {
			chosen := func() bool { return selected.Get() == i }
			tab := tabs.Tab().Key(pane.icon).Label(pane.title).FocusRingColor(widgets.Accent)
			tab.Style(
				style.Direction(style.Vertical), style.Align(style.Center), style.Justify(style.Center),
				style.Grow(1), style.Basis(style.Auto), style.MinWidth(48), style.Height(52), style.PaddingX(4), style.Gap(4),
				style.Radius(9), style.Cursor(style.CursorPointer), style.TextColor(widgets.Muted),
				style.Hover(style.Background(widgets.Hover), style.TextColor(widgets.Ink)),
				style.Checked(style.Background(widgets.NavigationSelection), style.TextColor(widgets.LinkInk)),
				style.Pressed(style.Background(widgets.Pressed)), widgets.HoverColors,
			).Children(func() {
				widgets.Icon(pane.icon, 21, widgets.Muted).Style(style.TextColor(func() style.Color {
					if chosen() {
						return widgets.LinkInk
					}
					return widgets.Muted
				}))
				ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
					ui.Text(pane.title).Style(style.FontSize(widgets.TypeCaption), style.FontWeight(500), style.SingleLine(true))
					if badge != nil {
						badge(i)
					}
				})
			})
		}
	})
	tabs.List.OnChange(func() {
		if tab := selected.Peek(); current() != tab {
			choose(tab)
			app.Bump()
		}
	})
}

// A direct shortcut and a toolbar selection load the same pane data.
func (app *App) prepareSettingsTab() {
	switch app.SettingsTab {
	case remoteControlSettingsTab:
		app.refreshRemotePermissions()
	case ExtensionsSettingsTab:
		app.extensions.invalidate()
	case AdvancedSettingsTab:
		if runtime.GOOS == "darwin" {
			app.refreshChromeProfiles()
		}
	case UsageSettingsTab:
		app.ensureUsageStatsLoaded(false)
	}
}

// generalSettings is how Miya itself looks, speaks and keeps current.
func (app *App) generalSettings() {
	rows := []func(){
		func() { widgets.LanguageSettings() },
		func() { app.appearanceSettings() },
	}
	if !app.Mobile {
		rows = append(rows,
			func() { app.messageFontSizeSettings() },
			func() { app.projectIconSettings() },
			func() { workspaceWindowSettings() },
		)
	}
	widgets.SettingsGroup(tr("General"), "", rows...)
	widgets.NotificationSettings(false)
	app.notificationPolicySettings()
	app.MiyaUpdateSettings()
}

// agentsPane is everything about the agents conversations run on: which
// are offered, what they may do, how they reach models, and how their
// replies are translated.
func (app *App) agentsPane() {

	cc := app.C
	app.agentSettings()
	app.profileSettings()
	permissionList(tr("Default permissions for new conversations"),
		tr("Change them for the current conversation from the composer."),
		cc.SelectedPermissionPolicy(), cc.State().SetPermissionPolicy)
	app.providerSettings()
	widgets.TranslationSettingsWithProfiles(func(agent string) []widgets.TranslationModel {
		var models []widgets.TranslationModel
		for _, m := range cc.AgentModels(agent) {
			if m.Value != "" {
				models = append(models, widgets.TranslationModel{Value: m.Value, Label: textutil.FirstNonEmpty(m.Label, m.Value)})
			}
		}
		return models
	}, func(agent string) []widgets.TranslationProfile {
		var out []widgets.TranslationProfile
		for _, pv := range app.usableProfilesForAgent(agent) {
			out = append(out, widgets.TranslationProfile{
				Value: pv.ID,
				Label: textutil.FirstNonEmpty(pv.Name, pv.ID),
			})
		}
		return out
	})
}

// permissionList offers the permission policies as a single-choice list,
// the chosen one marked with a check at the trailing edge.
func permissionList(title, footnote, selected string, pick func(string)) {
	choices := permissionChoices()
	rows := make([]func(), 0, len(choices))
	for _, choice := range choices {
		rows = append(rows, func() {
			b := ui.ButtonBase().Key(choice.value).Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(52), style.Align(style.Center), style.Gap(12), style.Padding(9, 14), style.Cursor(style.CursorPointer)).Label(choice.title)
			b.Style(style.Hover(style.Background(widgets.Hover)))
			b.Style(widgets.HoverColors)
			titleColor := widgets.Ink
			if choice.value == "never" {
				titleColor = choice.color
			}
			b.Children(func() {
				widgets.Icon(choice.icon, 20, choice.color)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Text(choice.title).Style(style.FontSize(widgets.TypeUI), style.TextColor(titleColor))
					ui.Text(choice.detail).Style(style.FontSize(widgets.TypeMeta), style.TextColor(widgets.Muted), widgets.ProseBody(1.45))
				})
				if choice.value == selected {
					widgets.Icon("check", 16, widgets.Ink)
				}
			})
			b.OnClick(func() {
				pick(choice.value)
			})
		})
	}
	widgets.SettingsList(title, footnote, rows...)
}

// accountView shows the account the controller reads, from when the tab
// opens and whenever the connection changes.
type accountView struct {
	app               *App
	ready             bool
	shown             bool
	logins            map[string]*AccountLoginUI
	profileLogins     map[string]*AccountLoginUI
	profileLoginAgent map[string]string
	profileChecked    map[string]bool
	loginCall         func(login.Request) (login.State, error)
	loginClient       *svcclient.Client
	loginRemote       bool
	loginDone         chan struct{}
}

func (s *accountView) init(app *App) { s.app = app }

func (s *accountView) view() {
	cc := s.app.C
	// Read again when the tab opens and when the connection changes.
	if !s.shown || s.ready != cc.State().Ready() {
		s.shown, s.ready = true, cc.State().Ready()
		cc.RefreshAccount()
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
		s.nativeAccountsOverview()
		s.subscriptionSettings()
		s.app.usageMenuBarSettings()
	})
}

func badge(value string) {
	ui.Text(value).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.Padding(3, 6), style.Background(widgets.Bubble), style.Radius(4))
}

func AccountDetails(data account.Display) {
	widgets.SettingsCard().Children(func() {
		if data.Notice != "" {
			widgets.MutedText(data.Notice)
		}
		switch {
		case data.Loading:
			ui.Text(tr("Loading account and usage…")).Style(style.TextColor(widgets.Muted))
			return
		case data.Error != "":
			ui.Text(data.Error).Style(style.TextColor(widgets.Muted))
			return
		case data.Identity == nil:
			ui.Text(tr("Not signed in")).Style(style.FontWeight(600))
			ui.Text(tr("Sign in from Settings → Agents → Agent profiles to connect your Codex account.")).Style(style.TextColor(widgets.Muted))
			return
		}
		a := data.Identity
		kind := "ChatGPT"
		if a.Type == "apiKey" {
			kind = "API Key"
		} else if a.Type != "chatgpt" {
			kind = a.Type
		}
		ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Grow(1), style.MinWidth(0), style.Gap(8)).Children(func() {
				if a.Email != "" {
					ui.Text(a.Email).Style(style.FontSize(14), style.FontWeight(500))
				}
				badge(kind)
				if a.PlanType != "" {
					badge(strings.ToUpper(a.PlanType))
				}
			})
			if !data.Updated.IsZero() {
				ui.Text(tr("Updated at ")+data.Updated.Local().Format("15:04:05")).Style(style.FontSize(11), style.TextColor(widgets.Muted), widgets.TabularNums)
			}
		})
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(widgets.Line))
		ui.Text(tr("Usage")).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(widgets.Muted))
		if a.Type != "chatgpt" {
			ui.Text(tr("This sign-in method does not provide ChatGPT plan quota.")).Style(style.TextColor(widgets.Muted))
			return
		}
		if data.UsageError != "" {
			ui.Text(data.UsageError).Style(style.TextColor(widgets.Muted))
		}
		var snapshots []account.QuotaSnapshot
		keys := make([]string, 0, len(data.Limits.ByID))
		for key := range data.Limits.ByID {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			q := data.Limits.ByID[key]
			if q.LimitName == "" {
				q.LimitName = key
			}
			snapshots = append(snapshots, q)
		}
		if len(snapshots) == 0 && data.Limits.RateLimits != nil {
			snapshots = append(snapshots, *data.Limits.RateLimits)
		}
		count := 0
		ui.Row().Style(style.Wrap(true), style.Gap(12)).Children(func() {
			for i, q := range snapshots {
				windows := []*account.QuotaWindow{}
				for _, w := range []*account.QuotaWindow{q.Primary, q.Secondary} {
					if w != nil {
						windows = append(windows, w)
					}
				}
				if len(windows) == 0 && q.Credits == nil {
					continue
				}
				count += len(windows)
				ui.Column().Key(i).Style(style.Grow(1), style.Basis(260), style.MinWidth(0), style.Padding(14), style.Gap(10), style.Background(widgets.Side), style.Radius(10)).Children(func() {
					if q.LimitName != "" {
						ui.Text(q.LimitName).Style(style.FontSize(12), style.FontWeight(600))
					}
					ui.Row().Style(style.Wrap(true), style.Gap(10)).Children(func() {
						for j, w := range windows {
							quotaBar(w, j)
						}
					})
					if q.Credits != nil {
						count++
						text := tr("No extra credits")
						if q.Credits.Unlimited {
							text = tr("Unlimited")
						} else if q.Credits.Balance != nil {
							text = account.FormatBalance(*q.Credits.Balance)
						} else if q.Credits.HasCredits {
							text = tr("Credits available")
						}
						ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
							ui.Text(tr("Extra credits")).Style(style.FontSize(11), style.TextColor(widgets.Muted))
							ui.Text(text).Style(style.FontSize(12), style.FontWeight(500), widgets.TabularNums)
						})
					}
				})
			}
		})
		if count == 0 && data.UsageError == "" {
			ui.Text(tr("No usage data available.")).Style(style.TextColor(widgets.Muted))
		}
	})
}

func progressBar(used float64, color style.Color) {
	ui.Box().Style(style.Height(4), style.Width(style.Fill), style.Background(widgets.Chosen), style.Radius(2), style.Overflow(style.Clip)).Children(func() {
		ui.Box().Style(style.Height(4), style.Width(style.Percent(float32(used))), style.Background(color), style.Radius(2))
	})
}

func quotaBar(w *account.QuotaWindow, index int) {
	used := math.Max(0, math.Min(100, w.UsedPercent))
	color := widgets.Ink
	if used >= 90 {
		color = widgets.Danger
	}
	ui.Column().Style(style.Grow(1), style.Basis(230), style.MinWidth(0), style.Gap(4)).Children(func() {
		ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(4)).Children(func() {
			ui.Text(account.QuotaLabel(w, index)).Style(style.FontSize(12), style.Grow(1))
			ui.Textf(tr("%.0f%% used · %.0f%% remaining"), used, 100-used).Style(style.FontSize(11), style.TextColor(widgets.Muted), widgets.TabularNums)
		})
		progressBar(used, color)
		if w.ResetsAt != nil && *w.ResetsAt > 0 {
			ui.Text(tr("Resets: ")+time.Unix(*w.ResetsAt, 0).Local().Format("01-02 15:04")).Style(style.FontSize(11), style.TextColor(widgets.Muted), widgets.TabularNums)
		}
	})
}

func ResetCreditCard(data account.Display, action account.ResetAction, connected bool, ask, cancel, use func()) {
	summary := data.Limits.ResetCredits
	credit := summary.Next()
	retry := action.Attempt != nil && action.Attempt.Submitted && action.Attempt.Matches(data)
	confirming := action.Confirming && action.Attempt.Matches(data)
	hasCards := summary != nil && summary.AvailableCount > 0
	if !hasCards && !retry && !confirming && action.Notice == "" {
		return
	}
	widgets.SettingsCard().Style(style.Gap(10)).Children(func() {
		ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(tr("Reset cards")).Style(style.FontSize(14), style.FontWeight(600))
			if summary != nil {
				badge(fmt.Sprintf(tr("%d available"), summary.AvailableCount))
			}
			ui.Spacer()
			if credit != nil || retry {
				label := tr("Use a card")
				if retry {
					label = tr("Check last reset result")
				}
				disabled := !connected || action.Busy || data.Refreshing || data.UsageError != "" || data.Notice != ""
				widgets.SmallButton(label, disabled).Key("ask").OnClick(func() {
					ask()
				})
			}
		})
		if summary == nil {
			widgets.MutedText(tr("Reset card data unavailable."))
		} else if credit != nil {
			ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(8)).Children(func() {
				if credit.Title != "" {
					ui.Text(credit.Title).Style(style.FontSize(12), style.FontWeight(500))
				}
				if credit.Description != "" {
					ui.Text(credit.Description).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.Grow(1), style.MinWidth(0))
				}
			})
			ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(12)).Children(func() {
				ui.Text(account.ResetExpiryText(*credit)).Style(style.FontSize(11), style.TextColor(widgets.Muted), widgets.TabularNums)
				if credit.GrantedAt > 0 {
					ui.Text(tr("Received ")+time.Unix(credit.GrantedAt, 0).Local().Format("2006-01-02 15:04")).Style(style.FontSize(11), style.TextColor(widgets.Muted), widgets.TabularNums)
				}
			})
		} else if summary.AvailableCount > 0 {
			widgets.MutedText(tr("Reset card details unavailable. Refresh before using."))
		}
		if confirming {
			label := tr("Confirm")
			if action.Attempt.Submitted {
				label = tr("Retry fetching result")
			}
			if action.Busy {
				label = tr("Using card…")
			}
			who := textutil.FirstNonEmpty(action.Attempt.Account.Email, tr("Current account"))
			ui.Column().Key("confirm").Style(style.Padding(12), style.Gap(8), style.Background(widgets.Subtle), style.Radius(8)).Style(widgets.Reveal).Children(func() {
				ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Text(tr("Use a reset card?")).Style(style.FontWeight(600), style.Grow(1))
					widgets.SmallButton(tr("Cancel"), action.Busy).Key("cancel").OnClick(func() {
						cancel()
					})
					widgets.SmallButton(label, !connected || action.Busy || data.Refreshing).Key("use").Style(style.TextColor(widgets.Danger)).OnClick(func() {
						use()
					})
				})
				ui.Text(who+tr(" quota windows will reset immediately. This cannot be undone.")).Style(style.FontSize(11), style.TextColor(widgets.Muted))
				ui.Text(account.ResetExpiryText(action.Attempt.Credit)).Style(style.FontSize(11), style.TextColor(widgets.Muted))
			})
		}
		if action.Notice != "" {
			color := widgets.Muted
			if action.Failed {
				color = widgets.Danger
			}
			ui.Text(action.Notice).Style(style.FontSize(12), style.TextColor(color))
		}
	})
}

func (app *App) projectDialogView() {

	open := app.boundBool(func() bool { return app.ProjectDialog }, func(v bool) { app.ProjectDialog = v })
	ui.DialogBase(open, func(backdrop, box ui.Element) {
		widgets.DialogMotion(backdrop, box)
		// A light backdrop keeps the app legible behind the dialog.
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.30)))
		box.Style(style.Width(520), style.MaxWidth(style.Percent(90)), style.Padding(24), style.Gap(16), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Border), style.Radius(14), style.Shadow(style.BoxShadow{Y: 18, Blur: 48, Color: style.RGBA(0, 0, 0, 0.18)}), style.TextColor(widgets.Ink))
		ui.Row().Style(style.Align(style.Center)).Children(func() {
			ui.Text(tr("Select project")).Style(widgets.SectionTitle(18), style.Grow(1))
			widgets.ToolButton("x", tr("Close")).Key("close").OnClick(func() {
				defer app.Bump()
				open.Set(false)
			})
		})
		widgets.MutedText(tr("Add a project name and choose its working folder."))
		ui.Field(tr("Project name"), func() {
			ui.TextInput(widgets.ValueSignal(&app.ProjectName)).Placeholder(tr("My project")).OnSubmit(func() {
				app.confirmProject()
			}).Key("name").AutoFocus()

		})
		ui.Field(tr("Project folder"), func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.TextInput(widgets.ValueSignal(&app.ProjectPath)).Placeholder("/path/to/project").OnSubmit(func() {
					app.confirmProject()
				}).Key("path").Style(style.Grow(1))

				ui.Button(tr("Browse…")).Key("browse").OnClick(func() {
					defer app.Bump()
					app.browseProject()
				})
			})
		}).Error(app.ProjectError)
		if app.projectBrowse {
			app.serverProjectFolders()
		}
		ui.Row().Style(style.Justify(style.End), style.Gap(8)).Children(func() {
			ui.Button(tr("Cancel")).Key("cancel").OnClick(func() {
				defer app.Bump()
				open.Set(false)
			})
			ui.PrimaryButton(tr("Select project")).Key("confirm").OnClick(func() {
				defer app.Bump()
				app.confirmProject()
			})
		})
	})
}

func UsageSummary(u *tokenusage.Usage) string {
	if u == nil {
		return "Usage"
	}
	if u.ModelContextWindow != nil && *u.ModelContextWindow > 0 {
		return fmt.Sprintf(tr("Context %.0f%%"), math.Min(100, 100*float64(u.Last.TotalTokens)/float64(*u.ModelContextWindow)))
	}
	return fmt.Sprintf("%s tokens", usageTokenCount(u.Total.TotalTokens))
}

func usageTokenCount(n int) string {
	if n >= 1000000 {
		return fmt.Sprintf("%.1fM", float64(n)/1000000)
	}
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprint(n)
}

// agentSettings shows the agent switches and environment settings.
// Per-agent command overrides are now managed inside each Agent profile.
func (app *App) agentSettings() {
	if app.settingDrafts == nil {
		app.settingDrafts = map[string]string{}
	}
	app.agentSwitches()
}

// agentSwitches lists every agent, one row each, with whether its CLI is
// installed and a switch for offering it to new conversations.
func (app *App) agentSwitches() {

	app.agentEnvironmentSettings()
	app.C.EnsureAgentUpdates()
	updates := app.C.AgentUpdates()
	updating := app.C.AgentUpdateBusy()
	agents := app.C.Agents()
	enabled := 0
	for _, a := range agents {
		if a.Enabled {
			enabled++
		}
	}
	rows := make([]func(), 0, len(agents))
	for _, a := range agents {
		rows = append(rows, func() {
			ui.Row().Key("agent:"+a.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(12), style.Align(style.Center)).Children(func() {
				ui.Box().Style(style.Width(30), style.Height(30), style.NoShrink(true), style.Radius(7), style.Background(widgets.Bubble), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					widgets.AgentIcon(a.ID, 18)
				})
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(a.Name).Style(style.FontSize(13), style.TextColor(widgets.Ink))
					if a.Installed() {
						ui.Text(processenv.DisplayBinary(a.Path)).Style(style.TextColor(widgets.Muted), style.FontSize(11), style.Font(widgets.MonoFont), style.SingleLine(true), style.Ellipsis("…")).Selectable()
					} else {
						ui.Text(textutil.FirstNonEmpty(a.Problem, tr("Not installed"))).Style(style.TextColor(widgets.Danger), style.FontSize(11)).Selectable()
					}
					app.agentUpdateStatus(updates[a.ID])
				})
				info := updates[a.ID]
				if info.Update || info.Install || info.Updating {
					label := fmt.Sprintf(tr("Update to %s"), info.Latest)
					if info.Install {
						label = tr("Install")
					}
					if info.Updating {
						label = tr("Updating…")
						if info.Install {
							label = tr("Installing…")
						}
					}
					widgets.SmallButton(label, updating || info.Checking || (info.Install && info.Command == "")).Key("upgrade").OnClick(func() {
						defer app.Bump()
						app.C.UpgradeAgent(a.ID)
					})
				}
				on := ui.NewSignal(a.Enabled)
				// The last enabled agent stays on, so a conversation can start.
				ui.Switch(on, "").Key("on").Label(tr("Enable ") + a.Name).Disabled(a.Enabled && enabled <= 1).Style(style.NoShrink(true)).OnChange(func() {
					app.C.SetAgentEnabled(a.ID, on.Peek())
				})
			})
		})
	}
	widgets.SettingsGroupActions(tr("Agents"),
		tr("Turn agents on or off for new conversations. Existing conversations keep their agent."),
		func() {
			widgets.SmallButton(tr("Check again"), updating).Key("recheck").OnClick(func() {
				defer app.Bump()
				app.C.RecheckAgents()
			})
		}, rows...)
}

// agentSetting is one agent-declared setting: an input saved on demand.
func (app *App) agentSetting(s agent.Setting) {
	ui.Column().Key("setting:"+s.ID).Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
		widgets.SettingLabel(s.Title, s.Help)
		current := s.Value()
		draft, ok := app.settingDrafts[s.ID]
		if !ok {
			draft = current
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			value := ui.NewSignal(draft)
			in := ui.TextInput(value).Placeholder(s.Placeholder)
			in.OnChange(func() { app.settingDrafts[s.ID] = value.Peek() })
			in.Key("input").Label(s.Title).Style(style.Grow(1), style.Font(widgets.MonoFont), style.FontSize(12))
			changed := func() bool { return strings.TrimSpace(value.Get()) != current }
			save := func() {
				if changed() {
					s.Save(value.Peek())
					delete(app.settingDrafts, s.ID)
				}
			}
			ui.Button(tr("Save")).Key("save").Disabled(func() bool { return !changed() }).OnClick(save)
			in.OnSubmit(save)
		})
		if s.Status == nil {
			return
		}
		msg, bad := s.Status()
		// A command that resolves to nothing yet reads as a bare arrow.
		lines := strings.Split(msg, "\n")
		kept := lines[:0]
		for _, line := range lines {
			if t := strings.TrimSpace(line); t != "" && t != "→" {
				kept = append(kept, line)
			}
		}
		msg = strings.Join(kept, "\n")
		if bad {
			ui.Text(msg).Style(style.TextColor(widgets.Danger), style.FontSize(11))
		} else if msg != "" {
			ui.Text(msg).Style(style.TextColor(widgets.Muted), style.FontSize(11), style.Font(widgets.MonoFont)).Selectable()
		}
	})
}

// workspaceWindowSettings chooses whether a workspace picked from the
// switcher replaces the current window's or opens in a window of its own.
func workspaceWindowSettings() {
	title := tr("Open workspaces in")
	widgets.SettingRow(title, "", func() {
		i := 0
		if prefs.Load(workspaceWindowPref) == "window" {
			i = 1
		}
		sig := ui.NewSignal(i)
		ui.Segmented(sig, tr("Current window"), tr("New window")).Key("workspace-open-in").Label(title).OnChange(func() {
			value := ""
			if sig.Peek() == 1 {
				value = "window"
			}
			prefs.Save(workspaceWindowPref, value)
		})
	})
}
