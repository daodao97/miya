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
	Revision uint64
	Items    []WorkItem
	More     bool
}

type WorkItem struct {
	ID, Title, Detail, Owner, From, Target, Automation, Kind string
	Workspace, Agent, GitBranch                              string
	GitChanges                                               int
	Refused, Artifacts                                       []string
	Revision                                                 uint64
	Waiting, Reviewable                                      bool
	CreatedAt, FinishedAt, AcceptedAt                        time.Time
}

type ResultReview struct {
	Source, ID string
	Revision   uint64
	Accept     bool
}

type TaskFollowUp struct {
	Source, ID, Message string
}
