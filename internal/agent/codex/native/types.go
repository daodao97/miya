package codex

import (
	"encoding/json"
	"fmt"
	"strings"

	tokenusage "miya/internal/chat/usage"
	"miya/internal/interaction"
)

type Model struct {
	ID                        string `json:"id"`
	Model                     string `json:"model"`
	DisplayName               string `json:"displayName"`
	IsDefault                 bool   `json:"isDefault"`
	DefaultReasoningEffort    string `json:"defaultReasoningEffort"`
	SupportedReasoningEfforts []struct {
		ReasoningEffort string `json:"reasoningEffort"`
	} `json:"supportedReasoningEfforts"`
}
type AsyncQuestion struct {
	Title   string   `json:"title"`
	Options []string `json:"options"`
}

type Item struct {
	Delivery          string          `json:"delivery,omitempty"`
	Questions         []AsyncQuestion `json:"questions,omitempty"`
	Cwd               string          `json:"cwd"`
	ProcessID         string          `json:"processId"`
	ID                string          `json:"id"`
	Type              string          `json:"type"`
	Text              string          `json:"text"`
	Phase             string          `json:"phase,omitempty"`
	Content           json.RawMessage `json:"content"`
	Summary           []string        `json:"summary"`
	Server            string          `json:"server"`
	Tool              string          `json:"tool"`
	Query             string          `json:"query"`
	Path              string          `json:"path"`
	SavedPath         string          `json:"savedPath"`
	Review            string          `json:"review"`
	Arguments         json.RawMessage `json:"arguments"`
	Result            json.RawMessage `json:"result"`
	ToolError         json.RawMessage `json:"error"`
	AgentsStates      json.RawMessage `json:"agentsStates"`
	ReceiverThreadIDs []string        `json:"receiverThreadIds"`
	Prompt            string          `json:"prompt"`
	AgentPath         string          `json:"agentPath"`
	AgentThreadID     string          `json:"agentThreadId"`
	Kind              string          `json:"kind"`
	Output            json.RawMessage `json:"output"`
	Failure           json.RawMessage `json:"failure"`
	DurationMS        int64           `json:"durationMs"`
	ExitCode          *int            `json:"exitCode"`

	CommandActions []struct {
		Type  string `json:"type"`
		Name  string `json:"name"`
		Path  string `json:"path"`
		Query string `json:"query"`
	} `json:"commandActions"`
	Command          string `json:"command"`
	Status           string `json:"status"`
	AggregatedOutput string `json:"aggregatedOutput"`
	Changes          []struct {
		Path string `json:"path"`
		Diff string `json:"diff"`
	} `json:"changes"`
}
type TurnError struct {
	Message           string          `json:"message"`
	AdditionalDetails string          `json:"additionalDetails,omitempty"`
	CodexErrorInfo    json.RawMessage `json:"codexErrorInfo,omitempty"`
}

// Text returns a single-line human-readable summary combining message,
// additionalDetails, and codexErrorInfo without duplicating identical text.
func (e *TurnError) Text() string {
	if e == nil {
		return ""
	}
	out := strings.TrimSpace(e.Message)
	if details := strings.TrimSpace(e.AdditionalDetails); details != "" {
		if out == "" {
			out = details
		} else if !strings.Contains(strings.ToLower(out), strings.ToLower(details)) {
			out += " · " + details
		}
	}
	if info := formatCodexErrorInfo(e.CodexErrorInfo); info != "" {
		if out == "" {
			out = info
		} else if !strings.Contains(strings.ToLower(out), strings.ToLower(info)) {
			out += " (" + info + ")"
		}
	}
	return out
}

func formatCodexErrorInfo(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var code string
	if json.Unmarshal(raw, &code) == nil {
		code = strings.TrimSpace(code)
		if code == "" || code == "other" {
			return ""
		}
		return code
	}
	var obj map[string]struct {
		HTTPStatusCode *int `json:"httpStatusCode"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		for k, v := range obj {
			if v.HTTPStatusCode != nil && *v.HTTPStatusCode > 0 {
				return fmt.Sprintf("HTTP %d · %s", *v.HTTPStatusCode, k)
			}
			if k != "" && k != "other" {
				return k
			}
		}
	}
	return ""
}

type Turn struct {
	ID          string     `json:"id"`
	Status      string     `json:"status"`
	Items       []Item     `json:"items"`
	StartedAt   int64      `json:"startedAt"`
	CompletedAt int64      `json:"completedAt"`
	DurationMS  *int64     `json:"durationMs"`
	Error       *TurnError `json:"error"`
}
type Thread struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Preview   string `json:"preview"`
	Cwd       string `json:"cwd"`
	UpdatedAt int64  `json:"updatedAt"`
	Turns     []Turn `json:"turns"`
}
type ThreadResponse struct {
	Thread Thread `json:"thread"`
	Model  string `json:"model"`
	// Sandbox and ApprovalPolicy are what the app-server applied to the
	// thread, after the person's config and any managed requirements.
	Sandbox           json.RawMessage `json:"sandbox"`
	ApprovalPolicy    json.RawMessage `json:"approvalPolicy"`
	DisabledPluginIDs json.RawMessage `json:"disabledPluginIds"`
}
type PlanStep struct {
	Step   string `json:"step"`
	Status string `json:"status"`
}
type Event struct {
	Goal        *Goal           `json:"goal"`
	RequestID   json.RawMessage `json:"requestId"`
	Diff        string          `json:"diff"`
	Explanation string          `json:"explanation"`
	Plan        []PlanStep      `json:"plan"`
	TokenUsage  *TokenUsage     `json:"tokenUsage"`

	ThreadID  string     `json:"threadId"`
	Name      string     `json:"name"`
	TurnID    string     `json:"turnId"`
	ItemID    string     `json:"itemId"`
	Delta     string     `json:"delta"`
	Item      Item       `json:"item"`
	Turn      Turn       `json:"turn"`
	Error     *TurnError `json:"error"`
	WillRetry bool       `json:"willRetry"`
}

// Goal is persisted and scheduled by the Codex app-server.
type Goal struct {
	ThreadID        string `json:"threadId"`
	Objective       string `json:"objective"`
	Status          string `json:"status"`
	TokenBudget     *int64 `json:"tokenBudget"`
	TokensUsed      int64  `json:"tokensUsed"`
	TimeUsedSeconds int64  `json:"timeUsedSeconds"`
}

type GoalResponse struct {
	Goal *Goal `json:"goal"`
}

// Approval and Question keep the established native client API and wire shape.
// Interaction data belongs to the shared contract used by every adapter.
type Approval = interaction.Request
type Question = interaction.Question

type TokenUsage = tokenusage.Usage
type TokenBreakdown = tokenusage.Breakdown
