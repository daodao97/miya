package controller

import (
	"context"
	"errors"
	"strings"
	"time"

	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/delegation/coordinator"
	"miya/internal/textutil"
)

func (c *Controller) startCollaboration(caller model.Thread, name string, a coordinator.Args) (any, error) {
	s := c.Collaboration
	from := c.ThreadRef(caller).URL()
	if name == "tell_task" {
		if !s.Manager.CanAccess(from, a.TaskID) {
			return nil, errors.New("ACCESS_DENIED: Task is not visible to this conversation")
		}
		prev, err := s.Manager.Read(a.TaskID)
		if err != nil {
			return nil, err
		}
		if prev.Target == "" {
			return nil, errors.New("THREAD_NOT_FOUND: Task has not started a worker conversation yet")
		}
		a.Thread = prev.Target
		a.PreviousTaskID = prev.ID
		if a.Title == "" {
			a.Title = prev.Title
		}
		if a.ProfileID == "" {
			a.ProfileID = prev.ProfileID
		}
		name = "send_thread"
	}
	if a.RoleID != "" && (name != "start_task" || a.Agent != "" || a.ProfileID != "" || a.Model != "" || a.Effort != "") {
		return nil, errors.New("INVALID_ARGUMENT: role_id supplies its own execution settings")
	}
	if err := s.Manager.CheckCreateRequest(from, a.RequestID); err != nil {
		return nil, err
	}
	// Retry lookup precedes mutable admission checks: the original target may
	// now be busy, gone, or use a different global default configuration.
	if previous, ok := s.Manager.FindRequest(from, a.RequestID); ok {
		if (a.Project != "" && previous.Workspace != a.Project) || (a.RoleID != "" && a.Project == "" && previous.Workspace != c.ThreadWorkspace(caller.ID)) {
			return nil, errors.New("REQUEST_CONFLICT: Project changed")
		}
		profileID := strings.TrimSpace(a.ProfileID)
		if profileID == "" {
			profileID = previous.ProfileID
		}
		agent := a.Agent
		if agent == "" {
			if profileID != "" && profileID == previous.ProfileID {
				agent = previous.Agent
			} else {
				agent = model.ThreadAgent(caller)
			}
		}
		if name == "send_thread" || a.RoleID != "" {
			agent = previous.Agent
		}
		in := dg.StartInput{RoleID: a.RoleID, RoleName: previous.RoleName, From: from, RequestID: a.RequestID, Target: a.Thread, ParentTaskID: previous.ParentTaskID, PreviousTaskID: a.PreviousTaskID, Agent: model.NormalizeAgentID(agent), ProfileID: profileID, Workspace: previous.Workspace, Title: a.Title, Prompt: a.Task, Context: a.Context, Snapshot: previous.Snapshot, Requested: dg.Config{Model: a.Model, Effort: a.Effort, Policy: a.Access}, Effective: previous.Config, Notify: a.Notify == "on_finish"}
		// An omitted default belongs to the first acceptance, including tasks
		// accepted before automatic completion became the default.
		if a.Notify == "" {
			in.Notify = s.Manager.RequestNotifies(in)
		}
		return async.Reply(func() (any, error) {
			return s.Call(func() (any, error) {
				task, err := s.Create(in)
				if err != nil {
					return nil, err
				}
				return c.Collaboration.TaskView(task, from), nil
			})
		}), nil
	}
	in, err := c.prepareDelegation(caller, a)
	if err != nil {
		return nil, err
	}
	return async.Reply(func() (any, error) {
		return s.Call(func() (any, error) {
			task, err := s.Create(in)
			if err != nil {
				return nil, err
			}
			return c.Collaboration.TaskView(task, from), nil
		})
	}), nil
}

func (c *Controller) PrepareTaskRecheck(caller, id string) (any, error) {
	task, err := c.Collaboration.Manager.Read(id)
	if err != nil {
		return nil, err
	}
	if task.From != caller {
		return nil, errors.New("ACCESS_DENIED: Only the initiating conversation can recheck")
	}
	if task.Agent == appmodel.AgentClaude {
		return c.Collaboration.RecheckRecorded(id), nil
	}
	if task.Agent != appmodel.AgentCodex || task.NativeTurnID == "" {
		return nil, errors.New("RECHECK_UNAVAILABLE: No verifiable native execution evidence is available")
	}
	ref, ok := model.ParseThreadURL(task.Target)
	if !ok {
		return nil, errors.New("Invalid native task identity")
	}
	profileID := textutil.FirstNonEmpty(task.ProfileID, ref.EffectiveProfileID())
	client := c.codexClientForProfile(profileID)
	if client == nil {
		return nil, errors.New("RECHECK_UNAVAILABLE: No verifiable native execution evidence is available")
	}
	s := c.Collaboration
	return async.Reply(func() (any, error) {
		var result struct {
			Thread struct {
				Turns []struct {
					ID     string
					Status string
					Items  []struct{ Type, Text, Phase string }
					Error  *struct{ Message string }
				}
			}
		}
		ctx, cancel := context.WithTimeout(s.Context(), 10*time.Second)
		defer cancel()
		if err := client.Call(ctx, "thread/read", map[string]any{"threadId": ref.SessionID, "includeTurns": true}, &result); err != nil {
			return nil, err
		}
		live, liveErr := s.OnMain(func() (any, error) {
			target, ok := c.ThreadByReference(task.Target)
			return ok && c.codexClientForProfile(profileID) == client && target.ExecutionID == task.ID && target.TurnID == task.NativeTurnID && target.Busy && task.SessionEpoch == client.RuntimeEpoch(), nil
		})
		if liveErr != nil {
			return nil, liveErr
		}
		liveBinding := live.(bool)
		return s.Call(func() (any, error) {
			matched := false
			for _, turn := range result.Thread.Turns {
				if turn.ID != task.NativeTurnID {
					continue
				}
				state := dg.State(turn.Status)
				if state == "inProgress" {
					if !liveBinding {
						continue
					}
					state = dg.Running
				}
				if state != dg.Running && !dg.Terminal(state) {
					continue
				}
				r := dg.Result{}
				for _, item := range turn.Items {
					if item.Type == "agentMessage" && coordinator.CodexFinalPhase(item.Phase) && strings.TrimSpace(item.Text) != "" {
						r.Text = item.Text
					}
				}
				if turn.Error != nil {
					r.Error = turn.Error.Message
				}
				event := dg.Event{TaskID: id, Target: task.Target, NativeTurnID: turn.ID, SessionEpoch: task.SessionEpoch, State: state, Result: r}
				if state == dg.Running {
					event.ExpectedRevision = task.Revision
				}
				if err := s.Manager.Observe(event); err != nil {
					if dg.IsCode(err, "STALE_EVENT") {
						continue
					}
					return nil, err
				}
				matched = true
				if dg.Terminal(state) {
					s.Release(id)
					s.Tick()
				}
			}
			updated, _ := s.Manager.Read(id)
			if !matched && !dg.Terminal(updated.State) {
				return nil, errors.New("RECHECK_UNAVAILABLE: Native history does not provide a reliable outcome for the bound execution")
			}
			return coordinator.TaskPublic(updated), nil
		})
	}), nil
}
