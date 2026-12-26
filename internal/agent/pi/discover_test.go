package pi

import (
	"os"
	"path/filepath"
	"testing"

	pinative "miya/internal/agent/pi/native"
	"miya/internal/chat/model"
)

func TestListSessionsDiscoversNativeAndRecordSessions(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	agentDir := t.TempDir()
	projA := filepath.Join(t.TempDir(), "proj-a")
	projB := filepath.Join(t.TempDir(), "proj-b")
	if err := os.MkdirAll(projA, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projB, 0o700); err != nil {
		t.Fatal(err)
	}

	writeNative := func(project, name, content string) string {
		t.Helper()
		dir := filepath.Join(agentDir, "sessions", encodeProjectDir(project))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Native-only session in projA (created outside Miya).
	writeNative(projA, "2026-12-12T01-00-00-000Z_native-a.jsonl",
		`{"type":"session","version":3,"id":"native-a","timestamp":"2026-12-12T01:00:00.000Z","cwd":"`+projA+`"}`+"\n"+
			`{"type":"message","id":"u1","parentId":null,"message":{"role":"user","content":[{"type":"text","text":"Fix login flow"}],"timestamp":2000}}`+"\n")

	// Empty native session without messages should be skipped.
	writeNative(projA, "2026-12-12T01-05-00-000Z_empty-a.jsonl",
		`{"type":"session","version":3,"id":"empty-a","timestamp":"2026-12-12T01:05:00.000Z","cwd":"`+projA+`"}`+"\n")

	// Native session in projB enriched with Miya record metadata.
	pathB := writeNative(projB, "2026-12-12T02-00-00-000Z_miya-b.jsonl",
		`{"type":"session","version":3,"id":"miya-b","timestamp":"2026-12-12T02:00:00.000Z","cwd":"`+projB+`"}`+"\n"+
			`{"type":"message","id":"u1","parentId":null,"message":{"role":"user","content":[{"type":"text","text":"raw prompt"}],"timestamp":3000}}`+"\n")
	pinative.SaveRecordFor("pi-default", model.Thread{
		ServerID:       "miya-b",
		Agent:          "pi",
		ProfileID:      "pi-default",
		Title:          "Custom Miya Title",
		LaunchModel:    "deepseek-v4-pro",
		LastActivityAt: 4000,
	}, pathB)

	// Record-only session whose native jsonl is gone, matched via encoded dir.
	missingFile := filepath.Join(agentDir, "sessions", encodeProjectDir(projA), "2026-12-12T03-00-00-000Z_rec-only.jsonl")
	pinative.SaveRecordFor("pi-default", model.Thread{
		ServerID:       "rec-only",
		Agent:          "pi",
		ProfileID:      "pi-default",
		Title:          "Saved Record Only",
		LastActivityAt: 5000,
		HistoryLoaded:  true,
		Messages:       []model.Message{{Role: "user", Content: "kept"}},

		Automation:          "daily",
		AutomationUserReply: true,
	}, missingFile)

	// Hidden session must not appear.
	writeNative(projA, "2026-12-12T04-00-00-000Z_hidden-a.jsonl",
		`{"type":"session","version":3,"id":"hidden-a","timestamp":"2026-12-12T04:00:00.000Z","cwd":"`+projA+`"}`+"\n"+
			`{"type":"message","id":"u1","parentId":null,"message":{"role":"user","content":[{"type":"text","text":"hidden"}],"timestamp":6000}}`+"\n")
	pinative.HideSessionFor("pi-default", "hidden-a")

	got := ListSessions("pi-default", agentDir, []string{projA, projB})
	if len(got) != 3 {
		t.Fatalf("ListSessions = %d (%+v), want 3", len(got), got)
	}
	byID := map[string]Session{}
	for _, s := range got {
		byID[s.ID] = s
	}
	if s, ok := byID["native-a"]; !ok || s.Cwd != projA || s.Title != "Fix login flow" {
		t.Fatalf("native-a = %+v", s)
	}
	if s, ok := byID["miya-b"]; !ok || s.Cwd != projB || s.Title != "Custom Miya Title" || s.LaunchModel != "deepseek-v4-pro" {
		t.Fatalf("miya-b = %+v", s)
	}
	if s, ok := byID["rec-only"]; !ok || s.Cwd != projA || s.Title != "Saved Record Only" {
		t.Fatalf("rec-only = %+v", s)
	}
	if s := byID["rec-only"]; s.Automation != "daily" || !s.AutomationUserReply {
		t.Fatalf("lost automation follow-up in a rediscovered session: %+v", s)
	}

	// HistoryIn falls back to native session file when no Miya record exists.
	msgs, err := HistoryIn("pi-default", agentDir, projA, "native-a")
	if err != nil || len(msgs) != 1 || msgs[0].Content != "Fix login flow" {
		t.Fatalf("HistoryIn(native-a) = %+v, %v", msgs, err)
	}

	// Non-legacy profile without configDir must never read legacy native sessions.
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	if _, err := HistoryIn("pi-work", "", projA, "native-a"); err == nil {
		t.Fatal("non-legacy profile read legacy native pi session")
	}
	if got := ListSessions("pi-work", "", []string{projA}); len(got) != 0 {
		t.Fatalf("non-legacy profile listed legacy sessions: %+v", got)
	}
}
