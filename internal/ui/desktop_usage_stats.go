package desktopui

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
	"miya/internal/usagestats"
	"miya/internal/widgets"
)

const (
	usageHeatmapCost   = "cost"
	usageHeatmapTokens = "tokens"

	usageSortCost   = "cost"
	usageSortTokens = "tokens"
	usageSortCache  = "cache"
)

type heatmapGeometry struct {
	gridX, gridY float32
	cell, gap    float32
	weeks        int
	startDate    time.Time
	today        time.Time
}

func (g heatmapGeometry) hitTest(x, y float32) string {
	if g.weeks <= 0 || g.cell <= 0 {
		return ""
	}
	pitch := g.cell + g.gap
	dx := x - g.gridX
	dy := y - g.gridY
	if dx < 0 || dy < 0 {
		return ""
	}
	col := int(dx / pitch)
	row := int(dy / pitch)
	if col < 0 || col >= g.weeks || row < 0 || row >= 7 {
		return ""
	}
	// Ignore clicks inside the inter-cell gutter.
	if dx-float32(col)*pitch > g.cell || dy-float32(row)*pitch > g.cell {
		return ""
	}
	day := g.startDate.AddDate(0, 0, col*7+row)
	if day.After(g.today) {
		return ""
	}
	return day.Format("2006-01-02")
}

type usageStatsUI struct {
	Report        *usagestats.Report
	Busy          bool
	Err           string
	LoadedAt      time.Time
	Range         usagestats.Range
	AgentFilter   string
	HeatmapMetric string
	SortBy        string
	Now           func() time.Time

	hoveredDate  *ui.Signal[string]
	selectedDate *ui.Signal[string]
	geo          heatmapGeometry
	generation   uint64
}

func (app *App) ensureUsageStats() *usageStatsUI {
	if app.UsageStats == nil {
		app.UsageStats = &usageStatsUI{
			Range:         usagestats.Range30Days,
			HeatmapMetric: usageHeatmapCost,
			SortBy:        usageSortCost,
		}
	}
	st := app.UsageStats
	if st.Range == "" {
		st.Range = usagestats.Range30Days
	}
	if st.HeatmapMetric == "" {
		st.HeatmapMetric = usageHeatmapCost
	}
	if st.SortBy == "" {
		st.SortBy = usageSortCost
	}
	if st.hoveredDate == nil {
		st.hoveredDate = ui.NewSignal("")
	}
	if st.selectedDate == nil {
		st.selectedDate = ui.NewSignal("")
	}
	return st
}

// SetUsageStatsReport installs a precomputed usage report (used by tests and snapshots).
func (app *App) SetUsageStatsReport(report usagestats.Report, now time.Time) {
	st := app.ensureUsageStats()
	st.generation++
	st.Report = &report
	st.LoadedAt = time.Now()
	st.Busy = false
	st.Err = ""
	if !now.IsZero() {
		fixed := now
		st.Now = func() time.Time { return fixed }
	}
	app.Bump()
}

// Warm the local pane after the desktop window opens. Existing snapshots only
// need a small read here. Build the first one before the user visits Settings.
func (app *App) preloadUsageStats() {
	if app.UsageStats == nil && (app.C == nil || !app.C.RemoteHost()) {
		app.ensureUsageStatsLoaded(false)
	}
}

func (app *App) ensureUsageStatsLoaded(force bool) {
	st := app.ensureUsageStats()
	if st.Busy {
		return
	}
	if !force && st.Report != nil {
		if age := time.Since(st.LoadedAt); age >= 0 && age < time.Minute {
			return
		}
	}
	restore := st.Report == nil && !force
	st.Busy = true
	st.Err = ""
	st.generation++
	gen := st.generation
	app.Bump()

	ctx := context.Background()
	dispatch := uiruntime.RunOnMain
	remote := app.C != nil && app.C.RemoteHost()
	var cl *svcclient.Client
	if app.C != nil {
		dispatch = app.C.Dispatch
		state := app.C.State()
		if state.Ctx != nil {
			ctx = state.Ctx
		}
		cl = state.Remote
	}

	go func() {
		var report usagestats.Report
		var cached bool
		var err error
		if remote {
			err = cl.Call("host", svcproto.HostRequest{Action: "usage-stats"}, &report)
		} else {
			src := usagestats.DefaultSources()
			if restore {
				report, cached = src.CachedReport()
			}
			if !cached {
				// A large first scan can take longer than a request timeout.
				// Let it finish for the lifetime of this workspace.
				report = usagestats.Scan(ctx, src)
				err = ctx.Err()
			}
		}
		dispatch(func() {
			if app.UsageStats != st || st.generation != gen {
				return
			}
			st.Busy = false
			if err != nil {
				st.Err = err.Error()
			} else {
				st.Report = &report
				st.LoadedAt = time.Now()
				if cached {
					st.LoadedAt = report.GeneratedAt
					// The pane may have opened while the snapshot was loading.
					// Keep it visible while checking for changes, if due.
					if app.SettingsTab == UsageSettingsTab {
						app.ensureUsageStatsLoaded(false)
					}
				}
			}
			app.Bump()
		})
	}()
}

