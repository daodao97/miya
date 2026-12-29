// Package config is how Miya hands its MCP server to the agents it runs:
// the arguments and environment that make Codex and Claude Code start
// miya -mcp, and the tools a delegated conversation may only read.
package config

import (
	"encoding/json"
	"os"
	"strings"

	"miya/internal/processenv"
	svcproto "miya/internal/service/protocol"
)

// claudeMCPArgs give a Claude Code run the miya server; its read-only tools
// run without asking, delegate asks as any tool does.
func ClaudeArgs(cwd string) []string {
	exe, ok := Command()
	if !ok {
		return nil
	}
	exe, args := agentCommand(exe, cwd)
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"miya": map[string]any{"type": "stdio", "command": exe, "args": args}}})
	allowed := make([]string, len(ReadOnlyTools))
	for i, tool := range ReadOnlyTools {
		allowed[i] = "mcp__miya__" + tool
	}
	return []string{"--mcp-config", string(cfg), "--allowedTools", strings.Join(allowed, ",")}
}

// claudeMCPEnv lets a delegation wait for its reply.
func ClaudeEnv() []string {
	if _, ok := Command(); !ok {
		return nil
	}
	return []string{"MCP_TOOL_TIMEOUT=1500000"}
}

// codexMCPArgs give a Codex app-server the miya server, as config overrides.
func CodexArgs(cwd string) []string {
	exe, ok := Command()
	if !ok {
		return nil
	}
	exe, args := agentCommand(exe, cwd)
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = TomlString(a)
	}
	out := []string{
		"-c", "mcp_servers.miya.command=" + TomlString(exe),
		"-c", "mcp_servers.miya.args=[" + strings.Join(quoted, ",") + "]",
		"-c", "mcp_servers.miya.tool_timeout_sec=1500",
	}
	// The read-only tools run without asking, as Claude Code's --allowedTools
	// lets them; the others ask as any tool does.
	for _, tool := range ReadOnlyTools {
		out = append(out, "-c", "mcp_servers.miya.tools."+tool+".approval_mode=\"approve\"")
	}
	return out
}

func Command() (string, bool) {
	if !Enabled {
		return "", false
	}
	exe, err := os.Executable()
	return exe, err == nil
}

// ReadOnlyTools are the public miya MCP tools an agent may call without asking.
// show_ui, report_result, and miya_workspace (layout_control, update_ui,
// close_ui, follow_up) only affect sandboxed/local Miya UI, run reporting, or
// reminders and never edit workspace files or run commands.
var ReadOnlyTools = []string{
	"list_threads",
	"read_thread",
	"thread_status",
	"read_task",
	"wait_task",
	"request_desktop_control",
	"update_status",
	"report_result",
	"show_ui",
	"miya_read",
	"miya_workspace",
}

// tomlString quotes s as a TOML basic string, whose escapes JSON's are.
func TomlString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// miyaMCPEnabled is set in the background service, whose socket the miya
// MCP server reaches; agents get the server only there.
var Enabled bool

// WSL starts the Windows MCP executable through interop. Only the executable
// is translated: its -mcp arguments still address the Windows service/files.
func agentCommand(exe, cwd string) (string, []string) {
	args := []string{"-mcp", cwd, svcproto.Socket()}
	if processenv.AgentWSL() != "" {
		return "sh", append([]string{"-c", `exe=$(wslpath -a -- "$1") || exit $?; shift; exec "$exe" "$@"`, "miya-mcp", exe}, args...)
	}
	return exe, args
}

// StdioServer is the ACP representation of a local MCP server.
type StdioServer struct {
	Name    string     `json:"name"`
	Command string     `json:"command"`
	Args    []string   `json:"args"`
	Env     []StdioEnv `json:"env"`
}

type StdioEnv struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func ACPServers(cwd string) []StdioServer {
	exe, ok := Command()
	if !ok {
		return []StdioServer{}
	}
	exe, args := agentCommand(exe, cwd)
	if exe == "sh" {
		exe = "/bin/sh"
	}
	return []StdioServer{{Name: "miya", Command: exe, Args: args, Env: []StdioEnv{}}}
}
