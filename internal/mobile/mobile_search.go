package mobile

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	chattext "miya/internal/chat/text"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func (m *App) requestOmnibarSearch(query string) {
	trimmed := strings.TrimSpace(query)
	m.drawerSearchQuery = trimmed
	if len([]rune(trimmed)) < 2 || !m.Connected || m.Conn == nil {
		m.drawerSearchBusy = false
		m.drawerSearchResult = appmodel.OmnibarSearchResult{}
		m.Refresh()
		return
	}
	m.drawerSearchBusy = true
	m.Refresh()
	conn, gen := m.Conn, m.Generation
	go func() {
		if err := conn.Send(remote.Request{Op: "search-omnibar", Text: trimmed}); err != nil {
			m.onMain(gen, func() {
				if m.Conn == conn && strings.EqualFold(m.drawerSearchQuery, trimmed) {
					m.drawerSearchBusy = false
					m.Refresh()
				}
			})
		}
	}()
}

// ReceiveOmnibarSearch stores disk-backed conversation and shared memory hits
// returned by the paired desktop host for the active drawer search query.
func (m *App) ReceiveOmnibarSearch(data json.RawMessage, errMsg string) {
	if errMsg != "" {
		m.drawerSearchBusy = false
		m.Refresh()
		return
	}
	var res appmodel.OmnibarSearchResult
	if json.Unmarshal(data, &res) != nil {
		m.drawerSearchBusy = false
		m.Refresh()
		return
	}
	if !strings.EqualFold(strings.TrimSpace(res.Query), strings.TrimSpace(m.drawerSearchQuery)) {
		return
	}
	m.drawerSearchBusy = false
	m.drawerSearchResult = res
	m.Refresh()
}

func (m *App) phoneThreadByID(id int) (model.Thread, string, bool) {
	if id == 0 {
		return model.Thread{}, "", false
	}
	for _, proj := range m.allPhoneProjects() {
		name := textutil.FirstNonEmpty(proj.Name, proj.Path)
		for _, t := range proj.Threads {
			if t.ID == id {
				return t, name, true
			}
		}
	}
	return model.Thread{}, "", false
}

func (m *App) drawerDeepSearchHits(q string, seenThreads map[int]bool) ([]struct {
	thread      model.Thread
	projectName string
	snippet     string
}, []appmodel.OmnibarMemoryHit) {
	if !strings.EqualFold(strings.TrimSpace(m.drawerSearchResult.Query), strings.TrimSpace(q)) {
		return nil, nil
	}
	var threads []struct {
		thread      model.Thread
		projectName string
		snippet     string
	}
	for _, hit := range m.drawerSearchResult.Threads {
		if seenThreads[hit.ThreadID] {
			continue
		}
		if t, projName, ok := m.phoneThreadByID(hit.ThreadID); ok {
			threads = append(threads, struct {
				thread      model.Thread
				projectName string
				snippet     string
			}{thread: t, projectName: projName, snippet: hit.Snippet})
		}
	}
	return threads, m.drawerSearchResult.Memories
}

func (m *App) drawDrawerDeepSearch(q string, seenThreads map[int]bool, blur func()) (hasAny bool) {
	p := m.Pal
	historyHits, memHits := m.drawerDeepSearchHits(q, seenThreads)
	if m.drawerSearchBusy {
		ui.Row().Key("drawer-deep-searching").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(8, 10)).Children(func() {
			ui.Spinner().Style(s.FontSize(13))
			ui.Text(tr("Searching history and memory…")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
		})
		hasAny = true
	}
	if len(historyHits) > 0 {
		hasAny = true
		ui.Text(tr("History")).Key("search-history-heading").Style(s.FontSize(m.Font(13)), s.FontWeight(500), s.TextColor(p.muted), s.Padding(8, 10, 4, 10))
		for _, h := range historyHits {
			h := h
			title := textutil.FirstNonEmpty(chattext.CleanDisplayTitle(h.thread.Title), h.thread.Title, tr("Untitled conversation"))
			row := m.phoneButtonBase().Key(fmt.Sprintf("search-hist:%d", h.thread.ID)).Label(title).Style(
				s.Width(s.Fill), s.MinHeight(56), s.Padding(8, 10), s.Gap(10), s.Radius(10),
				s.Align(s.Center), widgets.HoverColors, s.Pressed(s.Background(p.surface)),
			)
			row.Children(func() {
				widgets.AgentIcon(model.ThreadAgent(h.thread), 18)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(title).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.TextColor(p.ink), s.SingleLine(true), s.Ellipsis("…"))
					meta := h.projectName
					if h.snippet != "" {
						if meta != "" {
							meta += " · "
						}
						meta += h.snippet
					}
					ui.Text(meta).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.MaxLines(2), s.Ellipsis("…"))
				})
			})
			row.OnClick(func() {
				blur()
				m.DrawerSearch, m.DrawerQuery = false, ""
				m.OpenThread(h.thread)
			})
		}
	}
	if len(memHits) > 0 {
		hasAny = true
		ui.Text(tr("Memory")).Key("search-memory-heading").Style(s.FontSize(m.Font(13)), s.FontWeight(500), s.TextColor(p.muted), s.Padding(8, 10, 4, 10))
		for _, mem := range memHits {
			mem := mem
			scopeLabel := tr("User memory")
			if mem.Scope == "project" && mem.ProjectName != "" {
				scopeLabel = mem.ProjectName
			}
			meta := scopeLabel
			if mem.Kind != "" {
				meta += " · " + widgets.MemoryKindLabel(mem.Kind)
			}
			row := m.phoneButtonBase().Key("search-mem:" + mem.ID).Label(mem.Snippet).Style(
				s.Width(s.Fill), s.MinHeight(56), s.Padding(8, 10), s.Gap(10), s.Radius(10),
				s.Align(s.Center), widgets.HoverColors, s.Pressed(s.Background(p.surface)),
			)
			row.Children(func() {
				widgets.Icon("bulb", 18, p.link)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(mem.Snippet).Style(s.FontSize(m.Font(14)), s.FontWeight(500), s.TextColor(p.ink), s.MaxLines(2), s.Ellipsis("…"))
					ui.Text(meta).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.SingleLine(true), s.Ellipsis("…"))
				})
			})
			row.OnClick(func() {
				blur()
				m.DrawerSearch, m.DrawerQuery = false, ""
				m.Memories.Scope = mem.Scope
				if mem.Scope == "project" && mem.Project != "" {
					m.Memories.Project = mem.Project
					m.Selected = mem.Project
				}
				m.Memories.RequestedAt = time.Time{}
				m.OpenDrawerPage("/memory")
				m.Refresh()
			})
		}
	}
	return hasAny
}
