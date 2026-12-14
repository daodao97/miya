package integration

import (
	"encoding/json"
	"net"
	"os"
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

func TestIMGroupSnapshots(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	prev := locales.Current()
	locales.SetCurrent("zh-Hans")
	defer locales.SetCurrent(prev)
	canvas, side, panel, ink, muted, line := widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line
	hover, chosen, bubble, danger := widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger
	defer func() {
		widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line = canvas, side, panel, ink, muted, line
		widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger = hover, chosen, bubble, danger
	}()

	const name = "运营助手"
	task := model.DelegationCard{
		TaskID: "task-0123456789abcdef0123456789abcdef", Agent: "Codex", State: "completed",
		Title: "核对各家供应商的实际扣款", Request: "只读核对今日账单。", Quote: "账单归档仅覆盖到今天零点。",
		Thread: model.ThreadRef{Source: testReferenceSource, Backend: "codex", SessionID: "billing"}.URL(),
	}
	receipt := task
	receipt.Read = true
	// The user-role delegation notice resumes the same speaker in a new turn.
	th := model.Thread{ID: 304, Agent: "codex", ServerID: "review", HistoryLoaded: true, Loaded: true, Resumed: true, Messages: []model.Message{
		{ID: 1, Role: "user", TurnID: "initial", Content: "为什么又去看后台？不是有对账技能吗？"},
		{ID: 2, Role: "assistant", TurnID: "initial", Content: "我把你的问题理解成了拆分后台估算。接下来会用对账技能核对实际扣款。"},
		{ID: 3, Role: "activity", TurnID: "initial", Kind: "tool", Status: "completed", Presentation: &model.MessagePresentation{Title: "读取对账说明", Icon: "file-text", Content: "仅使用只读模式。"}},
		{ID: 4, Role: "tool", TurnID: "initial", Kind: "mcpToolCall", Status: "completed", Item: &model.Activity{Server: "miya", Tool: "start_task"}, Delegations: []model.DelegationCard{task}},
		{ID: 5, Role: "assistant", TurnID: "initial", Content: "已委派只读核对任务，等待结果。"},
		{ID: 6, Role: "user", TurnID: "resume", Content: model.DelegationNoticeHeading + " Read each fixed result with read_task.", Delegations: []model.DelegationCard{receipt}},
		{ID: 7, Role: "assistant", TurnID: "resume", Content: "我会检查账单覆盖的时间范围。"},
		{ID: 8, Role: "tool", TurnID: "resume", Kind: "mcpToolCall", Status: "completed", Item: &model.Activity{Server: "miya", Tool: "update_status"}},
		{ID: 9, Role: "assistant", TurnID: "resume", Content: "**今天的实扣总额还无法确认。** 已归档的账单只覆盖到今天零点，需要补齐后续记录。"},
	}}
	capture := func(t *testing.T, tt *ui.Tester, suffix string) {
		t.Helper()
		tt.Advance(time.Second)
		if tt.HasText("读取对账说明") || !tt.HasText("今天的实扣总额还无法确认") {
			t.Fatal("expected a visible conclusion with folded activity", tt.Texts())
		}
		saveMobileNativeSnapshot(t, tt, "im-group-"+suffix)
		if err := tt.Click(locales.TextIn("zh-Hans", "Agent activity")); err != nil {
			t.Fatal(err, tt.Texts())
		}
		// Clear the test pointer so a hover tooltip doesn't cover the receipt.
		tt.MoveTo(ui.Point{X: -1, Y: -1})
		tt.Advance(time.Second)
		if !tt.HasText("读取对账说明") || !tt.HasText(task.Title) || !tt.HasText("update_status") {
			t.Fatal("expanded activities missing", tt.Texts())
		}
		saveMobileNativeSnapshot(t, tt, "im-group-expanded-"+suffix)
	}
	for _, theme := range []string{"light", "dark"} {
		t.Run("desktop-"+theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			c := app.C.(*controller.Controller)
			c.InitBots(t.TempDir())
			b, err := c.CreateBot(bot.CreateInput{Name: name, Agent: th.Agent})
			if err != nil {
				t.Fatal(err)
			}
			c.Cwd = b.HomePath
			c.SetReady(true)
			c.SetThreads([]model.Thread{th})
			c.SetActive(th.ID)
			tt.SetLocale("zh-Hans")
			app.Appearance = theme
			app.ApplyAppearance()
			app.Refresh()
			capture(t, tt, "desktop-"+theme)
		})
	}
	for _, theme := range []string{"light", "dark"} {
		t.Run("phone-"+theme, func(t *testing.T) {
			m := testMobileApp()
			m.State.BotsSupported = true
			m.State.Bots = []bot.View{{ID: "ops", Name: name, Agent: th.Agent, HomePath: "/ops", HomeServerID: th.ServerID}}
			m.State.BotThreads = map[string][]model.Thread{"/ops": {th}}
			m.State.Collaboration = &model.CollaborationStatus{Version: 1, BotGroups: true}
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetLocale("zh-Hans")
			tt.SetDark(theme == "dark")
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			m.OpenThread(th)
			m.ShowThread(th)
			m.Refresh()
			capture(t, tt, "phone-"+theme)
		})
	}
}

