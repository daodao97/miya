package antigravity

import (
	"encoding/json"
	"maps"
	"slices"

	"miya/internal/agent/antigravity/native"
	"miya/internal/interaction"
	"miya/internal/textutil"
)

// ACP elicitation uses JSON Schema. Keep native const values server-side:
// display titles are not necessarily the strings agy expects back.
type elicitation struct {
	SessionID, ToolCallID, Mode, Message string
	RequestedSchema                      struct {
		Type       string
		Properties map[string]field
		Required   []string
	}
}
type field struct {
	Type, Title, Description string
	OneOf, AnyOf             []choice
	Enum                     []string
	Items                    *field
}
type choice struct{ Const, Title, Description string }
type questionForm struct {
	questions []interaction.Question
	values    map[string]map[string]any
}

func (e elicitation) questions() *questionForm {
	s := e.RequestedSchema
	if s.Type != "object" || len(s.Properties) == 0 {
		return nil
	}
	form := &questionForm{values: map[string]map[string]any{}}
	for _, k := range s.Required {
		if _, ok := s.Properties[k]; !ok {
			return nil
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
		f := s.Properties[name]
		q := interaction.Question{ID: name, Optional: !slices.Contains(s.Required, name), Question: textutil.FirstNonEmpty(f.Description, f.Title, e.Message, name), Header: f.Title}
		if q.Header == q.Question {
			q.Header = ""
		}
		if q.Header == "" && q.Question != e.Message && len(s.Properties) == 1 {
			q.Header = e.Message
		}
		if f.Type == "array" {
			if f.Items == nil {
				return nil
			}
			q.MultiSelect = true
			f = *f.Items
		}
		values := map[string]any{}
		add := func(label, detail string, value any) bool {
			if _, dup := values[label]; dup || label == "" {
				return false
			}
			q.Options = append(q.Options, interaction.Option{Label: label, Description: detail})
			values[label] = value
			return true
		}
		switch f.Type {
		case "boolean":
			if q.MultiSelect {
				return nil
			}
			add(tr("Yes"), "", true)
			add(tr("No"), "", false)
		case "", "string":
			for _, o := range slices.Concat(f.OneOf, f.AnyOf) {
				if !add(textutil.FirstNonEmpty(o.Title, o.Const), o.Description, o.Const) {
					return nil
				}
			}
			for _, v := range f.Enum {
				if !add(v, "", v) {
					return nil
				}
			}
			if q.MultiSelect && len(values) == 0 {
				return nil
			}
		default:
			return nil
		}
		q.OptionsOnly = len(values) > 0
		form.questions = append(form.questions, q)
		form.values[name] = values
	}
	return form
}

func (form *questionForm) result(r interaction.Response) (map[string]any, bool) {
	if interaction.ValidateResponse(interaction.Request{Category: interaction.Questions, Questions: form.questions}, r) != nil {
		return nil, false
	}
	if r.Action == interaction.Skip {
		return map[string]any{"action": "cancel"}, true
	}
	content := map[string]any{}
	for _, q := range form.questions {
		if q.Optional && len(r.MultiAnswers[q.ID]) == 0 && r.Answers[q.ID] == "" {
			continue
		}
		values := form.values[q.ID]
		switch {
		case q.MultiSelect:
			var selected []string
			for _, label := range r.MultiAnswers[q.ID] {
				selected = append(selected, values[label].(string))
			}
			content[q.ID] = selected
		case q.OptionsOnly:
			content[q.ID] = values[r.Answers[q.ID]]
		default:
			content[q.ID] = r.Answers[q.ID]
		}
	}
	return map[string]any{"action": "accept", "content": content}, true
}

func (b *Adapter) elicit(run *Run, client *native.Client, thread int, id json.RawMessage, e elicitation) {
	c := b.host
	if c.Run(thread) != run || run.stopping || !run.streaming || run.sessionID != e.SessionID {
		go replyForm(client, id, map[string]any{"action": "cancel"})
		return
	}
	form := e.questions()
	if form == nil {
		// agy can fall back to asking in chat for unsupported schemas.
		go client.Reject(id, -32602, "Unsupported question schema")
		return
	}
	local, _ := json.Marshal("antigravity:" + textutil.NewID())
	run.approvals[string(local)] = pendingApproval{localID: local, nativeID: id, form: form}
	a := interaction.Request{
		ID: local, Agent: b.ID(), ProfileID: c.ThreadWithID(thread).ProfileID,
		Category: interaction.Questions, Method: "elicitation/create", ThreadID: e.SessionID,
		TurnID: run.epoch, ItemID: e.ToolCallID, Questions: form.questions, Message: e.Message,
	}
	c.SetApprovals(append(append([]interaction.Request(nil), c.Approvals()...), a))
}

func replyForm(client *native.Client, id json.RawMessage, result map[string]any) {
	if err := client.Reply(id, result); err != nil {
		client.Stop()
	}
}
