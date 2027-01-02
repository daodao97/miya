package desktopui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/cliupdate"
	codex "miya/internal/agent/codex/native"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/interaction"
	projectmodel "miya/internal/project/model"
	"miya/internal/uiruntime"
)

func localTestApp(t *testing.T) (*App, *controller.Controller, *ui.Tester) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	uiruntime.InlineDispatch.Store(true)
	t.Cleanup(func() { uiruntime.InlineDispatch.Store(false) })
	cwd := t.TempDir()
	cc := &controller.Controller{WindowState: appmodel.WindowState{Cwd: cwd, ReferenceSource: "0123456789abcdef0123456789abcdef"}}
	cc.Ctx, cc.Cancel = context.WithCancel(context.Background())
	t.Cleanup(cc.Cancel)
	idle := func(ctx context.Context, _, _ string, _ []string) cliupdate.Info {
		<-ctx.Done()
		return cliupdate.Info{}
	}
	cc.CheckAgentCLI, cc.UpgradeAgentCLI = idle, idle
	cc.Agent, cc.SetAgent = uiruntime.CreateSignal(appmodel.AgentCodex)
	cc.DraftPermission, cc.SetDraftPermission = uiruntime.CreateSignal("")
	cc.Projects, cc.SetProjects = uiruntime.CreateSignal([]projectmodel.Project{{Name: "demo", Path: cwd}})
	cc.Threads, cc.SetThreads = uiruntime.CreateSignal([]model.Thread{})
	cc.Active, cc.SetActive = uiruntime.CreateSignal(0)
	cc.Draft, cc.SetDraft = uiruntime.CreateSignal("")
	cc.Model, cc.SetModel = uiruntime.CreateSignal("gpt-test")
	cc.Effort, cc.SetEffort = uiruntime.CreateSignal("medium")
	cc.PermissionPolicy, cc.SetPermissionPolicy = uiruntime.CreateSignal("on-request")
	cc.Locale, cc.SetLocale = uiruntime.CreateSignal("en")
	cc.Models, cc.SetModels = uiruntime.CreateSignal([]codex.Model{})
	cc.Attachments, cc.SetAttachments = uiruntime.CreateSignal([]string{})
	cc.Status, cc.SetStatus = uiruntime.CreateSignal("")
	cc.Ready, cc.SetReady = uiruntime.CreateSignal(true)
	cc.Approvals, cc.SetApprovals = uiruntime.CreateSignal([]interaction.Request{})
	cc.HistoryStatus, cc.SetHistoryStatus = uiruntime.CreateSignal("")
	cc.Revision, cc.SetRevision = uiruntime.CreateSignal(0)
	app := NewChatAppWithController(cc)
	app.Workspace = cwd
	app.ProjectName = "demo"
	app.ExpandedProject = cwd
	view := ui.NewTester(app.renderWorkspace, 960, 700)
	t.Cleanup(view.Close)
	return app, cc, view
}

func TestHeaderSearchWaitingJumpAndSingleSidebarHighlight(t *testing.T) {
	app, cc, view := localTestApp(t)
	t1 := model.Thread{ID: 1, Agent: appmodel.AgentCodex, ServerID: "s1", Title: "Running task", Busy: true, HistoryLoaded: true}
	t2 := model.Thread{ID: 2, Agent: appmodel.AgentCodex, ServerID: "s2", Title: "Blocked deploy", HistoryLoaded: true}
	cc.SetThreads([]model.Thread{t1, t2})
	cc.SetActive(1)
	cc.SetApprovals([]interaction.Request{{
		ID:       json.RawMessage(`"a1"`),
		Agent:    appmodel.AgentCodex,
		ThreadID: "s2",
		Method:   "item/commandExecution/requestApproval",
	}})
	app.Refresh()
	view.Advance(time.Second)

	// Header search button opens the conversation switcher.
	if err := view.Click(tr("Search / Switch conversations")); err != nil {
		t.Fatalf("missing header search button: %v", err)
	}
	if !app.Switcher.Open {
		t.Fatal("header search button did not open conversation switcher")
	}
	app.Switcher.Open = false
	app.Refresh()
	view.Frame()

	// Waiting pill appears when another thread waits, and clicking jumps directly to it.
	if !view.HasText("1 waiting") {
		t.Fatalf("expected header waiting pill when another thread is waiting; texts=%q", view.Texts())
	}
	if err := view.Click(tr("Next waiting conversation")); err != nil {
		t.Fatalf("failed clicking header waiting pill: %v", err)
	}
	if cc.Current().ID != 2 {
		t.Fatalf("waiting pill jumped to thread %d, want 2", cc.Current().ID)
	}

	// Once on the only waiting thread, the pill hides to keep the title bar calm.
	view.Frame()
	if view.HasText("1 waiting") {
		t.Fatalf("waiting pill should hide when already viewing the only waiting thread; texts=%q", view.Texts())
	}
}

