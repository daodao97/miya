package controller

import (
	"context"
	"errors"
	"fmt"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/textutil"
	"slices"
	"strings"

	"miya/internal/appmodel"
	"miya/internal/bot"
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
	var standing bot.Bot
	if a.Bot != "" {
		// The task starts a new conversation of the Bot.
		b, ref, err := c.delegationBot(caller, a)
		if err != nil {
			return dg.StartInput{}, err
		}
		standing, a.Agent, a.Thread = b, b.Agent, ref
	}
	agent := a.Agent
	if agent == "" {
		agent = model.ThreadAgent(caller)
	}
	if agent = model.NormalizeAgentID(agent); agent == "" || !registeredBackend(agent) {
		return dg.StartInput{}, errors.New("INVALID_ARGUMENT: Unknown agent")
	}
	var target model.Thread
	if a.Thread != "" {
		var ok bool
		target, ok = c.ThreadByReference(a.Thread)
		if !ok {
			return dg.StartInput{}, errors.New("THREAD_NOT_FOUND: Target is unavailable")
		}
		agent = model.ThreadAgent(target)
		if c.ThreadWorkspace(target.ID) != c.ThreadWorkspace(caller.ID) {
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
	}
	if target.ID == 0 && !c.AgentEnabled(agent) {
		return dg.StartInput{}, fmt.Errorf("AGENT_UNAVAILABLE: %s is disabled", model.AgentName(agent))
	}
	backend := c.BackendFor(agent)
	b := c.agentStatus(agent)
	if !b.Ready {
		return dg.StartInput{}, fmt.Errorf("AGENT_UNAVAILABLE: %s is not connected", b.Name)
	}
	if a.Model != "" && !slices.Contains(b.ModelChoices, a.Model) {
		return dg.StartInput{}, errors.New("INVALID_ARGUMENT: Model is unavailable")
	}
	effectiveModel := a.Model
	if standing.ID != "" {
		effectiveModel = standing.Model
	}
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
	if standing.ID != "" {
		model, effort = standing.Model, standing.Effort
	}
	if model == "" {
		model = b.Model
	}
	if effort == "" && b.Effort != "" && slices.Contains(effortChoices, b.Effort) {
		effort = b.Effort
	}
	workspace := c.ThreadWorkspace(caller.ID)
	if target.ID != 0 {
		workspace = c.ThreadWorkspace(target.ID)
	}
	policy := textutil.FirstNonEmpty(a.Access, c.permissionForThread(target))
	if own := botPolicy(standing); own != "" && target.ID == 0 && a.Access == "" {
		// The conversation a Bot's first task starts gets the Bot's access.
		policy = own
	}
	in := dg.StartInput{From: from, RequestID: a.RequestID, Target: a.Thread, Bot: botKey(a.Bot), BotID: standing.ID, Agent: agent, Workspace: workspace, Title: a.Title, Prompt: a.Task, Context: a.Context, Snapshot: expanded, Requested: dg.Config{Model: a.Model, Effort: a.Effort, Policy: a.Access}, Effective: dg.Config{Model: model, Effort: effort, Policy: policy}, Notify: a.Notify != "none", PreviousTaskID: a.PreviousTaskID}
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
func (c *Controller) persistManagedBinding(ctx context.Context, id, target string) error {
	return c.persistManagedExecutionBinding(ctx, id, target, "")
}

func (c *Controller) persistManagedExecutionBinding(ctx context.Context, id, target, epoch string) error {
	return c.Collaboration.BindExecution(ctx, id, target, epoch)
}

func (c *Controller) ManagedEvent(id string, event dg.Event) {
	c.managedEventWithOutcome(id, event, false)
}

func (c *Controller) managedEventWithOutcome(id string, event dg.Event, saveOutcome bool) {
	c.Collaboration.Observe(id, event, saveOutcome)
}

// checkDelegationAccess validates the access level a task asks for. It only
// narrows what the delegating conversation may do: edit needs a caller that
// takes edits without asking the person (docs/delegation-access.md).
func (c *Controller) checkDelegationAccess(caller model.Thread, a coordinator.Args) error {
	switch a.Access {
	case "":
		return nil
	case agentpolicy.Read, agentpolicy.Edit:
	default:
		return errors.New("INVALID_ARGUMENT: access must be read or edit")
	}
	if a.Thread != "" {
		return errors.New("INVALID_ARGUMENT: access applies to a new conversation; omit thread_id or access")
	}
	if a.Access == agentpolicy.Edit {
		switch c.permissionForThread(caller) {
		case "on-failure", "never", agentpolicy.Edit:
		default:
			return errors.New("ACCESS_DENIED: This conversation needs the person's approval for edits, so it cannot delegate edit access. Delegate with access read and make the changes here, or ask the person to change the permission choice")
		}
	}
	return nil
}
