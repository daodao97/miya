// Package model holds the conversation data the window, the service and
// phones share: threads, messages and their parts.
package model

import (
	"encoding/json"

	tokenusage "miya/internal/chat/usage"
)

type Message struct {
	Delegations   []DelegationCard     `json:"delegations,omitempty"`
	Presentation   *MessagePresentation `json:"presentation,omitempty"`
	ExecutionID    string               `json:"executionId,omitempty"`
	ClientSendID   string               `json:"clientSendId,omitempty"`
	MemoryControl  bool                 `json:"memoryControl,omitempty"`
	MemoryTurnID  string               `json:"memoryTurnId,omitempty"`
	Memory         *MemoryNotice        `json:"memory,omitempty"`
	QuestionAnswer *QuestionAnswerCard  `json:"questionAnswer,omitempty"`
	HandoffTitle   string               `json:"handoffTitle,omitempty"`
	// From is who sent a user message the person did not write.
	From           *MessageSource `json:"from,omitempty"`
	Parts          []MessagePart  `json:"parts,omitempty"`
	Images         []string
	Attachments    []string `json:"attachments,omitempty"`
	Kind           string
	Status         string
	Item           *Activity
	DiffStats      *DiffLineStats `json:",omitempty"`
	Plan           []PlanStep
	SentAtMs       int64
	StartedAtMs    int64
	CompletedAtMs  int64
	ID             int
	Role, Content  string
	ItemID, TurnID string
	// Agents are the sub-agents the message started or reports on, as its
	// agent's adapter normalized them.
	Agents []SubAgent `json:",omitempty"`
}

// QuestionAnswerCard records the person's selections for an ask_question-style
// interaction so their choices remain visible in the conversation after submit.
type QuestionAnswerCard struct {
	Items   []QuestionAnswerItem `json:"items,omitempty"`
	Skipped bool                 `json:"skipped,omitempty"`
}

// QuestionAnswerItem holds one question and the answer(s) the person gave.
type QuestionAnswerItem struct {
	Header   string   `json:"header,omitempty"`
	Question string   `json:"question"`
	Answers  []string `json:"answers,omitempty"`
	Secret   bool     `json:"secret,omitempty"`
}

// StatusStopped is the Thread.Status every adapter writes when the person
// stops a turn. Status is stored untranslated and translated when shown, so
// compare against this value, never against tr("Stopped").
const StatusStopped = "Stopped"

// StoppedByUser reports whether the last turn ended because the person
// stopped it.
func (t Thread) StoppedByUser() bool { return t.Status == StatusStopped }

// ProfileSession records one agent profile's native session and how many
// messages in Thread.Messages it has already seen, so a conversation can
// switch between agents or profiles and hand off unseen context.
type ProfileSession struct {
	Agent     string `json:"agent"`
	ProfileID string `json:"profileId"`
	ServerID  string `json:"serverId,omitempty"`
	SeenCount int    `json:"seenCount,omitempty"`
}

// AgentConfig overrides model choices for ordinary turns of one conversation.
type AgentConfig struct {
	Set    bool   `json:"set"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// AgentDevice identifies the paired runtime. Its link, account configuration
// and native session IDs never belong to the project or its conversation.
// The zero value is an ordinary conversation on the project computer.
type AgentDevice struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ProfileID   string `json:"profileId"`
	ProfileName string `json:"profileName,omitempty"`
}

type Thread struct {
	// LiveOperation is a non-sensitive summary for clients without messages.
	LiveOperation string `json:"liveOperation,omitempty"`

	AgentDevice          AgentDevice               `json:"agentDevice,omitzero"`
	AgentConfig          AgentConfig               `json:"agentConfig,omitzero"`
	ExecutionID          string                    `json:"executionId,omitempty"`
	LaunchModel          string                    `json:"launchModel,omitempty"`
	LaunchEffort         string                    `json:"launchEffort,omitempty"`
	ClaudeGeneration     uint64                    `json:"-"`
	MemoryDisabled       bool                      `json:"memoryDisabled,omitempty"`
	MemoryEpoch          uint64                    `json:"memoryEpoch,omitempty"`
	CompletionNoticeBody string                    `json:"completionNoticeBody,omitempty"`
	Agent                string
	ProfileID            string                    `json:"profileId,omitempty"`
	ProfileSessions      map[string]ProfileSession `json:"profileSessions,omitempty"`
	Tasks                []ThreadTask `json:",omitempty"`
	TaskPending          bool         `json:",omitempty"`
	TaskStopping         bool         `json:",omitempty"`
	GoalRevision         uint64       `json:"-"`
	// Automation identifies what started the conversation. AutomationUserReply
	// lets clients without message history tell when a person continued it.
	Automation                  string `json:",omitempty"`
	AutomationUserReply         bool   `json:"automationUserReply,omitempty"`
	ClaudeMessageID             string
	Usage                       *tokenusage.Usage
	TurnOutputTokens            *int           `json:",omitempty"`
	TurnOutputBaseline          *int           `json:"-"`
	ClaudeOutputTokens          map[string]int `json:"-"`
	PermissionPolicy            string
	HistoryLoaded               bool
	Loading                     bool
	Tokens                      int
	ID                          int
	Title, Project, Age, Draft  string
	ServerID, TurnID, Status    string
	StartedAtMs, CompletedAtMs  int64
	LastActivityAt              int64
	LastOutputAtMs              int64
	ReconnectSinceMs            int64 `json:"reconnectSinceMs,omitempty"`
	ReconnectNextAtMs           int64 `json:"reconnectNextAtMs,omitempty"`
	Loaded, Busy, StopRequested bool
	ReadOnly                    bool
	Resumed                     bool
	// NativeSandbox is the sandbox Codex resolved when this connection last
	// started or resumed the thread.
	NativeSandbox json.RawMessage `json:"-"`
	// NativeDisabledPlugins is the disabledPluginIds list Codex last reported
	// (or accepted) for this thread on the current connection.
	NativeDisabledPlugins json.RawMessage `json:"-"`
	// PendingBranch holds the first send's fork point on the host while
	// the user edits the draft. It never travels with the sidebar or history.
	PendingBranch *EditBranch `json:"-"`
	Messages      []Message
	// RunKey is assigned before an adapter has a native turn ID.
	RunKey        string `json:"runKey,omitempty"`
	QueueSeparate bool   `json:"queueSeparate,omitempty"`
	QueueHeld     bool   `json:"queueHeld,omitempty"`
	// Queue waits for the running turn to end.
	Queue []QueuedMessage `json:"queue,omitempty"`
	// BackgroundTasks is live native work still running after a model reply.
	// It is sent to windows and phones, and never restored from history.
	BackgroundTasks []BackgroundTask `json:"backgroundTasks,omitempty"`
}

type BackgroundTask struct {
	ID, Description string
}
