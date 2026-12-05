package worktree

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
)

const IntegrationDiffLimit = 64 << 10

// IntegrationDiff shows changes since the common ancestor, plus staged and
// unstaged changes. For an already-integrated checkout it shows local edits.
func IntegrationDiff(ctx context.Context, row Integration) (patch string, truncated bool, err error) {
	base := "HEAD"
	if row.Target != "" && (row.State == NeedsMerge || row.State == NeedsReview) {
		base, err = git(ctx, row.Directory, "merge-base", "refs/heads/"+row.Target, row.Head)
		if err != nil {
			return "", false, err
		}
	}
	cmd := exec.CommandContext(ctx, "git", "-C", row.Directory, "--no-optional-locks",
		"diff", "--no-ext-diff", "--no-textconv", "--no-color", base, "--")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", false, err
	}
	if err := cmd.Start(); err != nil {
		return "", false, err
	}
	data, readErr := io.ReadAll(io.LimitReader(out, IntegrationDiffLimit+1))
	if readErr != nil || len(data) > IntegrationDiffLimit {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if readErr != nil {
			return "", false, readErr
		}
		return strings.ToValidUTF8(string(data[:IntegrationDiffLimit]), "�"), true, nil
	}
	if err := cmd.Wait(); err != nil {
		if stderr.Len() != 0 {
			return "", false, errors.New(strings.TrimSpace(stderr.String()))
		}
		return "", false, err
	}
	return string(data), false, nil
}

var (
	ErrIntegrationChanged  = errors.New("The Git state changed. Refresh and try again.")
	ErrIntegrationDirty    = errors.New("Commit or move local changes before merging.")
	ErrIntegrationNoTarget = errors.New("Check out the target branch before merging.")
)

// ApplyIntegration revalidates the reviewed checkout before updating the
// target. Merge is fast-forward only and never commits someone else's files.
// Push publishes exactly the reviewed target commit without force.
func ApplyIntegration(ctx context.Context, reviewed Integration, push bool) error {
	rows, err := InspectIntegration(ctx, reviewed.Directory)
	if err != nil {
		return err
	}
	var source, target *Integration
	for i := range rows {
		row := &rows[i]
		if row.Directory == reviewed.Directory {
			source = row
		}
		if row.Branch != "" && row.Branch == reviewed.Target {
			target = row
		}
	}
	if source == nil || source.Error != "" || source.Head != reviewed.Head ||
		source.State != reviewed.State || source.Target != reviewed.Target || source.Upstream != reviewed.Upstream {
		return ErrIntegrationChanged
	}
	if push {
		if source.Branch != source.Target || source.State != NeedsPush {
			return ErrIntegrationChanged
		}
		remote, _ := git(ctx, source.Directory, "config", "--get", "branch."+source.Target+".remote")
		if remote == "" {
			remote = "origin"
		}
		branch, ok := strings.CutPrefix(source.Upstream, remote+"/")
		if !ok || branch == "" || strings.HasPrefix(remote, "-") {
			return ErrIntegrationChanged
		}
		_, err := git(ctx, source.Directory, "push", "--", remote, source.Head+":refs/heads/"+branch)
		return err
	}
	if source.State != NeedsMerge {
		return ErrIntegrationChanged
	}
	if target == nil {
		return ErrIntegrationNoTarget
	}
	if source.Dirty || target.Dirty || target.Error != "" {
		return ErrIntegrationDirty
	}
	// A non-fast-forward never opens a merge or modifies files.
	_, err = git(ctx, target.Directory, "merge", "--ff-only", "--no-edit", source.Head)
	return err
}
