package antigravity

import (
	"errors"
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
	if run == nil || !run.streaming || run.stopping || !run.promptSent() || !run.client.Alive() || run.ctx.Err() != nil {
		return false
	}
	previous, written := run.lastWrite, make(chan struct{})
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
		<-previous
		mem := c.Memories().PrepareInput(t, req, cwd, ref)
		input, err := promptInput(run.binary, composer.CollaborationTaggedInput(mem.Text(req.Text), req.Parts), req.Attachments, run.inlineImages)
		var reason string
		sent := false
		if err == nil {
			active, _ := async.OnMain(run.ctx, c.Dispatch, func() bool {
				return c.Run(t.ID) == run && !run.stopping
			})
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
		var rpc *native.RPCError
		rejected := !sent || errors.As(err, &rpc) && (rpc.Code == -32601 || rpc.Code == -32602 || rpc.Code == -32002)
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
