package integration

import (
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/controller"
	dg "miya/internal/delegation"
	projectmodel "miya/internal/project/model"
	"miya/internal/remote"
	"miya/internal/widgets"
	"miya/locales"
)

func runCollabOp(t *testing.T, c *controller.Controller, req appmodel.CollaborationRequest) any {
	t.Helper()
	val, err := c.CollaborationUserOp(req)
	if err != nil {
		t.Fatalf("%s failed: %v", req.Operation, err)
	}
	if work, ok := val.(async.Reply); ok {
		res, err := work()
		if err != nil {
			t.Fatalf("%s async failed: %v", req.Operation, err)
		}
		return res
	}
	return val
}

func TestBotFollowThroughEndToEndRusLinkScenario(t *testing.T) {
	proj := t.TempDir()
	delDir := t.TempDir()
	c := serverController(proj, "")
	c.SetProjects([]projectmodel.Project{{Name: "ruslink", Path: proj}})
	c.InitBots(t.TempDir())
	c.Collaboration = controller.NewCollaboration(c, delDir)
	defer func() { c.Collaboration.Stop(); <-c.Collaboration.Done() }()

	oldTime := time.Now().Add(-24 * time.Hour).UnixMilli()
	th := model.Thread{
		ID:            1,
		Agent:         appmodel.AgentCodex,
		ProfileID:     "codex-default",
		ServerID:      "ruslink-thread-1",
		Title:         "RusLink 文件翻译 Android 测试包",
		HistoryLoaded: true,
		Loaded:        true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "先跑一下 Android 构建", SentAtMs: oldTime},
			{ID: 2, Role: "assistant", Content: "昨天的旧 APK 检查通过。", CompletedAtMs: oldTime + 1000},
		},
	}
	c.SetThreads([]model.Thread{th})
	c.ProjectCache[proj] = []model.Thread{th}
	c.SetActive(th.ID)
	threadRef := c.ThreadRef(th).URL()

	// 1. Hand off ordinary thread to Miya (minimal 3 fields) + idempotent replay check.
	reqBody := widgets.CollaborationArgsJSON(appmodel.TrackThreadRequest{
		Source:    c.ReferenceSource,
		RequestID: "req-ruslink-1",
		ThreadRef: threadRef,
		Goal:      "核实本次 Android 测试包可用",
		Criteria:  []string{"新构建 APK 版本与环境", "签名核对", "文件翻译入口验证"},
	})
	firstRes := runCollabOp(t, c, appmodel.CollaborationRequest{Operation: "track_thread", Arguments: reqBody}).(map[string]any)
	trackID := firstRes["track_id"].(string)
	if trackID == "" || firstRes["created"] != true {
		t.Fatalf("unexpected first track result: %+v", firstRes)
	}
	// Replay same request_id -> must not duplicate.
	secondRes := runCollabOp(t, c, appmodel.CollaborationRequest{Operation: "track_thread", Arguments: reqBody}).(map[string]any)
	if secondRes["track_id"] != trackID || secondRes["created"] != false {
		t.Fatalf("expected idempotent bind, got %+v", secondRes)
	}
	if got := len(c.Collaboration.Manager.AllTracked()); got != 1 {
		t.Fatalf("expected 1 tracked item, got %d", got)
	}

	// 2. Manual read-only check before any new reply -> earlier reply is ignored as stale evidence.
	runCollabOp(t, c, appmodel.CollaborationRequest{
		Operation: "check_tracked_thread",
		Arguments: widgets.CollaborationArgsJSON(appmodel.TrackThreadAction{
			Source:    c.ReferenceSource,
			TrackedID: trackID,
		}),
	})
	tr, _ := c.Collaboration.Manager.Tracked(trackID)
	if !tr.StaleIgnored || tr.ResultVersion != 0 || tr.LastSummary != "" {
		t.Fatalf("expected stale evidence ignored before new reply, got %+v", tr)
	}

	// 3. Ordinary thread finishes a turn with Gradle-only output -> read-only observer updates
	//    summary & version, never marks accepted, never sends a prompt to the thread.
	msgCountBefore := len(c.ThreadWithID(th.ID).Messages)
	c.Update(th.ID, func(cur *model.Thread) {
		cur.Busy = true
	})
	newReplyMs := time.Now().Add(2 * time.Second).UnixMilli()
	c.Update(th.ID, func(cur *model.Thread) {
		cur.Messages = append(cur.Messages, model.Message{
			ID:            3,
			Role:          "assistant",
			Content:       "Gradle 检查已通过，下一步可以打测试包。",
			CompletedAtMs: newReplyMs,
		})
		cur.Busy = false
	})
	// Wait for async coordinator worker to process the read-only check.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tr, _ = c.Collaboration.Manager.Tracked(trackID)
		if tr.ResultVersion == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if tr.ResultVersion != 1 || tr.State != dg.TrackActive || !tr.AcceptedAt.IsZero() {
		t.Fatalf("expected active v1 without auto-acceptance, got %+v", tr)
	}
	if !strings.Contains(tr.LastSummary, "Gradle 检查已通过") {
		t.Fatalf("unexpected summary: %q", tr.LastSummary)
	}
	if len(c.ThreadWithID(th.ID).Messages) != msgCountBefore+1 {
		t.Fatalf("Miya must never inject prompts into the ordinary thread automatically")
	}

	// 4. Ordinary thread runs another turn and ends with no new text -> marked blocked (no_report).
	c.Update(th.ID, func(cur *model.Thread) {
		cur.Busy = true
	})
	c.Update(th.ID, func(cur *model.Thread) {
		cur.Messages = append(cur.Messages, model.Message{
			ID:            4,
			Role:          "assistant",
			Content:       "",
			CompletedAtMs: newReplyMs + 5000,
		})
		cur.Busy = false
	})
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tr, _ = c.Collaboration.Manager.Tracked(trackID)
		if tr.CheckCount >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if tr.CheckCount != 2 {
		t.Fatalf("expected 2 automatic checks, got %+v", tr)
	}

	// 5. Toggle one criterion & pause tracking -> paused item stops auto-checks and drops waiting alert.
	firstCritID := tr.Criteria[0].ID
	runCollabOp(t, c, appmodel.CollaborationRequest{
		Operation: "update_tracked_thread",
		Arguments: widgets.CollaborationArgsJSON(appmodel.TrackThreadUpdate{
			Source:       c.ReferenceSource,
			TrackedID:    trackID,
			ToggleItemID: firstCritID,
		}),
	})
	runCollabOp(t, c, appmodel.CollaborationRequest{
		Operation: "pause_tracked_thread",
		Arguments: widgets.CollaborationArgsJSON(appmodel.TrackThreadAction{
			Source:    c.ReferenceSource,
			TrackedID: trackID,
			Paused:    true,
		}),
	})
	tr, _ = c.Collaboration.Manager.Tracked(trackID)
	if !tr.Paused || !tr.Criteria[0].Met {
		t.Fatalf("expected paused with first criterion checked, got %+v", tr)
	}

	inbox := runCollabOp(t, c, appmodel.CollaborationRequest{Operation: "work_inbox"}).(appmodel.WorkInbox)
	var foundItem *appmodel.WorkItem
	for i := range inbox.Items {
		if inbox.Items[i].TrackedID == trackID {
			foundItem = &inbox.Items[i]
			break
		}
	}
	if foundItem == nil {
		t.Fatalf("tracked item missing from work_inbox: %+v", inbox.Items)
	}
	if foundItem.Waiting || !foundItem.TrackPaused {
		t.Fatalf("paused tracked item must not raise waiting attention: %+v", foundItem)
	}

	// 6. Manual acceptance & close records AcceptedAt separately from automated checks.
	runCollabOp(t, c, appmodel.CollaborationRequest{
		Operation: "accept_tracked_thread",
		Arguments: widgets.CollaborationArgsJSON(appmodel.TrackThreadAction{
			Source:    c.ReferenceSource,
			TrackedID: trackID,
			Accept:    true,
		}),
	})
	tr, _ = c.Collaboration.Manager.Tracked(trackID)
	if tr.State != dg.TrackAccepted || tr.AcceptedAt.IsZero() {
		t.Fatalf("expected manual acceptance recorded, got %+v", tr)
	}
}

