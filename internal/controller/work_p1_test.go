package controller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/automation"
	"miya/internal/bot"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/notification"
	projectmodel "miya/internal/project/model"
)

type p1StubAutoHost struct{ c *Controller }

func (h p1StubAutoHost) Dispatch(f func())                     { f() }
func (h p1StubAutoHost) Submit(model.SendRequest) int          { return 0 }
func (h p1StubAutoHost) Thread(id int) model.Thread            { return h.c.ThreadWithID(id) }
func (h p1StubAutoHost) UpdateThread(int, func(*model.Thread)) {}
func (h p1StubAutoHost) AwaitsUser(model.Thread) bool          { return false }
func (h p1StubAutoHost) Outcome(int) (string, string)          { return "", "" }
func (h p1StubAutoHost) AutoReport(model.Thread) *automation.Report {
	return nil
}
func (h p1StubAutoHost) Deliver(notification.Notice) {}
func (h p1StubAutoHost) SyncLoginItem(bool)          {}
func (h p1StubAutoHost) Changed() {
	h.c.AutomationRevision++
	if h.c.Revision != nil && h.c.SetRevision != nil {
		h.c.SetRevision(h.c.Revision() + 1)
	}
}
func (h p1StubAutoHost) AddWorkspace(string)    {}
func (h p1StubAutoHost) RemoveWorkspace(string) {}

func newP1TestController(t *testing.T, projectDir string) *Controller {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MIYA_SERVICE", "0")
	c := newChatController()
	t.Cleanup(c.Cancel)
	c.Run = func(f func()) { f() }
	c.Cwd = projectDir
	c.SetProjects([]projectmodel.Project{{Name: filepath.Base(projectDir), Path: projectDir}})
	c.InitBots(t.TempDir())
	c.Collaboration = NewCollaboration(c, t.TempDir())
	t.Cleanup(c.Collaboration.Stop)
	return c
}

