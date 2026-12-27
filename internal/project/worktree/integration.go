package worktree

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

type IntegrationState uint8

const (
	NeedsReview IntegrationState = iota
	NeedsMerge
	NeedsPush
	NeedsSync
	InLocalTarget
	Integrated
)

// Integration describes a checkout against the repository's integration branch
// and its local remote-tracking ref. InspectIntegration performs no fetches or writes.
type Integration struct {
	Directory string
	Branch    string
	Head      string
	Target    string
	Upstream  string
	Dirty     bool
	State     IntegrationState
	Error     string
}

// InspectIntegration lists the primary and linked checkouts. A branch may
// still have commits to integrate even while its checkout is dirty.
func InspectIntegration(ctx context.Context, project string) ([]Integration, error) {
	repo, err := Repo(ctx, project)
	if err != nil {
		return nil, err
	}
	out, err := git(ctx, repo, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	rows := parseIntegrationWorktrees(out)
	target, upstream := integrationRefs(ctx, repo)
	for i := range rows {
		row := &rows[i]
		row.Target, row.Upstream = target, upstream
		if err := inspectIntegrationRow(ctx, repo, row); err != nil {
			row.Error = err.Error()
		}
	}
	return rows, nil
}

func parseIntegrationWorktrees(out string) []Integration {
	var rows []Integration
	for block := range strings.SplitSeq(out, "\x00\x00") {
		var row Integration
		bare := false
		for field := range strings.SplitSeq(block, "\x00") {
			name, value, _ := strings.Cut(field, " ")
			switch name {
			case "worktree":
				if value != "" {
					row.Directory = filepath.Clean(value)
				}
			case "HEAD":
				row.Head = value
			case "branch":
				row.Branch = strings.TrimPrefix(value, "refs/heads/")
			case "bare":
				bare = true
			}
		}
		if row.Directory != "" && !bare {
			rows = append(rows, row)
		}
	}
	return rows
}

func integrationRefs(ctx context.Context, repo string) (target, upstream string) {
	origin, _ := git(ctx, repo, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
	defaultBranch := strings.TrimPrefix(origin, "refs/remotes/origin/")
	for _, name := range []string{defaultBranch, "main", "master"} {
		if name != "" && hasIntegrationRef(ctx, repo, "refs/heads/"+name) {
			target = name
			break
		}
	}
	if target == "" {
		return "", ""
	}
	tracking, _ := git(ctx, repo, "for-each-ref", "--format=%(upstream)", "refs/heads/"+target)
	if !strings.HasPrefix(tracking, "refs/remotes/") {
		tracking = "refs/remotes/origin/" + target
	}
	if hasIntegrationRef(ctx, repo, tracking) {
		upstream = strings.TrimPrefix(tracking, "refs/remotes/")
	}
	return target, upstream
}

func hasIntegrationRef(ctx context.Context, repo, ref string) bool {
	_, err := git(ctx, repo, "show-ref", "--verify", "--quiet", ref)
	return err == nil
}

func inspectIntegrationRow(ctx context.Context, repo string, row *Integration) error {
	// Disable hooks that status would otherwise consult and avoid refreshing
	// the index on disk while another conversation may be editing it.
	status, err := git(ctx, row.Directory, "--no-optional-locks", "-c", "core.fsmonitor=false", "status", "--porcelain", "-z", "--untracked-files=normal")
	if err != nil {
		return err
	}
	row.Dirty = status != ""
	if row.Target == "" || row.Head == "" {
		return nil
	}
	ahead, err := hasIntegrationCommits(ctx, repo, "refs/heads/"+row.Target, row.Head)
	if err != nil {
		return err
	}
	if ahead {
		row.State = NeedsMerge
	} else {
		row.State = InLocalTarget
	}
	if row.Upstream == "" {
		return reviewEquivalentCommits(ctx, repo, row)
	}
	unpublished, err := hasIntegrationCommits(ctx, repo, "refs/remotes/"+row.Upstream, row.Head)
	if err != nil {
		return err
	}
	switch {
	case ahead && !unpublished:
		row.State = NeedsSync
	case ahead:
		row.State = NeedsMerge
	case unpublished:
		row.State = NeedsPush
	default:
		row.State = Integrated
	}
	return reviewEquivalentCommits(ctx, repo, row)
}

// A cherry-pick can bring the same changes to the target under new commit
// IDs. Surface this as a review instead of proposing to integrate it again.
func reviewEquivalentCommits(ctx context.Context, repo string, row *Integration) error {
	if row.State != NeedsMerge {
		return nil
	}
	patches, err := git(ctx, repo, "cherry", "refs/heads/"+row.Target, row.Head)
	if err != nil {
		return err
	}
	if patches != "" && !strings.HasPrefix(patches, "+ ") && !strings.Contains(patches, "\n+ ") {
		row.State = NeedsReview
	}
	return nil
}

func hasIntegrationCommits(ctx context.Context, repo, base, head string) (bool, error) {
	out, err := git(ctx, repo, "rev-list", "--count", base+".."+head)
	if err != nil {
		return false, err
	}
	n, err := strconv.Atoi(out)
	if err != nil {
		return false, fmt.Errorf("invalid commit count %q", out)
	}
	return n > 0, nil
}
