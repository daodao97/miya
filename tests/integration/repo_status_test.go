package integration

import (
	"path/filepath"
	"testing"
	"time"

	"miya/internal/chat/model"
	"miya/internal/controller"
)

func TestHeaderShowsRepoStatus(t *testing.T) {
	syncPanel(t)
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.SetReady(true)
	c.SetStatus("")

	// Non-Git workspace does not render any repository indicator.
	tt.Frame()
	if tt.HasText("main") {
		t.Fatalf("unexpected branch text outside git repo: %v", tt.Texts())
	}

	// Create a git repository with upstream ahead/behind and local modifications.
	repo := t.TempDir()
	testRepo(t, repo)
	remote := t.TempDir()
	runGit(t, remote, "init", "--bare", "-q", "-b", "main")
	runGit(t, repo, "remote", "add", "origin", remote)
	runGit(t, repo, "push", "-q", "-u", "origin", "main")
	// Add a commit on another clone and fetch it so main is behind by 1.
	other := t.TempDir()
	runGit(t, other, "clone", "-q", remote, ".")
	writeFile(t, filepath.Join(other, "remote.txt"), "remote\n")
	runGit(t, other, "add", "remote.txt")
	runGit(t, other, "commit", "-q", "-m", "remote commit")
	runGit(t, other, "push", "-q", "origin", "main")
	runGit(t, repo, "fetch", "-q", "origin")
	// Add 2 local commits on main, then stage a change alongside unstaged and untracked files.
	writeFile(t, filepath.Join(repo, "local1.txt"), "1\n")
	runGit(t, repo, "add", "local1.txt")
	runGit(t, repo, "commit", "-q", "-m", "local 1")
	writeFile(t, filepath.Join(repo, "local2.txt"), "2\n")
	runGit(t, repo, "add", "local2.txt")
	runGit(t, repo, "commit", "-q", "-m", "local 2")
	writeFile(t, filepath.Join(repo, "staged.txt"), "staged\n")
	runGit(t, repo, "add", "staged.txt")

	c.Cwd = repo
	app.Workspace = repo
	app.ProjectPath = repo

	// New conversation (cur.ID == 0) shows repo status in the header beside Open.
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"main", "↑2", "↓1", "+1", "!1", "?1"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in header: %v", want, tt.Texts())
		}
	}

	start := time.Now().Add(-10 * time.Second).UnixMilli()
	thread := model.Thread{
		ID: 1, ServerID: "s1", Title: "Repo header", TurnID: "t1", Project: repo,
		HistoryLoaded: true, Loaded: true, StartedAtMs: start, CompletedAtMs: start + 10000,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "check", TurnID: "t1"},
			{ID: 2, Role: "assistant", Content: "done", TurnID: "t1", StartedAtMs: start, CompletedAtMs: start + 10000},
		},
	}
	c.SetThreads([]model.Thread{thread})
	c.SetActive(thread.ID)
	c.SetRevision(c.Revision() + 1)
	tt.Frame()
	tt.Frame()

	if tt.HasText("Open") {
		t.Fatalf("unexpected Open button in header: %v", tt.Texts())
	}
	panelBtn, ok := tt.Find("Show right panel")
	if !ok {
		t.Fatalf("missing Show right panel button: %v", tt.Texts())
	}
	branch, ok := tt.Find("main")
	if !ok {
		t.Fatalf("missing branch main: %v", tt.Texts())
	}
	if branch.X+branch.W > panelBtn.X {
		t.Fatalf("repo status not placed to the left of Show right panel: branch=%v panel=%v", branch, panelBtn)
	}
	if middle := panelBtn.Y + panelBtn.H/2; middle < branch.Y || middle > branch.Y+branch.H {
		t.Fatalf("repo status not vertically aligned with header buttons: branch=%v panel=%v", branch, panelBtn)
	}

	// Section pages hide chat-header repo status.
	app.Section = "Settings"
	tt.Frame()
	if tt.HasText("main") {
		t.Fatalf("unexpected repo status on Settings section: %v", tt.Texts())
	}
	app.Section = ""
	tt.Frame()

	// The header opens the combined Git and worktrees page, which still
	// offers the Review/Diff surface for the current checkout.
	if err := tt.Click("main ↑2 ↓1 +1 !1 ?1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Section != "Git" || !tt.HasText("Worktrees") {
		t.Fatalf("repo status did not open the combined Git page: %v", tt.Texts())
	}
	if err := tt.Click("Open review"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.Panel().Visible {
		t.Fatal("Git page did not open review in the right panel")
	}

	// Long branch names truncate cleanly without displacing Show right panel.
	app.HidePanel(app.Panel())
	longBranch := "feature/very-long-branch-name-for-header-overflow-verification-test"
	runGit(t, repo, "checkout", "-q", "-b", longBranch)
	thread.Busy = true
	c.SetThreads([]model.Thread{thread})
	c.SetRevision(c.Revision() + 1)
	tt.Frame()
	thread.Busy = false
	c.SetThreads([]model.Thread{thread})
	c.SetRevision(c.Revision() + 1)
	tt.Frame()
	tt.Frame()
	if !tt.HasText(longBranch) {
		t.Fatalf("missing long branch %q: %v", longBranch, tt.Texts())
	}
	longRect, _ := tt.Find(longBranch)
	panelAfter, _ := tt.Find("Show right panel")
	if longRect.W <= 100 || longRect.W > 320 || longRect.X+longRect.W > panelAfter.X || panelAfter != panelBtn {
		t.Fatalf("long branch overflowed or moved Show right panel: long=%v panel=%v->%v", longRect, panelBtn, panelAfter)
	}
}
