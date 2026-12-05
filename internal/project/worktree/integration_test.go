package worktree

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectIntegrationTracksLinkedAndDetachedCheckouts(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	base := run(t, repo, "rev-parse", "HEAD")
	run(t, repo, "update-ref", "refs/remotes/origin/main", base)
	run(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	dir := filepath.Join(filepath.Dir(repo), "worktree with spaces")
	run(t, repo, "worktree", "add", "--detach", dir, base)
	write(t, filepath.Join(dir, "dirty.txt"), "new\n")
	assertRow := func(want IntegrationState, dirty bool) {
		t.Helper()
		rows, err := InspectIntegration(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 {
			t.Fatalf("got %d worktrees, want 2", len(rows))
		}
		row := rows[1]
		if row.Directory != dir || row.Branch != "" || row.Target != "main" || row.Upstream != "origin/main" ||
			row.State != want || row.Dirty != dirty || row.Error != "" {
			t.Fatalf("got %+v, want detached worktree in state %d (dirty %v)", row, want, dirty)
		}
	}
	assertRow(Integrated, true)

	run(t, dir, "add", "dirty.txt")
	run(t, dir, "commit", "-qm", "fix")
	head := run(t, dir, "rev-parse", "HEAD")
	assertRow(NeedsMerge, false)

	run(t, repo, "update-ref", "refs/remotes/origin/main", head)
	assertRow(NeedsSync, false)

	run(t, repo, "update-ref", "refs/remotes/origin/main", base)
	run(t, repo, "merge", "--ff-only", head)
	assertRow(NeedsPush, false)

	run(t, repo, "update-ref", "refs/remotes/origin/main", head)
	assertRow(Integrated, false)
}

func TestInspectIntegrationFlagsCherryPickedChangesForReview(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	dir := filepath.Join(filepath.Dir(repo), "linked")
	run(t, repo, "worktree", "add", "-b", "topic", dir)
	write(t, filepath.Join(dir, "fix.txt"), "fix\n")
	run(t, dir, "add", "fix.txt")
	run(t, dir, "commit", "-qm", "fix")
	run(t, repo, "cherry-pick", "-x", run(t, dir, "rev-parse", "HEAD"))

	rows, err := InspectIntegration(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].State != InLocalTarget || rows[1].State != NeedsReview || rows[1].Branch != "topic" {
		t.Fatalf("unexpected integration rows: %+v", rows)
	}
}

func TestApplyIntegrationRefusesDirtyTargetAndPublishesReviewedCommit(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	bare := filepath.Join(filepath.Dir(repo), "origin.git")
	run(t, "", "init", "--bare", bare)
	run(t, repo, "remote", "add", "origin", bare)
	run(t, repo, "push", "-u", "origin", "main")
	dir := filepath.Join(filepath.Dir(repo), "topic")
	run(t, repo, "worktree", "add", "-b", "topic", dir)
	write(t, filepath.Join(dir, "fix.txt"), "a fix\n")
	run(t, dir, "add", "fix.txt")
	run(t, dir, "commit", "-qm", "fix")
	rows, err := InspectIntegration(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	topic := rows[1]
	patch, _, err := IntegrationDiff(ctx, topic)
	if err != nil || !strings.Contains(patch, "+a fix") {
		t.Fatalf("diff = %q, %v", patch, err)
	}
	write(t, filepath.Join(repo, "a.txt"), "local work\n")
	if err := ApplyIntegration(ctx, topic, false); err != ErrIntegrationDirty {
		t.Fatalf("merge with dirty target: %v", err)
	}
	write(t, filepath.Join(repo, "a.txt"), "one\n")
	if err := ApplyIntegration(ctx, topic, false); err != nil {
		t.Fatal(err)
	}
	rows, err = InspectIntegration(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].State != NeedsPush {
		t.Fatalf("target is %+v", rows[0])
	}
	if err := ApplyIntegration(ctx, rows[0], true); err != nil {
		t.Fatal(err)
	}
	if head := run(t, bare, "rev-parse", "refs/heads/main"); head != topic.Head {
		t.Fatalf("published %s, want %s", head, topic.Head)
	}
}
