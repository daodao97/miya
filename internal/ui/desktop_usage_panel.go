package desktopui

import (
	"fmt"
	"math"
	"runtime"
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

func (d *DesktopUsage) Height() int {
	if agentmeta.UsageFor(d.PanelAgent).UsageReset && d.ResetOpen {
		return 304
	}
	r := d.reading(d.PanelAgent)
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
	if agentmeta.UsageFor(d.PanelAgent).UsageReset && (r.Resets != nil || d.resetMessage != "") {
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
	} else if d.PanelAgent == "" {
		d.PanelAgent = d.Prefs.Agent
		if r := agentusage.SelectedUsage(d.Readings, d.Prefs.Agent); r != nil {
			d.PanelAgent = r.Agent
		}
		if d.PanelAgent == "" {
			d.PanelAgent = agentmeta.Usage()[0].UsageID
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
	app.Bump()
	if w := uiruntime.CurrentWindow(); w != nil {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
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
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	// TODO(mygo 1.0): IsDisabled is gone: a drawing reads p.Disabled(), true while the element or one it is inside is disabled
	b.Style(s.Hover(s.Background(s.Palette.SurfaceHover)))
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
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
	if d.PanelAgent == "" {
		d.PanelAgent = agentmeta.Usage()[0].UsageID
	}
	t, p := app.usageTheme()
	c.SetTheme(t)
	ui.Watch(widgets.SystemDarkSignal.Get, func(_, _ bool) { theme, _ := app.usageTheme(); c.SetTheme(theme) })
	c.Root().Style(s.Background(s.Transparent))
	// TODO(mygo 1.0): after(d) asked for a frame later; after(d, fn) runs fn then (returning a cancel func): change state in fn
	// TODO(mygo 1.0): .TextColor(t.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	box := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.TextColor(t.Text), s.FontSize(13)).Label(tr("Usage panel"))
	// TODO(mygo 1.0): c.Vibrancy() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	if !c.Vibrancy().Get() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		box.Style(s.Background(t.Background))
		if runtime.GOOS != "windows" {
			// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			box.Style(s.Radius(12)).Style(s.BorderWidth(1), s.BorderColor(t.Border))
		}
	}
	box.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(UsagePanelHeader), s.Padding(10, 12), s.Gap(6), s.Align(s.Center)).Children(func() {
			agents, selected := usageAgents(), 0
			for i, id := range agents {
				if id == d.PanelAgent {
					selected = i
				}
			}
			// TODO(mygo 1.0): ui.TabsBase takes a signal in 1.0, not a pointer: keep selected in a *ui.Signal and pass it
			chosen := ui.NewSignal(selected)
			tabs := ui.TabsBase(chosen)
			tabs.List.Style(s.Gap(4)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for i, agent := range agents {
					// TODO(mygo 1.0): .Tab() takes no index in 1.0: the first call makes tab 0, the next tab 1, so call it in their order (it was i)
					// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
					tab := tabs.Tab().Style(s.Height(30)).Style(s.Padding(0, 5)).Style(s.Gap(4)).Style(s.Radius(6)).Style(s.Align(s.Center)).Label(tr("View ") + agentusage.AgentName(agent) + tr(" usage"))
					color := func() s.Color {
						if chosen.Get() == i {
							return t.Text
						}
						return t.TextMuted
					}
					tab.Style(s.Hover(s.Background(t.Surface)), s.When(func() bool { return chosen.Get() == i }, s.Background(t.SurfaceHover)))
					tab.Children(func() {
						widgets.AgentIcon(agentmeta.UsageFor(agent).ID, 14)
						// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(agentusage.AgentName(agent)).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(color))
					})
				}
			})
			tabs.List.OnChange(func() {
				d.PanelAgent = agents[chosen.Peek()]
				app.invalidateUsageViews()
			})
			ui.Box().Style(s.Grow(1))
			usageIconButton("settings", tr("Account")).OnClick(func() {
				defer app.Bump()
				app.openAccountSettingsFromPanel()
			})
		})
		ui.DynamicOn(app.revSignal().Get, func(_ uint64) {
			r := d.reading(d.PanelAgent)
			// Another agent's usage crosses over the one shown.
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			ui.ScrollView().Key("usage-"+d.PanelAgent).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(12, 18, 20, 18), s.Gap(22)).Style(widgets.CrossFade).Children(func() {
				if agentmeta.UsageFor(d.PanelAgent).UsageReset && d.ResetOpen {
					app.usageResetConfirmation(r)
					return
				}
				if len(r.Windows) == 0 && r.Resets == nil {
					usagePanelEmpty(r, d.Busy)
				}
				for _, w := range r.Windows {
					usagePanelWindow(w, p)
				}
				if agentmeta.UsageFor(d.PanelAgent).UsageReset {
					app.usageResetSection(r, true)
				}
			})
			// TODO(mygo 1.0): .Background(t.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(s.Fill), s.Height(0.5), s.Background(t.Border))
			ui.Row().Style(s.Width(s.Fill), s.Height(UsagePanelFooter), s.Padding(0, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if r.Plan != "" {
					// TODO(mygo 1.0): .TextColor(t.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Background(t.SurfaceHover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(r.Plan).Style(s.FontSize(10), s.FontWeight(500), s.TextColor(t.TextMuted), s.Padding(3, 6), s.Radius(4), s.Background(t.SurfaceHover), s.MaxWidth(84), s.SingleLine(true), s.Ellipsis("…")).Tooltip(r.Plan)
				}
				// TODO(mygo 1.0): .TextColor(t.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
	color := p.Ink
	if agentusage.RemainingUsage(w.Used) <= 20 {
		color = p.WarnInk
	}
	if agentusage.RemainingUsage(w.Used) == 0 {
		color = p.Danger
	}
	elapsed, timed := agentusage.TimeProgress(w, c.Now())
	used := agentusage.Percent(w.Used)
	name := agentusage.WindowLabel(w.Name)
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Gap(6), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(name).Style(s.FontSize(12), s.TextColor(p.Muted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).Tooltip(name)
			// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%.0f%%", used).Label(fmt.Sprintf(tr("%.0f%% used"), used)).Style(s.FontSize(26), s.FontWeight(600), s.TextColor(color), s.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Used")).Style(s.FontSize(11), s.TextColor(p.Muted), s.NoShrink(true))
		})
		// TODO(mygo 1.0): .Background(p.Line) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(s.Fill), s.Height(6), s.Radius(3), s.Overflow(s.Clip), s.Background(p.Line)).Label(tr("Quota progress ") + name).Children(func() {
			// TODO(mygo 1.0): .WidthPercent(float32(used)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.WidthPercent(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(s.Percent(float32(used))), s.Height(s.Fill), s.Background(color), s.Radius(3))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if timed {
				ui.Box().Style(s.Position(s.Absolute), s.Left(1), s.Right(1), s.Top(0), s.Height(6)).Children(func() {
					// TODO(mygo 1.0): .LeftPercent(float32(elapsed)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.LeftPercent(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Background(p.Ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Shadow(p.Canvas) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Shadow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
					ui.Box().Style(s.Position(s.Absolute), s.Left(s.Percent(float32(elapsed))), s.Top(0), s.Width(2), s.Height(6), s.Background(p.Ink), s.Shadow(s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 1, Color: p.Canvas})).Style(s.Translate(-1, 0)).
						Label(tr("Time progress ") + name).Tooltip(fmt.Sprintf(tr("%.0f%% of cycle elapsed"), elapsed))
				})
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if timed || w.Reset != "" {
			ui.Row().Style(s.Width(s.Fill), s.Height(16), s.Gap(6), s.Align(s.Center)).Children(func() {
				if timed {
					// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(UsagePaceText(used, elapsed)).Style(s.FontSize(10), s.TextColor(p.Muted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).
						Tooltip(tr("Reference usage at a steady pace over the billing cycle, not the actual request rate."))
				}
				if w.Reset != "" {
					// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
	title, message := tr("No usage data"), tr("Refresh to read local accounts.")
	if r.Error != "" {
		title, message = tr("Failed to load"), tr(r.Error)
	}
	if busy {
		title, message = tr("Loading"), tr("Checking ")+agentusage.AgentName(r.Agent)+tr(" account.")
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
