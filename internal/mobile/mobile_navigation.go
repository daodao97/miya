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
	nav := m.Router()
	switch cur := nav.Path(); {
	case cur == path:
	case cur == "/":
		nav.Push(path)
	case mobilePageHasDrawer(cur):
		// Switching between top-level drawer destinations replaces the active
		// drawer page so hidden /thread pages never linger and compete for
		// m.View.footer or m.View.Lists.
		nav.ReplaceForward(path)
	default:
		// Leaving a child page (such as /desktop or /settings/language) for a
		// drawer destination drops any earlier drawer page from history.
		nav.Reset("/")
		if path != "/" {
			nav.Push(path)
		}
	}
	m.Refresh()
}

func (m *App) navigationBack(path string) {
	label, glyph := tr("Back"), "chevron-left"
	if mobilePageHasDrawer(path) {
		label, glyph = tr("Open sidebar"), "layout-sidebar"
	}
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
func (m *App) openMessageLink(link string) bool {
	if _, ok := model.ParseThreadURL(link); ok {
		m.openCollaborationThread(link)
		return true
	}
	cwd := m.ComposerProject()
	if rel, ok := msgfmt.LocalFileLink(cwd, link); ok {
		if project, file, found := m.messageFileTarget(rel); found {
			m.openProjectFile(project, file)
			return true
		}
	}
	if file, ok := msgfmt.RemoteFileLink(cwd, link); ok {
		m.openRemoteFile(file)
		return true
	}
	if port, path, ok := webservice.LocalLink(link); ok {
		m.openLocalWebLink(port, path)
		return true
	}
	if ui.SafeToOpen(link) {
		go mygo.Shell.OpenExternal(link)
	}
	return true
}
