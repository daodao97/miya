package controller

import (
	model "miya/internal/chat/model"
)

func (c *Controller) CollaborationCapabilities() *model.CollaborationStatus {
	s := c.Collaboration
	if s == nil {
		return c.CollaborationRemote
	}
	status := &model.CollaborationStatus{Version: 1, BotGroups: true, Operations: []string{"list_agents", "start_task", "tell_task", "read_task", "wait_task", "send_thread", "cancel_task", "watch_task", "unwatch_task", "resolve_task", "list_tasks", "pause", "resume", "cancel_all", "resolve_delivery", "work_inbox", "review_result", "follow_up_task", "schedule_follow_up", "cancel_follow_up"}}
	if s.Manager != nil {
		status.Revision, status.ReadyReceivers = s.Manager.ResultReceivers()
		status.StorageError = s.Manager.StorageError()
	}
	if s.LoadError != nil {
		status.StorageError = s.LoadError.Error()
	}
	status.Stale = status.StorageError != ""
	if message := s.CleanupError(); message != "" {
		status.CleanupError = message
	}
	return status
}
