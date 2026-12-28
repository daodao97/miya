package protocol

import (
	"context"
	"encoding/json"

	"miya/internal/agent"
)

// These operations are separate from submit. A server without support must
// reject them rather than silently start the agent in its own project.
const (
	AgentOnlyMessage = "This code shares agents only. Use it in Paired computers."
	PairedSubmitOp   = "pairedSubmit"
	AgentHelloOp     = "agentHello"
	AgentCatalogOp   = "agentCatalog"
	AgentTurnOp      = "agentTurn"
	AgentToolReplyOp = "agentToolReply"
)

// AgentOption is deliberately smaller than State: no launch settings, home
// directories, projects, connection URLs, or provider credentials.
type AgentOption struct {
	Agent       string              `json:"agent"`
	ProfileID   string              `json:"profileId"`
	ProfileName string              `json:"profileName,omitempty"`
	Model       string              `json:"model,omitempty"`
	Effort      string              `json:"effort,omitempty"`
	Models      []agent.ModelOption `json:"models,omitempty"`
	Efforts     []string            `json:"efforts,omitempty"`
}

// Each turn gets a fresh, dedicated paired connection. The workspace root
// is never a parameter in either direction.
type AgentTurn struct {
	Agent     string `json:"agent"`
	ProfileID string `json:"profileId"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
	Input     string `json:"input"`
}

type AgentEvent struct {
	Delta string         `json:"delta,omitempty"`
	Call  *WorkspaceCall `json:"call,omitempty"`
}

type WorkspaceCall struct {
	ID        uint64          `json:"id"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

type AgentToolResult struct {
	ID     uint64 `json:"id"`
	Text   string `json:"text"`
	Failed bool   `json:"failed,omitempty"`
}

// AgentStream is created by the paired transport only. A tool request is
// delivered exclusively to the caller of this turn, never to subscribers.
type AgentStream interface {
	Text(string) error
	Tool(context.Context, string, json.RawMessage) (string, error)
}
