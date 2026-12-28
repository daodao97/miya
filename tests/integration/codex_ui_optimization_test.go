//go:build !windows

package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"miya/internal/agent/catalog"
	codexagent "miya/internal/agent/codex"
	"miya/internal/chat/model"
	"miya/internal/openui"
)

func TestCodexConnectRegistersSkillRootAndDisablesIncompatiblePlugins(t *testing.T) {
	home := t.TempDir()
	miyaDir := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MIYA_ISOLATED_DIR", miyaDir)

	logPath := filepath.Join(t.TempDir(), "codex-rpc.jsonl")
	bin := filepath.Join(t.TempDir(), "codex")
	script := `#!/bin/sh
turn=0
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
  case "$line" in
    *'"method":"initialized"'*) continue ;;
    *'"method":"skills/extraRoots/set"'*)
      printf '%s\n' "$line" >> "` + logPath + `"
      printf '{"id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"model/list"'*)
      printf '{"id":%s,"result":{"data":[{"id":"gpt-6","model":"gpt-6","displayName":"GPT-6","isDefault":true}]}}\n' "$id"
      ;;
    *'"method":"thread/list"'*)
      printf '{"id":%s,"result":{"data":[]}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '%s\n' "$line" >> "` + logPath + `"
      printf '{"id":%s,"result":{"thread":{"id":"t-plug"},"sandbox":{"type":"workspaceWrite"},"approvalPolicy":"on-request","disabledPluginIds":["gmail@openai-curated-remote"]}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      turn=$((turn + 1))
      printf '%s\n' "$line" >> "` + logPath + `"
      printf '{"id":%s,"result":{"turn":{"id":"turn-%s"}}}\n' "$id" "$turn"
      printf '{"method":"turn/started","params":{"threadId":"t-plug","turn":{"id":"turn-%s","status":"inProgress"}}}\n' "$turn"
      printf '{"method":"turn/completed","params":{"threadId":"t-plug","turn":{"id":"turn-%s","status":"completed"}}}\n' "$turn"
      ;;
    *)
      printf '{"id":%s,"result":{}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_BINARY", bin)

	c := serverController(t.TempDir(), "")
	c.Ctx, c.Cancel = context.WithCancel(context.Background())
	d := &testDispatch{}
	c.Run = d.push
	t.Cleanup(func() {
		c.Closed = true
		c.Cancel()
		if c.Client != nil {
			c.Client.Close()
		}
	})
	c.Connect()
	waitCodexResume(t, c, d, func() bool {
		if !c.Ready() || len(c.Models()) == 0 {
			return false
		}
		raw, err := os.ReadFile(logPath)
		return err == nil && strings.Contains(string(raw), `"skills/extraRoots/set"`)
	})

	id := c.Submit(model.SendRequest{Agent: catalog.Codex, Text: "first turn"})
	if id == 0 {
		t.Fatal(c.LastSubmitError)
	}
	waitCodexResume(t, c, d, func() bool { return !c.ThreadWithID(id).Busy && c.ThreadWithID(id).ServerID == "t-plug" })

	if got := c.Submit(model.SendRequest{ThreadID: id, Agent: catalog.Codex, Text: "second turn"}); got != id {
		t.Fatalf("second submit = %d, want %d (%s)", got, id, c.LastSubmitError)
	}
	waitCodexResume(t, c, d, func() bool { return !c.ThreadWithID(id).Busy && c.ThreadWithID(id).TurnID == "" })

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var extraRoots []string
	var turnParams []map[string]json.RawMessage
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var req struct {
			Method string                     `json:"method"`
			Params map[string]json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatal(err)
		}
		switch req.Method {
		case "skills/extraRoots/set":
			if err := json.Unmarshal(req.Params["extraRoots"], &extraRoots); err != nil {
				t.Fatalf("decode extraRoots: %v", err)
			}
		case "turn/start":
			turnParams = append(turnParams, req.Params)
		}
	}
	wantRoot := filepath.Join(miyaDir, "skills")
	if !slices.Equal(extraRoots, []string{wantRoot}) {
		t.Fatalf("extraRoots = %v, want [%q]", extraRoots, wantRoot)
	}
	if _, err := os.Stat(filepath.Join(wantRoot, openui.SkillName, "SKILL.md")); err != nil {
		t.Fatalf("managed SKILL.md missing: %v", err)
	}
	if len(turnParams) != 2 {
		t.Fatalf("turn/start count = %d, want 2", len(turnParams))
	}
	var firstDisabled []string
	if err := json.Unmarshal(turnParams[0]["disabledPluginIds"], &firstDisabled); err != nil {
		t.Fatalf("first turn missing disabledPluginIds: %v (%v)", err, turnParams[0])
	}
	want := append([]string{"gmail@openai-curated-remote"}, codexagent.IncompatiblePluginIDs...)
	if !slices.Equal(firstDisabled, want) {
		t.Fatalf("first turn disabledPluginIds = %v, want %v", firstDisabled, want)
	}
	if _, resent := turnParams[1]["disabledPluginIds"]; resent {
		t.Fatalf("second turn unexpectedly resent disabledPluginIds: %s", string(turnParams[1]["disabledPluginIds"]))
	}
}
