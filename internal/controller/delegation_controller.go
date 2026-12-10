package controller

import (
	"context"
	"errors"
	"fmt"
	agentpolicy "miya/internal/agent/policy"
	"slices"
	"strings"

	agentpkg "miya/internal/agent"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/delegation/coordinator"
)

func (c *Controller) ThreadByReference(raw string) (model.Thread, bool) {
	ref, ok := model.ParseThreadURL(raw)
	if !ok || ref.Source != c.ReferenceSource {
		return model.Thread{}, false
	}
	for _, t := range c.AllThreads() {
		if c.ThreadRef(t) == ref {
			return t, true
		}
	}
	return model.Thread{}, false
}

func (c *Controller) prepareDelegation(caller model.Thread, a coordinator.Args) (dg.StartInput, error) {
	from := c.ThreadRef(caller).URL()
	if from == "" {
		return dg.StartInput{}, errors.New("CALLER_UNAVAILABLE: The initiating session is not created yet")
	}
	agent := a.Agent
	reqProfile := strings.TrimSpace(a.ProfileID)
	profileID := ""
	callerWorkspace := c.ThreadWorkspace(caller.ID)
	_, callerIsBot := c.BotForPath(callerWorkspace)
	var target model.Thread
	if a.Thread != "" {
		var ok bool
		target, ok = c.ThreadByReference(a.Thread)
		if !ok {
			return dg.StartInput{}, errors.New("THREAD_NOT_FOUND: Target is unavailable")
		}
		agent = model.ThreadAgent(target)
		profileID = model.ThreadProfileID(target)
		if reqProfile != "" && reqProfile != profileID {
			return dg.StartInput{}, errors.New("INVALID_ARGUMENT: profile_id conflicts with target conversation's bound profile")
		}
		targetWorkspace := c.ThreadWorkspace(target.ID)
		if targetWorkspace != callerWorkspace && !(callerIsBot && c.IsRegisteredProject(targetWorkspace)) {
			return dg.StartInput{}, errors.New("ACCESS_DENIED: Target belongs to another project")
		}
		if target.Busy || target.Loading || target.TaskPending || target.ReadOnly || len(target.Queue) > 0 {
			return dg.StartInput{}, errors.New("THREAD_BUSY: Target is not idle and writable")
		}
		if c.managedTargetUnavailable(target) {
			return dg.StartInput{}, errors.New("THREAD_BUSY: Target owns an active native goal or schedule")
		}
		if !target.HistoryLoaded {
			c.prefetchThread(target.ID)
			return dg.StartInput{}, errors.New("CONTEXT_LOADING: Target history is not loaded")
		}
	} else {
		if reqProfile != "" {
			if len(c.Profiles.Profiles) > 0 {
				p, ok := c.Profiles.Find(reqProfile)
				if !ok {
					return dg.StartInput{}, fmt.Errorf("INVALID_ARGUMENT: Unknown profile %q", reqProfile)
				}
				if agent != "" {
					norm := model.NormalizeAgentID(agent)
					if norm == "" || norm != p.Agent {
						return dg.StartInput{}, errors.New("INVALID_ARGUMENT: profile_id does not belong to the requested agent")
					}
				}
				agent = p.Agent
				profileID = p.ID
			} else {
				if agent == "" {
					agent = model.ThreadAgent(caller)
				}
				if agent = model.NormalizeAgentID(agent); agent == "" || !registeredBackend(agent) {
					return dg.StartInput{}, errors.New("INVALID_ARGUMENT: Unknown agent")
				}
				profileID = reqProfile
			}
		} else {
			if agent == "" {
				agent = model.ThreadAgent(caller)
			}
			if agent = model.NormalizeAgentID(agent); agent == "" || !registeredBackend(agent) {
				return dg.StartInput{}, errors.New("INVALID_ARGUMENT: Unknown agent")
			}
			profileID = c.DefaultProfileID(agent)
		}
	}
	if agent = model.NormalizeAgentID(agent); agent == "" || !registeredBackend(agent) {
		return dg.StartInput{}, errors.New("INVALID_ARGUMENT: Unknown agent")
	}
	if target.ID == 0 && reqProfile == "" && !c.agentAvailable(agent) {
		return dg.StartInput{}, fmt.Errorf("AGENT_UNAVAILABLE: %s is unavailable for new conversations", model.AgentName(agent))
	}
	var backend agentpkg.Adapter
	var b model.AgentStatus
	if len(c.Profiles.Profiles) > 0 && profileID != "" {
		resolved, err := c.BackendForProfile(profileID)
		if err != nil {
			return dg.StartInput{}, fmt.Errorf("AGENT_UNAVAILABLE: %v", err)
		}
		backend = resolved
		b = c.agentStatusForProfile(agent, profileID)
	} else {
		backend = c.BackendFor(agent)
		b = c.agentStatus(agent)
	}
	if !b.Ready {
		return dg.StartInput{}, fmt.Errorf("AGENT_UNAVAILABLE: %s is not connected", b.Name)
	}
	if a.Model != "" && !slices.Contains(b.ModelChoices, a.Model) {
		return dg.StartInput{}, errors.New("INVALID_ARGUMENT: Model is unavailable")
	}
	effectiveModel := a.Model
	if effectiveModel == "" {
		effectiveModel = b.Model
	}
	effortChoices := modelEffortChoices(backend, effectiveModel)
	if a.Effort != "" && !slices.Contains(effortChoices, a.Effort) {
		return dg.StartInput{}, errors.New("INVALID_ARGUMENT: Thinking option is unavailable")
	}
	if a.Context != "" && a.Context != "none" && a.Context != "caller_summary" {
		return dg.StartInput{}, errors.New("INVALID_ARGUMENT: Unsupported context selection")
	}
	if a.Notify != "" && a.Notify != "none" && a.Notify != "on_finish" {
		return dg.StartInput{}, errors.New("INVALID_ARGUMENT: Unsupported notification selection")
	}
	if err := c.checkDelegationAccess(caller, a); err != nil {
		return dg.StartInput{}, err
	}
	text := a.Task
	if a.Context == "caller_summary" {
		if !caller.HistoryLoaded {
			return dg.StartInput{}, errors.New("CONTEXT_LOADING: Caller history is not loaded")
		}
		text += "\n\n" + model.ReferenceText(c.ThreadRef(caller), appmodel.ThreadRefTitle(caller))
	}
	expanded, _, err := ExpandThreadRefs(text, c.ThreadRef(target), c.ResolveReference)
	if err != nil {
		return dg.StartInput{}, err
	}
	model, effort := a.Model, a.Effort
	if model == "" {
		model = b.Model
	}
	if effort == "" && b.Effort != "" && slices.Contains(effortChoices, b.Effort) {
		effort = b.Effort
	}
	workspace := callerWorkspace
	if target.ID != 0 {
		workspace = c.ThreadWorkspace(target.ID)
	} else if a.Project != "" && a.Project != callerWorkspace {
		if !callerIsBot {
			return dg.StartInput{}, errors.New("ACCESS_DENIED: Only a Bot conversation can start tasks in another project")
		}
		if !c.IsRegisteredProject(a.Project) {
			return dg.StartInput{}, errors.New("INVALID_ARGUMENT: Project is not registered in Miya. Use list_projects to see available projects.")
		}
		workspace = a.Project
	}
	policy := ""
	switch a.Access {
	case "full":
		policy = "never"
	case agentpolicy.Read, agentpolicy.Edit:
		policy = a.Access
	default:
		if target.ID != 0 {
			policy = c.permissionForThread(target)
		} else if callerIsBot {
			policy = c.delegationCallerPolicy(caller, callerWorkspace)
		} else {
			policy = c.permissionForThread(target)
		}
	}
	in := dg.StartInput{From: from, RequestID: a.RequestID, Target: a.Thread, Agent: agent, ProfileID: profileID, Workspace: workspace, Title: a.Title, Prompt: a.Task, Context: a.Context, Snapshot: expanded, Requested: dg.Config{Model: a.Model, Effort: a.Effort, Policy: a.Access}, Effective: dg.Config{Model: model, Effort: effort, Policy: policy}, Notify: a.Notify != "none", PreviousTaskID: a.PreviousTaskID}
	if caller.ExecutionID != "" && strings.HasPrefix(caller.ExecutionID, "task-") {
		in.ParentTaskID = caller.ExecutionID
	}
	if target.ID != 0 {
		key := from + "\n" + a.RequestID
		if reserved := c.Collaboration.Reservation(target.ID); reserved != "" && reserved != key {
			return dg.StartInput{}, errors.New("THREAD_BUSY: Target is reserved")
		}
		if c.Collaboration.Reservations == nil {
			c.Collaboration.Reservations = map[int]string{}
		}
		c.Collaboration.Reservations[target.ID] = key
	}
	return in, nil
}

