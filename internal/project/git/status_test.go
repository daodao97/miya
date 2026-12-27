package git

import (
	"context"
	"path/filepath"
	"testing"
)

func TestParseRepoStatus(t *testing.T) {
	raw := "" +
		"# branch.oid 1234567890abcdef1234567890abcdef12345678\n" +
		"# branch.head feat/p10k-bar\n" +
		"# branch.upstream origin/feat/p10k-bar\n" +
		"# branch.ab +3 -2\n" +
		"1 M. N... 100644 100644 100644 a b staged.go\n" +
		"1 MM N... 100644 100644 100644 a b both.go\n" +
		"1 .M N... 100644 100644 100644 a b unstaged.go\n" +
		"2 R. N... 100644 100644 100644 a b R100 new.go\told.go\n" +
		"u UU N... 100644 100644 100644 100644 a b c conflict.go\n" +
		"? untracked.txt\n"
	st := ParseRepoStatus(raw)
	if !st.IsRepo || st.Branch != "feat/p10k-bar" || st.Upstream != "origin/feat/p10k-bar" {
		t.Fatalf("unexpected branch info: %+v", st)
	}
	if st.Commit != "1234567" || st.HeadLabel() != "feat/p10k-bar" {
		t.Fatalf("unexpected head/commit: %+v", st)
	}
	if st.Ahead != 3 || st.Behind != 2 {
		t.Fatalf("unexpected ahead/behind: %+v", st)
	}
	if st.Staged != 3 || st.Unstaged != 2 || st.Conflicted != 1 || st.Untracked != 1 {
		t.Fatalf("unexpected counts: %+v", st)
	}
}

func TestCollectRepoStatus(t *testing.T) {
	ctx := context.Background()
	nonRepo, err := CollectRepoStatus(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if nonRepo.IsRepo {
		t.Fatalf("expected non-repo for temp dir, got %+v", nonRepo)
	}

	// Repo with staged, unstaged, untracked changes from testRepo.
	dir := t.TempDir()
	testRepo(t, dir)
	st, err := CollectRepoStatus(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !st.IsRepo || st.Branch != "main" || st.Staged != 1 || st.Unstaged != 1 || st.Untracked != 1 {
		t.Fatalf("unexpected repo status: %+v", st)
	}

	// Upstream ahead/behind commits.
	remote := t.TempDir()
	runGit(t, remote, "init", "--bare", "-q")
	runGit(t, dir, "remote", "add", "origin", remote)
	runGit(t, dir, "push", "-q", "-u", "origin", "main")
	// Add 2 local commits on top of origin/main.
	writeFile(t, filepath.Join(dir, "d.txt"), "d\n")
	runGit(t, dir, "add", "d.txt")
	runGit(t, dir, "commit", "-q", "-m", "second")
	writeFile(t, filepath.Join(dir, "e.txt"), "e\n")
	runGit(t, dir, "add", "e.txt")
	runGit(t, dir, "commit", "-q", "-m", "third")
	st, err = CollectRepoStatus(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Upstream != "origin/main" || st.Ahead != 2 || st.Behind != 0 {
		t.Fatalf("expected ahead=2 behind=0, got %+v", st)
	}

	// Detached HEAD on a tag.
	runGit(t, dir, "tag", "v1.0.0")
	runGit(t, dir, "checkout", "-q", "--detach", "HEAD")
	st, err = CollectRepoStatus(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Detached || st.Tag != "v1.0.0" || st.HeadLabel() != "#v1.0.0" {
		t.Fatalf("expected detached tag #v1.0.0, got %+v", st)
	}
}
