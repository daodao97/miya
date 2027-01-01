package desktopui

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
)

// Only one window edits the shared registry at a time. The checked computer
// and the workspace shown in this window are independent.
type computerManager struct {
	app                     *App
	selected, page, problem *ui.Signal[string]
	name, link              *ui.Signal[string]
	revision                *ui.Signal[int]
	result                  *ui.Signal[*workspaces.ComputerCheck]
	cancel                  context.CancelFunc
	closeSheet              func()
}

func (app *App) manageComputers(preferred string) {
	m := app.EnsureDesktopWorkspaces()
	if m.closed || m.loadErr != nil {
		return
	}
	if m.computers != nil {
		m.computers.close()
	}
	if preferred == workspaces.Local || preferred == "" {
		preferred = app.C.CurrentAgentDevice().ID
	}
	if item, ok := m.Store.Find(preferred); !ok || item.ID == workspaces.Local {
		preferred = firstComputer(m.Store)
	}
	p := &computerManager{
		app: app, selected: ui.NewSignal(preferred), page: ui.NewSignal(""), problem: ui.NewSignal(""),
		name: ui.NewSignal(""), link: ui.NewSignal(""),
		revision: ui.NewSignal(0), result: ui.NewSignal[*workspaces.ComputerCheck](nil),
	}
	m.computers = p
	p.presentSheet()
	app.Bump()
}

func firstComputer(store workspaces.Store) string {
	for _, item := range store.Items {
		if item.ID != workspaces.Local {
			return item.ID
		}
	}
	return ""
}

func (p *computerManager) close() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	if m := p.app.WorkspaceHub; m.computers == p {
		m.computers = nil
		p.app.Bump()
	}
	if closeSheet := p.closeSheet; closeSheet != nil {
		p.closeSheet = nil
		closeSheet()
	}
}

// Escape backs out of an edit before dismissing the computer list.
func (p *computerManager) back() {
	if p.page.Peek() != "" && p.selected.Peek() != "" {
		p.show("")
		return
	}
	p.close()
}

func (p *computerManager) show(page string) {
	// Keep edits across a language change, but never carry them into a new form.
	name := ""
	if page == "rename" {
		item, _ := p.app.WorkspaceHub.Store.Find(p.selected.Peek())
		name = item.Name
	}
	p.name.Set(name)
	p.link.Set("")
	p.problem.Set("")
	p.page.Set(page)
}

// Check only the selected peer. A late probe must never replace the result
// for a different peer, a newer probe or another window.
func (p *computerManager) check(id string) {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.result.Set(nil)
	m := p.app.WorkspaceHub
	item, ok := m.Store.Find(id)
	if !ok || id == workspaces.Local || m.computers != p {
		return
	}
	ctx, cancel := context.WithCancel(p.app.C.State().Ctx)
	p.cancel = cancel
	check := m.CheckComputer
	if check == nil {
		check = workspaces.CheckComputer
	}
	go func() {
		result := check(ctx, item.Link)
		if ctx.Err() != nil {
			return
		}
		p.app.C.Dispatch(func() {
			if ctx.Err() != nil || p.selected.Peek() != id || m.computers != p {
				return
			}
			cancel()
			p.cancel = nil
			if result.AgentOnly && !item.AgentOnly() {
				m.recordAgentGrant(id)
			}
			p.result.Set(&result)
		})
	}()
}

// Make every window, the agent picker and the command palette see a
// successful edit together. Leave their live state untouched on save errors.
func (m *DesktopWorkspaces) saveComputers(next workspaces.Store) string {
	if m.closed || m.loadErr != nil || next.Save() != nil {
		return tr("Could not save paired computers.")
	}
	m.Store = next
	if p := m.computers; p != nil {
		p.revision.Update(func(n int) int { return n + 1 })
	}
	for _, session := range m.Sessions {
		session.Bump()
	}
	return ""
}

// Record a bare address as agent-only when the service identifies it.
// This does not change the name, dismiss a form or grant new permissions.
func (m *DesktopWorkspaces) recordAgentGrant(id string) {
	if m.Store.Active == id || id == workspaces.Local {
		return
	}
	next := m.Store.Clone()
	for i, item := range next.Items {
		if item.ID != id || item.AgentOnly() {
			continue
		}
		addr, err := remote.ParseLink(item.Link)
		if err != nil {
			return
		}
		next.Items[i].Link = remote.AgentLink(addr)
		if next.Save() == nil {
			m.Store = next
			for _, session := range m.Sessions {
				session.Bump()
			}
		}
		return
	}
}

func (m *DesktopWorkspaces) addComputer(next workspaces.Store, item workspaces.Workspace) string {
	if _, ok := m.Store.Find(item.ID); ok {
		return ""
	}
	return m.saveComputers(next)
}

