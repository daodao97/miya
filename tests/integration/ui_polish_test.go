package integration

import (
	"encoding/json"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	codex "miya/internal/agent/codex/native"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	projectmodel "miya/internal/project/model"
	"miya/internal/widgets"
)

func TestDesktopHomeProjectQuickSwitcherPopover(t *testing.T) {
	app, tt := testApp(t)
	app.Sidebar = false
	app.Refresh()
	c := app.C.(*controller.Controller)
	other := t.TempDir()
	c.SetProjects([]projectmodel.Project{
		{Name: "demo", Path: c.Cwd},
		{Name: "second", Path: other},
	})
	tt.Frame()
	if err := tt.Click("demo"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("second") || !tt.HasText("Add project…") {
		t.Fatalf("quick project switcher did not open: %q", tt.Texts())
	}
	if err := tt.Click("second"); err != nil {
		t.Fatal(err)
	}
	if app.Workspace != other || app.ProjectName != "second" {
		t.Fatalf("did not switch project: workspace=%q name=%q", app.Workspace, app.ProjectName)
	}
}

func TestDesktopToastShowsAndDismissesNotice(t *testing.T) {
	app, tt := testApp(t)
	app.Notice = "Copied session link"
	app.Refresh()
	tt.Frame()
	if !tt.HasText("Copied session link") {
		t.Fatalf("toast missing notice: %q", tt.Texts())
	}
	if notice, ok := tt.AccessByRole(ui.RoleStatus, "Copied session link"); !ok || notice.Bounds.Y+notice.Bounds.H > 44 {
		t.Fatalf("notice should stay inside the title bar: %+v", notice.Bounds)
	}
	if err := tt.Click("Dismiss"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Notice != "" || tt.HasText("Copied session link") {
		t.Fatalf("toast did not dismiss: notice=%q", app.Notice)
	}
}

func TestMobileHomeSurfacesAttentionConversations(t *testing.T) {
	m := mobileHomeFixture()
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	for _, want := range []string{"Let’s build", "更新部署配置", "实现手机端对话列表", "补充接口测试"} {
		if !tt.HasText(want) {
			t.Fatalf("mobile home missing %q in %q", want, tt.Texts())
		}
	}
	if err := tt.Click("更新部署配置"); err != nil {
		t.Fatal(err)
	}
	if m.Open != 2 || m.Router().Path() != "/thread" {
		t.Fatalf("tapping home activity did not open conversation: open=%d path=%q", m.Open, m.Router().Path())
	}
}

func TestCopyCheckmarkResetsAutomatically(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.SetThreads([]model.Thread{{
		ID: 1, ServerID: "t1", Title: "Copy test", Loaded: true, HistoryLoaded: true, Resumed: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "Hi"},
			{ID: 2, Role: "assistant", Content: "Hello there", Status: "completed"},
		},
	}})
	c.SetActive(1)
	tt.Frame()
	if err := tt.Click("Copy response"); err != nil {
		t.Fatal(err)
	}
	if !app.Copied[2] {
		t.Fatal("copy click did not mark group copied")
	}
	tt.Advance(1700 * time.Millisecond)
	tt.Frame()
	if app.Copied[2] {
		t.Fatal("copy checkmark did not reset after feedback TTL")
	}
}

func TestComposerTypingDoesNotFlickerTurnFooterIcons(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	now := time.Now().UnixMilli()
	c.SetThreads([]model.Thread{{
		ID: 1, ServerID: "t1", Title: "Flicker test", Loaded: true, HistoryLoaded: true, Resumed: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "Hi"},
			{ID: 2, Role: "assistant", Content: "Hello there", Status: "completed", StartedAtMs: now - 14000, CompletedAtMs: now},
		},
	}})
	c.SetActive(1)
	tt.Frame()
	tt.Advance(time.Second)

	snapshotRect := func(label string) []color.RGBA {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%q missing: %v", label, tt.Texts())
		}
		img := tt.Image()
		x0, y0 := int(r.X), int(r.Y)
		x1, y1 := int(r.X+r.W), int(r.Y+r.H)
		pixels := make([]color.RGBA, 0, (x1-x0)*(y1-y0))
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				pixels = append(pixels, img.RGBAAt(x, y))
			}
		}
		return pixels
	}

	copySettled := snapshotRect("Copy response")
	handoffSettled := snapshotRect("Hand off to a new conversation")

	for _, ch := range []string{"h", "e", "l", "l", "o"} {
		tt.Type(ch)
		for range 3 {
			tt.Frame()
			if got := snapshotRect("Copy response"); !slices.Equal(got, copySettled) {
				t.Fatalf("Copy response icon flickered after typing %q (draft=%q)", ch, c.State().Draft())
			}
			if got := snapshotRect("Hand off to a new conversation"); !slices.Equal(got, handoffSettled) {
				t.Fatalf("Hand off icon flickered after typing %q (draft=%q)", ch, c.State().Draft())
			}
		}
	}
	if got := c.State().Draft(); got != "hello" {
		t.Fatalf("draft = %q, want %q", got, "hello")
	}
}

