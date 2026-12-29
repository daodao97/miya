package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"miya/internal/agent"
	codex "miya/internal/agent/codex/native"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/textutil"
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

func (c *Controller) hasPendingRequest(a interaction.Request) bool {
	if c.Approvals == nil {
		return false
	}
	for _, v := range c.Approvals() {
		if string(v.ID) == string(a.ID) &&
			(a.ProfileID == "" || v.ProfileID == a.ProfileID) &&
			(a.Generation == 0 || v.Generation == a.Generation) {
			return true
		}
	}
	return false
}

func (c *Controller) answerOnce(a interaction.Request, reply interaction.Response) {
	if a.Owner() == "miya" {
		c.Respond(a, codex.EncodeResponse(a, reply))
		return
	}
	backend := c.ApprovalOwner(a)
	if c.Remote != nil {
		if _, legacy := backend.(agent.LegacyResponder); !legacy || a.Async || a.Kind() == interaction.Questions {
			c.forward("answer", svcproto.Answer{ID: a.ID, Response: reply})
			return
		}
	}
	recordAnswer := a.Kind() == interaction.Questions && !a.Async && c.hasPendingRequest(a) && interaction.ValidateResponse(a, reply) == nil
	backend.Reply(a, reply)
	if recordAnswer && !c.hasPendingRequest(a) {
		c.recordQuestionAnswer(a, reply)
	}
}

func buildQuestionAnswerCard(a interaction.Request, reply interaction.Response) model.QuestionAnswerCard {
	card := model.QuestionAnswerCard{
		Skipped: reply.Action == interaction.Skip,
		Items:   make([]model.QuestionAnswerItem, 0, len(a.Questions)),
	}
	for _, q := range a.Questions {
		item := model.QuestionAnswerItem{
			Header:   strings.TrimSpace(q.Header),
			Question: textutil.FirstNonEmpty(strings.TrimSpace(q.Question), strings.TrimSpace(q.Header), q.ID),
			Secret:   q.IsSecret,
		}
		if item.Header == item.Question {
			item.Header = ""
		}
		if !card.Skipped {
			if q.MultiSelect {
				for _, ans := range reply.MultiAnswers[q.ID] {
					ans = strings.TrimSpace(ans)
					if ans == "" {
						continue
					}
					if q.IsSecret {
						ans = "••••••••"
					}
					item.Answers = append(item.Answers, ans)
				}
			} else if ans := strings.TrimSpace(reply.Answers[q.ID]); ans != "" {
				if q.IsSecret {
					ans = "••••••••"
				}
				item.Answers = []string{ans}
			}
		}
		card.Items = append(card.Items, item)
	}
	return card
}

func formatQuestionAnswerSummary(card model.QuestionAnswerCard) string {
	var lines []string
	for _, item := range card.Items {
		if item.Question != "" {
			lines = append(lines, item.Question)
		}
		if card.Skipped || len(item.Answers) == 0 {
			lines = append(lines, tr("Skipped"))
		} else {
			lines = append(lines, strings.Join(item.Answers, ", "))
		}
	}
	return strings.Join(lines, "\n")
}

func (c *Controller) recordQuestionAnswer(a interaction.Request, reply interaction.Response) {
	if len(a.Questions) == 0 {
		return
	}
	t, ok := c.approvalThread(a)
	if !ok || t.ID == 0 {
		return
	}
	card := buildQuestionAnswerCard(a, reply)
	if len(card.Items) == 0 {
		return
	}
	now := time.Now().UnixMilli()
	rawID := strings.Trim(string(a.ID), `"`)
	msg := model.Message{
		ID:             c.NextID(),
		Role:           "answer",
		Kind:           "questionAnswer",
		ItemID:         "question-answer:" + rawID,
		TurnID:         textutil.FirstNonEmpty(a.TurnID, t.TurnID),
		Content:        formatQuestionAnswerSummary(card),
		QuestionAnswer: &card,
		Status:         "completed",
		SentAtMs:       now,
		CompletedAtMs:  now,
	}
	c.Update(t.ID, func(th *model.Thread) {
		th.Messages = append(th.Messages, msg)
		th.LastActivityAt = max(th.LastActivityAt, now)
		th.LastOutputAtMs = max(th.LastOutputAtMs, now)
	})
}
