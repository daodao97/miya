package integration

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/automation"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/controller"
	dg "miya/internal/delegation"
	projectmodel "miya/internal/project/model"
	"miya/internal/remote"
	"miya/internal/widgets"
	"miya/locales"
)

func TestP1CrossDeviceAcceptanceSyncAndPersistence(t *testing.T) {
	t.Cleanup(func() {
		locales.SetCurrent("en")
		widgets.ApplyDesktopPalette(false)
	})

	proj := t.TempDir()
	delDir := t.TempDir()
	autoPath := filepath.Join(t.TempDir(), "automations.json")
	reportFile := filepath.Join(proj, "audit-report.md")
	shotFile := filepath.Join(proj, "preview.png")
	if err := os.WriteFile(reportFile, []byte("# Audit Report\nAll checks ok.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shotFile, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, 0o644); err != nil {
		t.Fatal(err)
	}

	c := serverController(proj, "")
	c.SetProjects([]projectmodel.Project{{Name: "miya-demo", Path: proj}})
	c.InitBots(t.TempDir())
	c.Collaboration = controller.NewCollaboration(c, delDir)
	defer c.Collaboration.Stop()
	c.StartAutomations(autoPath, false)
	now := time.Date(2026, 11, 15, 10, 0, 0, 0, time.Local)
	c.Auto.Now = func() time.Time { return now }

	origin := model.Thread{ID: 1, Agent: appmodel.AgentCodex, ServerID: "origin-1", Title: "Main chat", HistoryLoaded: true}
	worker := model.Thread{ID: 2, Agent: appmodel.AgentCodex, ServerID: "worker-1", Title: "Worker chat", HistoryLoaded: true}
	autoThread := model.Thread{ID: 3, Agent: appmodel.AgentCodex, ServerID: "auto-1", Title: "Audit run", HistoryLoaded: true}
	c.SetThreads([]model.Thread{origin, worker, autoThread})
	c.ProjectCache[proj] = []model.Thread{origin, worker, autoThread}

	fromRef := c.ThreadRef(origin).URL()
	workerRef := c.ThreadRef(worker).URL()

	// Seed delegated task with fixed result & paused auto-receive.
	task, err := c.Collaboration.Manager.Create(dg.StartInput{
		From: fromRef, RequestID: "sync-1", Target: workerRef, Agent: appmodel.AgentCodex,
		Workspace: proj, Title: "Inspect build output", Prompt: "Inspect", Notify: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Collaboration.Manager.Pause(fromRef, true); err != nil {
		t.Fatal(err)
	}
	if err := c.Collaboration.Manager.Observe(dg.Event{
		TaskID: task.ID, Target: workerRef, State: dg.Completed,
		Result: dg.Result{Text: "Build succeeded with zero warnings.", Artifacts: []string{"audit-report.md", "preview.png"}},
	}); err != nil {
		t.Fatal(err)
	}
	task, _ = c.Collaboration.Manager.Read(task.ID)

	// Seed automation with NeedsAcceptance report.
	runStarted := now.Add(-15 * time.Minute)
	c.Auto.Store.Automations = []automation.Automation{{
		ID: "daily-audit", Name: "Daily Audit", Project: proj, Agent: appmodel.AgentCodex,
		Schedule: "0 9 * * *", Check: "go test ./...", Instructions: "Run audit", Enabled: true,
	}}
	c.Auto.Store.Runs["daily-audit"] = []automation.Run{{
		Started:  runStarted,
		Finished: now.Add(-10 * time.Minute),
		Thread:   autoThread.ID,
		ServerID: autoThread.ServerID,
		Result:   automation.Passed,
		Verdict:  automation.VerdictVerified,
		Summary:  "Audit ready",
		Report: &automation.Report{
			Summary:         "Audit ready for manual acceptance",
			NeedsAcceptance: true,
			Coverage:        &automation.Coverage{Expected: 10, Included: 10},
			Artifacts:       []string{"audit-report.md"},
		},
	}}
	c.Auto.Persist()
	reportVer := c.Auto.Store.Runs["daily-audit"][0].ReportVersion()

	conn, _ := serveTestPhone(t, c)

	// 1. Phone accepts delegated task via collaboration RPC -> desktop reflects AcceptedAt immediately.
	acceptTaskReq, _ := json.Marshal(appmodel.CollaborationRequest{
		Operation: "review_result",
		Arguments: widgets.CollaborationArgsJSON(appmodel.ResultReview{
			Source:   c.ReferenceSource,
			ID:       task.ID,
			Revision: task.Revision,
			Accept:   true,
		}),
	})
	conn.requests <- remote.Request{Op: "collaboration", RequestID: "phone-accept-task", Collaboration: acceptTaskReq}
	waitFrame := func(frameType string) remote.Frame {
		t.Helper()
		timeout := time.After(3 * time.Second)
		for {
			select {
			case f := <-conn.frames:
				if f.Type == frameType {
					return f
				}
			case <-timeout:
				t.Fatalf("timed out waiting for frame %q", frameType)
			}
		}
	}
	f := waitFrame("collaboration")
	if f.Error != "" {
		t.Fatalf("phone accept task failed: %s", f.Error)
	}
	gotTask, _ := c.Collaboration.Manager.Read(task.ID)
	if gotTask.AcceptedAt.IsZero() {
		t.Fatal("desktop controller did not reflect phone task acceptance")
	}

	// 2. Desktop undoes task acceptance -> phone snapshot reflects updated Collaboration.Revision & undone state.
	undoRaw, _ := json.Marshal(appmodel.ResultReview{Source: c.ReferenceSource, ID: task.ID, Revision: gotTask.Revision, Accept: false})
	res, err := c.CollaborationUserOp(appmodel.CollaborationRequest{Operation: "review_result", Arguments: undoRaw})
	if err != nil {
		t.Fatal(err)
	}
	if work, ok := res.(async.Reply); ok {
		if _, err := work(); err != nil {
			t.Fatal(err)
		}
	}
	gotTask, _ = c.Collaboration.Manager.Read(task.ID)
	if !gotTask.AcceptedAt.IsZero() {
		t.Fatal("desktop undo did not clear task acceptance")
	}

	// 3. Phone accepts automation report with exact ReportVersion -> desktop reflects AcceptedAt & AutomationRevision bumps.
	revBefore := c.PhoneSnapshot().AutomationRevision
	acceptAutoBody, _ := json.Marshal(automation.Request{
		ID: "daily-audit", Started: runStarted, Version: reportVer, Action: "accept-report",
	})
	conn.requests <- remote.Request{Op: "automation-review", Automation: acceptAutoBody}
	af := waitFrame("automation-review")
	if af.Error != "" {
		t.Fatalf("phone automation accept failed: %s", af.Error)
	}
	if c.Auto.Store.Runs["daily-audit"][0].AcceptedAt.IsZero() {
		t.Fatal("desktop did not reflect phone automation report acceptance")
	}
	if c.PhoneSnapshot().AutomationRevision <= revBefore {
		t.Fatal("AutomationRevision did not increment for phone-to-desktop sync")
	}

	// 4. Stale version from phone must be rejected.
	staleBody, _ := json.Marshal(automation.Request{
		ID: "daily-audit", Started: runStarted, Version: "stale-ver", Action: "undo-accept-report",
	})
	conn.requests <- remote.Request{Op: "automation-review", Automation: staleBody}
	sf := waitFrame("automation-review")
	if sf.Error == "" {
		t.Fatal("stale automation report version was not rejected")
	}

	// 5. Restart persistence: reload both stores from disk.
	reloadedAuto := automation.Load(autoPath)
	if reloadedAuto.Runs["daily-audit"][0].AcceptedAt.IsZero() {
		t.Fatal("automation acceptance did not survive restart")
	}
	// Re-accept task and verify delegation store persistence across restart.
	if err := c.Collaboration.Manager.ReviewResult(task.ID, gotTask.Revision, true); err != nil {
		t.Fatal(err)
	}
	reloadedDel, err := dg.Open(dg.NewStore(delDir), dg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	persistedTask, err := reloadedDel.Read(task.ID)
	if err != nil || persistedTask.AcceptedAt.IsZero() || !reloadedDel.Paused(fromRef) {
		t.Fatalf("delegation acceptance or pause state did not survive restart: %+v paused=%v", persistedTask, reloadedDel.Paused(fromRef))
	}
}

func TestP1DesktopAndMobileSnapshotsAndNarrowScreens(t *testing.T) {
	t.Cleanup(func() {
		locales.SetCurrent("en")
		widgets.ApplyDesktopPalette(false)
	})

	proj := t.TempDir()
	_ = exec.Command("git", "-C", proj, "init", "-q").Run()
	_ = os.WriteFile(filepath.Join(proj, "report.md"), []byte("# Daily Report\n"), 0o644)
	_ = os.WriteFile(filepath.Join(proj, "shot.png"), []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, 0o644)

	now := time.Date(2026, 11, 15, 10, 0, 0, 0, time.Local)
	run0 := now.Add(-2 * time.Hour)
	run1 := now.Add(-30 * time.Minute)
	sample := 80
	autoView := automation.ViewOf(automation.Automation{
		ID:           "audit-1",
		Name:         "每日健康巡检",
		Project:      proj,
		Agent:        appmodel.AgentCodex,
		Schedule:     "0 9 * * *",
		Check:        "go test ./...",
		Rounds:       3,
		Instructions: "检查核心接口并汇总指标变化。",
		Enabled:      true,
	}, []automation.Run{
		{
			Started:  run0,
			Finished: run0.Add(2 * time.Minute),
			Result:   automation.Passed,
			Verdict:  automation.VerdictVerified,
			Summary:  "基线巡检通过",
			Report: &automation.Report{
				Summary:  "基线巡检通过",
				Coverage: &automation.Coverage{Expected: 48, Included: 48},
				Metrics: []automation.Metric{
					{Name: "异常率", Value: "2.4", Unit: "%", Scope: "24h", Sample: &sample},
					{Name: "告警数", Value: "5", Unit: "条", Scope: "24h"},
				},
			},
		},
		{
			Started:  run1,
			Finished: run1.Add(3 * time.Minute),
			Thread:   1,
			ServerID: "s1",
			Result:   automation.Passed,
			Verdict:  automation.VerdictVerified,
			Summary:  "核心检查全部通过，异常率下降",
			Report: &automation.Report{
				Summary:         "核心检查全部通过，异常率较前次可比运行显著下降。",
				NeedsAcceptance: true,
				Coverage:        &automation.Coverage{Expected: 48, Included: 48},
				Findings:        []string{"全部 48 个节点返回正常", "无新增阻断告警"},
				Metrics: []automation.Metric{
					{Name: "异常率", Value: "1.6", Unit: "%", Scope: "24h", Sample: &sample},
					{Name: "告警数", Value: "3", Unit: "条", Scope: "24h"},
				},
				Artifacts: []string{"report.md", "shot.png"},
			},
		},
	}, false, now)
	autoView.RunArtifacts = map[int64][]automation.ReportArtifact{
		run1.UnixNano(): {
			{Label: "report.md", RelPath: "report.md", Project: proj, Kind: "report", Status: "ready", LiveOnly: true},
			{Label: "shot.png", RelPath: "shot.png", Project: proj, Kind: "image", Status: "ready", LiveOnly: true},
			{Label: "secret.txt", Raw: "/etc/secret.txt", Kind: "file", Status: "outside", LiveOnly: true},
		},
	}
	autoView.RunFollowUps = map[int64][]automation.RunFollowUp{
		run1.UnixNano(): {
			{ID: "delivery-00000000000000000000000000000001", At: now.Add(2 * time.Hour), Note: "发布后 2 小时复查指标", State: "pending"},
		},
	}

	ref := model.ThreadRef{Source: testReferenceSource, Backend: appmodel.AgentCodex, SessionID: "origin-1"}
	target := model.ThreadRef{Source: testReferenceSource, Backend: appmodel.AgentCodex, SessionID: "worker-1"}
	inboxFixture := appmodel.WorkInbox{
		Revision:           5,
		AutomationRevision: 2,
		Items: []appmodel.WorkItem{
			{
				ID:                 "task-00000000000000000000000000000001",
				Revision:           2,
				Title:              "首轮未回传报告的任务",
				Owner:              "Scout",
				From:               ref.URL(),
				Target:             target.URL(),
				Workspace:          "miya",
				WorkspacePath:      proj,
				WorkspaceLiveOnly:  true,
				Agent:              "Codex",
				Kind:               string(dg.Completed),
				ResultAvailability: dg.ResultUnavailable,
				VerificationBasis:  "agent_only",
				Waiting:            true,
				Reviewable:         false,
				FinishedAt:         now.Add(-20 * time.Minute),
			},
			{
				Automation:        "audit-1",
				RunStarted:        run1,
				ReportVersion:     autoView.Runs[1].ReportVersion(),
				Title:             "每日健康巡检",
				Kind:              automation.AttentionAcceptance,
				Detail:            "核心检查全部通过，异常率较前次可比运行显著下降。",
				Workspace:         "miya",
				WorkspacePath:     proj,
				WorkspaceLiveOnly: true,
				CanOpenGit:        true,
				GitBranch:         "main",
				GitChanges:        2,
				Agent:             "Codex",
				Target:            target.URL(),
				VerificationBasis: "check_passed",
				CheckCommand:      "go test ./...",
				Coverage:          &appmodel.WorkCoverage{Expected: 48, Included: 48},
				Metrics: []appmodel.WorkMetric{
					{Name: "异常率", Value: "1.6", Unit: "%", Scope: "24h", Comparable: true, DeltaText: "-0.8 个百分点"},
					{Name: "告警数", Value: "3", Unit: "条", Scope: "24h", Comparable: true, DeltaText: "-2 条"},
				},
				Deliverables: []appmodel.WorkArtifact{
					{Label: "report.md", RelPath: "report.md", Project: proj, Kind: "report", Status: "ready", LiveOnly: true},
					{Label: "shot.png", RelPath: "shot.png", Project: proj, Kind: "image", Status: "ready", LiveOnly: true},
					{Label: "missing.log", Raw: "missing.log", Kind: "report", Status: "missing", LiveOnly: true},
				},
				FollowUps: []appmodel.WorkFollowUp{
					{ID: "delivery-00000000000000000000000000000001", At: now.Add(2 * time.Hour), Note: "发布后 2 小时复查指标", State: "pending"},
				},
				Waiting:         true,
				Reviewable:      true,
				NeedsAcceptance: true,
				FinishedAt:      run1.Add(3 * time.Minute),
			},
			{
				ID:                 "task-00000000000000000000000000000002",
				Revision:           4,
				Title:              "暂停接收时查看固定结果",
				Owner:              "Scout",
				From:               ref.URL(),
				Target:             target.URL(),
				Workspace:          "miya",
				WorkspacePath:      proj,
				WorkspaceLiveOnly:  true,
				CanOpenGit:         true,
				GitBranch:          "main",
				GitChanges:         1,
				Agent:              "Codex",
				Kind:               string(dg.Completed),
				Detail:             "续轮已补交完整报告：全部 12 项核对无差异。",
				ResultAvailability: dg.ResultAvailable,
				Notification:       string(dg.NotifyPending),
				ReceivingPaused:    true,
				VerificationBasis:  "agent_only",
				Deliverables: []appmodel.WorkArtifact{
					{Label: "report.md", RelPath: "report.md", Project: proj, Kind: "report", Status: "ready", LiveOnly: true},
				},
				Attempts: []appmodel.WorkAttempt{
					{ID: "task-00000000000000000000000000000000", State: string(dg.Completed), ResultAvailability: dg.ResultUnavailable, FinishedAt: now.Add(-25 * time.Minute)},
					{ID: "task-00000000000000000000000000000002", State: string(dg.Completed), ResultAvailability: dg.ResultAvailable, FinishedAt: now.Add(-10 * time.Minute), Summary: "续轮已补交完整报告"},
				},
				Reviewable: true,
				FinishedAt: now.Add(-10 * time.Minute),
			},
		},
	}

	for _, theme := range []string{"light", "dark"} {
		t.Run("desktop-"+theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			c := app.C.(*controller.Controller)
			c.Cwd = proj
			c.SetProjects([]projectmodel.Project{{Name: "miya", Path: proj}})
			c.InitBots(t.TempDir())
			b, err := c.CreateBot(bot.CreateInput{Name: "Scout", Agent: appmodel.AgentCodex, Policy: "on-request", Purpose: "巡检助手"})
			if err != nil {
				t.Fatal(err)
			}
			origin := model.Thread{ID: 50, Agent: appmodel.AgentCodex, ServerID: "origin-1", Title: "巡检会话", HistoryLoaded: true}
			worker := model.Thread{ID: 51, Agent: appmodel.AgentCodex, ServerID: "worker-1", Title: "执行会话", HistoryLoaded: true}
			autoRunThread := model.Thread{ID: 1, Agent: appmodel.AgentCodex, ServerID: "s1", Title: "巡检运行", HistoryLoaded: true}
			c.SetThreads([]model.Thread{worker, autoRunThread})
			c.ProjectCache = map[string][]model.Thread{
				b.HomePath: {origin},
				proj:       {worker, autoRunThread},
			}
			c.Collaboration = controller.NewCollaboration(c, t.TempDir())
			defer c.Collaboration.Stop()
			c.StartAutomations(filepath.Join(t.TempDir(), "automations.json"), false)
			c.Auto.Now = func() time.Time { return now }
			c.Auto.Store.Automations = []automation.Automation{autoView.Automation}
			c.Auto.Store.Runs[autoView.ID] = autoView.Runs

			// Seed real delegation chain (t1 unavailable -> t2 available + paused).
			t1, _ := c.Collaboration.Manager.Create(dg.StartInput{
				From: c.ThreadRef(origin).URL(), RequestID: "snap-1", Target: c.ThreadRef(worker).URL(),
				Agent: appmodel.AgentCodex, Workspace: proj, Title: "核对交付结果", Prompt: "Check", Notify: true,
			})
			_ = c.Collaboration.Manager.Observe(dg.Event{TaskID: t1.ID, Target: c.ThreadRef(worker).URL(), State: dg.Completed, Result: dg.Result{}})
			_ = c.Collaboration.Manager.Pause(c.ThreadRef(origin).URL(), true)
			t2, _ := c.Collaboration.Manager.Create(dg.StartInput{
				From: c.ThreadRef(origin).URL(), RequestID: "snap-2", Target: c.ThreadRef(worker).URL(), PreviousTaskID: t1.ID,
				Agent: appmodel.AgentCodex, Workspace: proj, Title: "核对交付结果", Prompt: "Submit report", Notify: true,
			})
			_ = c.Collaboration.Manager.Observe(dg.Event{
				TaskID: t2.ID, Target: c.ThreadRef(worker).URL(), State: dg.Completed,
				Result: dg.Result{Text: "续轮已补交完整报告：全部 12 项核对无差异。", Artifacts: []string{"report.md", "shot.png"}},
			})

			locales.SetCurrent("zh-Hans")
			app.Appearance = theme
			app.ApplyAppearance()
			app.Section = "Bots"
			app.Bots.Mode = "items"
			app.Refresh()
			tt.SetScale(2)
			tt.SetDark(theme == "dark")
			tt.Frame()
			tt.Advance(time.Second)

			if err := tt.Click("每日健康巡检"); err != nil {
				t.Fatalf("expand automation work item: %v texts=%v", err, tt.Texts())
			}
			tt.Advance(time.Second)
			for _, want := range []string{"指定检查通过", "-0.8 个百分点", "查看 Git 改动", "report.md", "稍后复查", "验收结果"} {
				if !tt.HasText(want) {
					t.Fatalf("desktop work item missing %q: %v", want, tt.Texts())
				}
			}
			saveMobileNativeSnapshot(t, tt, "p1-work-inbox-desktop-"+theme+"-zh")

			// Expand paused-receive delegated task with attempt history.
			if err := tt.Click("核对交付结果"); err != nil {
				t.Fatalf("expand paused task: %v texts=%v", err, tt.Texts())
			}
			tt.Advance(time.Second)
			if !tt.HasText("自动接收已暂停") || !tt.HasText("尝试历史 (2)") {
				t.Fatalf("desktop paused task missing pause notice or attempt history: %v", tt.Texts())
			}

			// Desktop Automation Detail page snapshot.
			app.ShowAutomations()
			app.Autos.Page, app.Autos.Detail = "detail", autoView.ID
			app.Refresh()
			tt.Advance(time.Second)
			for _, want := range []string{"每日健康巡检", "指定检查通过", "-0.8 个百分点", "验收报告"} {
				if !tt.HasText(want) {
					t.Fatalf("desktop automation detail missing %q: %v", want, tt.Texts())
				}
			}
			saveMobileNativeSnapshot(t, tt, "p1-auto-detail-desktop-"+theme+"-zh")
			tt.Scroll(ui.Point{X: 600, Y: 500}, 0, 500)
			tt.Advance(300 * time.Millisecond)
			saveMobileNativeSnapshot(t, tt, "p1-auto-detail-desktop-bottom-"+theme+"-zh")
		})

		t.Run("mobile-"+theme, func(t *testing.T) {
			locales.SetCurrent("zh-Hans")
			m := testMobileApp()
			m.Connected = true
			m.State.BotsSupported = true
			m.State.Automations = true
			m.State.AutomationReview = true
			m.State.Files = true
			m.State.ProjectGit = true
			m.State.ProjectGitReview = true
			m.State.ReferenceSource = testReferenceSource
			m.State.Projects = []model.ProjectSnapshot{{Name: "miya", Path: proj, Threads: []model.Thread{{ID: 1, Agent: appmodel.AgentCodex, ServerID: "s1", Title: "巡检运行"}}}}
			m.State.Bots = []bot.View{{ID: "scout", Name: "Scout", HomePath: "/scout", HomeServerID: "origin-1"}}
			m.State.Collaboration = &model.CollaborationStatus{
				Version:    1,
				BotGroups:  true,
				Revision:   5,
				Operations: []string{"work_inbox", "review_result", "follow_up_task", "schedule_follow_up", "cancel_follow_up"},
			}
			left, right := net.Pipe()
			m.Conn = remote.NewPipeConn(left)
			host := remote.NewPipeConn(right)
			defer host.Close()
			defer m.Conn.Close()

			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetScale(2)
			tt.SetDark(theme == "dark")
			tt.SetLocale("zh-Hans")
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})

			m.OpenDrawerPage("/bots")
			m.Bots.Mode = "items"
			m.Refresh()
			tt.Frame()
			tt.Advance(200 * time.Millisecond)

			host.SetReadDeadline(time.Now().Add(time.Second))
			var req remote.Request
			if err := host.Receive(&req); err != nil {
				t.Fatalf("expected work_inbox request: %v", err)
			}
			data, _ := json.Marshal(map[string]any{"request_id": req.RequestID, "result": inboxFixture})
			m.ReceiveCollaboration(data, "")
			tt.Advance(time.Second)

			if !tt.HasText("结果待查看") || !tt.HasText("自动接收已暂停") {
				t.Fatalf("mobile work item lost its pending result or pause context: %v", tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "p1-work-ready-mobile-"+theme+"-zh")
			if err := tt.Click("每日健康巡检"); err != nil {
				t.Fatalf("mobile expand automation work item: %v texts=%v", err, tt.Texts())
			}
			tt.Advance(time.Second)
			for _, want := range []string{"指定检查通过", "-0.8 个百分点", "稍后复查", "验收结果", "report.md"} {
				if !tt.HasText(want) {
					t.Fatalf("mobile work item missing %q: %v", want, tt.Texts())
				}
			}
			// Verify no control is clipped horizontally on 390px mobile screen.
			for _, label := range []string{"查看 Git 改动 (2)", "稍后复查", "验收结果"} {
				r, ok := tt.Find(label)
				if !ok || r.X < 0 || r.X+r.W > 390 || r.H < 44 {
					t.Fatalf("mobile work control %q clipped or too small: %+v", label, r)
				}
			}
			saveMobileNativeSnapshot(t, tt, "p1-work-inbox-mobile-"+theme+"-zh")

			// Mobile Automation Detail page with expanded report, metrics, deliverables, follow-up, and Accept button.
			m.Autos.List = []automation.View{autoView}
			m.Autos.Loaded = true
			m.Autos.Detail = autoView.ID
			m.Router().Push("/automation")
			m.Refresh()
			tt.Advance(time.Second)
			if err := tt.Click("查看结果"); err != nil {
				t.Fatalf("mobile expand report: %v texts=%v", err, tt.Texts())
			}
			tt.Advance(time.Second)
			for _, want := range []string{"指定检查通过", "-0.8 个百分点", "验收报告", "取消复查"} {
				if !tt.HasText(want) {
					t.Fatalf("mobile automation detail missing %q: %v", want, tt.Texts())
				}
			}
			saveMobileNativeSnapshot(t, tt, "p1-auto-detail-mobile-"+theme+"-zh")
			tt.Scroll(ui.Point{X: 195, Y: 500}, 0, 650)
			tt.Advance(300 * time.Millisecond)
			saveMobileNativeSnapshot(t, tt, "p1-auto-detail-mobile-bottom-"+theme+"-zh")

			// Narrow 320px screen check: no clipping on primary acceptance button.
			ttNarrow := ui.NewTester(m.ViewRoot, 320, 844)
			defer ttNarrow.Close()
			ttNarrow.SetDark(theme == "dark")
			ttNarrow.SetLocale("zh-Hans")
			setSafeInsets(ttNarrow, safeInsets{Top: 47, Bottom: 34})
			ttNarrow.Frame()
			ttNarrow.Advance(500 * time.Millisecond)
			if r, ok := ttNarrow.Find("验收报告"); !ok || r.X < 0 || r.X+r.W > 320 || r.H < 44 {
				t.Fatalf("narrow 320px accept button clipped or undersized: ok=%v rect=%+v", ok, r)
			}
		})
	}
}
