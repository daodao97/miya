package checkpoints

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Tester",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Tester",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	writeTestFile(t, filepath.Join(dir, ".gitignore"), "ignored.log\n")
	writeTestFile(t, filepath.Join(dir, "app.go"), "package main\n\nfunc main() {}\n")
	writeTestFile(t, filepath.Join(dir, "staged.txt"), "initial\n")
	run("add", ".")
	run("commit", "-q", "-m", "initial")
	return dir
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestSnapshotLeavesUserIndexAndGitignoreIntact(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	mgr := NewManager()

	// User stages a change to staged.txt, modifies app.go without staging, and
	// has an ignored file + an unrelated untracked file.
	writeTestFile(t, filepath.Join(repo, "staged.txt"), "staged-by-user\n")
	gitOutput(t, repo, "add", "staged.txt")
	writeTestFile(t, filepath.Join(repo, "ignored.log"), "secret-log\n")
	writeTestFile(t, filepath.Join(repo, "user-notes.txt"), "keep me\n")

	beforeStatus := gitOutput(t, repo, "status", "--porcelain")

	// Start turn 1 and simulate agent editing app.go and creating agent.go.
	_, note, err := mgr.BeginTurn(ctx, repo, "conv-1", "turn-1", 1, nil)
	if err != nil {
		t.Fatalf("BeginTurn: %v", err)
	}
	if note != "" {
		t.Fatalf("unexpected overlap note with no peers: %q", note)
	}

	writeTestFile(t, filepath.Join(repo, "app.go"), "package main\n\nfunc main() { println(\"hi\") }\n")
	writeTestFile(t, filepath.Join(repo, "agent.go"), "package main\n")

	rec, err := mgr.EndTurn(ctx, repo, "conv-1", "turn-1")
	if err != nil {
		t.Fatalf("EndTurn: %v", err)
	}
	if rec.TotalFiles != 2 {
		t.Fatalf("TotalFiles = %d, want 2 (%+v)", rec.TotalFiles, rec.Files)
	}

	// User's staged change in staged.txt must still be staged, and ignored.log
	// must NOT appear in the snapshot diff.
	stagedDiff := gitOutput(t, repo, "diff", "--cached", "--name-only")
	if strings.TrimSpace(stagedDiff) != "staged.txt" {
		t.Fatalf("user staged index was altered: %q", stagedDiff)
	}
	for _, f := range rec.Files {
		if f.Path == "ignored.log" {
			t.Fatal("ignored.log leaked into checkpoint snapshot")
		}
	}

	// Safe restore puts back app.go and removes agent.go, while preserving the
	// user's untracked user-notes.txt and staged.txt!
	if _, err := mgr.Restore(ctx, repo, "conv-1", "turn-1", nil, true); !errors.Is(err, ErrRepoBusy) {
		t.Fatalf("Restore with busyPeers=true: got %v, want ErrRepoBusy", err)
	}

	preview, err := mgr.RestorePreview(ctx, repo, "conv-1", "turn-1", "app.go", true)
	if err != nil {
		t.Fatalf("RestorePreview: %v", err)
	}
	if len(preview.Files) != 2 || preview.BlockedReason == "" || !strings.Contains(preview.Patch, "println") {
		t.Fatalf("unexpected preview: %+v", preview)
	}

	res, err := mgr.Restore(ctx, repo, "conv-1", "turn-1", nil, false)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if len(res.Files) != 2 || !strings.HasPrefix(res.SavedRef, RefPrefix+"/conv-1/restore-") {
		t.Fatalf("unexpected RestoreResult: %+v", res)
	}

	// Verify agent.go removed, app.go restored, user-notes.txt untouched, user index untouched.
	if _, err := os.Stat(filepath.Join(repo, "agent.go")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("agent.go should be removed after restore, stat err = %v", err)
	}
	gotApp, _ := os.ReadFile(filepath.Join(repo, "app.go"))
	if string(gotApp) != "package main\n\nfunc main() {}\n" {
		t.Fatalf("app.go not restored: %q", string(gotApp))
	}
	gotNotes, err := os.ReadFile(filepath.Join(repo, "user-notes.txt"))
	if err != nil || string(gotNotes) != "keep me\n" {
		t.Fatalf("user-notes.txt was not preserved: err=%v content=%q", err, string(gotNotes))
	}
	afterStatus := gitOutput(t, repo, "status", "--porcelain")
	if afterStatus != beforeStatus {
		t.Fatalf("git status changed after restore:\nbefore:\n%s\nafter:\n%s", beforeStatus, afterStatus)
	}

	// Verify safety snapshot commit exists so the restore itself is undoable.
	savedSHA := strings.TrimSpace(gitOutput(t, repo, "rev-parse", res.SavedRef))
	if !CommitExists(ctx, repo, savedSHA) {
		t.Fatalf("safety snapshot ref %s not found", res.SavedRef)
	}

	// Verify DeleteConversation cleans up hidden refs.
	if err := mgr.DeleteConversation(ctx, repo, "conv-1"); err != nil {
		t.Fatalf("DeleteConversation: %v", err)
	}
	if refs := strings.TrimSpace(gitOutput(t, repo, "for-each-ref", RefPrefix+"/conv-1/")); refs != "" {
		t.Fatalf("refs not deleted: %q", refs)
	}
}

