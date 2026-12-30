package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/automation"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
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
		if json.Unmarshal(r.Arguments, &review) != nil || review.Source != c.ReferenceSource || review.Source == "" {
			return nil, errors.New("Invalid result review")
		}
		if review.Automation != "" {
			if c.Auto == nil || review.RunStarted.IsZero() {
				return nil, errors.New("Invalid result review")
			}
			return nil, c.Auto.AcceptReportVersion(review.Automation, review.RunStarted, review.ReportVersion, review.Accept)
		}
		if review.ID == "" || review.Revision == 0 {
			return nil, errors.New("Invalid result review")
		}
		return async.Reply(func() (any, error) {
			return s.Call(func() (any, error) {
				return nil, s.Manager.ReviewResult(review.ID, review.Revision, review.Accept)
			})
		}), nil
	case "follow_up_task":
		var follow appmodel.TaskFollowUp
		if json.Unmarshal(r.Arguments, &follow) != nil || follow.Source != c.ReferenceSource || follow.Source == "" || strings.TrimSpace(follow.Message) == "" {
			return nil, errors.New("Invalid task follow-up")
		}
		if follow.Automation != "" {
			return c.followUpAutomationFromUI(follow.Automation, follow.RunStarted, strings.TrimSpace(follow.Message), strings.TrimSpace(follow.RequestID))
		}
		if follow.ID == "" {
			return nil, errors.New("Invalid task follow-up")
		}
		return c.followUpTaskFromUI(follow.ID, strings.TrimSpace(follow.Message), strings.TrimSpace(follow.RequestID))
	case "schedule_follow_up":
		var req appmodel.WorkFollowUpSchedule
		if json.Unmarshal(r.Arguments, &req) != nil || req.Source != c.ReferenceSource || req.Source == "" || strings.TrimSpace(req.RequestID) == "" {
			return nil, errors.New("Invalid follow-up schedule request")
		}
		return c.scheduleWorkFollowUpFromUI(req)
	case "cancel_follow_up":
		var req appmodel.WorkFollowUpCancel
		if json.Unmarshal(r.Arguments, &req) != nil || req.Source != c.ReferenceSource || req.Source == "" || strings.TrimSpace(req.DeliveryID) == "" {
			return nil, errors.New("Invalid follow-up cancellation request")
		}
		d, ok := s.Manager.Delivery(req.DeliveryID)
		if !ok || !d.IsFollowUp() {
			return nil, errors.New("FOLLOW_UP_NOT_FOUND: The follow-up is no longer available")
		}
		return async.Reply(func() (any, error) {
			res, err := s.CancelFollowUp(d)()
			if err != nil {
				return nil, err
			}
			if msg, ok := res.(string); ok && msg != "" {
				return nil, errors.New(msg)
			}
			return map[string]any{"delivery_id": d.ID, "cancelled": true}, nil
		}), nil
	case "delete_work_item":
		var req appmodel.WorkItemDelete
		if json.Unmarshal(r.Arguments, &req) != nil || req.Source != c.ReferenceSource || req.Source == "" {
			return nil, errors.New("Invalid work item delete request")
		}
		return c.deleteWorkItemFromUI(req)
	case "track_thread":
		var req appmodel.TrackThreadRequest
		if json.Unmarshal(r.Arguments, &req) != nil {
			return nil, errors.New("Invalid follow-through request")
		}
		return c.trackThreadFromUI(req)
	case "update_tracked_thread":
		var req appmodel.TrackThreadUpdate
		if json.Unmarshal(r.Arguments, &req) != nil {
			return nil, errors.New("Invalid follow-through update")
		}
		return c.updateTrackedThreadFromUI(req)
	case "pause_tracked_thread":
		var req appmodel.TrackThreadAction
		if json.Unmarshal(r.Arguments, &req) != nil {
			return nil, errors.New("Invalid follow-through action")
		}
		return c.pauseTrackedThreadFromUI(req)
	case "check_tracked_thread":
		var req appmodel.TrackThreadAction
		if json.Unmarshal(r.Arguments, &req) != nil {
			return nil, errors.New("Invalid follow-through check")
		}
		return c.checkTrackedThreadFromUI(req)
	case "accept_tracked_thread":
		var req appmodel.TrackThreadAction
		if json.Unmarshal(r.Arguments, &req) != nil {
			return nil, errors.New("Invalid follow-through acceptance")
		}
		return c.acceptTrackedThreadFromUI(req)
	case "cancel_tracked_thread":
		var req appmodel.TrackThreadAction
		if json.Unmarshal(r.Arguments, &req) != nil {
			return nil, errors.New("Invalid follow-through cancellation")
		}
		return c.cancelTrackedThreadFromUI(req)
	case "ask_tracked_thread":
		var req appmodel.TrackThreadAsk
		if json.Unmarshal(r.Arguments, &req) != nil {
			return nil, errors.New("Invalid follow-through message")
		}
		return c.askTrackedThreadFromUI(req)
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
	if r.Operation == "resume" || r.Operation == "pause" {
		if !found || caller.ReadOnly {
			return nil, errors.New("THREAD_NOT_FOUND: Receiving conversation is unavailable")
		}
		return s.SetReceivingPaused(r.From, r.Operation == "pause"), nil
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
			if s.IsPaused(r.From) {
				values["paused"] = true
			}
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

// followUpTaskFromUI lets an authenticated person request changes, request a
// missing report, or send a follow-up directly from Work items without
// switching into the worker thread. Passing a stable requestID makes retries
// across disconnects idempotent.
func (c *Controller) followUpTaskFromUI(taskID, message, requestID string) (any, error) {
	s := c.Collaboration
	task, err := s.Manager.Read(taskID)
	if err != nil {
		return nil, err
	}
	if requestID == "" {
		requestID = "ui-follow-" + textutil.NewID()
	}
	if prev, ok := c.uiFollowUpReceipts[requestID]; ok {
		return prev, nil
	}
	if task.Target == "" {
		if caller, ok := c.ThreadByReference(task.From); ok && !caller.ReadOnly {
			tid := c.SubmitExpanded(model.SendRequest{
				ThreadID:  caller.ID,
				Project:   c.ThreadWorkspace(caller.ID),
				Agent:     model.ThreadAgent(caller),
				ProfileID: model.ThreadProfileID(caller),
				Text:      message,
			})
			if tid == 0 {
				msg := c.LastSubmitError
				if msg == "" {
					msg = "Failed to send follow-up"
				}
				return nil, errors.New(msg)
			}
			return c.rememberUIFollowUp(requestID, map[string]any{"task_id": task.ID, "thread_id": tid, "sent": true}), nil
		}
		return nil, errors.New("THREAD_NOT_FOUND: Task has not started a worker conversation yet")
	}
	if caller, ok := c.ThreadByReference(task.From); ok && !caller.ReadOnly {
		res, err := c.startCollaboration(caller, "tell_task", coordinator.Args{
			RequestID: requestID,
			TaskID:    task.ID,
			Title:     task.Title,
			Task:      message,
			Notify:    "on_finish",
		})
		if err == nil {
			return res, nil
		}
		// A direct send has no task receipt or return path. Never turn a
		// rejected Bot follow-up into an untracked second execution.
		if _, botChat := c.BotForPath(c.ThreadWorkspace(caller.ID)); botChat {
			return nil, err
		}
		// Preserve the existing direct queue for ordinary workspaces.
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
	return c.rememberUIFollowUp(requestID, map[string]any{"task_id": task.ID, "thread_id": tid, "sent": true}), nil
}

func (c *Controller) followUpAutomationFromUI(autoID string, runStarted time.Time, message, requestID string) (any, error) {
	if c.Auto == nil {
		return nil, errors.New("Automations require the Miya background service")
	}
	idx, ok := c.Auto.Store.Find(autoID)
	if !ok {
		return nil, errors.New("Automation not found")
	}
	if requestID == "" {
		requestID = "ui-auto-follow-" + textutil.NewID()
	}
	if prev, ok := c.uiFollowUpReceipts[requestID]; ok {
		return prev, nil
	}
	a := c.Auto.Store.Automations[idx]
	v := c.Auto.View(a, c.Auto.Now())
	run, runIdx := findAutomationRun(v, runStarted)
	if runIdx < 0 {
		return nil, errors.New("Run not found")
	}
	th, found := c.automationRunThread(a, run)
	if !found || th.ReadOnly {
		return nil, errors.New("THREAD_NOT_FOUND: Automation run conversation is unavailable")
	}
	tid := c.SubmitExpanded(model.SendRequest{
		ThreadID:  th.ID,
		Project:   c.ThreadWorkspace(th.ID),
		Agent:     model.ThreadAgent(th),
		ProfileID: model.ThreadProfileID(th),
		Text:      message,
	})
	if tid == 0 {
		msg := c.LastSubmitError
		if msg == "" {
			msg = "Failed to send follow-up"
		}
		return nil, errors.New(msg)
	}
	return c.rememberUIFollowUp(requestID, map[string]any{"automation_id": autoID, "thread_id": tid, "sent": true}), nil
}

func (c *Controller) scheduleWorkFollowUpFromUI(req appmodel.WorkFollowUpSchedule) (any, error) {
	s := c.Collaboration
	var notifyRef, taskID, trackID, autoID, defaultNote string
	var runStarted time.Time
	switch {
	case req.TrackedID != "":
		tr, ok := s.Manager.Tracked(req.TrackedID)
		if !ok {
			return nil, errors.New("TRACK_NOT_FOUND: Tracked item no longer exists")
		}
		notifyRef = tr.ThreadRef
		trackID = tr.ID
		defaultNote = "Check progress: " + textutil.FirstNonEmpty(tr.Goal, tr.Title, tr.ID)
	case req.ID != "":
		task, err := s.Manager.Read(req.ID)
		if err != nil {
			return nil, err
		}
		notifyRef = task.From
		taskID = task.ID
		defaultNote = "Recheck: " + textutil.FirstNonEmpty(task.Title, task.ID)
	case req.Automation != "":
		if c.Auto == nil {
			return nil, errors.New("Automations require the Miya background service")
		}
		idx, ok := c.Auto.Store.Find(req.Automation)
		if !ok {
			return nil, errors.New("Automation not found")
		}
		a := c.Auto.Store.Automations[idx]
		v := c.Auto.View(a, c.Auto.Now())
		run, runIdx := findAutomationRun(v, req.RunStarted)
		if runIdx < 0 {
			return nil, errors.New("Run not found")
		}
		th, found := c.automationRunThread(a, run)
		if !found || th.ReadOnly {
			return nil, errors.New("THREAD_NOT_FOUND: Automation run conversation is unavailable")
		}
		notifyRef = c.ThreadRef(th).URL()
		autoID = a.ID
		runStarted = run.Started
		defaultNote = "Recheck: " + a.Name
	default:
		return nil, errors.New("Invalid follow-up target")
	}
	if notifyRef == "" {
		return nil, errors.New("THREAD_NOT_FOUND: Original conversation is unavailable")
	}
	note := strings.TrimSpace(req.Note)
	if note == "" {
		note = defaultNote
	}
	schedule := s.ScheduleFollowUpItem(dg.FollowUpRequest{
		Notify:       notifyRef,
		Call:         "ui-recheck:" + strings.TrimSpace(req.RequestID),
		At:           req.At,
		Preset:       req.Preset,
		Note:         note,
		TaskID:       taskID,
		TrackID:      trackID,
		AutomationID: autoID,
		RunStarted:   runStarted,
	})
	return async.Reply(func() (any, error) {
		d, err := schedule()
		if err != nil {
			return nil, err
		}
		return appmodel.WorkFollowUp{
			ID:     d.ID,
			Notify: d.Notify,
			At:     d.FollowUpAt,
			Note:   d.FollowUpNote,
			State:  string(d.State),
			Reason: d.Reason,
		}, nil
	}), nil
}

func (c *Controller) deleteWorkItemFromUI(req appmodel.WorkItemDelete) (any, error) {
	s := c.Collaboration
	batch := len(req.Items) > 0
	targets := req.Items
	if !batch && (req.ID != "" || req.TrackedID != "" || req.Automation != "") {
		targets = []appmodel.WorkItemDeleteTarget{{
			ID:         req.ID,
			TrackedID:  req.TrackedID,
			Automation: req.Automation,
			RunStarted: req.RunStarted,
		}}
	}
	if len(targets) == 0 {
		return nil, errors.New("Invalid work item delete request")
	}

	var taskIDs []string
	var trackedIDs []string
	var autoTargets []appmodel.WorkItemDeleteTarget
	for _, item := range targets {
		switch {
		case item.TrackedID != "":
			trackedIDs = append(trackedIDs, item.TrackedID)
		case item.ID != "":
			taskIDs = append(taskIDs, item.ID)
		case item.Automation != "":
			if item.RunStarted.IsZero() {
				if !batch {
					return nil, errors.New("Invalid automation work item")
				}
				continue
			}
			autoTargets = append(autoTargets, item)
		}
	}
	if len(taskIDs) == 0 && len(trackedIDs) == 0 && len(autoTargets) == 0 {
		return nil, errors.New("Invalid work item delete request")
	}

	var handledAutos []appmodel.WorkItemDeleteTarget
	var autoErr error
	for _, at := range autoTargets {
		if c.Auto == nil {
			if !batch {
				return nil, errors.New("Automations require the Miya background service")
			}
			if autoErr == nil {
				autoErr = errors.New("Automations require the Miya background service")
			}
			continue
		}
		if err := c.Auto.MarkHandled(at.Automation, at.RunStarted); err != nil {
			if !batch {
				return nil, err
			}
			if autoErr == nil {
				autoErr = err
			}
			continue
		}
		handledAutos = append(handledAutos, at)
	}

	if len(taskIDs) == 0 && len(trackedIDs) == 0 {
		if len(handledAutos) == 0 && autoErr != nil {
			return nil, autoErr
		}
		return async.Reply(func() (any, error) {
			return s.Call(func() (any, error) {
				for _, at := range handledAutos {
					_ = s.Manager.CancelAutomationFollowUps(at.Automation, at.RunStarted)
				}
				return map[string]any{"deleted": len(handledAutos)}, nil
			})
		}), nil
	}

	return async.Reply(func() (any, error) {
		return s.Call(func() (any, error) {
			deletedTasks, deletedTracked, err := s.Manager.DeleteWorkItems(taskIDs, trackedIDs, batch)
			s.ReleaseAsync(deletedTasks)
			for _, at := range handledAutos {
				_ = s.Manager.CancelAutomationFollowUps(at.Automation, at.RunStarted)
			}
			total := len(deletedTasks) + deletedTracked + len(handledAutos)
			if total == 0 {
				if err != nil {
					return nil, err
				}
				if autoErr != nil {
					return nil, autoErr
				}
			}
			if err != nil && !batch {
				return nil, err
			}
			return map[string]any{"deleted": total}, nil
		})
	}), nil
}

func (c *Controller) rememberUIFollowUp(requestID string, receipt map[string]any) map[string]any {
	if c.uiFollowUpReceipts == nil {
		c.uiFollowUpReceipts = map[string]map[string]any{}
	}
	if len(c.uiFollowUpReceipts) >= 256 {
		clear(c.uiFollowUpReceipts)
	}
	c.uiFollowUpReceipts[requestID] = receipt
	return receipt
}

func (c *Controller) automationRunThread(a automation.Automation, r automation.Run) (model.Thread, bool) {
	workspace := automation.Workspace(a.Project, r)
	threads := c.projectThreads(workspace)
	agent := textutil.FirstNonEmpty(a.Agent, model.AgentCodex)
	for _, t := range threads {
		if model.ThreadAgent(t) != agent {
			continue
		}
		if r.ServerID != "" && t.ServerID == r.ServerID {
			return t, true
		}
		if r.ServerID == "" && r.Thread != 0 && t.ID == r.Thread {
			return t, true
		}
	}
	if r.Thread != 0 {
		if t := c.ThreadWithID(r.Thread); t.ID != 0 && (r.ServerID == "" || t.ServerID == r.ServerID) {
			return t, true
		}
	}
	return model.Thread{}, false
}
