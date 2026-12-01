package integration

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	claudeadapter "miya/internal/agent/claude"
	"miya/internal/agent/claude/generation"
	claude "miya/internal/agent/claude/native"
	"miya/internal/agent/claude/native/transcript"
	"miya/internal/agent/cli"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/uiruntime"
)

// claudeTitleController is a controller with one Claude conversation whose
// session holds the first request, and titles asked for counted.
func claudeTitleController(t *testing.T, sessionLines ...string) (c interface {
	HandleClaude(int, claude.Frame)
	ThreadWithID(int) model.Thread
}, path string, asked *[]string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	uiruntime.InlineDispatch.Store(true)
	oldAsync := uiruntime.GoAsync
	uiruntime.GoAsync = func(f func()) { f() }
	t.Cleanup(func() {
		uiruntime.InlineDispatch.Store(false)
		uiruntime.GoAsync = oldAsync
	})
	asked = new([]string)
	t.Cleanup(claudeadapter.UseTitleGenerator(func(_ context.Context, _ cli.Config, request, reply string) (string, error) {
		*asked = append(*asked, request+" → "+reply)
		return "修复登录超时", nil
	}))
	ctl := testController()
	ctl.Cwd = t.TempDir()
	sid := strings.ReplaceAll(t.Name(), "/", "-")
	entry, err := json.Marshal(map[string]any{"type": "user", "cwd": ctl.Cwd, "message": map[string]string{"content": "登录接口偶尔超时，帮我查一下"}})
	if err != nil {
		t.Fatal(err)
	}
	path = writeClaudeSession(t, ctl.Cwd, sid, append([]string{string(entry)}, sessionLines...)...)
	ctl.Update(1, func(th *model.Thread) {
		th.Agent, th.ServerID, th.Title = appmodel.AgentClaude, sid, "登录接口偶尔超时，帮我查一下"
		th.Messages = []model.Message{
			{Role: "user", Content: "登录接口偶尔超时，帮我查一下"},
			{Role: "assistant", Kind: "agentMessage", Content: "连接池耗尽导致超时，已修复。"},
		}
	})
	return ctl, path, asked
}

func TestClaudeNamesConversationAfterFirstTurn(t *testing.T) {
	c, path, asked := claudeTitleController(t)
	c.HandleClaude(1, claude.Frame{Type: "result", KeepingAlive: true, Result: "Done"})
	if got := c.ThreadWithID(1).Title; got != "修复登录超时" {
		t.Fatalf("title = %q", got)
	}
	if len(*asked) != 1 || (*asked)[0] != "登录接口偶尔超时，帮我查一下 → 连接池耗尽导致超时，已修复。" {
		t.Fatalf("asked for titles %q", *asked)
	}
	session, ok := transcript.Summarize(path)
	if !ok || !session.Named || session.Title != "修复登录超时" {
		t.Fatalf("session was not named for later: %+v", session)
	}
	// The next turn asks no more.
	c.HandleClaude(1, claude.Frame{Type: "result", KeepingAlive: true, Result: "Done"})
	if len(*asked) != 1 {
		t.Fatalf("asked again: %q", *asked)
	}
}

func TestClaudeKeepsGivenName(t *testing.T) {
	named, err := json.Marshal(map[string]string{"type": "custom-title", "customTitle": "我起的名字"})
	if err != nil {
		t.Fatal(err)
	}
	c, path, asked := claudeTitleController(t, string(named))
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c.HandleClaude(1, claude.Frame{Type: "result", KeepingAlive: true, Result: "Done"})
	if len(*asked) != 0 {
		t.Fatalf("named a session that has a name: %q", *asked)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("the session file changed")
	}
}

func TestCleanTitle(t *testing.T) {
	for in, want := range map[string]string{
		"“修复登录超时”。":               "修复登录超时",
		"  Fix  login\ntimeout. ": "Fix login timeout",
		strings.Repeat("长", 61):   "",
	} {
		if got := generation.CleanTitle(in); got != want {
			t.Errorf("CleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}
