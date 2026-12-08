package desktopui

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentmeta "miya/internal/agent/catalog"
	agentusage "miya/internal/agent/quota"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

const UsagePanelWidth, UsagePanelHeader, UsagePanelFooter = 320, 54, 44

func (d *DesktopUsage) reading(agent string) agentusage.Reading {
	for _, r := range d.Readings {
		if r.Agent == agent {
			return r
		}
	}
	return agentusage.Reading{Agent: agent}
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
	r := d.reading(agent)
	height := UsagePanelHeader + UsagePanelFooter + 32
	if len(r.Windows) == 0 {
		height += 72
	}
	for i, w := range r.Windows[:min(3, len(r.Windows))] {
		if i > 0 {
			height += 22
		}
		height += 42
		if w.Reset != "" || w.DurationMins > 0 && w.ResetsAt > 0 {
			height += 22
		}
	}
	if agentmeta.UsageFor(agent).UsageReset && (r.Resets != nil || d.resetMessage != "") {
		height += 96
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

// The tray has its own theme so drawing it cannot change the main window's
// shared palette. System material supplies the background on macOS.
func (app *App) usageTheme() (*ui.Theme, widgets.DesktopPalette) {
	c := ui.Current()
	dark := c.Theme().Dark
	if app.Appearance != "" {
		dark = app.Appearance == "dark"
	}
	t, p := *ui.LightTheme(), widgets.DesktopLight
	if dark {
		t, p = *ui.DarkTheme(), widgets.DesktopDark
		p.Muted = s.Hex("#9b9ba2")
	} else {
		p.Muted = s.Hex("#6d6d72")
	}
	t.Background, t.Surface, t.SurfaceHover, t.Border = p.Canvas, p.Subtle, p.Hover, p.Line
	t.Text, t.TextMuted, t.Danger = p.Ink, p.Muted, p.Danger
	t.Accent, t.AccentText, t.FontSize = p.Ink, p.Canvas, 13
	return &t, p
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
	t, p := app.usageTheme()
	c.SetTheme(t)
	ui.Watch(widgets.SystemDarkSignal.Get, func(_, _ bool) { theme, _ := app.usageTheme(); c.SetTheme(theme) })
	c.Root().Style(s.Background(s.Transparent))
	box := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.TextColor(t.Text), s.FontSize(13)).Label(tr("Usage panel"))
	if !c.Vibrancy().Get() {
		box.Style(s.Background(t.Background))
		if runtime.GOOS != "windows" {
			box.Style(s.Radius(12)).Style(s.BorderWidth(1), s.BorderColor(t.Border))
		}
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
					for i, agent := range agents {
						tab := tabs.Tab().Style(s.Height(30), s.Padding(0, 5), s.Gap(4), s.Radius(6), s.Align(s.Center)).
							Label(tr("View ") + agentusage.AgentName(agent) + tr(" usage"))
						selected := func() bool { return chosen.Get() == i }
						tab.Style(s.Hover(s.Background(t.Surface)), s.When(selected, s.Background(t.SurfaceHover)))
						tab.Children(func() {
							widgets.AgentIcon(agentmeta.UsageFor(agent).ID, 14)
							ui.Text(agentusage.AgentName(agent)).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(func() s.Color {
								if selected() {
									return t.Text
								}
								return t.TextMuted
							}))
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
			r := d.reading(agent)
			// Another agent's usage crosses over the one shown.
			ui.ScrollView().Key("usage-"+agent).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(12, 18, 20, 18), s.Gap(22)).Style(widgets.CrossFade).Children(func() {
				if agent == "" && !d.Busy {
					ui.Text(tr("Sign in to an agent")).Style(s.FontSize(13), s.TextColor(t.TextMuted))
					return
				}
				if agentmeta.UsageFor(agent).UsageReset && d.ResetOpen {
					app.usageResetConfirmation(r)
					return
				}
				if len(r.Windows) == 0 && r.Resets == nil {
					usagePanelEmpty(r, d.Busy)
				}
				for _, w := range r.Windows {
					usagePanelWindow(w, p)
				}
				if agentmeta.UsageFor(agent).UsageReset {
					app.usageResetSection(r, true)
				}
			})
			ui.Box().Style(s.Width(s.Fill), s.Height(0.5), s.Background(t.Border))
			ui.Row().Style(s.Width(s.Fill), s.Height(UsagePanelFooter), s.Padding(0, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
				if r.Plan != "" {
					ui.Text(r.Plan).Style(s.FontSize(10), s.FontWeight(500), s.TextColor(t.TextMuted), s.Padding(3, 6), s.Radius(4), s.Background(t.SurfaceHover), s.MaxWidth(84), s.SingleLine(true), s.Ellipsis("…")).Tooltip(r.Plan)
				}
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					widgets.TimedView(nil, func(after func(time.Duration)) {
						ui.Text(UsagePanelStatus(r, d.Busy, c.Now())).Style(s.FontSize(11), s.TextColor(t.TextMuted), s.SingleLine(true), s.Ellipsis("…"))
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

func usagePanelWindow(w agentusage.Window, p widgets.DesktopPalette) {
	c := ui.Current()
	widgets.TimedView(nil, func(after func(time.Duration)) {
		elapsed, timed := agentusage.TimeProgress(w, c.Now())
		usageWindowContent(w, p, elapsed, timed)
		if timed && elapsed < 100 {
			after(time.Minute)
		}
	})
}

func usageWindowContent(w agentusage.Window, p widgets.DesktopPalette, elapsed float64, timed bool) {
	color := p.Ink
	if agentusage.RemainingUsage(w.Used) <= 20 {
		color = p.WarnInk
	}
	if agentusage.RemainingUsage(w.Used) == 0 {
		color = p.Danger
	}
	used := agentusage.Percent(w.Used)
	name := agentusage.WindowLabel(w.Name)
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(name).Style(s.FontSize(12), s.TextColor(p.Muted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).Tooltip(name)
			ui.Textf("%.0f%%", used).Label(fmt.Sprintf(tr("%.0f%% used"), used)).Style(s.FontSize(26), s.FontWeight(600), s.TextColor(color), s.NoShrink(true))
			ui.Text(tr("Used")).Style(s.FontSize(11), s.TextColor(p.Muted), s.NoShrink(true))
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(6), s.Radius(3), s.Overflow(s.Clip), s.Background(p.Line)).Label(tr("Quota progress ") + name).Children(func() {
			ui.Box().Style(s.Width(s.Percent(float32(used))), s.Height(s.Fill), s.Background(color), s.Radius(3))
			if timed {
				ui.Box().Style(s.Position(s.Absolute), s.Left(1), s.Right(1), s.Top(0), s.Height(6)).Children(func() {
					ui.Box().Style(s.Position(s.Absolute), s.Left(s.Percent(float32(elapsed))), s.Top(0), s.Width(2), s.Height(6), s.Background(p.Ink), s.Shadow(s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 1, Color: p.Canvas})).Style(s.Translate(-1, 0)).
						Label(tr("Time progress ") + name).Tooltip(fmt.Sprintf(tr("%.0f%% of cycle elapsed"), elapsed))
				})
			}
		})
		if timed || w.Reset != "" {
			ui.Row().Style(s.Width(s.Fill), s.Height(16), s.Gap(6), s.Align(s.Center)).Children(func() {
				if timed {
					ui.Text(UsagePaceText(used, elapsed)).Style(s.FontSize(10), s.TextColor(p.Muted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).
						Tooltip(tr("Reference usage at a steady pace over the billing cycle, not the actual request rate."))
				}
				if w.Reset != "" {
					ui.Text(w.Reset+tr(" reset")).Style(s.FontSize(10), s.TextColor(p.Muted), s.NoShrink(true), s.SingleLine(true)).Tooltip(w.Reset + tr(" reset"))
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
	action := tr("Updated")
	if r.Error != "" || len(r.Windows) == 0 {
		action = tr("Checked")
	}
	if now.Sub(r.At) < time.Minute {
		return action + " just now"
	}
	format := "15:04"
	if y, m, d := r.At.Local().Date(); y != now.Year() || m != now.Month() || d != now.Day() {
		format = "01-02 15:04"
	}
	return r.At.Local().Format(format) + " " + action
}