func TestSwitcherSearchesMessageContentWithSnippet(t *testing.T) {
	projects := []model.ProjectSnapshot{{
		Name: "miya",
		Path: "/repo/miya",
		Threads: []model.Thread{
			{
				ID: 10, Agent: appmodel.AgentCodex, Title: "General cleanup", LastActivityAt: 100,
				Messages: []model.Message{
					{ID: 1, Role: "user", Content: "Fix the race in phone_receipts.go"},
					{ID: 2, Role: "assistant", Content: "Resolved the ClientSendID correlation bug in mobile_send.go cleanly."},
				},
			},
			{
				ID: 11, Agent: appmodel.AgentClaude, Title: "Unrelated chat", LastActivityAt: 200,
				Messages: []model.Message{{ID: 3, Role: "user", Content: "Update README icons"}},
			},
		},
	}}

	matches := switcherMatches(projects, "clientsendid")
	if len(matches) != 1 || matches[0].Ref.ID != 10 {
		t.Fatalf("expected content match on thread 10, got %+v", matches)
	}
	if !strings.Contains(matches[0].Snippet, "ClientSendID") {
		t.Fatalf("expected matched snippet containing ClientSendID, got %q", matches[0].Snippet)
	}
}

func TestCrossReviewInSplitPaneOpensAlternateAgentAndPrompt(t *testing.T) {
	app, cc, view := localTestApp(t)
	cc.SetThreads([]model.Thread{{
		ID: 1, Agent: appmodel.AgentCodex, ServerID: "s1", Title: "Refactor diff panel", HistoryLoaded: true,
	}})
	cc.SetActive(1)
	app.Refresh()
	view.Frame()

	alt := app.alternateReviewAgent()
	if alt == "" || alt == appmodel.AgentCodex {
		t.Skipf("no alternate agent available in test env: %q", alt)
	}
	app.CrossReviewInSplitPane(0)
	view.Frame()
	if app.panes == nil || !app.panes.IsMulti() {
		t.Fatal("CrossReviewInSplitPane did not enter multi-pane layout")
	}
	if got := cc.CurrentAgent(); got != alt {
		t.Fatalf("split review pane agent = %q, want %q", got, alt)
	}
	if draft := cc.State().Draft(); !strings.Contains(draft, "Refactor diff panel") {
		t.Fatalf("split review draft did not reference source thread: %q", draft)
	}
}

func TestAgentUpdateStatusHidesCheckingWhenNotInstalled(t *testing.T) {
	app, _ := motionApp(t)
	tt := ui.NewTester(func() {
		app.agentUpdateStatus(cliupdate.Info{Checking: true}, false)
	}, 400, 120)
	defer tt.Close()
	tt.Frame()
	if tt.HasText(tr("Checking for updates…")) {
		t.Fatalf("uninstalled agent should not display Checking for updates…: %q", tt.Texts())
	}
}

func TestNormalizeGitPanelPathAndTurnOutline(t *testing.T) {
	root := "/tmp/demo-repo"
	if got := normalizeGitPanelPath(root, "/tmp/demo-repo/internal/ui/app.go"); got != "internal/ui/app.go" {
		t.Fatalf("normalizeGitPanelPath abs = %q, want internal/ui/app.go", got)
	}
	if got := normalizeGitPanelPath(root, "./internal/ui/app.go"); got != "internal/ui/app.go" {
		t.Fatalf("normalizeGitPanelPath rel = %q, want internal/ui/app.go", got)
	}

	app, cc, view := localTestApp(t)
	cc.SetThreads([]model.Thread{{
		ID:      1,
		Title:   "Long discussion",
		Agent:   appmodel.AgentCodex,
		Project: cc.State().Cwd,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "Step one prompt"},
			{ID: 2, Role: "assistant", Content: "Step one reply"},
			{ID: 3, Role: "user", Content: "Step two prompt"},
			{ID: 4, Role: "assistant", Content: "Step two reply"},
		},
	}})
	cc.SetActive(1)
	app.Refresh()
	view.Frame()

	app.openTurnOutline()
	view.Frame()
	if !app.TurnOutlineOpen {
		t.Fatal("openTurnOutline did not open dialog")
	}
	if !view.HasText("Step one prompt") || !view.HasText("Step two prompt") {
		t.Fatalf("turn outline missing prompt rows: %q", view.Texts())
	}
}

