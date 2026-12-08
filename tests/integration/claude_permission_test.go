//go:build !windows

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	claude "miya/internal/agent/claude/native"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/controller"
	"miya/internal/uiruntime"
)

func TestClaudePermissionModes(t *testing.T) {
	for policy, want := range map[string]string{
		"on-request":     "manual",
		"on-failure":     "auto",
		"never":          "bypassPermissions",
		"":               "manual",
		agentpolicy.Read: "manual",
		agentpolicy.Edit: "acceptEdits",
	} {
		if got := claude.PermissionMode(policy); got != want {
			t.Errorf("%q → %q, want %q", policy, got, want)
		}
	}
	if got := claude.PermissionMode(agentpolicy.Read); got == "plan" {
		t.Fatalf("read policy must never map to Claude plan mode (breaks read-only git log): got %q", got)
	}
}

// The picker shows for Claude Code, and its choice reaches the CLI.
func TestClaudeRunUsesThePermissionPicker(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	dir := t.TempDir()
	out := filepath.Join(dir, "argv")
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$MIYA_OUT.tmp\" && mv \"$MIYA_OUT.tmp\" \"$MIYA_OUT\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c.ClaudeBinary, c.ClaudeEnv = bin, []string{"MIYA_OUT=" + out}
	c.SetAgent("claude-code")
	tt.Frame()
	if err := tt.Click("Ask when needed"); err != nil {
		t.Fatalf("no permission picker for Claude Code in %q: %v", tt.Texts(), err)
	}
	if !tt.HasText("Claude Code permissions") {
		t.Fatalf("picker title %q", tt.Texts())
	}
	if err := tt.Click("Full access"); err != nil {
		t.Fatal(err)
	}
	// Keep the run's later updates queued: this test reads only what
	// sendClaude does on its own goroutine and what the CLI received.
	uiruntime.InlineDispatch.Store(false)
	t.Cleanup(func() { uiruntime.WindowMu.Lock(); uiruntime.Pending = nil; uiruntime.WindowMu.Unlock() })
	c.RememberDraft("hello")
	c.Send()
	if cur := c.Current(); cur.Agent != "claude-code" || cur.PermissionPolicy != "never" {
		t.Fatalf("conversation %+v", cur)
	}
	var args []string
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if data, err := os.ReadFile(out); err == nil {
			args = strings.Split(strings.TrimSpace(string(data)), "\n")
			break
		}
	}
	for i, a := range args {
		if a == "--permission-mode" && i+1 < len(args) {
			if args[i+1] != "bypassPermissions" {
				t.Fatalf("permission mode %q", args[i+1])
			}
			return
		}
	}
	t.Fatalf("no --permission-mode in %q", args)
}
