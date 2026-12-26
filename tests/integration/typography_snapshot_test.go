package integration

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/prefs"
	projectmodel "miya/internal/project/model"
	"miya/internal/widgets"
)

func TestDesktopMessageFontSizeSettingUpdatesConversation(t *testing.T) {
	t.Cleanup(func() {
		widgets.SetDesktopMessageFontSize(prefs.DefaultMessageFontSize)
		widgets.ApplyDesktopPalette(false)
	})
	app, tt := testApp(t)
	app.Translate = nil
	c := app.C.(*controller.Controller)
	c.SetReady(true)
	c.SetStatus("")
	c.SetThreads([]model.Thread{{
		ID: 1, Agent: appmodel.AgentClaude, ServerID: "font-size-1",
		Title: "Font size test", HistoryLoaded: true, Loaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "Check message font size"},
			{ID: 2, Role: "assistant", Content: "Adjustable desktop reading size should start at 13px and resize immediately when changed in Settings.", Status: "completed"},
		},
	}})
	c.SetActive(1)
	tt.Frame()

	if app.Md.Theme == nil || app.Md.Theme.FontSize != 13 {
		t.Fatalf("default desktop Md.Theme.FontSize = %v, want 13", app.Md.Theme)
	}
	before, ok := tt.Find("Adjustable desktop reading size should start at 13px and resize immediately when changed in Settings.")
	if !ok {
		t.Fatalf("missing assistant reply at default font size: %q", tt.Texts())
	}

	// Open General settings and switch message font size to 15px.
	app.Section = "Settings"
	app.SettingsTab = 0
	app.Refresh()
	tt.Frame()
	if !tt.HasText("Message font size") {
		t.Fatalf("missing Message font size row in General settings: %q", tt.Texts())
	}
	if err := tt.Click("15px"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := prefs.LoadMessageFontSize(); got != 15 {
		t.Fatalf("persisted message font size = %v, want 15", got)
	}
	if app.Md.Theme.FontSize != 15 {
		t.Fatalf("updated Md.Theme.FontSize = %v, want 15", app.Md.Theme.FontSize)
	}

	// Return to the conversation and verify the rendered prose grew taller.
	app.Section = ""
	app.Refresh()
	tt.Frame()
	after, ok := tt.Find("Adjustable desktop reading size should start at 13px and resize immediately when changed in Settings.")
	if !ok {
		t.Fatalf("missing assistant reply after font size change: %q", tt.Texts())
	}
	if after.H <= before.H {
		t.Fatalf("expected assistant reply height to grow from 13px to 15px: before=%v after=%v", before, after)
	}

	// Changing the signal while the conversation is mounted updates it in place.
	widgets.SetDesktopMessageFontSize(13)
	tt.Frame()
	if app.Md.Theme.FontSize != 13 {
		t.Fatalf("restored Md.Theme.FontSize = %v, want 13", app.Md.Theme.FontSize)
	}
	restored, ok := tt.Find("Adjustable desktop reading size should start at 13px and resize immediately when changed in Settings.")
	if !ok {
		t.Fatalf("missing assistant reply after restoring 13px: %q", tt.Texts())
	}
	if restored.H != before.H {
		t.Fatalf("expected restored 13px reply height %v to match initial %v", restored.H, before.H)
	}
}

const typographySampleReply = `## 排版层级与阅读节奏

在宽屏上阅读长段中文与英文混排内容时，适当收紧版心宽度并放宽行高到 ` + "`1.6`" + ` 倍，可以让目光折回下一行时更轻松，不容易串行。正文字号提升到 ` + "`15px`" + ` 后，和上方的 ` + "`13px`" + ` 工具调用记录自然拉开层次。

### 行内代码与标题亲密性

等宽字体（如 ` + "`SF Mono`" + `）在相同字号下视觉偏大，将 ` + "`InlineCodeSize`" + ` 调到 ` + "`0.84em`" + ` 并补充轻微内边距，混排在正文里会协调很多。

#### 核查要点

- 标题上方留白大于下方，让归属关系一目了然
- 动态数字统一开启 ` + "`tnum`" + `，计时与 Diff 统计不会横向抖动
- 代码块采用柔和表面与 ` + "`1.5`" + ` 倍行高，便于快速扫读

` + "```go\nfunc DesktopMarkdownTheme() *markdown.Theme {\n\treturn &markdown.Theme{FontSize: 15, LineHeight: 1.6}\n}\n```"

// MIYA_SNAPSHOT=/tmp/miya-snap go test ./tests/integration -run TestTypographySnapshots
func TestTypographySnapshots(t *testing.T) {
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

	thread := model.Thread{
		ID: 1, Agent: appmodel.AgentClaude, ServerID: "typo-1",
		Title: "优化 Miya 字体排版与阅读体验", HistoryLoaded: true, Loaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "请根据排版笔记优化 Miya 的正文阅读节奏、标题层级、行内代码视觉大小和工具调用区分度。", SentAtMs: time.Date(2026, 12, 25, 22, 10, 0, 0, time.Local).UnixMilli()},
			{ID: 2, Role: "tool", Kind: "claudeTool", Content: "Read\n{\"file_path\":\"internal/widgets/typography.go\"}", Status: "completed", StartedAtMs: 1000, CompletedAtMs: 1400},
			{ID: 3, Role: "tool", Kind: "claudeTool", Content: "Edit\n{\"file_path\":\"internal/chat/view/conversation_view.go\"}", Status: "completed", StartedAtMs: 1400, CompletedAtMs: 2600},
			{ID: 4, Role: "assistant", Content: typographySampleReply, Status: "completed", StartedAtMs: 1000, CompletedAtMs: 4800},
		},
	}

	app, tt := testApp(t)
	tt.SetScale(2)
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	c := app.C.(*controller.Controller)
	c.SetReady(true)
	c.SetStatus("")
	c.SetProjects([]projectmodel.Project{{Name: "miya", Path: c.Cwd}})
	app.ProjectName = "miya"
	c.SetThreads([]model.Thread{thread})
	c.SetActive(1)

	app.Appearance = "light"
	app.Refresh()
	tt.Frame()
	tt.Advance(time.Second)
	save("typography-desktop-light.png", tt)

	app.Appearance = "dark"
	app.Refresh()
	tt.Frame()
	tt.Advance(time.Second)
	save("typography-desktop-dark.png", tt)

	// Mobile light + dark conversation typography.
	for _, theme := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		m := testMobileApp()
		m.OpenThread(thread)
		mtt := ui.NewTester(m.ViewRoot, 390, 844)
		mtt.SetScale(2)
		setSafeInsets(mtt, safeInsets{Top: 59, Bottom: 34})
		mtt.SetDark(theme.dark)
		mtt.Frame()
		mtt.Advance(time.Second)
		save("typography-mobile-"+theme.name+".png", mtt)
		mtt.Close()
	}
}
