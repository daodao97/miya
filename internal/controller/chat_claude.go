package controller

import (
	claudeagent "miya/internal/agent/claude"
	claudenative "miya/internal/agent/claude/native"
	"miya/internal/chat/model"
	"miya/internal/interaction"
)

func (c *Controller) claudeAdapterFor(profileID string) *claudeagent.Adapter {
	return claudeagent.New(claudeAgentHost{agentWorkspace: agentWorkspace{c}, profileID: profileID})
}
func (c *Controller) claudeAdapter() *claudeagent.Adapter {
	return c.claudeAdapterFor("")
}
func (c *Controller) LoadClaudeHistory(t model.Thread) {
	c.claudeAdapterFor(model.ThreadProfileID(t)).LoadHistory(t)
}
func (c *Controller) FinishClaude(id int, cwd string, err error) {
	c.claudeAdapterFor(model.ThreadProfileID(c.ThreadWithID(id))).Finish(id, cwd, err)
}
func (c *Controller) HandleClaude(id int, f claudenative.Frame) {
	c.claudeAdapterFor(model.ThreadProfileID(c.ThreadWithID(id))).Handle(id, f)
}
func (c *Controller) RespondClaude(a interaction.Request, r any) bool {
	return c.claudeAdapter().RespondLegacy(a, r)
}
