package integration

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/controller"
	dg "miya/internal/delegation"
	"miya/internal/remote"
	"miya/internal/widgets"
	"miya/locales"
)

func TestBotInboxSurfaces(t *testing.T) {
	canvas, side, panel, ink, muted, line := widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line
	hover, chosen, bubble, danger := widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger
	defer func() {
		widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line = canvas, side, panel, ink, muted, line
		widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger = hover, chosen, bubble, danger
	}()
	direct := model.Thread{ID: 305, Agent: "codex", ServerID: "dm", Title: "Private conversation", HistoryLoaded: true, Loaded: true, Resumed: true, Messages: []model.Message{
		{ID: 61, Role: "user", Content: "Can you check the release notes?"},
		{ID: 62, Role: "assistant", Content: "Sure. Which version?"},
		{ID: 63, Role: "user", Content: "The latest version."},
		{ID: 64, Role: "tool", Kind: "commandExecution", Status: "completed", Item: &model.Activity{Command: "git log -1"}, Presentation: &model.MessagePresentation{Title: "Read changelog", Content: "Full changelog contents"}},
		{ID: 65, Role: "assistant", Content: "The draft covers **group chats**. I’d add a short example showing how to mention an assistant."},
	}}
	reply := model.Thread{ID: 304, Agent: "codex", ServerID: "group", Title: "Release planning", HistoryLoaded: true, Resumed: true, Messages: []model.Message{
		{ID: 51, Role: "user", Content: "@Scout @Editor What should go in the release notes?"},
		{ID: 52, Role: "user", Content: model.DelegationNoticeHeading + " Read each fixed result with read_task.", Delegations: []model.DelegationCard{
			{TaskID: "task-1", RoleReply: true, Agent: "Scout", Thread: model.ThreadRef{Source: testReferenceSource, Backend: "codex", SessionID: "child"}.URL(), State: "completed", Quote: "Lead with **group chats** and the new team templates."},
			{TaskID: "task-2", RoleReply: true, Agent: "Editor", State: "completed", Quote: "Show how to mention a teammate and review their work."},
		}},
	}}
	threads := []model.Thread{
		{ID: 301, Agent: "codex", ServerID: "release", Title: "Release review", LastActivityAt: 100, CompletionNoticeBody: "The release notes are ready."},
		{ID: 302, Agent: "codex", ServerID: "lint", Title: "Build checks", LastActivityAt: 200, Busy: true, LiveOperation: "command"},
	}
	for _, theme := range []string{"light", "dark"} {
		t.Run("desktop-"+theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			c := app.C.(*controller.Controller)
			c.InitBots(t.TempDir())
			b, err := c.CreateBot(bot.CreateInput{Name: "Scout", Agent: "codex", Policy: "on-request", Purpose: "Check upcoming releases"})
			if err != nil {
				t.Fatal(err)
			}
			c.ProjectCache = map[string][]model.Thread{b.HomePath: threads}
			c.Collaboration = controller.NewCollaboration(c, t.TempDir())
			defer c.Collaboration.Stop()
			manager := c.Collaboration.Manager
			task, err := manager.Create(dg.StartInput{From: c.ThreadRef(threads[0]).URL(), RequestID: "review", Title: "Prepare release notes", Prompt: "Review the diff", Agent: "codex", Workspace: c.Cwd})
			if err != nil {
				t.Fatal(err)
			}
			if err = manager.Observe(dg.Event{TaskID: task.ID, Target: c.ThreadRef(threads[1]).URL(), State: dg.Completed, Result: dg.Result{Text: "Drafted the changelog for the next release."}}); err != nil {
				t.Fatal(err)
			}
			app.Appearance = theme
			app.ApplyAppearance()
			app.Refresh()
			tt.Advance(time.Second)
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err, tt.Texts())
				}
				tt.Advance(time.Second)
			}
			click("Messages & Work items")
			click("Messages")
			if !tt.HasText("The release notes are ready.") || !tt.HasText("Running a command") {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "messages-desktop-"+theme)
			click("Work items")
			click(task.Title)
			if !tt.HasText("Accept result") || !tt.HasText("Request changes") {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "items-desktop-"+theme)
			click("Request changes")
			if !tt.HasText("Send") {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "items-followup-desktop-"+theme)
			click("Cancel")
			click("Accept result")
			for i := 0; i < 100 && !tt.HasText("Undo acceptance"); i++ {
				time.Sleep(time.Millisecond * 5)
				tt.Advance(time.Second)
			}
			if !tt.HasText("Undo acceptance") {
				t.Fatal(tt.Texts())
			}
			raw, _ := json.Marshal(appmodel.ResultReview{ID: task.ID, Source: "different", Revision: task.Revision, Accept: true})
			if _, err := c.CollaborationUserOp(appmodel.CollaborationRequest{Operation: "review_result", Arguments: raw}); err == nil {
				t.Fatal("wrong source accepted")
			}
			app.ShowNewBot()
			app.Refresh()
			tt.Advance(time.Second)
			click("Development team")
			if len(app.Bots.Group.Starters(app.Bots.NewName)) != 2 {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "team-desktop-"+theme)
			click("Group chat")
			click("Hide sidebar")
			click("Scout")
			click("Show sidebar")
			if len(app.Bots.Group.Members) != 1 {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "group-desktop-"+theme)
			room, err := c.CreateBot(bot.CreateInput{Name: "Release team", Agent: "codex", Members: []string{b.ID}, Starters: []bot.Starter{{Name: "Editor", Purpose: "Review the release notes"}}})
			if err != nil {
				t.Fatal(err)
			}
			project := c.Cwd
			c.SetReady(true)
			app.Refresh()
			tt.Advance(time.Second)
			click(room.Name)
			if c.Cwd != room.HomePath || !tt.HasText("@Scout") || tt.HasText("Let’s build") {
				t.Fatal("sidebar did not open group", c.Cwd, tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "im-empty-desktop-"+theme)
			c.SetThreads([]model.Thread{{ID: reply.ID, Agent: "codex"}})
			c.SetActive(reply.ID)
			c.Update(reply.ID, func(th *model.Thread) { *th = reply })
			app.Refresh()
			tt.Advance(time.Second)
			if !tt.HasText("Show how to mention") {
				t.Fatal(tt.Texts())
			}
			if tt.HasText("gpt-test") {
				t.Fatal("project controls visible in IM")
			}
			saveMobileNativeSnapshot(t, tt, "im-desktop-"+theme)
			click("Model settings")
			if !tt.HasText("gpt-test") {
				t.Fatal("hidden model controls are unreachable", tt.Texts())
			}
			click("Model settings")
			if tt.HasText("gpt-test") {
				t.Fatal("model controls did not collapse", tt.Texts())
			}
			click("Mention assistant")
			tt.Type("sc")
			tt.Advance(time.Second)
			if !tt.HasText("@Scout") {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "mentions-desktop-"+theme)
			click("@Scout")
			if c.Draft() != "@Scout " {
				t.Fatal(c.Draft())
			}
			click("Scout")
			if c.Cwd != b.HomePath || !tt.HasText(b.Purpose) || tt.HasText("Let’s build") {
				t.Fatal("sidebar did not open private chat", c.Cwd, tt.Texts())
			}
			c.SetThreads([]model.Thread{{ID: direct.ID, Agent: "codex"}})
			c.SetActive(direct.ID)
			c.Update(direct.ID, func(th *model.Thread) { *th = direct })
			app.Refresh()
			tt.Advance(time.Second)
			if !tt.HasText("Which version?") || tt.HasText("Full changelog contents") {
				t.Fatal("wrong private chat contents", tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "im-direct-desktop-"+theme)
			click("New thread")
			if c.Cwd != project || !tt.HasText("Let’s build") || !tt.HasText("gpt-test") {
				t.Fatal("could not return to project", c.Cwd, tt.Texts())
			}
			click("Scout")
			if c.Active() != direct.ID || !tt.HasText("Which version?") || tt.HasText("gpt-test") {
				t.Fatal("private chat did not reopen", c.Active(), tt.Texts())
			}
		})
	}
	for _, theme := range []string{"light", "dark"} {
		t.Run("mobile-"+theme, func(t *testing.T) {
			m := testMobileApp()
			m.Connected = true
			m.State.BotsSupported = true
			m.State.ReferenceSource = testReferenceSource
			m.State.Bots = []bot.View{{ID: "scout", Name: "Scout", HomePath: "/scout", HomeServerID: "release"}}
			m.State.BotThreads = map[string][]model.Thread{"/scout": threads}
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetDark(theme == "dark")
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			openMobileDrawer(t, tt)
			if err := tt.Click("Messages"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(time.Second)
			if !tt.HasText("The release notes are ready.") {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "messages-phone-"+theme)
			left, right := net.Pipe()
			m.Conn = remote.NewPipeConn(left)
			host := remote.NewPipeConn(right)
			defer host.Close()
			defer m.Conn.Close()
			m.State.Collaboration = &model.CollaborationStatus{Version: 1, BotGroups: true, Operations: []string{"work_inbox", "review_result", "follow_up_task"}}
			if err := tt.Click("Work items"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(time.Second)
			host.SetReadDeadline(time.Now().Add(time.Second))
			var req remote.Request
			if err := host.Receive(&req); err != nil {
				t.Fatal(err, tt.Texts())
			}
			var op appmodel.CollaborationRequest
			if json.Unmarshal(req.Collaboration, &op) != nil || op.Operation != "work_inbox" {
				t.Fatalf("unexpected request: %s", req.Op)
			}
			ref := model.ThreadRef{Source: testReferenceSource, Backend: "codex", SessionID: "release"}
			target := ref
			target.SessionID = "lint"
			inbox := appmodel.WorkInbox{Items: []appmodel.WorkItem{
				{ID: "checks", Owner: "Scout", Workspace: "miya", GitBranch: "main", GitChanges: 2, Agent: "Codex", Kind: "running", Title: "Check the build", Detail: "Running tests"},
				{ID: "release", Owner: "Reviewer", Workspace: "miya", GitBranch: "main", GitChanges: 1, Agent: "Codex", Kind: "completed", Title: "Prepare release notes", Detail: "Drafted the changelog for the next release.", Artifacts: []string{"/tmp/CHANGELOG.md"}, Reviewable: true, Revision: 2, From: ref.URL(), Target: target.URL()},
			}}
			data, _ := json.Marshal(map[string]any{"request_id": req.RequestID, "result": inbox})
			m.ReceiveCollaboration(data, "")
			tt.Advance(time.Second)
			if err := tt.Click("Prepare release notes"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(time.Second)
			if !tt.HasText("Accept result") || !tt.HasText("Request changes") {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "items-phone-"+theme)
			m.Conn = nil
			if err := tt.Click("Messages"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(time.Second)
			if err := tt.Click("Scout · Build checks"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(time.Second)
			if m.Open != 302 {
				t.Fatalf("wrong conversation %d", m.Open)
			}
			m.OpenDrawerPage("/bots")
			m.Bots.Mode = "create"
			m.Refresh()
			tt.Advance(time.Second)
			for _, label := range []string{"Writing team", "Group chat", "Scout"} {
				if err := tt.Click(label); err != nil {
					t.Fatal(err, tt.Texts())
				}
				tt.Advance(time.Second)
				if label == "Writing team" {
					saveMobileNativeSnapshot(t, tt, "team-phone-"+theme)
				}
			}
			if len(m.Bots.Group.Members) != 1 {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "group-phone-"+theme)
			m.State.Bots = append(m.State.Bots, bot.View{ID: "team", HomePath: "/team", Name: "Release team", Members: []string{"scout", "editor"}}, bot.View{ID: "editor", Name: "Editor", HomePath: "/editor"})
			m.State.Bots[len(m.State.Bots)-2].Agent = "codex"
			m.State.Bots[len(m.State.Bots)-2].Policy = "on-request"
			m.Bots.Mode = "messages"
			m.Refresh()
			tt.Advance(time.Second)
			if err := tt.Click("Group chat · Release team"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(time.Second)
			if m.ComposerProject() != "/team" || m.SendOptions("codex").Policy != "on-request" {
				t.Fatal("group draft escaped to project", m.ComposerProject(), tt.Texts())
			}
			if tt.HasText("Let’s build") || tt.HasText("Select project") {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "im-empty-phone-"+theme)
			m.State.BotThreads["/team"] = []model.Thread{reply}
			m.OpenThread(reply)
			m.ShowThread(reply)
			m.Refresh()
			tt.Advance(time.Second)
			saveMobileNativeSnapshot(t, tt, "im-phone-"+theme)
			m.Draft = "@sc"
			m.Refresh()
			tt.Advance(time.Second)
			if !tt.HasText("Show how to mention") || !tt.HasText("@Scout") {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "mentions-phone-"+theme)
			if err := tt.Click("@Scout"); err != nil || m.Draft != "@Scout " {
				t.Fatal(err, m.Draft)
			}
			m.State.BotThreads["/scout"] = []model.Thread{direct}
			m.OpenThread(direct)
			m.ShowThread(direct)
			m.Refresh()
			tt.Advance(time.Second)
			if !tt.HasText("Which version?") || tt.HasText("Full changelog contents") {
				t.Fatal("wrong private chat contents", tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "im-direct-phone-"+theme)
		})
	}
}

func TestBotInboxDeleteWorkItemsSnapshots(t *testing.T) {
	t.Cleanup(func() {
		locales.SetCurrent("en")
		widgets.ApplyDesktopPalette(false)
	})
	for _, theme := range []string{"light", "dark"} {
		t.Run("desktop-"+theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			c := app.C.(*controller.Controller)
			c.InitBots(t.TempDir())
			b, err := c.CreateBot(bot.CreateInput{Name: "Miya", Agent: "codex", Policy: "on-request"})
			if err != nil {
				t.Fatal(err)
			}
			origin := model.Thread{ID: 401, Agent: "codex", ServerID: "origin-del", Title: "Miya 主会话", LastActivityAt: 100}
			c.ProjectCache = map[string][]model.Thread{b.HomePath: {origin}}
			c.Collaboration = controller.NewCollaboration(c, t.TempDir())
			defer func() { c.Collaboration.Stop(); <-c.Collaboration.Done() }()
			m := c.Collaboration.Manager
			fromRef := c.ThreadRef(origin).URL()

			stuck, err := m.Create(dg.StartInput{From: fromRef, RequestID: "stuck-1", Title: "用 UCU 填写 Lark 11 月数据", Prompt: "填写数据", Agent: "codex", Workspace: c.Cwd})
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Observe(dg.Event{TaskID: stuck.ID, State: dg.NeedsAttention, Result: dg.Result{Error: "等待你确认浏览器操作"}}); err != nil {
				t.Fatal(err)
			}
			failed, err := m.Create(dg.StartInput{From: fromRef, RequestID: "fail-1", Title: "用 UCU 填写 Lark 11 月业绩", Prompt: "填写业绩", Agent: "codex", Workspace: c.Cwd})
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Observe(dg.Event{TaskID: failed.ID, State: dg.Failed, Result: dg.Result{Error: "API Error: Request rejected (429)"}}); err != nil {
				t.Fatal(err)
			}
			for _, spec := range []struct{ id, title, res string }{
				{"c1", "优先修复当前 Miya Bot 会话收不到结果", "已完成修复并通过回归测试。"},
				{"c2", "独立评审 Miya Bot「交给 Miya 跟进」设计", "已输出结构化评审意见。"},
				{"c3", "Webot 拉取文件翻译反馈", "已找到 14 条翻译反馈并整理汇总。"},
			} {
				tk, err := m.Create(dg.StartInput{From: fromRef, RequestID: spec.id, Title: spec.title, Prompt: spec.title, Agent: "codex", Workspace: c.Cwd})
				if err != nil {
					t.Fatal(err)
				}
				if err := m.Observe(dg.Event{TaskID: tk.ID, State: dg.Completed, Result: dg.Result{Text: spec.res}}); err != nil {
					t.Fatal(err)
				}
			}

			locales.SetCurrent("zh-Hans")
			app.Appearance = theme
			app.ApplyAppearance()
			tt.SetDark(theme == "dark")
			tt.SetLocale("zh-Hans")
			app.Section = "Bots"
			app.Bots.Mode = "items"
			app.Refresh()
			tt.Advance(500 * time.Millisecond)
			tt.Frame()

			if err := tt.Click("用 UCU 填写 Lark 11 月业绩"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			if !tt.HasText("删除") || !tt.HasText("清空") {
				t.Fatalf("missing delete/clear controls: %v", tt.Texts())
			}
			if err := tt.Click("删除"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			if !tt.HasText("确认删除") {
				t.Fatalf("missing confirm delete button: %v", tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "work-delete-desktop-"+theme)

			if err := tt.Click("确认删除"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			for i := 0; i < 60 && tt.HasText("用 UCU 填写 Lark 11 月业绩"); i++ {
				time.Sleep(10 * time.Millisecond)
				tt.Advance(200 * time.Millisecond)
				tt.Frame()
			}
			if tt.HasText("用 UCU 填写 Lark 11 月业绩") {
				t.Fatalf("deleted item still shown: %v", tt.Texts())
			}

			if err := tt.Click("清空"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			if !tt.HasText("确认清空") {
				t.Fatalf("missing confirm clear button: %v", tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "work-clear-desktop-"+theme)

			if err := tt.Click("确认清空"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			for i := 0; i < 60 && tt.HasText("Webot 拉取文件翻译反馈"); i++ {
				time.Sleep(10 * time.Millisecond)
				tt.Advance(200 * time.Millisecond)
				tt.Frame()
			}
			if tt.HasText("Webot 拉取文件翻译反馈") || tt.HasText("优先修复当前 Miya Bot 会话收不到结果") {
				t.Fatalf("cleared items still shown: %v", tt.Texts())
			}
		})
	}

	for _, theme := range []string{"light", "dark"} {
		t.Run("mobile-"+theme, func(t *testing.T) {
			proj := t.TempDir()
			c := serverController(proj, "")
			c.InitBots(t.TempDir())
			b, err := c.CreateBot(bot.CreateInput{Name: "Miya", Agent: "codex", Policy: "on-request"})
			if err != nil {
				t.Fatal(err)
			}
			origin := model.Thread{ID: 402, Agent: "codex", ServerID: "origin-m-del", Title: "Miya 主会话", LastActivityAt: 100}
			c.ProjectCache = map[string][]model.Thread{b.HomePath: {origin}}
			c.Collaboration = controller.NewCollaboration(c, t.TempDir())
			defer func() { c.Collaboration.Stop(); <-c.Collaboration.Done() }()
			cm := c.Collaboration.Manager
			fromRef := c.ThreadRef(origin).URL()

			stuck, _ := cm.Create(dg.StartInput{From: fromRef, RequestID: "ms1", Title: "用 UCU 填写 Lark 11 月数据", Prompt: "填写数据", Agent: "codex", Workspace: proj})
			_ = cm.Observe(dg.Event{TaskID: stuck.ID, State: dg.NeedsAttention, Result: dg.Result{Error: "等待你确认浏览器操作"}})
			failed, _ := cm.Create(dg.StartInput{From: fromRef, RequestID: "mf1", Title: "用 UCU 填写 Lark 11 月业绩", Prompt: "填写业绩", Agent: "codex", Workspace: proj})
			_ = cm.Observe(dg.Event{TaskID: failed.ID, State: dg.Failed, Result: dg.Result{Error: "API Error: Request rejected (429) · Platform is over capacity"}})
			for _, spec := range []struct{ id, title, res string }{
				{"mc1", "优先修复当前 Miya Bot 会话收不到结果", "已完成修复并通过回归测试。"},
				{"mc2", "独立评审 Miya Bot「交给 Miya 跟进」设计", "已输出结构化评审意见。"},
				{"mc3", "Webot 拉取文件翻译反馈", "已找到 14 条翻译反馈并整理汇总。"},
			} {
				tk, _ := cm.Create(dg.StartInput{From: fromRef, RequestID: spec.id, Title: spec.title, Prompt: spec.title, Agent: "codex", Workspace: proj})
				_ = cm.Observe(dg.Event{TaskID: tk.ID, State: dg.Completed, Result: dg.Result{Text: spec.res}})
			}

			locales.SetCurrent("zh-Hans")
			m := testMobileApp()
			m.PushDisabled = true
			m.ApplyPhoneState(c.PhoneSnapshot())
			m.Bots.Mode = "items"
			m.OpenDrawerPage("/bots")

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
					res := runCollabOp(t, c, call)
					body, err := json.Marshal(res)
					if err != nil {
						t.Fatal(err)
					}
					ack, _ := json.Marshal(map[string]any{"request_id": req.RequestID, "result": json.RawMessage(body)})
					m.ReceiveCollaboration(ack, "")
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
			serve("work_inbox")
			mt.Advance(300 * time.Millisecond)
			mt.Frame()

			if err := mt.Click("用 UCU 填写 Lark 11 月业绩"); err != nil {
				t.Fatal(err, mt.Texts())
			}
			mt.Advance(300 * time.Millisecond)
			mt.Frame()
			if err := mt.Click("删除"); err != nil {
				t.Fatal(err, mt.Texts())
			}
			mt.Advance(200 * time.Millisecond)
			mt.Frame()
			if !mt.HasText("确认删除") {
				t.Fatalf("mobile missing confirm delete: %v", mt.Texts())
			}
			saveMobileNativeSnapshot(t, mt, "work-delete-phone-"+theme)

			if err := mt.Click("确认删除"); err != nil {
				t.Fatal(err, mt.Texts())
			}
			serve("delete_work_item")
			mt.Advance(300 * time.Millisecond)
			mt.Frame()
			serve("work_inbox")
			mt.Advance(300 * time.Millisecond)
			mt.Frame()
			if mt.HasText("用 UCU 填写 Lark 11 月业绩") {
				t.Fatalf("mobile deleted item still visible: %v", mt.Texts())
			}

			if err := mt.Click("清空"); err != nil {
				t.Fatal(err, mt.Texts())
			}
			mt.Advance(200 * time.Millisecond)
			mt.Frame()
			if !mt.HasText("确认清空") {
				t.Fatalf("mobile missing confirm clear: %v", mt.Texts())
			}
			saveMobileNativeSnapshot(t, mt, "work-clear-phone-"+theme)

			if err := mt.Click("确认清空"); err != nil {
				t.Fatal(err, mt.Texts())
			}
			serve("delete_work_item")
			mt.Advance(300 * time.Millisecond)
			mt.Frame()
			serve("work_inbox")
			mt.Advance(300 * time.Millisecond)
			mt.Frame()
			if mt.HasText("Webot 拉取文件翻译反馈") {
				t.Fatalf("mobile cleared items still visible: %v", mt.Texts())
			}
		})
	}
}