func TestWorkInboxResultUnavailablePausedFixedAndChainDedup(t *testing.T) {
	proj := t.TempDir()
	c := newP1TestController(t, proj)
	origin := model.Thread{ID: 10, Agent: model.AgentCodex, ServerID: "origin-1", Title: "Origin chat", HistoryLoaded: true}
	worker := model.Thread{ID: 11, Agent: model.AgentCodex, ServerID: "worker-1", Title: "Worker chat", HistoryLoaded: true}
	otherWorker := model.Thread{ID: 12, Agent: model.AgentCodex, ServerID: "worker-2", Title: "Other worker", HistoryLoaded: true}
	c.SetThreads([]model.Thread{origin, worker, otherWorker})
	c.ProjectCache[proj] = []model.Thread{origin, worker, otherWorker}

	fromRef := c.ThreadRef(origin).URL()
	workerRef := c.ThreadRef(worker).URL()
	otherRef := c.ThreadRef(otherWorker).URL()
	m := c.Collaboration.Manager

	// 1. First round: completed + result unavailable -> must surface "No report received", not reviewable.
	t1, err := m.Create(dg.StartInput{
		From: fromRef, RequestID: "r1", Target: workerRef, Agent: model.AgentCodex,
		Workspace: proj, Title: "Audit logs", Prompt: "Check logs", Notify: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Observe(dg.Event{TaskID: t1.ID, Target: workerRef, State: dg.Completed, Result: dg.Result{Text: ""}}); err != nil {
		t.Fatal(err)
	}

	inbox1 := c.workInbox()
	if len(inbox1.Items) != 1 {
		t.Fatalf("expected 1 item, got %+v", inbox1.Items)
	}
	item1 := inbox1.Items[0]
	if item1.ID != t1.ID || item1.ResultAvailability != dg.ResultUnavailable || !item1.Waiting || item1.Reviewable || item1.VerificationBasis != "agent_only" {
		t.Fatalf("unexpected first-round unavailable item: %+v", item1)
	}

	// 2. Pause receiving on origin, then run continuation round (PreviousTaskID=t1) with result text.
	if err := m.Pause(fromRef, true); err != nil {
		t.Fatal(err)
	}
	t2, err := m.Create(dg.StartInput{
		From: fromRef, RequestID: "r2", Target: workerRef, PreviousTaskID: t1.ID,
		Agent: model.AgentCodex, Workspace: proj, Title: "Audit logs", Prompt: "Submit report", Notify: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Observe(dg.Event{TaskID: t2.ID, Target: workerRef, State: dg.Completed, Result: dg.Result{Text: "Final audit report: 0 critical findings."}}); err != nil {
		t.Fatal(err)
	}

	// 3. Unrelated task with same title must NOT be swallowed.
	tOther, err := m.Create(dg.StartInput{
		From: fromRef, RequestID: "r-other", Target: otherRef,
		Agent: model.AgentCodex, Workspace: proj, Title: "Audit logs", Prompt: "Different matter", Notify: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Observe(dg.Event{TaskID: tOther.ID, Target: otherRef, State: dg.Completed, Result: dg.Result{Text: "Separate report"}}); err != nil {
		t.Fatal(err)
	}

	// 4. Failed predecessor whose successor is still Running must NOT be swallowed.
	tFail, err := m.Create(dg.StartInput{
		From: fromRef, RequestID: "r-fail", Target: workerRef,
		Agent: model.AgentCodex, Workspace: proj, Title: "Deploy check", Prompt: "Run check", Notify: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Observe(dg.Event{TaskID: tFail.ID, Target: workerRef, State: dg.Failed, Result: dg.Result{Error: "network timeout"}}); err != nil {
		t.Fatal(err)
	}
	tRetry, err := m.Create(dg.StartInput{
		From: fromRef, RequestID: "r-retry", Target: workerRef, PreviousTaskID: tFail.ID,
		Agent: model.AgentCodex, Workspace: proj, Title: "Deploy check", Prompt: "Retry check", Notify: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Observe(dg.Event{TaskID: tRetry.ID, Target: workerRef, State: dg.Running, Progress: "Retrying…"}); err != nil {
		t.Fatal(err)
	}

	inbox2 := c.workInbox()
	byID := map[string]appmodel.WorkItem{}
	for _, it := range inbox2.Items {
		byID[it.ID] = it
	}
	// t1 folded into t2; tOther separate; tFail NOT swallowed while tRetry is still running.
	if _, leaked := byID[t1.ID]; leaked {
		t.Fatalf("superseded unavailable round t1 should fold into t2: %+v", inbox2.Items)
	}
	got2, ok := byID[t2.ID]
	if !ok {
		t.Fatalf("missing t2 in inbox: %+v", inbox2.Items)
	}
	if got2.ResultAvailability != dg.ResultAvailable || !strings.Contains(got2.Detail, "Final audit report") {
		t.Fatalf("t2 missing fixed result: %+v", got2)
	}
	if got2.Notification != string(dg.NotifyPending) || !got2.ReceivingPaused || !got2.Reviewable || got2.Waiting {
		t.Fatalf("t2 paused delivery metadata wrong: %+v", got2)
	}
	if len(got2.Attempts) != 2 || got2.Attempts[0].ID != t1.ID || got2.Attempts[1].ID != t2.ID {
		t.Fatalf("t2 missing 2-attempt history: %+v", got2.Attempts)
	}
	if _, ok := byID[tOther.ID]; !ok {
		t.Fatal("unrelated task with same title was mistakenly swallowed")
	}
	if _, ok := byID[tFail.ID]; !ok {
		t.Fatal("unresolved failed predecessor was mistakenly swallowed before successor succeeded")
	}

	// Reading and accepting t2 must respect receiving_paused (never unpause or trigger delivery).
	revArgs, _ := json.Marshal(appmodel.ResultReview{Source: c.ReferenceSource, ID: t2.ID, Revision: got2.Revision, Accept: true})
	reply, err := c.CollaborationUserOp(appmodel.CollaborationRequest{Operation: "review_result", Arguments: revArgs})
	if err != nil {
		t.Fatalf("review_result failed: %v", err)
	}
	if work, ok := reply.(async.Reply); ok {
		if _, err := work(); err != nil {
			t.Fatalf("review_result async failed: %v", err)
		}
	}
	if !m.Paused(fromRef) {
		t.Fatal("accepting fixed result unpaused receiving_paused")
	}
	// Verify ClaimDelivery still refuses to deliver while paused.
	if d, err := m.ClaimDelivery(fromRef); err != nil || d.ID != "" {
		t.Fatalf("paused receiver received unexpected delivery: %+v %v", d, err)
	}
}

func TestResolveWorkArtifactsSecurityBoundaries(t *testing.T) {
	proj := t.TempDir()
	outsideDir := t.TempDir()
	c := newP1TestController(t, proj)
	botView, err := c.CreateBot(bot.CreateInput{Name: "Scout", Agent: model.AgentCodex, Policy: "on-request"})
	if err != nil {
		t.Fatal(err)
	}

	// Create valid files inside project and outside secret file.
	imgPath := filepath.Join(proj, "shot.png")
	repPath := filepath.Join(proj, "docs", "report.md")
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	botFile := filepath.Join(botView.HomePath, "SOUL.md")
	if err := os.MkdirAll(filepath.Dir(repPath), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{imgPath, repPath, outsideFile} {
		if err := os.WriteFile(f, []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(botFile, []byte("private"), 0o600)

	// Symlink inside project escaping to outsideFile.
	escapeLink := filepath.Join(proj, "escape.txt")
	if err := os.Symlink(outsideFile, escapeLink); err != nil {
		t.Fatal(err)
	}

	// Unreadable file inside project (non-root Unix only).
	noPermPath := filepath.Join(proj, "locked.txt")
	if err := os.WriteFile(noPermPath, []byte("locked"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(noPermPath, 0o644) })

	roots := c.allowedArtifactRoots()
	if roots[filepath.Clean(botView.HomePath)] {
		t.Fatal("bot private home must never be an authorized deliverable root")
	}

	cases := []struct {
		name      string
		workspace string
		raw       string
		wantStat  string
		wantKind  string
	}{
		{"valid-image", proj, "shot.png", "ready", "image"},
		{"valid-report-abs", proj, repPath, "ready", "report"},
		{"missing-file", proj, "missing.md", "missing", "report"},
		{"relative-traversal", proj, "../secret.txt", "outside", "file"},
		{"absolute-outside", proj, outsideFile, "outside", "file"},
		{"symlink-escape", proj, "escape.txt", "outside", "file"},
		{"directory-not-regular", proj, "docs", "unauthorized", "file"},
		{"unregistered-workspace", outsideDir, outsideFile, "unauthorized", "file"},
		{"bot-home-unauthorized", botView.HomePath, botFile, "unauthorized", "report"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveWorkArtifact(roots, tc.workspace, tc.raw, true)
			if got.Status != tc.wantStat {
				t.Fatalf("ResolveWorkArtifact(%q, %q) status = %q, want %q (%+v)", tc.workspace, tc.raw, got.Status, tc.wantStat, got)
			}
			if tc.wantStat == "ready" && (got.Project != filepath.Clean(tc.workspace) || got.RelPath == "" || got.Kind != tc.wantKind) {
				t.Fatalf("unexpected ready artifact: %+v", got)
			}
			if tc.wantStat != "ready" && (got.Project != "" || got.RelPath != "") {
				t.Fatalf("blocked artifact leaked project/relpath: %+v", got)
			}
		})
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		got := ResolveWorkArtifact(roots, proj, "locked.txt", true)
		if got.Status != "unauthorized" {
			t.Fatalf("expected unauthorized for chmod 000 file, got %+v", got)
		}
	}
}

func TestWorkInboxAutomationAcceptanceFollowUpAndSchedule(t *testing.T) {
	proj := t.TempDir()
	c := newP1TestController(t, proj)
	now := time.Date(2026, 11, 15, 10, 0, 0, 0, time.Local)
	c.Auto = automation.NewRunner(p1StubAutoHost{c: c}, filepath.Join(t.TempDir(), "automations.json"))
	c.Auto.Now = func() time.Time { return now }

	// Create valid report artifact in project.
	reportFile := filepath.Join(proj, "summary.md")
	if err := os.WriteFile(reportFile, []byte("# Report\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	autoThread := model.Thread{ID: 30, Agent: model.AgentCodex, ServerID: "auto-run-1", Title: "Daily audit", HistoryLoaded: true}
	c.SetThreads([]model.Thread{autoThread})
	c.ProjectCache[proj] = []model.Thread{autoThread}

	run0Start := now.Add(-2 * time.Hour)
	run1Start := now.Add(-1 * time.Hour)
	c.Auto.Store.Automations = []automation.Automation{{
		ID:           "audit",
		Name:         "Daily Audit",
		Project:      proj,
		Agent:        model.AgentCodex,
		Schedule:     "0 9 * * *",
		Check:        "go test ./...",
		Instructions: "Audit",
		Enabled:      true,
	}}
	c.Auto.Store.Runs["audit"] = []automation.Run{
		{
			Started:  run0Start,
			Finished: run0Start.Add(2 * time.Minute),
			Result:   automation.Passed,
			Verdict:  automation.VerdictVerified,
			Summary:  "Baseline",
			Report: &automation.Report{
				Summary:  "Baseline",
				Coverage: &automation.Coverage{Expected: 10, Included: 10},
				Metrics:  []automation.Metric{{Name: "Pass rate", Value: "96.0", Unit: "%"}},
			},
		},
		{
			Started:  run1Start,
			Finished: run1Start.Add(2 * time.Minute),
			Thread:   autoThread.ID,
			ServerID: autoThread.ServerID,
			Result:   automation.Passed,
			Verdict:  automation.VerdictVerified,
			Summary:  "Current audit",
			Report: &automation.Report{
				Summary:         "Current audit",
				NeedsAcceptance: true,
				Coverage:        &automation.Coverage{Expected: 10, Included: 10},
				Metrics:         []automation.Metric{{Name: "Pass rate", Value: "98.5", Unit: "%"}},
				Artifacts:       []string{"summary.md", "/etc/passwd"},
			},
		},
	}

	inbox := c.workInbox()
	if len(inbox.Items) != 1 {
		t.Fatalf("expected 1 automation item in inbox, got %+v", inbox.Items)
	}
	it := inbox.Items[0]
	if it.Automation != "audit" || it.Kind != automation.AttentionAcceptance || it.VerificationBasis != "check_passed" || !it.Reviewable || it.ReportVersion == "" {
		t.Fatalf("unexpected automation work item: %+v", it)
	}
	if len(it.Metrics) != 1 || !it.Metrics[0].Comparable || it.Metrics[0].DeltaText != "+2.5 pp" {
		t.Fatalf("unexpected metric delta in work item: %+v", it.Metrics)
	}
	if len(it.Deliverables) != 2 || it.Deliverables[0].Status != "ready" || it.Deliverables[1].Status != "outside" {
		t.Fatalf("unexpected deliverables: %+v", it.Deliverables)
	}

	// Schedule "Check back later" (2 hours) on the automation run and retry idempotently.
	schedArgs, _ := json.Marshal(appmodel.WorkFollowUpSchedule{
		Source:     c.ReferenceSource,
		RequestID:  "sched-auto-1",
		Automation: "audit",
		RunStarted: run1Start,
		Preset:     dg.FollowUpPreset2Hours,
		Note:       "Re-verify after deployment",
	})
	callOp := func(op string, raw json.RawMessage) (any, error) {
		res, err := c.CollaborationUserOp(appmodel.CollaborationRequest{Operation: op, Arguments: raw})
		if err != nil {
			return nil, err
		}
		if work, ok := res.(async.Reply); ok {
			return work()
		}
		return res, nil
	}
	fu1, err := callOp("schedule_follow_up", schedArgs)
	if err != nil {
		t.Fatalf("schedule_follow_up failed: %v", err)
	}
	fu2, err := callOp("schedule_follow_up", schedArgs)
	if err != nil {
		t.Fatalf("idempotent retry failed: %v", err)
	}
	wfu1, wfu2 := fu1.(appmodel.WorkFollowUp), fu2.(appmodel.WorkFollowUp)
	if wfu1.ID == "" || wfu1.ID != wfu2.ID {
		t.Fatalf("schedule retry duplicated follow-up: %+v vs %+v", wfu1, wfu2)
	}

	// Verify follow-up appears on both WorkInbox AND automationList views.
	inboxAfter := c.workInbox()
	if len(inboxAfter.Items[0].FollowUps) != 1 || inboxAfter.Items[0].FollowUps[0].ID != wfu1.ID {
		t.Fatalf("follow-up missing from work item: %+v", inboxAfter.Items[0].FollowUps)
	}
	listRaw, err := c.AutomationOp("automationList", automation.Request{})
	if err != nil {
		t.Fatal(err)
	}
	views := listRaw.([]automation.View)
	if len(views[0].RunFollowUps[run1Start.UnixNano()]) != 1 || len(views[0].RunArtifacts[run1Start.UnixNano()]) != 2 {
		t.Fatalf("automationList missing run follow-ups or artifacts: %+v", views[0])
	}

	// Cancel follow-up.
	cancelArgs, _ := json.Marshal(appmodel.WorkFollowUpCancel{Source: c.ReferenceSource, DeliveryID: wfu1.ID})
	if _, err := callOp("cancel_follow_up", cancelArgs); err != nil {
		t.Fatalf("cancel_follow_up failed: %v", err)
	}
	if len(c.workInbox().Items[0].FollowUps) != 0 {
		t.Fatal("cancelled follow-up still visible")
	}

	// Stale report version rejected; valid version accepts and bumps AutomationRevision.
	staleArgs, _ := json.Marshal(appmodel.ResultReview{
		Source: c.ReferenceSource, Automation: "audit", RunStarted: run1Start, ReportVersion: "stale", Accept: true,
	})
	if _, err := callOp("review_result", staleArgs); err == nil || !strings.Contains(err.Error(), "STALE_REVISION") {
		t.Fatalf("stale automation acceptance not rejected: %v", err)
	}
	revBefore := c.AutomationRevision
	okArgs, _ := json.Marshal(appmodel.ResultReview{
		Source: c.ReferenceSource, Automation: "audit", RunStarted: run1Start, ReportVersion: it.ReportVersion, Accept: true,
	})
	if _, err := callOp("review_result", okArgs); err != nil {
		t.Fatalf("automation accept failed: %v", err)
	}
	if c.AutomationRevision <= revBefore {
		t.Fatal("AutomationRevision did not increment on accept")
	}
	// Once accepted, AttentionAcceptance leaves WorkInbox.
	if len(c.workInbox().Items) != 0 {
		t.Fatalf("accepted NeedsAcceptance report stayed in inbox: %+v", c.workInbox().Items)
	}
}

func TestWorkInboxDeleteSingleAndBatch(t *testing.T) {
	proj := t.TempDir()
	c := newP1TestController(t, proj)
	now := time.Date(2026, 11, 15, 10, 0, 0, 0, time.Local)
	c.Auto = automation.NewRunner(p1StubAutoHost{c: c}, filepath.Join(t.TempDir(), "automations.json"))
	c.Auto.Now = func() time.Time { return now }

	origin := model.Thread{ID: 40, Agent: model.AgentCodex, ServerID: "del-origin", Title: "Origin", HistoryLoaded: true}
	worker := model.Thread{ID: 41, Agent: model.AgentCodex, ServerID: "del-worker", Title: "Worker", HistoryLoaded: true}
	c.SetThreads([]model.Thread{origin, worker})
	c.ProjectCache[proj] = []model.Thread{origin, worker}

	fromRef := c.ThreadRef(origin).URL()
	workerRef := c.ThreadRef(worker).URL()
	m := c.Collaboration.Manager

	callOp := func(op string, body any) (any, error) {
		raw, _ := json.Marshal(body)
		res, err := c.CollaborationUserOp(appmodel.CollaborationRequest{Operation: op, Arguments: raw})
		if err != nil {
			return nil, err
		}
		if work, ok := res.(async.Reply); ok {
			return work()
		}
		return res, nil
	}

	// Create 3 completed tasks and 1 accepted tracked thread.
	var taskIDs []string
	for _, reqID := range []string{"d1", "d2", "d3"} {
		tk, err := m.Create(dg.StartInput{
			From: fromRef, RequestID: reqID, Agent: model.AgentCodex,
			Workspace: proj, Title: "Task " + reqID, Prompt: "Do " + reqID, Notify: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Observe(dg.Event{TaskID: tk.ID, State: dg.Completed, Result: dg.Result{Text: "Result " + reqID}}); err != nil {
			t.Fatal(err)
		}
		taskIDs = append(taskIDs, tk.ID)
	}
	tr, _, err := m.UpsertTrackedThread(dg.TrackInput{
		ThreadRef: workerRef, Workspace: proj, Agent: model.AgentCodex,
		Title: "Tracked work", Goal: "Verify output", BaselineAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AcceptTrackedThread(tr.ID, true); err != nil {
		t.Fatal(err)
	}

	// Seed 1 failed automation attention item.
	runStart := now.Add(-15 * time.Minute)
	c.Auto.Store.Automations = []automation.Automation{{
		ID: "nightly", Name: "Nightly", Project: proj, Agent: model.AgentCodex,
		Schedule: "0 2 * * *", Instructions: "Check", Enabled: true,
	}}
	c.Auto.Store.Runs["nightly"] = []automation.Run{{
		Started: runStart, Finished: runStart.Add(time.Minute),
		Result: automation.Failed, Summary: "Exit code 1",
	}}

	if got := len(c.workInbox().Items); got != 5 {
		t.Fatalf("expected 5 inbox items initially, got %d", got)
	}

	// Wrong source must be rejected.
	if _, err := callOp("delete_work_item", appmodel.WorkItemDelete{Source: "wrong", ID: taskIDs[0]}); err == nil {
		t.Fatal("wrong source should be rejected")
	}

	// Single delete of delegated task.
	if _, err := callOp("delete_work_item", appmodel.WorkItemDelete{Source: c.ReferenceSource, ID: taskIDs[0]}); err != nil {
		t.Fatalf("single delete task failed: %v", err)
	}
	if got := len(c.workInbox().Items); got != 4 {
		t.Fatalf("expected 4 inbox items after single task delete, got %d", got)
	}

	// Single delete (dismiss) of automation attention item.
	if _, err := callOp("delete_work_item", appmodel.WorkItemDelete{Source: c.ReferenceSource, Automation: "nightly", RunStarted: runStart}); err != nil {
		t.Fatalf("single delete automation failed: %v", err)
	}
	if got := len(c.workInbox().Items); got != 3 {
		t.Fatalf("expected 3 inbox items after automation dismiss, got %d", got)
	}

	// Batch clear of remaining completed tasks + tracked thread.
	if _, err := callOp("delete_work_item", appmodel.WorkItemDelete{
		Source: c.ReferenceSource,
		Items: []appmodel.WorkItemDeleteTarget{
			{ID: taskIDs[1]},
			{ID: taskIDs[2]},
			{TrackedID: tr.ID},
		},
	}); err != nil {
		t.Fatalf("batch delete failed: %v", err)
	}
	if got := len(c.workInbox().Items); got != 0 {
		t.Fatalf("expected 0 inbox items after batch clear, got %+v", c.workInbox().Items)
	}
}
