package model

// SubAgent is one sub-agent a message started or reports on. Each agent's
// adapter normalizes its own events into it (Claude Code's Task calls and the
// frames streamed under them, Codex's collab agent calls), so the chat shows
// every agent's sub-agents alike without knowing where they came from.
type SubAgent struct {
	ID string `json:"id"`
	// Name is what the sub-agent was asked to do, or who it is.
	Name   string `json:"name,omitempty"`
	Status string `json:"status"`
	// Detail is its latest step while it runs, then its last word.
	Detail string `json:"detail,omitempty"`
	// Steps counts the tools it called, when its agent reports them.
	Steps int `json:"steps,omitempty"`
}

// ThreadTask is the common view of native goals and session schedules. The
// agent owns execution; Miya only projects its reported state and controls.
type ThreadTask struct {
	ID, Kind, Title, Status, Detail string
	Schedule                        string `json:",omitempty"`
	NextRunAtMs                     int64  `json:",omitempty"`
	TokensUsed, TimeUsedSeconds     int64  `json:",omitempty"`
	TokenBudget                     *int64 `json:",omitempty"`
}

type DiffLineStats struct {
	Added, Deleted int
}

type MemoryNotice struct {
	Explicit bool   `json:"explicit,omitempty"`
	Scope    string `json:"scope"`
	Project  string `json:"project,omitempty"`
	ID       string `json:"id"`
	Version  uint64 `json:"version"`
}

type QueuedMessage struct {
	ID int `json:"id"`
	SendRequest
}

// MessageSource is who sent a message the person did not write: another
// conversation, an automation, or Miya continuing after an error.
type MessageSource struct {
	// Kind is SourceThread, SourceAutomation or SourceRetry.
	Kind string `json:"kind"`
	// Title names the automation, or the conversation when Ref cannot.
	Title string `json:"title,omitempty"`
	// Ref is the sending conversation's reference URL (ThreadRef.URL).
	Ref string `json:"ref,omitempty"`
}

// The kinds of MessageSource.
const (
	SourceThread     = "thread"
	SourceAutomation = "automation"
	SourceRetry      = "retry"
)

// EditBranch identifies the native fork point for the first send of an
// independent branch. HistoryNote carries the preceding conversation when
// the agent cannot reliably locate that point in its native session.
type EditBranch struct {
	SessionID string
	Message   Message
	// PromptIndex is zero-based. Both are zero for mixed histories
	// that cannot be mapped to a single session.
	PromptIndex, PromptCount int
	HistoryNote              string
}

// SendRequest is one message to send, with what the window chose for it.
type SendRequest struct {
	// AgentDevice can only be chosen at creation. Subsequent turns inherit it.
	AgentDevice AgentDevice `json:"agentDevice,omitzero"`
	EditBranch   *EditBranch `json:"-"`
	ExecutionID  string      `json:"executionId,omitempty"`
	ClientSendID string      `json:"clientSendId,omitempty"`
	Origin       string      `json:"origin,omitempty"`
	// From is who sends the message when the person does not.
	From *MessageSource `json:"from,omitempty"`
	// Internal/MCP/automation messages do not become automatic memories.
	MemoryControl bool `json:"memoryControl,omitempty"`
	// TurnNote is a transient, host-generated context note (such as a concurrent
	// edit overlap alert) sent to the agent without appearing in the user bubble.
	TurnNote string `json:"-"`
	// GroupRecipients are host-resolved for the accepted moderator turn only.
	GroupRecipients []string `json:"-"`
	// ThreadID is the conversation, 0 to start one of Agent.
	ThreadID  int
	Agent     string
	ProfileID string `json:"profileId,omitempty"`
	Text      string
	Parts     []MessagePart `json:"parts,omitempty"`
	// Project is a new conversation's project, "" the open one.
	Project     string
	Attachments []string
	// Model, Effort and Policy default to the app's settings and the
	// conversation's permission choice.
	Model, Effort, Policy string
	ExplicitSettings      bool
	// Steer adds the message to a running turn instead of queueing it.
	Steer bool
	// KeepSessionSettings is used by native task controls, which must work
	// even after the user has changed the next message's launch settings.
	KeepSessionSettings bool
}

// UseBranchHistory supplies prior turns to a fresh session when a native
// branch cannot be made. Preserve any other notes prepared for this send.
func (req *SendRequest) UseBranchHistory() {
	if req.EditBranch == nil {
		return
	}
	note := req.EditBranch.HistoryNote
	req.EditBranch = nil
	if note != "" {
		if req.TurnNote != "" {
			note += "\n\n" + req.TurnNote
		}
		req.TurnNote = note
	}
}
