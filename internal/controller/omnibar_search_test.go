package controller

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	catalog "miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	pinative "miya/internal/agent/pi/native"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/memory"
	projectmodel "miya/internal/project/model"
	"miya/internal/uiruntime"
)

func TestOmnibarSearchFindsUnloadedDiskHistoriesAndMemories(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	codexHome := filepath.Join(home, ".codex")
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("ANTIGRAVITY_GEMINI_DIR", filepath.Join(home, ".gemini"))

	cwd := filepath.Join(home, "proj-alpha")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Seed an unloaded Claude local history JSON file.
	claudePath := claude.HistoryPathFor("", "claude-sess-1")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o755); err != nil {
		t.Fatal(err)
	}
	claudeThread := model.Thread{
		ServerID: "claude-sess-1",
		Agent:    catalog.Claude,
		Messages: []model.Message{
			{Role: "user", Content: "Investigate quantum_flux_capacitor retry backoff bug"},
			{Role: "assistant", Content: "Root cause was jitter overflow in exponential backoff."},
		},
	}
	rawClaude, _ := json.Marshal(claudeThread)
	if err := os.WriteFile(claudePath, rawClaude, 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Seed an unloaded Pi record JSON file.
	piPath := pinative.HistoryPathFor("", "pi-sess-1")
	if err := os.MkdirAll(filepath.Dir(piPath), 0o755); err != nil {
		t.Fatal(err)
	}
	piRec := pinative.Record{
		Thread: model.Thread{
			ServerID: "pi-sess-1",
			Agent:    catalog.Pi,
			Messages: []model.Message{
				{Role: "assistant", Content: "Patched quantum_flux_capacitor pi adapter timeout."},
			},
		},
	}
	rawPi, _ := json.Marshal(piRec)
	if err := os.WriteFile(piPath, rawPi, 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Seed an unloaded Codex JSONL session file.
	codexSessDir := filepath.Join(codexHome, "sessions", "2026", "01", "02")
	if err := os.MkdirAll(codexSessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	codexSID := "11111111-2222-3333-4444-555555555555"
	codexLine := `{"type":"response_item","payload":{"role":"assistant","content":[{"text":"Verified quantum_flux_capacitor codex migration."}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(codexSessDir, "rollout-2026-01-02T10-00-00-"+codexSID+".jsonl"), []byte(codexLine), 0o600); err != nil {
		t.Fatal(err)
	}

	// 4. Seed Shared Memory (user + project).
	now := time.Now()
	memStore := memory.New(filepath.Join(home, "memory"))
	if _, err := memStore.Save(memory.UserScope(), memory.Mutation{
		Kind:       "preference",
		Content:    "Always benchmark quantum_flux_capacitor changes under load",
		Sources:    []memory.Source{{EvidenceKind: "manual", ObservedAt: now}},
		ObservedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	projScope, err := memory.ProjectScope(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := memStore.Save(projScope, memory.Mutation{
		Kind:       "fact",
		Content:    "quantum_flux_capacitor lives in internal/flux/engine.go",
		Sources:    []memory.Source{{EvidenceKind: "manual", ObservedAt: now}},
		ObservedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	cc := &Controller{WindowState: appmodel.WindowState{Cwd: cwd}}
	cc.Projects, cc.SetProjects = uiruntime.CreateSignal([]projectmodel.Project{{Name: "proj-alpha", Path: cwd}})
	cc.Threads, cc.SetThreads = uiruntime.CreateSignal([]model.Thread{
		{ID: 101, Agent: catalog.Claude, ServerID: "claude-sess-1", Title: "Retry bug", Project: cwd, LastActivityAt: 300},
		{ID: 102, Agent: catalog.Pi, ServerID: "pi-sess-1", Title: "Adapter fix", Project: cwd, LastActivityAt: 200},
		{ID: 103, Agent: catalog.Codex, ServerID: codexSID, Title: "Migration", Project: cwd, LastActivityAt: 100},
	})
	cc.Active, cc.SetActive = uiruntime.CreateSignal(0)
	cc.Memories().Store = memStore

	snap := cc.captureOmnibarSnapshot(appmodel.OmnibarSearchRequest{Query: "quantum_flux_capacitor"})
	res := executeOmnibarSearch(context.Background(), snap)

	if len(res.Threads) != 3 {
		t.Fatalf("expected 3 disk-backed thread hits (Claude/Pi/Codex), got %d: %+v", len(res.Threads), res.Threads)
	}
	for _, hit := range res.Threads {
		if !strings.Contains(strings.ToLower(hit.Snippet), "quantum_flux_capacitor") {
			t.Fatalf("thread hit %d missing matched snippet: %+v", hit.ThreadID, hit)
		}
	}
	if len(res.Memories) != 2 {
		t.Fatalf("expected 2 memory hits (user + project), got %d: %+v", len(res.Memories), res.Memories)
	}
}
