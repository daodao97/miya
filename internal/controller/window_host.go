package controller

import (
	"miya/internal/agent"
	piagent "miya/internal/agent/pi"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	mcpproto "miya/internal/mcp/protocol"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
)

func (c *Controller) CurrentAgentControls() agent.Controls {
	b, t := c.CurrentBackend(), c.Current()
	if t.AgentDevice.ID != "" {
		return b
	}
	// The outgoing conversation's overrides are cleared on a profile switch.
	if _, pid := c.threadSwitchTarget(t.ID); !t.AgentConfig.Set || pid != "" {
		return b
	}
	if pi, ok := b.(*piagent.Adapter); ok {
		t.AgentConfig.Model = pi.ServedModel(t.AgentConfig.Model)
	}
	return conversationControls{Controls: b, option: c.conversationModelOptions(t, b), config: t.AgentConfig, update: func(change mcpproto.AgentConfigChange) {
		if c.Remote != nil {
			c.forward(conversationConfigOp, struct {
				Thread int
				Change mcpproto.AgentConfigChange
			}{t.ID, change})
			return
		}
		if err := c.setConversationAgentConfig(t, change); err != nil {
			c.SetStatus(err.Error())
		}
	}}
}

func (c *Controller) AgentModels(id string) []agent.ModelOption {
	return c.BackendFor(id).ModelOptions()
}

func (c *Controller) AgentSettings() []agent.Setting {
	var out []agent.Setting
	for _, b := range c.Adapters() {
		out = append(out, b.Settings()...)
	}
	return out
}
func (c *Controller) SavedReferenceTitle(ref model.ThreadRef) (string, bool) {
	if ref.Source != c.ReferenceSource {
		return "", false
	}
	saved, ok := c.lookupForkedReference(ref)
	return saved.Title, ok
}
func (c *Controller) ConfigureMirror(remote bool, reconnect func() (*svcclient.Client, svcproto.State, error)) {
	c.Mirror.RemoteHost = remote
	c.Mirror.Reconnect = reconnect
}
func (c *Controller) SetForceReconnect(fn func()) {
	if c.Mirror != nil {
		c.Mirror.ForceReconnect = fn
	}
}
func (c *Controller) EnsurePhoneHost() {
	if c.Remote == nil && DesktopPhone == nil {
		DesktopPhone = NewPhoneHost(c)
	}
}

func (c *Controller) State() *appmodel.WindowState { return &c.WindowState }
