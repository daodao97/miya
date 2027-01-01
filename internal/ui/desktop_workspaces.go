package desktopui

import (
	"context"
	"os"
	"runtime"

	"github.com/egoist/mygo/ui"

	"miya/internal/prefs"
	"miya/internal/remote"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
	"miya/internal/uiruntime"
)

// Each workspace owns its controller and entire window state. Keeping these
// objects alive also keeps drafts, file edits, terminals and reconnects bound
// to the correct host when two servers reuse conversation numbers or paths.
type DesktopWorkspaces struct {
	root, Active       *App
	Store              workspaces.Store
	Sessions           map[string]*App
	loadErr            error
	Err                string
	Open, Busy, closed bool
	computers          *computerManager
	CheckComputer      func(context.Context, string) workspaces.ComputerCheck
	pending            workspaces.Workspace
	// target is the detached window the pending connection opens in, nil
	// for the main window.
	target *workspaceWindow
	// windows are the workspaces shown in windows of their own.
	windows []*workspaceWindow
	// settingsSource is the workspace that opened Settings from its own
	// window. When nil, Settings follows the main window.
	settingsSource *App
	settingsTarget *ui.Signal[*App]
	// from is the window's workspace session that opened the dialog or the
	// pending connection; that window shows them.
	from        *App
	generation  uint64
	cancel      context.CancelFunc
	peerDesktop *peerDesktop
	Connect     func(context.Context, workspaces.Workspace) (*svcclient.Client, svcproto.State, error)
}

func (app *App) EnsureDesktopWorkspaces() *DesktopWorkspaces {
	if app.WorkspaceHub != nil {
		return app.WorkspaceHub
	}
	store, err := workspaces.Load()
	m := &DesktopWorkspaces{root: app, Active: app, Store: store, Sessions: map[string]*App{store.Active: app}, loadErr: err, Connect: connectDesktopWorkspace}
	if err != nil {
		m.Err = err.Error()
	}
	m.bind(app)
	uiruntime.OnCleanup(m.Close)
	return m
}

func (app *App) activeWorkspaceApp() *App {
	if app.WorkspaceHub != nil && app.WorkspaceHub.Active != nil {
		return app.WorkspaceHub.Active
	}
	return app
}

func (m *DesktopWorkspaces) bind(app *App) {
	app.WorkspaceHub = m
	app.C.State().WorkspaceVisible = func() bool { return m.Active == app || m.windowShowing(app) != nil }
	app.C.State().HostWindow = func() uiruntime.Window {
		if w := app.hostWindow(); w != nil {
			return w
		}
		return nil
	}
	app.C.State().RevealWorkspace = func() {
		for id, session := range m.Sessions {
			if session == app {
				m.SelectWorkspace(id)
				if m.Active == app || m.windowShowing(app) != nil {
					app.Section = ""
				}
				return
			}
		}
	}
}

// workspaceWindowPref names how a chosen workspace opens: "window" in a
// window of its own, anything else in place of the current one.
const workspaceWindowPref = "workspaceOpenIn"

func workspacesOpenInWindows() bool {
	return workspaceWindowOpener != nil && prefs.Load(workspaceWindowPref) == "window"
}

// idOf is the workspace a session belongs to.
func (m *DesktopWorkspaces) idOf(app *App) string {
	for id, session := range m.Sessions {
		if session == app {
			return id
		}
	}
	return m.Store.Active
}

// shownID is the workspace the window drawing app shows.
func (m *DesktopWorkspaces) shownID(app *App) string {
	if ww := m.windowShowing(app); ww != nil {
		return ww.id
	}
	return m.Store.Active
}

// dialogHost is the session whose window shows the workspace dialog and
// connection progress.
func (m *DesktopWorkspaces) dialogHost() *App {
	if m.from != nil && m.windowShowing(m.from) != nil {
		return m.from
	}
	return m.Active
}

// ChooseWorkspace opens a workspace chosen in the window drawing from: a
// window already showing it comes forward; otherwise it opens in a new
// window or in place of from's, as Settings says.
func (m *DesktopWorkspaces) ChooseWorkspace(from *App, item workspaces.Workspace) {
	if m.closed || item.AgentOnly() {
		return
	}
	m.from = from
	if ww := m.windowFor(item.ID); ww != nil {
		m.Open = false
		ww.window.Focus()
		return
	}
	if session := m.Sessions[item.ID]; session != nil && session == m.Active {
		m.Open = false
		if w := mainWindow(); w != nil && !w.IsDestroyed() && m.windowShowing(from) != nil {
			w.Show()
			w.Focus()
		}
		return
	}
	switch {
	case workspacesOpenInWindows():
		m.connect(item, &workspaceWindow{})
	case m.windowShowing(from) != nil:
		m.connect(item, m.windowShowing(from))
	default:
		m.connect(item, nil)
	}
}

func connectDesktopWorkspace(ctx context.Context, item workspaces.Workspace) (*svcclient.Client, svcproto.State, error) {
	if item.ID == workspaces.Local {
		return environment.LocalConnection()
	}
	return workspaces.ConnectRemoteServiceContext(ctx, item.Link)
}

func (m *DesktopWorkspaces) CancelConnection() {
	m.generation++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.Busy = false
}

