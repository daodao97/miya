package controller

import (
	"strings"

	"miya/internal/chat/model"
	svcproto "miya/internal/service/protocol"
)

func (c *Controller) enqueue(id int, req model.SendRequest) int {
	req.ThreadID, req.Steer = id, false
	q := model.QueuedMessage{ID: c.NextID(), SendRequest: req}
	c.Update(id, func(t *model.Thread) { t.Queue = append(append([]model.QueuedMessage(nil), t.Queue...), q) })
	return id
}

func (c *Controller) RemoveQueued(threadID, queuedID int) {
	if c.Remote != nil {
		c.forward("dequeue", svcproto.Queued{Thread: threadID, ID: queuedID})
		return
	}
	c.Update(threadID, func(t *model.Thread) {
		out := make([]model.QueuedMessage, 0, len(t.Queue))
		for _, q := range t.Queue {
			if q.ID != queuedID {
				out = append(out, q)
			}
		}
		t.Queue = out
	})
}

// SetQueueSeparate applies only to the current backlog. Anchor the change
// to the head so a delayed toggle cannot affect a replacement queue.
func (c *Controller) SetQueueSeparate(id, head int, separate bool) {
	if c.Remote != nil {
		op := "combineQueue"
		if separate {
			op = "splitQueue"
		}
		c.forward(op, svcproto.Queued{Thread: id, ID: head})
		return
	}
	c.Update(id, func(t *model.Thread) {
		if len(t.Queue) > 0 && t.Queue[0].ID == head {
			t.QueueSeparate = separate
		}
	})
}

// resumeQueue sends a queue that a stopped turn paused.
func (c *Controller) ResumeQueue(id int) {
	if c.Remote != nil {
		c.forward("drainQueue", id)
		return
	}
	c.Update(id, func(t *model.Thread) {
		if !t.Busy {
			t.StopRequested, t.QueueHeld = false, false
		}
	})
	c.drainQueue(id)
}

// A later request must not change how earlier instructions execute.
func sameQueueSettings(a, b model.SendRequest) bool {
	return a.AgentDevice == b.AgentDevice && a.Agent == b.Agent && a.ProfileID == b.ProfileID && a.Project == b.Project &&
		a.ExecutionID == b.ExecutionID && a.Origin == b.Origin && a.TurnNote == b.TurnNote &&
		a.Model == b.Model && a.Effort == b.Effort && a.Policy == b.Policy &&
		a.ExplicitSettings == b.ExplicitSettings && a.KeepSessionSettings == b.KeepSessionSettings
}

// drainQueue sends one batch once the conversation is idle. By default,
// messages are combined: their texts in order, a blank line apart,
// with all their attachments, up to the first settings change. A turn the
// user stopped pauses the queue.
func (c *Controller) drainQueue(id int) {
	if c.Remote != nil {
		return
	}
	t := c.ThreadWithID(id)
	if c.Collaboration.Reservation(id) != "" {
		return
	}
	if t.ID == 0 || len(t.Queue) == 0 || t.Busy || t.Loading || t.ReadOnly || t.StopRequested || t.QueueHeld {
		return
	}
	separate := t.QueueSeparate
	n := 1
	// Separate group messages must not share a recipient list or a prompt.
	group := false
	if !separate && len(t.Queue) > 1 {
		owner, _ := c.BotForPath(c.ThreadWorkspace(id))
		group = len(owner.Members) > 0
	}
	for !group && !separate && n < len(t.Queue) && sameQueueSettings(t.Queue[0].SendRequest, t.Queue[n].SendRequest) {
		n++
	}
	queue := t.Queue[:n:n]
	req := queue[len(queue)-1].SendRequest
	req.ThreadID, req.Steer, req.Attachments = id, false, nil
	if len(queue) > 1 {
		req.ClientSendID = ""
	}
	req.MemoryControl = false
	texts := make([]string, 0, len(queue))
	for _, q := range queue {
		req.MemoryControl = req.MemoryControl || q.MemoryControl
		// Messages joined from different senders, or with the person's
		// own, are the person's: only one sender's alone keep theirs.
		if q.From == nil || req.From == nil || *q.From != *req.From {
			req.From = nil
		}
		if s := strings.TrimSpace(q.Text); s != "" {
			texts = append(texts, s)
		}
		req.Attachments = append(req.Attachments, q.Attachments...)
	}
	req.Text = model.JoinReferenceMessages(texts)
	own, _ := model.SplitReferenceContext(req.Text)
	req.Parts = model.MessageParts(own)
	c.Update(id, func(t *model.Thread) { t.Queue = t.Queue[n:] })
	if c.Submit(req) == 0 {
		c.Update(id, func(t *model.Thread) {
			t.Queue = append(queue, t.Queue...)
			t.QueueSeparate, t.QueueHeld = separate, true
		})
	}
}

// steerQueued moves a queued message into the running turn.
func (c *Controller) SteerQueued(threadID, queuedID int) {
	if c.Remote != nil {
		c.forward("steerQueued", svcproto.Queued{Thread: threadID, ID: queuedID})
		return
	}
	t := c.ThreadWithID(threadID)
	if !t.Busy || t.Loading || c.ThreadAwaitsUser(t) {
		return
	}
	if owner, _ := c.BotForPath(c.ThreadWorkspace(threadID)); len(owner.Members) > 0 {
		return
	}
	for _, q := range t.Queue {
		if q.ID != queuedID {
			continue
		}
		req := q.SendRequest
		if switchesProfile(t, req) {
			return
		}
		req.ThreadID, req.Steer = threadID, true
		if c.BackendOf(t).Steer(t, req) {
			c.RemoveQueued(threadID, queuedID)
		}
		return
	}
}
