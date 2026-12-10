package controller

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/geminiweb"
	"miya/internal/chat/model"
	projectmodel "miya/internal/project/model"
	"miya/internal/remote"
	"miya/internal/uiruntime"
)

func TestGeminiWebSendsToBoundConversationAndReopensHistory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLI uses a POSIX shell")
	}
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := newBareTestController(t, t.TempDir())
	c.Projects, c.SetProjects = uiruntime.CreateSignal([]projectmodel.Project{})
	c.Status, c.SetStatus = uiruntime.CreateSignal("")
	c.agents = agentSwitches{catalog.GeminiWeb: true}
	const url = "https://gemini.google.com/devmode/test-session"
	binary := filepath.Join(t.TempDir(), "gemini-web")
	if err := os.WriteFile(binary, []byte(`#!/bin/sh
case "$1" in
ask)
  test "$2 $3" = '--url https://gemini.google.com/devmode/test-session' || exit 2
  prompt=$(cat)
  case "$prompt" in 'hello web'|'follow up') ;; *) exit 3 ;; esac
  printf '{"url":"https://gemini.google.com/devmode/test-session","response":"received %s"}\n' "$prompt"
  ;;
*) exit 4 ;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	c.installs = map[string]agentInstall{catalog.GeminiWeb: {Path: binary, at: time.Now()}}
	c.setGeminiWebURL(url)

	send := func(threadID int, prompt string) model.Thread {
		t.Helper()
		var result phoneSendResult
		c.Dispatch(func() {
			result = c.PhoneSend(remote.Request{Agent: catalog.GeminiWeb, Thread: threadID, Text: prompt,
				Options: &remote.SendOptions{Policy: "on-request"}}, nil)
		})
		if result.Err != "" || result.Thread == 0 {
			t.Fatalf("phone prompt rejected: %+v (status %q)", result, c.Status())
		}
		until := time.Now().Add(3 * time.Second)
		for time.Now().Before(until) {
			var thread model.Thread
			c.Dispatch(func() { thread = c.ThreadWithID(result.Thread) })
			if !thread.Busy {
				last := thread.Messages[len(thread.Messages)-1]
				if last.Role != "assistant" || last.Content != "received "+prompt {
					t.Fatalf("unexpected Gemini result: %+v", last)
				}
				return thread
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("Gemini turn never completed")
		return model.Thread{}
	}

	first := send(0, "hello web")
	c.setGeminiWebURL("https://gemini.google.com/app/other")
	second := send(first.ID, "follow up")
	if second.ID != first.ID || second.ServerID != "devmode-test-session" || len(second.Messages) != 4 {
		t.Fatalf("continuation did not keep its Gemini conversation: %+v", second)
	}
	messages, status := readOnlyHistory(context.Background(), phoneThread{Thread: second})
	if status != "" || len(messages) != 4 || messages[3].Content != "received follow up" {
		t.Fatalf("replayed history = %+v, status = %q", messages, status)
	}
}

func TestGeminiWebAutoCreatesConversationWhenURLUnset(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLI uses a POSIX shell")
	}
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := newBareTestController(t, t.TempDir())
	c.Projects, c.SetProjects = uiruntime.CreateSignal([]projectmodel.Project{})
	c.Status, c.SetStatus = uiruntime.CreateSignal("")
	c.agents = agentSwitches{catalog.GeminiWeb: true}
	startURL := geminiweb.DefaultStartURL
	genURL := geminiweb.ConversationURL("app-generated-123")
	binary := filepath.Join(t.TempDir(), "gemini-web")
	script := "#!/bin/sh\n" +
		"case \"$1\" in\n" +
		"ask)\n" +
		"  prompt=$(cat)\n" +
		"  if [ \"$2 $3\" = \"--url " + startURL + "\" ]; then\n" +
		"    printf '{\"url\":\"" + genURL + "\",\"response\":\"new %s\"}\\n' \"$prompt\"\n" +
		"  elif [ \"$2 $3\" = \"--url " + genURL + "\" ]; then\n" +
		"    printf '{\"url\":\"" + genURL + "\",\"response\":\"continued %s\"}\\n' \"$prompt\"\n" +
		"  else\n" +
		"    exit 2\n" +
		"  fi\n" +
		"  ;;\n" +
		"*) exit 4 ;;\n" +
		"esac\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c.installs = map[string]agentInstall{catalog.GeminiWeb: {Path: binary, at: time.Now()}}
	c.setGeminiWebURL("")

	send := func(threadID int, prompt, wantReply string) model.Thread {
		t.Helper()
		var result phoneSendResult
		c.Dispatch(func() {
			result = c.PhoneSend(remote.Request{Agent: catalog.GeminiWeb, Thread: threadID, Text: prompt,
				Options: &remote.SendOptions{Policy: "on-request"}}, nil)
		})
		if result.Err != "" || result.Thread == 0 {
			t.Fatalf("phone prompt rejected: %+v (status %q)", result, c.Status())
		}
		until := time.Now().Add(3 * time.Second)
		for time.Now().Before(until) {
			var thread model.Thread
			c.Dispatch(func() { thread = c.ThreadWithID(result.Thread) })
			if !thread.Busy {
				last := thread.Messages[len(thread.Messages)-1]
				if last.Role != "assistant" || last.Content != wantReply {
					t.Fatalf("unexpected Gemini result: %+v", last)
				}
				return thread
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("Gemini turn never completed")
		return model.Thread{}
	}

	first := send(0, "first question", "new first question")
	if first.ServerID != "app-generated-123" {
		t.Fatalf("expected generated ServerID app-generated-123, got %q", first.ServerID)
	}
	second := send(first.ID, "second question", "continued second question")
	if second.ID != first.ID || second.ServerID != "app-generated-123" || len(second.Messages) != 4 {
		t.Fatalf("continuation did not reuse generated Gemini conversation: %+v", second)
	}
	messages, status := readOnlyHistory(context.Background(), phoneThread{Thread: second})
	if status != "" || len(messages) != 4 || messages[3].Content != "continued second question" {
		t.Fatalf("replayed history = %+v, status = %q", messages, status)
	}
}
