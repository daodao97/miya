package git

import (
	"context"
	"strconv"
	"strings"
)

// RepoStatus summarizes a workspace's Git branch, upstream ahead/behind
// commits, and working-tree modification counts (styled after zsh p10k).
type RepoStatus struct {
	IsRepo     bool   `json:"is_repo"`
	Branch     string `json:"branch,omitempty"`
	Detached   bool   `json:"detached,omitempty"`
	Tag        string `json:"tag,omitempty"`
	Commit     string `json:"commit,omitempty"`
	Upstream   string `json:"upstream,omitempty"`
	Ahead      int    `json:"ahead,omitempty"`
	Behind     int    `json:"behind,omitempty"`
	Staged     int    `json:"staged,omitempty"`
	Unstaged   int    `json:"unstaged,omitempty"`
	Untracked  int    `json:"untracked,omitempty"`
	Conflicted int    `json:"conflicted,omitempty"`
}

// HeadLabel returns the p10k-style branch, tag, or detached commit label.
func (s RepoStatus) HeadLabel() string {
	if s.Branch != "" {
		return s.Branch
	}
	if s.Tag != "" {
		return "#" + s.Tag
	}
	if s.Commit != "" {
		return "@" + s.Commit
	}
	if s.Detached {
		return "HEAD"
	}
	return ""
}

// TotalChanges returns the sum of conflicted, staged, unstaged, and untracked entries.
func (s RepoStatus) TotalChanges() int {
	return s.Conflicted + s.Staged + s.Unstaged + s.Untracked
}

// CollectRepoStatus reads the repository's branch, ahead/behind counts, and
// working-tree change counts. Non-Git directories return IsRepo=false with nil error.
func CollectRepoStatus(ctx context.Context, cwd string) (RepoStatus, error) {
	if strings.TrimSpace(cwd) == "" {
		return RepoStatus{}, nil
	}
	out, err := git(ctx, cwd, "status", "--porcelain=v2", "--branch", "--untracked-files=all")
	if err != nil {
		if ctx.Err() != nil {
			return RepoStatus{}, ctx.Err()
		}
		return RepoStatus{}, nil
	}
	st := ParseRepoStatus(out)
	if st.Detached && st.Tag == "" {
		if tag, err := git(ctx, cwd, "describe", "--tags", "--exact-match", "HEAD"); err == nil {
			st.Tag = strings.TrimSpace(tag)
		}
	}
	return st, nil
}

// ParseRepoStatus parses `git status --porcelain=v2 --branch` output.
func ParseRepoStatus(out string) RepoStatus {
	st := RepoStatus{IsRepo: true}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "# branch.oid "):
			oid := strings.TrimSpace(strings.TrimPrefix(line, "# branch.oid "))
			if oid != "(initial)" && len(oid) >= 7 {
				st.Commit = oid[:7]
			} else if oid != "(initial)" {
				st.Commit = oid
			}
		case strings.HasPrefix(line, "# branch.head "):
			head := strings.TrimSpace(strings.TrimPrefix(line, "# branch.head "))
			if head == "(detached)" {
				st.Detached = true
			} else {
				st.Branch = head
			}
		case strings.HasPrefix(line, "# branch.upstream "):
			st.Upstream = strings.TrimSpace(strings.TrimPrefix(line, "# branch.upstream "))
		case strings.HasPrefix(line, "# branch.ab "):
			ab := strings.TrimSpace(strings.TrimPrefix(line, "# branch.ab "))
			for _, part := range strings.Fields(ab) {
				if strings.HasPrefix(part, "+") {
					st.Ahead, _ = strconv.Atoi(part[1:])
				} else if strings.HasPrefix(part, "-") {
					st.Behind, _ = strconv.Atoi(part[1:])
				}
			}
		case strings.HasPrefix(line, "1 "), strings.HasPrefix(line, "2 "):
			fields := strings.SplitN(line, " ", 4)
			if len(fields) >= 2 && len(fields[1]) >= 2 {
				xy := fields[1]
				if xy[0] != '.' {
					st.Staged++
				}
				if xy[1] != '.' {
					st.Unstaged++
				}
			}
		case strings.HasPrefix(line, "u "):
			st.Conflicted++
		case strings.HasPrefix(line, "? "):
			st.Untracked++
		}
	}
	return st
}
