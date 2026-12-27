package transcript

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListInAndFindInIsolateConfigDirs(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	cwd := filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}

	projA := ProjectDirIn(dirA, cwd)
	projB := ProjectDirIn(dirB, cwd)
	if err := os.MkdirAll(projA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projB, 0o755); err != nil {
		t.Fatal(err)
	}

	lineA := `{"type":"user","uuid":"u1","sessionId":"s-a","cwd":` + `"` + cwd + `"` + `,"timestamp":"2026-12-09T00:00:00Z","message":{"role":"user","content":"hello from A"}}` + "\n"
	lineB := `{"type":"user","uuid":"u2","sessionId":"s-b","cwd":` + `"` + cwd + `"` + `,"timestamp":"2026-12-09T00:01:00Z","message":{"role":"user","content":"hello from B"}}` + "\n"

	if err := os.WriteFile(filepath.Join(projA, "s-a.jsonl"), []byte(lineA), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projB, "s-b.jsonl"), []byte(lineB), 0o600); err != nil {
		t.Fatal(err)
	}

	listA := ListIn(dirA, cwd)
	if len(listA) != 1 || listA[0].ID != "s-a" {
		t.Fatalf("ListIn(dirA) = %+v, want only s-a", listA)
	}
	listB := ListIn(dirB, cwd)
	if len(listB) != 1 || listB[0].ID != "s-b" {
		t.Fatalf("ListIn(dirB) = %+v, want only s-b", listB)
	}
	if got := FindIn(dirA, cwd, "s-b"); got != "" {
		t.Fatalf("FindIn(dirA, s-b) = %q, want empty", got)
	}
	if got := FindIn(dirB, cwd, "s-b"); got == "" {
		t.Fatal("FindIn(dirB, s-b) expected non-empty path")
	}
}

func TestSupersededInIsolatesProfilesAndDoesNotPolluteConfigDir(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	dirA := t.TempDir()
	dirB := t.TempDir()

	MarkSuperseded("legacy-only")
	MarkSupersededIn(dirA, "shared-id")

	supA := LoadSupersededIn(dirA)
	supB := LoadSupersededIn(dirB)
	supLegacy := LoadSuperseded()

	if !supA["shared-id"] || supA["legacy-only"] {
		t.Fatalf("dirA superseded leaked legacy state: %+v", supA)
	}
	if supB["shared-id"] || supB["legacy-only"] {
		t.Fatalf("dirB superseded leaked other profile or legacy state: %+v", supB)
	}
	if !supLegacy["legacy-only"] || supLegacy["shared-id"] {
		t.Fatalf("legacy superseded leaked isolated profile state: %+v", supLegacy)
	}
	if _, err := os.Stat(filepath.Join(dirA, "quickgui-claude")); !os.IsNotExist(err) {
		t.Fatalf("MarkSupersededIn polluted user configDir %q", dirA)
	}
}
