package quota

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"miya/internal/agent/quota/testcli"
)

func TestMain(m *testing.M) { testcli.Main(m) }
func TestClaudeUsageIsolationAndWindows(t *testing.T) {
	windows, err := readClaude(context.Background(), testcli.Helper(t, "claude"), t.TempDir())
	if err != nil || len(windows) != 2 || windows[0].Used != 13 || windows[1].Used != 42 || !strings.Contains(windows[0].Reset, "Asia/Shanghai") {
		t.Fatalf("%+v %v", windows, err)
	}
}

func TestClaudeUnavailableNeverBecomesZero(t *testing.T) {
	for _, text := range []string{"", "You are currently using your subscription to power your Claude Code usage", "Current session: 1% used\nError 401 unauthorized", "Current week (Sonnet): 5% used"} {
		data, _ := json.Marshal(map[string]string{"type": "result", "result": text})
		if windows, err := parseClaude(data); err == nil || len(windows) != 0 {
			t.Fatalf("accepted unavailable %q: %+v %v", text, windows, err)
		}
	}
	data := []byte(`[{"type":"system"},{"type":"result","result":"\u001b[32mCurrent session: 0% used\u001b[0m"}]`)
	if windows, err := parseClaude(data); err != nil || len(windows) != 1 || windows[0].Used != 0 {
		t.Fatalf("real zero: %+v %v", windows, err)
	}
}

func TestOutputBound(t *testing.T) {
	var b limitedBuffer
	if _, err := fmt.Fprint(&b, strings.Repeat("a", 1<<20+1)); err == nil || b.Len() > 1<<20 {
		t.Fatal("output not bounded")
	}
}

func TestClaudeQuotaReadingDistinguishesAccountFromToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell launcher")
	}
	for _, tc := range []struct {
		name, status string
		signedIn     bool
	}{
		{"signed out", `{"loggedIn":false,"authMethod":"none"}`, false},
		{"token without account", `{"loggedIn":true,"authMethod":"oauth_token"}`, false},
		{"account without quota", `{"loggedIn":true,"authMethod":"claude.ai","email":"user@example.invalid"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			script := "#!/bin/sh\ncase \"$1\" in\n--setting-sources) printf '%s\\n' '" + tc.status + "' ;;\n-p) printf '%s\\n' '{\"type\":\"result\",\"result\":\"No subscription quota\"}' ;;\nesac\n"
			if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("CLAUDE_CONFIG_DIR", dir)
			reading, err := (Provider{}).Read(context.Background())
			if err == nil || reading.SignedIn != tc.signedIn {
				t.Fatalf("signed in = %v, usage error = %v", reading.SignedIn, err)
			}
		})
	}
}
