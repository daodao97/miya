package controller

import (
	"strings"
	"testing"

	"miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/chat/model"
)

func TestSwitchThreadProfileSavesSessionAndHandsOffUnseenContext(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_SERVICE", "0")

	c := NewLocalWindowController()
	t.Cleanup(c.Cancel)

	if _, err := c.SaveProfile(profile.Edit{
		ID:       "claude-work",
		Agent:    catalog.Claude,
		Name:     "Claude Work",
		AuthMode: profile.AuthNative,
	}); err != nil {
		t.Fatalf("SaveProfile(claude-work): %v", err)
	}

	// Start a thread on claude-default with 2 messages.
	tid := c.NextID()
	c.SetThreads([]model.Thread{{
		ID:        tid,
		Agent:     catalog.Claude,
		ProfileID: profile.LegacyID(catalog.Claude),
		ServerID:  "claude-sess-1",
		Resumed:   true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "First question"},
			{ID: 2, Role: "assistant", Content: "First answer"},
		},
	}})

	// 1. Switch to claude-work (same agent, different profile).
	note, switched := c.switchThreadProfile(tid, catalog.Claude, "claude-work", -1)
	if !switched {
		t.Fatal("expected switched=true when moving from claude-default to claude-work")
	}
	if !strings.Contains(note, "<conversation-history>") || !strings.Contains(note, "First question") || !strings.Contains(note, "First answer") {
		t.Fatalf("expected unseen history in handoff note, got:\n%s", note)
	}
	th := c.ThreadWithID(tid)
	if th.ProfileID != "claude-work" || th.Agent != catalog.Claude {
		t.Fatalf("expected thread switched to claude/claude-work, got %s/%s", th.Agent, th.ProfileID)
	}
	if th.ServerID != "" || th.Resumed {
		t.Fatalf("expected fresh session for claude-work, got ServerID=%q Resumed=%v", th.ServerID, th.Resumed)
	}
	savedDefault := th.ProfileSessions[profile.LegacyID(catalog.Claude)]
	if savedDefault.ServerID != "claude-sess-1" || savedDefault.SeenCount != 2 {
		t.Fatalf("expected saved claude-default session (claude-sess-1, seen=2), got %+v", savedDefault)
	}

	// Simulate claude-work getting a native session and adding 2 more messages.
	c.Update(tid, func(th *model.Thread) {
		th.ServerID = "claude-work-sess-2"
		th.Resumed = true
		th.Messages = append(th.Messages,
			model.Message{ID: 3, Role: "user", Content: "Second question"},
			model.Message{ID: 4, Role: "assistant", Content: "Second answer"},
		)
	})

	// 2. Switch to Codex (different agent).
	note2, switched2 := c.switchThreadProfile(tid, catalog.Codex, profile.LegacyID(catalog.Codex), -1)
	if !switched2 {
		t.Fatal("expected switched=true when moving to codex")
	}
	if !strings.Contains(note2, "First question") || !strings.Contains(note2, "Second answer") {
		t.Fatalf("expected full unseen history for codex, got:\n%s", note2)
	}

	// 3. Switch back to claude-default: should restore claude-sess-1 and only hand off messages 3 & 4!
	note3, switched3 := c.switchThreadProfile(tid, catalog.Claude, profile.LegacyID(catalog.Claude), -1)
	if !switched3 {
		t.Fatal("expected switched=true when returning to claude-default")
	}
	th = c.ThreadWithID(tid)
	if th.ServerID != "claude-sess-1" || !th.Resumed {
		t.Fatalf("expected restored claude-sess-1, got ServerID=%q Resumed=%v", th.ServerID, th.Resumed)
	}
	if strings.Contains(note3, "First question") {
		t.Fatalf("did not expect already-seen message in handoff note:\n%s", note3)
	}
	if !strings.Contains(note3, "Second question") || !strings.Contains(note3, "Second answer") {
		t.Fatalf("expected unseen messages 3 & 4 in handoff note:\n%s", note3)
	}
}
