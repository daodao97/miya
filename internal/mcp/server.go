// Package mcp is the MCP server the -mcp process runs for an agent: it
// answers JSON-RPC on stdio and reaches the background service for each tool.
// Features add their tools with Register.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"miya/internal/automation"
	"miya/internal/chat/model"
	"miya/internal/chat/subagent"
	dg "miya/internal/delegation"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/statecard"
	"miya/internal/textutil"
)

const protocolVersion = "2025-06-18"

const instructions = "Miya runs coding-agent conversations and natively renders ```openui blocks (OpenUI Lang 1.0; read MCP resource miya://openui/guide or skill miya-ui) and show_ui sandboxed HTML/Canvas pages. " +
	"Proactively include a compact ```openui block for KPI summaries, charts, comparisons, calculators, Svg diagrams, checklists, or forms (even alongside exported files); use plain Markdown for prose/code and show_ui for custom HTML/Canvas animations. " +
	"Core tools: list_threads, read_thread, thread_status, start_task, wait_task, read_task, update_status, report_result, show_ui, request_desktop_control. " +
	"Other Miya tools are grouped under 4 thin gateways (read MCP resources miya://guide/workspace, miya://guide/automation, miya://guide/manage or skills miya-workspace, miya-automation, miya-manage for exact args): " +
	"miya_read (list_agents, list_tasks, list_projects, list_bots, list_automations, runtime_info, search_memory, agent_config_read, panel_read, layout_read), " +
	"miya_workspace (layout_control, update_ui, close_ui, follow_up), " +
	"miya_automation (create_automation, update_automation, wake_automation), " +
	"miya_manage (tell_task, send_thread, cancel_task, watch_task, unwatch_task, resolve_task, delegate, remember, forget_memory, panel_control, agent_config_update, bot_rule, bot_memory_forget, remote_work). " +
	"Delegation: use miya_read(action=\"list_agents\") and start_task with a unique request_id; completion resumes this conversation by default (notify=none only for record-only work). While waiting, poll wait_task and inspect progress; on completion read_task and continue; if collected in the same turn, call miya_manage(action=\"unwatch_task\"). Structured #[Agent](miya-agent://...) tags in the current request select delegation targets; @conversation refs supply context only. " +
	"Call update_status before ending a turn that changed work state. For manual login/OAuth/CAPTCHA on the paired Mac, call request_desktop_control with window_app/window_title when known; never request passwords in chat."

