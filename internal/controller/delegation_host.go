package controller

import (
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/model"
	"miya/internal/delegation/coordinator"
	"miya/internal/uiruntime"
)

// collaborationHostOf is the background service's controller as a
// collaborationHost.
type collaborationHostOf struct{ c *Controller }

func (h collaborationHostOf) Dispatch(f func()) { h.c.Dispatch(f) }

func (h collaborationHostOf) Invalidate() {
	if h.c.Revision != nil && h.c.SetRevision != nil {
		h.c.SetRevision(h.c.Revision() + 1)
	}
	uiruntime.Invalidate()
}

func (h collaborationHostOf) Thread(id int) model.Thread { return h.c.ThreadWithID(id) }

func (h collaborationHostOf) ThreadByRef(raw string) (model.Thread, bool) {
	return h.c.ThreadByReference(raw)
}

func (h collaborationHostOf) ThreadTitle(t model.Thread) string { return appmodel.ThreadRefTitle(t) }

func (h collaborationHostOf) NextID() int { return h.c.NextID() }

func (h collaborationHostOf) AddThread(project string, t model.Thread) { h.c.AddThread(project, t) }

func (h collaborationHostOf) Update(id int, f func(*model.Thread)) { h.c.Update(id, f) }

func (h collaborationHostOf) DrainQueue(id int) { h.c.drainQueue(id) }

func (h collaborationHostOf) Submit(req model.SendRequest) int {
	// A queued role may have been removed, paused, or had its policy
	// narrowed while waiting for an execution slot. Do not run a stale grant.
	if req.Origin == "delegation" && req.ExecutionID != "" {
		task, err := h.c.Collaboration.Manager.Read(req.ExecutionID)
		if err != nil {
			return 0
		}
		if task.RoleID != "" {
			caller, ok := h.c.ThreadByReference(task.From)
			if !ok {
				return 0
			}
			workspace := h.c.ThreadWorkspace(caller.ID)
			a := coordinator.Args{RoleID: task.RoleID, Project: task.Workspace}
			if a.Project == workspace {
				a.Project = ""
			}
			role, err := h.c.delegationRole(caller, a)
			if err != nil {
				return 0
			}
			for _, limit := range []string{role.Policy, h.c.delegationCallerPolicy(caller, workspace)} {
				policy, err := rolePolicy(req.Policy, limit)
				if err != nil || policy != req.Policy {
					return 0
				}
			}
		}
	}
	return h.c.SubmitExpanded(req)
}

func (h collaborationHostOf) Permission(t model.Thread) string { return h.c.permissionForThread(t) }

func (h collaborationHostOf) AwaitsUser(t model.Thread) bool { return h.c.ThreadAwaitsUser(t) }

func (h collaborationHostOf) TargetUnavailable(t model.Thread) bool {
	return h.c.managedTargetUnavailable(t)
}

func (h collaborationHostOf) Agent(id string) model.AgentStatus { return h.c.agentStatus(id) }

func (h collaborationHostOf) AgentProfile(agentID, profileID string) model.AgentStatus {
	return h.c.agentStatusForProfile(agentID, profileID)
}

func (h collaborationHostOf) StopRun(t model.Thread) { h.c.stopAgentRun(t) }

func (h collaborationHostOf) CodexEpoch(profileID string) (string, bool) {
	client := h.c.codexClientForProfile(profileID)
	if client == nil {
		return "", false
	}
	return client.RuntimeEpoch(), true
}

func (h collaborationHostOf) PrepareRecheck(caller, id string) (any, error) {
	return h.c.PrepareTaskRecheck(caller, id)
}

// The background service's collaboration runs in package coordinator.
type collaborationState = coordinator.Coordinator

type collaborationHost = coordinator.Host

type ManagedExecution = coordinator.Execution

var errManagedCancelled = coordinator.ErrCancelled

var errManagedPaused = coordinator.ErrPaused

func (c *Controller) resumeCollaboration(ref string) async.Reply {
	return c.Collaboration.Resume(ref)
}

func NewCollaboration(c *Controller, dir string) *collaborationState {
	return coordinator.New(collaborationHostOf{c}, c.parentContext(), dir)
}
