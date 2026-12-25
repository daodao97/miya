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
	mcpproto "miya/internal/mcp/protocol"
	phoneproto "miya/internal/phone/protocol"
	projectmodel "miya/internal/project/model"
	"miya/internal/widgets"
	"miya/locales"
)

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