func TestBotFollowThroughUIAndSummarySnapshots(t *testing.T) {
	t.Cleanup(func() {
		locales.SetCurrent("en")
		widgets.ApplyDesktopPalette(false)
	})
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, desktop := testApp(t)
			defer desktop.Close()
			c := app.C.(*controller.Controller)
			c.InitBots(t.TempDir())
			c.Collaboration = controller.NewCollaboration(c, t.TempDir())
			defer func() { c.Collaboration.Stop(); <-c.Collaboration.Done() }()

			b, err := c.CreateBot(bot.CreateInput{Name: "Miya", Agent: model.AgentCodex})
			if err != nil {
				t.Fatal(err)
			}
			proj := c.Cwd
			now := time.Now().UnixMilli()

			// Ordinary project thread.
			projThread := model.Thread{
				ID:            11,
				Agent:         model.AgentCodex,
				ProfileID:     "codex-default",
				ServerID:      "ruslink-dev",
				Title:         "RusLink 文件翻译改造",
				HistoryLoaded: true,
				Loaded:        true,
				Resumed:       true,
				CompletedAtMs: now,
				Messages: []model.Message{
					{ID: 1, Role: "user", Content: "请检查 Android 渠道打包依赖", SentAtMs: now - 4000},
					{ID: 2, Role: "assistant", Content: "Gradle 检查已通过，下一步需要真机验证 APK 版本、签名和文件翻译入口。", Status: "completed", CompletedAtMs: now - 1000},
				},
			}
			// Bot home chat thread.
			botThread := model.Thread{
				ID:            12,
				Agent:         model.AgentCodex,
				ProfileID:     "codex-default",
				ServerID:      "bot-miya-home",
				Title:         "Miya 助理",
				HistoryLoaded: true,
				Loaded:        true,
				Resumed:       true,
				CompletedAtMs: now,
				Messages: []model.Message{
					{ID: 1, Role: "user", Content: "帮我盯着 RusLink 发版进度", SentAtMs: now - 3000},
					{ID: 2, Role: "assistant", Content: "好的，我已在「事项」中只读跟进该会话，不会打扰原执行过程。", Status: "completed", CompletedAtMs: now - 500},
				},
			}

			c.SetStatus("")
			c.SetReady(true)
			c.SetThreads([]model.Thread{projThread})
			c.ProjectCache = map[string][]model.Thread{
				proj:       {projThread},
				b.HomePath: {botThread},
			}
			c.SetActive(projThread.ID)

			// Seed 2 tracked items: 1 active tracking with partial checklist, 1 blocked no_report.
			projRef := c.ThreadRef(projThread).URL()
			tr1, _, err := c.Collaboration.Manager.UpsertTrackedThread(dg.TrackInput{
				ThreadRef:  projRef,
				Workspace:  proj,
				Agent:      model.AgentCodex,
				Title:      projThread.Title,
				Goal:       "核实本次 Android 测试包可用",
				Criteria:   []string{"APK 版本与测试环境", "签名核对", "文件翻译入口真机验证"},
				BaselineAt: time.Now().Add(-10 * time.Minute),
			})
			if err != nil {
				t.Fatal(err)
			}
			_, _ = c.Collaboration.Manager.UpdateTrackedThread(dg.TrackUpdateInput{
				ID:           tr1.ID,
				ToggleItemID: tr1.Criteria[0].ID,
			})
			_, _ = c.Collaboration.Manager.RecordTrackedCheck(dg.TrackCheckInput{
				ID:           tr1.ID,
				HasNewOutput: true,
				OutputText:   "Gradle 检查已通过，APK 尚未安装到真机验证。",
				OutputAt:     time.Now(),
			})

			otherRef := model.ThreadRef{Source: c.ReferenceSource, Backend: "antigravity", ProfileID: "antigravity-default", SessionID: "review-empty"}.URL()
			tr2, _, err := c.Collaboration.Manager.UpsertTrackedThread(dg.TrackInput{
				ThreadRef:  otherRef,
				Workspace:  proj,
				Agent:      "antigravity",
				Title:      "独立评审设计稿",
				Goal:       "确认评审结论是否完整返回",
				BaselineAt: time.Now().Add(-5 * time.Minute),
			})
			if err != nil {
				t.Fatal(err)
			}
			_, _ = c.Collaboration.Manager.RecordTrackedCheck(dg.TrackCheckInput{
				ID:            tr2.ID,
				MissingReport: true,
			})

			locales.SetCurrent("zh-Hans")
			app.Appearance = theme
			app.ApplyAppearance()
			desktop.SetDark(theme == "dark")
			desktop.SetLocale("zh-Hans")

			// A. Ordinary project chat header shows "Miya 跟进中" and opens minimal 3-field form.
			app.Refresh()
			desktop.Advance(200 * time.Millisecond)
			desktop.Frame()
			if !desktop.HasText("Miya 跟进中") {
				t.Fatalf("ordinary thread header missing tracked button: %v", desktop.Texts())
			}
			if err := desktop.Click("Miya 跟进中"); err != nil {
				t.Fatal(err)
			}
			desktop.Advance(300 * time.Millisecond)
			desktop.Frame()
			saveMobileNativeSnapshot(t, desktop, "followthrough-desktop-track-"+theme)
			if !desktop.HasText("纯只读跟进") {
				t.Fatalf("track popover missing honest read-only notice: %v", desktop.Texts())
			}
			app.Bots.Track.Open = false

			// B. Bot chat shows single-line collapsible summary bar at top (not 3-column dashboard).
			c.Cwd, app.Workspace = b.HomePath, b.HomePath
			c.SetThreads([]model.Thread{botThread})
			c.SetActive(botThread.ID)
			app.Refresh()
			desktop.Advance(200 * time.Millisecond)
			desktop.Frame()
			saveMobileNativeSnapshot(t, desktop, "followthrough-bot-summary-desktop-"+theme)
			if !desktop.HasText("1 项待决定") || !desktop.HasText("1 项跟进中") {
				t.Fatalf("bot chat missing single-line summary bar: %v", desktop.Texts())
			}

			// C. Clicking the summary bar opens Bots -> Work items with tracked checklist & actions.
			if err := desktop.Click("1 项待决定 · 1 项跟进中 · 1 项有结果"); err != nil {
				t.Fatal(err)
			}
			desktop.Advance(400 * time.Millisecond)
			desktop.Frame()
			if err := desktop.Click("核实本次 Android 测试包可用"); err != nil {
				t.Fatal(err, desktop.Texts())
			}
			desktop.Advance(300 * time.Millisecond)
			desktop.Frame()
			saveMobileNativeSnapshot(t, desktop, "followthrough-inbox-desktop-"+theme)
			for _, want := range []string{"证据清单", "去原会话补问一句", "暂停跟进", "人工验收并关闭", "停止跟踪"} {
				if !desktop.HasText(want) {
					t.Fatalf("desktop work items missing %q: %v", want, desktop.Texts())
				}
			}

			// D. Mobile Bot chat summary bar + Work items snapshot via real phone state sync.
			m := testMobileApp()
			m.PushDisabled = true
			m.ApplyPhoneState(c.PhoneSnapshot())
			m.OpenThread(botThread)
			m.ShowThread(botThread)

			a, z := net.Pipe()
			defer a.Close()
			defer z.Close()
			m.Conn = remote.NewPipeConn(a)
			peer := remote.NewPipeConn(z)
			defer m.InterruptCollaborationRequests()

			serve := func(want string) {
				t.Helper()
				if err := z.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
					t.Fatal(err)
				}
				for {
					var req remote.Request
					if err := peer.Receive(&req); err != nil {
						t.Fatal(want, err)
					}
					if req.Op != "collaboration" {
						continue
					}
					var call appmodel.CollaborationRequest
					if json.Unmarshal(req.Collaboration, &call) != nil || call.Operation != want {
						continue
					}
					app.CollaborationCall(call, func(body json.RawMessage, err error) {
						if err != nil {
							t.Fatal(err)
						}
						ack, _ := json.Marshal(map[string]any{"request_id": req.RequestID, "result": body})
						m.ReceiveCollaboration(ack, "")
					})
					return
				}
			}

			mt := ui.NewTester(m.ViewRoot, 390, 844)
			defer mt.Close()
			mt.SetDark(theme == "dark")
			mt.SetScale(2)
			setSafeInsets(mt, safeInsets{Top: 59, Bottom: 34})
			mt.SetLocale("zh-Hans")
			mt.Advance(300 * time.Millisecond)
			mt.Frame()
			saveMobileNativeSnapshot(t, mt, "followthrough-bot-summary-phone-"+theme)
			if !mt.HasText("1 项待决定") || !mt.HasText("1 项跟进中") {
				t.Fatalf("mobile bot chat missing single-line summary bar: %v", mt.Texts())
			}

			// Tap summary bar -> opens mobile Bots -> Work items.
			if err := mt.Click("1 项待决定 · 1 项跟进中 · 1 项有结果"); err != nil {
				t.Fatal(err)
			}
			mt.Advance(200 * time.Millisecond)
			mt.Frame()
			serve("work_inbox")
			mt.Advance(200 * time.Millisecond)
			mt.Frame()
			if err := mt.Click("核实本次 Android 测试包可用"); err != nil {
				t.Fatal(err, mt.Texts())
			}
			mt.Advance(300 * time.Millisecond)
			mt.Frame()
			saveMobileNativeSnapshot(t, mt, "followthrough-inbox-phone-"+theme)
			if !mt.HasText("去原会话补问一句") || !mt.HasText("人工验收并关闭") {
				t.Fatalf("mobile work items missing tracked actions: %v", mt.Texts())
			}
		})
	}
}

