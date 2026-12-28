package antigravity

import (
	"encoding/json"
	"reflect"
	"testing"

	"miya/internal/interaction"
)

func TestElicitationMergesCompanionOtherFields(t *testing.T) {
	raw := `{
		"sessionId": "s1",
		"toolCallId": "tc1",
		"mode": "form",
		"message": "Please answer the questions",
		"requestedSchema": {
			"type": "object",
			"properties": {
				"q1": {
					"type": "string",
					"title": "文件引用的呈现形式选哪种?",
					"oneOf": [
						{"const": "card", "title": "(Recommended) 独立段落渲染为文件卡片"},
						{"const": "chip", "title": "全部统一渲染为轻量行内文件胶囊"}
					]
				},
				"q1_other": {
					"type": "string",
					"title": "Other",
					"description": "Optional free-form answer to: 文件引用的呈现形式选哪种?"
				},
				"q2": {
					"type": "array",
					"title": "桌面端点击这类文件产物时的打开方式?",
					"items": {
						"type": "string",
						"anyOf": [
							{"const": "ext", "title": "二进制产物用系统默认应用打开"},
							{"const": "panel", "title": "保持现有行为"}
						]
					}
				},
				"q2_other": {
					"type": "string",
					"title": "Other",
					"description": "Optional free-form answer to: 桌面端点击这类文件产物时的打开方式?"
				}
			}
		}
	}`
	var e elicitation
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		t.Fatal(err)
	}
	form := e.questions()
	if form == nil {
		t.Fatal("expected valid questionForm")
	}
	if len(form.questions) != 2 {
		t.Fatalf("got %d questions, want 2: %+v", len(form.questions), form.questions)
	}
	q1, q2 := form.questions[0], form.questions[1]
	if q1.ID != "q1" || q1.Question != "文件引用的呈现形式选哪种?" || q1.OptionsOnly || q1.Optional || q1.MultiSelect {
		t.Fatalf("unexpected q1: %+v", q1)
	}
	if q2.ID != "q2" || q2.Question != "桌面端点击这类文件产物时的打开方式?" || q2.OptionsOnly || q2.Optional || !q2.MultiSelect {
		t.Fatalf("unexpected q2: %+v", q2)
	}

	// 1. Choosing predefined options maps back to native const values and omits _other.
	res, ok := form.result(interaction.Response{
		Action:       interaction.Submit,
		Answers:      map[string]string{"q1": "(Recommended) 独立段落渲染为文件卡片"},
		MultiAnswers: map[string][]string{"q2": {"二进制产物用系统默认应用打开"}},
	})
	if !ok {
		t.Fatal("result failed for predefined options")
	}
	want1 := map[string]any{
		"action": "accept",
		"content": map[string]any{
			"q1": "card",
			"q2": []string{"ext"},
		},
	}
	if !reflect.DeepEqual(res, want1) {
		t.Fatalf("predefined result = %#v, want %#v", res, want1)
	}

	// 2. Typing custom write-in on single-select populates q1_other (without invalid q1 enum);
	// multi-select with both an option and custom text populates both q2 and q2_other.
	res2, ok := form.result(interaction.Response{
		Action:       interaction.Submit,
		Answers:      map[string]string{"q1": "自定义卡片样式"},
		MultiAnswers: map[string][]string{"q2": {"二进制产物用系统默认应用打开", "补充说明"}},
	})
	if !ok {
		t.Fatal("result failed for write-in answers")
	}
	want2 := map[string]any{
		"action": "accept",
		"content": map[string]any{
			"q1_other": "自定义卡片样式",
			"q2":       []string{"ext"},
			"q2_other": "补充说明",
		},
	}
	if !reflect.DeepEqual(res2, want2) {
		t.Fatalf("write-in result = %#v, want %#v", res2, want2)
	}

	// 3. Multi-select answered purely via write-in populates only q2_other.
	res3, ok := form.result(interaction.Response{
		Action:       interaction.Submit,
		Answers:      map[string]string{"q1": "(Recommended) 独立段落渲染为文件卡片"},
		MultiAnswers: map[string][]string{"q2": {"只用自定义回答"}},
	})
	if !ok {
		t.Fatal("result failed for multi-select write-in only")
	}
	want3 := map[string]any{
		"action": "accept",
		"content": map[string]any{
			"q1":       "card",
			"q2_other": "只用自定义回答",
		},
	}
	if !reflect.DeepEqual(res3, want3) {
		t.Fatalf("multi write-in-only result = %#v, want %#v", res3, want3)
	}
}

func TestElicitationNaturalOrdersNumberedQuestions(t *testing.T) {
	raw := `{
		"sessionId": "s1",
		"mode": "form",
		"requestedSchema": {
			"type": "object",
			"properties": {
				"q1": {"type": "string", "title": "First", "enum": ["a"]},
				"q10": {"type": "string", "title": "Tenth", "enum": ["j"]},
				"q10_other": {"type": "string", "title": "Other", "description": "Optional free-form answer to: Tenth"},
				"q1_other": {"type": "string", "title": "Other", "description": "Optional free-form answer to: First"},
				"q2": {"type": "string", "title": "Second", "enum": ["b"]},
				"q2_other": {"type": "string", "title": "Other", "description": "Optional free-form answer to: Second"}
			}
		}
	}`
	var e elicitation
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		t.Fatal(err)
	}
	form := e.questions()
	if form == nil || len(form.questions) != 3 {
		t.Fatalf("got %+v, want 3 merged questions", form)
	}
	gotIDs := []string{form.questions[0].ID, form.questions[1].ID, form.questions[2].ID}
	wantIDs := []string{"q1", "q2", "q10"}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("question order = %v, want %v", gotIDs, wantIDs)
	}
}

func TestElicitationKeepsUnpairedFieldsIntact(t *testing.T) {
	raw := `{
		"sessionId": "s1",
		"mode": "form",
		"message": "Configure validation",
		"requestedSchema": {
			"type": "object",
			"properties": {
				"target": {"type": "string", "title": "Target", "oneOf": [{"const": "local", "title": "Local"}]},
				"notes": {"type": "string", "title": "Notes", "description": "Optional reviewer notes"}
			},
			"required": ["target"]
		}
	}`
	var e elicitation
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		t.Fatal(err)
	}
	form := e.questions()
	if form == nil || len(form.questions) != 2 {
		t.Fatalf("got %+v, want 2 separate questions", form)
	}
	if !form.questions[0].OptionsOnly || form.questions[0].Optional {
		t.Fatalf("unpaired required select should remain OptionsOnly and required: %+v", form.questions[0])
	}
	if form.questions[1].OptionsOnly || !form.questions[1].Optional {
		t.Fatalf("unpaired optional text field should remain optional write-in: %+v", form.questions[1])
	}
}