func TestForkConversationRemapsOnlyRetainedCheckpoints(t *testing.T) {
	ctx, repo, mgr := t.Context(), initTestRepo(t), NewManager()
	for i, turn := range []string{"first", "second", "later"} {
		if _, _, err := mgr.BeginTurn(ctx, repo, "src", turn, i+1, nil); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(repo, "staged.txt"), turn)
		if _, err := mgr.EndTurn(ctx, repo, "src", turn); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := mgr.BeginTurn(ctx, repo, "src", "unfinished", 4, nil); err != nil {
		t.Fatal(err)
	}
	if err := mgr.ForkConversation(ctx, repo, "src", "empty", nil); err != nil {
		t.Fatal(err)
	}
	if len(mgr.Turns("empty")) != 0 || gitOutput(t, repo, "for-each-ref", RefPrefix+"/empty/") != "" {
		t.Fatal("fork with no retained messages copied checkpoints")
	}

	// The branch may start its own turn before the background copy finishes.
	if _, _, err := mgr.BeginTurn(ctx, repo, "dst", "new", 30, nil); err != nil {
		t.Fatal(err)
	}
	if err := mgr.ForkConversation(ctx, repo, "src", "dst", map[int]int{1: 20, 2: 10, 4: 40}); err != nil {
		t.Fatal(err)
	}
	got := mgr.Turns("dst")
	if len(got) != 3 || got[0].MessageID != 20 || got[1].MessageID != 10 || got[2].MessageID != 30 {
		t.Fatalf("wrong checkpoint IDs or order: %+v", got)
	}
	if turn, ok := mgr.TurnIDForMessage("dst", 10); !ok || turn != "second" {
		t.Fatalf("second message mapped to %q", turn)
	}
	if turn, ok := mgr.TurnIDForMessage("src", 2); !ok || turn != "second" {
		t.Fatal("source checkpoint mapping changed")
	}
	if err := mgr.DeleteConversation(ctx, repo, "src"); err != nil {
		t.Fatal(err)
	}
	refs := gitOutput(t, repo, "for-each-ref", "--format=%(refname)", RefPrefix+"/dst/")
	if strings.Contains(refs, "/later/") || strings.Contains(refs, "/unfinished/") {
		t.Fatalf("unretained refs leaked into the branch: %s", refs)
	}
	for _, rec := range got[:2] {
		for side, sha := range map[string]string{"before": rec.Before, "after": rec.After} {
			ref := RefName("dst", rec.TurnID, side)
			if strings.TrimSpace(gitOutput(t, repo, "rev-parse", ref)) != sha {
				t.Fatalf("wrong snapshot for %s", ref)
			}
		}
	}
}

