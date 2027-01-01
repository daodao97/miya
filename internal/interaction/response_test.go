package interaction

import (
	"encoding/json"
	"testing"
)

func TestEmptyFormConfirmationSurvivesJSON(t *testing.T) {
	request := Request{Category: Form, Mode: "form", RequestedSchema: json.RawMessage(`{"type":"object","properties":{}}`)}
	data, err := json.Marshal(Response{Action: Allow, Content: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	var reply Response
	if err := json.Unmarshal(data, &reply); err != nil {
		t.Fatal(err)
	}
	if err := ValidateResponse(request, reply); err != nil {
		t.Fatalf("empty confirmation lost in transit: %s: %v", data, err)
	}
	if err := ValidateResponse(request, Response{Action: Allow}); err == nil {
		t.Fatal("missing form content was accepted")
	}
	request.RequestedSchema = json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}`)
	if err := ValidateResponse(request, reply); err == nil {
		t.Fatal("required fields were bypassed by an empty confirmation")
	}
}

func TestQuestionSelectionsAndOptionalWriteIn(t *testing.T) {
	choice := Question{ID: "checks", MultiSelect: true, OptionsOnly: true, Options: []Option{{Label: "A, B"}, {Label: "C"}}}
	a := Request{Category: Questions, Questions: []Question{choice, {ID: "comment", Optional: true}}}
	d := NewQuestionDraft(a.Questions)
	if d.Progress(a.Questions).Complete {
		t.Fatal("preselected an answer")
	}
	d.Choose(choice, "A, B")
	d.Choose(choice, "C")
	d.Choose(choice, "C")
	if !d.Progress(a.Questions).Complete {
		t.Fatal("optional comment blocked submission")
	}
	r := d.Response(a.Questions)
	if err := ValidateResponse(a, r); err != nil || len(r.Answers) != 0 || len(r.MultiAnswers["checks"]) != 1 || r.MultiAnswers["checks"][0] != "A, B" {
		t.Fatalf("wrong answer: %+v %v", r, err)
	}
	for _, bad := range [][]string{nil, {"C", "C"}, {"unlisted"}} {
		r.MultiAnswers["checks"] = bad
		if ValidateResponse(a, r) == nil {
			t.Fatalf("accepted invalid answer: %+v", r)
		}
	}
	if ValidateResponse(a, Response{Action: Submit, Answers: map[string]string{"checks": "C"}}) == nil {
		t.Fatal("accepted a scalar for a multi-select")
	}
}

func TestRequestBlocksTurn(t *testing.T) {
	cases := []struct {
		name string
		req  Request
		want bool
	}{
		{"blocking permission", Request{ID: json.RawMessage(`"antigravity:p1"`), Category: Approval}, true},
		{"blocking question", Request{ID: json.RawMessage(`"antigravity:q1"`), Category: Questions}, true},
		{"blocking form", Request{ID: json.RawMessage(`"codex:f1"`), Category: Form}, true},
		{"async question", Request{ID: json.RawMessage(`"codex:async:1"`), Category: Questions, Async: true}, false},
		{"automation review", Request{ID: json.RawMessage(`"miya:review:r1"`), Category: Approval}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.req.BlocksTurn(); got != tc.want {
				t.Fatalf("BlocksTurn() = %v, want %v", got, tc.want)
			}
		})
	}
}
