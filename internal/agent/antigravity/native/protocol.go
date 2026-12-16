package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	mcpconfig "miya/internal/mcp/config"
)

type Capabilities struct {
	AgentVersion string `json:"-"`
	LoadSession  bool   `json:"loadSession"`
	Prompt       struct {
		Image bool `json:"image"`
	} `json:"promptCapabilities"`
	Session map[string]json.RawMessage `json:"sessionCapabilities"`
	Meta    struct {
		Antigravity struct {
			Tier         bool `json:"tier"`
			SystemPrompt struct {
				Append bool `json:"append"`
			} `json:"systemPrompt"`
		} `json:"antigravity"`
	} `json:"_meta"`
}

// agy 1.5.23–1.5.27 advertised fork but ignored the message cut point
// and copied the entire conversation, including the prompt being edited.
func (c Capabilities) SupportsMessageFork() bool {
	return c.Session["fork"] != nil && semver.Compare("v"+strings.TrimPrefix(c.AgentVersion, "v"), "v1.5.28") >= 0
}

func (c *Client) Initialize(ctx context.Context) (Capabilities, error) {
	var result struct {
		Version int          `json:"protocolVersion"`
		Caps    Capabilities `json:"agentCapabilities"`
		Agent   struct {
			Version string `json:"version"`
		} `json:"agentInfo"`
	}
	err := c.Call(ctx, "initialize", map[string]any{
		"protocolVersion": 1, "clientCapabilities": map[string]any{"elicitation": map[string]any{"form": struct{}{}}},
		"clientInfo": map[string]string{"name": "Miya", "version": "1"},
	}, &result)
	if err == nil && result.Version != 1 {
		err = fmt.Errorf("unsupported ACP protocol version %d", result.Version)
	}
	result.Caps.AgentVersion = result.Agent.Version
	return result.Caps, err
}

type SessionParams struct {
	SessionID             string                  `json:"sessionId,omitempty"`
	Cwd                   string                  `json:"cwd"`
	MCPServers            []mcpconfig.StdioServer `json:"mcpServers"`
	AdditionalDirectories []string                `json:"additionalDirectories,omitempty"`
	Meta                  map[string]any          `json:"_meta,omitempty"`
}

type Option struct {
	Value, Name string
	Options     []Option `json:"options"`
}

type Config struct {
	ID, Category string
	CurrentValue string
	Options      []Option
}

func (c *Config) UnmarshalJSON(data []byte) error {
	type fields Config
	wire := struct {
		*fields
		Current json.RawMessage `json:"currentValue"`
	}{fields: (*fields)(c)}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	// The adapter uses the select options. Other options may have a
	// non-string current value without invalidating the whole response.
	c.CurrentValue = ""
	_ = json.Unmarshal(wire.Current, &c.CurrentValue)
	return nil
}

// Values flattens ACP's flat and grouped select options.
func (c Config) Values() []Option {
	var values []Option
	for _, o := range c.Options {
		if len(o.Options) > 0 {
			values = append(values, o.Options...)
		} else if o.Value != "" {
			values = append(values, o)
		}
	}
	return values
}

type Session struct {
	ID      string   `json:"sessionId"`
	Configs []Config `json:"configOptions"`
	Meta    struct {
		Antigravity struct {
			Tier struct {
				Name string `json:"name"`
			} `json:"tier"`
		} `json:"antigravity"`
	} `json:"_meta"`
	Models struct {
		Current string `json:"currentModelId"`
		List    []struct {
			ID   string `json:"modelId"`
			Name string `json:"name"`
		} `json:"availableModels"`
	} `json:"models"`
	Modes struct {
		Current string                      `json:"currentModeId"`
		List    []struct{ ID, Name string } `json:"availableModes"`
	} `json:"modes"`
}

func (s Session) Config(id string) Config {
	for _, cfg := range s.Configs {
		if cfg.ID == id {
			return cfg
		}
	}
	return Config{}
}

func (c *Client) SetConfig(ctx context.Context, s *Session, id, value string) error {
	if value == "" {
		return nil
	}
	cfg := s.Config(id)
	if cfg.CurrentValue == value {
		return nil
	}
	if cfg.ID == "" && (id == "mode" && len(s.Modes.List) > 0 || id == "model" && len(s.Models.List) > 0) {
		return c.setLegacyConfig(ctx, s, id, value)
	}
	// Resume can omit configOptions in the result. ACP peers may still
	// accept configuration changes for options discovered on a new session.
	var result Session
	err := c.Call(ctx, "session/set_config_option", map[string]string{"sessionId": s.ID, "configId": id, "value": value}, &result)
	if err != nil {
		var rpc *RPCError
		if cfg.ID == "" && (id == "mode" || id == "model") &&
			errors.As(err, &rpc) && (rpc.Code == -32601 || rpc.Code == -32602) {
			return c.setLegacyConfig(ctx, s, id, value)
		}
		return err
	}
	if result.Configs != nil {
		if reported := result.Config(id).CurrentValue; reported != "" && reported != value {
			return fmt.Errorf("ACP configuration %q is %q after requesting %q", id, reported, value)
		}
		s.Configs = result.Configs
	}
	return nil
}

// SetThoughtLevel uses the options reported after setting the model. Some
// models omit thought_level, and older resume responses can omit all options.
func (c *Client) SetThoughtLevel(ctx context.Context, s *Session, value string) (string, error) {
	const id = "thought_level"
	cfg := s.Config(id)
	if value == "" || cfg.ID == "" && s.Config("model").ID != "" {
		return cfg.CurrentValue, nil
	}
	if cfg.Options != nil && !slices.ContainsFunc(cfg.Values(), func(o Option) bool { return o.Value == value }) {
		return cfg.CurrentValue, nil
	}
	if err := c.SetConfig(ctx, s, id, value); err != nil {
		var rpc *RPCError
		if errors.As(err, &rpc) && rpc.Code == -32602 && strings.HasPrefix(rpc.Message, "Thinking level ") && strings.Contains(rpc.Message, " is not offered for model ") {
			return cfg.CurrentValue, nil
		}
		return "", err
	}
	if got := s.Config(id).CurrentValue; got != "" {
		return got, nil
	}
	return value, nil
}