// Called from an adapter goroutine before sending input to a newly created
// native session. Persisting its identity cannot block the UI executor.
func (c *Controller) persistManagedExecutionBinding(ctx context.Context, id, target, epoch string) error {
	return c.Collaboration.BindExecution(ctx, id, target, epoch)
}

func (c *Controller) ManagedEvent(id string, event dg.Event) {
	c.managedEventWithOutcome(id, event, false)
}

func (c *Controller) managedEventWithOutcome(id string, event dg.Event, saveOutcome bool) {
	c.Collaboration.Observe(id, event, saveOutcome)
}

func (c *Controller) delegationCallerPolicy(caller model.Thread, workspace string) string {
	if caller.PermissionPolicy != "" {
		return agentpolicy.Normalize(caller.PermissionPolicy)
	}
	if workspace != "" {
		if b, ok := c.BotForPath(workspace); ok && b.Policy != "" {
			return agentpolicy.Normalize(b.Policy)
		}
	}
	return c.SelectedPermissionPolicy()
}

// checkDelegationAccess validates the access level a task asks for. It only
// narrows what the delegating conversation may do: edit needs a caller that
// takes edits without asking the person, and full requires a caller with full
// access ("never").
func (c *Controller) checkDelegationAccess(caller model.Thread, a coordinator.Args) error {
	switch a.Access {
	case "":
		return nil
	case agentpolicy.Read, agentpolicy.Edit, "full":
	default:
		return errors.New("INVALID_ARGUMENT: access must be read, edit, or full")
	}
	if a.Thread != "" {
		return errors.New("INVALID_ARGUMENT: access applies to a new conversation; omit thread_id or access")
	}
	callerPolicy := c.delegationCallerPolicy(caller, c.ThreadWorkspace(caller.ID))
	if a.Access == agentpolicy.Edit {
		switch callerPolicy {
		case "on-failure", "never", agentpolicy.Edit:
		default:
			return errors.New("ACCESS_DENIED: This conversation needs the person's approval for edits, so it cannot delegate edit access. Delegate with access read and make the changes here, or ask the person to change the permission choice")
		}
	}
	if a.Access == "full" && callerPolicy != "never" {
		return errors.New("ACCESS_DENIED: This conversation does not have full access, so it cannot delegate full access")
	}
	return nil
}
