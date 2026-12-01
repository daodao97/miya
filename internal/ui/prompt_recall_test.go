package desktopui

import (
	"slices"
	"testing"

	"miya/internal/chat/model"
)

func TestPromptRecallSteps(t *testing.T) {
	prompts := []string{"newest", "older", "oldest"}
	var r promptRecall
	draft := ""
	step := func(delta int) (string, bool) {
		text, ok := r.step(7, draft, prompts, delta)
		if ok {
			draft = text
		}
		return text, ok
	}
	for _, want := range []string{"newest", "older", "oldest", "oldest"} {
		if got, ok := step(1); !ok || got != want {
			t.Fatalf("up = %q, %v; want %q", got, ok, want)
		}
	}
	for _, want := range []string{"older", "newest", ""} {
		if got, ok := step(-1); !ok || got != want {
			t.Fatalf("down = %q, %v; want %q", got, ok, want)
		}
	}
	if r.active {
		t.Fatal("recall stays active past the newest prompt")
	}
	if _, ok := step(-1); ok {
		t.Fatal("down in an empty composer recalls")
	}
}

func TestPromptRecallLeavesDrafts(t *testing.T) {
	var r promptRecall
	if _, ok := r.step(1, "typing", []string{"a"}, 1); ok {
		t.Fatal("a draft took the arrow")
	}
	text, _ := r.step(1, "", []string{"a", "b"}, 1)
	// An edit makes it a draft: the arrows move the caret again.
	if _, ok := r.step(1, text+"!", []string{"a", "b"}, 1); ok {
		t.Fatal("an edited prompt took the arrow")
	}
	// Another conversation's composer does not show this recall.
	if r.showing(2, text) {
		t.Fatal("recall shows in another conversation")
	}
}

func TestSentPrompts(t *testing.T) {
	thread := model.Thread{Messages: []model.Message{
		{Role: "user", Content: "first"},
		{Role: "assistant", Content: "answer"},
		{Role: "user", Content: "again"},
		{Role: "user", Content: "again"},
		{Role: "user", Content: "from automation", MemoryControl: true},
		{Role: "user", Content: "handoff", HandoffTitle: "Review"},
		{Role: "user", Content: "  "},
	}}
	got := sentPrompts(thread, func(m model.Message) string { return m.Content })
	if want := []string{"again", "first"}; !slices.Equal(got, want) {
		t.Fatalf("sentPrompts = %q, want %q", got, want)
	}
}
