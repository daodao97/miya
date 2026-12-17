package integration

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/widgets"
	"miya/locales"
)

func TestActivityStreamSnapshots(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prevLocale := locales.Current()
	locales.SetCurrent("zh-Hans")
	t.Cleanup(func() { locales.SetCurrent(prevLocale) })

	save := func(name string, tt *ui.Tester) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now().UnixMilli()
	liveMessages := []model.Message{
		{ID: 1, Role: "user", TurnID: "live", Content: "排查自动化修改执行 agent/profile 后无法保存并执行的问题", SentAtMs: now - 95_000},
		{ID: 2, Role: "activity", Kind: "plan", TurnID: "live", Status: "inProgress", StartedAtMs: now - 90_000,
			Presentation: &model.MessagePresentation{
				Title: "Plan",
				Plan: []model.PresentedPlanStep{
					{Step: "定位保存表单与 Profile 绑定逻辑", Status: "completed"},
					{Step: "修复后台按需连接与 MCP 更新参数", Status: "completed"},
					{Step: "运行全量回归测试并检查双主题快照", Status: "inProgress"},
					{Step: "整理验证结果并回复", Status: "pending"},
				},
			}},
		{ID: 3, Role: "activity", Kind: "tool", TurnID: "live", Status: "completed", StartedAtMs: now - 24_000,
			Presentation: &model.MessagePresentation{Title: "Read internal/controller/automation_ops.go", Icon: "file-text", Action: "read", Paths: []string{"internal/controller/automation_ops.go"}}},
		{ID: 4, Role: "activity", Kind: "tool", TurnID: "live", Status: "completed",
			Presentation: &model.MessagePresentation{Title: "Read internal/controller/profiles_ops.go", Icon: "file-text", Action: "read", Paths: []string{"internal/controller/profiles_ops.go"}}},
		{ID: 5, Role: "activity", Kind: "tool", TurnID: "live", Status: "completed",
			Presentation: &model.MessagePresentation{Title: "Searched ProfileID", Icon: "search", Action: "search"}},
		{ID: 6, Role: "activity", Kind: "tool", TurnID: "live", Status: "completed",
			Presentation: &model.MessagePresentation{
				Title: "已编辑 automation_ops.go", Icon: "file", Format: "files", Action: "edit",
				Paths:   []string{"internal/controller/automation_ops.go"},
				Changes: []model.PresentedFileChange{{Path: "internal/controller/automation_ops.go", Diff: "-old\n+new1\n+new2\n"}},
			}},
		{ID: 7, Role: "activity", Kind: "reasoning", TurnID: "live", Status: "inProgress", StartedAtMs: now - 8_000,
			Presentation: &model.MessagePresentation{Icon: "bulb", Format: "markdown", Content: "检查回归测试中的 Profile 切换用例是否覆盖断开恢复路径"}},
		{ID: 8, Role: "activity", Kind: "tool", TurnID: "live", Status: "inProgress", StartedAtMs: now - 24_000,
			Presentation: &model.MessagePresentation{Title: "正在运行 go test ./internal/controller/...", Icon: "terminal-2", Action: "execute"}},
	}

	doneMessages := []model.Message{
		{ID: 101, Role: "user", TurnID: "done", Content: "修复自动化保存并跑完回归测试", SentAtMs: now - 240_000},
		{ID: 102, Role: "activity", Kind: "plan", TurnID: "done", Status: "completed",
			Presentation: &model.MessagePresentation{
				Title: "Plan",
				Plan: []model.PresentedPlanStep{
					{Step: "定位保存表单与 Profile 绑定逻辑", Status: "completed"},
					{Step: "修复后台按需连接与 MCP 更新参数", Status: "completed"},
					{Step: "运行全量回归测试并检查双主题快照", Status: "completed"},
				},
			}},
		{ID: 103, Role: "activity", Kind: "tool", TurnID: "done", Status: "completed",
			Presentation: &model.MessagePresentation{Title: "Read automation_ops.go", Icon: "file-text", Action: "read", Paths: []string{"automation_ops.go"}}},
		{ID: 104, Role: "activity", Kind: "tool", TurnID: "done", Status: "failed",
			Presentation: &model.MessagePresentation{Title: "Ran go test ./internal/controller/...", Icon: "terminal-2", Action: "execute", Content: "FAIL TestProfileBind"}},
		{ID: 105, Role: "assistant", TurnID: "done", Status: "completed", Content: "已完成表单保留与按需连接修复，正在重跑全量测试。"},
		{ID: 106, Role: "activity", Kind: "tool", TurnID: "done", Status: "completed",
			Presentation: &model.MessagePresentation{
				Title: "Edit automation_ops.go", Icon: "file", Format: "files", Action: "edit",
				Paths:   []string{"internal/controller/automation_ops.go"},
				Changes: []model.PresentedFileChange{{Path: "internal/controller/automation_ops.go", Diff: "-old\n+new1\n+new2\n+new3\n"}},
			}},
		{ID: 107, Role: "activity", Kind: "tool", TurnID: "done", Status: "completed",
			Presentation: &model.MessagePresentation{
				Title: "Edit profiles_ops.go", Icon: "file", Format: "files", Action: "edit",
				Paths:   []string{"internal/controller/profiles_ops.go"},
				Changes: []model.PresentedFileChange{{Path: "internal/controller/profiles_ops.go", Diff: "+fixed\n"}},
			}},
		{ID: 108, Role: "assistant", TurnID: "done", Status: "completed", StartedAtMs: now - 180_000, CompletedAtMs: now - 10_000,
			Content: "已全部修复并通过回归测试，详情见下方变更文件列表。"},
	}

	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })

	liveThread := model.Thread{
		ID: 1, Agent: catalog.Antigravity, ServerID: "s-live", Title: "长工具调用实时流",
		Busy: true, TurnID: "live", HistoryLoaded: true, Loaded: true,
		StartedAtMs: now - 95_000, LastOutputAtMs: now, TurnOutputTokens: new(4120),
		Messages: liveMessages,
	}
	// No tool is running between these two snapshots, then a reasoning
	// summary arrives. Both previews share the one-line activity header.
	between := liveThread
	between.Messages = liveMessages[:6]
	thinking := liveThread
	thinking.Messages = liveMessages[:7]
	doneThread := model.Thread{
		ID: 2, Agent: catalog.Antigravity, ServerID: "s-done", Title: "多阶段回合完成态",
		Busy: false, HistoryLoaded: true, Loaded: true,
		StartedAtMs: now - 180_000, CompletedAtMs: now - 10_000,
		Messages: doneMessages,
	}

	for _, theme := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		app, tt := testApp(t)
		tt.SetScale(2)
		tt.SetLocale("zh-Hans")
		app.Sidebar = false
		if theme.dark {
			app.Appearance = "dark"
		} else {
			app.Appearance = "light"
		}
		app.Refresh()
		c := app.C.(*controller.Controller)
		c.SetReady(true)
		c.SetThreads([]model.Thread{liveThread, doneThread})

		c.SetActive(1)
		tt.Frame()
		tt.Advance(time.Second)
		save("desktop-stream-live-"+theme.name+".png", tt)

		c.Update(1, func(th *model.Thread) { th.Messages = between.Messages })
		tt.Advance(time.Second)
		save("desktop-stream-between-"+theme.name+".png", tt)
		c.Update(1, func(th *model.Thread) { th.Messages = thinking.Messages })
		tt.Advance(time.Second)
		save("desktop-stream-thinking-"+theme.name+".png", tt)

		c.SetActive(2)
		tt.Frame()
		tt.Advance(time.Second)
		save("desktop-stream-done-"+theme.name+".png", tt)

		if err := tt.Click("已编辑 2 个文件"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(time.Second)
		save("desktop-stream-expanded-"+theme.name+".png", tt)
	}

	// Mobile Light + Dark snapshots for live stream.
	for _, theme := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		m := testMobileApp()
		m.OpenThread(liveThread)
		mtt := ui.NewTester(m.ViewRoot, 390, 844)
		mtt.SetScale(2)
		mtt.SetLocale("zh-Hans")
		setSafeInsets(mtt, safeInsets{Top: 59, Bottom: 34})
		mtt.SetDark(theme.dark)
		mtt.Frame()
		mtt.Advance(time.Second)
		save("mobile-stream-live-"+theme.name+".png", mtt)
		m.ShowThread(between)
		mtt.Advance(time.Second)
		save("mobile-stream-between-"+theme.name+".png", mtt)
		m.ShowThread(thinking)
		mtt.Advance(time.Second)
		save("mobile-stream-thinking-"+theme.name+".png", mtt)
		m.OpenThread(doneThread)
		mtt.Advance(time.Second)
		save("mobile-stream-done-"+theme.name+".png", mtt)
		mtt.Close()
	}
}
