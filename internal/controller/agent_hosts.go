package controller

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"miya/internal/agent"
	claudeagent "miya/internal/agent/claude"
	claude "miya/internal/agent/claude/native"
	codexagent "miya/internal/agent/codex"
	codexnative "miya/internal/agent/codex/native"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/interaction"
)

type agentWorkspace struct{ *Controller }

func (h agentWorkspace) Context() context.Context         { return h.parentContext() }
func (h agentWorkspace) Cwd() string                      { return h.Controller.Cwd }
func (h agentWorkspace) Threads() []model.Thread          { return h.Controller.Threads() }
func (h agentWorkspace) SetThreads(v []model.Thread)      { h.Controller.SetThreads(v) }
func (h agentWorkspace) SetStatus(v string)               { h.Controller.SetStatus(v) }
func (h agentWorkspace) RemoveRequest(id json.RawMessage) { h.removeRequest(id) }
func (h agentWorkspace) FinishRewind(id, message int, text string, err error, apply func(*model.Thread)) {
	h.finishRewind(id, message, text, err, apply)
}
func (h agentWorkspace) PermissionForThread(t model.Thread) string { return h.permissionForThread(t) }

var _ agent.Workspace = agentWorkspace{}

type codexAgentHost struct {
	agentWorkspace
	profileID string
}

func (h codexAgentHost) Snapshot() codexagent.State {
	return h.Controller.codexSnapshotForProfile(h.profileID)
}
func (h codexAgentHost) Connect() { h.ConnectProfile(h.profileID) }
func (h codexAgentHost) RemoveRequest(id json.RawMessage) {
	h.removeRequestForProfile(h.profileID, id)
}
func (h codexAgentHost) SelectModel(v string) {
	pid := h.Controller.normalizeCodexProfileID(h.profileID)
	rt := h.Controller.codexRuntimes().Ensure(pid)
	rt.Model = v
	rt.Effort = ""
	for _, m := range rt.Models {
		if m.Model == v {
			rt.Effort = SavedCodexEffort(m)
			break
		}
	}
	if h.Controller.isPrimaryCodexProfile(pid) && h.Controller.SetModel != nil && h.Controller.SetEffort != nil {
		h.Controller.SelectModel(v)
	}
}
func (h codexAgentHost) SelectEffort(v string) {
	pid := h.Controller.normalizeCodexProfileID(h.profileID)
	rt := h.Controller.codexRuntimes().Ensure(pid)
	rt.Effort = v
	if h.Controller.isPrimaryCodexProfile(pid) {
		h.setCodexEffort(v)
	}
}
func (h codexAgentHost) GoalCommand(r model.SendRequest) (int, string) { return h.CodexGoalCommand(r) }
func (h codexAgentHost) SetFastMode(v bool)                            { h.fastMode = v }

var _ codexagent.Host = codexAgentHost{}

type claudeAgentHost struct {
	agentWorkspace
	profileID string
}

func (h claudeAgentHost) Snapshot() claudeagent.State {
	return h.Controller.claudeSnapshotForProfile(h.profileID)
}
func (h claudeAgentHost) Run(id int) *claude.Client           { return h.ClaudeRuns[id] }
func (h claudeAgentHost) Discover()                           { h.loadClaudeSessions() }
func (h claudeAgentHost) RemoveThread(id int, session string) { h.removeThreadLocal(id, session) }
func (h claudeAgentHost) SetCommand(v string)                 { h.setClaudeCommandForProfile(h.profileID, v) }
func (h claudeAgentHost) SetModel(v string)                   { h.setClaudeModelForProfile(h.profileID, v) }
func (h claudeAgentHost) SetEffort(v string)                  { h.setClaudeEffortForProfile(h.profileID, v) }
func (h claudeAgentHost) Commands(project string, load bool) ([]model.ComposerChoice, bool) {
	return h.claudeHostCommands(h.profileID, project, load)
}

var _ claudeagent.Host = claudeAgentHost{}

