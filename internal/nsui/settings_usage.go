package nsui

import (
	"context"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/agent/quota"
	"miya/internal/chat/model"
	"miya/internal/nswidgets"
	"miya/internal/prefs"
	"miya/internal/usagestats"
)

func (d *desktopUsage) groups() []ui.SettingsGroup {
	agents := []ui.Option[string]{{Value: "", Label: tr("Automatic")}}
	for _, agent := range usageAgents() {
		agents = append(agents, ui.Option[string]{Value: agent, Label: quota.AgentName(agent)})
	}
	return []ui.SettingsGroup{
		{ID: "menu-bar", Title: tr("Menu bar"), Items: []ui.SettingsItem{
			{ID: "usage-tray", Title: tr("Menu bar usage"), Description: tr("Show subscription quota in the menu bar."), Control: settingsToggle("usage-tray", tr("Show menu bar usage"), func() bool { d.revision.Get(); return !d.hidden }, func(on bool) {
				d.hidden = !on
				v := "off"
				if on {
					v = "on"
				}
				prefs.Save("usageTray", v)
				d.changed()
			}, nil)},
			{ID: "usage-agent", Title: tr("Account to show"), Control: settingsSelect{TestID: "usage-agent", Label: tr("Tray account"), Options: agents, Value: func() string { d.revision.Get(); return d.agent }, OnChange: func(v string) { d.agent = v; prefs.Save("usageTrayAgent", v); d.changed() }}},
			{ID: "usage-icon", Title: tr("Icon"), Control: settingsSelect{TestID: "usage-icon", Label: tr("Tray icon"), Options: []ui.Option[string]{{Value: "miya", Label: "Miya"}, {Value: "agent", Label: tr("Agent")}}, Value: func() string {
				d.revision.Get()
				if d.agentIcon {
					return "agent"
				}
				return "miya"
			}, OnChange: func(v string) { d.agentIcon = v == "agent"; prefs.Save("usageTrayIcon", v); d.changed() }}},
		}},
		{ID: "usage-subscriptions", Title: tr("Quota"), Actions: []core.Node{settingsButton("usage-settings-refresh", tr("Refresh subscription quota"), func() { d.c.RefreshAccount(); d.refresh() }, func() bool { d.revision.Get(); return d.busy })}, Items: []ui.SettingsItem{{ID: "usage-readings", Content: core.Func(func(cx *core.Scope) core.Node {
			title, help := tr("Local subscriptions"), tr("Refreshes every 3 minutes using the Codex and Claude Code accounts signed in on this computer.")
			if d.c.RemoteHost() {
				title, help = tr("Server subscriptions"), tr("Refreshes every 3 minutes using the Codex and Claude Code accounts signed in on the server.")
			}
			nodes := []core.Node{settingsSectionTitle(title), settingsText(cx, func() string { return help })}
			for _, agent := range usageAgents() {
				nodes = append(nodes, d.subscriptionCard(cx, agent))
			}
			return settingsColumn(nodes...)
		})}}},
		{ID: "usage-stats", Title: tr("Usage statistics"), Items: []ui.SettingsItem{{ID: "usage-stats-body", Content: core.Func(usageStatsSection)}}},
	}
}

func usageStatsSection(cx *core.Scope) core.Node {
	report := core.NewSignalFunc(cx, usagestats.Report{}, nil)
	loaded := core.NewSignal(cx, false)
	scanning := core.NewSignal(cx, false)
	rng := core.NewSignal(cx, usagestats.Range30Days)

	scan := func() {
		if scanning.Get() {
			return
		}
		scanning.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			rep := usagestats.ScanLocal(ctx)
			cx.Post(func() {
				report.Set(rep)
				loaded.Set(true)
				scanning.Set(false)
			})
		}()
	}
	cx.Post(scan)

	colors := nswidgets.ColorsOf(cx)
	ranges := []ui.Option[usagestats.Range]{
		{Value: usagestats.Range7Days, Label: tr("Last 7 days")},
		{Value: usagestats.Range30Days, Label: tr("Last 30 days")},
		{Value: usagestats.Range90Days, Label: tr("Last 90 days")},
		{Value: usagestats.RangeAll, Label: tr("All time")},
	}
	return settingsColumn(
		settingsActions(
			ui.Select[usagestats.Range]{TestID: "usage-stats-range", Label: tr("Time range"), Options: ranges, Value: rng.Get, OnChange: rng.Set},
			settingsButton("usage-stats-refresh", tr("Refresh"), scan, scanning.Get),
		),
		core.Dynamic(func(cx *core.Scope) core.Node {
			if !loaded.Get() {
				return ui.Spinner{}
			}
			sum := report.Get().Filter(rng.Get(), "", time.Now())
			if sum.Total.TotalTokens() == 0 {
				return settingsText(cx, func() string { return tr("No local usage records found for this period.") })
			}
			kpi := func(label, val string) core.Node {
				return core.View{
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(110), Padding: core.All(10), CornerRadius: 10, BorderWidth: 1, Gap: 3},
					StyleFunc: func() core.Style {
						return core.Style{Background: colors.Panel(), BorderColor: colors.Line()}
					},
					Children: []core.Node{
						core.Text{Content: label, StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.Muted()} }},
						core.Text{Content: val, StyleFunc: func() core.Style { return core.Style{FontSize: 17, FontWeight: ui.Semibold, Color: colors.Ink()} }},
					},
				}
			}
			kpis := core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: []core.Node{
				kpi(tr("Total tokens"), formatCompactTokens(sum.Total.TotalTokens())),
				kpi(tr("Estimated cost"), fmt.Sprintf("$%.2f", sum.Total.CostUSD)),
				kpi(tr("Cache hit rate"), fmt.Sprintf("%.0f%%", sum.Total.CacheHitRate()*100)),
				kpi(tr("Active days"), fmt.Sprintf("%d", sum.ActiveDays)),
			}}
			nodes := []core.Node{kpis}
			if len(sum.Agents) > 0 {
				var rows []core.Node
				for _, a := range sum.Agents {
					rows = append(rows, ui.FormRow{
						Title:  model.AgentName(a.Agent),
						Detail: fmt.Sprintf("%s · $%.2f", formatCompactTokens(a.Counts.TotalTokens()), a.Counts.CostUSD),
					})
				}
				nodes = append(nodes, settingsSectionTitle(tr("By agent")), ui.FormSection{Children: rows})
			}
			if len(sum.Models) > 0 {
				var rows []core.Node
				limit := min(len(sum.Models), 8)
				for _, m := range sum.Models[:limit] {
					rows = append(rows, ui.FormRow{
						Title:  m.Model,
						Detail: fmt.Sprintf("%s · $%.2f", formatCompactTokens(m.Counts.TotalTokens()), m.Counts.CostUSD),
					})
				}
				nodes = append(nodes, settingsSectionTitle(tr("By model")), ui.FormSection{Children: rows})
			}
			return settingsColumn(nodes...)
		}),
	)
}

func formatCompactTokens(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d", n)
	}
}
