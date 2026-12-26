package model

// Data the desktop, its service and the phone pass between them.

// Chat state carries capabilities, a revision and lightweight receiver flags.
// Task bodies, context snapshots and results are fetched explicitly.
type CollaborationStatus struct {
	BotGroups    bool     `json:"bot_groups,omitempty"`
	Version      int      `json:"version"`
	Revision     uint64   `json:"revision"`
	Operations   []string `json:"operations"`
	StorageError string   `json:"storage_error,omitempty"`
	Stale        bool     `json:"stale,omitempty"`
	CleanupError string   `json:"cleanup_error,omitempty"`

	// A pending result is scoped to the receiving conversation, including
	// its installation and agent profile. It does not make the chat wait.
	ReadyReceivers map[string]bool `json:"ready_receivers,omitempty"`
}

func (s *CollaborationStatus) ResultReady(source string, t Thread) bool {
	if s == nil || len(s.ReadyReceivers) == 0 {
		return false
	}
	ref := ThreadRef{Source: source, Backend: ThreadAgent(t), ProfileID: t.ProfileID, SessionID: t.ServerID}
	return s.ReadyReceivers[ref.URL()]
}

// ComposerChoice is a completion the composer offers: a command, a
// conversation, an agent or a file.
type ComposerChoice struct {
	BotID        string `json:"botId,omitempty"`
	Name, Detail string
	Avatar       string     `json:"avatar,omitempty"`
	ArgumentHint string     `json:"argumentHint,omitempty"`
	Ref          *ThreadRef `json:"ref,omitempty"`
	Agent        string     `json:"agent,omitempty"`
}
