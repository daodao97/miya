package controller

import (
	"encoding/json"
	"testing"

	"miya/internal/agent/catalog"
	codex "miya/internal/agent/codex/native"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
)

func TestAnswerQuestionsRecordsChoicesAndMasksSecrets(t *testing.T) {
	c := &Controller{}
	c.Cwd = t.TempDir()
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{{
		ID:       7,
		ServerID: "sess-7",
		Agent:    catalog.Codex,
		TurnID:   "turn-1",
		Busy:     true,
		Messages: []model.Message{{ID: 1, Role: "user", Content: "帮我选个方案"}},
	}})
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]codex.Approval{})
	c.Revision, c.SetRevision = uiruntime.CreateSignal(0)
	c.Status, c.SetStatus = uiruntime.CreateSignal("")

	reqID := json.RawMessage(`101`)
	req := interaction.Request{
		ID:       reqID,
		Agent:    catalog.Codex,
		Category: interaction.Questions,
		Method:   "item/tool/requestUserInput",
		ThreadID: "sess-7",
		TurnID:   "turn-1",
		Questions: []interaction.Question{
			{
				ID:       "q1",
				Header:   "方案",
				Question: "选择哪种持久化方案？",
				Options:  []interaction.Option{{Label: "SQLite"}, {Label: "JSON 文件"}},
			},
			{
				ID:          "q2",
				Question:    "需要同步哪些端？",
				MultiSelect: true,
				Options:     []interaction.Option{{Label: "桌面端"}, {Label: "手机端"}},
			},
			{
				ID:       "q3",
				Question: "API Token",
				IsSecret: true,
			},
			{
				ID:       "q4",
				Question: "补充说明",
				Optional: true,
			},
		},
	}
	c.SetApprovals([]interaction.Request{req})

	reply := interaction.Response{
		Action: interaction.Submit,
		Answers: map[string]string{
			"q1": "SQLite",
			"q3": "sk-super-secret",
		},
		MultiAnswers: map[string][]string{
			"q2": {"桌面端", "手机端"},
		},
	}
	c.Answer(req, reply)

	if len(c.Approvals()) != 0 {
		t.Fatalf("approval was not removed: %+v", c.Approvals())
	}
	msgs := c.Threads()[0].Messages
	if len(msgs) != 2 {
		t.Fatalf("expected recorded answer message, got %d messages", len(msgs))
	}
	recorded := msgs[1]
	if recorded.Role != "answer" || recorded.QuestionAnswer == nil {
		t.Fatalf("unexpected recorded message: %+v", recorded)
	}
	card := recorded.QuestionAnswer
	if card.Skipped || len(card.Items) != 4 {
		t.Fatalf("unexpected question answer card: %+v", card)
	}
	if card.Items[0].Header != "方案" || len(card.Items[0].Answers) != 1 || card.Items[0].Answers[0] != "SQLite" {
		t.Fatalf("unexpected single-select item: %+v", card.Items[0])
	}
	if len(card.Items[1].Answers) != 2 || card.Items[1].Answers[0] != "桌面端" || card.Items[1].Answers[1] != "手机端" {
		t.Fatalf("unexpected multi-select item: %+v", card.Items[1])
	}
	if len(card.Items[2].Answers) != 1 || card.Items[2].Answers[0] != "••••••••" {
		t.Fatalf("secret answer was not masked: %+v", card.Items[2])
	}
	if len(card.Items[3].Answers) != 0 {
		t.Fatalf("optional unanswered item should have no answers: %+v", card.Items[3])
	}
	if svcproto.MessageFingerprint(recorded) == svcproto.MessageFingerprint(model.Message{ID: recorded.ID, Role: recorded.Role}) {
		t.Fatal("MessageFingerprint did not reflect QuestionAnswer")
	}

	// Answering the same stale request again must not duplicate the recorded card.
	c.Answer(req, reply)
	if len(c.Threads()[0].Messages) != 2 {
		t.Fatalf("stale duplicate answer appended extra message: %d", len(c.Threads()[0].Messages))
	}

	// Skipping a question records a skipped card.
	skipReq := interaction.Request{
		ID:       json.RawMessage(`102`),
		Agent:    catalog.Codex,
		Category: interaction.Questions,
		Method:   "item/tool/requestUserInput",
		ThreadID: "sess-7",
		TurnID:   "turn-1",
		Questions: []interaction.Question{
			{ID: "q1", Question: "是否立即执行？", Options: []interaction.Option{{Label: "是"}, {Label: "否"}}},
		},
	}
	c.SetApprovals([]interaction.Request{skipReq})
	c.Answer(skipReq, interaction.Response{Action: interaction.Skip})
	if len(c.Threads()[0].Messages) != 3 {
		t.Fatalf("expected skipped answer card, got %d messages", len(c.Threads()[0].Messages))
	}
	if !c.Threads()[0].Messages[2].QuestionAnswer.Skipped {
		t.Fatalf("expected Skipped=true, got %+v", c.Threads()[0].Messages[2].QuestionAnswer)
	}
}