func (h agentWorkspace) Enqueue(id int, r model.SendRequest) int { return h.enqueue(id, r) }
func (h agentWorkspace) DrainQueue(id int)                       { h.drainQueue(id) }
func (h agentWorkspace) Upsert(t *model.Thread, m model.Message) { h.upsert(t, m) }
func (h agentWorkspace) Approvals() []interaction.Request        { return h.Controller.Approvals() }
func (h agentWorkspace) SetApprovals(v []interaction.Request)    { h.Controller.setAgentApprovals(v) }
func (h agentWorkspace) BindExecution(ctx context.Context, id, target, epoch string) error {
	return h.persistManagedExecutionBinding(ctx, id, target, epoch)
}
func (h agentWorkspace) Cancelled(err error) bool { return errors.Is(err, errManagedCancelled) }
func (h agentWorkspace) FinishPausedDelivery(id string, err error) bool {
	if !errors.Is(err, errManagedPaused) || !strings.HasPrefix(id, "delivery-") {
		return false
	}
	s := h.Collaboration
	s.Post(func() {
		if e := s.Manager.DeliveryOutcome(id, "", "not_started", err.Error()); e == nil {
			s.Release(id)
		}
	})
	return true
}
func (h claudeAgentHost) SetRun(id int, run *claude.Client) {
	if run == nil {
		delete(h.ClaudeRuns, id)
		return
	}
	if h.ClaudeRuns == nil {
		h.ClaudeRuns = map[int]*claude.Client{}
	}
	h.ClaudeRuns[id] = run
}
func (h claudeAgentHost) HistoryLoading(done chan struct{}) { h.ClaudeHistoryDone = done }
func (h claudeAgentHost) ReserveExecutionEpoch(id, epoch string) string {
	if execution := h.Collaboration.Execution(id); execution != nil {
		execution.Epoch = epoch
		return epoch
	}
	return ""
}
func (h claudeAgentHost) NoteRuntime(t model.Thread) { h.noteRuntime(t) }
func (h claudeAgentHost) ManagedStarted(id int)      { h.managedClaudeStarted(id) }
func (h claudeAgentHost) ManagedResult(id int, state dg.State, turn string) {
	h.managedClaudeResult(id, state, turn)
}
func (h claudeAgentHost) NoteModel(model string) { h.NoteClaudeModelForProfile(h.profileID, model) }
func (h claudeAgentHost) RefreshModels()         { h.RefreshClaudeModelsForProfile(h.profileID) }

func (c *Controller) codexAdapter() *codexagent.Adapter {
	return c.codexAdapterFor("")
}
func (h codexAgentHost) RemoveThread(id int, session string) { h.removeThreadLocal(id, session) }
func (h codexAgentHost) FindThread(session string) model.Thread {
	pid := h.Controller.normalizeCodexProfileID(h.profileID)
	for _, t := range h.Controller.Threads() {
		if t.ServerID != "" && t.ServerID == session && model.ThreadAgent(t) == model.AgentCodex && model.ThreadProfileID(t) == pid {
			return t
		}
	}
	for path, threads := range h.ProjectCache {
		if path == h.Controller.Cwd {
			continue
		}
		for _, t := range threads {
			if t.ServerID != "" && t.ServerID == session && model.ThreadAgent(t) == model.AgentCodex && model.ThreadProfileID(t) == pid {
				return t
			}
		}
	}
	return model.Thread{}
}
func (h codexAgentHost) NoteRuntime(t model.Thread) { h.noteRuntime(t) }
func (h codexAgentHost) AccountUpdated(f codexnative.Frame) {
	pid := h.Controller.normalizeCodexProfileID(h.profileID)
	if h.Controller.isPrimaryCodexProfile(pid) {
		h.quotaFrame(f)
		h.RefreshAccount()
	}
}
func (h codexAgentHost) BeforeInputFailed(id, reason string) { h.managedBeforeInputFailed(id, reason) }
func (h codexAgentHost) RefreshGoal(id int)                  { h.refreshCodexGoal(id) }
