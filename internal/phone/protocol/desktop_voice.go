package protocol

import "miya/internal/interaction"

// DesktopVoiceState describes the ephemeral voice-control session attached to
// the active remote desktop lease.
type DesktopVoiceState struct {
	Token     string               `json:"token"`
	RequestID string               `json:"requestId,omitempty"`
	Active    bool                 `json:"active"`
	Running   bool                 `json:"running"`
	Stopping  bool                 `json:"stopping,omitempty"`
	Agent     string               `json:"agent,omitempty"`
	Prompt    string               `json:"prompt,omitempty"`
	Status    string               `json:"status,omitempty"`
	Reply     string               `json:"reply,omitempty"`
	Error     string               `json:"error,omitempty"`
	Approval  *interaction.Request `json:"approval,omitempty"`
	Revision  uint64               `json:"revision,omitempty"`
}
