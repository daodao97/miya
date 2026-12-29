package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"miya/internal/agent"
	"miya/internal/agent/antigravity/native"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	mcpconfig "miya/internal/mcp/config"
	"miya/internal/openui"
	"miya/internal/processenv"
)

var systemPrompt = "You are a coding assistant in Miya. Follow the user's instructions and the project's conventions. Preserve unrelated changes, verify your work, and report limitations accurately. Use the Miya MCP tools for conversation references, delegation, and memory when needed. " +
	openui.PromptHint + "\n\n" + interaction.DecisionPrompt("ask_question")

func agentPath(binary, path string) string {
	if processenv.IsWSL(binary) {
		return processenv.WSLProjectPath(path)
	}
	return path
}

func sessionParams(caps native.Capabilities, binary, cwd, id string, dirs []string, prompt bool) (native.SessionParams, error) {
	p := native.SessionParams{SessionID: id, Cwd: agentPath(binary, cwd), MCPServers: []mcpconfig.StdioServer{}}
	if prompt {
		p.MCPServers = mcpconfig.ACPServers(cwd)
		if caps.Meta.Antigravity.SystemPrompt.Append {
			p.Meta = map[string]any{"antigravity": map[string]any{"systemPrompt": map[string]string{"append": systemPrompt}}}
		}
	}
	if len(dirs) > 0 {
		if caps.Session["additionalDirectories"] == nil {
			return p, errors.New(tr("Antigravity does not support additional workspace directories."))
		}
		for _, dir := range dirs {
			p.AdditionalDirectories = append(p.AdditionalDirectories, agentPath(binary, dir))
		}
	}
	return p, nil
}

type sessionCaller interface {
	Call(context.Context, string, any, any) error
}

// The ACP fork includes the whole turn containing messageId. Only an
// output from the immediately preceding turn is a safe cut. A steer and
// the prompt it follows share a turn, so they need a fresh session.
func branchPoint(messages []model.Message, branch *model.EditBranch) string {
	if branch.SessionID == "" || branch.PromptIndex == 0 || branch.Message.TurnID == "" {
		return ""
	}
	for i, m := range slices.Backward(messages) {
		if m.Role != "user" {
			continue
		}
		if m.TurnID == "" || m.TurnID == branch.Message.TurnID {
			return ""
		}
		for _, out := range slices.Backward(messages[i+1:]) {
			if out.TurnID == m.TurnID && out.Status == "completed" {
				if id, ok := strings.CutPrefix(out.ItemID, chunkPrefix(branch.SessionID, m.TurnID, out.Role)); ok {
					return strings.TrimSpace(id)
				}
			}
		}
		break
	}
	return ""
}

func openPromptSession(ctx context.Context, c sessionCaller, caps native.Capabilities, p native.SessionParams, messages []model.Message, req *model.SendRequest) (native.Session, error) {
	branch := req.EditBranch
	if branch == nil {
		return openSession(ctx, c, caps, p, false)
	}
	if id := branchPoint(messages, branch); id != "" && caps.SupportsMessageFork() {
		fork := p
		fork.SessionID = branch.SessionID
		fork.Meta = make(map[string]any)
		maps.Copy(fork.Meta, p.Meta)
		fork.Meta["jetbrains"] = map[string]any{"air": map[string]any{
			"fork": map[string]any{"version": 1, "messageId": id},
		}}
		var s native.Session
		err := c.Call(ctx, "session/fork", fork, &s)
		if err == nil && s.ID != "" && s.ID != branch.SessionID {
			return s, nil
		}
		// A peer can reject a stale step or a missing native session.
		var rpc *native.RPCError
		if err != nil && (!errors.As(err, &rpc) || (rpc.Code != -32602 && rpc.Code != -32002 && rpc.Code != -32601)) {
			return native.Session{}, err
		}
	}
	req.UseBranchHistory()
	p.SessionID = ""
	s, err := openSession(ctx, c, caps, p, false)
	if err == nil && s.ID == branch.SessionID {
		return native.Session{}, errors.New(tr("Antigravity cannot load this session."))
	}
	return s, err
}

func openSession(ctx context.Context, c sessionCaller, caps native.Capabilities, p native.SessionParams, history bool) (native.Session, error) {
	method := "session/new"
	if p.SessionID != "" {
		switch {
		case !history && caps.Session["resume"] != nil:
			method = "session/resume"
		case caps.LoadSession || caps.Session["load"] != nil:
			method = "session/load"
		default:
			return native.Session{}, errors.New(tr("Antigravity cannot load this session."))
		}
	}
	var s native.Session
	err := c.Call(ctx, method, p, &s)
	if p.SessionID != "" {
		s.ID = p.SessionID
	}
	if err == nil && s.ID == "" {
		err = errors.New(tr("Antigravity did not return a session ID."))
	}
	return s, err
}

func closeSession(c *native.Client, caps native.Capabilities, id string) {
	if caps.Session["close"] != nil && id != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = c.Call(ctx, "session/close", map[string]string{"sessionId": id}, nil)
	}
}

type sessionObserver struct {
	mu       sync.Mutex
	updates  []native.Event
	commands chan struct{}
}

