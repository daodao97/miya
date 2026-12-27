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

type PanelRequest struct {
	ID       string    `json:"id"`
	Thread   int       `json:"thread"`
	Deadline time.Time `json:"deadline"`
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
}

// PanelDispatch is internal to the service. Approval creates a confirmation
// on the executor and returns the wait that runs off the executor.
type PanelDispatch struct {
	Request  PanelRequest
	Approval func() func() error
}
