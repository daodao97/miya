package desktopui

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"miya/internal/prefs"
	"miya/internal/uiruntime"
)

// workspaceWindow is a window of its own showing one workspace beside the
// main window. A workspace shows in at most one window at a time, so each
// session's sidebar, panels and drafts belong to a single window.
type workspaceWindow struct {
	id     string
	window *mygo.Window
}

// workspaceWindowOpener opens a workspace window. The desktop app installs
// it; without it (tests, no window system) workspaces always open in place.
var workspaceWindowOpener func(*DesktopWorkspaces, *workspaceWindow) *mygo.Window

// windowFor is the window of its own showing the workspace, if any.
func (m *DesktopWorkspaces) windowFor(id string) *workspaceWindow {
	for _, ww := range m.windows {
		if ww.id == id {
			return ww
		}
	}
	return nil
}

// windowShowing is the window of its own drawing app, nil for the main
// window or a session not on screen.
func (m *DesktopWorkspaces) windowShowing(app *App) *workspaceWindow {
	if app == nil {
		return nil
	}
	for _, ww := range m.windows {
		if m.Sessions[ww.id] == app {
			return ww
		}
	}
	return nil
}

// hostWindow is the window drawing app: its own workspace window, or the
// main window.
func (app *App) hostWindow() *mygo.Window {
	if m := app.WorkspaceHub; m != nil {
		if ww := m.windowShowing(app); ww != nil && ww.window != nil && !ww.window.IsDestroyed() {
			return ww.window
		}
	}
	return mainWindow()
}

func (m *DesktopWorkspaces) workspaceTitle(id string) string {
	item, _ := m.Store.Find(id)
	return workspaceLabel(item)
}

// showInWindow shows the session in ww, opening the window when it has none.
func (m *DesktopWorkspaces) showInWindow(id string, app *App, ww *workspaceWindow) {
	ww.id = id
	app.openWindow = m.root.openWindow
	app.Appearance = prefs.NormalizeAppearance(prefs.Load("appearance"))
	app.themed = false
	if ww.window == nil || ww.window.IsDestroyed() {
		if workspaceWindowOpener == nil {
			return
		}
		ww.window = workspaceWindowOpener(m, ww)
		m.windows = append(m.windows, ww)
	} else {
		ww.window.SetTitle(m.workspaceTitle(id))
		ww.window.Invalidate()
	}
	ww.window.Show()
	ww.window.Focus()
	mygo.App.Focus()
	// A detached workspace has no menu bar usage tray to start.
	app.preloadUsageStats()
}

// openWorkspaceWindow is the desktop's workspaceWindowOpener.
func openWorkspaceWindow(m *DesktopWorkspaces, ww *workspaceWindow) *mygo.Window {
	app := m.Sessions[ww.id]
	opts := mygo.WindowOptions{
		Title:                m.workspaceTitle(ww.id),
		Width:                1180,
		Height:               820,
		MinWidth:             780,
		MinHeight:            580,
		TitleBarStyle:        mygo.TitleBarHidden,
		TitleBarHeight:       platformTitleBarHeight(),
		TrafficLightPosition: &mygo.Point{X: 18, Y: 14},
		BackgroundColor:      windowBackground(app),
		Content:              ui.View(func() { m.renderWorkspaceWindow(ww) }),
	}
	if runtime.GOOS == "darwin" {
		opts.Vibrancy = mygo.VibrancySidebar
	}
	w := mygo.NewWindow(opts)
	remove := uiruntime.AddCompanionWindow(w)
	w.OnFocus(func() {
		w.Update(func() {
			if app := m.Sessions[ww.id]; app != nil {
				if app.inConversation() {
					app.RequestDesktopRead(app.C.Current())
					app.MarkVisibleThreadRead()
				}
				if app.Section == "" {
					app.forceRefreshRepoStatus(app.repoRootFor(app.C.Current()))
				}
			}
		})
	})
	w.OnBlur(func() {
		if app := m.Sessions[ww.id]; app != nil {
			app.terminalInput.leave()
		}
	})
	w.OnClosed(func() {
		remove()
		if p := m.computers; p != nil && p.app == m.Sessions[ww.id] {
			p.close()
		}
		if app := m.Sessions[ww.id]; app != nil {
			app.closePanels()
		}
		for i, other := range m.windows {
			if other == ww {
				m.windows = append(m.windows[:i:i], m.windows[i+1:]...)
				break
			}
		}
		if m.from != nil && m.Sessions[ww.id] == m.from {
			m.from = nil
		}
		if m.target == ww {
			m.CancelConnection()
		}
		uiruntime.Invalidate()
	})
	return w
}

func (m *DesktopWorkspaces) renderWorkspaceWindow(ww *workspaceWindow) {
	app := m.Sessions[ww.id]
	if app == nil {
		return
	}
	app.syncMiyaUpdate()
	app.renderWorkspace()
}
