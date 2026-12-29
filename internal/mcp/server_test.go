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
	mcpproto "miya/internal/mcp/protocol"
)

// The public MCP catalog must be complete without importing the Controller.
// Its names and ordering are part of the established tools/list contract.
func TestStandaloneCatalogPreservesToolContract(t *testing.T) {
	want := []string{
		"list_threads",
		"read_thread",
		"thread_status",
		"start_task",
		"wait_task",
		"read_task",
		"update_status",
		"report_result",
		"show_ui",
		"request_desktop_control",
		"miya_read",
		"miya_workspace",
		"miya_automation",
		"miya_manage",
	}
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
		"request_desktop_control": true,
		"update_status":           true,
		"report_result":           true,
		"show_ui":                 true,
		"miya_workspace":          true,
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
			"{\"jsonrpc\":\"2.0\",\"id\":4,\"method\":\"resources/read\",\"params\":{\"uri\":\"miya://missing\"}}\n" +
			"{\"jsonrpc\":\"2.0\",\"id\":5,\"method\":\"resources/read\",\"params\":{\"uri\":\"miya://guide/workspace\"}}\n" +
			"{\"jsonrpc\":\"2.0\",\"id\":6,\"method\":\"resources/read\",\"params\":{\"uri\":\"miya://guide/automation\"}}\n" +
			"{\"jsonrpc\":\"2.0\",\"id\":7,\"method\":\"resources/read\",\"params\":{\"uri\":\"miya://guide/manage\"}}\n",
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
			wantURIs := []string{"miya://openui/guide", "miya://guide/workspace", "miya://guide/automation", "miya://guide/manage"}
			var gotURIs []string
			for _, res := range listRes.Resources {
				if res.MimeType != "text/markdown" {
					t.Fatalf("unexpected mimeType for %s: %q", res.URI, res.MimeType)
				}
				gotURIs = append(gotURIs, res.URI)
			}
			if !reflect.DeepEqual(gotURIs, wantURIs) {
				t.Fatalf("unexpected resources/list: got %v, want %v", gotURIs, wantURIs)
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
		case 5, 6, 7:
			var readRes struct {
				Contents []struct {
					URI  string `json:"uri"`
					Text string `json:"text"`
				} `json:"contents"`
			}
			if err := json.Unmarshal(resp.Result, &readRes); err != nil {
				t.Fatal(err)
			}
			wantNeedle := map[int]string{
				5: "layout_control",
				6: "create_automation",
				7: "panel_control",
			}[resp.ID]
			if len(readRes.Contents) != 1 || !strings.Contains(readRes.Contents[0].Text, wantNeedle) {
				t.Fatalf("unexpected guide resource %d content: %+v", resp.ID, readRes.Contents)
			}
		}
	}
	for id := 1; id <= 7; id++ {
		if !seen[id] {
			t.Fatalf("missing response for request %d", id)
		}
	}
}

