package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	agentpolicy "miya/internal/agent/policy"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/textutil"
)

// DelegatePolicy is the permission of a new conversation the delegate tool
// opens: full permission, so its approvals never wait on a person.
const DelegatePolicy = "never"

func (api *Service) Delegate(r mcpproto.Request) (mcpproto.DelegateResult, error) {
	c := api.host
	caller, err := api.CallerForRequest(r)
	if err != nil {
		return mcpproto.DelegateResult{}, err
	}
	task := strings.TrimSpace(r.Task)
	if task == "" {
		return mcpproto.DelegateResult{}, errors.New("task cannot be empty")
	}
	if api.delegationDepth(caller.ID) >= maxDelegationDepth {
		return mcpproto.DelegateResult{}, fmt.Errorf("Delegation is limited to %d levels. This conversation is itself a delegated task; complete it directly.", maxDelegationDepth)
	}
	var target model.Thread
	if r.Thread != 0 {
		if r.Thread == caller.ID {
			return mcpproto.DelegateResult{}, errors.New("Cannot delegate a task to yourself")
		}
		if api.delegatedFrom(caller.ID, r.Thread) {
			return mcpproto.DelegateResult{}, errors.New("The target session delegated this task to you. You cannot delegate it back.")
		}
		var ok bool
		if target, _, ok = c.ResolveThread(r.Thread); !ok {
			return mcpproto.DelegateResult{}, errors.New("The conversation no longer exists or is unavailable")
		}
	}
	agent := model.ThreadAgent(caller)
	profileID := ""
	if r.Thread != 0 {
		agent = model.ThreadAgent(target)
		profileID = model.ThreadProfileID(target)
	} else if r.Agent != "" {
		if agent = model.NormalizeAgentID(r.Agent); agent == "" {
			return mcpproto.DelegateResult{}, fmt.Errorf("Agent %q not found. Choose %s or %s.", r.Agent, model.AgentCodex, model.AgentClaude)
		}
	}
	text := task
	if !r.NoContext {
		ref := c.ThreadRef(caller)
		if !ref.Valid() {
			return mcpproto.DelegateResult{}, errors.New("The session must be created before its context can be handed off")
		}
		text += "\n\n" + model.ReferenceText(ref, c.ThreadTitle(caller))
	}
	var opts struct {
		ProfileID string `json:"profile_id"`
		Model     string `json:"model"`
		Effort    string `json:"effort"`
	}
	if len(r.Arguments) > 0 {
		_ = json.Unmarshal(r.Arguments, &opts)
	}
	if reqProfile := strings.TrimSpace(opts.ProfileID); reqProfile != "" {
		if r.Thread != 0 && reqProfile != profileID {
			return mcpproto.DelegateResult{}, errors.New("profile_id conflicts with target conversation's bound profile")
		}
		if r.Thread == 0 {
			profileID = reqProfile
		}
	}
	req := model.SendRequest{ThreadID: r.Thread, Agent: agent, ProfileID: profileID, Project: c.ThreadWorkspace(caller.ID), Text: text, MemoryControl: true, Model: opts.Model, Effort: opts.Effort, From: &model.MessageSource{Kind: model.SourceThread, Title: c.ThreadTitle(caller), Ref: c.ThreadRef(caller).URL()}}
	if r.Thread == 0 {
		callerPolicy := agentpolicy.Normalize(caller.PermissionPolicy)
		restricted := caller.ReadOnly || agentpolicy.Unattended(caller.PermissionPolicy) ||
			(caller.Automation != "" && callerPolicy != DelegatePolicy) || strings.HasPrefix(caller.ExecutionID, "task-")
		if restricted {
			if caller.PermissionPolicy != "" {
				req.Policy = callerPolicy
			}
		} else {
			req.Policy = DelegatePolicy
		}
	}
	id := c.Submit(req)
	if id == 0 {
		return mcpproto.DelegateResult{}, errors.New(textutil.FirstNonEmpty(c.LastSubmitError(), "Handoff failed: the target agent is not ready, or the conversation is read-only"))
	}
	c.NoteDelegation(caller, id, msgfmt.ThreadRefTask(task))
	return mcpproto.DelegateResult{Reference: c.ThreadRef(c.ThreadWithID(id)).URL(), Thread: id, Agent: model.ThreadAgent(c.ThreadWithID(id))}, nil
}

// delegationDepth is how many hand-offs led to a conversation.

func (api *Service) delegationDepth(id int) int {
	c := api.host
	depth := 0
	for seen := map[int]bool{id: true}; ; {
		parent, ok := c.ParentOf(id)
		if !ok || seen[parent] {
			return depth
		}
		seen[parent] = true
		id, depth = parent, depth+1
	}
}

// delegatedFrom reports whether ancestor handed work, directly or through
// others, to id.

func (api *Service) delegatedFrom(id, ancestor int) bool {
	c := api.host
	for seen := map[int]bool{id: true}; ; {
		parent, ok := c.ParentOf(id)
		if !ok || seen[parent] {
			return false
		}
		if parent == ancestor {
			return true
		}
		seen[parent] = true
		id = parent
	}
}

const maxDelegationDepth = 2
