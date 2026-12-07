package mobile

import (
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent/quota"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/widgets"
)

var (
	mobileQuotaRingMu    sync.Mutex
	mobileQuotaRingCache = map[string]*ui.SVG{}
)

func mobileQuotaRingSVG(percent float64, color string) *ui.SVG {
	p := math.Round(math.Max(0, math.Min(100, percent)))
	key := fmt.Sprintf("%.0f %s", p, color)
	mobileQuotaRingMu.Lock()
	defer mobileQuotaRingMu.Unlock()
	if s, ok := mobileQuotaRingCache[key]; ok {
		return s
	}
	const r = 10.0
	angle := p * 2 * math.Pi / 100
	x, y := 12+r*math.Sin(angle), 12-r*math.Cos(angle)
	arc := ""
	if p >= 100 {
		arc = fmt.Sprintf(`<circle cx="12" cy="12" r="%.1f" fill="none" stroke="%s" stroke-width="1.7"/>`, r, color)
	} else if p > 0 {
		large := 0
		if p > 50 {
			large = 1
		}
		arc = fmt.Sprintf(`<path d="M12 %.1f A%.1f %.1f 0 %d 1 %.3f %.3f" fill="none" stroke="%s" stroke-width="1.7" stroke-linecap="round"/>`, 12-r, r, r, large, x, y, color)
	}
	s := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24">` + arc + `</svg>`))
	mobileQuotaRingCache[key] = s
	return s
}

func (m *App) quotaRingColors(remaining float64) (track, fill string) {
	if m.Dark {
		track, fill = "#3a3a40", "#dedee3"
		switch {
		case remaining <= 0:
			return "#5a2e2e", "#ff453a"
		case remaining <= 5:
			return track, "#ff453a"
		case remaining <= 20:
			return track, "#ff9f0a"
		}
		return track, fill
	}
	track, fill = "#e5e5ea", "#505058"
	switch {
	case remaining <= 0:
		return "#f8d0ce", "#ff3b30"
	case remaining <= 5:
		return track, "#ff3b30"
	case remaining <= 20:
		return track, "#ff9500"
	}
	return track, fill
}

func quotaResetLabel(unix int64) string {
	if unix <= 0 {
		return ""
	}
	t := time.Unix(unix, 0).Local()
	days := [...]string{tr("Sun"), tr("Mon"), tr("Tue"), tr("Wed"), tr("Thu"), tr("Fri"), tr("Sat")}
	return days[t.Weekday()] + t.Format(" 15:04")
}

func (m *App) drawerQuotas() {
	c := ui.Current()
	quotas := func() []phoneproto.AgentQuota {
		m.revision().Get()
		var visible []phoneproto.AgentQuota
		for _, q := range m.State.Quotas {
			if len(q.Windows) > 0 {
				visible = append(visible, q)
			}
		}
		return visible
	}
	ui.Watch(func() bool {
		m.revision().Get()
		return m.QuotaOpen && !slices.ContainsFunc(quotas(), func(q phoneproto.AgentQuota) bool { return q.Agent == m.quotaAgent })
	}, func(gone, _ bool) {
		if gone {
			m.QuotaOpen = false
			m.Refresh()
		}
	})
	p := m.Pal
	// When quotas arrive, the row opens under the desktop switcher and the
	// projects slide down with it (drawerContent).
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Show(func() bool { return len(quotas()) > 0 }, func() {
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(4), style.Padding(0, 10, 0, 6), style.Align(style.Center)).Style(widgets.Disclosure).Children(func() {
			ui.For(quotas, func(q phoneproto.AgentQuota) string { return q.Agent }, func(q phoneproto.AgentQuota) {
				name := m.agentDescriptor(q.Agent).Name
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				remaining := math.Max(0, math.Min(100, 100-q.Windows[0].UsedPercent))
				button := m.phoneButton().Key(q.Agent).Style(style.Width(44), style.Height(44), style.Padding(0), style.Radius(22), style.Justify(style.Center), style.Align(style.Center)).
					Label(name + tr(" quota")).Value(fmt.Sprintf("%.0f%%", remaining))
				button.Children(func() {
					track, fill := m.quotaRingColors(remaining)
					const ringSize, iconSize = 36, 17
					ui.Box().Style(style.Width(ringSize), style.Height(ringSize), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Image(mobileQuotaRingSVG(100, track)).Key("track").Style(style.Width(ringSize), style.Height(ringSize), style.Position(style.Absolute), style.Left(0), style.Top(0))
						ui.Image(mobileQuotaRingSVG(remaining, fill)).Key("remaining").Style(style.Width(ringSize), style.Height(ringSize), style.Position(style.Absolute), style.Left(0), style.Top(0))
						widgets.AgentIcon(q.Agent, iconSize)
					})
				})
				// TODO(mygo 1.0): this handler changes m.QuotaOpen, m.quotaAgent, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				isOpen := func() bool {
					m.revision().Get()
					return m.QuotaOpen && m.quotaAgent == q.Agent
				}
				open := ui.NewSignal(isOpen())
				ui.Watch(isOpen, func(value, _ bool) { open.Set(value) })
				ui.Watch(open.Get, func(value, _ bool) {
					if !value && m.QuotaOpen && m.quotaAgent == q.Agent {
						m.QuotaOpen = false
						m.Refresh()
					}
				})
				button.OnClick(func() {
					m.QuotaOpen = !m.QuotaOpen || m.quotaAgent != q.Agent
					m.quotaAgent = q.Agent
					m.Refresh()
				})
				// TODO(mygo 1.0): ui.PopoverBase takes a signal in 1.0, not a pointer: keep m.QuotaOpen in a *ui.Signal and pass it
				ui.PopoverBase(button, open, func(tip ui.Element) {
					tip.Style(style.Width(func() float32 { return min(280, max(200, c.Size().Get().Width-32)) }), style.Padding(14, 16), style.Gap(12), style.Radius(mobileRadiusCard), style.Background(m.groupedSurface()), style.BorderWidth(0.5), style.BorderColor(p.sep), style.Shadow(style.BoxShadow{Y: 6, Blur: 20, Color: style.RGBA(0, 0, 0, 0.22)}), style.TextColor(p.ink), widgets.PopoverMotion)
					ui.Row().Key("head").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						widgets.AgentIcon(q.Agent, 16)
						// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(name).Style(style.FontSize(m.Font(14)), style.FontWeight(600), style.TextColor(p.ink))
					})
					for i, w := range q.Windows {

						ui.Row().Key(i).Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
							// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(quota.WindowLabel(w.Label)).Style(style.Grow(1), style.MinWidth(0), style.FontSize(m.Font(13)), style.TextColor(p.muted))
							// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(fmt.Sprintf(tr("%.0f%% used"), w.UsedPercent)).Style(style.FontSize(m.Font(13)), style.FontWeight(600))
							// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
							if reset := quotaResetLabel(w.ResetsAt); reset != "" {
								// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(reset).Style(style.FontSize(m.Font(12)), style.TextColor(p.muted))
							}
						})
					}
				}, ui.Placement{Side: ui.SideTop, Align: style.Start, Offset: 8})
			})
		})
	})
}
