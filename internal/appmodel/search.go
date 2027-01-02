package appmodel

// OmnibarSearchRequest asks the controller or background service to search
// unloaded on-disk conversation histories and shared memories for Query.
type OmnibarSearchRequest struct {
	Query string `json:"query"`
	Limit int    `json:"limit,omitempty"`
}

// OmnibarThreadHit identifies an unloaded conversation whose on-disk history
// matched the omnibar query, along with a short rune-safe snippet.
type OmnibarThreadHit struct {
	ThreadID int    `json:"threadId"`
	Snippet  string `json:"snippet"`
	Source   string `json:"source,omitempty"` // "disk"
}

// OmnibarMemoryHit represents a shared memory entry matching the omnibar query.
type OmnibarMemoryHit struct {
	ID          string `json:"id"`
	Scope       string `json:"scope"` // "user" or "project"
	Project     string `json:"project,omitempty"`
	ProjectName string `json:"projectName,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Content     string `json:"content"`
	Snippet     string `json:"snippet"`
}

// OmnibarSearchResult carries disk-backed conversation and shared memory hits.
type OmnibarSearchResult struct {
	Query    string             `json:"query"`
	Threads  []OmnibarThreadHit `json:"threads,omitempty"`
	Memories []OmnibarMemoryHit `json:"memories,omitempty"`
}