// SelectWorkspace shows a workspace: a window already showing it comes
// forward, otherwise the main window switches to it.
func (m *DesktopWorkspaces) SelectWorkspace(id string) {
	item, ok := m.Store.Find(id)
	if !ok || m.closed {
		return
	}
	if ww := m.windowFor(id); ww != nil {
		ww.window.Focus()
		return
	}
	m.ConnectWorkspace(item)
}

// ConnectWorkspace shows a workspace in the main window.
func (m *DesktopWorkspaces) ConnectWorkspace(item workspaces.Workspace) {
	m.connect(item, nil)
}

// connect shows a workspace in target, connecting first when it has no
// session yet. A nil target is the main window, which alone records the
// workspace to reopen at launch.
func (m *DesktopWorkspaces) connect(item workspaces.Workspace, target *workspaceWindow) {
	if m.closed || item.AgentOnly() {
		return
	}
	if m.loadErr != nil {
		m.Err = m.loadErr.Error()
		return
	}
	m.CancelConnection()
	m.Err = ""
	if session := m.Sessions[item.ID]; session != nil {
		m.place(item, session, target)
		return
	}
	if item.ID == workspaces.Local && (runtime.GOOS == "windows" || os.Getenv("MIYA_SERVICE") == "0") {
		app := NewChatAppWithController(environment.NewLocal())
		m.Sessions[item.ID] = app
		m.bind(app)
		m.place(item, app, target)
		return
	}
	m.pending, m.target, m.Busy = item, target, true
	owner := m.Active.C
	ctx, cancel := context.WithCancel(owner.State().Ctx)
	m.cancel = cancel
	gen := m.generation
	go func() {
		cl, state, err := m.Connect(ctx, item)
		owner.Dispatch(func() { m.finishConnection(gen, item, cl, state, err) })
	}()
}

func (m *DesktopWorkspaces) finishConnection(gen uint64, item workspaces.Workspace, cl *svcclient.Client, state svcproto.State, err error) {
	if m.closed || gen != m.generation {
		if cl != nil {
			cl.Close()
		}
		return
	}
	defer m.dialogHost().Bump()
	m.Busy = false
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if err == nil && cl == nil {
		err = svcproto.ErrClosed
	}
	if err != nil {
		if cl != nil {
			cl.Close()
		}
		m.Err = err.Error()
		return
	}
	next := m.Store.Clone()
	if item.ID != workspaces.Local {
		item, err = next.Remember(item.Link, item.Name)
	}
	if err != nil {
		cl.Close()
		m.Err = err.Error()
		return
	}
	c := environment.NewMirror()
	c.ConfigureMirror(item.ID != workspaces.Local, func() (*svcclient.Client, svcproto.State, error) { return m.Connect(c.State().Ctx, item) })
	if item.ID != workspaces.Local && item.Link != "" {
		link := item.Link
		c.SetForceReconnect(func() { remote.ReleaseTunnel(link) })
	}
	c.AttachService(cl, state)
	app := NewChatAppWithController(c)
	m.Sessions[item.ID] = app
	m.bind(app)
	target := m.target
	m.target = nil
	m.place(item, app, target)
}

// place saves the workspace and shows its session in target, the main
// window when nil.
func (m *DesktopWorkspaces) place(item workspaces.Workspace, app *App, target *workspaceWindow) {
	next := m.Store.Clone()
	if item.ID != workspaces.Local {
		if _, err := next.Remember(item.Link, item.Name); err != nil {
			m.Err = err.Error()
			return
		}
	}
	if target == nil {
		next.Active = item.ID
	}
	if err := next.Save(); err != nil {
		m.Err = err.Error()
		return
	}
	m.Store, m.Open = next, false
	if m.computers != nil {
		m.computers.close()
	}
	if target == nil {
		m.activate(app)
		return
	}
	m.showInWindow(item.ID, app, target)
}

func (m *DesktopWorkspaces) activate(app *App) {
	if m.Active == app {
		return
	}
	old := m.Active
	old.terminalInput.leave()
	if old.Usage != nil {
		old.stopUsage()
		old.Usage = nil
	}
	m.Active = app
	m.root.Bump()
	app.Sidebar = old.Sidebar
	app.openWindow = m.root.openWindow
	app.Appearance = prefs.NormalizeAppearance(prefs.Load("appearance"))
	app.themed = false
	if uiruntime.CurrentWindow() != nil {
		app.C.EnsurePhoneHost()
		app.startUsage()
	}
	uiruntime.Invalidate()
}

func (m *DesktopWorkspaces) Close() {
	if m.closed {
		return
	}
	m.closed = true
	m.CancelConnection()
	if m.computers != nil {
		m.computers.close()
	}
	for _, ww := range append([]*workspaceWindow(nil), m.windows...) {
		ww.window.Close()
	}
	if p := m.peerDesktop; p != nil {
		p.end("")
		p.window.Close()
	}
	for _, app := range m.Sessions {
		closeWorkspaceSession(app)
	}
}

func closeWorkspaceSession(app *App) {
	app.agentDevice.close()
	app.stopUsage()
	app.closePanels()
	if app.C.State().Cancel != nil {
		app.C.State().Cancel()
	}
	if app.C.State().Remote != nil {
		app.C.State().Remote.Close()
	}
}
