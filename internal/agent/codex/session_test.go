package codex

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	native "miya/internal/agent/codex/native"
	"miya/internal/openui"
)

func TestMergedDisabledPluginIDs(t *testing.T) {
	tests := []struct {
		name        string
		raw         json.RawMessage
		want        []string
		wantChanged bool
	}{
		{
			name:        "absent field keeps legacy compatibility",
			raw:         nil,
			want:        nil,
			wantChanged: false,
		},
		{
			name:        "null field keeps legacy compatibility",
			raw:         json.RawMessage(`null`),
			want:        nil,
			wantChanged: false,
		},
		{
			name:        "invalid json ignored safely",
			raw:         json.RawMessage(`{"unexpected":true}`),
			want:        nil,
			wantChanged: false,
		},
		{
			name:        "empty array adds incompatible plugins",
			raw:         json.RawMessage(`[]`),
			want:        append([]string(nil), IncompatiblePluginIDs...),
			wantChanged: true,
		},
		{
			name:        "preserves user disabled plugins and deduplicates",
			raw:         json.RawMessage(`["gmail@openai-curated-remote","visualize@openai-bundled"]`),
			want:        []string{"gmail@openai-curated-remote", "visualize@openai-bundled", "visualize@openai-curated-remote", "work-pets@openai-curated-remote"},
			wantChanged: true,
		},
		{
			name:        "already contains all incompatible plugins",
			raw:         json.RawMessage(`["gmail@openai-curated-remote","visualize@openai-bundled","visualize@openai-curated-remote","work-pets@openai-curated-remote"]`),
			want:        []string{"gmail@openai-curated-remote", "visualize@openai-bundled", "visualize@openai-curated-remote", "work-pets@openai-curated-remote"},
			wantChanged: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := MergedDisabledPluginIDs(tc.raw)
			if changed != tc.wantChanged || !slices.Equal(got, tc.want) {
				t.Fatalf("MergedDisabledPluginIDs(%s) = (%v, %t), want (%v, %t)", string(tc.raw), got, changed, tc.want, tc.wantChanged)
			}
		})
	}
}

func TestRegisterExtraSkillRootSendsSkillDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "rpc.jsonl")
	bin := filepath.Join(dir, "fake-codex")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
  case "$line" in
    *'"method":"initialized"'*) continue ;;
    *'"method":"skills/extraRoots/set"'*) printf '%s\n' "$line" >> "` + logPath + `" ;;
  esac
  printf '{"id":%s,"result":{}}\n' "$id"
done
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	client, err := native.Start(context.Background(), bin, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	base := filepath.Join(dir, "miya-data")
	if err := RegisterExtraSkillRoot(context.Background(), client, base); err != nil {
		t.Fatalf("RegisterExtraSkillRoot failed: %v", err)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read rpc log: %v", err)
	}
	var req struct {
		Method string `json:"method"`
		Params struct {
			ExtraRoots []string `json:"extraRoots"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &req); err != nil {
		t.Fatalf("decode rpc: %v (%s)", err, raw)
	}
	wantRoot := filepath.Join(base, "skills")
	if req.Method != "skills/extraRoots/set" || !slices.Equal(req.Params.ExtraRoots, []string{wantRoot}) {
		t.Fatalf("unexpected RPC: %+v", req)
	}
	if _, err := os.Stat(filepath.Join(wantRoot, openui.SkillName, "SKILL.md")); err != nil {
		t.Fatalf("expected managed SKILL.md under registered root: %v", err)
	}
}
