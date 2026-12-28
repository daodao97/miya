package integration

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	projectmodel "miya/internal/project/model"
	desktopui "miya/internal/ui"
	"miya/internal/widgets"
)

func TestCodexFileCitationCardAndInlineRendering(t *testing.T) {
	syncPanel(t)
	openedCh := make(chan string, 4)
	revealedCh := make(chan string, 4)
	prevOpen, prevReveal := desktopui.OpenPathHook, desktopui.RevealPathHook
	desktopui.OpenPathHook = func(p string) error {
		openedCh <- p
		return nil
	}
	desktopui.RevealPathHook = func(p string) {
		revealedCh <- p
	}
	t.Cleanup(func() {
		desktopui.OpenPathHook = prevOpen
		desktopui.RevealPathHook = prevReveal
	})

	app, tt := testApp(t)
	app.Md.OnLink = app.OpenMessageLink
	c := app.C.(*controller.Controller)
	xlsxPath := filepath.Join(c.Cwd, "outputs/gpt-2026-1228/2026年ChatGPT代充毛利复核.xlsx")
	writeFile(t, xlsxPath, "PK\x03\x04dummy-xlsx")
	writeFile(t, filepath.Join(c.Cwd, "docs/summary.md"), "# 汇总\n\n利润核对完成。\n")
	outsidePath := filepath.Join(t.TempDir(), "external-notes.txt")
	writeFile(t, outsidePath, "external file")

	reply := "修正版 Excel 已包含逐月利润、各套餐利润、采购节省及可调整的单价试算。\n\n" +
		"明细口径见 :codex-file-citation{path=\"docs/summary.md\" line_range=\"L12-L20\" purpose=\"source\"}，外部清单见 :codex-file-citation{path=\"" + outsidePath + "\" purpose=\"source\"}。\n\n" +
		":codex-file-citation{path=\"" + xlsxPath + "\" artifact_kind=\"workbook\" purpose=\"output\"}"

	c.SetThreads([]model.Thread{{
		ID: 1, Agent: appmodel.AgentCodex, Project: c.Cwd,
		Title: "ChatGPT 代充毛利复核", HistoryLoaded: true, Loaded: true,
		Messages: []model.Message{{ID: 1, Role: "assistant", Content: reply, Status: "completed"}},
	}})
	c.SetActive(1)
	tt.Frame()
	tt.Advance(time.Second)

	if tt.HasText("codex-file-citation") {
		t.Fatalf("raw codex-file-citation directive leaked into rendered UI: %q", tt.Texts())
	}
	cardRect, ok := tt.Find("2026年ChatGPT代充毛利复核.xlsx")
	if !ok {
		t.Fatalf("missing standalone file citation card title: %q", tt.Texts())
	}
	if !tt.HasText("XLSX · outputs/gpt-2026-1228") {
		t.Fatalf("missing compact file card metadata: %q", tt.Texts())
	}

	// Clicking a binary deliverable card opens it via the OS default app, not the text editor panel.
	tt.ClickAt(cardRect.Center())
	select {
	case got := <-openedCh:
		if got != xlsxPath {
			t.Fatalf("opened external path %q, want %q", got, xlsxPath)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OpenPathHook on .xlsx citation card")
	}
	if p := app.Panel(); p.Visible {
		t.Fatal("binary .xlsx citation should not open the text editor panel")
	}

	// Right-click menu supports Open, Show in folder, and Copy path.
	tt.RightClickAt(cardRect.Center())
	for _, item := range []string{"Open", "Show in folder", "Copy path"} {
		if !slices.Contains(tt.Menu(), item) {
			t.Fatalf("missing context menu item %q in %v", item, tt.Menu())
		}
	}
	if err := tt.ChooseMenuItem("Copy path"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != xlsxPath {
		t.Fatalf("Copy path clipboard = %q, want %q", got, xlsxPath)
	}
	tt.RightClickAt(cardRect.Center())
	if err := tt.ChooseMenuItem("Show in folder"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-revealedCh:
		if got != xlsxPath {
			t.Fatalf("revealed path %q, want %q", got, xlsxPath)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for RevealPathHook")
	}

	// Inline citation to a workspace Markdown file opens in the right-side Files panel.
	inlineRect, ok := tt.Find("summary.md (L12-L20)")
	if !ok {
		t.Fatalf("missing inline citation link: %q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: inlineRect.X + 12, Y: inlineRect.Center().Y})
	p := app.Panel()
	if !p.Visible || p.Project.Selected != "docs/summary.md" {
		t.Fatalf("workspace markdown citation did not open in files panel: visible=%v selected=%q", p.Visible, p.Project.Selected)
	}

	// Inline citation to a file outside the workspace opens via OS default app.
	extRect, ok := tt.Find("external-notes.txt")
	if !ok {
		t.Fatalf("missing outside-workspace inline citation: %q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: extRect.X + 12, Y: extRect.Center().Y})
	select {
	case got := <-openedCh:
		if got != outsidePath {
			t.Fatalf("opened outside path %q, want %q", got, outsidePath)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OpenPathHook on outside-workspace citation")
	}
}

func TestMobileCodexFileCitationCardOpensDesktopPreview(t *testing.T) {
	m := testMobileApp()
	m.Connected = false
	th := m.State.Projects[1].Threads[0]
	th.HistoryLoaded = true
	th.Messages = []model.Message{{
		ID:      1,
		Role:    "assistant",
		Status:  "completed",
		Content: "修正版 Excel 已生成。\n\n:codex-file-citation{path=\"/b/outputs/gpt-2026-1228/2026年ChatGPT代充毛利复核.xlsx\" artifact_kind=\"workbook\" purpose=\"output\"}",
	}}
	m.State.Projects[1].Threads[0] = th
	m.OpenThread(th)

	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	tt.Advance(time.Second)

	if tt.HasText("codex-file-citation") {
		t.Fatalf("raw directive leaked on mobile: %q", tt.Texts())
	}
	card, ok := tt.Find("2026年ChatGPT代充毛利复核.xlsx")
	if !ok {
		t.Fatalf("missing mobile file citation card: %q", tt.Texts())
	}
	tt.ClickAt(card.Center())
	if m.SendErr != "Not connected to desktop" {
		t.Fatalf("mobile citation card tap did not route to desktop preview: %q", m.SendErr)
	}
}

func TestCodexFileCitationStreamingHidesIncompleteDirective(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.SetThreads([]model.Thread{{
		ID: 1, Agent: appmodel.AgentCodex, Busy: true, HistoryLoaded: true, Loaded: true,
		Messages: []model.Message{{
			ID:      1,
			Role:    "assistant",
			Content: "正在输出文件。\n\n:codex-file-citation{path=\"/tmp/report.xlsx\"",
		}},
	}})
	c.SetActive(1)
	tt.Frame()
	tt.Advance(time.Second)
	if tt.HasText("codex-file-citation") {
		t.Fatalf("incomplete streaming directive should not flash raw markup: %q", tt.Texts())
	}
}

const citationSnapshotReply = `### 四、2026 年全业务利润

补入此前遗漏的 Pro 500，以及正价订阅、升级、换卡等业务后：

- 总毛利约 5,310.61 万元
- 收单手续费约 451.60 万元
- 扣除收单费后约 4,859.01 万元

计算口径详见 :codex-file-citation{path="scripts/profit_reconcile.py" line_range="L48-L82" purpose="source"}。修正版 Excel 已包含逐月利润、各套餐利润、采购节省及可调整的单价试算。

:codex-file-citation{path="/Users/daodao/work/bihu/bihu_focusbi/outputs/gpt-2026-1228/2026年ChatGPT代充毛利复核.xlsx" artifact_kind="workbook" purpose="output"}
:codex-file-citation{path="/Users/daodao/work/bihu/bihu_focusbi/outputs/gpt-2026-1228/2026年毛利复核摘要.pdf" artifact_kind="document" purpose="output"}`

// MIYA_SNAPSHOT=/tmp/miya-snap go test ./tests/integration -run TestFileCitationSnapshots
func TestFileCitationSnapshots(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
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
		ID: 1, Agent: appmodel.AgentCodex, ServerID: "citation-snap-1",
		Title: "统计一下 chatgpt 代充业务 2026 年利润", HistoryLoaded: true, Loaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "补入 Pro 500 和正价订阅后重新复核 2026 年全业务毛利，并导出修正版 Excel。", SentAtMs: time.Date(2026, 12, 28, 19, 10, 0, 0, time.Local).UnixMilli()},
			{ID: 2, Role: "assistant", Content: citationSnapshotReply, Status: "completed", StartedAtMs: 1000, CompletedAtMs: 1238000},
		},
	}

	app, tt := testApp(t)
	tt.SetScale(2)
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	c := app.C.(*controller.Controller)
	c.SetReady(true)
	c.SetStatus("")
	c.SetProjects([]projectmodel.Project{{Name: "bihu_focusbi", Path: c.Cwd}})
	app.ProjectName = "bihu_focusbi"
	c.SetThreads([]model.Thread{thread})
	c.SetActive(1)

	app.Appearance = "light"
	app.Refresh()
	tt.Frame()
	tt.Advance(time.Second)
	save("citations-desktop-light.png", tt)

	app.Appearance = "dark"
	app.Refresh()
	tt.Frame()
	tt.Advance(time.Second)
	save("citations-desktop-dark.png", tt)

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
		save("citations-mobile-"+theme.name+".png", mtt)
		mtt.Close()
	}
}