func (o *sessionObserver) handle(c *native.Client, method string, id, params json.RawMessage) {
	if len(id) != 0 {
		_ = c.Reject(id, -32601, "Unsupported client method")
		return
	}
	var e native.Event
	if method != "session/update" || json.Unmarshal(params, &e) != nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.commands != nil {
		switch e.Update.Type {
		case "available_commands_update":
			select {
			case o.commands <- struct{}{}:
			default:
			}
		case "config_option_update":
		default:
			return
		}
	}
	o.updates = append(o.updates, e)
}

func (o *sessionObserver) events() []native.Event {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]native.Event(nil), o.updates...)
}

func commandsOf(commands []native.Command) []model.ComposerChoice {
	var out []model.ComposerChoice
	for _, cmd := range commands {
		if cmd.Name != "" {
			out = append(out, model.ComposerChoice{Name: cmd.Name, Detail: cmd.Description})
		}
	}
	return out
}

// Discover lists native sessions and reads the workspace's command and model
// metadata. A metadata-only session is hidden from future imports.
func Discover(ctx context.Context, binary, cwd string) ([]native.SessionInfo, agent.SessionMetadata, error) {
	return DiscoverWithEnv(ctx, binary, cwd, "", nil)
}

// DiscoverWithEnv lists native sessions for profileID using explicit env
// overrides and isolated hidden-session markers.
func DiscoverWithEnv(ctx context.Context, binary, cwd, profileID string, env []string) ([]native.SessionInfo, agent.SessionMetadata, error) {
	o := sessionObserver{commands: make(chan struct{}, 1)}
	c, err := native.StartWithEnv(ctx, binary, cwd, env, o.handle)
	if err != nil {
		return nil, agent.SessionMetadata{}, err
	}
	defer c.Stop()
	caps, err := c.Initialize(ctx)
	if err != nil {
		return nil, agent.SessionMetadata{}, err
	}
	var sessions []native.SessionInfo
	var listErr error
	nativeCwd := agentPath(binary, cwd)
	if caps.Session["list"] != nil {
		listCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		var listed []native.SessionInfo
		listed, listErr = c.List(listCtx, nativeCwd)
		cancel()
		for _, s := range listed {
			if s.ID != "" && filepath.ToSlash(s.Cwd) == filepath.ToSlash(nativeCwd) && VisibleFor(profileID, s.ID) {
				sessions = append(sessions, s)
			}
		}
	}
	p, err := sessionParams(caps, binary, cwd, "", nil, false)
	if err != nil {
		return sessions, agent.SessionMetadata{}, err
	}
	s, err := openSession(ctx, c, caps, p, false)
	if err != nil {
		return sessions, agent.SessionMetadata{}, err
	}
	defer closeSession(c, caps, s.ID)
	if err := hideSessionFor(profileID, s.ID, false); err != nil {
		return sessions, agent.SessionMetadata{}, err
	}
	select {
	case <-o.commands:
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
	}
	meta := agent.SessionMetadata{}
	for _, e := range o.events() {
		if e.SessionID != s.ID {
			continue
		}
		switch e.Update.Type {
		case "available_commands_update":
			meta.Commands, meta.Known = commandsOf(e.Update.Commands), true
		case "config_option_update":
			s.Configs = e.Update.Configs
		}
	}
	meta.Models = modelOptions(s)
	return sessions, meta, listErr
}

// History is Miya's saved presentation when available. Imported sessions can
// replay via a short-lived ACP process without prompting or invoking MCP tools.
func History(ctx context.Context, binary, cwd, id string) ([]model.Message, error) {
	return HistoryWithEnv(ctx, binary, cwd, "", id, nil)
}

// HistoryWithEnv reads profile-isolated saved history or replays from a
// short-lived ACP subprocess launched with explicit env overrides.
func HistoryWithEnv(ctx context.Context, binary, cwd, profileID, id string, env []string) ([]model.Message, error) {
	if id == "" {
		return nil, nil
	}
	if data, err := readHistoryFor(profileID, id); err == nil {
		return data, nil
	}
	if binary == "" {
		return nil, errors.New(tr("Antigravity CLI was not found."))
	}
	o := sessionObserver{}
	c, err := native.StartWithEnv(ctx, binary, cwd, env, o.handle)
	if err != nil {
		return nil, err
	}
	defer c.Stop()
	caps, err := c.Initialize(ctx)
	if err != nil {
		return nil, err
	}
	p, err := sessionParams(caps, binary, cwd, id, nil, false)
	if err != nil {
		return nil, err
	}
	s, err := openSession(ctx, c, caps, p, true)
	if err != nil {
		return nil, err
	}
	defer closeSession(c, caps, s.ID)
	var messages []model.Message
	projection := projection{prefix: "acp-history"}
	next := 0
	for _, e := range o.events() {
		if e.SessionID == id {
			projection.apply(&messages, e.Update, 0, func() int { next++; return next })
		}
	}
	finishHistory(messages)
	return messages, nil
}

func promptError(reason string) error {
	switch reason {
	case "end_turn", "cancelled", "canceled":
		return nil
	case "waiting", "awaiting_input", "awaiting_confirmation":
		return errors.New(tr("Antigravity stopped while waiting for input. Open the execution chat to check the request."))
	case "":
		return errors.New(tr("Antigravity returned no stop reason. Check the execution chat before continuing."))
	default:
		return fmt.Errorf("%s: %s", tr("Antigravity ended the turn"), reason)
	}
}
