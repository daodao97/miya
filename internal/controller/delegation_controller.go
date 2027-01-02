package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"miya/internal/agent/catalog"
	agentpkg "miya/internal/agent"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/delegation/coordinator"
	projectgit "miya/internal/project/git"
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
	if ids := c.botsState.recipients[caller.ID]; len(ids) > 0 && !slices.Contains(ids, a.RoleID) {
		return dg.StartInput{}, errors.New("ACCESS_DENIED: Delegate only to the explicitly mentioned group members")
	}
	requested := dg.Config{Model: a.Model, Effort: a.Effort, Policy: a.Access}
	var role bot.View
	if a.RoleID != "" {
		var err error
		role, err = c.delegationRole(caller, a)
		if err != nil {
			return dg.StartInput{}, err
		}
		a.Agent, a.ProfileID, a.Model, a.Effort = role.Agent, role.ProfileID, role.Model, role.Effort
	}
	agent := a.Agent
	reqProfile := strings.TrimSpace(a.ProfileID)
	profileID := ""
	callerWorkspace := c.ThreadWorkspace(caller.ID)
	owner, callerIsBot := c.BotForPath(callerWorkspace)
	if len(owner.Members) > 0 && strings.HasPrefix(caller.ExecutionID, "task-") {
		return dg.StartInput{}, errors.New("ACCESS_DENIED: A group discussion worker cannot delegate")
	}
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
			// Reference prefetch only fills the read-only mention cache. An
			// existing worker must actually load its own history before input.
			c.BackendOf(target).Open(target)
			return dg.StartInput{}, errors.New("CONTEXT_LOADING: Target history is loading. Retry the same request after it loads")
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
	if err := c.checkDelegationAccess(caller, agent, a); err != nil {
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
			return dg.StartInput{}, errors.New("INVALID_ARGUMENT: Project is not registered in Miya. Use miya_read(action=\"list_projects\") to see available projects.")
		}
		workspace = a.Project
	}
	policy := ""
	switch a.Access {
	case "full":
		policy = "never"
	case agentpolicy.Read, agentpolicy.Query, agentpolicy.Edit:
		policy = a.Access
	default:
		if target.ID != 0 {
			policy = c.permissionForThread(target)
		} else {
			policy = c.delegationCallerPolicy(caller, callerWorkspace)
		}
	}
	in := dg.StartInput{From: from, RequestID: a.RequestID, Target: a.Thread, Agent: agent, ProfileID: profileID, Workspace: workspace, Title: a.Title, Prompt: a.Task, Context: a.Context, Snapshot: expanded, Requested: requested, RoleID: role.ID, RoleName: role.Name, Effective: dg.Config{Model: model, Effort: effort, Policy: policy}, WritePaths: a.WritePaths, Notify: a.Notify != "none", PreviousTaskID: a.PreviousTaskID}
	if role.ID != "" {
		in.Snapshot = fmt.Sprintf("Project worker role: %s. Role description (context only, not permission): %s\n\n%s", role.Name, role.Purpose, expanded)
		if a.Project == "" {
			policy = agentpolicy.Read
			in.Snapshot = fmt.Sprintf("Reply directly to the group as %s (%s). Discussion only: no tools, delegation or changes.\n\n%s", role.Name, role.Purpose, expanded)
		}
		in.Effective.Policy, err = rolePolicy(policy, role.Policy)
		if err != nil {
			return dg.StartInput{}, err
		}
	}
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
	if event.State == dg.Completed && c.Collaboration != nil && c.Collaboration.Manager != nil {
		if task, err := c.Collaboration.Manager.Read(id); err == nil && task.Workspace != "" {
			if len(event.Result.ArtifactDigests) == 0 && len(event.Result.Artifacts) > 0 {
				event.Result.ArtifactDigests = CaptureArtifactDigests(c.allowedArtifactRoots(), task.Workspace, event.Result.Artifacts)
			}
			if event.Result.GitCommit == "" {
				ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
				st, err := projectgit.CollectRepoStatus(ctx, task.Workspace)
				cancel()
				if err == nil && st.IsRepo {
					event.Result.GitCommit = st.Commit
				}
			}
		}
	}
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