func (app *App) usageStatsView() {
	st := app.ensureUsageStats()
	if st.Report == nil && !st.Busy && st.Err == "" {
		app.ensureUsageStatsLoaded(false)
	}
	now := time.Now()
	if st.Now != nil {
		now = st.Now()
	}

	subtitle := tr("Token usage, estimated API cost, and prompt cache efficiency from local agent logs.")
	if app.C != nil && app.C.RemoteHost() {
		subtitle = tr("Token usage, estimated API cost, and prompt cache efficiency from server agent logs.")
	}

	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(20)).Children(func() {
		widgets.SettingsHeader(tr("Usage"), subtitle, func() {
			label := tr("Refresh")
			if st.Busy {
				label = tr("Scanning…")
			}
			widgets.SmallButton(label, st.Busy).Key("usage-stats-refresh").OnClick(func() {
				app.ensureUsageStatsLoaded(true)
			})
		})

		if st.Err != "" && st.Report == nil {
			widgets.SettingsCard().Children(func() {
				ui.Text(tr("Could not read usage statistics.")).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(widgets.Ink))
				ui.Text(st.Err).Style(s.FontSize(12), s.TextColor(widgets.Muted))
			})
			return
		}

		if st.Report == nil {
			widgets.SettingsCard().Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Spinner()
					ui.Text(tr("Scanning agent session logs…")).Style(s.FontSize(13), s.TextColor(widgets.Muted))
				})
			})
			return
		}

		sum := st.Report.Filter(st.Range, st.AgentFilter, now)
		// If the active agent filter no longer exists in the report, reset to all.
		if st.AgentFilter != "" && !containsString(sum.AvailableAgent, st.AgentFilter) {
			st.AgentFilter = ""
			sum = st.Report.Filter(st.Range, "", now)
		}

		// Filter bar: time range + agent filter.
		app.usageFilterBar(st, sum)

		if st.Err != "" {
			ui.Text(st.Err).Style(s.FontSize(11), s.TextColor(widgets.WarnInk), s.Padding(0, 2, 0, 2))
		}

		if len(sum.HeatmapDays) == 0 && sum.Total.Requests == 0 {
			widgets.SettingsCard().Children(func() {
				ui.Text(tr("No token usage recorded yet.")).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(widgets.Ink))
				ui.Text(tr("Start a conversation with Codex, Claude Code, Pi, or Antigravity to see usage breakdown, cache hit rate, and daily activity here.")).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.LineHeight(1.5))
			})
			return
		}

		// Hero KPI summary card.
		app.usageKPICard(sum)

		// Daily activity heatmap card.
		app.usageHeatmapCard(st, sum, now)

		// Model usage breakdown.
		app.usageModelGroup(st, sum)

		// Agent distribution breakdown.
		if len(sum.Agents) > 0 {
			app.usageAgentGroup(sum)
		}
	})
}

