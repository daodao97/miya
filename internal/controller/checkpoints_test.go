package controller

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentmeta "miya/internal/agent/catalog"
	codex "miya/internal/agent/codex/native"
	"miya/internal/agent/codex/projection"
	"miya/internal/async"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/checkpoints"
	"miya/internal/memory/manager"
)

func initControllerTestRepo(t *testing.T) string {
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
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-q", "-m", "init")
	return dir
}

func TestControllerCheckpointsOverlapAlertDiffAndSafeRestore(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	repo := initControllerTestRepo(t)
	c := newBareTestController(t, repo)

	// Thread 1 starts a turn in repo and modifies main.go while running.
	t1 := model.Thread{ID: 1, Agent: agentmeta.Claude, ServerID: "conv-1", Title: "Refactor API", Busy: false}
	t2 := model.Thread{ID: 2, Agent: agentmeta.Codex, ServerID: "conv-2", Title: "Fix tests", Busy: false}
	c.SetThreads([]model.Thread{t1, t2})
	c.ProjectCache[repo] = []model.Thread{t1, t2}

	req1 := model.SendRequest{ThreadID: 1, Text: "refactor main.go"}
	c.checkpointBeforeSend(t1, &req1, repo)
	c.checkpoints.mgr.SetActiveMessageID(t1.ServerID, 10)
	if req1.TurnNote != "" {
		t.Fatalf("unexpected TurnNote when no peer is active: %q", req1.TurnNote)
	}
	c.Update(1, func(th *model.Thread) { th.Busy = true })

	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n// changed by thread 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Thread 2 starts a turn while Thread 1 is busy -> must receive overlap note!
	req2 := model.SendRequest{ThreadID: 2, Text: "update tests"}
	c.checkpointBeforeSend(t2, &req2, repo)
	if !strings.Contains(req2.TurnNote, "Refactor API") || !strings.Contains(req2.TurnNote, "main.go") {
		t.Fatalf("expected overlap TurnNote mentioning Refactor API and main.go, got:\n%s", req2.TurnNote)
	}
	// Verify TurnNote flows through memory manager PrepareInput().Text() without mutating req.Text.
	prepared := (&manager.Manager{}).PrepareInput(t2, req2, repo, "miya://codex/conv-2")
	rendered := prepared.Text(req2.Text)
	if !strings.Contains(rendered, "Refactor API") || !strings.Contains(rendered, "main.go") {
		t.Fatalf("PrepareInput.Text did not include TurnNote:\n%s", rendered)
	}
	if strings.Contains(req2.Text, "Refactor API") {
		t.Fatal("TurnNote leaked into visible req.Text")
	}
	for _, input := range []string{rendered, req2.Text + "\n\n" + req2.TurnNote} {
		content, err := json.Marshal([]map[string]string{{"type": "text", "text": input}})
		if err != nil {
			t.Fatal(err)
		}
		message, ok := projection.ItemMessage(codex.Item{Type: "userMessage", Content: content})
		if !ok || message.Content != req2.Text {
			t.Fatalf("Codex history showed the turn note: %q", message.Content)
		}
		cached := model.Message{Role: "user", Content: input}
		if display := msgfmt.Message(cached).Content; display != req2.Text {
			t.Fatalf("cached message showed the turn note: %q", display)
		}
	}

	// Mark Thread 1 finished -> triggers async EndTurn snapshot and appends diff message.
	c.Dispatch(func() {
		c.Update(1, func(th *model.Thread) { th.Busy = false })
	})
	var turnID string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c.Dispatch(func() {
			turns := c.ThreadCheckpoints(1)
			th := c.ThreadWithID(1)
			if len(turns) == 1 && turns[0].After != "" && turnAlreadyHasDiff(th.Messages) {
				turnID = turns[0].TurnID
			}
		})
		if turnID != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if turnID == "" {
		t.Fatal("timed out waiting for Thread 1 after-turn checkpoint and diff message")
	}

	var diff checkpoints.DiffResult
	var err error
	c.Dispatch(func() {
		diff, err = c.TurnCheckpointDiff(context.Background(), 1, turnID, "")
	})
	if err != nil {
		t.Fatalf("TurnCheckpointDiff: %v", err)
	}
	if diff.Total != 1 || diff.Files[0].Path != "main.go" {
		t.Fatalf("unexpected diff: %+v", diff)
	}

	// While Thread 2 is busy, RestoreCheckpoint on Thread 1 must be blocked, while preview still succeeds.
	var preview checkpoints.RestorePreview
	c.Dispatch(func() {
		c.Update(2, func(th *model.Thread) { th.Busy = true })
		preview, err = c.PreviewRestoreCheckpoint(context.Background(), 1, turnID, "main.go")
	})
	if err != nil {
		t.Fatalf("PreviewRestoreCheckpoint: %v", err)
	}
	if len(preview.Files) != 1 || preview.BlockedReason == "" {
		t.Fatalf("unexpected preview while peer busy: %+v", preview)
	}
	// The worker must use the snapshot taken when the editor opened, even
	// if the UI switches conversations before Git starts.
	fetch := c.RestorePreviewFetch(1, 10)
	if fetch == nil {
		t.Fatal("missing restore preview for the edited message")
	}
	threads := c.Threads()
	c.SetThreads(nil)
	gotPreview := fetch()
	c.SetThreads(threads)
	if !gotPreview.Available || len(gotPreview.Files) != 1 || gotPreview.Files[0] != "main.go" || gotPreview.BlockedReason == "" {
		t.Fatalf("preview lost the original thread or busy peer: %+v", gotPreview)
	}
	c.Dispatch(func() {
		_, err = c.RestoreCheckpoint(context.Background(), 1, turnID, nil)
	})
	if !errors.Is(err, checkpoints.ErrRepoBusy) {
		t.Fatalf("RestoreCheckpoint while peer busy = %v, want ErrRepoBusy", err)
	}

	// Once Thread 2 finishes, RestoreCheckpoint succeeds and restores main.go.
	var res checkpoints.RestoreResult
	c.Dispatch(func() {
		c.Update(2, func(th *model.Thread) { th.Busy = false })
		res, err = c.RestoreCheckpoint(context.Background(), 1, turnID, nil)
	})
	if err != nil {
		t.Fatalf("RestoreCheckpoint: %v", err)
	}
	if len(res.Files) != 1 || res.SavedRef == "" {
		t.Fatalf("unexpected RestoreResult: %+v", res)
	}
	got, _ := os.ReadFile(filepath.Join(repo, "main.go"))
	if string(got) != "package main\n" {
		t.Fatalf("main.go not restored: %q", string(got))
	}
}

