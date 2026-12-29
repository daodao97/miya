package model

import "strings"

// IsDelegatedRun distinguishes a worker session from the group chat sharing
// its workspace. Only the group chat should attribute replies to the moderator.
func (t Thread) IsDelegatedRun() bool {
	return strings.HasPrefix(t.ExecutionID, "task-")
}

// DelegationNoticeHeading identifies the continuation prompt preserved in native histories.
const DelegationNoticeHeading = "[Miya collaboration] These delegated tasks finished."

// DelegationCard describes one delegated execution in the conversation timeline.
type DelegationCard struct {
	RoleReply     bool   `json:"roleReply,omitempty"`
	TaskID        string `json:"taskId,omitempty"`
	Title         string `json:"title"`
	Agent         string `json:"agent,omitempty"`
	Thread        string `json:"thread,omitempty"`
	State         string `json:"state,omitempty"`
	Request       string `json:"request,omitempty"`
	Quote         string `json:"quote,omitempty"`
	Blocked       string `json:"blocked,omitempty"`
	Detail        string `json:"detail,omitempty"`
	Waiting       bool   `json:"waiting,omitempty"`
	Accepted      bool   `json:"accepted,omitempty"`
	Expired       bool   `json:"expired,omitempty"`
	MissingReport bool   `json:"missingReport,omitempty"`
	// ResultReady is only set on the call while delivery is pending.
	ResultReady bool `json:"resultReady,omitempty"`
	// Read marks a receipt whose result the parent then fetched with
	// read_task, and that read_task call, which the timeline folds away.
	Read bool `json:"read,omitempty"`
}