func (app *App) usageFilterBar(st *usageStatsUI, sum usagestats.Summary) {
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Wrap(true), s.Align(s.Center), s.Gap(10)).Children(func() {
		rangeOpts := []widgets.Option[usagestats.Range]{
			{Value: usagestats.Range7Days, Label: tr("7 days")},
			{Value: usagestats.Range30Days, Label: tr("30 days")},
			{Value: usagestats.Range90Days, Label: tr("90 days")},
			{Value: usagestats.RangeAll, Label: tr("All time")},
		}
		widgets.SegmentedOption("usage-range", st.Range, rangeOpts, func(el ui.Element) {
			el.Label(tr("Time range"))
		}, func(next usagestats.Range) {
			st.Range = next
			app.Bump()
		})
		ui.Spacer()
		if len(sum.AvailableAgent) > 1 {
			agentOpts := make([]widgets.Option[string], 0, len(sum.AvailableAgent)+1)
			agentOpts = append(agentOpts, widgets.Option[string]{Value: "", Label: tr("All agents")})
			for _, id := range sum.AvailableAgent {
				agentOpts = append(agentOpts, widgets.Option[string]{Value: id, Label: catalog.For(id).Name})
			}
			widgets.SelectOption("usage-agent-filter", st.AgentFilter, agentOpts, func(el ui.Element) {
				el.Label(tr("Agent filter"))
			}, func(next string) {
				st.AgentFilter = next
				st.selectedDate.Set("")
				app.Bump()
			})
		}
	})
}

func (app *App) usageKPICard(sum usagestats.Summary) {
	t := sum.Total
	costSub := tr("API equivalent")
	if t.CacheSavedUSD >= 0.01 {
		costSub = fmt.Sprintf(tr("Saved %s"), formatUSD(t.CacheSavedUSD))
	}
	tokenSub := fmt.Sprintf(tr("In %s · Out %s"), formatTokensCompact(t.TotalInput()), formatTokensCompact(t.OutputTokens))
	cacheRate := t.CacheHitRate() * 100
	cacheColor := widgets.Ink
	if cacheRate >= 60 {
		cacheColor = widgets.Success
	}
	cacheSub := fmt.Sprintf(tr("Hit %s"), formatTokensCompact(t.CacheReadTokens))
	daysVal := fmt.Sprintf(tr("%d days"), sum.ActiveDays)
	callsSub := fmt.Sprintf(tr("%s calls"), formatIntComma(t.Requests))

	widgets.SettingsCard().Style(s.Padding(14, 14), s.Gap(0)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Stretch), s.Gap(0)).Children(func() {
			usageKPICell(tr("Estimated cost"), formatUSD(t.CostUSD), costSub, widgets.Ink, false)
			usageKPIHairline()
			usageKPICell(tr("Total tokens"), formatTokensCompact(t.TotalTokens()), tokenSub, widgets.Ink, true)
			usageKPIHairline()
			usageKPICell(tr("Cache hit rate"), fmt.Sprintf("%.1f%%", cacheRate), cacheSub, cacheColor, true)
			usageKPIHairline()
			usageKPICell(tr("Active days"), daysVal, callsSub, widgets.Ink, true)
		})
	})
}

func usageKPIHairline() {
	ui.Box().Style(s.Width(1), s.Background(widgets.Line), s.Margin(2, 0, 2, 0), s.NoShrink(true))
}

func usageKPICell(label, value, sub string, valueColor s.Color, insetLeft bool) {
	padLeft := float32(0)
	if insetLeft {
		padLeft = 12
	}
	ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(0, 8, 0, padLeft), s.Gap(4)).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
		ui.Text(value).Style(s.FontSize(19), s.FontWeight(600), s.TextColor(valueColor), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"))
		ui.Text(sub).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"))
	})
}

