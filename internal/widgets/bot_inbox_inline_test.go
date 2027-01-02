package widgets

import (
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/interaction"
)

func TestWorkFeedInlineQuestionAndApprovalDecisions(t *testing.T) {
	threadQ := model.Thread{ID: 1, Agent: appmodel.AgentCodex, ServerID: "s-q", Title: "Export CSV encoding"}
	threadA := model.Thread{ID: 2, Agent: appmodel.AgentClaude, ServerID: "s-a", Title: "Run release tests"}
	reqQ := interaction.Request{
		ID:       json.RawMessage(`"q1"`),
		Agent:    appmodel.AgentCodex,
		ThreadID: "s-q",
		Method:   "item/tool/requestUserInput",
		Questions: []interaction.Question{{
			ID:       "enc",
			Question: "Which Excel encoding should we export?",
			Options: []interaction.Option{
				{Label: "UTF-8 with BOM", Description: "Best for modern Excel"},
				{Label: "GB18030", Description: "Legacy Windows Excel"},
			},
		}},
	}
	reqA := interaction.Request{
		ID:       json.RawMessage(`"a1"`),
		Agent:    appmodel.AgentClaude,
		ThreadID: "s-a",
		Method:   "item/commandExecution/requestApproval",
		Command:  "go test ./...",
		Reason:   "Verify export regression tests",
	}

	var answered []interaction.Response
	var answeredIDs []string
	var opened []int
	feed := &WorkFeed{}
	feed.data.Items = nil

	view := WorkView{
		Source:     "local",
		Capability: &model.CollaborationStatus{Version: 1, Operations: []string{"work_inbox"}},
		Call: func(_ appmodel.CollaborationRequest, done func(json.RawMessage, error)) {
			done(json.RawMessage(`{}`), nil)
		},
		Refresh:   func() {},
		Open:      func(th model.Thread) { opened = append(opened, th.ID) },
		Waiting:   []model.Thread{threadQ, threadA},
		Approvals: []interaction.Request{reqQ, reqA},
		AnswerRequest: func(req interaction.Request, resp interaction.Response) {
			answeredIDs = append(answeredIDs, string(req.ID))
			answered = append(answered, resp)
		},
		Palette: DesktopInboxPalette(),
		Font:    13.5,
	}

	if snapDir := os.Getenv("MIYA_SNAPSHOT"); snapDir != "" {
		_ = os.MkdirAll(snapDir, 0o755)
		for _, dark := range []bool{false, true} {
			snapFeed := &WorkFeed{}
			snapView := view
			snap := ui.NewTester(func() {
				ui.Current().SetTheme(ApplyDesktopPalette(dark))
				snapView.Palette = DesktopInboxPalette()
				snapFeed.Draw(snapView)
			}, 760, 700)
			snap.SetDark(dark)
			snap.Frame()
			name := "inbox-inline-decision-light.png"
			if dark {
				name = "inbox-inline-decision-dark.png"
			}
			if f, err := os.Create(filepath.Join(snapDir, name)); err == nil {
				_ = png.Encode(f, snap.Image())
				_ = f.Close()
			}
			snap.Close()
		}
		ApplyDesktopPalette(false)
		view.Palette = DesktopInboxPalette()
	}
	tt := ui.NewTester(func() {
		ui.Current().SetTheme(ApplyDesktopPalette(false))
		feed.Draw(view)
	}, 760, 700)
	defer tt.Close()
	tt.Frame()

	// Answer single-choice question in place without opening the conversation.
	if !tt.HasText("Which Excel encoding should we export?") {
		t.Fatalf("missing inline question text: %q", tt.Texts())
	}
	if err := tt.Click("UTF-8 with BOM"); err != nil {
		t.Fatalf("failed clicking inline question option: %v", err)
	}
	if len(answered) != 1 || answeredIDs[0] != `"q1"` || answered[0].Action != interaction.Submit || answered[0].Answers["enc"] != "UTF-8 with BOM" {
		t.Fatalf("unexpected inline question response: ids=%v resp=%+v", answeredIDs, answered)
	}
	if len(opened) != 0 {
		t.Fatalf("inline question answer unexpectedly navigated away: opened=%v", opened)
	}

	// Approve command in place when command + reason are shown.
	if !tt.HasText("go test ./...") {
		t.Fatalf("missing inline approval command: %q", tt.Texts())
	}
	if err := tt.Click("Allow once"); err != nil {
		t.Fatalf("failed clicking inline approval: %v", err)
	}
	if len(answered) != 2 || answeredIDs[1] != `"a1"` || answered[1].Action != interaction.Allow {
		t.Fatalf("unexpected inline approval response: ids=%v resp=%+v", answeredIDs, answered)
	}
	if len(opened) != 0 {
		t.Fatalf("inline approval unexpectedly navigated away: opened=%v", opened)
	}
}

