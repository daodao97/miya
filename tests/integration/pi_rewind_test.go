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

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	pinative "miya/internal/agent/pi/native"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/controller"
	"miya/internal/memory"
)

func failedPiThread() model.Thread {
	return model.Thread{ID: 1, Agent: catalog.Pi, ServerID: "pi-old", HistoryLoaded: true, Resumed: true, Title: "Install", Messages: []model.Message{
		{ID: 10, Role: "user", Content: "Prepare the build"},
		{ID: 11, Role: "assistant", Content: "Ready", Status: "completed"},
		{ID: 12, Role: "user", Content: "Install both"},
		{ID: 13, Role: "error", Content: "400 invalid_request_error: unknown thread"},
	}}
}

func TestPiFailedMessageEditor(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			app.Appearance = theme
			tt.SetDark(theme == "dark")
			c := app.C.(*controller.Controller)
			c.Pi.Binary = "pi"
			th := failedPiThread()
			c.SetThreads([]model.Thread{th})
			c.SetActive(1)
			app.Refresh()
			tt.Frame()
			if c.CanRewind(th, th.Messages[0]) {
				t.Fatal("earlier prompt editable")
			}
			r, ok := tt.Find("Install both")
			if !ok {
				t.Fatal(tt.Texts())
			}
			tt.MoveTo(ui.Point{X: r.X + 4, Y: r.Y + 4})
			tt.Frame()
			saveMobileNativeSnapshot(t, tt, "pi-failure-"+theme)
			if err := tt.Click("Edit message"); err != nil {
				t.Fatal(err)
			}
			if !tt.Focused("Edit message") || app.EditText != "Install both" {
				t.Fatal(tt.Texts())
			}
			for _, role := range []string{"assistant", "tool"} {
				th = failedPiThread()
				th.Messages = append(th.Messages[:3:3], model.Message{ID: 14, Role: role, Content: "work"}, th.Messages[3])
				if c.CanRewind(th, th.Messages[2]) {
					t.Fatalf("would discard %s output", role)
				}
			}
		})
	}
}

func TestPiSwitchToCodexAfterFailure(t *testing.T) {
	for _, mode := range []string{"send", "retry", "continue", "tool-only"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
			c, d, logPath := codexResumeFixture(t)
			// Pi is unavailable. Switching must not require its RPC process,
			// even when replaying a failed prompt that Pi would normally fork.
			th := failedPiThread()
			th.AgentConfig = model.AgentConfig{Set: true, Model: "pi-only", Effort: "low"}
			want := "Install both"
			wantUsers := []string{"Prepare the build", want}
			var image string
			switch mode {
			case "retry", "tool-only":
				image = filepath.Join(t.TempDir(), "install.png")
				if err := os.WriteFile(image, testPNG(t), 0600); err != nil {
					t.Fatal(err)
				}
				th.Messages[2].Attachments = []string{image}
				if mode == "tool-only" {
					th.Messages = slices.Insert(th.Messages, 3, model.Message{ID: 14, Role: "tool", Kind: "claudeTool",
						Status: "completed", Content: "Write\n{\"file_path\":\"install.sh\"}\nprivate tool output"})
					want = msgfmt.RetryContinuePrompt
				}
			case "continue":
				th.Messages = slices.Insert(th.Messages, 3, model.Message{ID: 14, Role: "assistant", Content: "Installed desktop"})
				want = msgfmt.RetryContinuePrompt
			case "send":
				want = "Try a different installation"
			}
			if mode != "retry" {
				wantUsers = append(wantUsers, want)
			}
			c.Serial = 100
			c.SetThreads([]model.Thread{th})
			c.SetActive(th.ID)
			c.SelectThreadAgent(catalog.Codex)
			c.CurrentAgentControls().SetModel("fixture")
			c.CurrentAgentControls().SetEffort("high")
			if mode == "send" {
				c.SetDraft(want)
				if id := c.SendDraft(false); id != th.ID {
					t.Fatalf("send returned %d: %s", id, c.LastSubmitError)
				}
			} else {
				c.SetDraft("keep my draft")
				c.SetAttachments([]string{"/tmp/unsent.txt"})
				if err := c.RetryResponse(appmodel.RetryRequest{ThreadID: th.ID, MessageID: 13}); err != nil {
					t.Fatal(err)
				}
			}
			waitCodexResume(t, c, d, func() bool { return !c.Current().Busy })
			got := c.Current()
			if got.ID != th.ID || got.Agent != catalog.Codex || !slices.Equal(userTexts(got), wantUsers) {
				t.Fatalf("wrong conversation, agent or user messages: %d %s %q", got.ID, got.Agent, userTexts(got))
			}
			if mode != "send" && (c.Draft() != "keep my draft" || !slices.Equal(c.Attachments(), []string{"/tmp/unsent.txt"})) {
				t.Fatal("retry changed the unsent draft or attachments")
			}
			if methods := codexTurnRequests(t, logPath); !slices.Equal(methods, []string{"thread/start", "turn/start"}) {
				t.Fatalf("unexpected Codex requests: %v", methods)
			}
			data, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				var req struct {
					Method string
					Params struct {
						Model, Effort string
						Input         []struct{ Text, Path string }
					}
				}
				if err := json.Unmarshal([]byte(line), &req); err != nil {
					t.Fatal(err)
				}
				if req.Method != "turn/start" {
					continue
				}
				input := req.Params.Input
				if req.Params.Model != "fixture" || req.Params.Effort != "high" || len(input) == 0 {
					t.Fatalf("unexpected Codex input: %s", line)
				}
				if image != "" && (len(input) != 2 || input[1].Path != image) || image == "" && len(input) != 1 {
					t.Fatalf("wrong Codex attachments: %s", line)
				}
				text := input[0].Text
				if mode == "tool-only" && (!strings.Contains(text, "install.sh") || strings.Contains(text, "private tool output")) {
					t.Fatalf("expected completed work without raw tool output: %q", text)
				}
				if memory.StripContext(text) != want || !strings.Contains(text, "Prepare the build") || !strings.Contains(text, "Ready") ||
					strings.Count(text, "Install both") != 1 || mode == "continue" && !strings.Contains(text, "Installed desktop") {
					t.Fatalf("wrong Codex prompt or handoff: %q", text)
				}
			}
		})
	}
}