func TestOmnibarMergesDiskHistoryAndMemoryHitsAndHandoffToAgent(t *testing.T) {
	projects := []model.ProjectSnapshot{{
		Name: "miya",
		Path: "/repo/miya",
		Threads: []model.Thread{
			{ID: 1, Title: "Loaded thread", Agent: appmodel.AgentCodex, Messages: []model.Message{{Role: "user", Content: "check panic_token_xyz"}}},
			{ID: 2, Title: "Older unloaded thread", Agent: appmodel.AgentClaude, ServerID: "old-2"},
		},
	}}
	remote := appmodel.OmnibarSearchResult{
		Query: "panic_token_xyz",
		Threads: []appmodel.OmnibarThreadHit{
			{ThreadID: 1, Snippet: "duplicate ignored", Source: "disk"},
			{ThreadID: 2, Snippet: "…fixed panic_token_xyz on disk…", Source: "disk"},
		},
		Memories: []appmodel.OmnibarMemoryHit{
			{ID: "mem-1", Scope: "project", ProjectName: "miya", Kind: "fact", Content: "panic_token_xyz is a regression marker", Snippet: "panic_token_xyz is a regression marker"},
		},
	}
	rows := mergeOmnibarRows(projects, "panic_token_xyz", remote)
	if len(rows) != 3 {
		t.Fatalf("mergeOmnibarRows returned %d rows, want 3 (1 loaded + 1 disk + 1 memory)", len(rows))
	}
	if !rows[1].fromDisk || rows[1].thread == nil || rows[1].thread.Ref.ID != 2 {
		t.Fatalf("expected row 1 to be disk hit for thread 2, got %+v", rows[1])
	}
	if rows[2].memoryHit == nil || rows[2].memoryHit.ID != "mem-1" {
		t.Fatalf("expected row 2 to be memory hit mem-1, got %+v", rows[2])
	}

	app, cc, view := localTestApp(t)
	cc.SetThreads([]model.Thread{{
		ID:       10,
		ServerID: "sess-10",
		Agent:    appmodel.AgentCodex,
		Title:    "Backend API redesign",
		Project:  cc.State().Cwd,
	}})
	cc.SetActive(10)
	app.Refresh()
	view.Frame()

	app.HandoffToAgent(appmodel.AgentClaude)
	view.Frame()
	if got := cc.CurrentAgent(); got != appmodel.AgentClaude {
		t.Fatalf("HandoffToAgent selected agent %q, want %q", got, appmodel.AgentClaude)
	}
	if draft := cc.State().Draft(); !strings.Contains(draft, "Backend API redesign") {
		t.Fatalf("HandoffToAgent draft missing thread reference: %q", draft)
	}
}

func TestOpenAutomationDraftFromWorkItemKeepsDisabled(t *testing.T) {
	app, cc, _ := localTestApp(t)
	app.OpenAutomationDraftFromWorkItem(appmodel.WorkItem{
		Title:         "Nightly link audit",
		Detail:        "Verified 120 docs links cleanly.",
		WorkspacePath: cc.State().Cwd,
		CheckCommand:  "go test ./docs/...",
	})
	if app.Section != "Automations" || app.Autos.Page != "form" {
		t.Fatalf("expected Automations form, got section=%q page=%q", app.Section, app.Autos.Page)
	}
	if app.Autos.enable {
		t.Fatal("automation draft created from accepted work item must default to disabled (enable=false)")
	}
	if !strings.Contains(app.Autos.Request, "Nightly link audit") || !strings.Contains(app.Autos.Request, "go test ./docs/...") {
		t.Fatalf("unexpected pre-filled automation request:\n%s", app.Autos.Request)
	}
}