func (app *App) usageHeatmapCard(st *usageStatsUI, sum usagestats.Summary, now time.Time) {
	localNow := now.In(time.Local)
	today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, time.Local)
	metric := st.HeatmapMetric

	widgets.SettingsCard().Style(s.Gap(10)).Children(func() {
		// Header row: title + metric toggle + intensity legend.
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(tr("Activity heatmap")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(widgets.Ink), s.Grow(1), s.MinWidth(0))
			metricOpts := []widgets.Option[string]{
				{Value: usageHeatmapCost, Label: tr("Cost")},
				{Value: usageHeatmapTokens, Label: tr("Tokens")},
			}
			widgets.SegmentedOption("usage-heatmap-metric", metric, metricOpts, func(el ui.Element) {
				el.Label(tr("Heatmap metric"))
			}, func(next string) {
				st.HeatmapMetric = next
				app.Bump()
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(3), s.NoShrink(true)).Children(func() {
				ui.Text(tr("Less")).Style(s.FontSize(10), s.TextColor(widgets.Muted))
				for idx, col := range []s.Color{widgets.Heat0, widgets.Heat1, widgets.Heat2, widgets.Heat3, widgets.Heat4} {
					ui.Box().Key(idx).Style(s.Width(10), s.Height(10), s.Radius(2), s.Background(col))
				}
				ui.Text(tr("More")).Style(s.FontSize(10), s.TextColor(widgets.Muted))
			})
		})

		// Interactive heatmap canvas.
		canvas := ui.Box().Key("usage-heatmap-canvas").Label(tr("Activity heatmap")).Style(s.Width(s.Fill), s.Height(130), s.Cursor(s.CursorPointer))
		canvas.OnPointerMove(func(x, y float32) {
			d := st.geo.hitTest(x, y)
			if st.hoveredDate.Peek() != d {
				st.hoveredDate.Set(d)
			}
		})
		canvas.OnHover(func(over bool) {
			if !over && st.hoveredDate.Peek() != "" {
				st.hoveredDate.Set("")
			}
		})
		canvas.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress {
				d := st.geo.hitTest(ev.X, ev.Y)
				if d == "" || st.selectedDate.Peek() == d {
					st.selectedDate.Set("")
				} else {
					st.selectedDate.Set(d)
				}
			}
		})
		ui.Effect(func() {
			_ = st.hoveredDate.Get()
			_ = st.selectedDate.Get()
			canvas.Repaint()
		})
		canvas.Draw(func(p *ui.Painter, r ui.Rect) {
			hovered := st.hoveredDate.Peek()
			selected := st.selectedDate.Peek()
			st.geo = drawUsageHeatmap(p, r, sum.HeatmapDays, today, metric, hovered, selected)
		})

		// Footer row: inspected day summary + streak/peak.
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Dynamic(func() {
				focus := st.hoveredDate.Get()
				if focus == "" {
					focus = st.selectedDate.Get()
				}
				if focus != "" {
					day, ok := sum.HeatmapDays[focus]
					if ok && (day.Counts.TotalTokens() > 0 || day.Counts.Requests > 0) {
						detail := fmt.Sprintf(
							tr("%s · %s · %s tokens · Cache %.1f%% · %s calls"),
							focus,
							formatUSD(day.Counts.CostUSD),
							formatTokensCompact(day.Counts.TotalTokens()),
							day.Counts.CacheHitRate()*100,
							formatIntComma(day.Counts.Requests),
						)
						ui.Text(detail).Style(s.FontSize(11), s.TextColor(widgets.Ink), s.FontFeatures("tnum"), s.Grow(1), s.MinWidth(0))
					} else {
						ui.Text(fmt.Sprintf(tr("%s · No activity"), focus)).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.FontFeatures("tnum"), s.Grow(1), s.MinWidth(0))
					}
					return
				}
				ui.Text(tr("Hover or click a day to inspect usage.")).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.Grow(1), s.MinWidth(0))
			})
			var meta []string
			if sum.CurrentStreak > 0 {
				meta = append(meta, fmt.Sprintf(tr("Streak %dd"), sum.CurrentStreak))
			}
			if sum.LongestStreak > sum.CurrentStreak && sum.LongestStreak > 1 {
				meta = append(meta, fmt.Sprintf(tr("Best %dd"), sum.LongestStreak))
			}
			if sum.PeakDay.Date != "" && sum.PeakDay.Counts.CostUSD > 0 {
				meta = append(meta, fmt.Sprintf(tr("Peak %s"), formatUSD(sum.PeakDay.Counts.CostUSD)))
			}
			if len(meta) > 0 {
				ui.Text(strings.Join(meta, " · ")).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.FontFeatures("tnum"), s.NoShrink(true))
			}
		})
	})
}

func heatmapMetricValue(d usagestats.DaySummary, metric string) float64 {
	if metric == usageHeatmapTokens {
		return float64(d.Counts.TotalTokens())
	}
	return d.Counts.CostUSD
}

func heatmapMonthLabel(m time.Month) string {
	names := [...]string{
		tr("Jan"), tr("Feb"), tr("Mar"), tr("Apr"), tr("May"), tr("Jun"),
		tr("Jul"), tr("Aug"), tr("Sep"), tr("Oct"), tr("Nov"), tr("Dec"),
	}
	if m >= time.January && m <= time.December {
		return names[m-1]
	}
	return ""
}

