package integration

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"miya/internal/chat/model"
	"miya/internal/controller"
	projectmodel "miya/internal/project/model"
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
	app.Refresh()

	// New conversation (cur.ID == 0) shows repo status in the header, not a duplicate branch pill on the home screen.
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"main", "↑2", "↓1", "+1", "!1", "?1"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in header: %v", want, tt.Texts())
		}
	}
	mainCount := 0
	for _, text := range tt.Texts() {
		if text == "main" {
			mainCount++
		}
	}
	if mainCount != 1 {
		t.Fatalf("expected branch name only once (in header), got %d occurrences: %v", mainCount, tt.Texts())
	}
	if tt.HasText("· 3") {
		t.Fatalf("unexpected duplicate repo pill on new-thread home page: %v", tt.Texts())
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
	app.Refresh()
	tt.Frame()
	if tt.HasText("main") {
		t.Fatalf("unexpected repo status on Settings section: %v", tt.Texts())
	}
	app.Section = ""
	app.Refresh()
	tt.Frame()

	// The header opens Git beside the current conversation.
	if err := tt.Click("main ↑2 ↓1 +1 !1 ?1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Section != "" || !app.Panel().Visible || !tt.HasText("check") || !tt.HasText("a.txt") || !tt.HasText("Worktrees") {
		t.Fatalf("Git did not open beside the conversation: %v", tt.Texts())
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

func TestGitPanelFollowsTheCurrentProject(t *testing.T) {
	syncPanel(t)
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	first, second := c.Cwd, t.TempDir()
	for _, project := range []struct{ root, name string }{{first, "alpha"}, {second, "beta"}} {
		testRepo(t, project.root)
		runGit(t, project.root, "worktree", "add", "-q", "-b", project.name+"-linked", filepath.Join(t.TempDir(), project.name))
		writeFile(t, filepath.Join(project.root, project.name+"-only.txt"), project.name)
	}
	c.SetProjects([]projectmodel.Project{{Name: "Alpha", Path: first}, {Name: "Beta", Path: second}})
	clickPanelToggle(t, tt, "Show right panel")
	if err := tt.Click("Git"); err != nil {
		t.Fatal(err)
	}
	assertScoped := func(want, exclude string) {
		t.Helper()
		text := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(text, want) || strings.Contains(text, exclude) {
			t.Fatalf("want %q and no %q in Git panel: %s", want, exclude, text)
		}
	}
	assertScoped("alpha-only.txt", "beta-only.txt")
	if err := tt.Click("Worktrees"); err != nil {
		t.Fatal(err)
	}
	assertScoped("alpha-linked", "beta-linked")
	c.Cwd = second
	app.Refresh()
	tt.Frame()
	assertScoped("beta-linked", "alpha-linked")
	if err := tt.Click("Changes"); err != nil {
		t.Fatal(err)
	}
	assertScoped("beta-only.txt", "alpha-only.txt")
}
