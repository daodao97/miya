//go:build !windows

package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	mcpconfig "miya/internal/mcp/config"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
)

func TestAntigravityACPThroughController(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	mcpEnabled := mcpconfig.Enabled
	mcpconfig.Enabled = true
	t.Cleanup(func() { mcpconfig.Enabled = mcpEnabled })
	tools := t.TempDir()
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(tools, "agy"), []byte(fakeACP), 0700); err != nil {
		t.Fatal(err)
	}
	c := serverController(t.TempDir(), "")
	c.Ctx, c.Cancel = context.WithCancel(context.Background())
	t.Cleanup(c.Cancel)
	d := &testDispatch{}
	c.Run = d.push
	c.SetAgentEnabled(catalog.Antigravity, true)
	backend := c.BackendFor(catalog.Antigravity)
	waitCodexResume(t, c, d, func() bool { return backend.Commands(c.Cwd, false).Known })
	if got := backend.ModelOptions(); len(got) != 2 || got[1].Value != "fixture-model" || got[1].DefaultEffort != "high" {
		t.Fatalf("discovered models = %+v", got)
	}
	if got := backend.Commands(c.Cwd, false); len(got.PhoneChoices) != 1 || got.PhoneChoices[0].Name != "inspect" {
		t.Fatalf("command catalog = %+v", got)
	}
	id := c.Submit(model.SendRequest{Agent: backend.ID(), Text: "hello", Model: "fixture-model", Effort: "low"})
	if id == 0 {
		t.Fatalf("submit failed: %s", c.LastSubmitError)
	}
	waitForAnswer := func(legacyPhone bool) {
		t.Helper()
		waitCodexResume(t, c, d, func() bool { return len(c.Approvals()) > 0 })
		request := c.Approvals()[0]
		if request.Owner() != backend.ID() || request.ThreadID != "fixture-chat" || request.Kind() != interaction.Approval {
			t.Fatalf("wrong approval: %+v", request)
		}
		if legacyPhone {
			if err := c.PhoneApprovalResponse(remote.Request{Approval: request.ID, Allow: true}); err != nil {
				t.Fatal(err)
			}
		} else {
			data, err := json.Marshal(svcproto.Answer{ID: request.ID, Response: interaction.Response{Action: interaction.Allow}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.ServiceRequest(svcproto.Request{Op: "answer", Args: data}); err != nil {
				t.Fatal(err)
			}
		}
		waitCodexResume(t, c, d, func() bool { return !c.ThreadWithID(id).Busy })
		if len(c.Approvals()) != 0 {
			t.Fatal("answered approval is still visible")
		}
	}
	waitForAnswer(false)
	thread := c.ThreadWithID(id)
	if thread.Agent != backend.ID() || thread.ServerID != "fixture-chat" || thread.LaunchEffort != "low" ||
		len(thread.Messages) != 2 || thread.Messages[1].Content != "ACP OK" || thread.Messages[1].Status != "completed" {
		t.Fatalf("turn projection = %+v", thread)
	}
	if got := c.Submit(model.SendRequest{ThreadID: id, Text: "again"}); got != id {
		t.Fatalf("resume submit: got thread %d, want %d", got, id)
	}
	waitForAnswer(true)
	thread = c.ThreadWithID(id)
	if len(thread.Messages) != 4 || thread.Messages[3].Content != "ACP OK" {
		t.Fatalf("resumed history = %+v", thread.Messages)
	}

	c.Submit(model.SendRequest{ThreadID: id, Text: "cancel this turn"})
	waitCodexResume(t, c, d, func() bool { return len(c.Approvals()) == 1 })
	c.StopThread(id)
	waitCodexResume(t, c, d, func() bool { return !c.ThreadWithID(id).Busy })
	thread = c.ThreadWithID(id)
	if len(c.Approvals()) != 0 || !thread.StoppedByUser() || len(thread.Messages) != 5 {
		t.Fatalf("cancelled turn = %+v, approvals = %+v", thread, c.Approvals())
	}
}

// This peer uses stdio only and exercises both initial session establishment and
// a new ACP process resuming the same native conversation.
const fakeACP = `#!/bin/sh
[ "$1" = acp ] || exit 1
configs='[{"id":"mode","currentValue":"default"},{"id":"model","currentValue":"fixture-model","options":[{"value":"fixture-model","name":"Fixture"}]},{"id":"thought_level","currentValue":"high","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}]'
reply() { printf '{"jsonrpc":"2.0","id":%s,"result":%s}\n' "$id" "$1"; }
while IFS= read -r line; do
    id=${line#*'"id":'}
    id=${id%%,*}
    case "$line" in
      *'"method":"initialize"'*)
        reply '{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"list":{},"resume":{},"close":{}},"_meta":{"antigravity":{"systemPrompt":{"append":true}}}}}'
        ;;
      *'"method":"session/list"'*)
        reply '{"sessions":[]}'
        ;;
      *'"method":"session/new"'*)
        session=fixture-probe
        case "$line" in
          *'"append":'*)
            session=fixture-chat
            case "$line" in *'"mcpServers":[{'*'"name":"miya"'*'"-mcp"'*) ;; *) exit 6 ;; esac
            ;;
        esac
        reply '{"sessionId":"'"$session"'","configOptions":'"$configs"'}'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"inspect","description":"Inspect"}]}}}\n' "$session"
        ;;
      *'"method":"session/resume"'*)
        case "$line" in *'"sessionId":"fixture-chat"'*'"mcpServers":[{'*'"name":"miya"'*) ;; *) exit 2 ;; esac
        reply '{"configOptions":'"$configs"'}'
        ;;
      *'"method":"session/set_config_option"'*)
        case "$line" in *'"configId":"thought_level"'*'"value":"low"'*) ;; *) exit 3 ;; esac
        reply '{"configOptions":[{"id":"thought_level","currentValue":"low"}]}'
        ;;
      *'"method":"session/prompt"'*)
        printf '%s\n' '{"jsonrpc":"2.0","id":"approve","method":"session/request_permission","params":{"sessionId":"fixture-chat","toolCall":{"toolCallId":"tool-1","title":"Read workspace file","kind":"read"},"options":[{"optionId":"once","kind":"allow_once"}]}}'
        IFS= read -r answer
        case "$answer" in
          *'"method":"session/cancel"'*)
            IFS= read -r cancelled
            case "$cancelled" in *'"id":"approve"'*'"outcome":"cancelled"'*) ;; *) exit 7 ;; esac
            reply '{"stopReason":"cancelled"}'
            continue
            ;;
          *'"id":"approve"'*'"optionId":"once"'*) ;;
          *) exit 4 ;;
        esac
        printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ACP "}}}}'
        printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"OK"}}}}'
        reply '{"stopReason":"end_turn"}'
        ;;
      *'"method":"session/close"'*)
        reply '{}'
        exit 0
        ;;
      *) exit 5 ;;
    esac
done
`