func (c *Client) setLegacyConfig(ctx context.Context, s *Session, id, value string) error {
	if id == "mode" {
		if s.Modes.Current != value {
			if err := c.Call(ctx, "session/set_mode", map[string]string{"sessionId": s.ID, "modeId": value}, nil); err != nil {
				return err
			}
			s.Modes.Current = value
		}
		return nil
	}
	if s.Models.Current != value {
		if err := c.Call(ctx, "session/set_model", map[string]string{"sessionId": s.ID, "modelId": value}, nil); err != nil {
			return err
		}
		s.Models.Current = value
	}
	return nil
}

type SessionInfo struct {
	ID        string    `json:"sessionId"`
	Cwd       string    `json:"cwd"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (c *Client) List(ctx context.Context, cwd string) ([]SessionInfo, error) {
	var sessions []SessionInfo
	cursor := ""
	seen := map[string]bool{}
	for {
		params := map[string]string{"cwd": cwd}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page struct {
			Sessions   []SessionInfo `json:"sessions"`
			NextCursor string        `json:"nextCursor"`
		}
		if err := c.Call(ctx, "session/list", params, &page); err != nil {
			return sessions, err
		}
		sessions = append(sessions, page.Sessions...)
		cursor = page.NextCursor
		if cursor == "" {
			return sessions, nil
		}
		if seen[cursor] {
			return sessions, fmt.Errorf("ACP session list repeated a cursor")
		}
		seen[cursor] = true
	}
}

type Content struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	MimeType string    `json:"mimeType,omitempty"`
	Data     string    `json:"data,omitempty"`
	Content  *Content  `json:"content,omitempty"`
	Resource *Resource `json:"resource,omitempty"`
	Path     string    `json:"path,omitempty"`
	OldText  *string   `json:"oldText,omitempty"`
	NewText  string    `json:"newText,omitempty"`
}

type Resource struct {
	URI, Text string
}

type Command struct{ Name, Description string }
type PlanEntry struct{ Content, Status string }

type TokenUsage struct {
	InputTokens      int `json:"inputTokens,omitempty"`
	OutputTokens     int `json:"outputTokens,omitempty"`
	ThoughtTokens    int `json:"thoughtTokens,omitempty"`
	TotalTokens      int `json:"totalTokens,omitempty"`
	CachedReadTokens int `json:"cachedReadTokens,omitempty"`
}

type ToolCall struct {
	ID        string                  `json:"toolCallId"`
	Name      string                  `json:"name,omitempty"`
	Args      json.RawMessage         `json:"args,omitempty"`
	Title     string                  `json:"title"`
	Kind      string                  `json:"kind"`
	Status    string                  `json:"status"`
	Content   []Content               `json:"content"`
	RawInput  json.RawMessage         `json:"rawInput"`
	RawOutput json.RawMessage         `json:"rawOutput"`
	Locations []struct{ Path string } `json:"locations"`
}

type Update struct {
	Type          string      `json:"sessionUpdate"`
	Content       Content     `json:"content"`
	Commands      []Command   `json:"availableCommands"`
	Configs       []Config    `json:"configOptions"`
	Entries       []PlanEntry `json:"entries"`
	MessageID     string      `json:"messageId"`
	Used          int         `json:"used,omitempty"`
	Size          int         `json:"size,omitempty"`
	OutputTokens  int         `json:"outputTokens,omitempty"`
	ThoughtTokens int         `json:"thoughtTokens,omitempty"`
	TotalTokens   int         `json:"totalTokens,omitempty"`
	Usage         *TokenUsage `json:"usage,omitempty"`
	ToolCall
}

// Update uses separate content shapes for message chunks and tool updates.
func (u *Update) UnmarshalJSON(data []byte) error {
	type fields Update
	var wire struct {
		*fields
		Content json.RawMessage `json:"content"`
	}
	wire.fields = (*fields)(u)
	if err := json.Unmarshal(data, &wire); err != nil || len(wire.Content) == 0 {
		return err
	}
	if u.Type == "tool_call" || u.Type == "tool_call_update" {
		return json.Unmarshal(wire.Content, &u.ToolCall.Content)
	}
	return json.Unmarshal(wire.Content, &u.Content)
}

type Event struct {
	SessionID string `json:"sessionId"`
	Update    Update `json:"update"`
}

type Permission struct {
	SessionID string   `json:"sessionId"`
	ToolCall  ToolCall `json:"toolCall"`
	Options   []struct {
		ID   string `json:"optionId"`
		Kind string `json:"kind"`
	} `json:"options"`
}

func (p Permission) Outcome(kind string) map[string]map[string]string {
	outcome := map[string]string{"outcome": "cancelled"}
	for _, option := range p.Options {
		if kind != "" && option.Kind == kind && option.ID != "" {
			outcome = map[string]string{"outcome": "selected", "optionId": option.ID}
			break
		}
	}
	return map[string]map[string]string{"outcome": outcome}
}

func (c *Client) Prompt(ctx context.Context, sessionID string, prompt []Content, sent func()) (string, error) {
	var result struct{ StopReason string }
	err := c.call(ctx, "session/prompt", map[string]any{"sessionId": sessionID, "prompt": prompt}, &result, sent)
	return result.StopReason, err
}