func TestSweepCheckpointsOnceAsyncDispatchAndCancel(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	repo := initControllerTestRepo(t)

	ex := async.NewExecutor()
	quit := make(chan struct{})
	loopDone := make(chan struct{})
	go func() {
		ex.Loop(quit)
		close(loopDone)
	}()
	t.Cleanup(func() {
		close(quit)
		<-loopDone
	})

	c := newBareTestController(t, t.TempDir())
	c.Run = ex.Push
	ex.Do(func() {
		c.checkpointsManager()
		c.ProjectCache[repo] = nil
	})

	// Create an old hidden checkpoint ref whose committer date is past DefaultRetention.
	treeCmd := exec.Command("git", "-C", repo, "rev-parse", "HEAD^{tree}")
	treeOut, err := treeCmd.Output()
	if err != nil {
		t.Fatalf("rev-parse tree: %v", err)
	}
	oldTime := time.Now().Add(-checkpoints.DefaultRetention - 48*time.Hour).Format(time.RFC3339)
	commitCmd := exec.Command("git", "-C", repo, "commit-tree", strings.TrimSpace(string(treeOut)), "-m", "old checkpoint")
	commitCmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Miya",
		"GIT_AUTHOR_EMAIL=miya@localhost",
		"GIT_COMMITTER_NAME=Miya",
		"GIT_COMMITTER_EMAIL=miya@localhost",
		"GIT_AUTHOR_DATE="+oldTime,
		"GIT_COMMITTER_DATE="+oldTime,
	)
	commitOut, err := commitCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("commit-tree: %v\n%s", err, commitOut)
	}
	ref := checkpoints.RefName("expired-conv", "t1", "before")
	if out, err := exec.Command("git", "-C", repo, "update-ref", ref, strings.TrimSpace(string(commitOut))).CombinedOutput(); err != nil {
		t.Fatalf("update-ref: %v\n%s", err, out)
	}

	// Mutate ProjectCache concurrently on the executor while sweepCheckpointsOnce
	// runs off the main thread to prove there is no data race and dirs is populated.
	ex.Push(func() {
		c.ProjectCache[filepath.Join(repo, "other-non-git")] = nil
	})
	c.sweepCheckpointsOnce(context.Background())

	out, err := exec.Command("git", "-C", repo, "for-each-ref", checkpoints.RefPrefix+"/").CombinedOutput()
	if err != nil {
		t.Fatalf("for-each-ref: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("expired checkpoint ref was not swept: %q", string(out))
	}

	// Canceled context must exit promptly even if Dispatch never runs.
	c.Run = func(func()) {}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	c.sweepCheckpointsOnce(canceledCtx)
}
