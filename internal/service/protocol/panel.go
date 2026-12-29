package protocol

import "time"

const (
	PanelRegisterOp = "panelRegister"
	PanelResultOp   = "panelResult"
)

// PanelAction is the agent-facing command. The service supplies the thread
// and delivery ID separately after matching the call to its conversation.
type PanelAction struct {
	Action      string `json:"action"`
	Panel       string `json:"panel,omitempty"`
	Kind        string `json:"kind,omitempty"`
	URL         string `json:"url,omitempty"`
	ExpectedURL string `json:"expected_url,omitempty"`
	Selector    string `json:"selector,omitempty"`
	Text        string `json:"text,omitempty"`
}

type LayoutAction struct {
	Action     string   `json:"action"`
	Pane       int      `json:"pane,omitempty"`
	TargetPane int      `json:"target_pane,omitempty"`
	Thread     string   `json:"thread,omitempty"`
	Threads    []string `json:"threads,omitempty"`
	Rows       int      `json:"rows,omitempty"`
	Cols       int      `json:"cols,omitempty"`
	Ratio      float32  `json:"ratio,omitempty"`
	Zoom       *bool    `json:"zoom,omitempty"`
}

type LayoutPaneInfo struct {
	ID        int    `json:"id"`
	Active    bool   `json:"active"`
	Zoomed    bool   `json:"zoomed,omitempty"`
	Delegated bool   `json:"delegated,omitempty"`
	Thread    string `json:"thread,omitempty"`
	Title     string `json:"title,omitempty"`
	Agent     string `json:"agent,omitempty"`
	Busy      bool   `json:"busy,omitempty"`
}

type LayoutState struct {
	Mode            string           `json:"mode"`
	ActivePane      int              `json:"active_pane"`
	ZoomedPane      int              `json:"zoomed_pane,omitempty"`
	DelegationOwner string           `json:"delegation_owner,omitempty"`
	Panes           []LayoutPaneInfo `json:"panes"`
}

type PanelRequest struct {
	ID       string        `json:"id"`
	Thread   int           `json:"thread"`
	Deadline time.Time     `json:"deadline"`
	Layout   *LayoutAction `json:"layout,omitempty"`
	PanelAction
}

type PanelInfo struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Selected bool   `json:"selected"`
	State    string `json:"state,omitempty"`
	URL      string `json:"url,omitempty"`
}

type PanelElement struct {
	Selector string `json:"selector"`
	Label    string `json:"label"`
	Role     string `json:"role"`
}

type PanelResult struct {
	ID       string         `json:"id,omitempty"`
	Error    string         `json:"error,omitempty"`
	Panels   []PanelInfo    `json:"panels,omitempty"`
	Panel    *PanelInfo     `json:"panel,omitempty"`
	Text     *string        `json:"text,omitempty"`
	Elements []PanelElement `json:"elements,omitempty"`
	Layout   *LayoutState   `json:"layout,omitempty"`
}

// PanelDispatch is internal to the service. Approval creates a confirmation
// on the executor and returns the wait that runs off the executor.
type PanelDispatch struct {
	Request  PanelRequest
	Approval func() func() error
}