func drawUsageHeatmap(
	p *ui.Painter,
	r ui.Rect,
	days map[string]usagestats.DaySummary,
	today time.Time,
	metric string,
	hovered, selected string,
) heatmapGeometry {
	const (
		labelW     float32 = 28
		monthH     float32 = 16
		gap        float32 = 3
		targetCell float32 = 13
	)
	availW := r.W - labelW
	if availW < 120 {
		return heatmapGeometry{}
	}
	pitch := targetCell + gap
	weeks := int((availW + gap) / pitch)
	if weeks > 40 {
		weeks = 40
	}
	if weeks < 10 {
		weeks = 10
	}
	// Flush-right align the grid so its trailing edge lines up with the header legend and footer.
	cell := targetCell
	gridW := float32(weeks)*cell + float32(weeks-1)*gap
	gridX := maxFloat32(r.X+labelW, r.X+r.W-gridW)
	gridY := r.Y + monthH

	// Align startDate to Sunday so rows 0..6 are Sun..Sat.
	weekday := int(today.Weekday()) // 0=Sun..6=Sat
	thisSunday := today.AddDate(0, 0, -weekday)
	startDate := thisSunday.AddDate(0, 0, -(weeks-1)*7)

	// Find maximum value across the visible window for scaling.
	var maxVal float64
	for col := 0; col < weeks; col++ {
		for row := 0; row < 7; row++ {
			day := startDate.AddDate(0, 0, col*7+row)
			if day.After(today) {
				continue
			}
			if ds, ok := days[day.Format("2006-01-02")]; ok {
				if v := heatmapMetricValue(ds, metric); v > maxVal {
					maxVal = v
				}
			}
		}
	}

	// Draw month labels along the top.
	labelStyle := s.FontSize(10)
	var lastMonth time.Month
	lastLabelX := float32(-999)
	for col := 0; col < weeks; col++ {
		weekStart := startDate.AddDate(0, 0, col*7)
		m := weekStart.Month()
		if col == 0 {
			lastMonth = m
			// Only label the first column if the next week is still in the same month,
			// so a partial tail week doesn't crowd out the following full month's label.
			if weeks > 1 && startDate.AddDate(0, 0, 7).Month() != m {
				continue
			}
		} else if m == lastMonth {
			continue
		}
		x := gridX + float32(col)*pitch
		if x-lastLabelX >= 30 {
			if lbl := heatmapMonthLabel(m); lbl != "" {
				tl := p.ShapeText(lbl, labelStyle, 0)
				p.Text(tl, x, r.Y+1, widgets.Muted)
				lastLabelX = x
			}
		}
		lastMonth = m
	}

	// Draw weekday labels (Mon, Wed, Fri) on the left.
	weekdayLabels := []struct {
		row  int
		text string
	}{
		{1, tr("Mon")},
		{3, tr("Wed")},
		{5, tr("Fri")},
	}
	for _, wl := range weekdayLabels {
		tl := p.ShapeText(wl.text, labelStyle, 0)
		y := gridY + float32(wl.row)*pitch + (cell-11)/2
		p.Text(tl, r.X, y, widgets.Muted)
	}

	levels := [5]s.Color{widgets.Heat0, widgets.Heat1, widgets.Heat2, widgets.Heat3, widgets.Heat4}
	for col := 0; col < weeks; col++ {
		for row := 0; row < 7; row++ {
			day := startDate.AddDate(0, 0, col*7+row)
			if day.After(today) {
				continue
			}
			key := day.Format("2006-01-02")
			lvl := 0
			if ds, ok := days[key]; ok {
				if v := heatmapMetricValue(ds, metric); v > 0 && maxVal > 0 {
					// Square-root scale compresses extreme outlier days so normal active days remain distinguishable.
					ratio := math.Sqrt(v / maxVal)
					switch {
					case ratio >= 0.78:
						lvl = 4
					case ratio >= 0.52:
						lvl = 3
					case ratio >= 0.26:
						lvl = 2
					default:
						lvl = 1
					}
				}
			}
			cellRect := ui.Rect{
				X: gridX + float32(col)*pitch,
				Y: gridY + float32(row)*pitch,
				W: cell,
				H: cell,
			}
			p.Fill(cellRect, levels[lvl], 3)
			if key == hovered || key == selected {
				p.Border(cellRect, widgets.Ink, 1.5, 3)
			}
		}
	}

	return heatmapGeometry{
		gridX:     gridX,
		gridY:     gridY,
		cell:      cell,
		gap:       gap,
		weeks:     weeks,
		startDate: startDate,
		today:     today,
	}
}

