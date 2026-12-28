package controller

import (
	"context"
	"encoding/json"
	"fmt"

	"miya/internal/agent"
	codex "miya/internal/agent/codex/native"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
)

func (c *Controller) removeRequest(id json.RawMessage) {
	c.deleteApprovalScope(id)
	out := []codex.Approval{}
	for _, v := range c.Approvals() {
		if string(v.ID) != string(id) {
			out = append(out, v)
		}
	}
	c.SetApprovals(out)
}

func (c *Controller) ServerRequest(f codex.Frame) { c.codexAdapter().HandleRequest(f) }

func (c *Controller) Respond(a codex.Approval, result any) {
	if c.Remote != nil {
		c.removeRequest(a.ID)
		c.forward("respond", svcproto.Respond{ID: a.ID, Result: result})
		return
	}
	// A stale card may have been resolved by interruption while the UI was open.
	found := false
	for _, v := range c.Approvals() {
		if string(v.ID) == string(a.ID) &&
			(a.ProfileID == "" || v.ProfileID == a.ProfileID) &&
			(a.Generation == 0 || v.Generation == a.Generation) {
			found = true
			break
		}
	}
	if !found {
		return
	}
	if codex.IsMiyaApproval(a) {
		c.respondMiya(a, result)
		return
	}
	if legacy, ok := c.ApprovalOwner(a).(agent.LegacyResponder); ok {
		legacy.RespondNative(a, result)
	}
}

// AskUser shows a card in caller's conversation and returns its id and the
// channel its answer arrives on.
func (c *Controller) AskUser(caller model.Thread, reason, detail string) (json.RawMessage, chan bool) {
	return c.AskUserScoped(caller, reason, detail, "")
}

// AskUserScoped shows a card in caller's conversation. When scope is non-empty,
// the card offers "Always allow in this conversation", and accepting remembers
// the trusted scope for the rest of the controller's lifetime.
func (c *Controller) AskUserScoped(caller model.Thread, reason, detail, scope string) (json.RawMessage, chan bool) {
	c.miyaSerial++
	id, _ := json.Marshal(fmt.Sprintf("miya:%d:%d", caller.ID, c.miyaSerial))
	ch := make(chan bool, 1)
	if c.miyaPending == nil {
		c.miyaPending = map[string]chan bool{}
	}
	c.miyaPending[string(id)] = ch
	a := codex.Approval{ID: id, Method: "miya/automation", ThreadID: caller.ServerID, Reason: reason, Command: detail, AllowSession: scope != ""}
	if scope != "" {
		c.registerApprovalScope(id, scope)
	}
	c.SetApprovals(append(append([]codex.Approval(nil), c.Approvals()...), a))
	return id, ch
}

func (c *Controller) respondMiya(a codex.Approval, result any) {
	c.removeRequest(a.ID)
	if id, ok := reviewOfApproval(a); ok {
		c.answerReview(id, result)
		return
	}
	ch := c.miyaPending[string(a.ID)]
	delete(c.miyaPending, string(a.ID))
	if ch == nil {
		return
	}
	data, _ := json.Marshal(result)
	var r struct {
		Decision string `json:"decision"`
	}
	_ = json.Unmarshal(data, &r)
	ch <- r.Decision == "accept"
}

// waitUser waits off the main thread for the answer to a card.
func (c *Controller) waitUser(id json.RawMessage, ch chan bool) bool {
	return c.waitUserContext(context.Background(), id, ch)
}

func (c *Controller) waitUserContext(ctx context.Context, id json.RawMessage, ch chan bool) bool {
	ctx, cancel := context.WithTimeout(ctx, svcclient.CardTimeout)
	defer cancel()
	select {
	case ok := <-ch:
		return ok
	case <-ctx.Done():
		c.Dispatch(func() {
			delete(c.miyaPending, string(id))
			c.removeRequest(id)
		})
		return false
	}
}

// approvalThread is the conversation an approval waits in, resolved across all
// workspaces by embedded thread ID (Claude, Pi, Miya) or backend session ID.
func (c *Controller) approvalThread(a codex.Approval) (model.Thread, bool) {
	return appmodel.MatchApprovalThread(c.AllThreads(), a)
}

// threadAwaitsUser reports whether a conversation waits for an approval or
// an answer.
func (c *Controller) ThreadAwaitsUser(t model.Thread) bool {
	if c.Approvals == nil {
		return false
	}
	for _, a := range c.Approvals() {
		// A review does not hold up the run that asked: it already ended
		// the call, and the decision comes as a new wake.
		if _, review := reviewOfApproval(a); review || a.Async {
			continue
		}
		if at, ok := c.approvalThread(a); ok && at.ID == t.ID {
			return true
		}
	}
	return false
}

// Answer is the UI entry point. Native reply encoding belongs to the adapter.
func (c *Controller) Answer(a interaction.Request, reply interaction.Response) {
	if reply.Remember && reply.Action == interaction.Allow {
		if c.Remote != nil {
			c.removeRequest(a.ID)
			c.forward("answer", svcproto.Answer{ID: a.ID, Response: reply})
			return
		}
		c.answerRemembered(a)
		return
	}
	c.answerOnce(a, reply)
}

func (c *Controller) answerOnce(a interaction.Request, reply interaction.Response) {
	if a.Owner() == "miya" {
		c.Respond(a, codex.EncodeResponse(a, reply))
		return
	}
	backend := c.ApprovalOwner(a)
	if c.Remote != nil {
		if _, legacy := backend.(agent.LegacyResponder); !legacy || a.Async {
			c.forward("answer", svcproto.Answer{ID: a.ID, Response: reply})
			return
		}
	}
	backend.Reply(a, reply)
}
