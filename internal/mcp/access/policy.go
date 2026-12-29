package access

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"

	"miya/internal/interaction"
)

var ComputerUseAccessPrompt = regexp.MustCompile(`^Allow Computer Use to use "([^"\r\n]+)"\?$`)

// MiyaToolPrompt is how Codex asks before a tool of the miya MCP server runs.
var MiyaToolPrompt = regexp.MustCompile(`^Allow the miya MCP server to run tool "([^"\r\n]+)"\?$`)

// MCPToolPrompt is how Codex asks before a tool of any MCP server runs.
var MCPToolPrompt = regexp.MustCompile(`^Allow the ([^"\r\n]+) MCP server to run tool "([^"\r\n]+)"\?$`)

// MiyaTool is the miya tool a, a Codex form, asks to run, when it is that
// question.
func MiyaTool(a interaction.Request) (string, bool) {
	if a.Method != "mcpServer/elicitation/request" || a.ServerName != "miya" || (a.Mode != "" && a.Mode != "form") {
		return "", false
	}
	m := MiyaToolPrompt.FindStringSubmatch(a.Message)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// ToolApproval reports whether a is a fieldless Codex elicitation asking to
// run a tool on an MCP server (for example `Allow the miya MCP server to run
// tool "start_task"?`). Forms with input fields and URL auth prompts return
// false so they always wait for the person.
func ToolApproval(a interaction.Request) (server, tool string, ok bool) {
	if a.Method != "mcpServer/elicitation/request" || (a.Mode != "" && a.Mode != "form") {
		return "", "", false
	}
	m := MCPToolPrompt.FindStringSubmatch(a.Message)
	if m == nil {
		return "", "", false
	}
	if a.ServerName != "" && a.ServerName != m[1] {
		return "", "", false
	}
	if !emptyFormSchema(a.RequestedSchema) {
		return "", "", false
	}
	return m[1], m[2], true
}

func emptyFormSchema(raw json.RawMessage) bool {
	if len(bytes.TrimSpace(raw)) == 0 {
		return true
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(raw, &schema) != nil || len(schema.Properties) != 0 {
		return false
	}
	return interaction.ValidateForm(raw, map[string]any{}) == nil
}

func Accepted() map[string]any {
	return map[string]any{"action": "accept", "content": map[string]any{}}
}

func Key(a interaction.Request) string {
	var schema any
	_ = json.Unmarshal(a.RequestedSchema, &schema)
	canonical, _ := json.Marshal(schema)
	data, _ := json.Marshal([]string{a.ThreadID, a.ServerName, a.Message, string(canonical)})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Known application-access prompts and fieldless MCP tool confirmations support
// a conversation-lifetime grant. General MCP forms with inputs and browser
// authentication still require a separate response.
func Rememberable(a interaction.Request) bool {
	if a.Method != "mcpServer/elicitation/request" || a.ThreadID == "" || (a.Mode != "" && a.Mode != "form") {
		return false
	}
	if a.ServerName != "" {
		if server, tool, ok := ToolApproval(a); ok {
			// Multiplexed Miya gateways bundle heterogeneous actions of widely
			// varying risk under a single outer tool name; remembering one
			// confirmation would permanently grant every action in that gateway.
			if server == "miya" && (tool == "miya_manage" || tool == "miya_automation") {
				return false
			}
			return true
		}
	}
	if a.ServerName != "cua_repl" || !ComputerUseAccessPrompt.MatchString(a.Message) {
		return false
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(a.RequestedSchema, &schema) != nil || len(schema.Properties) != 0 {
		return false
	}
	return interaction.ValidateForm(a.RequestedSchema, map[string]any{}) == nil
}
