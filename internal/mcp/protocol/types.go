// Package protocol is what the -mcp process and the background service pass
// for a tool call: the request, its results and the tools' descriptions.
// Field names and JSON tags are the wire format between versions.
package protocol

import (
	"encoding/json"
	"time"

	"miya/internal/automation"
	"miya/internal/statecard"
)

type FollowUpArgs struct {
	At   string `json:"at"`
	Note string `json:"note"`
}

type FollowUpResult struct {
	ID    string    `json:"id"`
	At    time.Time `json:"at"`
	State string    `json:"state"`
}

// CallerUnknown is the service's answer while the calling conversation
// has not shown its tool call yet; the call is tried again shortly.
const CallerUnknown = "Could not find the calling conversation"

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

var ReadOnly = map[string]any{"readOnlyHint": true, "openWorldHint": false}

// Request is a tool call as the service receives it.
type Request struct {
	TaskID    string `json:"taskId,omitempty"`
	Workspace string `json:"workspace,omitempty"`
	Project   string `json:"project,omitempty"`
	// Tool is the miya tool being called, by which the service finds the
	// conversation calling it.
	Tool        string `json:"tool,omitempty"`
	WindowApp   string `json:"windowApp,omitempty"`
	WindowTitle string `json:"windowTitle,omitempty"`
	Thread      int    `json:"thread,omitempty"`
	Reference   string `json:"reference,omitempty"`
	Agent       string `json:"agent,omitempty"`
	Task        string `json:"task,omitempty"`
	NoContext   bool   `json:"noContext,omitempty"`
	// Arguments preserves a memory tool's original parameters for caller matching.
	Arguments json.RawMessage `json:"arguments,omitempty"`
	// CallerTool and CallerArguments preserve the outer MCP gateway tool name
	// and raw JSON arguments when a thin gateway dispatches to an inner action.
	CallerTool      string          `json:"caller_tool,omitempty"`
	CallerArguments json.RawMessage `json:"caller_arguments,omitempty"`
	// Auto is an automation tool's arguments.
	Auto *AutomationArgs `json:"auto,omitempty"`
	// Report is report_result\'s result.
	Report *automation.Report `json:"report,omitempty"`
}

// IdentityTool returns the MCP tool name recorded in the calling conversation's
// transcript: the outer gateway tool when dispatched via a gateway, or Tool.
func (r Request) IdentityTool() string {
	if r.CallerTool != "" {
		return r.CallerTool
	}
	return r.Tool
}

// IdentityArguments returns the raw JSON arguments recorded in the calling
// conversation's transcript for caller verification.
func (r Request) IdentityArguments() json.RawMessage {
	if r.CallerTool != "" {
		return r.CallerArguments
	}
	return r.Arguments
}

type ThreadInfo struct {
	Reference string `json:"reference"`
	ID        int    `json:"id"`
	Title     string `json:"title"`
	Agent     string `json:"agent"`
	Status    string `json:"status"`
	// Card is the conversation's state card, when it has one.
	Card *statecard.Card `json:"card,omitempty"`
}

type ProjectInfo struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Busy    bool   `json:"busy,omitempty"`
	Threads int    `json:"threads"`
	Waiting int    `json:"waiting,omitempty"`
	Branch  string `json:"branch,omitempty"`
	Dirty   int    `json:"dirty,omitempty"`
	Ahead   int    `json:"ahead,omitempty"`
	Behind  int    `json:"behind,omitempty"`
}

type ThreadsResult struct {
	Threads []ThreadInfo `json:"threads"`
}

type ReadResult struct {
	Loaded bool   `json:"loaded"`
	Packet string `json:"packet"`
}

type StatusResult struct {
	Reference string `json:"reference"`
	ID        int    `json:"id"`
	Title     string `json:"title"`
	Agent     string `json:"agent"`
	Status    string `json:"status"`
	Reply     string `json:"reply"`
	// Card is the conversation's state card, when it has one.
	Card *statecard.Card `json:"card,omitempty"`
}

// StatusArgs is what update_status takes: the caller's own state card.
type StatusArgs struct {
	Purpose    string   `json:"purpose"`
	Done       []string `json:"done,omitempty"`
	Remaining  []string `json:"remaining,omitempty"`
	WaitingFor string   `json:"waiting_for,omitempty"`
	Checked    []string `json:"checked,omitempty"`
	References []string `json:"references,omitempty"`
}

type DelegateResult struct {
	TaskID    string `json:"taskId,omitempty"`
	Reference string `json:"reference"`
	Thread    int    `json:"thread"`
	Agent     string `json:"agent"`
}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type AutomationArgs struct {
	ID             string  `json:"id,omitempty"`
	Name           string  `json:"name,omitempty"`
	Project        string  `json:"project,omitempty"`
	Schedule       string  `json:"schedule,omitempty"`
	Instructions   string  `json:"instructions,omitempty"`
	Check          string  `json:"check,omitempty"`
	Rounds         int     `json:"rounds,omitempty"`
	Agent          string  `json:"agent,omitempty"`
	ProfileID      string  `json:"profile_id,omitempty"`
	AltProfileID   string  `json:"profileId,omitempty"`
	Enabled        *bool   `json:"enabled,omitempty"`
	Worktree       *bool   `json:"worktree,omitempty"`
	StallAfter     *int    `json:"stallAfter,omitempty"`
	NotifyEveryRun *bool   `json:"notifyEveryRun,omitempty"`
	Notify         *string `json:"notify,omitempty"`
	Recheck        *bool   `json:"recheck,omitempty"`
	Access         *string `json:"access,omitempty"`
	// Triggers and Policy are automation.Trigger and automation.WakePolicy
	// values, decoded where the automations are.
	Triggers json.RawMessage `json:"triggers,omitempty"`
	Policy   json.RawMessage `json:"policy,omitempty"`
	// Data comes with a wake_automation call.
	Data string `json:"data,omitempty"`
}