var allTools = []mcpproto.Tool{
	{Name: "request_desktop_control", Description: "Ask the person to take over the target authorization window on the paired Mac from this conversation, for login or other manual UI steps. Shows a phone takeover card and waits up to 10 minutes for explicit completion. The phone previews only the target window; tap it to enter control. Supply window_app and window_title when known to identify a password or authorization dialog. Never put passwords in reason or arguments. This tool never grants OS permissions.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"window_app": map[string]any{"type": "string", "maxLength": 256, "description": "Visible application name or bundle ID owning the authorization dialog"}, "window_title": map[string]any{"type": "string", "maxLength": 1000, "description": "Distinctive part of the authorization window title; ambiguous matches require user selection"}, "reason": map[string]any{"type": "string", "minLength": 1, "maxLength": 2000, "description": "The visible app/page and what the person should do; do not include credentials"}}, "required": []string{"reason"}}, Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "openWorldHint": false}},
	{Name: "runtime_info", Description: "Read this conversation's verified background tasks, OS processes and listening services. Native task identifiers are not OS PIDs; unknown observations are explicit.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{}}, Annotations: mcpproto.ReadOnly},
	{Name: "list_threads", Description: "List the other conversations of this workspace in Miya (or of a registered project when called by a Bot): session link, title, agent, whether each is running and, where its agent wrote one, a line of its state card.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"project": map[string]any{"type": "string", "description": "Optional registered project path from miya_read(action=\"list_projects\") (for Bot conversations inspecting another project)."},
		}}, Annotations: mcpproto.ReadOnly},
	{Name: "read_thread", Description: "Read a conversation's context: its first and latest requests, latest conclusions, changed files and sub-agents.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"id": map[string]any{"type": "string", "description": "Full miya:// session link from list_threads"},
		}, "required": []string{"id"}}, Annotations: mcpproto.ReadOnly},
	{Name: "thread_status", Description: "Tell whether a conversation is running, its state card when it has one and its latest reply; optionally wait for it to finish.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"id":           map[string]any{"type": "string", "description": "Full miya:// session link"},
			"wait_seconds": map[string]any{"type": "integer", "minimum": 0, "maximum": 1200, "description": "Wait up to this long for it to finish (default 0)"},
		}, "required": []string{"id"}}, Annotations: mcpproto.ReadOnly},
	{Name: "delegate", Description: "Hand a self-contained task to another agent: a new conversation, or an existing one by its session link. " +
		"A new conversation runs with full permission and never waits on an approval; an existing one keeps its own permission choice. " +
		"Waits up to wait_seconds (default 300) for its reply, then returns its status; use thread_status to follow it later.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"task":            map[string]any{"type": "string", "description": "What to do, with everything the other agent needs"},
			"agent":           map[string]any{"type": "string", "enum": model.Backends, "description": "Agent for a new conversation (default: this conversation's)"},
			"profile_id":      map[string]any{"type": "string", "description": "Optional profile ID from miya_read(action=\"list_agents\") profiles list for a new conversation (default: the agent's default profile)"},
			"model":           map[string]any{"type": "string", "description": "An exact model choice from miya_read(action=\"list_agents\") (default: the agent's current choice)"},
			"effort":          map[string]any{"type": "string", "description": "An exact thinking choice from miya_read(action=\"list_agents\") (default: the agent's current choice)"},
			"thread_id":       map[string]any{"type": "string", "description": "Full miya:// session link of an existing conversation"},
			"include_context": map[string]any{"type": "boolean", "description": "Attach this conversation's context (default true)"},
			"wait_seconds":    map[string]any{"type": "integer", "minimum": 0, "maximum": 1200, "description": "Wait up to this long for the reply (default 300)"},
		}, "required": []string{"task"}}, Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": true, "openWorldHint": false}},
}

type Server struct {
	cancelableCall func(context.Context, string, any, any) error
	workspace      string
	call           func(op string, args, out any) error
	sleep          func(time.Duration)
	ctx            context.Context // lifetime of this MCP request
	callerTool     string          // outer gateway tool name when dispatched via a gateway
	callerArgs     json.RawMessage // outer gateway raw JSON arguments
}

// NewServer serves workspace, reaching the service through call; sleep
// waits between polls of requests without a context.
func NewServer(workspace string, call func(op string, args, out any) error, sleep func(time.Duration)) *Server {
	return &Server{workspace: workspace, call: call, sleep: sleep}
}

// Serve answers newline-delimited JSON-RPC requests from r on w until r
// ends; requests run concurrently, as a delegation may wait for minutes.
func Serve(r io.Reader, w io.Writer, workspace string, call func(op string, args, out any) error, sleep func(time.Duration)) error {
	s := NewServer(workspace, call, sleep)
	return s.serve(r, w)
}

func (s *Server) serve(r io.Reader, w io.Writer) error {
	ctx, cancelAll := context.WithCancel(context.Background())
	defer cancelAll()
	var pendingMu sync.Mutex
	pending := map[string]context.CancelFunc{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	enc := json.NewEncoder(w)
	write := func(v any) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(v)
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(line, &req) != nil {
			write(map[string]any{"jsonrpc": "2.0", "id": nil, "error": mcpproto.Error{Code: -32700, Message: "parse error"}})
			continue
		}
		if req.Method == "notifications/cancelled" {
			var params struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			if json.Unmarshal(req.Params, &params) == nil {
				pendingMu.Lock()
				if cancel := pending[string(bytes.TrimSpace(params.RequestID))]; cancel != nil {
					cancel()
				}
				pendingMu.Unlock()
			}
			continue
		}
		if len(req.ID) == 0 || req.Method == "" {
			continue // a notification, or a response to nothing we asked
		}
		key := string(req.ID)
		pendingMu.Lock()
		if _, exists := pending[key]; exists {
			pendingMu.Unlock()
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": mcpproto.Error{Code: -32600, Message: "Request ID is already active"}})
			continue
		}
		requestCtx, cancelRequest := context.WithCancel(ctx)
		pending[key] = cancelRequest
		pendingMu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { cancelRequest(); pendingMu.Lock(); delete(pending, key); pendingMu.Unlock() }()
			requestServer := *s
			requestServer.ctx = requestCtx
			resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
			if result, err := requestServer.handle(req.Method, req.Params); err != nil {
				resp["error"] = err
			} else {
				resp["result"] = result
			}
			write(resp)
		}()
	}
	// EOF releases observers; accepted creation/mutation calls still finish
	// their durable work and are safe to retry with the original request ID.
	cancelAll()
	wg.Wait()
	return sc.Err()
}