func (app *App) usageModelGroup(st *usageStatsUI, sum usagestats.Summary) {
	models := append([]usagestats.ModelSummary(nil), sum.Models...)
	switch st.SortBy {
	case usageSortTokens:
		sort.Slice(models, func(i, j int) bool {
			if models[i].Counts.TotalTokens() != models[j].Counts.TotalTokens() {
				return models[i].Counts.TotalTokens() > models[j].Counts.TotalTokens()
			}
			return models[i].Model < models[j].Model
		})
	case usageSortCache:
		sort.Slice(models, func(i, j int) bool {
			ri, rj := models[i].Counts.CacheHitRate(), models[j].Counts.CacheHitRate()
			if ri != rj {
				return ri > rj
			}
			return models[i].Counts.CacheReadTokens > models[j].Counts.CacheReadTokens
		})
	default:
		sort.Slice(models, func(i, j int) bool {
			if models[i].Counts.CostUSD != models[j].Counts.CostUSD {
				return models[i].Counts.CostUSD > models[j].Counts.CostUSD
			}
			if models[i].Counts.TotalTokens() != models[j].Counts.TotalTokens() {
				return models[i].Counts.TotalTokens() > models[j].Counts.TotalTokens()
			}
			return models[i].Model < models[j].Model
		})
	}

	rows := make([]func(), 0, len(models))
	if len(models) == 0 {
		rows = append(rows, func() {
			ui.Text(tr("No model activity in the selected time range.")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
		})
	}
	for _, m := range models {
		m := m
		rows = append(rows, func() {
			app.usageModelRow(m, st.SortBy)
		})
	}

	footnote := tr("Estimated USD uses published API token rates and prompt cache discounts. Subscription plans are not billed per token.")
	if sum.UnpricedModels > 0 {
		footnote = tr("Estimated USD uses published API token rates and prompt cache discounts. Some custom models have no local rate table and show as —.")
	}

	widgets.SettingsGroupActions(tr("Usage by model"), footnote, func() {
		sortOpts := []widgets.Option[string]{
			{Value: usageSortCost, Label: tr("Cost")},
			{Value: usageSortTokens, Label: tr("Tokens")},
			{Value: usageSortCache, Label: tr("Cache")},
		}
		widgets.SegmentedOption("usage-model-sort", st.SortBy, sortOpts, func(el ui.Element) {
			el.Label(tr("Sort models by"))
		}, func(next string) {
			st.SortBy = next
			app.Bump()
		})
	}, rows...)
}

func (app *App) usageModelRow(m usagestats.ModelSummary, sortBy string) {
	costText := formatUSD(m.Counts.CostUSD)
	if !m.Priced && m.Counts.CostUSD == 0 {
		costText = "—"
	}
	share := m.CostShare
	barColor := widgets.Accent
	switch sortBy {
	case usageSortTokens:
		share = m.TokenShare
	case usageSortCache:
		share = m.Counts.CacheHitRate()
		barColor = widgets.Success
	}
	sharePct := math.Max(0, math.Min(100, share*100))

	cacheRate := m.Counts.CacheHitRate() * 100
	cacheColor := widgets.Muted
	if cacheRate >= 60 {
		cacheColor = widgets.Success
	}

	ui.Column().Key("model:"+m.Model).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(func() {
		// Top row: icon + model ID + cost + share.
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(8)).Children(func() {
			if m.PrimaryAgent != "" {
				widgets.AgentIcon(m.PrimaryAgent, 16)
			}
			ui.Text(m.Model).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(widgets.Ink), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
			if len(m.Agents) > 1 {
				var names []string
				for _, aid := range m.Agents {
					names = append(names, catalog.For(aid).Name)
				}
				badge(strings.Join(names, " · "))
			}
			ui.Spacer()
			ui.Text(costText).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(widgets.Ink), s.FontFeatures("tnum"), s.NoShrink(true))
			ui.Text(fmt.Sprintf("%.1f%%", sharePct)).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.FontFeatures("tnum"), s.MinWidth(42), s.TextAlign(s.End), s.NoShrink(true))
		})

		// Proportional bar.
		progressBar(sharePct, barColor)

		// Bottom row: token breakdown + cache hit rate + request count.
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
			parts := []string{
				fmt.Sprintf(tr("In %s"), formatTokensCompact(m.Counts.InputTokens)),
				fmt.Sprintf(tr("Cache read %s"), formatTokensCompact(m.Counts.CacheReadTokens)),
			}
			if m.Counts.CacheWriteTokens > 0 {
				parts = append(parts, fmt.Sprintf(tr("Cache write %s"), formatTokensCompact(m.Counts.CacheWriteTokens)))
			}
			parts = append(parts, fmt.Sprintf(tr("Out %s"), formatTokensCompact(m.Counts.OutputTokens)))
			ui.Text(strings.Join(parts, " · ")).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.FontFeatures("tnum"), s.Grow(1), s.MinWidth(0))

			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
				ui.Text(fmt.Sprintf(tr("Cache %.1f%%"), cacheRate)).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(cacheColor), s.FontFeatures("tnum"))
				ui.Text(fmt.Sprintf(tr("%s calls"), formatIntComma(m.Counts.Requests))).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.FontFeatures("tnum"))
			})
		})
	})
}

