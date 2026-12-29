package mcp_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"miya/internal/mcp"
	mcpconfig "miya/internal/mcp/config"
)

// The public MCP catalog must be complete without importing the Controller.
// Its names and ordering are part of the established tools/list contract.
func TestStandaloneCatalogPreservesToolContract(t *testing.T) {
	want := []string{"request_desktop_control", "runtime_info", "list_threads", "read_thread", "thread_status", "delegate", "agent_config_read", "agent_config_update", "list_automations", "create_automation", "wake_automation", "update_automation", "report_result", "list_projects", "list_bots", "bot_memory_forget", "bot_rule", "list_agents", "start_task", "tell_task", "read_task", "wait_task", "send_thread", "cancel_task", "resolve_task", "watch_task", "unwatch_task", "list_tasks", "layout_read", "layout_control", "search_memory", "remember", "forget_memory", "panel_read", "panel_control", "update_status", "follow_up", "show_ui", "update_ui", "close_ui", "remote_work"}
	var output bytes.Buffer
	input := strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\"}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}\n")
	err := mcp.Serve(input, &output, "/workspace", func(string, any, any) error { return errors.New("metadata must not contact the background service") }, func(time.Duration) {})
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&output)
	found := false
	for decoder.More() {
		var response struct {
			ID     int `json:"id"`
			Error  any `json:"error"`
			Result struct {
				Tools []struct {
					Name        string         `json:"name"`
					Annotations map[string]any `json:"annotations"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := decoder.Decode(&response); err != nil {
			t.Fatal(err)
		}
		if response.Error != nil {
			t.Fatalf("metadata failed: %+v", response.Error)
		}
		if response.ID != 2 {
			continue
		}
		found = true
		var names []string
		for _, tool := range response.Result.Tools {
			names = append(names, tool.Name)
			if value, ok := tool.Annotations["readOnlyHint"]; !ok || value == nil {
				t.Fatalf("missing access annotation for %s", tool.Name)
			}
		}
		if !reflect.DeepEqual(names, want) {
			t.Fatalf("tool catalog changed:\n got %v\nwant %v", names, want)
		}
	}
	if !found {
		t.Fatal("tools/list response missing")
	}
}

// Auto-approved MCP tools must stay aligned with the registered catalog; any
// tool without readOnlyHint=true requires an explicit allowlist entry.
func TestReadOnlyToolsMatchRegisteredCatalog(t *testing.T) {
	var output bytes.Buffer
	input := strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\"}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}\n")
	if err := mcp.Serve(input, &output, "/workspace", func(string, any, any) error { return errors.New("unexpected rpc") }, func(time.Duration) {}); err != nil {
		t.Fatal(err)
	}
	registered := map[string]bool{}
	decoder := json.NewDecoder(&output)
	for decoder.More() {
		var response struct {
			ID     int `json:"id"`
			Result struct {
				Tools []struct {
					Name        string         `json:"name"`
					Annotations map[string]any `json:"annotations"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := decoder.Decode(&response); err != nil {
			t.Fatal(err)
		}
		if response.ID == 2 {
			for _, tool := range response.Result.Tools {
				ro, _ := tool.Annotations["readOnlyHint"].(bool)
				registered[tool.Name] = ro
			}
		}
	}
	nonReadOnlyAllowlist := map[string]bool{
		"report_result":           true,
		"request_desktop_control": true,
		"update_status":           true,
		"follow_up":               true,
		"show_ui":                 true,
		"update_ui":               true,
		"close_ui":                true,
		"layout_control":          true,
	}
	for _, name := range mcpconfig.ReadOnlyTools {
		ro, ok := registered[name]
		if !ok {
			t.Errorf("mcp/config.ReadOnlyTools contains unregistered tool %q", name)
			continue
		}
		if !ro && !nonReadOnlyAllowlist[name] {
			t.Errorf("mcp/config.ReadOnlyTools auto-approves non-readonly tool %q outside allowlist", name)
		}
	}
}

// Tools declaring additionalProperties: false must reject unknown arguments at
// runtime without requiring each handler to duplicate unknown-key checks.
func TestAdditionalPropertiesFalseEnforcedAtRuntime(t *testing.T) {
	called := false
	var output bytes.Buffer
	input := strings.NewReader(
		"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\"}\n" +
			"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"agent_config_read\",\"arguments\":{\"unexpected\":true}}}\n",
	)
	err := mcp.Serve(input, &output, "/workspace", func(string, any, any) error {
		called = true
		return nil
	}, func(time.Duration) {})
	if err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("service was called despite unexpected argument on additionalProperties=false tool")
	}
	if !strings.Contains(output.String(), "Unknown argument: unexpected") {
		t.Fatalf("expected unknown argument rejection, got: %s", output.String())
	}
}

func TestAgentConfigReadNormalizesOmittedArguments(t *testing.T) {
	var gotArgs string
	var output bytes.Buffer
	input := strings.NewReader(
		"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\"}\n" +
			"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"agent_config_read\"}}\n",
	)
	err := mcp.Serve(input, &output, "/workspace", func(_ string, args, out any) error {
		raw, _ := json.Marshal(args)
		var req struct {
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(raw, &req)
		gotArgs = string(req.Arguments)
		if dst, ok := out.(*json.RawMessage); ok {
			*dst = json.RawMessage(`{"ok":true}`)
		}
		return nil
	}, func(time.Duration) {})
	if err != nil {
		t.Fatal(err)
	}
	if gotArgs != `{}` {
		t.Fatalf("omitted arguments normalized to %q, want {}", gotArgs)
	}
}

func TestOpenUIGuideResourceListedAndReadable(t *testing.T) {
	var output bytes.Buffer
	input := strings.NewReader(
		"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\"}\n" +
			"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"resources/list\"}\n" +
			"{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"resources/read\",\"params\":{\"uri\":\"miya://openui/guide\"}}\n" +
			"{\"jsonrpc\":\"2.0\",\"id\":4,\"method\":\"resources/read\",\"params\":{\"uri\":\"miya://missing\"}}\n",
	)
	err := mcp.Serve(input, &output, "/workspace", func(string, any, any) error {
		return errors.New("static MCP resources must not contact the background service")
	}, func(time.Duration) {})
	if err != nil {
		t.Fatal(err)
	}

	seen := map[int]bool{}
	dec := json.NewDecoder(&output)
	for dec.More() {
		var resp struct {
			ID    int `json:"id"`
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			Result json.RawMessage `json:"result"`
		}
		if err := dec.Decode(&resp); err != nil {
			t.Fatal(err)
		}
		seen[resp.ID] = true
		switch resp.ID {
		case 1:
			var initRes struct {
				Capabilities map[string]any `json:"capabilities"`
				Instructions string         `json:"instructions"`
			}
			if err := json.Unmarshal(resp.Result, &initRes); err != nil {
				t.Fatal(err)
			}
			if initRes.Capabilities["resources"] == nil {
				t.Fatalf("initialize did not advertise resources capability: %+v", initRes.Capabilities)
			}
			if !strings.Contains(initRes.Instructions, "miya://openui/guide") {
				t.Fatalf("instructions missing openui guide pointer: %q", initRes.Instructions)
			}
			prefix := initRes.Instructions
			if len(prefix) > 250 {
				prefix = prefix[:250]
			}
			if !strings.Contains(prefix, "openui") || !strings.Contains(prefix, "miya://openui/guide") || !strings.Contains(prefix, "show_ui") {
				t.Fatalf("openui and show_ui pointers must stay within first 250 chars for deferred MCP clients: %q", prefix)
			}
		case 2:
			var listRes struct {
				Resources []struct {
					URI      string `json:"uri"`
					MimeType string `json:"mimeType"`
				} `json:"resources"`
			}
			if err := json.Unmarshal(resp.Result, &listRes); err != nil {
				t.Fatal(err)
			}
			if len(listRes.Resources) != 1 || listRes.Resources[0].URI != "miya://openui/guide" || listRes.Resources[0].MimeType != "text/markdown" {
				t.Fatalf("unexpected resources/list: %+v", listRes.Resources)
			}
		case 3:
			var readRes struct {
				Contents []struct {
					URI  string `json:"uri"`
					Text string `json:"text"`
				} `json:"contents"`
			}
			if err := json.Unmarshal(resp.Result, &readRes); err != nil {
				t.Fatal(err)
			}
			if len(readRes.Contents) != 1 || readRes.Contents[0].URI != "miya://openui/guide" ||
				!strings.Contains(readRes.Contents[0].Text, "Chart(type, data") ||
				!strings.Contains(readRes.Contents[0].Text, "Svg(children, viewBox") ||
				!strings.Contains(readRes.Contents[0].Text, "SvgText(text, x, y") ||
				!strings.Contains(readRes.Contents[0].Text, "@ToAssistant") {
				t.Fatalf("unexpected openui guide content: %+v", readRes.Contents)
			}
		case 4:
			if resp.Error == nil || resp.Error.Code != -32002 {
				t.Fatalf("missing resource error = %+v, want -32002", resp.Error)
			}
		}
	}
	for id := 1; id <= 4; id++ {
		if !seen[id] {
			t.Fatalf("missing response for request %d", id)
		}
	}
}
