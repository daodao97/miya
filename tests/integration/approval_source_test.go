package integration

import (
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/interaction"
	projectmodel "miya/internal/project/model"
	"miya/internal/widgets"
	"miya/locales"
)

func TestCrossConversationRequestShowsSourceAndJumpsAcrossProjects(t *testing.T) {
	app, tt := testApp(t)
	tt.SetScale(2)
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	c := app.C.(*controller.Controller)
	projA := c.Cwd
	projB := t.TempDir()
	c.SetProjects([]projectmodel.Project{
		{Path: projA, Name: "Project Alpha"},
		{Path: projB, Name: "Project Beta"},
	})
	threadA := model.Thread{
		ID: 1, Agent: appmodel.AgentCodex, ServerID: "s-a", Title: "Current conversation A",
		HistoryLoaded: true, Loaded: true,
		Messages: []model.Message{{ID: 1, Role: "user", Content: "Working in A"}},
	}
	threadB := model.Thread{
		ID: 2, Agent: appmodel.AgentCodex, ServerID: "s-b", Title: "web_search DeepSeek support",
		Project: projB, HistoryLoaded: true, Loaded: true,
		Messages: []model.Message{{ID: 1, Role: "user", Content: "Add DeepSeek web_search"}},
	}
	c.SetThreads([]model.Thread{threadA})
	c.ProjectCache = map[string][]model.Thread{
		projA: {threadA},
		projB: {threadB},
	}
	c.SetActive(threadA.ID)

	qid, _ := json.Marshal("codex-q-1")
	c.SetApprovals([]interaction.Request{{
		ID:       qid,
		Agent:    appmodel.AgentCodex,
		Method:   "item/tool/requestUserInput",
		ThreadID: threadB.ServerID,
		Questions: []interaction.Question{{
			ID:       "confirm",
			Question: "Authorize 1 live search verification?",
			Options: []interaction.Option{
				{Label: "Authorize once"},
				{Label: "Local tests only"},
			},
		}},
	}})
	tt.Frame()

	// Cross-conversation question shows the source banner with project + title and jump CTA.
	if !tt.HasText("From another conversation") {
		t.Fatalf("missing cross-conversation banner: %q", tt.Texts())
	}
	if !tt.HasText("Project Beta · web_search DeepSeek support") {
		t.Fatalf("missing cross-project source label: %q", tt.Texts())
	}
	if !tt.HasText("Open conversation") {
		t.Fatalf("missing jump button: %q", tt.Texts())
	}

	// Selecting an option before jumping must be preserved after switching to the source thread.
	if err := tt.Click("Authorize once"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Open conversation"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if c.Cwd != projB || c.Active() != threadB.ID {
		t.Fatalf("did not jump to source conversation: cwd=%q active=%d (want %q, %d)", c.Cwd, c.Active(), projB, threadB.ID)
	}
	if tt.HasText("From another conversation") {
		t.Fatalf("banner still shown inside the source conversation: %q", tt.Texts())
	}
	// Previously selected answer is preserved, so Submit answer succeeds immediately.
	if err := tt.Click("Submit answer"); err != nil {
		t.Fatal(err)
	}
	if len(c.Approvals()) != 0 {
		t.Fatalf("expected preserved answer to submit cleanly, remaining approvals: %+v", c.Approvals())
	}
}

