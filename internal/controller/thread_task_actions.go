package controller

import (
	"fmt"

	"miya/internal/chat/model"
	svcproto "miya/internal/service/protocol"
)

func (c *Controller) TaskAction(threadID int, taskID, action string) string {
	if c.Remote != nil {
		var message string
		if err := c.Remote.Call("task", svcproto.TaskAction{Thread: threadID, Task: taskID, Action: action}, &message); err != nil {
			return err.Error()
		}
		return message
	}
	t := c.ThreadWithID(threadID)
	if t.ID == 0 || t.ReadOnly {
		return "This conversation cannot manage tasks."
	}
	for _, task := range t.Tasks {
		if task.ID != taskID {
			continue
		}
		if task.Kind == "auto_resume" && (action == "cancel" || action == "dismiss" || action == "stop") {
			c.cancelAutoResume(threadID)
			return ""
		}
		if task.Kind == "goal" && (action == "pause" || action == "resume" || action == "clear") {
			_, message := c.CodexGoalCommand(model.SendRequest{ThreadID: threadID, Text: "/goal " + action})
			return message
		}
		if task.Kind == "loop" && action == "clear" {
			if !model.LoopFinished(task) {
				return "Stop the loop before clearing it."
			}
			c.Update(threadID, func(t *model.Thread) { model.RemoveThreadTask(t, taskID) })
			return ""
		}
		if task.Kind == "loop" && action == "stop" {
			if t.TaskStopping {
				return ""
			}
			if c.Submit(model.SendRequest{ThreadID: threadID, Steer: true, KeepSessionSettings: true, Text: "Stop all looping tasks in the current session. Cancel all scheduled tasks and end dynamic loops."}) == 0 {
				return "Unable to stop the loop. Try again later."
			}
			c.Update(threadID, func(t *model.Thread) { t.TaskStopping = true })
			return ""
		}
	}
	return fmt.Sprintf("Task %s is no longer available.", taskID)
}
