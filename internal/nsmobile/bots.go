package nsmobile

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"

	"miya/internal/chat/model"
	"miya/internal/nswidgets"
)

func (m *App) botsSheet(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		m.revision.Get()
		if !m.Connected {
			return m.groupedPage(cx, m.group(cx, tr("Bots"), nil, gRow{Label: tr("Not connected to desktop")}))
		}
		if !m.State.BotsSupported || len(m.State.Bots) == 0 {
			return m.groupedPage(cx, m.group(cx, tr("Bots"), nil, gRow{Label: tr("No Bots yet.")}))
		}
		var rows []gRow
		for _, b := range m.State.Bots {
			b := b
			detail := model.AgentName(b.Agent)
			if b.Purpose != "" {
				detail += " · " + b.Purpose
			} else if b.Paused {
				detail += " · " + tr("Paused")
			}
			rows = append(rows, gRow{
				ID:      "mobile-bot-" + b.ID,
				Label:   b.Name,
				Detail:  detail,
				Leading: nswidgets.AgentIcon(b.Agent, 22),
				Chevron: true,
				Press: m.act(func() {
					if threads := m.State.BotThreads[b.HomePath]; len(threads) > 0 {
						m.OpenThread(threads[0])
					} else if strings.TrimSpace(b.HomePath) != "" {
						m.StartConversation(b.HomePath, b.Agent)
					}
					m.pages.Open("")
				}),
			})
		}
		return m.groupedPage(cx, m.group(cx, tr("Bots"), nil, rows...))
	})
}
