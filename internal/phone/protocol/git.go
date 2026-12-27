package protocol

import (
	projectgit "miya/internal/project/git"
	"miya/internal/project/worktree"
)

type ProjectGitReply struct {
	RequestID string                   `json:"requestId"`
	Status    projectgit.RepoStatus    `json:"status"`
	Worktrees []worktree.Integration   `json:"worktrees,omitempty"`
	Diff      *projectgit.DiffSnapshot `json:"diff,omitempty"`
	Old       string                   `json:"old,omitempty"`
	New       string                   `json:"new,omitempty"`
	Patch     string                   `json:"patch,omitempty"`
	Truncated bool                     `json:"truncated,omitempty"`
}

type GitOperation string

const (
	GitWorktrees GitOperation = "worktrees"
	GitChanges   GitOperation = "changes"
	GitFile      GitOperation = "file"
	GitPatch     GitOperation = "patch"
	GitMerge     GitOperation = "merge"
	GitPush      GitOperation = "push"
)

type ProjectGitRequest struct {
	Operation GitOperation          `json:"operation"`
	Source    projectgit.DiffSource `json:"source,omitempty"`
	Path      string                `json:"path,omitempty"`
	Base      string                `json:"base,omitempty"`
	Worktree  *worktree.Integration `json:"worktree,omitempty"`
}
