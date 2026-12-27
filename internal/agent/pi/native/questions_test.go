package pi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"miya/internal/interaction"
)

func TestQuestionPromptOnlyForInteractiveRPC(t *testing.T) {
	base := []string{"--system-prompt", "Custom base", "--append-system-prompt", "custom.md"}
	o := Options{Args: base, SessionFile: "/session.jsonl"}
	plain, _ := launch(o)
	o.Dialogs = true
	interactive, _ := launch(o)
	want := append(slices.Clone(base), "--mode", "rpc", "--session", o.SessionFile)
	if !slices.Equal(plain, want) {
		t.Fatalf("unexpected prompt in non-interactive RPC: %q", plain)
	}
	want = append(want, "--append-system-prompt", interaction.DecisionPrompt("miya_ask_question"))
	if !slices.Equal(interactive, want) {
		t.Fatalf("interactive prompt arguments: %q", interactive)
	}
}

// Exercise Pi's actual extension loader, model tool schema and both RPC
// directions with a local Anthropic-compatible fixture.
func TestLivePiQuestion(t *testing.T) {
	binary := os.Getenv("MIYA_PI_LIVE_BINARY")
	if binary == "" {
		t.Skip("set MIYA_PI_LIVE_BINARY to test the real pi CLI")
	}
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	answered := make(chan bool, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Tools    []struct{ Name string }
			System   []struct{ Text string }
			Messages json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		found := false
		for _, tool := range body.Tools {
			if tool.Name == "miya_ask_question" {
				found = true
			}
		}
		if !found {
			t.Error("Pi did not offer miya_ask_question")
			http.Error(w, "missing tool", 400)
			return
		}
		var prompt strings.Builder
		for _, block := range body.System {
			prompt.WriteString(block.Text)
		}
		for _, want := range []string{"MIYA_CUSTOM_APPEND", interaction.DecisionPrompt("miya_ask_question")} {
			if strings.Count(prompt.String(), want) != 1 {
				t.Errorf("expected one copy of %q in provider system prompt", want)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		emit := func(name, data string) { fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data) }
		emit("message_start", `{"type":"message_start","message":{"id":"msg_test","type":"message","role":"assistant","model":"miya-test","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`)
		if strings.Contains(string(body.Messages), "tool_result") {
			answered <- strings.Contains(string(body.Messages), `"content":"Local"`) || strings.Contains(string(body.Messages), `"text":"Local"`)
			emit("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`)
		} else {
			emit("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"ask_1","name":"miya_ask_question","input":{}}}`)
			emit("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"question\":\"Where?\",\"options\":[\"Local\",\"Remote\"]}"}}`)
			emit("content_block_stop", `{"type":"content_block_stop","index":0}`)
			emit("message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":1}}`)
		}
		emit("message_stop", `{"type":"message_stop"}`)
	}))
	defer server.Close()
	ext, err := EnsureExtension()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dialogs := make(chan *Dialog, 1)
	done := make(chan error, 1)
	c, err := Start(ctx, Options{
		Binary: binary, Dialogs: true, Cwd: t.TempDir(), Env: []string{"PI_CODING_AGENT_DIR=" + t.TempDir()},
		Args:     []string{"--append-system-prompt", "MIYA_CUSTOM_APPEND"},
		Provider: Provider{BaseURL: server.URL, Token: "local-test-key"}, Extension: ext, Models: []string{"miya-test"}, Model: "miya-test",
	}, func(e Event) {
		if e.Dialog != nil {
			dialogs <- e.Dialog
		}
		if e.Type == "tool_execution_end" && e.IsError {
			t.Errorf("tool error: %+v", e.Result)
		}
	}, func(err error) { done <- err })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	if _, err := c.State(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Prompt(ctx, "Ask where to run.", nil); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case d := <-dialogs:
			if d.Method != "select" || d.Title != "Where?" || len(d.Options) != 2 {
				t.Fatal(d)
			}
			if err := c.ReplyDialog(d.ID, "Local"); err != nil {
				t.Fatal(err)
			}
		case ok := <-answered:
			if !ok {
				t.Fatal("missing answer in Pi tool result")
			}
			return
		case err := <-done:
			t.Fatalf("Pi exited: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