func TestCrossConversationElicitationShowsSourceAndJumps(t *testing.T) {
	app, tt := testApp(t)
	tt.SetScale(2)
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	c := app.C.(*controller.Controller)
	proj := c.Cwd
	c.SetProjects([]projectmodel.Project{{Path: proj, Name: "Miya"}})
	threadA := model.Thread{ID: 1, Agent: appmodel.AgentClaude, ServerID: "s-1", Title: "Thread A", HistoryLoaded: true, Loaded: true}
	threadB := model.Thread{ID: 2, Agent: appmodel.AgentClaude, ServerID: "s-2", Title: "Thread B", HistoryLoaded: true, Loaded: true}
	c.SetThreads([]model.Thread{threadA, threadB})
	c.SetActive(threadA.ID)

	req := appAccessRequest()
	req.ThreadID = threadB.ServerID
	c.SetApprovals([]interaction.Request{req})
	tt.Frame()

	if !tt.HasText("From another conversation") || !tt.HasText("Miya · Thread B") || !tt.HasText("Open conversation") {
		t.Fatalf("MCP elicitation missing source banner: %q", tt.Texts())
	}
	if err := tt.Click("Open conversation"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if c.Active() != threadB.ID || tt.HasText("From another conversation") {
		t.Fatalf("jump from MCP elicitation failed: active=%d texts=%q", c.Active(), tt.Texts())
	}
}

func TestCrossConversationApprovalSnapshots(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prevLocale := locales.Current()
	locales.SetCurrent("zh-Hans")
	t.Cleanup(func() { locales.SetCurrent(prevLocale) })

	app, tt := testApp(t)
	tt.SetScale(2)
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	c := app.C.(*controller.Controller)
	projA := c.Cwd
	projB := t.TempDir()
	c.SetProjects([]projectmodel.Project{
		{Path: projA, Name: "miya"},
		{Path: projB, Name: "search-gateway"},
	})
	threadA := model.Thread{
		ID: 1, Agent: appmodel.AgentCodex, ServerID: "s-a", Title: "排查桌面端通知交互",
		Busy: true, StartedAtMs: time.Now().Add(-3*time.Minute - 19*time.Second).UnixMilli(),
		LastOutputAtMs: time.Now().UnixMilli(), HistoryLoaded: true, Loaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "检查全局弹窗为什么看不出来源会话"},
			{ID: 2, Role: "assistant", Content: "正在梳理桌面端请求卡片和跨项目会话匹配逻辑。", Status: "completed"},
		},
	}
	threadB := model.Thread{
		ID: 2, Agent: appmodel.AgentCodex, ServerID: "s-b", Title: "web_search 支持下 DeepSeek https://api-docs.deepseek.com",
		Project: projB, HistoryLoaded: true, Loaded: true,
	}
	c.SetThreads([]model.Thread{threadA})
	c.ProjectCache = map[string][]model.Thread{
		projA: {threadA},
		projB: {threadB},
	}
	c.SetActive(threadA.ID)
	app.Panel().Visible = false

	qid, _ := json.Marshal("snap-q-1")
	c.SetApprovals([]interaction.Request{{
		ID:       qid,
		Agent:    appmodel.AgentCodex,
		Method:   "item/tool/requestUserInput",
		ThreadID: threadB.ServerID,
		Questions: []interaction.Question{{
			ID:       "auth",
			Question: "是否授权用你提供的密钥做 1 次真实搜索验证？DeepSeek 官方标价为每次有结果的搜索 ¥0.005，未授权时我会完成本地协议和路由测试。",
			Options: []interaction.Option{
				{Label: "授权 1 次，最多 ¥0.005"},
				{Label: "只做本地测试"},
			},
		}},
	}})

	save := func(name string) {
		t.Helper()
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	app.Appearance = "light"
	app.Refresh()
	save("cross-conversation-question-light.png")

	app.Appearance = "dark"
	app.Refresh()
	save("cross-conversation-question-dark.png")

	// Also snapshot a cross-conversation command approval card in both themes.
	aid, _ := json.Marshal("snap-a-1")
	c.SetApprovals([]interaction.Request{{
		ID:       aid,
		Agent:    appmodel.AgentCodex,
		Method:   "item/commandExecution/requestApproval",
		ThreadID: threadB.ServerID,
		Command:  "go test ./pkg/websearch/...",
		Reason:   "验证 DeepSeek 搜索路由与本地协议单测",
	}})

	app.Appearance = "light"
	app.Refresh()
	save("cross-conversation-approval-light.png")

	app.Appearance = "dark"
	app.Refresh()
	save("cross-conversation-approval-dark.png")
}