func TestPiRewindRPC(t *testing.T) {
	for _, mode := range []string{"edit", "retry", "cancel", "mismatch"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
			c, d := queueController(t)
			c.Ctx, c.Cancel = context.WithCancel(context.Background())
			defer c.Cancel()
			c.Pi.Binary = filepath.Join(t.TempDir(), "pi")
			c.Pi.Env = []string{"TEST_MODE=" + mode}
			if err := os.WriteFile(c.Pi.Binary, []byte(fakePiRewind), 0700); err != nil {
				t.Fatal(err)
			}
			th := failedPiThread()
			pinative.SaveRecord(th, "original.jsonl")
			c.SetThreads([]model.Thread{th})
			if mode == "retry" {
				if err := c.RetryResponse(appmodel.RetryRequest{ThreadID: 1, MessageID: 13}); err != nil {
					t.Fatal(err)
				}
			} else {
				c.Rewind(1, 12, "Install desktop")
			}
			waitCodexResume(t, c, d, func() bool { return !c.ThreadWithID(1).Busy })
			got := c.ThreadWithID(1)
			if mode == "cancel" || mode == "mismatch" {
				if got.ServerID != "pi-old" || len(got.Messages) != 4 || got.Messages[3].ID != 13 {
					t.Fatalf("lost original: %+v", got.Messages)
				}
				if _, err := os.Stat(filepath.Join(c.Cwd, "sent")); !os.IsNotExist(err) {
					t.Fatal("unexpected prompt")
				}
				return
			}
			want := "Install desktop"
			if mode == "retry" {
				want = "Install both"
			}
			rec, err := pinative.LoadRecord("pi-new")
			if got.ServerID != "pi-new" || len(got.Messages) != 3 || got.Messages[2].Content != want || got.Messages[1].Content != "Ready" || err != nil || rec.SessionFile != "new.jsonl" {
				t.Fatalf("rewind failed: %s %s %+v %v", got.ServerID, got.Status, got.Messages, err)
			}
		})
	}
}

const fakePiRewind = `#!/bin/sh
session=pi-old
file=original.jsonl
while IFS= read -r line; do
  id=${line#*'"id":"'}
  id=${id%%'"'*}
  case "$line" in
    *'"type":"get_state"'*) data='{"sessionId":"'"$session"'","sessionFile":"'"$file"'"}' ;;
    *'"type":"get_fork_messages"'*)
      text="Install both"
      if [ "$TEST_MODE" = mismatch ]; then text="Different"; fi
      data='{"messages":[{"entryId":"u1","text":"Prepare the build"},{"entryId":"u2","text":"'"$text"'"}]}' ;;
    *'"entryId":"u2"'*'"type":"fork"'*)
      if [ "$TEST_MODE" = cancel ]; then data='{"cancelled":true}'; else
        data='{"cancelled":false}'
        session=pi-new
        file=new.jsonl
      fi ;;
    *'"type":"prompt"'*)
      echo "$line" >sent
      if [ "$TEST_MODE" = billing-error ]; then
        printf '{"id":"%s","type":"response","success":true,"data":{}}\n' "$id"
        echo '{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"402 billing_error"}}'
        echo '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"error"}]}'
        continue
      fi
      test "$session" = pi-new || exit 1
      echo '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"stop"}]}'
      data='{}' ;;
    *) data='{}' ;;
  esac
  printf '{"id":"%s","type":"response","success":true,"data":%s}\n' "$id" "$data"
done
`
