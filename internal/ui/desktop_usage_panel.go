package desktopui

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentmeta "miya/internal/agent/catalog"
	agentusage "miya/internal/agent/quota"
	"miya/internal/textutil"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

const UsagePanelWidth, UsagePanelHeader, UsagePanelFooter = 320, 54, 44

func (d *DesktopUsage) readingsForAgent(agent string) []agentusage.Reading {
	var out []agentusage.Reading
	for _, r := range d.Readings {
		if r.Agent == agent {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return []agentusage.Reading{{Agent: agent}}
	}
	return out
}

func (d *DesktopUsage) reading(agent string) agentusage.Reading {
	return d.readingsForAgent(agent)[0]
}

func usageProfileHeaders(readings []agentusage.Reading) bool {
	if len(readings) == 1 && agentmeta.UsageFor(readings[0].Agent).UsageAccountHeader {
		r := readings[0]
		return r.ProfileName != "" || r.Account != "" || r.Plan != ""
	}
	return len(readings) > 1
}

func usageReadingLabel(r agentusage.Reading) string {
	if r.ProfileName == "" && r.ProfileID == "" && agentmeta.UsageFor(r.Agent).UsageAccountHeader {
		return agentusage.AgentName(r.Agent)
	}
	return textutil.FirstNonEmpty(strings.TrimSpace(r.ProfileName), strings.TrimSpace(r.Account), strings.TrimSpace(r.ProfileID), agentusage.AgentName(r.Agent))
}

func latestUsageReading(readings []agentusage.Reading) agentusage.Reading {
	if len(readings) == 0 {
		return agentusage.Reading{}
	}
	best := readings[0]
	for _, r := range readings[1:] {
		if r.At.After(best.At) || (r.At.Equal(best.At) && len(r.Windows) > 0 && r.Error == "" && (len(best.Windows) == 0 || best.Error != "")) {
			best = r
		}
	}
	return best
}

func (app *App) usagePanelAgents() []string {
	if app.C == nil {
		return usageAgents()
	}
	enabled := app.C.EnabledAgents()
	var agents []string
	for _, provider := range agentmeta.Usage() {
		if slices.Contains(enabled, provider.ID) {
			agents = append(agents, provider.UsageID)
		}
	}
	return agents
}

func (d *DesktopUsage) selectedPanelAgent(agents []string) string {
	for _, candidate := range []string{d.PanelAgent, d.Prefs.Agent} {
		if slices.Contains(agents, candidate) {
			return candidate
		}
	}
	if len(agents) != 0 {
		return agents[0]
	}
	return ""
}

func (app *App) syncUsagePanelAgent() {
	d := app.Usage
	if selected := d.selectedPanelAgent(app.usagePanelAgents()); selected != d.PanelAgent {
		d.PanelAgent, d.ResetOpen = selected, false
	}
}

func (d *DesktopUsage) Height() int {
	agent := d.PanelAgent
	if agentmeta.UsageFor(agent).UsageReset && d.ResetOpen {
		return 304
	}
	readings := d.readingsForAgent(agent)
	height := UsagePanelHeader + UsagePanelFooter + 32
	multi := len(readings) > 1
	headers := usageProfileHeaders(readings)
	for idx, r := range readings {
		if idx > 0 {
			height += 18
		}
		if headers {
			height += 30
		}
		if len(r.Windows) == 0 {
			height += 72
		}
		limit, gap := min(3, len(r.Windows)), 18
		if headers {
			limit, gap = len(r.Windows), 12
		}
		if multi {
			limit = min(2, len(r.Windows))
		}
		for i, w := range r.Windows[:limit] {
			if i > 0 {
				height += gap
			}
			height += 42
			if w.Reset != "" || w.DurationMins > 0 && w.ResetsAt > 0 {
				height += 22
			}
		}
		if agentmeta.UsageFor(agent).UsageReset && d.showUsageResetSection(r) {
			if d.showResetControls(r) {
				height += 96
			} else {
				height += 40
			}
		}
	}
	if multi {
		return min(540, height)
	}
	return min(480, height)
}

func (app *App) closeUsagePanel() {
	if d := app.Usage; d != nil && d.panel != nil {
		d.panel.Close()
	}
}

func (app *App) toggleUsagePanel() {
	d := app.Usage
	if d == nil || d.closed || d.tray == nil {
		return
	}
	if d.panel != nil {
		app.closeUsagePanel()
		return
	}
	if d.rotationAgent != "" {
		d.PanelAgent = d.rotationAgent
	}
	app.syncUsagePanelAgent()
	if app.C != nil && !app.C.RemoteHost() && !d.Busy {
		if key := usageTargetsKey(usageTargetsFromProfiles(app.C.ProfileViews())); key != d.targetsKey {
			app.refreshUsage()
		}
	}
	d.panelHeight = d.Height()
	panel := mygo.NewFlyout(mygo.FlyoutOptions{
		Tray: d.tray, Placement: mygo.PlacementBottom, Gap: 6,
		Width: UsagePanelWidth, Height: d.panelHeight,
		Focusable: true, Popover: true, Shadow: true, Hidden: true,
		Content: ui.View(app.UsagePanelView),
	})
	d.panel = panel
	panel.SetTitle(tr("Miya Usage"))
	panel.OnClosed(func() {
		if d.panel == panel {
			d.panel, d.ResetOpen = nil, false
		}
	})
	panel.Show()
}

func (app *App) invalidateUsageViews() {
	if d := app.Usage; d != nil {
		app.syncUsagePanelAgent()
	}
	app.Bump()
	if w := uiruntime.CurrentWindow(); w != nil {
		w.Invalidate()
	}
	if d := app.Usage; d != nil && d.panel != nil {
		if h := d.Height(); h != d.panelHeight {
			d.panelHeight = h
			d.panel.SetContentSize(UsagePanelWidth, h)
		}
		d.panel.Invalidate()
	}
}

// In automatic mode the flyout must follow changes while it is open.
// A fixed SetTheme would pin the appearance from the first frame.
func (app *App) bindUsageTheme(c *ui.Context) {
	light, dark := widgets.DesktopTheme(false), widgets.DesktopTheme(true)
	apply := func(appearance string) {
		switch appearance {
		case "light":
			c.SetTheme(light)
		case "dark":
			c.SetTheme(dark)
		default:
			c.SetThemes(light, dark)
		}
	}
	apply(app.Appearance)
	ui.Watch(func() string {
		app.revSignal().Get()
		return app.Appearance
	}, func(next, _ string) { apply(next) })
}

func usageIconButton(glyph, label string) ui.Element {
	b := ui.ButtonBase().Style(s.Width(28), s.Height(28), s.Padding(0), s.Radius(6), s.Align(s.Center), s.Justify(s.Center)).Label(label).Tooltip(label)
	b.Style(s.Hover(s.Background(s.Palette.SurfaceHover)))
	b.Style(widgets.HoverColors)
	return b.Children(func() { widgets.Icon(glyph, 15, s.Palette.TextMuted) })
}

func (app *App) UsagePanelView() {
	c := ui.Current()
	widgets.UseInterfaceLanguage()
	d := app.Usage
	if d == nil {
		return
	}
	app.syncUsagePanelAgent()
	visibleAgents := ui.NewMemoFunc(func() []string {
		app.revSignal().Get()
		return app.usagePanelAgents()
	}, slices.Equal[[]string])
	app.bindUsageTheme(c)
	c.Root().Style(s.Background(s.Transparent))
	box := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.TextColor(s.Palette.Text), s.FontSize(widgets.TypeUI)).Label(tr("Usage panel"))
	solid := func() bool { return !c.Vibrancy().Get() || c.Preferences().ReduceTransparency }
	box.Style(s.When(solid, s.Background(s.Palette.Background)))
	if runtime.GOOS != "windows" {
		box.Style(s.When(solid, s.Radius(12), s.BorderWidth(1), s.BorderColor(s.Palette.Border)))
	}
	box.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(UsagePanelHeader), s.Padding(10, 12), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Dynamic(func() {
				agents := visibleAgents.Get()
				if len(agents) == 0 {
					return
				}
				chosen := ui.NewSignal(slices.Index(agents, d.selectedPanelAgent(agents)))
				tabs := ui.TabsBase(chosen)
				tabs.List.Style(s.Gap(4)).Children(func() {
					for _, agent := range agents {
						tab := tabs.Tab().Style(s.Height(30), s.Padding(0, 5), s.Gap(4), s.Radius(6), s.Align(s.Center)).
							Label(tr("View ") + agentusage.AgentName(agent) + tr(" usage"))
						tab.FocusRingColor(widgets.Accent).Style(
							s.TextColor(s.Palette.TextMuted),
							s.Hover(s.Background(s.Palette.SurfaceHover)),
							s.Checked(s.Background(widgets.NavigationSelection), s.TextColor(widgets.LinkInk)),
							widgets.HoverColors,
						).Children(func() {
							widgets.AgentIcon(agentmeta.UsageFor(agent).ID, 14)
							ui.Text(agentusage.AgentName(agent)).Style(s.FontSize(widgets.TypeMeta), s.FontWeight(500))
						})
					}
				})
				tabs.List.OnChange(func() {
					if i := chosen.Peek(); i >= 0 && i < len(agents) {
						d.PanelAgent = agents[i]
						app.invalidateUsageViews()
					}
				})
			})
			ui.Box().Style(s.Grow(1))
			usageIconButton("settings", tr("Account")).OnClick(func() {
				defer app.Bump()
				app.openAccountSettingsFromPanel()
			})
		})
		ui.DynamicOn(app.revSignal().Get, func(_ uint64) {
			agent := d.selectedPanelAgent(visibleAgents.Get())
			readings := d.readingsForAgent(agent)
			r := readings[0]
			headers := usageProfileHeaders(readings)
			// Another agent's usage crosses over the one shown.
			gap := float32(22)
			if headers {
				gap = 16
			}
			ui.ScrollView().Key("usage-"+agent).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(12, 18, 20, 18), s.Gap(gap)).Style(widgets.CrossFade).Children(func() {
				if agent == "" && !d.Busy {
					ui.Text(tr("Sign in to an agent")).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
					return
				}
				if agentmeta.UsageFor(agent).UsageReset && d.ResetOpen {
					app.usageResetConfirmation(d.resetReading)
					return
				}
				if !headers {
					if len(r.Windows) == 0 && !d.showUsageResetSection(r) {
						usagePanelEmpty(r, d.Busy)
					}
					for _, w := range r.Windows {
						usagePanelWindow(w)
					}
					if agentmeta.UsageFor(agent).UsageReset {
						app.usageResetSection(r, true)
					}
					return
				}
				for i, item := range readings {
					if i > 0 {
						ui.Box().Style(s.Width(s.Fill), s.Height(0.5), s.Background(s.Palette.Border))
					}
					ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
						label := usageReadingLabel(item)
						ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
							ui.Text(label).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(s.Palette.Text), s.NoShrink(true), s.MaxWidth(140), s.SingleLine(true), s.Ellipsis("…")).Tooltip(label)
							if acct := strings.TrimSpace(item.Account); acct != "" && !strings.EqualFold(acct, label) {
								ui.Text(acct).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).Tooltip(acct)
							} else {
								ui.Box().Style(s.Grow(1))
							}
							if item.Plan != "" {
								ui.Text(item.Plan).Style(s.FontSize(widgets.TypeCaption), s.FontWeight(500), s.TextColor(s.Palette.TextMuted), s.Padding(2, 6), s.Radius(4), s.Background(s.Palette.SurfaceHover), s.MaxWidth(90), s.NoShrink(true), s.SingleLine(true), s.Ellipsis("…")).Tooltip(item.Plan)
							}
						})
						if len(item.Windows) == 0 && !d.showUsageResetSection(item) {
							usagePanelEmpty(item, d.Busy)
						}
						for _, w := range item.Windows {
							usagePanelWindow(w)
						}
						if agentmeta.UsageFor(agent).UsageReset {
							app.usageResetSection(item, true)
						}
					})
				}
			})
			ui.Box().Style(s.Width(s.Fill), s.Height(0.5), s.Background(s.Palette.Border))
			statusReading := latestUsageReading(readings)
			ui.Row().Style(s.Width(s.Fill), s.Height(UsagePanelFooter), s.Padding(0, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
				if !headers && r.Plan != "" {
					ui.Text(r.Plan).Style(s.FontSize(widgets.TypeCaption), s.FontWeight(500), s.TextColor(s.Palette.TextMuted), s.Padding(3, 6), s.Radius(4), s.Background(s.Palette.SurfaceHover), s.MaxWidth(84), s.SingleLine(true), s.Ellipsis("…")).Tooltip(r.Plan)
				}
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					widgets.TimedView(nil, func(after func(time.Duration)) {
						ui.Text(UsagePanelStatus(statusReading, d.Busy, c.Now())).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"))
						after(time.Minute)
					})
				})
				usageIconButton("refresh", tr("Refresh usage")).Disabled(d.Busy).OnClick(func() {
					defer app.Bump()
					app.refreshUsage()
				})
			})
		})
	})
}

