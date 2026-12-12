package antigravity

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

// TestAntigravityMCPToolAndArgumentsInvariants converts commit f58980c
// (Antigravity tool matching and delegation completion) into property tests:
//  1. mcpArguments removes "toolSummary" from any JSON object, preserves all
//     other keys/values verbatim, is idempotent, and passes non-objects or
//     invalid JSON through safely without panicking.
//  2. mcpTool matches every supported prefix (including "Run " variants) and
//     rejects empty names or names containing whitespace or '/'.
func TestAntigravityMCPToolAndArgumentsInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(20261208))

	// 1. mcpArguments properties
	keys := []string{"task", "target", "prompt", "timeout", "id", "mode"}
	for i := 0; i < 150; i++ {
		obj := map[string]any{}
		n := rng.Intn(len(keys)) + 1
		for j := 0; j < n; j++ {
			k := keys[rng.Intn(len(keys))]
			obj[k] = "val-" + k
		}
		withSummary := map[string]any{}
		for k, v := range obj {
			withSummary[k] = v
		}
		withSummary["toolSummary"] = "Running miya tool"

		raw, err := json.Marshal(withSummary)
		if err != nil {
			t.Fatal(err)
		}
		stripped := mcpArguments(raw)
		var got map[string]any
		if err := json.Unmarshal(stripped, &got); err != nil {
			t.Fatalf("stripped output is invalid JSON %q: %v", stripped, err)
		}
		if _, has := got["toolSummary"]; has {
			t.Fatalf("toolSummary survived mcpArguments: %s", stripped)
		}
		if !reflect.DeepEqual(got, obj) {
			t.Fatalf("other keys mutated:\ngot:  %#v\nwant: %#v", got, obj)
		}
		// Idempotence: applying mcpArguments again must produce identical bytes.
		twice := mcpArguments(stripped)
		if string(twice) != string(stripped) {
			t.Fatalf("mcpArguments not idempotent: %q vs %q", stripped, twice)
		}
	}

	// Malformed or non-object JSON must pass through unchanged and never panic.
	passthrough := []string{"", "null", "[]", "[1,2,3]", `"hello"`, "123", "{broken"}
	for _, s := range passthrough {
		got := mcpArguments(json.RawMessage(s))
		if string(got) != s {
			t.Fatalf("mcpArguments(%q) = %q, want unchanged", s, got)
		}
	}

	// 2. mcpTool prefix and sanitization properties
	prefixes := []string{"MCP tool: miya/", "Run mcp_miya_", "mcp_miya_", "mcp__miya__"}
	validNames := []string{"delegate", "check_status", "memory-search", "listTasks123"}
	for _, p := range prefixes {
		for _, name := range validNames {
			got, ok := mcpTool(p + name)
			if !ok || got != name {
				t.Fatalf("mcpTool(%q) = (%q, %v), want (%q, true)", p+name, got, ok, name)
			}
		}
		// Reject empty or whitespace/slash-tainted names.
		for _, bad := range []string{"", "a b", "a/b", "a\tb", "a\nb"} {
			if got, ok := mcpTool(p + bad); ok {
				t.Fatalf("mcpTool(%q) = (%q, true), want false", p+bad, got)
			}
		}
	}

	// Unrelated titles never match.
	for _, title := range []string{"", "Bash", "Run ls -la", "MCP tool: other/foo", "MCP Tool search_memory", strings.Repeat("x", 64)} {
		if got, ok := mcpTool(title); ok {
			t.Fatalf("mcpTool(%q) unexpectedly matched %q", title, got)
		}
	}

	// 3. Lazy call_mcp_tool envelope unwrapping and server isolation properties
	for i := 0; i < 100; i++ {
		inner := map[string]any{}
		n := rng.Intn(len(keys)) + 1
		for j := 0; j < n; j++ {
			k := keys[rng.Intn(len(keys))]
			inner[k] = "val-" + k
		}
		toolName := validNames[rng.Intn(len(validNames))]
		serverName := "miya"
		if i%3 == 0 {
			serverName = "external_srv"
		}
		envelope, err := json.Marshal(map[string]any{
			"ServerName": serverName,
			"ToolName":   toolName,
			"Arguments":  inner,
		})
		if err != nil {
			t.Fatal(err)
		}
		title := "MCP Tool " + toolName
		srv, gotTool, gotArgs, hasArgs, ok := mcpCall(title, title, "call_mcp_tool", envelope)
		if !ok || !hasArgs || srv != serverName || gotTool != toolName {
			t.Fatalf("mcpCall lazy = (%q, %q, hasArgs=%v, ok=%v), want (%q, %q, true, true)", srv, gotTool, hasArgs, ok, serverName, toolName)
		}
		var decoded map[string]any
		if err := json.Unmarshal(gotArgs, &decoded); err != nil || !reflect.DeepEqual(decoded, inner) {
			t.Fatalf("unwrapped lazy args = %#v (err=%v), want %#v", decoded, err, inner)
		}
	}

	// Contradictory title or non-MCP built-in tool name must never match lazyMCPCall.
	badLazy := json.RawMessage(`{"ServerName":"miya","ToolName":"search_memory","Arguments":{"query":"x"}}`)
	if _, _, _, ok := lazyMCPCall("MCP Tool other_tool", "call_mcp_tool", badLazy); ok {
		t.Fatal("lazyMCPCall accepted contradictory MCP Tool title")
	}
	if _, _, _, ok := lazyMCPCall("", "run_command", badLazy); ok {
		t.Fatal("lazyMCPCall accepted non-call_mcp_tool native tool name")
	}
}