func TestTrackPopoverStableDuringStreaming(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.CollaborationRemote = &model.CollaborationStatus{
		Version:    1,
		Operations: []string{"track_thread", "work_inbox"},
	}
	c.SetThreads([]model.Thread{{
		ID:            1,
		Agent:         appmodel.AgentClaude,
		ServerID:      "stream-1",
		Title:         "Streaming task",
		Busy:          true,
		HistoryLoaded: true,
		StartedAtMs:   time.Now().Add(-5 * time.Second).UnixMilli(),
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "Work on this"},
			{ID: 2, Role: "assistant", Content: "Step 1…", Status: "streaming"},
		},
	}})
	c.SetActive(1)
	app.Refresh()
	tt.Frame()

	// Open "Hand off to Miya" popover from the title bar.
	if err := tt.Click("Hand off to Miya"); err != nil {
		t.Fatalf("open track popover: %v", err)
	}
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	if !app.Bots.Track.Open || !tt.HasText("Read-only check-in") {
		t.Fatalf("track popover did not open: open=%v texts=%q", app.Bots.Track.Open, tt.Texts())
	}

	// Focus the Goal input and type while the thread streams multiple updates.
	if err := tt.Click("Goal"); err != nil {
		t.Fatalf("focus goal input: %v", err)
	}
	tt.Frame()
	if !tt.Focused("Goal") {
		t.Fatalf("goal input did not take focus")
	}

	// Simulate streaming message revisions and UI bumps while the popover is open.
	for i := 0; i < 6; i++ {
		c.Update(1, func(th *model.Thread) {
			th.Messages[1].Content += " token"
			th.LastOutputAtMs = time.Now().UnixMilli()
		})
		app.Refresh()
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
	}

	if !app.Bots.Track.Open || !tt.HasText("Read-only check-in") {
		t.Fatalf("track popover closed or disappeared during streaming")
	}
	if !tt.Focused("Goal") {
		t.Fatalf("goal input lost focus (popover remounted/flickered) during streaming")
	}

	// Clicking a check-in preset updates cleanly without unmounting the popover.
	if err := tt.Click("30 min"); err != nil {
		t.Fatalf("click preset: %v", err)
	}
	tt.Frame()
	if app.Bots.Track.CheckPreset != dg.FollowUpPreset30Min {
		t.Fatalf("preset not selected: %q", app.Bots.Track.CheckPreset)
	}
}
