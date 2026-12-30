package controller

import (
	"encoding/json"
	"errors"
	"fmt"

	"miya/internal/agent"
	codex "miya/internal/agent/codex/native"
	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/textutil"
)

func (c *Controller) PhoneApprovalResponse(r remote.Request) error {
	for _, a := range c.Approvals() {
		if !textutil.SameJSON(a.ID, r.Approval) {
			continue
		}
		threadID := 0
		if t, ok := c.approvalThread(a); ok {
			threadID = t.ID
		}
		err := c.respondPhoneApproval(a, r)
		if err == nil && threadID != 0 {
			c.notePhoneOriginatedThread(threadID)
		}
		return err
	}
	return fmt.Errorf("Request already handled or expired")
}

func (c *Controller) respondPhoneApproval(a interaction.Request, r remote.Request) error {
	if r.ApprovalVersion != "" && r.ApprovalVersion != phoneproto.ApprovalFingerprint(a) {
		return errors.New("Request changed. Confirm again.")
	}
	if r.Remember {
		if a.Kind() == interaction.Form {
			return c.RespondMCPAlways(a)
		}
		return c.answerPhone(a, interaction.Response{Action: interaction.Allow, Remember: true})
	}
	if r.Response != nil {
		return c.answerPhone(a, *r.Response)
	}
	var result any
	switch a.Kind() {
	case interaction.Questions:
		var v struct {
			Answers map[string]struct {
				Answers []string `json:"answers"`
			} `json:"answers"`
		}
		if json.Unmarshal(r.Result, &v) != nil || v.Answers == nil {
			return errors.New("Invalid answer")
		}
		reply := interaction.Response{Action: interaction.Skip}
		if len(v.Answers) > 0 {
			reply.Action = interaction.Submit
			reply.Answers = map[string]string{}
			reply.MultiAnswers = map[string][]string{}
			for id, answer := range v.Answers {
				q, ok := a.QuestionByID(id)
				if !ok {
					return errors.New("Invalid answer")
				}
				values := answer.Answers
				if q.MultiSelect {
					reply.MultiAnswers[q.ID] = values
				} else if len(values) == 1 {
					reply.Answers[q.ID] = values[0]
				} else {
					return errors.New("Invalid answer")
				}
			}
		}
		return c.answerPhone(a, reply)
	case interaction.Form:
		var v struct {
			Action  string         `json:"action"`
			Content map[string]any `json:"content,omitempty"`
		}
		if json.Unmarshal(r.Result, &v) != nil {
			return errors.New("Invalid form response")
		}
		switch v.Action {
		case "accept":
			if a.Mode != "url" {
				if v.Content == nil {
					return errors.New("Complete the form")
				}
				if err := codex.ValidateForm(a.RequestedSchema, v.Content); err != nil {
					return err
				}
			}
		case "decline", "cancel":
		default:
			return errors.New("Invalid form action")
		}
		result = v
	default:
		// Some adapters only accept typed approval responses. Older
		// phones still send their allow flag for this kind of request.
		if _, legacy := c.ApprovalOwner(a).(agent.LegacyResponder); !legacy && a.Kind() == interaction.Approval {
			action := interaction.Decline
			if r.Allow {
				action = interaction.Allow
			}
			c.Answer(a, interaction.Response{Action: action})
			return nil
		}
		result = codex.ApprovalResult(a, r.Allow)
	}
	c.Respond(a, result)
	return nil
}

// A submission that failed locally still has its card. Keep the phone's
// draft in that case so the user can retry.
func (c *Controller) answerPhone(a interaction.Request, r interaction.Response) error {
	if err := interaction.ValidateResponse(a, r); err != nil {
		return err
	}
	c.Answer(a, r)
	if a.Async && c.Remote == nil {
		for _, pending := range c.Approvals() {
			if textutil.SameJSON(pending.ID, a.ID) {
				return errors.New(textutil.FirstNonEmpty(c.LastSubmitError, "Could not send the answer"))
			}
		}
	}
	return nil
}
