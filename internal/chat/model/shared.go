package model

// Data the desktop, its service and the phone pass between them.

// Only capability and revision metadata travels with chat state. Task bodies,
// context snapshots and results are fetched explicitly, never broadcast.
type CollaborationStatus struct {
	BotGroups    bool     `json:"bot_groups,omitempty"`
	Version      int      `json:"version"`
	Revision     uint64   `json:"revision"`
	Operations   []string `json:"operations"`
	StorageError string   `json:"storage_error,omitempty"`
	Stale        bool     `json:"stale,omitempty"`
	CleanupError string   `json:"cleanup_error,omitempty"`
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