// Workspace is the project the -mcp process serves.
func (s *Server) Workspace() string { return s.workspace }

func (s *Server) ObserverError() error {
	if s.ctx != nil {
		return s.ctx.Err()
	}
	return nil
}

func (s *Server) ObserverPause(delay time.Duration) error {
	if s.ctx == nil {
		s.sleep(delay)
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

func (s *Server) handle(method string, params json.RawMessage) (any, *mcpproto.Error) {
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(params, &p)
		return map[string]any{
			"protocolVersion": textutil.FirstNonEmpty(p.ProtocolVersion, protocolVersion),
			"capabilities":    map[string]any{"tools": map[string]any{}, "resources": map[string]any{}},
			"serverInfo":      map[string]any{"name": "miya", "version": "1"},
			"instructions":    instructions,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "resources/list":
		return listResources(), nil
	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		if json.Unmarshal(params, &p) != nil || strings.TrimSpace(p.URI) == "" {
			return nil, &mcpproto.Error{Code: -32602, Message: "invalid params"}
		}
		return readResource(p.URI)
	case "tools/list":
		return map[string]any{"tools": Tools()}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(params, &p) != nil {
			return nil, &mcpproto.Error{Code: -32602, Message: "invalid params"}
		}
		text, err := s.CallTool(p.Name, p.Arguments)
		if err != nil {
			return toolResult(err.Error(), true), nil
		}
		return toolResult(text, false), nil
	}
	return nil, &mcpproto.Error{Code: -32601, Message: "method not found: " + method}
}

func toolResult(text string, isError bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
}

// Handler answers the tools a feature registered.
type Handler func(s *Server, name string, raw json.RawMessage) (string, error)

var (
	// selfChecked handlers check their arguments themselves.
	selfChecked = map[string]Handler{}
	// handlers run once the arguments decode as the common ones.
	handlers = map[string]Handler{}
	// toolsByName indexes allTools by tool name for O(1) argument validation.
	toolsByName = map[string]mcpproto.Tool{}
)

func init() {
	for _, t := range allTools {
		toolsByName[t.Name] = t
	}
}

// Register lists tools in tools/list, in registration order, and has
// h answer them; without h, callTool answers them itself. An ownArgs handler
// gets the arguments before the common check.
func Register(h Handler, ownArgs bool, tools ...mcpproto.Tool) {
	for _, t := range tools {
		allTools = append(allTools, t)
		toolsByName[t.Name] = t
		switch {
		case h == nil:
		case ownArgs:
			selfChecked[t.Name] = h
		default:
			handlers[t.Name] = h
		}
	}
}

// listedToolOrder defines the canonical, compact tools/list catalog order.
// Legacy tool names consolidated under the 4 thin gateways remain registered
// in toolsByName/handlers so direct tools/call invocations stay 100% compatible.
var listedToolOrder = []string{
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

// ToolNames returns the public MCP tool names advertised by tools/list.
func ToolNames() []string {
	listed := Tools()
	names := make([]string, len(listed))
	for i, t := range listed {
		names[i] = t.Name
	}
	return names
}

func validateStrictArguments(name string, raw json.RawMessage) error {
	t, ok := toolsByName[name]
	if !ok {
		return nil
	}
	ap, ok := t.InputSchema["additionalProperties"].(bool)
	if !ok || ap {
		return nil
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return errors.New("Invalid arguments")
	}
	props, _ := t.InputSchema["properties"].(map[string]any)
	for k := range obj {
		if _, allowed := props[k]; !allowed {
			return fmt.Errorf("Unknown argument: %s", k)
		}
	}
	return nil
}

func (s *Server) CallTool(name string, raw json.RawMessage) (string, error) {
	if err := validateStrictArguments(name, raw); err != nil {
		return "", err
	}
	if h := selfChecked[name]; h != nil {
		return h(s, name, raw)
	}
	var a struct {
		WindowApp      string `json:"window_app"`
		WindowTitle    string `json:"window_title"`
		ID             string `json:"id"`
		Project        string `json:"project"`
		Reason         string `json:"reason"`
		Task           string `json:"task"`
		Agent          string `json:"agent"`
		Thread         string `json:"thread_id"`
		IncludeContext *bool  `json:"include_context"`
		WaitSeconds    *int   `json:"wait_seconds"`
	}
	if len(raw) > 0 && string(raw) != "null" && json.Unmarshal(raw, &a) != nil {
		return "", errors.New("Invalid arguments")
	}
	if h := handlers[name]; h != nil {
		return h(s, name, raw)
	}
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage(`{}`)
	}
	req := mcpproto.Request{Workspace: s.workspace, Tool: name, Arguments: raw}
	switch name {
	case "request_desktop_control":
		req.Task = a.Reason
		req.WindowApp, req.WindowTitle = a.WindowApp, a.WindowTitle
		var result string
		err := s.CallService("mcpDesktopControl", req, &result)
		return result, err
	case "runtime_info":
		var result json.RawMessage
		err := s.CallService("mcpRuntime", req, &result)
		return string(result), err
	case "report_result":
		var rep automation.Report
		if len(raw) > 0 && string(raw) != "null" && json.Unmarshal(raw, &rep) != nil {
			return "", errors.New("Invalid arguments")
		}
		req.Report = &rep
		var text string
		err := s.CallService("mcpReportResult", req, &text)
		return text, err
	case "list_threads":
		req.Project = a.Project
		var res mcpproto.ThreadsResult
		if err := s.CallService("mcpThreads", req, &res); err != nil {
			return "", err
		}
		return formatThreads(res), nil
	case "read_thread":
		req.Reference = a.ID
		if _, ok := model.ParseThreadURL(req.Reference); !ok {
			return "", errors.New("id must be a full session link")
		}
		for i := 0; ; i++ {
			var res mcpproto.ReadResult
			if err := s.CallService("mcpRead", req, &res); err != nil {
				return "", err
			}
			// An unloaded conversation loads in the service meanwhile.
			if res.Loaded {
				return res.Packet, nil
			}
			if i >= 20 {
				return "", errors.New("Failed to load session context. Try again later.")
			}
			s.sleep(500 * time.Millisecond)
		}
	case "thread_status":
		req.Reference = a.ID
		if _, ok := model.ParseThreadURL(req.Reference); !ok {
			return "", errors.New("id must be a full session link")
		}
		return s.status(req, waitFor(a.WaitSeconds, 0))
	case "delegate":
		req.Task, req.Agent, req.Reference = a.Task, a.Agent, a.Thread
		if a.Thread != "" {
			if _, ok := model.ParseThreadURL(a.Thread); !ok {
				return "", errors.New("thread_id must be a full session link")
			}
		}
		req.NoContext = a.IncludeContext != nil && !*a.IncludeContext
		var res mcpproto.DelegateResult
		if err := s.CallService("mcpDelegate", req, &res); err != nil {
			return "", err
		}
		if res.TaskID != "" {
			req.TaskID = res.TaskID
			return legacyTaskStatus(s, req, waitFor(a.WaitSeconds, 300))
		}
		out, err := s.status(mcpproto.Request{Workspace: s.workspace, Tool: name, Thread: res.Thread, Reference: res.Reference}, waitFor(a.WaitSeconds, 300))
		return fmt.Sprintf("Handed off to session %s (%s).\n", textutil.FirstNonEmpty(res.Reference, "Creating"), model.AgentName(res.Agent)) + out, err
	}
	return "", fmt.Errorf("Unknown tool %s", name)
}

// callService calls the service, again while it does not see the caller's
// tool call yet: the agent may report it just after making it.
func (s *Server) CallService(op string, args, out any) error {
	if s.callerTool != "" {
		switch req := args.(type) {
		case mcpproto.Request:
			if req.CallerTool == "" {
				req.CallerTool = s.callerTool
				req.CallerArguments = s.callerArgs
				args = req
			}
		case *mcpproto.Request:
			if req != nil && req.CallerTool == "" {
				cp := *req
				cp.CallerTool = s.callerTool
				cp.CallerArguments = s.callerArgs
				args = &cp
			}
		}
	}
	for i := 0; ; i++ {
		var err error
		if (op == mcpproto.RemoteWorkOp || op == mcpproto.UIOp) && s.cancelableCall != nil {
			err = s.cancelableCall(s.ctx, op, args, out)
		} else {
			err = s.call(op, args, out)
		}
		if err == nil || !strings.Contains(err.Error(), mcpproto.CallerUnknown) || i >= 10 {
			return err
		}
		s.sleep(200 * time.Millisecond)
	}
}

// status reports a conversation, after waiting up to wait for it to finish.
func (s *Server) status(req mcpproto.Request, wait time.Duration) (string, error) {
	const step = 2 * time.Second
	var res mcpproto.StatusResult
	for waited := time.Duration(0); ; waited += step {
		res = mcpproto.StatusResult{}
		if err := s.CallService("mcpStatus", req, &res); err != nil {
			return "", err
		}
		if res.Reference != "" {
			req.Reference = res.Reference
		}
		if !subagent.Active(res.Status) || waited >= wait {
			break
		}
		s.sleep(step)
	}
	out := fmt.Sprintf("Conversation \"%s\" (%s): %s\n%s", res.Title, model.AgentName(res.Agent), subagent.StatusLabel(res.Status), res.Reference)
	if subagent.Active(res.Status) && wait > 0 {
		out += fmt.Sprintf(". Still running after %d seconds. Use thread_status to check later.", int(wait/time.Second))
	}
	if res.Card != nil {
		out += "\n\n" + statecard.Text(*res.Card)
	}
	if res.Reply != "" {
		out += "\n\nLatest response:\n" + res.Reply
	}
	return out, nil
}

func waitFor(seconds *int, fallback int) time.Duration {
	v := fallback
	if seconds != nil {
		v = *seconds
	}
	return time.Duration(min(max(v, 0), 1200)) * time.Second
}

func formatThreads(res mcpproto.ThreadsResult) string {
	if len(res.Threads) == 0 {
		return "This workspace has no other conversations in Miya."
	}
	var b strings.Builder
	for _, t := range res.Threads {
		status := "Idle"
		if t.Status == subagent.Running {
			status = "Running"
		}
		fmt.Fprintf(&b, "\"%s\"· %s · %s\n%s\n", t.Title, model.AgentName(t.Agent), status, t.Reference)
		if t.Card != nil {
			fmt.Fprintf(&b, "State card, not verified by Miya: %s\n", statecard.Line(*t.Card))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func legacyTaskStatus(s *Server, req mcpproto.Request, wait time.Duration) (string, error) {
	deadline := time.Now().Add(wait)
	for {
		if err := s.ObserverError(); err != nil {
			return "", err
		}
		var result json.RawMessage
		if err := s.CallService("mcpLegacyTask", req, &result); err != nil {
			return "", err
		}
		var v struct {
			State      dg.State `json:"state"`
			Resolution string   `json:"resolution"`
		}
		if err := json.Unmarshal(result, &v); err != nil {
			return "", err
		}
		if dg.Terminal(v.State) || v.Resolution == dg.ResolutionAbandoned {
			return string(result), nil
		}
		if !time.Now().Before(deadline) {
			var value map[string]any
			_ = json.Unmarshal(result, &value)
			value["timed_out"] = true
			data, _ := json.Marshal(value)
			return string(data), nil
		}
		if err := s.ObserverPause(500 * time.Millisecond); err != nil {
			return "", err
		}
	}
}

// Tools are the public MCP tools returned by tools/list: the compact core
// tools followed by the thin domain gateways, plus any non-consolidated tool
// registered dynamically. Legacy consolidated tools remain callable via
// tools/call for backward compatibility.
func Tools() []mcpproto.Tool {
	listed := make([]mcpproto.Tool, 0, len(listedToolOrder))
	seen := make(map[string]bool, len(listedToolOrder))
	for _, name := range listedToolOrder {
		if t, ok := toolsByName[name]; ok {
			listed = append(listed, t)
			seen[name] = true
		}
	}
	for _, t := range allTools {
		if seen[t.Name] || hiddenLegacyTools[t.Name] {
			continue
		}
		listed = append(listed, t)
		seen[t.Name] = true
	}
	return listed
}