func TestBotInboxRichSnapshots(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	prev := locales.Current()
	locales.SetCurrent("zh-Hans")
	defer locales.SetCurrent(prev)
	canvas, side, panel, ink, muted, line := widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line
	hover, chosen, bubble, danger := widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger
	defer func() {
		widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line = canvas, side, panel, ink, muted, line
		widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger = hover, chosen, bubble, danger
	}()

	threads := []model.Thread{
		{ID: 401, Agent: "codex", ServerID: "home-ops", Title: "每日对账", LastActivityAt: 300, CompletionNoticeBody: "今日各渠道账单已核对完毕。"},
		{ID: 402, Agent: "codex", ServerID: "sub-lark", Title: "填写 Lark 11 月数据", LastActivityAt: 400, Busy: true, LiveOperation: "tool"},
	}

	for _, theme := range []string{"light", "dark"} {
		t.Run("desktop-"+theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			c := app.C.(*controller.Controller)
			c.InitBots(t.TempDir())
			ops, err := c.CreateBot(bot.CreateInput{Name: "运营助手", Agent: "codex", Policy: "on-request", Purpose: "每日对账与报表同步"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.CreateBot(bot.CreateInput{Name: "研发团队", Agent: "codex", Members: []string{ops.ID}, Starters: []bot.Starter{{Name: "审查员", Purpose: "检查回归与测试覆盖"}}})
			if err != nil {
				t.Fatal(err)
			}
			c.ProjectCache = map[string][]model.Thread{ops.HomePath: threads}
			c.Collaboration = controller.NewCollaboration(c, t.TempDir())
			defer c.Collaboration.Stop()
			mgr := c.Collaboration.Manager
			ref := c.ThreadRef(threads[0]).URL()

			tWait, err := mgr.Create(dg.StartInput{From: ref, RequestID: "w1", Title: "用 UCU 填写 Lark 11 月数据", Prompt: "填表", Agent: "codex", Workspace: c.Cwd})
			if err != nil {
				t.Fatal(err)
			}
			if err = mgr.Observe(dg.Event{TaskID: tWait.ID, State: dg.NeedsAttention, Progress: "需要你确认目标表格的写入范围"}); err != nil {
				t.Fatal(err)
			}
			tRun, err := mgr.Create(dg.StartInput{From: ref, RequestID: "r1", Title: "同步 Webot 私聊回执状态", Prompt: "检查回执", Agent: "codex", Workspace: c.Cwd})
			if err != nil {
				t.Fatal(err)
			}
			if err = mgr.Observe(dg.Event{TaskID: tRun.ID, State: dg.Running, Target: c.ThreadRef(threads[1]).URL(), Progress: "正在比对最近 20 条入站消息"}); err != nil {
				t.Fatal(err)
			}
			tFail, err := mgr.Create(dg.StartInput{From: ref, RequestID: "f1", Title: "用 UCU 填写 Lark 11 月业绩", Prompt: "填业绩", Agent: "codex", Workspace: c.Cwd})
			if err != nil {
				t.Fatal(err)
			}
			if err = mgr.Observe(dg.Event{TaskID: tFail.ID, State: dg.Failed, Result: dg.Result{Error: "浏览器会话未登录，无法打开目标文档"}}); err != nil {
				t.Fatal(err)
			}
			tDone1, err := mgr.Create(dg.StartInput{From: ref, RequestID: "d1", Title: "用 subapi-reconcile 核对今日各家上游实扣", Prompt: "对账", Agent: "codex", Workspace: c.Cwd})
			if err != nil {
				t.Fatal(err)
			}
			doneTarget := model.ThreadRef{Source: testReferenceSource, Backend: "codex", SessionID: "done-exec"}.URL()
			if err = mgr.Observe(dg.Event{TaskID: tDone1.ID, State: dg.Completed, Target: doneTarget, Result: dg.Result{Text: "已核对 4 家上游渠道，实扣金额与账单归档一致。"}}); err != nil {
				t.Fatal(err)
			}
			tDone2, err := mgr.Create(dg.StartInput{From: ref, RequestID: "d2", Title: "拆分 12 月 7 日 SubAPI 成本到渠道", Prompt: "拆分", Agent: "codex", Workspace: c.Cwd})
			if err != nil {
				t.Fatal(err)
			}
			if err = mgr.Observe(dg.Event{TaskID: tDone2.ID, State: dg.Completed, Result: dg.Result{Text: "渠道成本明细已汇总到日报。"}}); err != nil {
				t.Fatal(err)
			}
			if err = mgr.ReviewResult(tDone2.ID, 2, true); err != nil {
				t.Fatal(err)
			}
			tDone3, err := mgr.Create(dg.StartInput{From: ref, RequestID: "d3", Title: "定位保存 Webot 白名单后 Miya 显示 off", Prompt: "排查", Agent: "codex", Workspace: c.Cwd})
			if err != nil {
				t.Fatal(err)
			}
			if err = mgr.Observe(dg.Event{TaskID: tDone3.ID, State: dg.Completed}); err != nil {
				t.Fatal(err)
			}

			tt.SetLocale("zh-Hans")
			app.Appearance = theme
			app.ApplyAppearance()
			app.Bots.Mode = "messages"
			app.Section = "Bots"
			app.Refresh()
			tt.MoveTo(ui.Point{X: -1, Y: -1})
			tt.Advance(time.Second)
			saveMobileNativeSnapshot(t, tt, "zh-messages-desktop-"+theme)

			if err := tt.Click("事项"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(time.Second)
			if err := tt.Click(tDone1.Title); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.MoveTo(ui.Point{X: -1, Y: -1})
			tt.Advance(time.Second)
			saveMobileNativeSnapshot(t, tt, "zh-items-desktop-"+theme)
		})
	}

	for _, theme := range []string{"light", "dark"} {
		t.Run("phone-"+theme, func(t *testing.T) {
			m := testMobileApp()
			m.Connected = true
			m.State.BotsSupported = true
			m.State.ReferenceSource = testReferenceSource
			m.State.Bots = []bot.View{
				{ID: "ops", Name: "运营助手", HomePath: "/ops", HomeServerID: "home-ops", Purpose: "每日对账与报表同步"},
				{ID: "team", Name: "研发团队", HomePath: "/team", Members: []string{"ops", "rev"}},
			}
			m.State.BotThreads = map[string][]model.Thread{"/ops": threads}
			m.State.Collaboration = &model.CollaborationStatus{Version: 1, BotGroups: true, Operations: []string{"work_inbox", "review_result"}}

			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetLocale("zh-Hans")
			tt.SetDark(theme == "dark")
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})

			m.Bots.Mode = "messages"
			m.OpenDrawerPage("/bots")
			m.Refresh()
			tt.Advance(time.Second)
			saveMobileNativeSnapshot(t, tt, "zh-messages-phone-"+theme)

			left, right := net.Pipe()
			m.Conn = remote.NewPipeConn(left)
			host := remote.NewPipeConn(right)
			defer host.Close()
			defer m.Conn.Close()

			if err := tt.Click("事项"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(time.Second)
			host.SetReadDeadline(time.Now().Add(time.Second))
			var req remote.Request
			if err := host.Receive(&req); err != nil {
				t.Fatal(err)
			}
			ref := model.ThreadRef{Source: testReferenceSource, Backend: "codex", SessionID: "home-ops"}.URL()
			target := model.ThreadRef{Source: testReferenceSource, Backend: "codex", SessionID: "sub-lark"}.URL()
			inbox := appmodel.WorkInbox{Items: []appmodel.WorkItem{
				{ID: "w1", Title: "用 UCU 填写 Lark 11 月数据", Kind: string(dg.NeedsAttention), Waiting: true, Detail: "需要确认目标表格的写入范围"},
				{ID: "r1", Owner: "运营助手", Title: "同步 Webot 私聊回执状态", Kind: string(dg.Running), Detail: "正在比对最近 20 条入站消息"},
				{ID: "f1", Title: "用 UCU 填写 Lark 11 月业绩", Kind: string(dg.Failed), Detail: "浏览器会话未登录，无法打开目标文档"},
				{ID: "d1", Owner: "运营助手", Title: "用 subapi-reconcile 核对今日各家上游实扣", Kind: string(dg.Completed), Detail: "已核对 4 家上游渠道，实扣金额与账单归档一致。", Reviewable: true, Revision: 2, From: ref, Target: target},
				{ID: "d2", Title: "拆分 12 月 7 日 SubAPI 成本到渠道", Kind: string(dg.Completed), Detail: "渠道成本明细已汇总到日报。", AcceptedAt: time.Date(2026, 12, 13, 18, 30, 0, 0, time.Local)},
			}}
			data, _ := json.Marshal(map[string]any{"request_id": req.RequestID, "result": inbox})
			m.ReceiveCollaboration(data, "")
			tt.Advance(time.Second)
			if err := tt.Click("用 subapi-reconcile 核对今日各家上游实扣"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(time.Second)
			saveMobileNativeSnapshot(t, tt, "zh-items-phone-"+theme)
		})
	}
}
