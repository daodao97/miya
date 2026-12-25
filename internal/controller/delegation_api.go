package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/model"
	"miya/internal/delegation/coordinator"
	"miya/internal/textutil"
)

func (c *Controller) CollaborationUserOp(r appmodel.CollaborationRequest) (any, error) {
	s := c.Collaboration
	if s == nil {
		return nil, errors.New("Collaboration requires an updated Miya background service")
	}
	if s.LoadError != nil {
		return nil, fmt.Errorf("STORAGE_UNAVAILABLE: %w", s.LoadError)
	}
	// These operations belong only to the authenticated person, never to MCP.
	switch r.Operation {
	case "work_inbox":
		return c.workInbox(), nil
	case "review_result":
		var review appmodel.ResultReview
		if json.Unmarshal(r.Arguments, &review) != nil || review.Source != c.ReferenceSource || review.Source == "" || review.ID == "" || review.Revision == 0 {
			return nil, errors.New("Invalid result review")
		}
		return async.Reply(func() (any, error) {
			return s.Call(func() (any, error) {
				return nil, s.Manager.ReviewResult(review.ID, review.Revision, review.Accept)
			})
		}), nil
	case "follow_up_task":
		var follow appmodel.TaskFollowUp
		if json.Unmarshal(r.Arguments, &follow) != nil || follow.Source != c.ReferenceSource || follow.Source == "" || follow.ID == "" || strings.TrimSpace(follow.Message) == "" {
			return nil, errors.New("Invalid task follow-up")
		}
		return c.followUpTaskFromUI(follow.ID, strings.TrimSpace(follow.Message))
	}
	caller, found := c.ThreadByReference(r.From)
	if r.Operation == "resolve_delivery" {
		if !found {
			return nil, errors.New("THREAD_NOT_FOUND: Receiving conversation is unavailable")
		}
		return s.ResolveDelivery(r.From, r.Arguments)
	}
	if r.Operation == "cancel_all" {
		if !found {
			return nil, errors.New("THREAD_NOT_FOUND: Initiating conversation is unavailable")
		}
		return s.CancelAll(r.From, r.Arguments)
	}
	if r.Operation == "resume" {
		if !found || caller.ReadOnly {
			return nil, errors.New("THREAD_NOT_FOUND: Receiving conversation is unavailable")
		}
		return c.resumeCollaboration(r.From), nil
	}
	if len(r.Arguments) == 0 {
		r.Arguments = json.RawMessage(`{}`)
	}
	a, err := coordinator.Decode(r.Operation, r.Arguments)
	if err != nil {
		return nil, err
	}
	switch r.Operation {
	case "list_agents":
		project := ""
		if found {
			project = c.ThreadWorkspace(caller.ID)
		}
		return c.agentList(project), nil
	case "list_tasks":
		if r.From != "" && !found {
			return nil, errors.New("THREAD_NOT_FOUND: Initiating conversation is unavailable")
		}
		result, err := coordinator.List(s.Manager, r.From, a, r.From == "")
		if values, ok := result.(map[string]any); ok {
			s.WithHealth(values)
			values["paused"] = c.Collaboration.IsPaused(r.From) || s.Manager.Paused(r.From)
			values["revision"] = s.Manager.Revision()
		}
		return result, err
	case "read_task", "wait_task":
		task, err := s.Manager.Read(a.TaskID)
		if err != nil {
			return nil, err
		}
		result := c.Collaboration.TaskView(task, r.From)
		s.WithHealth(result)
		return result, nil
	case "start_task", "send_thread", "tell_task":
		if !found || caller.ReadOnly {
			return nil, errors.New("THREAD_NOT_FOUND: Initiating conversation is unavailable")
		}
		return c.startCollaboration(caller, r.Operation, a)
	case "cancel_task", "resolve_task", "watch_task", "unwatch_task":
		task, err := s.Manager.Read(a.TaskID)
		if err != nil {
			return nil, err
		}
		from := task.From
		if r.Operation == "watch_task" || r.Operation == "unwatch_task" {
			if !found {
				return nil, errors.New("THREAD_NOT_FOUND: Receiving conversation is unavailable")
			}
			from = r.From
		}
		return c.Collaboration.Operation(from, r.Operation, a)
	}
	return nil, errors.New("INVALID_ARGUMENT: Unknown collaboration operation")
}

// followUpTaskFromUI lets an authenticated person request changes or send a
// follow-up directly from Work items without switching into the worker thread.
func (c *Controller) followUpTaskFromUI(taskID, message string) (any, error) {
	s := c.Collaboration
	task, err := s.Manager.Read(taskID)
	if err != nil {
		return nil, err
	}
	if task.Target == "" {
		return nil, errors.New("THREAD_NOT_FOUND: Task has not started a worker conversation yet")
	}
	if caller, ok := c.ThreadByReference(task.From); ok && !caller.ReadOnly {
		res, err := c.startCollaboration(caller, "tell_task", coordinator.Args{
			RequestID: "ui-follow-" + textutil.NewID(),
			TaskID:    task.ID,
			Title:     task.Title,
			Task:      message,
			Notify:    "on_finish",
		})
		if err == nil {
			return res, nil
		}
		// Fall back to direct send/queue if the target is currently busy or caller-side checks block.
		if !strings.Contains(err.Error(), "THREAD_BUSY") && !strings.Contains(err.Error(), "CONTEXT_LOADING") {
			return nil, err
		}
	}
	target, ok := c.ThreadByReference(task.Target)
	if !ok {
		return nil, errors.New("THREAD_NOT_FOUND: Worker conversation is unavailable")
	}
	tid := c.SubmitExpanded(model.SendRequest{
		ThreadID:  target.ID,
		Project:   c.ThreadWorkspace(target.ID),
		Agent:     model.ThreadAgent(target),
		ProfileID: model.ThreadProfileID(target),
		Text:      message,
	})
	if tid == 0 {
		msg := c.LastSubmitError
		if msg == "" {
			msg = "Failed to send follow-up"
		}
		return nil, errors.New(msg)
	}
	return map[string]any{"task_id": task.ID, "thread_id": tid, "sent": true}, nil
}
