package model

// Project is a workspace directory and the name it shows.
type Project struct {
	Name   string
	Path   string
	Pinned bool `json:"pinned,omitempty"`
}