func (app *App) usageAgentGroup(sum usagestats.Summary) {
	rows := make([]func(), 0, len(sum.Agents))
	for _, a := range sum.Agents {
		a := a
		rows = append(rows, func() {
			cacheRate := a.Counts.CacheHitRate() * 100
			cacheColor := widgets.Muted
			if cacheRate >= 60 {
				cacheColor = widgets.Success
			}
			ui.Row().Key("agent-usage:"+a.Agent).Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Box().Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(7), s.Background(widgets.Bubble), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					widgets.AgentIcon(a.Agent, 17)
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(catalog.For(a.Agent).Name).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(widgets.Ink))
					sub := fmt.Sprintf(tr("%s tokens · %s calls"), formatTokensCompact(a.Counts.TotalTokens()), formatIntComma(a.Counts.Requests))
					if a.Counts.CacheSavedUSD >= 0.01 {
						sub += " · " + fmt.Sprintf(tr("Cache saved %s"), formatUSD(a.Counts.CacheSavedUSD))
					}
					ui.Text(sub).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"))
				})
				ui.Column().Style(s.Align(s.End), s.Gap(2), s.NoShrink(true)).Children(func() {
					ui.Text(formatUSD(a.Counts.CostUSD)).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(widgets.Ink), s.FontFeatures("tnum"))
					ui.Text(fmt.Sprintf(tr("Cache %.1f%%"), cacheRate)).Style(s.FontSize(11), s.TextColor(cacheColor), s.FontFeatures("tnum"))
				})
			})
		})
	}
	widgets.SettingsGroup(tr("Usage by agent"), "", rows...)
}

func formatUSD(v float64) string {
	if v < 0 {
		v = 0
	}
	switch {
	case v == 0:
		return "$0.00"
	case v < 0.01:
		return fmt.Sprintf("$%.4f", v)
	case v >= 10000:
		return "$" + formatFloatComma(v, 0)
	case v >= 1000:
		return "$" + formatFloatComma(v, 1)
	default:
		return fmt.Sprintf("$%.2f", v)
	}
}

func formatTokensCompact(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", float64(n)/1_000_000_000)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func formatIntComma(n int) string {
	if n < 0 {
		return "-" + formatIntComma(-n)
	}
	raw := fmt.Sprintf("%d", n)
	if len(raw) <= 3 {
		return raw
	}
	var b strings.Builder
	rem := len(raw) % 3
	if rem > 0 {
		b.WriteString(raw[:rem])
	}
	for i := rem; i < len(raw); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(raw[i : i+3])
	}
	return b.String()
}

func formatFloatComma(v float64, decimals int) string {
	raw := fmt.Sprintf("%.*f", decimals, v)
	intPart, fracPart, hasFrac := strings.Cut(raw, ".")
	var b strings.Builder
	rem := len(intPart) % 3
	if rem > 0 {
		b.WriteString(intPart[:rem])
	}
	for i := rem; i < len(intPart); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(intPart[i : i+3])
	}
	if hasFrac {
		b.WriteByte('.')
		b.WriteString(fracPart)
	}
	return b.String()
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func maxFloat32(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}
