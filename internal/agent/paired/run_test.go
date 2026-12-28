package paired

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/cli"
	svcproto "miya/internal/service/protocol"
)

func TestPairedProfileOptions(t *testing.T) {
	for _, test := range []struct {
		agent, arg string
		conflict   bool
	}{
		{catalog.Codex, "-c", false},
		{catalog.Claude, "--settings", false},
		{catalog.Claude, "--mcp-config=config.json", true},
		{catalog.Claude, "--tools", true},
		{catalog.Pi, "--extension", true},
		{catalog.Pi, "-c", true},
		{catalog.Pi, "--provider", false},
	} {
		if conflictsWithIsolation(test.agent, []string{test.arg}) != test.conflict {
			t.Fatalf("unexpected profile handling: %s %s", test.agent, test.arg)
		}
	}
}

// Simulate older CLIs that accept the launch options but do not implement
// isolated dynamic tools or load the Pi extension. Neither may see the prompt.
func TestNoPromptBeforeToolIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	for _, id := range []string{catalog.Codex, catalog.Pi} {
		t.Run(id, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "received")
			binary := filepath.Join(dir, id)
			script := `#!/bin/sh
while IFS= read -r line; do
    printf '%s\n' "$line" >> "$RECEIVED"
    case "$line" in
        *'"method":"initialize"'*) echo '{"id":"quickgui:1","result":{}}' ;;
        *'"method":"thread/start"'*) echo '{"id":"quickgui:2","result":{"thread":{"id":"old"}}}' ;;
        *'"type":"get_state"'*) echo '{"type":"response","command":"get_state","id":"miya-1","success":true,"data":{}}' ;;
        *'private-input'*) exit 1 ;;
    esac
done
`
			if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			launch := Launch{Config: cli.Config{Binary: binary, Env: []string{"HOME=" + dir, "RECEIVED=" + log}}}
			err := Run(ctx, launch, svcproto.AgentTurn{Agent: id, Input: "private-input"}, nil)
			if err == nil || ctx.Err() != nil {
				t.Fatalf("expected immediate isolation error, got %v, context %v", err, ctx.Err())
			}
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			check := "thread/start"
			if id == catalog.Pi {
				check = "get_state"
			}
			if !strings.Contains(string(data), check) || strings.Contains(string(data), "private-input") {
				t.Fatalf("unexpected requests %s", data)
			}
		})
	}
}