func TestWorkRequestInlineSafetyGuards(t *testing.T) {
	// Secret question or multi-select question must stay in full conversation view.
	secret := interaction.Request{
		ID: json.RawMessage(`"s1"`), Method: "item/tool/requestUserInput",
		Questions: []interaction.Question{{ID: "k", IsSecret: true, Options: []interaction.Option{{Label: "A"}}}},
	}
	if workRequestInlineSupported(secret) {
		t.Fatal("secret question must not render inline")
	}
	// Approval without command/reason/message lacks enough detail to authorize inline.
	opaque := interaction.Request{ID: json.RawMessage(`"a2"`), Method: "item/commandExecution/requestApproval"}
	if workRequestInlineSupported(opaque) {
		t.Fatal("opaque approval without details must not render inline")
	}
}

func TestWorkFeedAdvisoriesDriftAndSaveAsAutomation(t *testing.T) {
	now := time.Now()
	inbox := appmodel.WorkInbox{
		Revision: 3,
		Conflicts: []appmodel.WorkWorkspaceConflict{{
			Workspace:        "miya",
			WorkspacePath:    "/repo/miya",
			Count:            2,
			Titles:           []string{"Refactor auth", "Update token refresh"},
			OverlappingPaths: []string{"internal/auth/token.go"},
			CanOpenGit:       true,
		}},
		StalledCoordinators: []appmodel.WorkCoordinatorAlert{{
			ParentRef:        "miya://thread/0123456789abcdef0123456789abcdef/codex/parent",
			Owner:            "Ops Bot",
			CompletedCount:   2,
			LatestFinishedAt: now.Add(-6 * time.Minute),
			TaskTitles:       []string{"Audit logs", "Check quotas"},
		}},
		Items: []appmodel.WorkItem{{
			ID:                 "task-accepted-1",
			Revision:           1,
			Title:              "Reconcile daily billing",
			Owner:              "Ops Bot",
			Workspace:          "miya",
			WorkspacePath:      "/repo/miya",
			Agent:              "Codex",
			Kind:               string(dg.Completed),
			Detail:             "Matched all 4 upstream channels with zero variance.",
			ResultAvailability: dg.ResultAvailable,
			VerificationBasis:  "agent_only",
			Reviewable:         true,
			AcceptedAt:         now.Add(-2 * time.Minute),
			FinishedAt:         now.Add(-3 * time.Minute),
			RunGitCommit:       "1a2b3c4",
			CurrentGitCommit:   "9f8e7d6",
			WorkspaceDrifted:   true,
			Deliverables: []appmodel.WorkArtifact{
				{Label: "billing.csv", RelPath: "reports/billing.csv", Kind: "report", Status: "ready", Drift: "modified"},
				{Label: "summary.md", RelPath: "reports/summary.md", Kind: "report", Status: "ready", Drift: "unchanged"},
			},
		}},
	}
	payload, _ := json.Marshal(inbox)

	var savedItem *appmodel.WorkItem
	var openedGit string
	var openedParent string

	makeView := func(dark bool) WorkView {
		ApplyDesktopPalette(dark)
		return WorkView{
			Source:     "local",
			Capability: &model.CollaborationStatus{Version: 1, Operations: []string{"work_inbox", "review_result"}},
			Call: func(_ appmodel.CollaborationRequest, done func(json.RawMessage, error)) {
				done(payload, nil)
			},
			Refresh: func() {},
			OpenRef: func(ref string) { openedParent = ref },
			OpenGit: func(ws string) { openedGit = ws },
			OpenArtifact: func(appmodel.WorkArtifact) error { return nil },
			SaveAsAutomation: func(it appmodel.WorkItem) {
				cp := it
				savedItem = &cp
			},
			Palette: DesktopInboxPalette(),
			Font:    13.5,
		}
	}

	if snapDir := os.Getenv("MIYA_SNAPSHOT"); snapDir != "" {
		_ = os.MkdirAll(snapDir, 0o755)
		for _, dark := range []bool{false, true} {
			sf := &WorkFeed{source: "local", selected: "task-accepted-1"}
			sv := makeView(dark)
			snap := ui.NewTester(func() {
				ui.Current().SetTheme(ApplyDesktopPalette(dark))
				sv.Palette = DesktopInboxPalette()
				sf.Draw(sv)
			}, 780, 680)
			snap.SetDark(dark)
			snap.Frame()
			name := "inbox-trust-advisories-light.png"
			if dark {
				name = "inbox-trust-advisories-dark.png"
			}
			if f, err := os.Create(filepath.Join(snapDir, name)); err == nil {
				_ = png.Encode(f, snap.Image())
				_ = f.Close()
			}
			snap.Close()
		}
		ApplyDesktopPalette(false)
	}

	feed := &WorkFeed{source: "local", selected: "task-accepted-1"}
	v := makeView(false)
	tt := ui.NewTester(func() {
		ui.Current().SetTheme(ApplyDesktopPalette(false))
		feed.Draw(v)
	}, 780, 680)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("2 active tasks share workspace miya") {
		t.Fatalf("missing conflict advisory banner: %q", tt.Texts())
	}
	if !tt.HasText("Ops Bot · 2 completed results with no follow-up yet") {
		t.Fatalf("missing stalled coordinator alert: %q", tt.Texts())
	}
	if !tt.HasText("Workspace changed since this run (1a2b3c4 → 9f8e7d6) · Accepted on an earlier state") {
		t.Fatalf("missing drift warning on accepted item: %q", tt.Texts())
	}
	if !tt.HasText("billing.csv · Modified") || !tt.HasText("summary.md · Unchanged") {
		t.Fatalf("missing deliverable drift badges: %q", tt.Texts())
	}
	if err := tt.Click("Open conversation"); err != nil {
		t.Fatalf("failed clicking stalled coordinator open: %v", err)
	}
	if openedParent == "" {
		t.Fatal("stalled coordinator open callback not invoked")
	}
	if err := tt.Click("View Git diff"); err != nil {
		t.Fatalf("failed clicking conflict View Git diff: %v", err)
	}
	if openedGit != "/repo/miya" {
		t.Fatalf("openedGit = %q, want /repo/miya", openedGit)
	}
	if err := tt.Click("Save as automation…"); err != nil {
		t.Fatalf("failed clicking Save as automation…: %v", err)
	}
	if savedItem == nil || savedItem.ID != "task-accepted-1" {
		t.Fatalf("SaveAsAutomation callback got %+v", savedItem)
	}
	prompt := AutomationDraftPromptFromWorkItem(*savedItem)
	if !strings.Contains(prompt, "Reconcile daily billing") || !strings.Contains(prompt, "reports/billing.csv") {
		t.Fatalf("unexpected automation draft prompt:\n%s", prompt)
	}
}
