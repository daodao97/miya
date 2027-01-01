package client

import (
	"miya/internal/chat/model"
	svcproto "miya/internal/service/protocol"
)

type Mirror struct {
	RemoteHost  bool
	ProjectBusy map[string]bool
	Messages    map[int][]model.Message
	// ExtraSubs lists additional thread IDs displayed in inactive split panes
	// so the service streams their messages alongside the active conversation.
	ExtraSubs []int
	// Draft edits belong to this window, including explicit clears after a
	// send. Older service snapshots must not replace them during navigation.
	Drafts    map[int]string
	SetActive func(int)
	SetEffort func(string)
	SetPolicy func(string)
	SetLocale func(string)
	// reconnect connects again after the service went away; nil does not.
	Reconnect func() (*Client, svcproto.State, error)
	// ForceReconnect drops any cached transport (e.g. a wedged Tailcat tunnel)
	// before an immediate retry.
	ForceReconnect func()
	// WakeReconnect cuts the watchService backoff short when the user clicks Reconnect.
	WakeReconnect chan struct{}
	// phone is the service's phone connection, for the settings.
	Phone svcproto.PhoneStatus
}

// ResetForSource drops cached drafts and messages when the service changed.
func (m *Mirror) ResetForSource(sameSource bool) {
	if !sameSource {
		m.Drafts = map[int]string{}
		m.Messages = map[int][]model.Message{}
		m.ExtraSubs = nil
	}
}
