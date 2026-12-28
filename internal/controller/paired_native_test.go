package controller

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	"miya/internal/mcp/workspace"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
	"miya/internal/testenv"
)

// Run real CLIs with isolated homes and a local streaming provider. No
// account or network model is needed. Opt in only on machines with the CLIs:
// MIYA_PAIRED_CLI_TEST=1 go test ./internal/controller -run TestNative
func TestNativePairedTools(t *testing.T) {
	if os.Getenv("MIYA_PAIRED_CLI_TEST") != "1" {
		t.Skip("set MIYA_PAIRED_CLI_TEST to exercise installed CLIs")
	}
	for _, id := range []string{catalog.Codex, catalog.Claude, catalog.Pi} {
		t.Run(id, func(t *testing.T) {
			binary, err := exec.LookPath(catalog.For(id).Command)
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("MIYA_ISOLATED_DIR", filepath.Join(home, "miya"))
			model := "claude-sonnet-4-5"
			if id == catalog.Codex {
				model = "gpt-5.4"
			}
			provider := &pairedFixtureProvider{t: t, agent: id, model: model}
			s := httptest.NewServer(provider)
			defer s.Close()
			env := []string{
				"HOME=" + home, "PATH=" + os.Getenv("PATH"), "CODEX_HOME=" + filepath.Join(home, "codex"),
				"CLAUDE_CONFIG_DIR=" + filepath.Join(home, "claude"), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
				"ANTHROPIC_API_KEY=fixture", "ANTHROPIC_AUTH_TOKEN=", "CLAUDE_CODE_OAUTH_TOKEN=", "ANTHROPIC_BASE_URL=" + s.URL,
				"PI_CODING_AGENT_DIR=" + filepath.Join(home, "pi"), "PI_SKIP_VERSION_CHECK=1", "PI_OFFLINE=1",
				"NO_PROXY=127.0.0.1,localhost", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1",
			}
			agentHost := NewMirrorController()
			t.Cleanup(agentHost.Cancel)
			agentHost.Mirror = nil
			agentHost.AgentAccounts = map[string]bool{id: true}
			agentHost.agents = agentSwitches{id: true}
			agentHost.ClaudeEnv = env
			switch id {
			case catalog.Codex:
				t.Setenv("CODEX_BINARY", binary)
				agentHost.Providers.codex.Env = env
				agentHost.Providers.codex.Args = []string{"-c", `model_provider="fixture"`, "-c", `model_providers.fixture.name="Fixture"`, "-c", `model_providers.fixture.base_url="` + s.URL + `/v1"`, "-c", `model_providers.fixture.wire_api="responses"`, "-c", `model_providers.fixture.requires_openai_auth=false`}
				agentHost.SetModel(model)
			case catalog.Claude:
				agentHost.ClaudeBinary, agentHost.ClaudeModel = binary, model
			case catalog.Pi:
				agentHost.Pi.Binary, agentHost.Pi.Model, agentHost.Pi.Env = binary, model, env
			}
			project := newPairedProject(t, agentHost)
			if err := os.WriteFile(filepath.Join(project.Cwd, "hello.txt"), []byte("project-result-942"), 0600); err != nil {
				t.Fatal(err)
			}
			paired := project.loopback(t)
			conn, err := workspaces.ConnectAgent(t.Context(), paired.Link)
			if err != nil {
				t.Fatal(err)
			}
			var options []svcproto.AgentOption
			err = conn.Call(svcproto.AgentCatalogOp, nil, &options)
			conn.Close()
			if err != nil || len(options) != 1 || options[0].Agent != id {
				t.Fatalf("catalog: %v, %+v", err, options)
			}
			project.SelectPairedAgent(project.device, options[0])
			project.SetDraft("Please use your project tool to read hello.txt.")
			if project.SendDraft(false) == 0 {
				t.Fatal(project.LastSubmitError)
			}
			timer := time.After(45 * time.Second)
			reviews := 0
			for project.Current().Busy {
				select {
				case f := <-project.dispatch:
					f()
					if cards := project.Approvals(); len(cards) == 1 {
						reviews++
						action := interaction.Allow
						if reviews >= 3 {
							action = interaction.Decline
						}
						project.Answer(cards[0], interaction.Response{Action: action})
					}
				case <-timer:
					t.Fatal("timed out waiting for CLI")
				}
			}
			thread := project.Current()
			if thread.Status != "" || reviews != 3 || len(thread.Messages) != 6 || thread.Messages[5].Content != "verified" {
				t.Fatalf("native run failed: %s, messages=%+v", thread.Status, thread.Messages)
			}
			for i, name := range []string{workspace.Read, workspace.Write, workspace.Run, workspace.Edit} {
				m := thread.Messages[i+1]
				if m.Item == nil || m.Item.Tool != name || (m.Status == "completed") != (name != workspace.Edit) {
					t.Fatalf("unexpected project activity: %+v", m)
				}
			}
			for file, want := range map[string]string{"hello.txt": "project-result-942", "written.txt": "local-write-517"} {
				if data, err := os.ReadFile(filepath.Join(project.Cwd, file)); err != nil || string(data) != want {
					t.Fatalf("%s: %q %v", file, data, err)
				}
			}
			if agentHost.pairedWorkers.Load() != 0 {
				t.Fatal("orphaned agent worker")
			}
		})
	}
}

