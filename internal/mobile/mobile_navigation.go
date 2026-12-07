package mobile

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	webservice "miya/internal/runtime/web"
)

// Primary destinations belong to the drawer; only their child pages pop
// the navigation stack. Rendering, buttons and edge gestures share this rule.
func mobilePageHasDrawer(path string) bool {
	switch path {
	case "/", "/thread", "/bots", "/automations", "/memory", "/settings", "/desktops":
		return true
	}
	return false
}

func (m *App) OpenDrawerPage(path string) {
	m.Menu = false
	m.DrawerSearch, m.DrawerQuery = false, ""
	m.Router().Push(path)
	m.Refresh()
}

func (m *App) navigationBack(path string) {
	label, glyph := tr("Back"), "chevron-left"
	if mobilePageHasDrawer(path) {
		label, glyph = tr("Open sidebar"), "layout-sidebar"
	}
	// TODO(mygo 1.0): this handler changes m.Menu, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	m.navCircle("back", label, glyph, 20, path).Expanded(m.DrawerVisible).OnClick(func() {
		defer m.Refresh()
		if mobilePageHasDrawer(path) {
			m.Menu = true
		} else {
			m.Router().Back()
		}
	})
}

// File links resolve on the paired desktop, even when opened from a phone.
func (m *App) openMessageLink(link string) {
	if _, ok := model.ParseThreadURL(link); ok {
		m.openCollaborationThread(link)
		return
	}
	cwd := m.ComposerProject()
	if rel, ok := msgfmt.LocalFileLink(cwd, link); ok {
		if project, file, found := m.messageFileTarget(rel); found {
			m.openProjectFile(project, file)
			return
		}
	}
	if file, ok := msgfmt.RemoteFileLink(cwd, link); ok {
		m.openRemoteFile(file)
		return
	}
	if port, path, ok := webservice.LocalLink(link); ok {
		m.openLocalWebLink(port, path)
		return
	}
	if ui.SafeToOpen(link) {
		go mygo.Shell.OpenExternal(link)
	}
}
