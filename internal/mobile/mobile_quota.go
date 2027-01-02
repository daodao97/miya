package mobile

import (
	"fmt"
	"math"
	"slices"
	"strings"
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

func equalAgentQuota(a, b phoneproto.AgentQuota) bool {
	if a.Agent != b.Agent || !slices.Equal(a.Windows, b.Windows) {
		return false
	}
	return slices.EqualFunc(a.Profiles, b.Profiles, func(pa, pb phoneproto.AgentProfileQuota) bool {
		return pa.ProfileID == pb.ProfileID &&
			pa.ProfileName == pb.ProfileName &&
			pa.Plan == pb.Plan &&
			slices.Equal(pa.Windows, pb.Windows)
	})
}

func primaryQuotaWindow(q phoneproto.AgentQuota) (phoneproto.QuotaWindow, bool) {
	if len(q.Windows) > 0 {
		return q.Windows[0], true
	}
	for _, p := range q.Profiles {
		if len(p.Windows) > 0 {
			return p.Windows[0], true
		}
	}
	return phoneproto.QuotaWindow{}, false
}

func (m *App) drawerQuotas(settledOpen func() bool) {
	c := ui.Current()
	readQuotas := func() []phoneproto.AgentQuota {
		m.revision().Get()
		var visible []phoneproto.AgentQuota
		for _, q := range m.State.Quotas {
			if _, ok := primaryQuotaWindow(q); ok {
				visible = append(visible, q)
			}
		}
		return visible
	}
	shown := ui.NewSignalFunc(ui.Untrack(readQuotas), nil)
	// Keep the sidebar's vertical layout steady while it slides horizontally.
	ui.WatchFunc(func() []phoneproto.AgentQuota {
		if settledOpen() {
			return readQuotas()
		}
		return shown.Peek()
	}, func(quotas, _ []phoneproto.AgentQuota) { shown.Set(quotas) }, func(a, b []phoneproto.AgentQuota) bool {
		return slices.EqualFunc(a, b, equalAgentQuota)
	})
	// The router keeps hidden pages alive. Only this drawer should open a
	// popover on tap. A hidden copy would immediately dismiss it because
	// its anchor is off screen. Keep the app fields for view rebuilds only.
	initialAgent := ""
	if m.QuotaOpen {
		initialAgent = m.quotaAgent
	}
	selected := ui.NewSignal(initialAgent)
	selectQuota := func(agent string) {
		m.quotaAgent, m.QuotaOpen = agent, agent != ""
		selected.Set(agent)
	}
	ui.Watch(func() bool {
		agent := selected.Get()
		return agent != "" && !slices.ContainsFunc(shown.Get(), func(q phoneproto.AgentQuota) bool { return q.Agent == agent })
	}, func(gone, _ bool) {
		if gone {
			selectQuota("")
		}
	})
	p := m.Pal
	initial := len(shown.Peek()) > 0
	ui.Show(func() bool { return len(shown.Get()) > 0 }, func() {
		row := ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(4), style.Padding(0, 10, 0, 6), style.Align(style.Center),
			style.Exit(style.Opacity(0), style.Collapse(true)),
			ui.Animate(&ui.Transition{Animation: widgets.SpringSmooth, Opacity: true, Shadow: true}))
		// Readings already present at mount slide in with the drawer.
		if !initial {
			row.Style(style.Enter(style.Opacity(0), style.Collapse(true)))
		}
		initial = false
		row.Children(func() {
			// Keep the trigger and its popover mounted while a quota refresh
			// updates the reading, including during a finger press.
			ui.ForStore(shown, func(q phoneproto.AgentQuota) string { return q.Agent }, func(reading *ui.Store[phoneproto.AgentQuota]) {
				agent := reading.Peek().Agent
				name := m.agentDescriptor(agent).Name
				remaining := func() float64 {
					if w, ok := primaryQuotaWindow(reading.Get()); ok {
						return 100 - quota.Percent(w.UsedPercent)
					}
					return 0
				}
				button := m.phoneButton().Key(agent).Style(style.Width(44), style.Height(44), style.Padding(0), style.Radius(22), style.Justify(style.Center), style.Align(style.Center)).
					Label(name + tr(" quota")).Value(func() string { return fmt.Sprintf("%.0f%%", remaining()) })
				button.Children(func() {
					const ringSize, iconSize = 36, 17
					ringStyle := style.Of(style.Width(ringSize), style.Height(ringSize), style.Position(style.Absolute), style.Left(0), style.Top(0))
					ui.Box().Style(style.Width(ringSize), style.Height(ringSize), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Image(func() ui.ImageSource {
							track, _ := m.quotaRingColors(remaining())
							return mobileQuotaRingSVG(100, track)
						}).Key("track").Style(ringStyle)
						ui.Image(func() ui.ImageSource {
							value := remaining()
							_, fill := m.quotaRingColors(value)
							return mobileQuotaRingSVG(value, fill)
						}).Key("remaining").Style(ringStyle)
						widgets.AgentIcon(agent, iconSize)
					})
				})
				isOpen := func() bool { return selected.Get() == agent }
				open := ui.NewSignal(isOpen())
				ui.Watch(isOpen, func(value, _ bool) { open.Set(value) })
				ui.Watch(open.Get, func(value, _ bool) {
					if !value && selected.Peek() == agent {
						selectQuota("")
					}
				})
				button.OnClick(func() {
					if open.Peek() {
						selectQuota("")
					} else {
						selectQuota(agent)
					}
				})
				ui.PopoverBase(button, open, func(tip ui.Element) {
					tip.Style(style.Width(func() float32 { return min(280, max(200, c.Size().Get().Width-32)) }), style.Padding(14, 16), style.Gap(12), style.Radius(mobileRadiusCard), style.Background(m.groupedSurface()), style.BorderWidth(0.5), style.BorderColor(p.sep), style.Shadow(style.BoxShadow{Y: 6, Blur: 20, Color: style.RGBA(0, 0, 0, 0.22)}), style.TextColor(p.ink), widgets.PopoverMotion)
					ui.Row().Key("head").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						widgets.AgentIcon(agent, 16)
						ui.Text(name).Style(style.FontSize(m.Font(14)), style.FontWeight(600), style.TextColor(p.ink))
					})
					ui.Dynamic(func() {
						q := reading.Get()
						if len(q.Profiles) <= 1 {
							for _, window := range q.Windows {
								m.drawerQuotaWindow(window)
							}
							return
						}
						ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
							for i, prof := range q.Profiles {
								if i > 0 {
									ui.Box().Style(style.Width(style.Fill), style.Height(0.5), style.Background(p.sep))
								}
								label := strings.TrimSpace(prof.ProfileName)
								if label == "" {
									label = strings.TrimSpace(prof.ProfileID)
								}
								if label == "" {
									label = name
								}
								ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
									ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
										ui.Text(label).Style(style.Grow(1), style.MinWidth(0), style.FontSize(m.Font(13)), style.FontWeight(600), style.TextColor(p.ink), style.SingleLine(true), style.Ellipsis("…"))
										if plan := strings.TrimSpace(prof.Plan); plan != "" {
											ui.Text(plan).Style(style.FontSize(m.Font(11)), style.FontWeight(500), style.TextColor(p.muted), style.NoShrink(true))
										}
									})
									for _, window := range prof.Windows {
										m.drawerQuotaWindow(window)
									}
								})
							}
						})
					})
				}, ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: 8})
			})
		})
	})
}

func (m *App) drawerQuotaWindow(window phoneproto.QuotaWindow) {
	name := quota.WindowLabel(window.Label)
	used := quota.Percent(window.UsedPercent)
	track, fill := m.quotaRingColors(100 - used)
	ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Text(name).Style(style.Grow(1), style.MinWidth(0), style.FontSize(m.Font(13)), style.TextColor(m.Pal.muted))
			ui.Text(fmt.Sprintf(tr("%.0f%% used"), used)).Style(style.FontSize(m.Font(13)), style.FontWeight(600), style.FontFeatures("tnum"))
			if reset := quotaResetLabel(window.ResetsAt); reset != "" {
				ui.Text(reset).Style(style.FontSize(m.Font(12)), style.TextColor(m.Pal.muted), style.FontFeatures("tnum"))
			}
		})
		ui.ProgressBar(used/100).Label(tr("Quota progress ")+name).
			Style(style.Width(style.Fill), style.Background(style.Hex(track)), style.TextColor(style.Hex(fill)))
	})
}
