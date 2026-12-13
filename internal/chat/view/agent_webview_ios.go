package view

import (
	"github.com/egoist/mygo"

	"miya/internal/agentui/sandbox"
	"miya/internal/mobile/miyanative"
)

type pageWebView = miyanative.AgentPage

// MyGo sessions are desktop-only. The plugin creates a nonpersistent
// WKWebView without the app's script handlers, in the same layout slot.
func newPageWebView(w *mygo.Window, srv *sandbox.Server, _ string, fail func(error)) (*pageWebView, error) {
	return miyanative.NewAgentPage(w, srv.URL, srv.FrameURL(), fail)
}