func TestOverlapNoteReportsRunningAndUncommittedPeers(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	mgr := NewManager()

	// Peer A finishes a turn leaving app.go uncommitted.
	if _, _, err := mgr.BeginTurn(ctx, repo, "peer-a", "t1", 1, nil); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(repo, "app.go"), "package main\n// edited by peer A\nfunc main() {}\n")
	if _, err := mgr.EndTurn(ctx, repo, "peer-a", "t1"); err != nil {
		t.Fatal(err)
	}

	// Peer B is currently running and has modified staged.txt.
	recB, _, err := mgr.BeginTurn(ctx, repo, "peer-b", "t1", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(repo, "staged.txt"), "edited by peer B\n")

	// Conversation C starts a turn in the same repo.
	_, note, err := mgr.BeginTurn(ctx, repo, "conv-c", "t1", 1, []ConcurrentPeer{
		{
			ConvKey:     "peer-a",
			Title:       "Fix parser",
			Agent:       "codex",
			Cwd:         repo,
			Running:     false,
			RecentFiles: mgr.RecentChangedFiles("peer-a", 3),
		},
		{
			ConvKey:       "peer-b",
			Title:         "Refactor UI",
			Agent:         "claude",
			Cwd:           repo,
			Running:       true,
			RunningBefore: recB.Before,
		},
	})
	if err != nil {
		t.Fatalf("BeginTurn conv-c: %v", err)
	}
	if !strings.Contains(note, "Refactor UI") || !strings.Contains(note, "staged.txt") {
		t.Fatalf("overlap note missing running peer info:\n%s", note)
	}
	if !strings.Contains(note, "Fix parser") || !strings.Contains(note, "app.go") {
		t.Fatalf("overlap note missing idle uncommitted peer info:\n%s", note)
	}
}

func TestSweepExpiredDeletesOldRefsOnly(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	if _, err := Snapshot(ctx, repo, RefName("old-conv", "t1", "before")); err != nil {
		t.Fatal(err)
	}
	// Using a future clock past retention deletes the ref.
	deleted, err := SweepExpired(ctx, repo, 24*time.Hour, time.Now().Add(48*time.Hour))
	if err != nil {
		t.Fatalf("SweepExpired: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}
}

func TestPutBackValidatesTargetBeforeRemovingAddedFiles(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	added := filepath.Join(repo, "keep-if-invalid.txt")
	writeTestFile(t, added, "precious\n")

	err := PutBack(ctx, repo, "0000000000000000000000000000000000000000", []ChangedFile{
		{Path: "keep-if-invalid.txt", Status: "A"},
	})
	if err == nil {
		t.Fatal("PutBack with invalid targetCommit unexpectedly succeeded")
	}
	got, readErr := os.ReadFile(added)
	if readErr != nil || string(got) != "precious\n" {
		t.Fatalf("added file was removed before read-tree validation: err=%v content=%q", readErr, string(got))
	}
}

func TestRestoreReturnsSavedRefOnPutBackFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory write permissions")
	}
	ctx := context.Background()
	repo := initTestRepo(t)
	mgr := NewManager()

	if _, _, err := mgr.BeginTurn(ctx, repo, "conv-fail", "t1", 1, nil); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(repo, "locked")
	writeTestFile(t, filepath.Join(subDir, "sub.txt"), "created\n")
	if _, err := mgr.EndTurn(ctx, repo, "conv-fail", "t1"); err != nil {
		t.Fatal(err)
	}
	// Make subDir read+exec only so Snapshot can still read locked/sub.txt,
	// while PutBack's os.Remove fails with permission denied.
	if err := os.Chmod(subDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(subDir, 0o755) })

	res, err := mgr.Restore(ctx, repo, "conv-fail", "t1", nil, false)
	if err == nil {
		t.Fatal("Restore unexpectedly succeeded when PutBack failed")
	}
	if res.SavedRef == "" {
		t.Fatal("Restore did not return SavedRef on PutBack failure")
	}
	savedSHA := strings.TrimSpace(gitOutput(t, repo, "rev-parse", res.SavedRef))
	if !CommitExists(ctx, repo, savedSHA) {
		t.Fatalf("SavedRef %s does not resolve to a commit", res.SavedRef)
	}
}

func TestRebindConversationCleansUpPendingRefsOnDelete(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	mgr := NewManager()

	if _, _, err := mgr.BeginTurn(ctx, repo, "pending-1", "t1", 1, nil); err != nil {
		t.Fatal(err)
	}
	mgr.RebindConversation("pending-1", "thread-7")
	mgr.RebindConversation("thread-7", "server-9")
	writeTestFile(t, filepath.Join(repo, "app.go"), "package main\n// edited\n")
	if _, err := mgr.EndTurn(ctx, repo, "server-9", "t1"); err != nil {
		t.Fatal(err)
	}

	if err := mgr.DeleteConversation(ctx, repo, "server-9"); err != nil {
		t.Fatalf("DeleteConversation: %v", err)
	}
	for _, prefix := range []string{"pending-1", "thread-7", "server-9"} {
		if refs := strings.TrimSpace(gitOutput(t, repo, "for-each-ref", RefPrefix+"/"+prefix+"/")); refs != "" {
			t.Fatalf("orphaned refs remain under %s: %q", prefix, refs)
		}
	}
}
