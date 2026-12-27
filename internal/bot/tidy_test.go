package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTidyMemoryDeduplicatesAndRedactsSecrets(t *testing.T) {
	raw := `# Memory

- [2026-12-01] Prefer concise Chinese summaries.
- [2026-12-05] API_KEY=sk-proj-1234567890abcdefghijklmnop
- [2026-12-06] xoxb-` + strings.Repeat("test", 5) + `
- [2026-12-07] Prefer concise Chinese summaries.


- [2026-12-07] Always run go vet before shipping.
`
	cleaned, res := TidyMemoryMarkdown(raw)
	if !res.Changed {
		t.Fatal("expected Changed=true")
	}
	if res.RemovedDuplicate != 1 {
		t.Fatalf("RemovedDuplicate = %d, want 1", res.RemovedDuplicate)
	}
	if res.RedactedSecrets != 2 {
		t.Fatalf("RedactedSecrets = %d, want 2", res.RedactedSecrets)
	}
	if strings.Contains(cleaned, "2026-12-01") || !strings.Contains(cleaned, "2026-12-07] Prefer concise Chinese summaries.") {
		t.Fatalf("expected newest duplicate kept, got:\n%s", cleaned)
	}
	if strings.Contains(cleaned, "sk-proj-") || strings.Contains(cleaned, "xoxb-") {
		t.Fatalf("secret leaked into cleaned memory:\n%s", cleaned)
	}

	// Store.TidyMemory saves an Undo snapshot and restores cleanly.
	root := filepath.Join(t.TempDir(), "bots")
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	v, err := store.Create(CreateInput{Name: "Scout"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveFiles(FilesUpdate{ID: v.ID, Memory: &raw}); err != nil {
		t.Fatal(err)
	}
	detail, tidyRes, err := store.TidyMemory(v.ID)
	if err != nil || !tidyRes.Changed || !detail.Bot.CanUndoMem {
		t.Fatalf("TidyMemory = %+v, %+v, %v", detail.Bot, tidyRes, err)
	}
	if strings.Contains(detail.Memory, "sk-proj-") {
		t.Fatalf("secret still present after Store.TidyMemory:\n%s", detail.Memory)
	}
	undone, err := store.UndoMemory(v.ID)
	if err != nil || !strings.Contains(undone.Memory, "2026-12-01") {
		t.Fatalf("UndoMemory did not restore pre-tidy memory: %v\n%s", err, undone.Memory)
	}
}

func TestSecretStoreIsolation(t *testing.T) {
	root := filepath.Join(t.TempDir(), "bots")
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	v, err := store.Create(CreateInput{Name: "Scout"})
	if err != nil {
		t.Fatal(err)
	}
	ch, _, err := store.SaveChannel(v.ID, ChannelConfig{
		Kind:         ChannelKindTelegram,
		Label:        "@scout_bot",
		Enabled:      true,
		AllowedUsers: []string{"42", "42", "  "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.AllowedUsers) != 1 || ch.AllowedUsers[0] != "42" {
		t.Fatalf("AllowedUsers not normalized: %+v", ch.AllowedUsers)
	}
	sec := NewSecretStore(root)
	if err := sec.Put(v.ID, ch.ID, ChannelSecrets{BotToken: "super-secret-tg-token"}); err != nil {
		t.Fatal(err)
	}
	// bots.json must NEVER contain the secret token.
	botsJSON, err := os.ReadFile(filepath.Join(root, "bots.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(botsJSON), "super-secret-tg-token") {
		t.Fatal("channel secret leaked into bots.json")
	}
	reloaded := NewSecretStore(root)
	got, ok := reloaded.Get(v.ID, ch.ID)
	if !ok || got.BotToken != "super-secret-tg-token" {
		t.Fatalf("reloaded secret = %+v, %v", got, ok)
	}
}
