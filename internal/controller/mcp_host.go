package controller

import (
	"context"
	"encoding/json"

	"miya/internal/appmodel"
	"miya/internal/automation"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/delegation"
	"miya/internal/delegation/coordinator"
	"miya/internal/interaction"
	mcpproto "miya/internal/mcp/protocol"
	mcpservice "miya/internal/mcp/service"
)

func (c *Controller) MCP() *mcpservice.Service { return mcpservice.New(mcpHost{c}) }

type mcpHost struct{ *Controller }

func (h mcpHost) Cwd() string                                  { return h.Controller.Cwd }
func (h mcpHost) ReferenceSource() string                      { return h.Controller.ReferenceSource }
func (h mcpHost) ProjectThreads(project string) []model.Thread { return h.projectThreads(project) }
func (h mcpHost) ThreadTitle(t model.Thread) string            { return appmodel.ThreadRefTitle(t) }
func (h mcpHost) ResolveThread(id int) (model.Thread, []model.Message, bool) {
	return h.resolveThreadRef(id)
}
func (h mcpHost) ReferenceState(ref model.ThreadRef) (bool, bool) {
	_, known := h.lookupForkedReference(ref)
	return known, h.referenceLoading[ref.Canonical()]
}
func (h mcpHost) PrefetchThread(id int) { h.prefetchThread(id) }
func (h mcpHost) ThreadPacket(t model.Thread, messages []model.Message) string {
	return threadPacket(t, messages)
}
func (h mcpHost) LastSubmitError() string { return h.Controller.LastSubmitError }
func (h mcpHost) ParentOf(id int) (int, bool) {
	parent, ok := h.DelegationParent[id]
	return parent, ok
}
func (h mcpHost) NoteDelegation(caller model.Thread, id int, task string) {
	h.noteHandoffs([]model.Thread{caller}, id, task)
	if h.DelegationParent == nil {
		h.DelegationParent = map[int]int{}
	}
	if _, ok := h.DelegationParent[id]; !ok && id != caller.ID {
		h.DelegationParent[id] = caller.ID
	}
}
func (h mcpHost) Collaboration() *coordinator.Coordinator { return h.Controller.Collaboration }
func (h mcpHost) StartCollaboration(t model.Thread, name string, a coordinator.Args) (any, error) {
	return h.startCollaboration(t, name, a)
}
func (h mcpHost) PrepareDelegation(t model.Thread, a coordinator.Args) (delegation.StartInput, error) {
	return h.prepareDelegation(t, a)
}
func (h mcpHost) AgentList(t model.Thread) map[string]any {
	return h.agentList(h.ThreadWorkspace(t.ID))
}
func (h mcpHost) Automations() *automation.Runner { return h.Auto }
func (h mcpHost) AskUserScoped(caller model.Thread, reason, detail, scope string) (json.RawMessage, chan bool) {
	return h.Controller.AskUserScoped(caller, reason, detail, scope)
}
func (h mcpHost) RememberedApprovalScope(scope string) bool {
	return h.Controller.RememberedApprovalScope(scope)
}
func (h mcpHost) WaitUser(id json.RawMessage, ch chan bool) bool { return h.waitUser(id, ch) }
func (h mcpHost) WaitUserContext(ctx context.Context, id json.RawMessage, ch chan bool) bool {
	return h.waitUserContext(ctx, id, ch)
}
func (h mcpHost) OnMain(f func() (any, error)) (any, error) { return h.onMain(f) }
func (h mcpHost) Approvals() []interaction.Request     { return h.Controller.Approvals() }
func (h mcpHost) SetApprovals(v []interaction.Request) { h.Controller.SetApprovals(v) }
func (h mcpHost) BotIDForWorkspace(path string) string { return h.Controller.BotIDForWorkspace(path) }
func (h mcpHost) IsRegisteredProject(path string) bool {
	return h.Controller.IsRegisteredProject(path)
}
func (h mcpHost) RegisteredProjects() []mcpproto.ProjectInfo {
	return h.Controller.RegisteredProjects()
}
func (h mcpHost) BotsList() []bot.View { return h.Controller.BotViews() }
func (h mcpHost) ForgetBotMemory(workspace, fact string) (bool, error) {
	return h.Controller.ForgetBotMemory(workspace, fact)
}
func (h mcpHost) BotRules(workspace string) ([]string, error) {
	return h.Controller.BotRules(workspace)
}
func (h mcpHost) AddBotRule(workspace, rule string) ([]string, bool, error) {
	return h.Controller.AddBotRule(workspace, rule)
}
func (h mcpHost) RemoveBotRule(workspace, selector string) ([]string, string, bool, error) {
	return h.Controller.RemoveBotRule(workspace, selector)
}

var _ mcpservice.Host = mcpHost{}
