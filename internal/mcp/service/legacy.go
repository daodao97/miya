package service

import (
	"encoding/json"
	"errors"

	agentpolicy "miya/internal/agent/policy"
	"miya/internal/async"
	"miya/internal/chat/model"
	"miya/internal/delegation/coordinator"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/textutil"
)

// Older tools keep their default wait and context choices. Their result lookup
// is still pinned to the accepted TaskID, never the target's latest turn.

func (api *Service) LegacyDelegate(r mcpproto.Request, caller model.Thread) (any, error) {
	c := api.host
	if c.Collaboration() == nil || c.Collaboration().LoadError != nil || c.Collaboration().Manager == nil {
		return nil, errors.New("STORAGE_UNAVAILABLE: Collaboration storage is unavailable")
	}
	var raw struct {
		Task           string `json:"task"`
		Agent          string `json:"agent"`
		ProfileID      string `json:"profile_id"`
		Thread         string `json:"thread_id"`
		IncludeContext *bool  `json:"include_context"`
		Model          string `json:"model"`
		Effort         string `json:"effort"`
	}
	if err := json.Unmarshal(r.Arguments, &raw); err != nil {
		return nil, err
	}
	a := coordinator.Args{RequestID: textutil.NewID(), Agent: raw.Agent, ProfileID: raw.ProfileID, Thread: raw.Thread, Task: raw.Task, Context: "caller_summary", Notify: "none", Model: raw.Model, Effort: raw.Effort}
	if raw.IncludeContext != nil && !*raw.IncludeContext {
		a.Context = "none"
	}
	in, err := c.PrepareDelegation(caller, a)
	if err != nil {
		return nil, err
	}
	// A new conversation from an interactive top-level delegate call runs with
	// full permission; restricted, unattended, automation, or nested callers
	// stay clamped to their effective policy.
	if raw.Thread == "" {
		restricted := caller.ReadOnly || agentpolicy.Unattended(caller.PermissionPolicy) || agentpolicy.Unattended(in.Effective.Policy) ||
			(caller.Automation != "" && in.Effective.Policy != DelegatePolicy) || in.ParentTaskID != ""
		if !restricted {
			in.Effective.Policy = DelegatePolicy
		}
	}
	s := c.Collaboration()
	return async.Reply(func() (any, error) {
		return s.Call(func() (any, error) {
			task, err := s.Create(in)
			if err != nil {
				return nil, err
			}
			return mcpproto.DelegateResult{TaskID: task.ID, Reference: task.Target, Agent: task.Agent}, nil
		})
	}), nil
}

func (api *Service) LegacyTaskRead(r mcpproto.Request, caller model.Thread) (any, error) {
	c := api.host
	if c.Collaboration() == nil {
		return nil, errors.New("EXECUTION_ASSOCIATION_LOST: Original task identity cannot be recovered")
	}
	if c.Collaboration().LoadError != nil || c.Collaboration().Manager == nil {
		return nil, errors.New("STORAGE_UNAVAILABLE: Original task storage is unavailable")
	}
	m := c.Collaboration().Manager
	if _, err := m.Read(r.TaskID); err != nil {
		return nil, errors.New("EXECUTION_ASSOCIATION_LOST: The original execution is unavailable; inspect the target manually")
	}
	if !m.CanAccess(c.ThreadRef(caller).URL(), r.TaskID) {
		return nil, errors.New("ACCESS_DENIED: Task is not visible")
	}
	task, err := m.Read(r.TaskID)
	if err != nil {
		return nil, err
	}
	return coordinator.TaskPublic(task), nil
}
