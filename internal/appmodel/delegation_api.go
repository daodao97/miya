package appmodel

import (
	"encoding/json"
	"time"
)

// The authenticated desktop/phone API shares task admission and mutation with
// MCP. Its user principal may inspect/manage tasks across conversations. MCP
// tool handlers stay on the separate strict caller-evidence route.
type CollaborationRequest struct {
	Operation string          `json:"operation"`
	From      string          `json:"from,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// WorkInbox is fetched explicitly by the user, not part of a chat broadcast.
type WorkInbox struct {
	Revision            uint64                  `json:"Revision"`
	AutomationRevision  uint64                  `json:"AutomationRevision,omitempty"`
	Items               []WorkItem              `json:"Items"`
	More                bool                    `json:"More,omitempty"`
	Conflicts           []WorkWorkspaceConflict `json:"Conflicts,omitempty"`
	StalledCoordinators []WorkCoordinatorAlert  `json:"StalledCoordinators,omitempty"`
}

// WorkWorkspaceConflict warns when multiple active writable tasks share one
// workspace directory concurrently.
type WorkWorkspaceConflict struct {
	Workspace        string   `json:"workspace"`
	WorkspacePath    string   `json:"workspace_path"`
	Count            int      `json:"count"`
	Titles           []string `json:"titles,omitempty"`
	OverlappingPaths []string `json:"overlapping_paths,omitempty"`
	CanOpenGit       bool     `json:"can_open_git,omitempty"`
}

// WorkCoordinatorAlert surfaces a parent conversation whose delegated child
// tasks have completed with available results but received no follow-up yet.
type WorkCoordinatorAlert struct {
	ParentRef        string    `json:"parent_ref"`
	Owner            string    `json:"owner,omitempty"`
	CompletedCount   int       `json:"completed_count"`
	LatestFinishedAt time.Time `json:"latest_finished_at,omitzero"`
	TaskTitles       []string  `json:"task_titles,omitempty"`
}

type WorkArtifact struct {
	Label          string `json:"label"`
	Raw            string `json:"raw,omitempty"`
	RelPath        string `json:"rel_path,omitempty"`
	Project        string `json:"project,omitempty"`
	Kind           string `json:"kind,omitempty"`   // "image", "report", "file"
	Status         string `json:"status,omitempty"` // "ready", "missing", "outside", "unauthorized"
	LiveOnly       bool   `json:"live_only,omitempty"`
	RecordedDigest string `json:"recorded_digest,omitempty"`
	CurrentDigest  string `json:"current_digest,omitempty"`
	Drift          string `json:"drift,omitempty"` // "unchanged", "modified", "missing"
}

type WorkAttempt struct {
	ID                 string    `json:"id"`
	Revision           uint64    `json:"revision"`
	State              string    `json:"state"`
	ResultAvailability string    `json:"result_availability,omitempty"`
	Notification       string    `json:"notification,omitempty"`
	Summary            string    `json:"summary,omitempty"`
	CreatedAt          time.Time `json:"created_at,omitzero"`
	FinishedAt         time.Time `json:"finished_at,omitzero"`
	AcceptedAt         time.Time `json:"accepted_at,omitzero"`
}

type WorkFollowUp struct {
	ID     string    `json:"id"`
	Notify string    `json:"notify"`
	At     time.Time `json:"at"`
	Note   string    `json:"note"`
	State  string    `json:"state"`
	Reason string    `json:"reason,omitempty"`
}

type WorkMetric struct {
	Name          string `json:"name"`
	Value         string `json:"value"`
	Unit          string `json:"unit,omitempty"`
	Scope         string `json:"scope,omitempty"`
	Comparable    bool   `json:"comparable,omitempty"`
	DeltaText     string `json:"delta_text,omitempty"`
	PreviousValue string `json:"previous_value,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

type WorkCoverage struct {
	Expected int      `json:"expected"`
	Included int      `json:"included"`
	Partial  bool     `json:"partial,omitempty"`
	Missing  []string `json:"missing,omitempty"`
}

type WorkCriterion struct {
	ID        string    `json:"id"`
	Label     string    `json:"label"`
	Met       bool      `json:"met,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
}

type WorkItem struct {
	ID, Title, Detail, Owner, From, Target, Automation, Kind string
	Workspace, WorkspacePath, Agent, GitBranch               string
	GitChanges                                               int
	CanOpenGit, WorkspaceLiveOnly                            bool
	RunGitCommit                                             string `json:"RunGitCommit,omitempty"`
	CurrentGitCommit                                         string `json:"CurrentGitCommit,omitempty"`
	WorkspaceDrifted                                         bool   `json:"WorkspaceDrifted,omitempty"`
	Refused, Artifacts                                       []string
	Deliverables                                             []WorkArtifact `json:"Deliverables,omitempty"`
	Findings                                                 []string       `json:"Findings,omitempty"`
	Metrics                                                  []WorkMetric   `json:"Metrics,omitempty"`
	Coverage                                                 *WorkCoverage  `json:"Coverage,omitempty"`

	// Ordinary-conversation read-only follow-through metadata ("Hand off to Miya").
	TrackedID     string          `json:"TrackedID,omitempty"`
	Goal          string          `json:"Goal,omitempty"`
	Criteria      []WorkCriterion `json:"Criteria,omitempty"`
	AnchorExcerpt string          `json:"AnchorExcerpt,omitempty"`
	BaselineAt    time.Time       `json:"BaselineAt,omitzero"`
	ExpiresAt     time.Time       `json:"ExpiresAt,omitzero"`
	LastCheckedAt time.Time       `json:"LastCheckedAt,omitzero"`
	CheckCount    int             `json:"CheckCount,omitempty"`
	MaxChecks     int             `json:"MaxChecks,omitempty"`
	ResultVersion int             `json:"ResultVersion,omitempty"`
	TrackPaused   bool            `json:"TrackPaused,omitempty"`
	BlockReason   string          `json:"BlockReason,omitempty"`
	StaleIgnored  bool            `json:"StaleIgnored,omitempty"`

	// Explicit status dimensions kept strictly separate from each other:
	// execution (Kind), result availability, delivery state, verification basis,
	// and manual acceptance (AcceptedAt).
	ResultAvailability string `json:"ResultAvailability,omitempty"`
	ResultFromAttempt  string `json:"ResultFromAttempt,omitempty"`
	Notification       string `json:"Notification,omitempty"`
	DeliveryID         string `json:"DeliveryID,omitempty"`
	DeliveryState      string `json:"DeliveryState,omitempty"`
	DeliveryReason     string `json:"DeliveryReason,omitempty"`
	ReceivingPaused    bool   `json:"ReceivingPaused,omitempty"`

	VerificationBasis string `json:"VerificationBasis,omitempty"` // "agent_only", "check_passed", "check_failed"
	CheckCommand      string `json:"CheckCommand,omitempty"`
	Recheck           string `json:"Recheck,omitempty"`

	RunStarted      time.Time      `json:"RunStarted,omitzero"`
	ReportVersion   string         `json:"ReportVersion,omitempty"`
	ReportWindow    string         `json:"ReportWindow,omitempty"`
	ReportOutcome   string         `json:"ReportOutcome,omitempty"`
	UserOutcome     string         `json:"UserOutcome,omitempty"`
	IncidentKey     string         `json:"IncidentKey,omitempty"`
	IncidentCount   int            `json:"IncidentCount,omitempty"`
	IncidentSince   time.Time      `json:"IncidentSince,omitzero"`
	NeedsAcceptance bool           `json:"NeedsAcceptance,omitempty"`
	UserAction      string         `json:"UserAction,omitempty"`
	Attempts        []WorkAttempt  `json:"Attempts,omitempty"`
	FollowUps       []WorkFollowUp `json:"FollowUps,omitempty"`

	Revision                          uint64
	Waiting, Reviewable               bool
	CreatedAt, FinishedAt, AcceptedAt time.Time
}

type ResultReview struct {
	Source        string    `json:"Source"`
	ID            string    `json:"ID,omitempty"`
	Revision      uint64    `json:"Revision,omitempty"`
	Automation    string    `json:"Automation,omitempty"`
	RunStarted    time.Time `json:"RunStarted,omitzero"`
	ReportVersion string    `json:"ReportVersion,omitempty"`
	Accept        bool      `json:"Accept"`
}

type TaskFollowUp struct {
	Source     string    `json:"Source"`
	RequestID  string    `json:"RequestID,omitempty"`
	ID         string    `json:"ID,omitempty"`
	Automation string    `json:"Automation,omitempty"`
	RunStarted time.Time `json:"RunStarted,omitzero"`
	Message    string    `json:"Message"`
}

type WorkFollowUpSchedule struct {
	Source     string    `json:"Source"`
	RequestID  string    `json:"RequestID"`
	ID         string    `json:"ID,omitempty"`
	TrackedID  string    `json:"TrackedID,omitempty"`
	Automation string    `json:"Automation,omitempty"`
	RunStarted time.Time `json:"RunStarted,omitzero"`
	Preset     string    `json:"Preset,omitempty"` // "30m", "2h", "tomorrow_morning"
	At         time.Time `json:"At,omitzero"`
	Note       string    `json:"Note,omitempty"`
}

type WorkFollowUpCancel struct {
	Source     string `json:"Source"`
	DeliveryID string `json:"DeliveryID"`
}

type WorkItemDeleteTarget struct {
	ID         string    `json:"ID,omitempty"`
	TrackedID  string    `json:"TrackedID,omitempty"`
	Automation string    `json:"Automation,omitempty"`
	RunStarted time.Time `json:"RunStarted,omitzero"`
}

type WorkItemDelete struct {
	Source     string                 `json:"Source"`
	ID         string                 `json:"ID,omitempty"`
	TrackedID  string                 `json:"TrackedID,omitempty"`
	Automation string                 `json:"Automation,omitempty"`
	RunStarted time.Time              `json:"RunStarted,omitzero"`
	Items      []WorkItemDeleteTarget `json:"Items,omitempty"`
}

type TrackThreadRequest struct {
	Source        string   `json:"Source"`
	RequestID     string   `json:"RequestID"`
	ThreadRef     string   `json:"ThreadRef"`
	Goal          string   `json:"Goal"`
	Criteria      []string `json:"Criteria,omitempty"`
	AnchorExcerpt string   `json:"AnchorExcerpt,omitempty"`
	CheckPreset   string   `json:"CheckPreset,omitempty"` // "", "30m", "2h", "tomorrow_morning"
	TTLHours      int      `json:"TTLHours,omitempty"`
}

type TrackThreadUpdate struct {
	Source       string          `json:"Source"`
	TrackedID    string          `json:"TrackedID"`
	Goal         *string         `json:"Goal,omitempty"`
	Criteria     []WorkCriterion `json:"Criteria,omitempty"`
	ReplaceItems bool            `json:"ReplaceItems,omitempty"`
	ToggleItemID string          `json:"ToggleItemID,omitempty"`
	ExtendHours  int             `json:"ExtendHours,omitempty"`
	ResetChecks  bool            `json:"ResetChecks,omitempty"`
}

type TrackThreadAction struct {
	Source    string `json:"Source"`
	TrackedID string `json:"TrackedID"`
	Paused    bool   `json:"Paused,omitempty"`
	Accept    bool   `json:"Accept,omitempty"`
}

type TrackThreadAsk struct {
	Source    string `json:"Source"`
	RequestID string `json:"RequestID"`
	TrackedID string `json:"TrackedID"`
	Message   string `json:"Message"`
}