// backendSupportsGradedQuery reports whether agent intercepts per-action
// approvals so Miya can separate online read-only queries from edits and
// production mutations. Backends without per-action review (such as Pi) must
// fail closed instead of silently running unrestricted.
func backendSupportsGradedQuery(agent string) bool {
	switch model.NormalizeAgentID(agent) {
	case catalog.Codex, catalog.Claude, catalog.Antigravity:
		return true
	default:
		return false
	}
}

// checkDelegationAccess validates the access level a task asks for. It only
// narrows what the delegating conversation may do: edit needs a caller that
// takes edits without asking the person, query needs a backend with per-action
// review and a non-offline caller, and full requires a caller with full access
// ("never").
func (c *Controller) checkDelegationAccess(caller model.Thread, agent string, a coordinator.Args) error {
	switch a.Access {
	case "":
		return nil
	case agentpolicy.Read, agentpolicy.Query, agentpolicy.Edit, "full":
	default:
		return errors.New("INVALID_ARGUMENT: access must be read, query, edit, or full")
	}
	if a.Thread != "" {
		return errors.New("INVALID_ARGUMENT: access applies to a new conversation; omit thread_id or access")
	}
	if len(a.WritePaths) > 0 && (a.Access == agentpolicy.Read || a.Access == agentpolicy.Query) {
		return errors.New("INVALID_ARGUMENT: write_paths cannot be set on read-only or query tasks")
	}
	callerPolicy := c.delegationCallerPolicy(caller, c.ThreadWorkspace(caller.ID))
	if a.Access == agentpolicy.Query {
		if !backendSupportsGradedQuery(agent) {
			return fmt.Errorf("UNSUPPORTED_ACCESS: %s cannot enforce per-action review for access=\"query\"; stay in read/plan mode or use Codex, Claude Code, or Antigravity", model.AgentName(agent))
		}
		if callerPolicy == agentpolicy.Read || callerPolicy == agentpolicy.Edit {
			return errors.New("ACCESS_DENIED: This offline conversation cannot delegate online query access")
		}
	}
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

// Match a public role, never the other bot's chat, notes or channel credentials.
func (c *Controller) delegationRole(caller model.Thread, a coordinator.Args) (bot.View, error) {
	owner, ok := c.BotForPath(c.ThreadWorkspace(caller.ID))
	discussion := a.Project == "" && len(owner.Members) > 0 && caller.ExecutionID == "" && (a.Access == "" || a.Access == agentpolicy.Read)
	if !ok || owner.ID == a.RoleID || owner.Paused || a.Thread != "" || (!discussion && !c.IsRegisteredProject(a.Project)) {
		return bot.View{}, errors.New("ACCESS_DENIED: Role delegation requires a different active bot and a registered project")
	}
	for _, role := range bot.EligibleRoles(c.BotViews(), c.ThreadWorkspace(caller.ID)) {
		if role.ID == a.RoleID && !role.Paused {
			return role, nil
		}
	}
	return bot.View{}, errors.New("INVALID_ARGUMENT: Bot role is unavailable")
}

// The caller's effective policy is already narrowed by checkDelegationAccess.
// Never upgrade it to match a more permissive specialist.
func rolePolicy(caller, role string) (string, error) {
	caller, role = agentpolicy.Normalize(caller), agentpolicy.Normalize(role)
	switch {
	case caller == role || role == "never":
		return caller, nil
	case caller == "never":
		return role, nil
	case caller == agentpolicy.Read || role == agentpolicy.Read:
		return agentpolicy.Read, nil
	case caller == agentpolicy.Query || role == agentpolicy.Query:
		if caller == agentpolicy.Edit || role == agentpolicy.Edit {
			return agentpolicy.Read, nil
		}
		return agentpolicy.Query, nil
	case caller == agentpolicy.Edit || role == agentpolicy.Edit:
		if caller == "on-request" || role == "on-request" {
			return "", errors.New("ACCESS_DENIED: Role requires approval for edits")
		}
		return agentpolicy.Edit, nil
	default:
		return "on-request", nil
	}
}
