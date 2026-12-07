package mobile

import (
	"encoding/json"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/memory/manager"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/widgets"
)

type MobileMemory struct {
	Project, Scope string
	List           manager.List
	loading        bool
	RequestedAt    time.Time
	err            string
}

func (m *App) loadPhoneMemory() {
	state := &m.Memories
	if state.loading || !m.Connected || m.Conn == nil || !m.State.Memory {
		return
	}
	state.loading = true
	state.RequestedAt = time.Now()
	conn, gen := m.Conn, m.Generation
	project, scope := state.Project, state.Scope
	go func() {
		if err := conn.Send(remote.Request{Op: "memory", Project: project, MemoryScope: scope}); err != nil {
			m.onMain(gen, func() {
				if m.Conn == conn && state.Project == project && state.Scope == scope {
					state.loading = false
					state.err = err.Error()
				}
			})
		}
	}()
}

func (m *App) ReceiveMemory(raw json.RawMessage, message string) {
	var result phoneproto.MemoryResult
	if err := json.Unmarshal(raw, &result); err != nil {
		m.Memories.loading = false
		m.Memories.err = tr("Failed to load memory")
		return
	}
	state := &m.Memories
	if result.Project != state.Project || result.Scope != state.Scope {
		return
	}
	state.loading = false
	if result.Revision < m.State.MemoryRevision {
		state.RequestedAt = time.Time{}
		return
	}
	if message != "" {
		state.err = message
		return
	}
	state.List = result.List
	state.err = ""
}

func (m *App) memoryPage() {
	widgets.TimedView(func() { m.revision().Get() }, func(after func(time.Duration)) {

		state := &m.Memories
		project := m.selectedProject().Path
		if state.Project != project {
			*state = MobileMemory{Project: project, Scope: "project"}
		}
		if m.Open != 0 && !m.Router().Transitioning() {
			m.leave()
		}
		if state.loading && time.Since(state.RequestedAt) > 10*time.Second {
			state.loading = false
			state.err = tr("Read timed out. Try again.")
			state.RequestedAt = time.Now()
		}
		if !state.loading && time.Since(state.RequestedAt) > 5*time.Second {
			m.loadPhoneMemory()
		}
		// TODO(mygo 1.0): after(d) asked for a frame later; after(d, fn) runs fn then (returning a cancel func): change state in fn
		after(time.Second)
		p := m.Pal
		m.navBar(navBarOptions{
			Path:          "/memory",
			Title:         tr("Shared memory"),
			TrailingCount: 1,
			Trailing: func() {
				m.navAction("refresh", tr("Refresh memory"), "refresh").Disabled(!m.Connected || !m.State.Memory || state.loading).OnClick(func() {
					defer m.Refresh()
					m.loadPhoneMemory()
				})
			},
		})
		m.settingsBody(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Read-only on mobile. Edit or forget memories on your desktop. Forgetting does not delete agent history or backups.")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.LineHeight(1.5), s.Padding(0, 4, 0, 4))
			scopes := []string{"project", "user"}
			selectedScope := 0
			if state.Scope == "user" {
				selectedScope = 1
			}
			m.mobileSegmented("memory-scope", tr("Shared memory"), selectedScope, false, func(next int) {
				state.Scope = scopes[next]
				state.List = manager.List{}
				state.loading = false
				state.RequestedAt = time.Time{}
			}, tr("Current project"), tr("User preferences"))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !m.Connected {
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Connect to your desktop to view memory.")).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted), s.Padding(0, 4, 0, 4))
				return
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !m.State.Memory {
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Update the desktop app to view memory.")).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted), s.Padding(0, 4, 0, 4))
				return
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if state.err != "" {
				// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(state.err).Style(s.FontSize(m.Font(14)), s.TextColor(p.danger), s.Padding(0, 4, 0, 4))
				return
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if state.loading && len(state.List.Entries) == 0 {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Padding(8, 4), s.Align(s.Center)).Children(func() {
					ui.Spinner()
					// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Loading…")).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted))
				})
				return
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(state.List.Entries) == 0 {
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("No memories yet.")).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted), s.Padding(0, 4, 0, 4))
			}
			// The project's and the user's memories cross over as the scope
			// changes; within one, memories come and go as table rows.
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			ui.Column().Key("memories:"+state.Scope).Style(s.Width(s.Fill), s.Gap(12)).Style(widgets.CrossFade).Children(func() {
				m.memoryEntries(state)
			})
		})
	})
}

// memoryEntries lists the memories of the scope shown, each a card.
func (m *App) memoryEntries(state *MobileMemory) {
	p := m.Pal
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, e := range state.List.Entries {
		// TODO(mygo 1.0): .Background(m.groupedSurface()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		ui.Column().Key(e.ID).Style(s.Width(s.Fill), s.Padding(16), s.Gap(8), s.Radius(mobileRadiusGroup), s.Background(m.groupedSurface())).Style(widgets.RowMotion).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(widgets.MemoryKindLabel(e.Kind)+" · "+widgets.MemoryStateLabel(e.State)).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
			if e.Content != "" {
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(e.Content).Style(s.FontSize(m.Font(15)), s.LineHeight(1.5)).Selectable()
			}
			// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("As of ")+widgets.MemoryTime(e.ObservedAt)+tr("\nExpires ")+widgets.MemoryTime(e.ValidUntil)).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted))
			for i, src := range e.Sources {
				ui.Column().Key(i).Style(s.Gap(6)).Children(func() {
					if src.Quote != "" {
						// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(src.Quote).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.LineHeight(1.5)).Selectable()
					}
					ref, ok := model.ParseThreadURL(src.Thread)
					if !ok {
						return
					}
					for _, project := range m.State.Projects {
						for _, thread := range project.Threads {
							if (model.ThreadRef{Source: m.State.ReferenceSource, Backend: model.ThreadAgent(thread), SessionID: thread.ServerID}) != ref {
								continue
							}
							// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
							m.phoneButton().Style(s.MinHeight(44), s.Padding(0)).Label(tr("Source conversation")).Children(func() {
								// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								// TODO(mygo 1.0): .TextColor(p.link) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(tr("Source conversation")).Style(s.FontSize(m.Font(14)), s.FontWeight(500), s.TextColor(p.link))
							}).OnClick(func() {
								defer m.Refresh()
								m.OpenThread(thread)
							})
						}
					}
				})
			}
		})
	}
}
