package antigravity

import (
	"errors"
	"strings"
	"time"

	"miya/internal/agent/antigravity/native"
	"miya/internal/async"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
)

// A second session/prompt on the same ACP connection steers the active
// turn. Serialize writes (including attachment preparation), never replies.
func (b *Adapter) Steer(t model.Thread, req model.SendRequest) bool {
	c := b.host
	run := c.Run(t.ID)
	if run == nil || !run.streaming || run.stopping || !run.promptSent() || len(run.approvals) > 0 || !run.client.Alive() || run.ctx.Err() != nil {
		return false
	}
	previous, replyWait, written := run.lastWrite, run.lastReply, make(chan struct{})
	run.lastWrite = written
	run.pending++
	req.Steer = true
	now := time.Now().UnixMilli()
	msg := b.userMessage(t, req, run.epoch, now)
	c.Update(t.ID, func(t *model.Thread) {
		run.projection.completeChunk(t.Messages, now)
		t.LastActivityAt, t.LastOutputAtMs = now, now
		t.Messages = append(t.Messages, msg)
	})
	cwd, ref := c.ThreadWorkspace(t.ID), c.ThreadRef(t).URL()
	go func() {
		select {
		case <-previous:
		case <-run.ctx.Done():
		}
		if replyWait != nil {
			select {
			case <-replyWait:
			case <-run.ctx.Done():
			}
		}
		mem := c.Memories().PrepareInput(t, req, cwd, ref)
		input, err := promptInput(run.binary, composer.CollaborationTaggedInput(mem.Text(req.Text), req.Parts), req.Attachments, run.inlineImages)
		var reason string
		sent := false
		if err == nil {
			active := false
			for {
				type steerCheck struct {
					ok    bool
					reply chan struct{}
				}
				check, ok := async.OnMain(run.ctx, c.Dispatch, func() steerCheck {
					if c.Run(t.ID) != run || !run.streaming || run.stopping || len(run.approvals) > 0 {
						return steerCheck{}
					}
					return steerCheck{ok: true, reply: run.lastReply}
				})
				if !ok || !check.ok {
					break
				}
				if check.reply == nil || check.reply == replyWait {
					active = true
					break
				}
				replyWait = check.reply
				select {
				case <-replyWait:
				case <-run.ctx.Done():
				}
				if run.ctx.Err() != nil {
					break
				}
			}
			if active {
				reason, err = run.client.Prompt(run.ctx, run.sessionID, input, func() {
					sent = true
					close(written)
				})
			}
		}
		if !sent {
			close(written)
		}
		// Only retry a known rejection. A lost reply may follow delivery.
		rejected := !sent || steerRejected(err)
		mem.Finish(!rejected)
		c.Dispatch(func() {
			if rejected {
				if c.Run(t.ID) == run {
					c.Update(t.ID, func(t *model.Thread) { run.removeSteer(t, msg.ID) })
					c.Enqueue(t.ID, req)
				}
				reason, err = "end_turn", nil
			}
			run.promptDone(reason, err)
		})
	}()
	return true
}

// steerRejected reports ACP RPC errors that prove agy refused the steered
// session/prompt before adding it to the session. In particular, agy rejects a
// steer with -32603 when the active prompt is still waiting for a permission
// or elicitation/question answer (including right after a reply is sent).
func steerRejected(err error) bool {
	var rpc *native.RPCError
	if !errors.As(err, &rpc) {
		return false
	}
	switch rpc.Code {
	case -32600, -32601, -32602, -32002:
		return true
	case -32603:
		msg := strings.ToLower(rpc.Message)
		return strings.Contains(msg, "can't add this prompt") ||
			strings.Contains(msg, "cannot add this prompt") ||
			strings.Contains(msg, "waiting for a permission or question answer")
	default:
		return false
	}
}

// ACP chunks and tools are indexed by transcript position. Preserve their
// targets when output arrived after a rejected optimistic message.
func (run *Run) removeSteer(t *model.Thread, id int) {
	for i := len(t.Messages) - 1; i >= run.firstMessage; i-- {
		if t.Messages[i].ID != id {
			continue
		}
		t.Messages = append(t.Messages[:i:i], t.Messages[i+1:]...)
		p := &run.projection
		if p.openIndex > i {
			p.openIndex--
		}
		for key, index := range p.items {
			if index > i {
				p.items[key]--
			}
		}
		return
	}
}