func usagePanelWindow(w agentusage.Window) {
	c := ui.Current()
	widgets.TimedView(nil, func(after func(time.Duration)) {
		elapsed, timed := agentusage.TimeProgress(w, c.Now())
		usageWindowContent(w, elapsed, timed)
		if timed && elapsed < 100 {
			after(time.Minute)
		}
	})
}

func usageWindowContent(w agentusage.Window, elapsed float64, timed bool) {
	color := s.Palette.Text
	if agentusage.RemainingUsage(w.Used) <= 20 {
		color = s.Palette.Warning
	}
	if agentusage.RemainingUsage(w.Used) == 0 {
		color = s.Palette.Danger
	}
	used := agentusage.Percent(w.Used)
	name := agentusage.WindowLabel(w.Name)
	reset := func() {
		ui.Text(w.Reset+tr(" reset")).Style(s.FontSize(widgets.TypeCaption), s.TextColor(s.Palette.TextMuted),
			s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), widgets.TabularNums).TooltipTruncated()
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Gap(6), s.Align(s.Center)).Children(func() {
			// Leave the full width below the bar for the pace comparison.
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(name).Style(s.FontSize(widgets.TypeMeta), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
				if timed && w.Reset != "" {
					reset()
				}
			})
			ui.Textf("%.0f%%", used).Label(fmt.Sprintf(tr("%.0f%% used"), used)).Style(s.FontSize(26), s.FontWeight(600), s.TextColor(color), s.NoShrink(true), widgets.TabularNums)
			ui.Text(tr("Used")).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(6), s.Radius(3), s.Overflow(s.Clip), s.Background(s.Palette.Border)).Label(tr("Quota progress ") + name).Children(func() {
			ui.Box().Style(s.Width(s.Percent(float32(used))), s.Height(s.Fill), s.Background(color), s.Radius(3))
			if timed {
				ui.Box().Style(s.Position(s.Absolute), s.Left(1), s.Right(1), s.Top(0), s.Height(6)).Children(func() {
					ui.Box().Style(s.Position(s.Absolute), s.Left(s.Percent(float32(elapsed))), s.Top(0), s.Width(2), s.Height(6), s.Background(s.Palette.Text), s.Shadow(s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 1, Color: s.Palette.Background})).Style(s.Translate(-1, 0)).
						Label(tr("Time progress ") + name).Tooltip(fmt.Sprintf(tr("%.0f%% of cycle elapsed"), elapsed))
				})
			}
		})
		if timed || w.Reset != "" {
			ui.Row().Style(s.Width(s.Fill), s.Height(16), s.Gap(6), s.Align(s.Center)).Children(func() {
				if timed {
					ui.Text(UsagePaceText(used, elapsed)).Style(s.FontSize(widgets.TypeCaption), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), widgets.TabularNums).
						Tooltip(tr("Reference usage at a steady pace over the billing cycle, not the actual request rate."))
				} else {
					reset()
				}
			})
		}
	})
}

