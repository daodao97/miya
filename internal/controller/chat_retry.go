package controller

import (
	"errors"
	"fmt"
	"strings"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/textutil"
)

// RetryResponse captures the switch in the requesting window. A separate RPC
// prevents older services from ignoring the target and retrying on the old agent.
func (c *Controller) RetryResponse(req appmodel.RetryRequest) error {
	agent, pid := c.threadSwitchTarget(req.ThreadID)
	if pid != "" {
		req.Agent, req.ProfileID = agent, pid
		b := c.BackendOf(model.Thread{Agent: agent, ProfileID: pid})
		req.Model, req.Effort = b.Model(), b.Effort()
	}
	var err error
	if c.Remote != nil {
		op := "retry"
		if req.Agent != "" || req.ProfileID != "" {
			op = "retryWithProfile"
		}
		err = c.Remote.Call(op, req, nil)
		if err != nil && strings.Contains(err.Error(), `unknown operation "retryWithProfile"`) {
			return errors.New(tr("Update Miya on your desktop first. If the background service is busy, it will update when idle."))
		}
	} else {
		err = c.retryResponse(req)
	}
	if err == nil && pid != "" {
		c.ClearThreadSwitch()
	}
	return err
}

// Revalidate on the service without consulting any other window's selection.
// Keep completed work and continue, or replay a turn that failed before output.
func (c *Controller) retryResponse(req appmodel.RetryRequest) error {
	t := c.ThreadWithID(req.ThreadID)
	if t.Busy || t.Loading || t.TaskPending || c.Collaboration.Reservation(t.ID) != "" {
		return fmt.Errorf("This conversation is running. Try again later.")
	}
	if len(t.Messages) == 0 || !msgfmt.RetryableError(t, t.Messages[len(t.Messages)-1]) || t.Messages[len(t.Messages)-1].ID != req.MessageID {
		return fmt.Errorf("This error is no longer current. Check the latest response.")
	}
	send := model.SendRequest{ThreadID: t.ID, Agent: req.Agent, ProfileID: req.ProfileID,
		Model: req.Model, Effort: req.Effort, Policy: req.Policy, ExplicitSettings: req.ExplicitSettings}
	if t.AgentDevice.ID != "" {
		send.AgentDevice = t.AgentDevice
	} else if err := c.resolveSendProfile(t, &send); err != nil {
		return err
	}
	switching := t.AgentDevice.ID != "" || switchesProfile(t, send)
	for i := len(t.Messages) - 2; i >= 0; i-- {
		m := t.Messages[i]
		if m.Role != "user" {
			continue
		}
		replaceFrom := -1
		if msgfmt.FailedAfterOutput(t, i) {
			send.Text = msgfmt.RetryContinuePrompt
			send.KeepSessionSettings = !switching
			send.MemoryControl = true
			send.From = &model.MessageSource{Kind: model.SourceRetry}
			if switching {
				send.Attachments = msgfmt.MessageAttachments(m)
				send.TurnNote = retryToolProgress(t.Messages[i+1:])
			}
		} else {
			send.Text, send.Attachments = msgfmt.MessagePrompt(m), msgfmt.MessageAttachments(m)
			if send.Text == "" && len(send.Attachments) == 0 {
				return fmt.Errorf("Original message for retry not found")
			}
			if !switching {
				if !c.CanRewind(t, m) || !c.BackendOf(t).Ready() {
					return fmt.Errorf("Unable to retry. Check the connection or agent settings.")
				}
				c.Rewind(t.ID, m.ID, send.Text)
				return nil
			}
			// The target has no failed turn to rewind. Replay the original input
			// once, keeping its attachments and send-time reference snapshots.
			own, _ := model.SplitReferenceContext(send.Text)
			send.Parts, send.MemoryControl = model.MessageParts(own), m.MemoryControl
			replaceFrom = i
		}
		c.LastSubmitError = ""
		if c.submitExpanded(send, replaceFrom) == 0 {
			if c.LastSubmitError != "" {
				return errors.New(c.LastSubmitError)
			}
			return fmt.Errorf("Unable to retry. Check the connection or agent settings.")
		}
		return nil
	}
	return fmt.Errorf("Original message for retry not found")
}

// A different session cannot see the failed turn's native tool history.
// Include progress without transferring raw tool arguments or output.
func retryToolProgress(messages []model.Message) string {
	var progress strings.Builder
	for _, m := range messages {
		if m.Role != "tool" {
			continue
		}
		name := m.Kind
		if m.Kind == "claudeTool" {
			name = textutil.FirstLine(m.Content)
		} else if m.Item != nil && m.Item.Tool != "" {
			name = m.Item.Tool
		}
		fmt.Fprintf(&progress, "\n- %s (%s)", textutil.FirstNonEmpty(name, "tool"), m.Status)
	}
	if progress.Len() == 0 {
		return ""
	}
	if files := msgfmt.ChangedFiles(messages); len(files) > 0 {
		fmt.Fprintf(&progress, "\nChanged files: %s", strings.Join(files, ", "))
	}
	return "Tool activity before the interruption (summary only, verify the current state before repeating actions):" + textutil.Bounded(progress.String())
}
