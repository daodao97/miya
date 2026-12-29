package manager_test

import (
	"testing"

	"miya/internal/chat/model"
	"miya/internal/memory"
	"miya/internal/memory/manager"
)

type stubHost struct {
	manager.Host
}

func (stubHost) ThreadRef(t model.Thread) model.ThreadRef {
	return model.ThreadRef{Source: "0123456789abcdef0123456789abcdef", Backend: model.AgentCodex, SessionID: t.ServerID}
}

func (stubHost) UpdateThread(int, func(*model.Thread)) {}

func TestEvidenceStripsInjectedMemoryContext(t *testing.T) {
	mg := &manager.Manager{Host: stubHost{}, Store: memory.New(t.TempDir())}
	injected := memory.AppendTurnNote("Please run tests.", "Always prefer tabs over spaces.")
	thread := model.Thread{
		ID:       1,
		ServerID: "sess-1",
		Messages: []model.Message{
			{ID: 10, Role: "user", ItemID: "msg-1", Content: injected, SentAtMs: 1000},
			{ID: 11, Role: "tool", Kind: "mcpToolCall", Status: "inProgress"},
		},
	}
	// Quoting host-injected turn-note text must fail evidence verification.
	if _, err := mg.Source(thread, thread.Messages[1], manager.Evidence{Quote: "Always prefer tabs over spaces."}); err == nil {
		t.Fatal("evidence accepted host-injected turn-note text")
	}
	// Quoting the user's own text succeeds.
	if src, err := mg.Source(thread, thread.Messages[1], manager.Evidence{Quote: "Please run tests."}); err != nil || src.Quote != "Please run tests." {
		t.Fatalf("valid user quote rejected: %+v %v", src, err)
	}
}
