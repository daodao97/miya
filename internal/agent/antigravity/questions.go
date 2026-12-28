package antigravity

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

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
		Properties orderedProperties
		Required   []string
	}
}

type orderedProperties struct {
	order  []string
	fields map[string]field
}

func (p *orderedProperties) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return json.Unmarshal(data, &p.fields)
	}
	p.order = nil
	p.fields = map[string]field{}
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := k.(string)
		var f field
		if err := dec.Decode(&f); err != nil {
			return err
		}
		if _, seen := p.fields[key]; !seen {
			p.order = append(p.order, key)
		}
		p.fields[key] = f
	}
	_, err = dec.Token()
	return err
}

func (p orderedProperties) keys() []string {
	var keys []string
	if len(p.order) > 0 {
		keys = slices.Clone(p.order)
	} else {
		keys = slices.Sorted(maps.Keys(p.fields))
	}
	// agy encodes ask_question properties from a Go map (q1, q10, q2, ...),
	// which JSON-marshals lexicographically. Sort numbered question keys
	// naturally so q2 stays ahead of q10.
	if allNumberedQuestionKeys(keys) {
		slices.SortFunc(keys, compareNumberedQuestionKeys)
	}
	return keys
}

func allNumberedQuestionKeys(keys []string) bool {
	if len(keys) == 0 {
		return false
	}
	for _, k := range keys {
		if _, _, ok := parseNumberedQuestionKey(k); !ok {
			return false
		}
	}
	return true
}

func parseNumberedQuestionKey(k string) (num int, other bool, ok bool) {
	rest, found := strings.CutPrefix(k, "q")
	if !found {
		return 0, false, false
	}
	if base, trimmed := strings.CutSuffix(rest, "_other"); trimmed {
		rest = base
		other = true
	}
	if rest == "" {
		return 0, false, false
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 0 {
		return 0, false, false
	}
	return n, other, true
}

func compareNumberedQuestionKeys(a, b string) int {
	an, aOther, _ := parseNumberedQuestionKey(a)
	bn, bOther, _ := parseNumberedQuestionKey(b)
	if an != bn {
		return an - bn
	}
	if aOther != bOther {
		if !aOther {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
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
	otherKey  map[string]string
}

const otherDescriptionPrefix = "Optional free-form answer to:"

func isPlainOptionalStringField(name string, f field, required []string) bool {
	if slices.Contains(required, name) {
		return false
	}
	return (f.Type == "" || f.Type == "string") &&
		len(f.Enum) == 0 && len(f.OneOf) == 0 && len(f.AnyOf) == 0 && f.Items == nil
}

func matchesCompanionOther(baseName string, baseQuestion string, otherName string, other field, required []string) bool {
	if otherName == baseName || !isPlainOptionalStringField(otherName, other, required) {
		return false
	}
	if otherName == baseName+"_other" {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(other.Title), "Other") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(other.Description), otherDescriptionPrefix); ok {
			return strings.TrimSpace(rest) == strings.TrimSpace(baseQuestion)
		}
	}
	return false
}

func (e elicitation) questions() *questionForm {
	s := e.RequestedSchema
	if s.Type != "object" || len(s.Properties.fields) == 0 {
		return nil
	}
	form := &questionForm{
		values:   map[string]map[string]any{},
		otherKey: map[string]string{},
	}
	for _, k := range s.Required {
		if _, ok := s.Properties.fields[k]; !ok {
			return nil
		}
	}

	keys := s.Properties.keys()
	type parsedField struct {
		name      string
		question  interaction.Question
		values    map[string]any
		isBoolean bool
	}
	parsed := make([]parsedField, 0, len(keys))

	for _, name := range keys {
		f := s.Properties.fields[name]
		q := interaction.Question{
			ID:       name,
			Optional: !slices.Contains(s.Required, name),
			Question: textutil.FirstNonEmpty(f.Description, f.Title, e.Message, name),
			Header:   f.Title,
		}
		if q.Header == q.Question {
			q.Header = ""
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
		isBoolean := f.Type == "boolean"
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
		parsed = append(parsed, parsedField{name: name, question: q, values: values, isBoolean: isBoolean})
	}

	// agy represents each ask_question item as two JSON Schema fields:
	// a choice field (`q1`) plus a companion optional free-form field
	// (`q1_other`, titled "Other"). Fold them into one Miya question with
	// built-in write-in support so users see N questions instead of 2N.
	absorbed := map[string]bool{}
	for i := range parsed {
		p := &parsed[i]
		if len(p.values) == 0 || p.isBoolean {
			continue
		}
		for _, candidate := range keys {
			if absorbed[candidate] {
				continue
			}
			if matchesCompanionOther(p.name, p.question.Question, candidate, s.Properties.fields[candidate], s.Required) {
				absorbed[candidate] = true
				form.otherKey[p.name] = candidate
				p.question.OptionsOnly = false
				p.question.Optional = false
				break
			}
		}
	}

	for _, p := range parsed {
		if absorbed[p.name] {
			continue
		}
		form.questions = append(form.questions, p.question)
		form.values[p.name] = p.values
	}
	if len(form.questions) == 1 && form.questions[0].Header == "" && form.questions[0].Question != e.Message {
		form.questions[0].Header = e.Message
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
		otherID := form.otherKey[q.ID]
		switch {
		case q.MultiSelect:
			var selected []string
			var custom string
			for _, label := range r.MultiAnswers[q.ID] {
				if v, ok := values[label]; ok {
					selected = append(selected, v.(string))
				} else if otherID != "" {
					custom = label
				}
			}
			if len(selected) > 0 {
				content[q.ID] = selected
			}
			if custom != "" {
				content[otherID] = custom
			}
		case otherID != "":
			ans := r.Answers[q.ID]
			if v, ok := values[ans]; ok {
				content[q.ID] = v
			} else {
				content[otherID] = ans
			}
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
