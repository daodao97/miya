package integration

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/controller"
	dg "miya/internal/delegation"
	"miya/internal/interaction"
	mcpproto "miya/internal/mcp/protocol"
	phoneproto "miya/internal/phone/protocol"
	projectmodel "miya/internal/project/model"
	"miya/internal/statecard"
	"miya/internal/widgets"
	"miya/locales"
)

func TestBotPausedDeliveryIsAResultNotAQuestion(t *testing.T) {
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
			c.StartStateCards(t.TempDir())
			c.Collaboration = controller.NewCollaboration(c, t.TempDir())
			defer c.Collaboration.Stop()
			b, err := c.CreateBot(bot.CreateInput{Name: "Miya", Agent: model.AgentCodex})
			if err != nil {
				t.Fatal(err)
			}
			project := c.Cwd
			c.Cwd = b.HomePath
			c.SetThreads([]model.Thread{{ID: 10, Agent: model.AgentCodex, ProfileID: "codex-default", Title: "复查双端任务", Busy: true}})
			c.Update(10, func(th *model.Thread) { th.ServerID = "bot-chat" })
			origin := c.ThreadWithID(10)
			from := c.ThreadRef(origin).URL()
			manager := c.Collaboration.Manager
			if err := manager.Pause(from, true); err != nil {
				t.Fatal(err)
			}
			task, err := manager.Create(dg.StartInput{From: from, RequestID: "review", Agent: model.AgentClaude, Workspace: project, Title: "核对双端交付结果", Prompt: "Review", Notify: true})
			if err != nil {
				t.Fatal(err)
			}
			r := statusRequest(mcpproto.StatusArgs{
				Purpose: "复查双端任务", References: []string{task.ID},
				WaitingFor: "此会话自动接收结果已暂停。开发继续执行，用户恢复接收后可自动回传。",
			})
			origin.Messages = []model.Message{statusCall(origin.Agent, r, 1, "bot-update")}
			c.SetThreads([]model.Thread{origin})
			writeStateCard(t, c, r)
			c.Update(origin.ID, func(th *model.Thread) {
				th.Busy = false
				th.Messages[0].Status = "completed"
				th.CompletionNoticeBody = "后台正在开发"
			})
			origin = c.ThreadWithID(origin.ID)
			if c.WaitingThreads().Has(origin) || c.WaitingVersion(origin) != 0 || c.CollaborationCapabilities().ResultReady(c.ReferenceSource, origin) {
				t.Fatal("paused delivery alone must not produce a question or an available result")
			}
			if err := manager.Observe(dg.Event{TaskID: task.ID, State: dg.Completed, Result: dg.Result{Text: "桌面端和手机端均通过检查。"}}); err != nil {
				t.Fatal(err)
			}
			mirror := controller.NewMirrorController()
			mirror.ApplyState(c.SnapshotState())
			if mirror.WaitingThreads().Has(origin) || !mirror.CollaborationCapabilities().ResultReady(c.ReferenceSource, origin) {
				t.Fatal("desktop service mirror lost the result or showed a false question")
			}
			app.Appearance = theme
			app.ApplyAppearance()
			app.Section, app.Bots.Mode = "Bots", "messages"
			locales.SetCurrent("zh-Hans")
			desktop.SetDark(theme == "dark")
			desktop.SetLocale("zh-Hans")
			app.Refresh()
			desktop.Advance(time.Second)
			assertReady := func(tt *ui.Tester) {
				t.Helper()
				if _, waiting := tt.Find("等你处理：Miya"); waiting || !tt.HasText("结果待查看") || tt.HasText("等你回答") || tt.HasText("后台正在开发") {
					t.Fatalf("expected a result without a waiting indicator: %v", tt.Texts())
				}
			}
			assertReady(desktop)
			if !desktop.HasText("在「事项」查看") {
				t.Fatal("missing result location in the chat preview", desktop.Texts())
			}
			saveMobileNativeSnapshot(t, desktop, "bot-ready-desktop-"+theme)
			app.Bots.Mode = "items"
			app.Refresh()
			desktop.Advance(time.Second)
			assertReady(desktop)
			if !desktop.HasText(task.Title) || !desktop.HasText("自动接收已暂停") {
				t.Fatal("missing result or paused delivery context", desktop.Texts())
			}
			saveMobileNativeSnapshot(t, desktop, "bot-ready-items-desktop-"+theme)

			// The shared Agent tasks panel fetches a summary first, then the
			// full result. Neither read should acknowledge or resume delivery.
			pane, view, ok := app.CollaborationPane(origin)
			if !ok {
				t.Fatal("missing Agent tasks panel")
			}
			view.ToggleElsewhere = false
			pane.Refresh(view.Capability, view.Call, false)
			pane.SetOpen(true)
			panel := ui.NewTester(func() { pane.Draw(view) }, 390, 720)
			defer panel.Close()
			panel.SetDark(theme == "dark")
			panel.SetLocale("zh-Hans")
			for _, page := range []string{"list", "detail"} {
				if page == "detail" {
					if err := panel.Click(task.Title); err != nil {
						t.Fatal(err, panel.Texts())
					}
				}
				panel.Advance(time.Second)
				if !panel.HasText("结果待查看") || !panel.HasText("继续接收结果") || !panel.HasText("桌面端和手机端均通过检查。") {
					t.Fatalf("missing result or pause context in %s: %v", page, panel.Texts())
				}
				saveMobileNativeSnapshot(t, panel, "bot-ready-panel-"+page+"-"+theme)
			}

			phone := c.PhoneSnapshot()
			m := testMobileApp()
			m.PushDisabled = true
			m.ApplyPhoneState(phone)
			mt := ui.NewTester(m.ViewRoot, 390, 844)
			defer mt.Close()
			mt.SetDark(theme == "dark")
			mt.SetScale(2)
			setSafeInsets(mt, safeInsets{Top: 59, Bottom: 34})
			openMobileDrawer(t, mt)
			mt.SetLocale("zh-Hans")
			mt.Advance(time.Second)
			assertReady(mt)
			saveMobileNativeSnapshot(t, mt, "bot-ready-drawer-mobile-"+theme)
			if err := mt.Click("消息"); err != nil {
				t.Fatal(err, mt.Texts())
			}
			mt.Advance(time.Second)
			assertReady(mt)
			if !mt.HasText("在「事项」查看") {
				t.Fatal("missing result location in the phone preview", mt.Texts())
			}
			saveMobileNativeSnapshot(t, mt, "bot-ready-mobile-"+theme)

			// A native approval or a real question still takes priority over a ready result.
			c.SetApprovals([]interaction.Request{{ID: json.RawMessage("7"), ThreadID: origin.ServerID}})
			if !c.WaitingThreads().Has(origin) || c.WaitingVersion(origin) != 0 {
				t.Fatal("lost an open approval or made it dismissible")
			}
			c.SetApprovals(nil)
			ask := statecard.Card{Purpose: "发布", WaitingFor: "自动接收已暂停，请确认是否发布", References: []string{task.ID}}
			if _, err := c.WriteStateCard(origin, model.Message{}, ask); err != nil {
				t.Fatal(err)
			}
			if !c.WaitingThreads().Has(origin) || c.WaitingVersion(origin) == 0 {
				t.Fatal("lost a real decision while receiving is paused")
			}
			app.Bots.Mode = "messages"
			app.Refresh()
			desktop.Advance(time.Second)
			if !desktop.HasText(ask.WaitingFor) || desktop.HasText("结果待查看") {
				t.Fatal("the pending result displaced the user's question", desktop.Texts())
			}
			task, err = manager.Read(task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := manager.ReviewResult(task.ID, task.Revision, true); err != nil {
				t.Fatal(err)
			}
			next := c.PhoneSnapshot()
			full, err := json.Marshal(next)
			if err != nil {
				t.Fatal(err)
			}
			delta, changed, useFull := phoneproto.ComputeStateDelta(phone, next, full)
			if !changed || useFull {
				t.Fatal("expected an incremental phone update")
			}
			updated, err := phoneproto.ApplyStateDelta(phone, delta)
			if err != nil || updated.Collaboration.ResultReady(c.ReferenceSource, origin) || updated.Waiting[appmodel.DesktopUnreadKey(origin)] != ask.WaitingFor || !manager.Paused(from) {
				t.Fatalf("acceptance changed delivery, lost the question, or left a stale result: %v, %+v", err, updated.Collaboration)
			}
		})
	}
}

