package controller

import (
	"errors"
	"slices"

	"miya/internal/agent"
	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/translate"
)

const conversationConfigOp = "threadAgentConfig"

type conversationAgentConfig struct {
	Agent    string              `json:"agent"`
	Model    string              `json:"model"`
	Effort   string              `json:"effort"`
	Policy   string              `json:"permission_policy"`
	Override bool                `json:"conversation_override"`
	Models   []agent.ModelOption `json:"models"`
}

func (h mcpHost) AgentConfig(t model.Thread, change *mcpproto.AgentConfigChange) (any, error) {
	if change != nil {
		if err := h.setConversationAgentConfig(t, *change); err != nil {
			return nil, err
		}
		t = h.ThreadWithID(t.ID)
	}
	b := h.BackendOf(t)
	modelID, effort := conversationAgentValues(t, b)
	return conversationAgentConfig{Agent: b.ID(), Model: modelID, Effort: effort,
		Policy: h.permissionForThread(t), Override: t.AgentConfig.Set, Models: h.conversationModelOptions(t, b)}, nil
}

func conversationAgentValues(t model.Thread, b agent.Controls) (string, string) {
	if t.AgentConfig.Set {
		return t.AgentConfig.Model, t.AgentConfig.Effort
	}
	return b.Model(), b.Effort()
}

func (c *Controller) conversationModelOptions(t model.Thread, b agent.Adapter) []agent.ModelOption {
	if b.ID() == catalog.Antigravity {
		if options := (antigravityAgentHost{agentWorkspace: agentWorkspace{c}, profileID: model.ThreadProfileID(t)}).Metadata(c.ThreadWorkspace(t.ID), true).Models; len(options) > 0 {
			return options
		}
	}
	return b.ModelOptions()
}

func (c *Controller) setConversationAgentConfig(t model.Thread, change mcpproto.AgentConfigChange) error {
	if t.ID == 0 || t.ReadOnly {
		return errors.New("Conversation is unavailable")
	}
	if change.Reset {
		c.Update(t.ID, func(t *model.Thread) { t.AgentConfig = model.AgentConfig{} })
		return nil
	}
	b := c.BackendOf(t)
	modelID, effort := conversationAgentValues(t, b)
	if change.Model != nil {
		modelID = *change.Model
	}
	options := c.conversationModelOptions(t, b)
	index := slices.IndexFunc(options, func(option agent.ModelOption) bool { return option.Value == modelID })
	if index < 0 {
		if change.Model != nil {
			return errors.New("Model is unavailable for this agent")
		}
		if change.Effort != nil {
			effort = *change.Effort
			if effort != "" && !slices.Contains(b.EffortChoices(), effort) {
				return errors.New("Effort is unavailable for the selected model")
			}
		}
		c.Update(t.ID, func(t *model.Thread) {
			t.AgentConfig = model.AgentConfig{Set: true, Model: modelID, Effort: effort}
		})
		return nil
	}
	option := options[index]
	efforts := option.Efforts
	if len(efforts) <= 1 {
		efforts = b.EffortChoices()
	}
	if change.Effort != nil {
		effort = *change.Effort
		if effort != "" && !slices.Contains(efforts, effort) {
			return errors.New("Effort is unavailable for the selected model")
		}
	} else if effort != "" && !slices.Contains(efforts, effort) {
		effort = option.DefaultEffort
	}
	c.Update(t.ID, func(t *model.Thread) {
		t.AgentConfig = model.AgentConfig{Set: true, Model: modelID, Effort: effort}
	})
	return nil
}

type conversationControls struct {
	agent.Controls
	option []agent.ModelOption
	config model.AgentConfig
	update func(mcpproto.AgentConfigChange)
}

func (b conversationControls) Model() string  { return b.config.Model }
func (b conversationControls) Effort() string { return b.config.Effort }
func (b conversationControls) EffortChoices() []string {
	for _, option := range b.option {
		if option.Value == b.config.Model && len(option.Efforts) > 1 {
			return option.Efforts
		}
	}
	if choices := b.Controls.EffortChoices(); len(choices) > 0 {
		return choices
	}
	for _, option := range b.option {
		if option.Value == "" && len(option.Efforts) > 0 {
			return option.Efforts
		}
	}
	return nil
}
func (b conversationControls) SetModel(v string)  { b.update(mcpproto.AgentConfigChange{Model: &v}) }
func (b conversationControls) SetEffort(v string) { b.update(mcpproto.AgentConfigChange{Effort: &v}) }

// ApplicationConfig projects display settings only. Provider credentials,
// process environments and other raw service preferences stay with their owners.
func (h mcpHost) ApplicationConfig() any {
	type agentDefaults struct {
		Agent   string `json:"agent"`
		Model   string `json:"model"`
		Effort  string `json:"effort"`
		Enabled bool   `json:"enabled"`
	}
	var agents []agentDefaults
	enabled := h.AgentSwitches()
	for _, adapter := range h.Adapters() {
		id := adapter.ID()
		agents = append(agents, agentDefaults{Agent: id, Model: adapter.Model(), Effort: adapter.Effort(), Enabled: enabled[id]})
	}
	return struct {
		Locale           string             `json:"locale"`
		PermissionPolicy string             `json:"default_permission_policy"`
		Translation      translate.Settings `json:"translation"`
		Agents           []agentDefaults    `json:"agents"`
	}{Locale: h.Locale(), PermissionPolicy: h.SelectedPermissionPolicy(), Translation: h.Translation, Agents: agents}
}