func UsagePaceText(used, elapsed float64) string {
	pace := int(math.Round(elapsed))
	delta := int(math.Round(elapsed - used))
	if delta > 0 {
		return fmt.Sprintf(tr("Steady pace %d%% · %d points under"), pace, delta)
	}
	if delta < 0 {
		return fmt.Sprintf(tr("Steady pace %d%% · %d points over"), pace, -delta)
	}
	return fmt.Sprintf(tr("Steady pace %d%% · On pace"), pace)
}

func usagePanelEmpty(r agentusage.Reading, busy bool) {
	title, message := tr("No quota available"), tr("Refresh to read local accounts.")
	if r.Error != "" {
		message = tr(r.Error)
	}
	if busy {
		title = tr("Loading")
		if r.Agent != "" {
			message = tr("Checking ") + agentusage.AgentName(r.Agent) + tr(" account.")
		}
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			if busy {
				ui.Spinner().Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
			}
			ui.Text(title).Style(s.FontSize(13), s.FontWeight(500))
		})
		ui.Text(message).Style(s.Width(s.Fill), s.FontSize(12), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted))
	})
}

func UsagePanelStatus(r agentusage.Reading, busy bool, now time.Time) string {
	if busy {
		return tr("Updating")
	}
	if r.At.IsZero() {
		return tr("Not updated yet")
	}
	checked := r.Error != "" || len(r.Windows) == 0
	if now.Sub(r.At) < time.Minute {
		if checked {
			return tr("Checked just now")
		}
		return tr("Updated just now")
	}
	action := tr("Updated")
	if checked {
		action = tr("Checked")
	}
	format := "15:04"
	if y, m, d := r.At.Local().Date(); y != now.Year() || m != now.Month() || d != now.Day() {
		format = "01-02 15:04"
	}
	return r.At.Local().Format(format) + " " + action
}
