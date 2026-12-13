package view

import (
	"encoding/json"
	"errors"

	"github.com/egoist/mygo"

	"miya/internal/agentui/sandbox"
)

type pageWebView struct {
	*mygo.PluginView
	off func()
}

// MyGo sessions are desktop-only. The plugin creates a nonpersistent
// WKWebView without the app's script handlers, in the same layout slot.
func newPageWebView(w *mygo.Window, srv *sandbox.Server, _ string, fail func(error)) (*pageWebView, error) {
	v, err := mygo.NewPluginView(w, "miya.agentPage", map[string]string{"url": srv.URL, "frame": srv.FrameURL()})
	if err != nil {
		return nil, err
	}
	off := mygo.Native("miya").On("agentPageFailed", func(data []byte) {
		var e struct {
			ID      int
			Message string
		}
		if json.Unmarshal(data, &e) == nil && e.ID == v.ID {
			fail(errors.New(e.Message))
		}
	})
	return &pageWebView{PluginView: v, off: off}, nil
}

func (p *pageWebView) Destroy() {
	p.off()
	p.PluginView.Destroy()
}
