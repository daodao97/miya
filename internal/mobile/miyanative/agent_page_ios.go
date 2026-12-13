package miyanative

import (
	"encoding/json"
	"errors"

	"github.com/egoist/mygo"
)

type AgentPage struct {
	*mygo.PluginView
	off func()
}

func NewAgentPage(w *mygo.Window, url, frame string, fail func(error)) (*AgentPage, error) {
	v, err := mygo.NewPluginView(w, "miya.agentPage", map[string]string{"url": url, "frame": frame})
	if err != nil {
		return nil, err
	}
	off := mygo.Native(pluginID).On("agentPageFailed", func(data []byte) {
		var e struct {
			ID      int
			Message string
		}
		if json.Unmarshal(data, &e) == nil && e.ID == v.ID {
			fail(errors.New(e.Message))
		}
	})
	return &AgentPage{PluginView: v, off: off}, nil
}

func (p *AgentPage) Destroy() {
	p.off()
	p.PluginView.Destroy()
}
