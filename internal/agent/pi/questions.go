package pi

import (
	"encoding/json"
	"fmt"
	"time"

	pinative "miya/internal/agent/pi/native"
	"miya/internal/interaction"
	"miya/internal/textutil"
)

func dialogQuestion(d pinative.Dialog) interaction.Question {
	q := interaction.Question{ID: d.Method, Question: d.Title, Placeholder: d.Placeholder, Prefill: d.Prefill}
	switch d.Method {
	case "select":
		q.OptionsOnly = true
		for _, label := range d.Options {
			q.Options = append(q.Options, interaction.Option{Label: label})
		}
	case "confirm":
		if d.Message != "" {
			q.Header, q.Question = d.Title, d.Message
		}
		q.OptionsOnly = true
		q.Options = []interaction.Option{{Label: tr("Yes")}, {Label: tr("No")}}
	case "editor":
		q.Multiline = true
	}
	return q
}

func (b Adapter) dialog(thread int, d pinative.Dialog) {
	c := b.host
	run := c.Run(thread)
	if run == nil {
		return
	}
	t := c.ThreadWithID(thread)
	q := dialogQuestion(d)
	if t.StopRequested || t.ServerID == "" || d.ID == "" || (q.OptionsOnly && len(q.Options) == 0) {
		go run.ReplyDialog(d.ID, nil)
		return
	}
	for _, pending := range c.Approvals() {
		if pending.Owner() == b.ID() && pending.TurnID == run.Epoch() && pending.ItemID == d.ID {
			return
		}
	}
	id, _ := json.Marshal(fmt.Sprintf("pi:%d:%s", thread, textutil.NewID()))
	a := interaction.Request{
		ID: id, Agent: b.ID(), ProfileID: t.ProfileID, ThreadID: t.ServerID, TurnID: run.Epoch(), ItemID: d.ID,
		Category: interaction.Questions, Method: "extension_ui_request", Questions: []interaction.Question{q},
	}
	c.SetApprovals(append(append([]interaction.Request(nil), c.Approvals()...), a))
	// Pi resolves timed dialogs itself, without sending a close event.
	if d.Timeout > 0 {
		time.AfterFunc(time.Duration(d.Timeout)*time.Millisecond, func() {
			c.Dispatch(func() {
				if c.Run(thread) == run {
					c.RemoveRequest(id)
				}
			})
		})
	}
}

func (b Adapter) Reply(a interaction.Request, r interaction.Response) {
	c := b.host
	for _, pending := range c.Approvals() {
		if pending.Owner() != b.ID() || string(pending.ID) != string(a.ID) {
			continue
		}
		var local string
		var thread int
		if json.Unmarshal(pending.ID, &local) != nil {
			return
		}
		if _, err := fmt.Sscanf(local, "pi:%d:", &thread); err != nil {
			return
		}
		run := c.Run(thread)
		if run == nil || run.Epoch() != pending.TurnID || len(pending.Questions) != 1 || interaction.ValidateResponse(pending, r) != nil {
			return
		}
		q := pending.Questions[0]
		var answer any
		if r.Action == interaction.Submit {
			answer = r.Answers[q.ID]
			if q.ID == "confirm" {
				answer = answer == q.Options[0].Label
			}
		}
		c.RemoveRequest(pending.ID)
		go func() {
			if err := run.ReplyDialog(pending.ItemID, answer); err != nil {
				run.Stop()
			}
		}()
		return
	}
}

func (b Adapter) dismissDialogs(run *pinative.Client, cancel bool) {
	for _, a := range b.host.Approvals() {
		if a.Owner() == b.ID() && a.TurnID == run.Epoch() {
			b.host.RemoveRequest(a.ID)
			if cancel {
				go run.ReplyDialog(a.ItemID, nil)
			}
		}
	}
}