func TestUIPolishSnapshots(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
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

	// 1. Desktop light home + right panel chooser.
	app, tt := testApp(t)
	tt.SetScale(2)
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	c := app.C.(*controller.Controller)
	c.SetReady(true)
	c.SetStatus("")
	c.SetProjects([]projectmodel.Project{{Name: "miya", Path: c.Cwd}, {Name: "web-app", Path: "/tmp/web-app"}})
	app.ProjectName = "miya"
	c.SetThreads([]model.Thread{
		{ID: 1, Agent: appmodel.AgentClaude, Title: "优化桌面端与移动端 UI 交互品味与细节打磨", Busy: true, StartedAtMs: time.Now().Add(-8 * time.Second).UnixMilli()},
		{ID: 2, Agent: appmodel.AgentCodex, Title: "编写项目 README 文档"},
	})
	c.SetPermissionPolicy("never")
	app.Panel().Visible = true
	app.Refresh()
	tt.Frame()
	tt.Advance(time.Second)
	save("desktop-light-home-panel.png", tt)
	app.Appearance = "dark"
	app.Refresh()
	tt.Advance(time.Second)
	save("desktop-dark-home-panel.png", tt)
	app.Appearance = "light"

	// 2. Desktop light conversation with expanded diff, tool output, approval card & active send button.
	c.SetThreads([]model.Thread{{
		ID: 1, Agent: appmodel.AgentClaude, ServerID: "s1", Title: "代码审阅与 Diff 渲染", Busy: false, HistoryLoaded: true, Loaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "请帮我优化 Diff 的视觉层次和暗黑模式对比度"},
			{ID: 2, Role: "tool", Kind: "diff", Content: "@@ -70,6 +70,8 @@\n func diffView(c *ui.Context, diff string) {\n-\tbg := widgets.CodeBg\n+\tbg := widgets.AddedBg\n+\tborder := widgets.CodeBorder\n }", Status: "completed"},
			{ID: 3, Role: "assistant", Content: "已完成配色与行级高亮改造：\n\n- 浅色模式采用柔和冷灰底与细边框\n- 新增行与删除行使用低饱和语义底色", Status: "completed", StartedAtMs: 1000, CompletedAtMs: 4200},
		},
	}})
	c.SetActive(1)
	c.SetApprovals([]codex.Approval{{
		ID:       json.RawMessage(`1`),
		Method:   "item/commandExecution/requestApproval",
		ThreadID: "s1",
		Command:  "go test ./internal/ui/...",
		Reason:   "Run desktop UI tests to verify layout changes",
	}})
	c.RememberDraft("继续帮我看看深色模式效果")
	app.Open[2] = true
	app.Panel().Visible = false
	app.Notice = "Copied response"
	app.Refresh()
	tt.Frame()
	tt.Advance(time.Second)
	save("desktop-light-chat-diff.png", tt)
	app.Appearance = "dark"
	app.Refresh()
	tt.Advance(time.Second)
	save("desktop-dark-chat-diff.png", tt)

	// 3. Desktop dark mode (settled) with running status, diff, and stop button.
	app.Appearance = "dark"
	c.SetApprovals(nil)
	c.RememberDraft("")
	app.Notice = ""
	c.SetThreads([]model.Thread{{
		ID: 1, Agent: appmodel.AgentClaude, ServerID: "s1", Title: "深色模式视觉对比", Busy: true, HistoryLoaded: true, Loaded: true,
		StartedAtMs: time.Now().Add(-14 * time.Second).UnixMilli(), LastOutputAtMs: time.Now().UnixMilli(),
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "看看暗色模式下的代码、Diff 和运行状态"},
			{ID: 2, Role: "tool", Kind: "diff", Content: "@@ -70,6 +70,8 @@\n func diffView(c *ui.Context, diff string) {\n-\tbg := widgets.CodeBg\n+\tbg := widgets.AddedBg\n+\tborder := widgets.CodeBorder\n }", Status: "completed"},
			{ID: 3, Role: "assistant", Content: "暗色模式已对齐表面层级：\n\n```go\nfunc ApplyDesktopPalette(dark bool) *ui.Theme\n```", Status: "completed"},
		},
	}})
	c.SetActive(1)
	app.Open[2] = true
	app.Refresh()
	tt.Frame()
	tt.Advance(time.Second)
	save("desktop-dark-chat.png", tt)

	// 4. Mobile light & dark home with waiting/running/unread cards.
	m := mobileHomeFixture()
	mtt := ui.NewTester(m.ViewRoot, 390, 844)
	mtt.SetScale(2)
	setSafeInsets(mtt, safeInsets{Top: 59, Bottom: 34})
	mtt.SetDark(false)
	mtt.Frame()
	mtt.Advance(time.Second)
	save("mobile-polish-home-light.png", mtt)

	mtt.SetDark(true)
	mtt.Frame()
	mtt.Advance(time.Second)
	save("mobile-polish-home-dark.png", mtt)
}
