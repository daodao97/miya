package controller

import (
	"strings"
	"testing"

	agentmeta "miya/internal/agent/catalog"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/chat/model"
	"miya/internal/uiruntime"
)

func TestForkThreadSlicesMessagesAndPreservesOriginal(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	repo := initControllerTestRepo(t)
	c := newBareTestController(t, repo)
	c.Active, c.SetActive = uiruntime.CreateSignal(1)

	src := model.Thread{
		ID:               1,
		Agent:            agentmeta.Claude,
		ServerID:         "src-session",
		Title:            "API Design",
		PermissionPolicy: "on-request",
		HistoryLoaded:    true,
		Loaded:           true,
		Messages: []model.Message{
			{ID: 10, Role: "user", Content: "Design step 1"},
			{ID: 11, Role: "assistant", Content: "Answer 1"},
			{ID: 12, Role: "user", Content: "Design step 2"},
			{ID: 13, Role: "assistant", Content: "Answer 2"},
		},
	}
	c.SetThreads([]model.Thread{src})
	c.ProjectCache[repo] = []model.Thread{src}

	// Fork at message 10 (keeps turn 1 only: messages 10 and 11).
	forkID, err := c.ForkThread(1, 10)
	if err != nil {
		t.Fatalf("ForkThread: %v", err)
	}
	if forkID == 0 || forkID == 1 {
		t.Fatalf("unexpected forkID = %d", forkID)
	}
	fork := c.ThreadWithID(forkID)
	if len(fork.Messages) != 2 || fork.Messages[0].Content != "Design step 1" || fork.Messages[1].Content != "Answer 1" {
		t.Fatalf("unexpected forked messages: %+v", fork.Messages)
	}
	if !strings.Contains(fork.Title, "API Design") {
		t.Fatalf("unexpected fork title: %q", fork.Title)
	}
	// Original thread must remain untouched with all 4 messages.
	orig := c.ThreadWithID(1)
	if len(orig.Messages) != 4 {
		t.Fatalf("original thread messages mutated: got %d, want 4", len(orig.Messages))
	}
}

func TestParseAsideCommandAndBuildContextNote(t *testing.T) {
	q, ok := parseAsideCommand("/btw what does this regex do?")
	if !ok || q != "what does this regex do?" {
		t.Fatalf("parseAsideCommand(/btw) = (%q, %v)", q, ok)
	}
	q2, ok2 := parseAsideCommand("/aside explain locking")
	if !ok2 || q2 != "explain locking" {
		t.Fatalf("parseAsideCommand(/aside) = (%q, %v)", q2, ok2)
	}
	if _, ok := parseAsideCommand("hello /btw"); ok {
		t.Fatal("should not match mid-sentence /btw")
	}

	note := buildAsideContextNote(model.Thread{
		Title: "Refactor DB",
		Messages: []model.Message{
			{Role: "user", Content: "Migrate table users"},
			{Role: "assistant", Content: "Created migration 001.sql"},
		},
	})
	if !strings.Contains(note, "Refactor DB") || !strings.Contains(note, "001.sql") {
		t.Fatalf("aside context note missing expected content:\n%s", note)
	}
}

func TestAskAsideCreatesReadOnlyThreadEvenWhileMainBusy(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	repo := initControllerTestRepo(t)
	c := newBareTestController(t, repo)
	c.Active, c.SetActive = uiruntime.CreateSignal(1)

	src := model.Thread{
		ID:            1,
		Agent:         agentmeta.Claude,
		ServerID:      "busy-main",
		Title:         "Long Refactor",
		Busy:          true,
		HistoryLoaded: true,
		Loaded:        true,
		Messages: []model.Message{
			{ID: 10, Role: "user", Content: "Rewrite parser"},
			{ID: 11, Role: "assistant", Content: "Working on parser..."},
		},
	}
	c.SetThreads([]model.Thread{src})
	c.ProjectCache[repo] = []model.Thread{src}

	// AskAside starts a new read-only thread even when main is Busy (backend not
	// ready in bare test controller, so we inspect the created thread directly).
	asideID, _ := c.AskAside(1, "Why does the parser use backtracking?")
	if asideID == 0 || asideID == 1 {
		t.Fatalf("expected new aside thread ID, got %d", asideID)
	}
	aside := c.ThreadWithID(asideID)
	if aside.PermissionPolicy != agentpolicy.Read {
		t.Fatalf("aside permission policy = %q, want %q", aside.PermissionPolicy, agentpolicy.Read)
	}
	if !aside.MemoryDisabled {
		t.Fatal("aside thread should have MemoryDisabled=true")
	}
	// Main thread must remain busy and completely unmodified.
	main := c.ThreadWithID(1)
	if !main.Busy || len(main.Messages) != 2 {
		t.Fatalf("main thread altered by aside: busy=%v msgs=%d", main.Busy, len(main.Messages))
	}
}