func TestBotConversationsStayInBotsSectionDesktopAndMobile(t *testing.T) {
	t.Cleanup(func() {
		locales.SetCurrent("en")
		widgets.ApplyDesktopPalette(false)
	})
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, _ := testApp(t)
			c := app.C.(*controller.Controller)
			c.Connecting = true
			c.Run = func(func()) {}
			c.LoadDesktopUnread()
			c.StartStateCards(filepath.Join(t.TempDir(), "status"))
			c.InitBots(t.TempDir())
			c.Collaboration = controller.NewCollaboration(c, t.TempDir())
			defer c.Collaboration.Stop()

			miyaBot, err := c.CreateBot(bot.CreateInput{Name: "Miya", Agent: appmodel.AgentCodex, Policy: "on-request"})
			if err != nil {
				t.Fatal(err)
			}
			scoutBot, err := c.CreateBot(bot.CreateInput{Name: "Scout", Agent: appmodel.AgentClaude, Policy: "on-request"})
			if err != nil {
				t.Fatal(err)
			}
			projPath := c.Cwd
			c.SetProjects([]projectmodel.Project{{Name: "miya", Path: projPath}})

			ask := statusRequest(mcpproto.StatusArgs{Purpose: "盘点项目", WaitingFor: "是否继续汇总所有项目"})
			projThread := model.Thread{ID: 1, Agent: appmodel.AgentClaude, ServerID: "proj-run", Title: "项目正常进行中的会话", Busy: true, LastActivityAt: 900}
			miyaThread := model.Thread{
				ID:             20,
				Agent:          appmodel.AgentCodex,
				ServerID:       "bot-miya-chat",
				Title:          "盘点一下我所有的项目以及背景",
				Busy:           true,
				LastActivityAt: 950,
				Messages: []model.Message{
					{ID: 1, Role: "user", Content: "盘点一下我所有的项目以及背景", SentAtMs: 1000},
					statusCall(appmodel.AgentCodex, ask, 2, "item-bot-wait"),
				},
			}
			scoutThread := model.Thread{
				ID:                   21,
				Agent:                appmodel.AgentClaude,
				ServerID:             "bot-scout-chat",
				Title:                "Scout 后台巡检对话",
				CompletedAtMs:        1200,
				LastActivityAt:       920,
				CompletionNoticeBody: "所有仓库状态正常。",
			}

			// Start inside Miya's bot workspace while Miya is actively running.
			c.Cwd = miyaBot.HomePath
			c.SetThreads([]model.Thread{miyaThread})
			c.ProjectCache = map[string][]model.Thread{
				projPath:          {projThread},
				miyaBot.HomePath:  {miyaThread},
				scoutBot.HomePath: {scoutThread},
			}
			c.DesktopUnread = map[string]int64{appmodel.DesktopUnreadKey(scoutThread): 1200}

			// 1. While Miya bot is running, it must NOT leak into sidebar In progress / Completed.
			waiting, running, completed := app.SidebarActivityThreads()
			if len(waiting) != 0 || len(completed) != 0 || len(running) != 1 || running[0].ID != projThread.ID {
				t.Fatalf("running bot leaked into desktop sidebar activity: waiting=%+v running=%+v completed=%+v", waiting, running, completed)
			}

			// 2. When Miya bot settles on a waiting card, it must NOT leak into sidebar Waiting for you.
			writeStateCard(t, c, ask)
			c.Update(miyaThread.ID, func(th *model.Thread) {
				th.Busy = false
				th.Messages[len(th.Messages)-1].Status = "completed"
			})
			c.ProjectCache[miyaBot.HomePath] = c.Threads()

			waiting, running, completed = app.SidebarActivityThreads()
			if len(waiting) != 0 || len(completed) != 0 || len(running) != 1 || running[0].ID != projThread.ID {
				t.Fatalf("waiting/unread bot leaked into desktop sidebar activity: waiting=%+v running=%+v completed=%+v", waiting, running, completed)
			}

			// 3. Desktop sidebar renders status dots on Bots rows without duplicating bot threads.
			app.ExpandedProject = ""
			app.RecentCollapsed = true
			app.Appearance = theme
			app.ApplyAppearance()
			locales.SetCurrent("zh-Hans")
			desktop := ui.NewTesterWith(app.SidebarView, 260, 760, ui.TesterOptions{Dark: theme == "dark"})
			defer desktop.Close()
			desktop.SetScale(2)
			desktop.Frame()
			desktop.Advance(time.Second)
			saveMobileNativeSnapshot(t, desktop, "bot-sidebar-desktop-"+theme+"-zh")

			if desktop.HasText(miyaThread.Title) || desktop.HasText(scoutThread.Title) {
				t.Fatalf("bot threads leaked into desktop sidebar: %v", desktop.Texts())
			}
			if desktop.HasText("等你回答") || desktop.HasText("已完成") {
				t.Fatalf("bot-only waiting/completed sections should not render in desktop sidebar: %v", desktop.Texts())
			}
			if !desktop.HasText(projThread.Title) {
				t.Fatalf("regular project running thread missing from desktop sidebar: %v", desktop.Texts())
			}
			if _, ok := desktop.Find("等你处理：Miya"); !ok {
				t.Fatalf("Miya bot row missing waiting indicator: %v", desktop.Texts())
			}
			if _, ok := desktop.Find("待读：Scout"); !ok {
				t.Fatalf("Scout bot row missing unread indicator: %v", desktop.Texts())
			}

			// 4. Bots -> Messages and Bots -> Work items still surface the waiting bot & reason.
			locales.SetCurrent("en")
			app.Bots.Mode = "messages"
			app.Section = "Bots"
			app.Refresh()
			full := ui.NewTesterWith(app.Render, 1080, 760, ui.TesterOptions{Dark: theme == "dark"})
			defer full.Close()
			full.Frame()
			full.Advance(time.Second)
			if !full.HasText("是否继续汇总所有项目") {
				t.Fatalf("Bots -> Messages missing waiting reason for Miya: %v", full.Texts())
			}
			app.Bots.Mode = "items"
			app.Bots.Feed.Reset()
			app.Refresh()
			full.Frame()
			full.Advance(time.Second)
			if !full.HasText(miyaThread.Title) || !full.HasText("是否继续汇总所有项目") {
				t.Fatalf("Bots -> Work items missing waiting bot conversation or reason: %v", full.Texts())
			}

			// 5. Mobile mirrors the exact same behavior in drawer and home activity.
			m := testMobileApp()
			m.Connected = true
			m.PushDisabled = true
			data, err := json.Marshal(c.PhoneSnapshot())
			if err != nil {
				t.Fatal(err)
			}
			var state phoneproto.State
			if err := json.Unmarshal(data, &state); err != nil {
				t.Fatal(err)
			}
			m.ApplyPhoneState(state)

			mWaiting, mRunning, mCompleted := m.SidebarActivityThreads()
			if len(mWaiting) != 0 || len(mCompleted) != 0 || len(mRunning) != 1 || mRunning[0].ID != projThread.ID {
				t.Fatalf("bot threads leaked into mobile sidebar activity: waiting=%+v running=%+v completed=%+v", mWaiting, mRunning, mCompleted)
			}

			mt := ui.NewTester(m.ViewRoot, 390, 844)
			defer mt.Close()
			mt.SetScale(2)
			mt.SetDark(theme == "dark")
			setSafeInsets(mt, safeInsets{Top: 59, Bottom: 34})
			openMobileDrawer(t, mt)
			mt.SetLocale("zh-Hans")
			mt.Advance(time.Second)
			saveMobileNativeSnapshot(t, mt, "bot-sidebar-mobile-"+theme+"-zh")

			if mt.HasText(miyaThread.Title) || mt.HasText(scoutThread.Title) {
				t.Fatalf("bot threads leaked into mobile drawer: %v", mt.Texts())
			}
			if mt.HasText("等你回答") || mt.HasText("已完成") {
				t.Fatalf("bot-only waiting/completed sections should not render in mobile drawer: %v", mt.Texts())
			}
			if !mt.HasText(projThread.Title) {
				t.Fatalf("regular project running thread missing from mobile drawer: %v", mt.Texts())
			}
			if _, ok := mt.Find("等你处理：Miya"); !ok {
				t.Fatalf("mobile Miya bot row missing waiting indicator: %v", mt.Texts())
			}
			if _, ok := mt.Find("待读：Scout"); !ok {
				t.Fatalf("mobile Scout bot row missing unread indicator: %v", mt.Texts())
			}
		})
	}
}
