package transcript

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDiscoverProjectsOrdersRecentAndSkipsMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	oldOverride := ConfigOverride
	ConfigOverride = ""
	t.Cleanup(func() { ConfigOverride = oldOverride })

	projA := filepath.Join(dir, "workspace-a")
	projB := filepath.Join(dir, "workspace-b")
	missing := filepath.Join(dir, "deleted-workspace")
	for _, p := range []string{projA, projB} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	writeSession := func(folder, cwd string, mod time.Time) {
		p := filepath.Join(dir, "projects", folder)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(p, "sess.jsonl")
		if err := os.WriteFile(file, []byte(`{"type":"user","cwd":"`+filepath.ToSlash(cwd)+`"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(file, mod, mod)
		_ = os.Chtimes(p, mod, mod)
	}

	now := time.Now()
	writeSession("a", projA, now.Add(-2*time.Hour))
	writeSession("b", projB, now.Add(-10*time.Minute))
	writeSession("missing", missing, now.Add(-1*time.Minute))

	got := DiscoverProjects(5)
	if len(got) != 2 {
		t.Fatalf("got %v, want 2 existing projects", got)
	}
	if got[0] != projB || got[1] != projA {
		t.Fatalf("order = %v, want [%s %s]", got, projB, projA)
	}
}
