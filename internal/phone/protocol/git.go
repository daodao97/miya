package protocol

import (
	projectgit "miya/internal/project/git"
	"miya/internal/project/worktree"
)

type ProjectGitReply struct {
	RequestID string                 `json:"requestId"`
	Status    projectgit.RepoStatus  `json:"status"`
	Worktrees []worktree.Integration `json:"worktrees,omitempty"`
}