func (p *computerManager) add(link, name string) {
	m := p.app.WorkspaceHub
	if m.computers != p || (p.page.Peek() != "add" && p.selected.Peek() != "") {
		return
	}
	next := m.Store.Clone()
	item, err := next.Remember(link, name)
	if err != nil {
		p.problem.Set(tr("Invalid connection code"))
		return
	}
	if problem := m.addComputer(next, item); problem != "" {
		p.problem.Set(problem)
		return
	}
	p.show("")
	if p.selected.Peek() == item.ID {
		p.check(item.ID)
	} else {
		p.selected.Set(item.ID)
	}
}

func (p *computerManager) rename(id, name string) {
	name = strings.TrimSpace(name)
	m := p.app.WorkspaceHub
	if m.computers != p || id != p.selected.Peek() || id == workspaces.Local || name == "" || p.page.Peek() != "rename" {
		return
	}
	if m.Busy && m.pending.ID == id {
		p.problem.Set(tr("Wait for the connection to finish."))
		return
	}
	next := m.Store.Clone()
	i := slices.IndexFunc(next.Items, func(w workspaces.Workspace) bool { return w.ID == id })
	if i < 0 {
		return
	}
	next.Items[i].Name = name
	if problem := m.saveComputers(next); problem != "" {
		p.problem.Set(problem)
		return
	}
	if ww := m.windowFor(id); ww != nil && ww.window != nil && !ww.window.IsDestroyed() {
		ww.window.SetTitle(name)
	}
	if peer := m.peerDesktop; peer != nil && peer.app == m.Sessions[id] {
		peer.name = name
		if peer.window != nil && !peer.window.IsDestroyed() {
			peer.window.SetTitle(tr("Remote desktop") + " · " + name)
		}
	}
	p.show("")
}

// Forgetting a pairing is local. Never silently disconnect a visible
// workspace, discard unsaved work or interrupt a queued or running turn.
func (m *DesktopWorkspaces) removalProblem(id string) string {
	session := m.Sessions[id]
	if id == m.Store.Active || session == m.Active || m.windowFor(id) != nil || (m.peerDesktop != nil && m.peerDesktop.app == session) {
		return tr("Switch away from this workspace and close its windows first.")
	}
	if m.Busy && m.pending.ID == id {
		return tr("Wait for the connection to finish.")
	}
	if local := m.Sessions[workspaces.Local]; local != nil {
		for _, t := range local.C.AllThreads() {
			if t.AgentDevice.ID == id && (t.Busy || len(t.Queue) > 0) {
				return tr("Wait for this computer’s agent tasks to finish.")
			}
		}
	}
	if session == nil {
		return ""
	}
	st := session.C.State()
	if (st.Draft != nil && st.Draft() != "") || (st.Attachments != nil && len(st.Attachments()) > 0) {
		return tr("Save or clear unsent drafts and edits on this computer first.")
	}
	for _, t := range session.C.AllThreads() {
		if t.Busy || len(t.Queue) > 0 {
			return tr("Wait for this computer’s agent tasks to finish.")
		}
		if t.Draft != "" {
			return tr("Save or clear unsent drafts and edits on this computer first.")
		}
	}
	if panel := session.panel; panel != nil {
		for _, proj := range panel.projects {
			for _, ed := range proj.Editors {
				if ed.saving || ed.modified() {
					return tr("Save or clear unsent drafts and edits on this computer first.")
				}
			}
		}
		for _, surface := range panel.Surfaces {
			if surface.Starting || (surface.Term != nil && !terminalExited(surface.Term)) {
				return tr("Close this computer’s terminals first.")
			}
		}
	}
	return ""
}

func (p *computerManager) remove(id string) {
	m := p.app.WorkspaceHub
	if m.computers != p || id != p.selected.Peek() || id == workspaces.Local || p.page.Peek() != "remove" {
		return
	}
	if problem := m.removalProblem(id); problem != "" {
		p.problem.Set(problem)
		return
	}
	next := m.Store.Clone()
	i := slices.IndexFunc(next.Items, func(w workspaces.Workspace) bool { return w.ID == id })
	if i < 0 {
		return
	}
	next.Items = slices.Delete(next.Items, i, i+1)
	if problem := m.saveComputers(next); problem != "" {
		p.problem.Set(problem)
		return
	}
	if local := m.Sessions[workspaces.Local]; local != nil {
		if local.agentDevice.device.ID == id {
			local.agentDevice.close()
		}
		if local.C.Current().ID == 0 && local.C.CurrentAgentDevice().ID == id {
			local.C.SelectPairedAgent(model.AgentDevice{}, svcproto.AgentOption{})
		}
	}
	if session := m.Sessions[id]; session != nil {
		delete(m.Sessions, id)
		closeWorkspaceSession(session)
	}
	p.show("")
	p.selected.Set(firstComputer(next))
}