// Exercise the production pairing, connection and reconnect paths without
// advertising a service to the LAN or contacting a public relay.
func (p *pairedFixture) loopback(t *testing.T) workspaces.Workspace {
	t.Helper()
	testenv.LocalRelay(t)
	host, err := remote.StartAgentBridge(t.Context(), t.TempDir(), p.service.HandleAgentConn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	store := workspaces.Defaults()
	w, err := store.Remember(host.Link(), "Build Mac")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Save(); err != nil {
		t.Fatal(err)
	}
	p.device = model.AgentDevice{ID: w.ID, Name: w.Name}
	p.paired.connect = nil
	return w
}

type pairedFixtureProvider struct {
	total        atomic.Int32
	t            *testing.T
	agent, model string
}

func (p *pairedFixtureProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/messages") && !strings.HasSuffix(r.URL.Path, "/responses") {
		http.NotFound(w, r)
		return
	}
	var input struct {
		Tools []struct {
			Name string
			Type string
		}
		Model string
	}
	data, _ := io.ReadAll(r.Body)
	if json.Unmarshal(data, &input) != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	if len(input.Tools) == 0 && !strings.Contains(string(data), "hello.txt") {
		http.NotFound(w, r)
		return
	}
	step := p.total.Add(1)
	// Each simulated provider response requires the previous real tool result.
	steps := []struct{ want, tool, args string }{
		{"hello.txt", workspace.Read, `{"path":"hello.txt"}`},
		{"project-result-942", workspace.Write, `{"path":"written.txt","text":"local-write-517"}`},
		{"Wrote written.txt", workspace.Run, string(pairedReadCommand("written.txt"))},
		{"exit_code", workspace.Edit, `{"path":"hello.txt","old":"project-result-942","new":"declined"}`},
		{"The user declined this operation", "", ""},
	}
	if int(step) > len(steps) {
		http.Error(w, "fixture turn limit", http.StatusBadRequest)
		return
	}
	next := steps[step-1]
	if !strings.Contains(string(data), next.want) {
		p.t.Errorf("missing expected project result %q at step %d", next.want, step)
		http.Error(w, "unexpected result", http.StatusBadRequest)
		return
	}
	var names, want []string
	prefix := ""
	if p.agent == catalog.Claude {
		prefix = "mcp__miya_project__"
	}
	for _, tool := range input.Tools {
		names = append(names, tool.Name)
	}
	for _, tool := range workspace.Tools() {
		want = append(want, prefix+tool.Name)
	}
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		p.t.Errorf("provider tool set=%v, want %v", names, want)
	}
	complete := next.tool == ""
	p.t.Logf("local %s step %d, %d project tools, verified %q", r.URL.Path, step, len(names), next.want)
	w.Header().Set("Content-Type", "text/event-stream")
	emit := func(kind, body string) { fmt.Fprintf(w, "event: %s\ndata: {\"type\":%q,%s}\n\n", kind, kind, body) }
	if p.agent == catalog.Codex {
		id := fmt.Sprintf("resp_%d", step)
		item := fmt.Sprintf(`{"type":"function_call","name":%q,"id":"fc_%d","call_id":"call_%d","arguments":%q,"status":"completed"}`, next.tool, step, step, next.args)
		if complete {
			item = `{"type":"message","id":"msg_2","role":"assistant","content":[{"type":"output_text","text":"verified"}],"status":"completed"}`
		}
		emit("response.created", `"response":{"id":"`+id+`","status":"in_progress","output":[]}`)
		if complete {
			emit("response.output_item.added", `"output_index":0,"item":{"id":"msg_2","type":"message","role":"assistant","status":"in_progress","content":[]}`)
			emit("response.output_text.delta", `"item_id":"msg_2","output_index":0,"content_index":0,"delta":"verified"`)
		}
		emit("response.output_item.done", `"output_index":0,"item":`+item)
		emit("response.completed", `"response":{"id":"`+id+`","status":"completed","output":[`+item+`],"usage":{"input_tokens":12,"output_tokens":3,"total_tokens":15}}`)
		return
	}
	emit("message_start", fmt.Sprintf(`"message":{"id":"msg_%d","type":"message","role":"assistant","model":%q,"content":[],"stop_reason":null,"usage":{"input_tokens":12,"output_tokens":1}}`, step, p.model))
	reason := "tool_use"
	if complete {
		reason = "end_turn"
		emit("content_block_start", `"index":0,"content_block":{"type":"text","text":""}`)
		emit("content_block_delta", `"index":0,"delta":{"type":"text_delta","text":"verified"}`)
	} else {
		emit("content_block_start", fmt.Sprintf(`"index":0,"content_block":{"type":"tool_use","id":"tool_%d","name":%q,"input":{}}`, step, prefix+next.tool))
		emit("content_block_delta", fmt.Sprintf(`"index":0,"delta":{"type":"input_json_delta","partial_json":%q}`, next.args))
	}
	emit("content_block_stop", `"index":0`)
	emit("message_delta", `"delta":{"stop_reason":"`+reason+`","stop_sequence":null},"usage":{"output_tokens":3}`)
	fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
}
