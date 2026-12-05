package mobile

import (
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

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

func (m *App) drawerQuotas(c *ui.Context) {
	var quotas []phoneproto.AgentQuota
	for _, q := range m.State.Quotas {
		if len(q.Windows) > 0 {
			quotas = append(quotas, q)
		}
	}
	if m.QuotaOpen && !slices.ContainsFunc(quotas, func(q phoneproto.AgentQuota) bool { return q.Agent == m.quotaAgent }) {
		m.QuotaOpen = false
	}
	if len(quotas) == 0 {
		return
	}
	p := m.Pal
	// When quotas arrive, the row opens under the desktop switcher and the
	// projects slide down with it (drawerContent).
	ui.Row(c).FillWidth().Wrap().Gap(4).Padding(0, 10, 0, 6).AlignItems(ui.Center).Transition(widgets.Disclosure).Children(func() {
		for _, q := range quotas {
			name := m.agentDescriptor(q.Agent).Name
			cc := c.Key(q.Agent)
			remaining := math.Max(0, math.Min(100, 100-q.Windows[0].UsedPercent))
			button := m.phoneButton(cc).Size(44, 44).Padding(0).Radius(22).Justify(ui.Center).AlignItems(ui.Center).
				Label(name + tr(" quota")).Value(fmt.Sprintf("%.0f%%", remaining))
			button.Children(func() {
				track, fill := m.quotaRingColors(remaining)
				const ringSize, iconSize = 36, 17
				ui.Box(cc).Size(ringSize, ringSize).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Image(cc.Key("track"), mobileQuotaRingSVG(100, track)).Size(ringSize, ringSize).Absolute().Left(0).Top(0)
					ui.Image(cc.Key("remaining"), mobileQuotaRingSVG(remaining, fill)).Size(ringSize, ringSize).Absolute().Left(0).Top(0)
					widgets.AgentIcon(cc, q.Agent, iconSize)
				})
			})
			if button.Clicked() {
				m.QuotaOpen = !m.QuotaOpen || m.quotaAgent != q.Agent
				m.quotaAgent = q.Agent
			}
			if m.quotaAgent != q.Agent {
				continue
			}
			ui.PopoverBase(cc, button, &m.QuotaOpen, func(tip ui.Element) {
				popW := min(float32(280), max(float32(200), c.Root().Bounds().W-32))
				tip.AttachTo(button, ui.AnchorTopStart, ui.AnchorBottomStart).Margin(0, 0, 8, 0).
					AttachedOrigin().Transition(widgets.PopoverMotion).
					Width(popW).Padding(14, 16).Gap(12).Radius(mobileRadiusCard).Background(m.groupedSurface()).Border(0.5, p.sep).
					Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.22)).TextColor(p.ink)
				ui.Row(cc.Key("head")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					widgets.AgentIcon(cc, q.Agent, 16)
					ui.Text(cc, name).FontSize(m.Font(14)).FontWeight(600).TextColor(p.ink)
				})
				for i, w := range q.Windows {
					wc := cc.Key(i)
					ui.Row(wc).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Text(wc, quota.WindowLabel(w.Label)).Grow(1).MinWidth(0).Wrap().FontSize(m.Font(13)).TextColor(p.muted)
						ui.Text(wc, fmt.Sprintf(tr("%.0f%% used"), w.UsedPercent)).FontSize(m.Font(13)).FontWeight(600)
						if reset := quotaResetLabel(w.ResetsAt); reset != "" {
							ui.Text(wc, reset).FontSize(m.Font(12)).TextColor(p.muted)
						}
					})
				}
			})
		}
	})
}
