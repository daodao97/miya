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

// settingsPane is one page of Settings, chosen from the toolbar.
type settingsPane struct{ title, icon string }

// The Settings panes, in toolbar order.
const (
	GeneralSettingsTab = iota
	AgentsSettingsTab
	AccountSettingsTab
	PhoneSettingsTab
	MemorySettingsTab
	AdvancedSettingsTab
	BrowserSettingsTab
)

func settingsPanes() []settingsPane {
	panes := []settingsPane{
		GeneralSettingsTab:  {tr("General"), "settings"},
		AgentsSettingsTab:   {tr("Agents"), "terminal-2"},
		AccountSettingsTab:  {tr("Account"), "user-circle"},
		PhoneSettingsTab:    {tr("Phone"), "device-mobile"},
		MemorySettingsTab:   {tr("Memory"), "bulb"},
		AdvancedSettingsTab: {tr("Advanced"), "server"},
	}
	if runtime.GOOS == "darwin" {
		panes = append(panes, settingsPane{tr("Browser"), "globe"})
	}
	return panes
}

// Remote control lets the phone drive this Mac, so it sits with Phone;
// the shared webhook endpoint sits with the background service.
const (
	webhookSettingsTab       = AdvancedSettingsTab
	remoteControlSettingsTab = PhoneSettingsTab
)

// settingsView lays Settings out like a macOS settings window: a centered
// toolbar of panes over one centered column of grouped settings.
func (app *App) settingsView() {
	ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(28)).Children(func() {
		// TODO(mygo 1.0): settingsToolbar no longer takes a context: give the key to the element it makes with .Key
		app.settingsToolbar()
		// Each pane crosses to the next, as a settings window's do.
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		ui.Column().Key(fmt.Sprint("pane:", app.SettingsTab)).Style(style.Width(style.Fill), style.MaxWidth(680), style.MinWidth(0), style.Gap(28)).Transition(widgets.CrossFade).Children(func() {
			switch app.SettingsTab {
			case AgentsSettingsTab:
				app.agentsPane()
			case AccountSettingsTab:
				app.account.view()
			case PhoneSettingsTab:
				app.phoneSettings()
				// TODO(mygo 1.0): remoteControlSettings no longer takes a context: give the key to the element it makes with .Key
				app.remoteControlSettings()
			case MemorySettingsTab:
				app.memoryView()
			case BrowserSettingsTab:
				app.browserSettings()
			case AdvancedSettingsTab:
				app.ServiceSettings()
				app.webhookSettings()
			default:
				app.generalSettings()
			}
		})
	})
}

// settingsToolbar is the row of panes: an icon over its name, the chosen
// one on a soft fill, as in Safari's and Mail's settings.
func (app *App) settingsToolbar() {
	ui.Row().Style(style.Wrap(true), style.Justify(style.Center), style.Gap(2), style.Padding(3)).Role(ui.RoleTabList).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, pane := range settingsPanes() {
			i, pane := i, pane
			chosen := app.SettingsTab == i
			b := ui.ButtonBase().Key(pane.icon).Style(style.Direction(style.Vertical), style.Align(style.Center), style.Justify(style.Center), style.Gap(3), style.MinWidth(76), style.Height(54), style.Padding(0, 10, 0, 10), style.Radius(8), style.Cursor(style.CursorPointer)).Label(pane.title)
			color, weight := widgets.Muted, 400
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			switch {
			case chosen:
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(widgets.Chosen)
				color, weight = widgets.Ink, 500
			case b.Hovered():
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(widgets.Hover)
				color = widgets.Ink
			}
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			b.Transition(widgets.HoverColors)
			b.Children(func() {
				widgets.Icon(pane.icon, 22, color)
				ui.Text(pane.title).Style(style.FontSize(11), style.FontWeight(style.Weight(weight)), style.TextColor(color), style.SingleLine(true))
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if b.Clicked() && !chosen {
				app.SettingsTab = i
				if i == remoteControlSettingsTab {
					app.refreshRemotePermissions()
				} else if i == BrowserSettingsTab {
					app.refreshChromeProfiles()
				}
			}
		}
	})
}

