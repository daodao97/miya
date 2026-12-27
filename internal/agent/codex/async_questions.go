package codex

import (
	"encoding/json"
	"fmt"
	"strings"

	native "miya/internal/agent/codex/native"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	"miya/internal/textutil"
)

// Async questions arrive in an agent message, with no JSON-RPC request to
// resolve. Keep its text in history and make only live deliveries actionable.
func (b Adapter) askAsync(t model.Thread, e native.Event) {
	if e.Item.ID == "" || e.TurnID == "" || !t.Busy || t.StopRequested || t.TurnID != e.TurnID {
		return
	}
	for _, m := range t.Messages {
		if m.ItemID == e.Item.ID && m.TurnID == e.TurnID && m.Status == "completed" {
			return
		}
	}
	c := b.host
	s := c.Snapshot()
	for _, a := range c.Approvals() {
		if a.Async && a.ThreadID == e.ThreadID && a.ItemID == e.Item.ID && a.ProfileID == s.ProfileID {
			return
		}
	}
	id, _ := json.Marshal("codex-async:" + textutil.NewID())
	a := interaction.Request{
		Agent: b.ID(), ProfileID: s.ProfileID, Generation: s.Generation,
		ID: id, Method: "request_user_input_async", Category: interaction.Questions, Async: true,
		ThreadID: e.ThreadID, TurnID: e.TurnID, ItemID: e.Item.ID,
	}
	for i, input := range e.Item.Questions {
		if strings.TrimSpace(input.Title) == "" {
			return
		}
		q := interaction.Question{ID: fmt.Sprint(i + 1), Question: input.Title}
		for _, label := range input.Options {
			q.Options = append(q.Options, interaction.Option{Label: label})
		}
		a.Questions = append(a.Questions, q)
	}
	c.SetApprovals(append(append([]interaction.Request(nil), c.Approvals()...), a))
}

func (b Adapter) expireAsync(thread, keepTurn string) {
	c := b.host
	for _, a := range c.Approvals() {
		if a.Async && a.ThreadID == thread && a.ProfileID == c.Snapshot().ProfileID && a.TurnID != keepTurn {
			c.RemoveRequest(a.ID)
		}
	}
}

func (b Adapter) answerAsync(a interaction.Request, r interaction.Response) {
	c := b.host
	for _, pending := range c.Approvals() {
		if !pending.Async || string(pending.ID) != string(a.ID) {
			continue
		}
		if interaction.ValidateResponse(pending, r) != nil {
			return
		}
		t := c.FindThread(pending.ThreadID)
		if r.Action == interaction.Skip || t.ID == 0 || t.StopRequested || pending.Generation != c.Snapshot().Generation || (t.Busy && t.TurnID != pending.TurnID) {
			c.RemoveRequest(pending.ID)
			return
		}
		var answers []string
		for _, q := range pending.Questions {
			text := r.Answers[q.ID]
			if len(pending.Questions) > 1 {
				text = q.Question + "\n" + text
			}
			answers = append(answers, text)
		}
		// Answer as user input without interpreting slash commands or
		// expanding references embedded in agent-provided option labels.
		req := model.SendRequest{
			ThreadID: t.ID, Text: strings.Join(answers, "\n\n"), Steer: t.Busy,
			KeepSessionSettings: true, Model: t.LaunchModel, Effort: t.LaunchEffort, Policy: c.PermissionForThread(t),
		}
		if c.SubmitExpanded(req) != 0 {
			c.RemoveRequest(pending.ID)
		}
		return
	}
}