func TestGatewayDispatchPreservesCallerIdentityAndLegacyAliases(t *testing.T) {
	var seen []mcpproto.Request
	srv := mcp.NewServer("/workspace", func(_ string, args, out any) error {
		req, ok := args.(mcpproto.Request)
		if !ok {
			t.Fatalf("expected mcpproto.Request, got %T", args)
		}
		seen = append(seen, req)
		switch dst := out.(type) {
		case *json.RawMessage:
			*dst = json.RawMessage(`{"ok":true}`)
		case *string:
			*dst = "ok"
		}
		return nil
	}, func(time.Duration) {})

	// 1. Gateway dispatch propagates outer CallerTool + CallerArguments while forwarding inner Tool + Arguments.
	outer := json.RawMessage(`{"action":"agent_config_read","args":{"scope":"application"}}`)
	if _, err := srv.CallTool("miya_read", outer); err != nil {
		t.Fatalf("miya_read failed: %v", err)
	}
	if len(seen) != 1 || seen[0].Tool != "agent_config_read" || seen[0].CallerTool != "miya_read" || string(seen[0].CallerArguments) != string(outer) || string(seen[0].Arguments) != `{"scope":"application"}` {
		t.Fatalf("unexpected gateway request: %+v", seen)
	}

	// 2. Omitted args on gateway normalizes inner args to {} while preserving exact outer arguments.
	outerEmpty := json.RawMessage(`{"action":"layout_read"}`)
	if _, err := srv.CallTool("miya_read", outerEmpty); err != nil {
		t.Fatalf("miya_read layout_read failed: %v", err)
	}
	if len(seen) != 2 || seen[1].Tool != "layout_read" || string(seen[1].Arguments) != `{}` || seen[1].CallerTool != "miya_read" || string(seen[1].CallerArguments) != string(outerEmpty) {
		t.Fatalf("unexpected normalized gateway request: %+v", seen[1])
	}

	// 3. Cross-gateway escalation must be rejected (write action via read-only gateway).
	if _, err := srv.CallTool("miya_read", json.RawMessage(`{"action":"create_automation","args":{"name":"x","instructions":"y"}}`)); err == nil || !strings.Contains(err.Error(), "Unsupported action") {
		t.Fatalf("read gateway allowed write action: %v", err)
	}
	if _, err := srv.CallTool("miya_workspace", json.RawMessage(`{"action":"panel_control","args":{"action":"open"}}`)); err == nil || !strings.Contains(err.Error(), "Unsupported action") {
		t.Fatalf("workspace gateway allowed panel_control: %v", err)
	}

	// 4. Inner strict additionalProperties validation still runs and hints at the guide resource.
	if _, err := srv.CallTool("miya_read", json.RawMessage(`{"action":"agent_config_read","args":{"bogus":1}}`)); err == nil || !strings.Contains(err.Error(), "Unknown argument: bogus") || !strings.Contains(err.Error(), "miya://guide/workspace") {
		t.Fatalf("expected strict validation + guide pointer, got: %v", err)
	}

	// 5. Legacy direct tool aliases remain callable on tools/call with empty CallerTool.
	if _, err := srv.CallTool("layout_control", json.RawMessage(`{"action":"single"}`)); err != nil {
		t.Fatalf("legacy layout_control failed: %v", err)
	}
	last := seen[len(seen)-1]
	if last.Tool != "layout_control" || last.CallerTool != "" || string(last.Arguments) != `{"action":"single"}` {
		t.Fatalf("unexpected legacy call request: %+v", last)
	}
}

// Phase 3 CI guardrail: keep the upfront MCP tools/list + instructions footprint
// strictly bounded so agent context stays lean as Miya adds capabilities.
func TestToolCatalogContextBudget(t *testing.T) {
	var output bytes.Buffer
	input := strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\"}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}\n")
	if err := mcp.Serve(input, &output, "/workspace", func(string, any, any) error { return errors.New("unexpected rpc") }, func(time.Duration) {}); err != nil {
		t.Fatal(err)
	}
	var instructionsBytes int
	var toolsBytes int
	var toolCount int
	dec := json.NewDecoder(&output)
	for dec.More() {
		var resp struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if err := dec.Decode(&resp); err != nil {
			t.Fatal(err)
		}
		switch resp.ID {
		case 1:
			var initRes struct {
				Instructions string `json:"instructions"`
			}
			if err := json.Unmarshal(resp.Result, &initRes); err != nil {
				t.Fatal(err)
			}
			instructionsBytes = len(initRes.Instructions)
		case 2:
			toolsBytes = len(resp.Result)
			var listRes struct {
				Tools []json.RawMessage `json:"tools"`
			}
			if err := json.Unmarshal(resp.Result, &listRes); err != nil {
				t.Fatal(err)
			}
			toolCount = len(listRes.Tools)
			for _, raw := range listRes.Tools {
				if len(raw) > 2500 {
					var meta struct {
						Name string `json:"name"`
					}
					_ = json.Unmarshal(raw, &meta)
					t.Errorf("tool %q schema is %d bytes (limit 2500 bytes); move verbose docs to a guide resource/skill", meta.Name, len(raw))
				}
			}
		}
	}
	total := toolsBytes + instructionsBytes
	t.Logf("MCP upfront catalog budget: %d tools, tools/list=%d B, instructions=%d B, total=%d B (~%d tokens)", toolCount, toolsBytes, instructionsBytes, total, total/4)
	if toolCount > 15 {
		t.Errorf("tools/list count = %d, exceeds budget of 15 tools", toolCount)
	}
	if toolsBytes > 14*1024 {
		t.Errorf("tools/list serialized size = %d B, exceeds budget of %d B", toolsBytes, 14*1024)
	}
	if total > 16*1024 {
		t.Errorf("tools/list + instructions = %d B, exceeds budget of %d B", total, 16*1024)
	}
}