// generalSettings is how Miya itself looks, speaks and keeps current.
func (app *App) generalSettings() {
	rows := []func(){
		func() { widgets.LanguageSettings() },
		func() { app.appearanceSettings() },
	}
	if !app.Mobile {
		rows = append(rows,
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
	c := ui.Current()
	cc := app.C
	app.agentSettings()
	// TODO(mygo 1.0): permissionList no longer takes a context: give the key to the element it makes with .Key
	permissionList(tr("Default permissions for new conversations"),
		tr("Change them for the current conversation from the composer."),
		cc.SelectedPermissionPolicy(), cc.State().SetPermissionPolicy)
	// TODO(mygo 1.0): providerSettings no longer takes a context: give the key to the element it makes with .Key
	app.providerSettings()
	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
	widgets.TranslationSettings(c.Key("reply-translation"), func(agent string) []widgets.TranslationModel {
		var models []widgets.TranslationModel
		for _, m := range cc.AgentModels(agent) {
			if m.Value != "" {
				models = append(models, widgets.TranslationModel{Value: m.Value, Label: textutil.FirstNonEmpty(m.Label, m.Value)})
			}
		}
		return models
	})
}

// permissionList offers the permission policies as a single-choice list,
// the chosen one marked with a check at the trailing edge.
func permissionList(title, footnote, selected string, pick func(string)) {
	choices := permissionChoices()
	rows := make([]func(), 0, len(choices))
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, choice := range choices {
		choice := choice
		rows = append(rows, func() {
			b := ui.ButtonBase().Key(choice.value).Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(52), style.Align(style.Center), style.Gap(12), style.Padding(9, 14), style.Cursor(style.CursorPointer)).Label(choice.title)
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if b.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(widgets.Hover)
			}
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			b.Transition(widgets.HoverColors)
			titleColor := widgets.Ink
			if choice.value == "never" {
				titleColor = choice.color
			}
			b.Children(func() {
				widgets.Icon(choice.icon, 20, choice.color)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(choice.title).Style(style.FontSize(13), style.TextColor(titleColor))
					ui.Text(choice.detail).Style(style.FontSize(11), style.TextColor(widgets.Muted))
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
	app         *App
	ready       bool
	shown       bool
	logins      map[string]*AccountLoginUI
	loginCall   func(login.Request) (login.State, error)
	loginClient *svcclient.Client
	loginRemote bool
	loginDone   chan struct{}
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
		s.loginViews()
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
			ui.Text(tr("Use the sign-in controls above to connect your Codex account.")).Style(style.TextColor(widgets.Muted))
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
				ui.Text(tr("Updated at ")+data.Updated.Local().Format("15:04:05")).Style(style.FontSize(11), style.TextColor(widgets.Muted))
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
							// TODO(mygo 1.0): quotaBar no longer takes a context: give the key to the element it makes with .Key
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
							ui.Text(text).Style(style.FontSize(12), style.FontWeight(500))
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
			ui.Textf(tr("%.0f%% used · %.0f%% remaining"), used, 100-used).Style(style.FontSize(11), style.TextColor(widgets.Muted))
		})
		progressBar(used, color)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if w.ResetsAt != nil && *w.ResetsAt > 0 {
			ui.Text(tr("Resets: ")+time.Unix(*w.ResetsAt, 0).Local().Format("01-02 15:04")).Style(style.FontSize(11), style.TextColor(widgets.Muted))
		}
	})
}

func ResetCreditCard(data account.Display, action account.ResetAction, connected bool, ask, cancel, use func()) {
	c := ui.Current()
	summary := data.Limits.ResetCredits
	credit := summary.Next()
	retry := action.Attempt != nil && action.Attempt.Submitted && action.Attempt.Matches(data)
	widgets.SettingsCard().Gap(10).Children(func() {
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
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				if widgets.SmallButton(c.Key("ask"), label, disabled).Clicked() {
					ask()
				}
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
				ui.Text(account.ResetExpiryText(*credit)).Style(style.FontSize(11), style.TextColor(widgets.Muted))
				if credit.GrantedAt > 0 {
					ui.Text(tr("Received ")+time.Unix(credit.GrantedAt, 0).Local().Format("2006-01-02 15:04")).Style(style.FontSize(11), style.TextColor(widgets.Muted))
				}
			})
		} else if summary.AvailableCount > 0 {
			widgets.MutedText(tr("Reset card details unavailable. Refresh before using."))
		}
		if action.Confirming && action.Attempt.Matches(data) {
			label := tr("Confirm")
			if action.Attempt.Submitted {
				label = tr("Retry fetching result")
			}
			if action.Busy {
				label = tr("Using card…")
			}
			who := textutil.FirstNonEmpty(action.Attempt.Account.Email, tr("Current account"))
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			ui.Column().Key("confirm").Style(style.Padding(12), style.Gap(8), style.Background(widgets.Subtle), style.Radius(8)).Transition(widgets.Reveal).Children(func() {
				ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Text(tr("Use a reset card?")).Style(style.FontWeight(600), style.Grow(1))
					if widgets.SmallButton(c.Key("cancel"), tr("Cancel"), action.Busy).Clicked() {
						cancel()
					}
					if widgets.SmallButton(c.Key("use"), label, !connected || action.Busy || data.Refreshing).TextColor(widgets.Danger).Clicked() {
						use()
					}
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
	c := ui.Current()
	// TODO(mygo 1.0): ui.DialogBase takes a signal in 1.0, not a pointer: keep app.ProjectDialog in a *ui.Signal and pass it
	ui.DialogBase(&app.ProjectDialog, func(backdrop, box ui.Element) {
		widgets.DialogMotion(backdrop, box)
		// A light backdrop keeps the app legible behind the dialog.
		backdrop.Background(style.RGBA(0, 0, 0, 0.30))
		box.Width(520).MaxWidthPercent(90).Padding(24).Gap(16).Background(widgets.Panel).Border(1, widgets.Border).Radius(14).
			Shadow(0, 18, 48, 0, style.RGBA(0, 0, 0, 0.18)).TextColor(widgets.Ink)
		ui.Row().Style(style.Align(style.Center)).Children(func() {
			ui.Text(tr("Select project")).Style(style.FontSize(18), style.FontWeight(600), style.Grow(1))
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			if widgets.ToolButton(c.Key("close"), "x", tr("Close")).Clicked() {
				app.ProjectDialog = false
			}
		})
		widgets.MutedText(tr("Add a project name and choose its working folder."))
		ui.Field(tr("Project name"), func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep app.ProjectName in a *ui.Signal and pass it
			ui.TextInput(&app.ProjectName).Placeholder(tr("My project")).OnSubmit(func() {
				app.confirmProject()
			}).Key("name").AutoFocus()

		})
		ui.Field(tr("Project folder"), func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep app.ProjectPath in a *ui.Signal and pass it
				ui.TextInput(&app.ProjectPath).Placeholder("/path/to/project").OnSubmit(func() {
					app.confirmProject()
				}).Key("path").Style(style.Grow(1))

				ui.Button(tr("Browse…")).Key("browse").OnClick(func() {
					app.browseProject()
				})
			})
		}).Error(app.ProjectError)
		if app.projectBrowse {
			app.serverProjectFolders()
		}
		ui.Row().Style(style.Justify(style.End), style.Gap(8)).Children(func() {
			// TODO(mygo 1.0): this handler changes app.ProjectDialog, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(tr("Cancel")).Key("cancel").OnClick(func() {
				app.ProjectDialog = false
			})
			ui.PrimaryButton(tr("Select project")).Key("confirm").OnClick(func() {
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

// agentSettings shows the settings agents declare, without knowing them.
func (app *App) agentSettings() {
	c := ui.Current()
	if app.settingDrafts == nil {
		app.settingDrafts = map[string]string{}
	}
	// TODO(mygo 1.0): agentSwitches no longer takes a context: give the key to the element it makes with .Key
	app.agentSwitches()
	settings := app.C.AgentSettings()
	if len(settings) == 0 {
		return
	}
	rows := make([]func(), 0, len(settings))
	for _, s := range settings {
		s := s
		rows = append(rows, func() { app.agentSetting(s) })
	}
	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
	widgets.SettingsGroup(c.Key("agent-settings"), "", "", rows...)
}

// agentSwitches lists every agent, one row each, with whether its CLI is
// installed and a switch for offering it to new conversations.
func (app *App) agentSwitches() {
	c := ui.Current()
	// TODO(mygo 1.0): agentEnvironmentSettings no longer takes a context: give the key to the element it makes with .Key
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
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, a := range agents {
		a := a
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
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
					if widgets.SmallButton(c.Key("upgrade"), label, updating || info.Checking || (info.Install && info.Command == "")).Clicked() {
						app.C.UpgradeAgent(a.ID)
					}
				}
				on := a.Enabled
				// The last enabled agent stays on, so a conversation can start.
				// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
				// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if ui.Switch(&on).Key("on").Label(tr("Enable ") + a.Name).Disabled(a.Enabled && enabled <= 1).Style(style.NoShrink(true)).Changed() {
					app.C.SetAgentEnabled(a.ID, on)
				}
			})
		})
	}
	widgets.SettingsGroupActions(tr("Agents"),
		tr("Turn agents on or off for new conversations. Existing conversations keep their agent."),
		func() {
			if widgets.SmallButton(c.Key("recheck"), tr("Check again"), updating).Clicked() {
				app.C.RecheckAgents()
			}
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
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep draft in a *ui.Signal and pass it
			in := ui.TextInput(&draft).Placeholder(s.Placeholder).Key("input").Label(s.Title).Style(style.Grow(1), style.Font(widgets.MonoFont), style.FontSize(12))
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if in.Changed() {
				app.settingDrafts[s.ID] = draft
			}
			changed := strings.TrimSpace(draft) != current
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			save := ui.Button(tr("Save")).Key("save").Disabled(!changed).Clicked()
			// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
			if (save || in.Submitted()) && changed {
				s.Save(draft)
				delete(app.settingDrafts, s.ID)
			}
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
		before := i
		// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep i in a *ui.Signal and pass it
		ui.Segmented(&i, tr("Current window"), tr("New window")).Key("workspace-open-in").Label(title)
		if i != before {
			value := ""
			if i == 1 {
				value = "window"
			}
			prefs.Save(workspaceWindowPref, value)
		}
	})
}
