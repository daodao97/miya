package delegation

import (
	"strings"
	"testing"
)

func TestWriteScopeSingleWriterGuard(t *testing.T) {
	m, _ := harness(t, 4)
	from := ref("parent")
	ws := "/tmp/miya"

	first, err := m.Create(StartInput{
		From:       from,
		RequestID:  "req-w1",
		Agent:      "codex",
		Workspace:  ws,
		Prompt:     "Edit sidebar",
		Effective:  Config{Policy: "edit"},
		WritePaths: []string{"internal/ui/view_sidebar.go"},
		Notify:     true,
	})
	if err != nil {
		t.Fatalf("first writer failed: %v", err)
	}

	// Overlapping exact file or parent dir in the same workspace is rejected.
	if _, err := m.Create(StartInput{
		From:       from,
		RequestID:  "req-w2",
		Agent:      "codex",
		Workspace:  ws,
		Prompt:     "Edit ui package",
		Effective:  Config{Policy: "edit"},
		WritePaths: []string{"internal/ui"},
		Notify:     true,
	}); err == nil || !strings.Contains(err.Error(), "WRITE_SCOPE_CONFLICT") {
		t.Fatalf("expected WRITE_SCOPE_CONFLICT for parent dir, got %v", err)
	}

	// Disjoint file in the same workspace succeeds concurrently.
	second, err := m.Create(StartInput{
		From:       from,
		RequestID:  "req-w3",
		Agent:      "codex",
		Workspace:  ws,
		Prompt:     "Edit mobile",
		Effective:  Config{Policy: "edit"},
		WritePaths: []string{"internal/mobile/mobile.go"},
		Notify:     true,
	})
	if err != nil {
		t.Fatalf("disjoint writer failed: %v", err)
	}

	// Same path in a different project workspace succeeds concurrently.
	if _, err := m.Create(StartInput{
		From:       from,
		RequestID:  "req-w4",
		Agent:      "codex",
		Workspace:  "/tmp/subapi",
		Prompt:     "Edit other project",
		Effective:  Config{Policy: "edit"},
		WritePaths: []string{"internal/ui/view_sidebar.go"},
		Notify:     true,
	}); err != nil {
		t.Fatalf("writer in other workspace failed: %v", err)
	}

	// Once the first writer completes, its scope can be claimed by a new task.
	if err := m.Observe(Event{TaskID: first.ID, State: Completed, Result: Result{Availability: ResultAvailable, Text: "done"}}); err != nil {
		t.Fatalf("complete first writer: %v", err)
	}
	if _, err := m.Create(StartInput{
		From:       from,
		RequestID:  "req-w5",
		Agent:      "codex",
		Workspace:  ws,
		Prompt:     "Follow-up sidebar edit",
		Effective:  Config{Policy: "edit"},
		WritePaths: []string{"internal/ui/view_sidebar.go"},
		Notify:     true,
	}); err != nil {
		t.Fatalf("new writer after completion failed: %v", err)
	}

	// Path traversal or absolute paths are rejected.
	for _, bad := range []string{"../escape.go", "/etc/passwd"} {
		if _, err := m.Create(StartInput{
			From:       from,
			RequestID:  "req-bad-" + bad,
			Agent:      "codex",
			Workspace:  ws,
			Prompt:     "Bad scope",
			Effective:  Config{Policy: "edit"},
			WritePaths: []string{bad},
		}); err == nil || !strings.Contains(err.Error(), "INVALID_ARGUMENT") {
			t.Fatalf("bad write path %q error = %v, want INVALID_ARGUMENT", bad, err)
		}
	}
	_ = second
}
