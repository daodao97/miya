package integration

import (
	"os"
	"path/filepath"
	"runtime"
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
	"miya/locales"
)

func chooseChatMenu(t *testing.T, tt *ui.Tester, path ...string) {
	t.Helper()
	if err := tt.ChooseMenuItem(path...); err != nil {
		t.Fatalf("%v, menu = %q", err, tt.Menu())
	}
	tt.Advance(time.Second)
}

func TestChatContextMenuHomeAndPanels(t *testing.T) {
	app, tt := testApp(t)
	defer tt.Close()
	// Empty canvas, away from the suggestions and composer.
	background := ui.Point{X: 400, Y: 175}
	tt.RightClickAt(background)
	if menu := tt.Menu(); slices.Contains(menu, "Find in conversation") || slices.Contains(menu, "Copy session link") {
		t.Fatalf("draft offered existing conversation actions: %q", menu)
	}
	chooseChatMenu(t, tt, "Hide sidebar")
	if app.Sidebar {
		t.Fatal("sidebar stayed open")
	}
	for _, label := range []string{"Show sidebar", "Show right panel", "Hide right panel"} {
		tt.RightClickAt(background)
		chooseChatMenu(t, tt, label)
	}
	if !app.Sidebar || app.Panel().Visible {
		t.Fatal("panels did not return to their original state")
	}

	if err := tt.RightClick("Message Codex"); err != nil {
		t.Fatal(err)
	}
	if menu := tt.Menu(); !slices.Contains(menu, "Paste") || slices.Contains(menu, "Split right") {
		t.Fatalf("composer lost its editing menu: %q", menu)
	}
	tt.CloseMenu()
	// Selecting a project on the home page can leave a previously initialized
	// single pane pointing at the old workspace.
	next := t.TempDir()
	c := app.C.(*controller.Controller)
	c.SetProjects(append(c.Projects(), projectmodel.Project{Name: "Other project", Path: next, Pinned: true}))
	tt.Advance(time.Second)
	if err := tt.Click("Other project"); err != nil {
		t.Fatal(err)
	}
	if c.Cwd != next {
		t.Fatal("project selection did not switch the workspace")
	}
	tt.RightClickAt(background)
	chooseChatMenu(t, tt, "Split right")
	if _, ok := tt.Find("Resize columns"); !ok || c.Cwd != next {
		t.Fatalf("expected side-by-side panes in %q, got workspace %q", next, c.Cwd)
	}
	tt.RightClickAt(background)
	chooseChatMenu(t, tt, "Close pane")
	if !tt.HasText("Let’s build") {
		t.Fatal("closing the empty pane did not return to the home page")
	}
}

func TestChatContextMenuGridKeepsDraft(t *testing.T) {
	for _, tc := range []struct {
		name, draft string
		files       []string
		wantActive  int
	}{
		{name: "text", draft: "Keep this draft"},
		{name: "attachment", files: []string{"notes.md"}},
		{name: "empty", wantActive: 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			c := app.C.(*controller.Controller)
			c.SetThreads([]model.Thread{{ID: 7, Title: "Earlier task", HistoryLoaded: true}})
			c.RememberDraft(tc.draft)
			c.SetAttachments(tc.files)
			app.Sidebar = false // Only a pane can display the earlier task's title.
			app.Refresh()
			tt.Advance(time.Second)
			tt.RightClickAt(ui.Point{X: 400, Y: 175})
			chooseChatMenu(t, tt, "Split workspace", "2×2 grid")
			if _, ok := tt.Find("Resize rows"); !ok || !tt.HasText("Earlier task") {
				t.Fatal("grid did not include the recent conversation")
			}
			if c.Active() != tc.wantActive || c.Draft() != tc.draft || !slices.Equal(c.Attachments(), tc.files) {
				t.Fatalf("grid selected thread %d with draft %q and attachments %v", c.Active(), c.Draft(), c.Attachments())
			}
		})
	}
}

func TestChatContextMenuConversation(t *testing.T) {
	app, tt := testApp(t)
	defer tt.Close()
	c := app.C.(*controller.Controller)
	const reply = "The build passed."
	c.SetThreads([]model.Thread{{ID: 1, Agent: appmodel.AgentCodex, Title: "Review", HistoryLoaded: true,
		Messages: []model.Message{{ID: 1, Role: "assistant", Content: reply, Status: "completed"}},
	}})
	c.SetActive(1)
	tt.Frame()
	background := ui.Point{X: 390, Y: 310}
	tt.RightClickAt(background)
	if menu := tt.Menu(); !slices.Contains(menu, "Find in conversation") || slices.Contains(menu, "Copy session link") {
		t.Fatalf("conversation without a session URL: %q", menu)
	}
	tt.CloseMenu()
	c.Update(1, func(th *model.Thread) { th.ServerID = "session-1" })
	tt.Frame()
	tt.RightClickAt(background)
	chooseChatMenu(t, tt, "Copy session link")
	if got, want := tt.Clipboard(), c.ThreadRef(c.Current()).URL(); got == "" || got != want {
		t.Fatalf("copied %q, want %q", got, want)
	}
	if err := tt.RightClick(reply); err != nil {
		t.Fatal(err)
	}
	if menu := tt.Menu(); !slices.Contains(menu, "Copy") || slices.Contains(menu, "Split right") {
		t.Fatalf("text lost its editing menu: %q", menu)
	}
	tt.CloseMenu()
	tt.RightClickAt(background)
	chooseChatMenu(t, tt, "Switch conversations")
	if !app.Switcher.Open || !tt.Focused("Search all conversations") {
		t.Fatal("switcher did not focus its search field")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	tt.RightClickAt(background)
	chooseChatMenu(t, tt, "Find in conversation")
	if !app.Finding() {
		t.Fatal("find bar did not open")
	}
	tt.RightClickAt(background)
	chooseChatMenu(t, tt, "Split down")
	if _, ok := tt.Find("Resize rows"); !ok || !tt.HasText(reply) || c.Current().ID != 0 {
		t.Fatal("expected the original thread above a new conversation")
	}
	app.CloseActivePane()
	tt.Advance(time.Second)
	tt.RightClickAt(background)
	chooseChatMenu(t, tt, "New thread")
	if c.Current().ID != 0 || !tt.Focused("Message Codex") {
		t.Fatal("new thread did not focus an empty composer")
	}
	app.Section = "Settings"
	app.Refresh()
	tt.Advance(time.Second)
	tt.RightClickAt(background)
	if slices.Contains(tt.Menu(), "Split right") {
		t.Fatal("chat menu leaked into settings")
	}
}

func TestChatContextMenuInactivePane(t *testing.T) {
	app, tt := testApp(t)
	defer tt.Close()
	c := app.C.(*controller.Controller)
	c.SetThreads([]model.Thread{
		{ID: 1, Title: "First task", HistoryLoaded: true, Messages: []model.Message{{ID: 1, Role: "assistant", Content: "First reply"}}},
		{ID: 2, Title: "Second task", HistoryLoaded: true, Messages: []model.Message{{ID: 2, Role: "assistant", Content: "Second reply"}}},
	})
	app.Sidebar = false
	c.SetActive(1)
	app.SplitActivePane(desktopui.SplitHorizontal, 2)
	tt.Advance(time.Second)
	openFirst := func() {
		t.Helper()
		if err := tt.RightClick("First task"); err != nil {
			t.Fatal(err)
		}
	}
	openFirst()
	tt.CloseMenu()
	if c.Current().ID != 2 {
		t.Fatalf("dismissing the menu changed conversations to %d", c.Current().ID)
	}
	if runtime.GOOS == "darwin" {
		title, _ := tt.Find("First task")
		tt.Press(title.Center(), ui.Ctrl)
		tt.Release(title.Center())
		if !slices.Contains(tt.Menu(), "Zoom pane") || c.Current().ID != 2 {
			t.Fatal("Control-click should open the menu without switching conversations")
		}
		tt.CloseMenu()
	}
	openFirst()
	chooseChatMenu(t, tt, "Zoom pane")
	if c.Current().ID != 1 || !tt.HasText("First reply") || tt.HasText("Second reply") {
		t.Fatalf("zoom targeted the wrong conversation: %q", tt.Texts())
	}
	openFirst()
	chooseChatMenu(t, tt, "Restore split layout")
	if !tt.HasText("Second reply") {
		t.Fatal("restore lost the second conversation")
	}
	app.CyclePane(1)
	tt.Frame()
	openFirst()
	chooseChatMenu(t, tt, "Single pane")
	if c.Current().ID != 1 || !tt.HasText("First reply") || tt.HasText("Second reply") {
		t.Fatalf("single pane kept the wrong conversation: %q", tt.Texts())
	}

	app.SplitActivePane(desktopui.SplitHorizontal, 2)
	tt.Advance(time.Second)
	openFirst()
	chooseChatMenu(t, tt, "Split down")
	row, rows := tt.Find("Resize rows")
	column, columns := tt.Find("Resize columns")
	if !rows || !columns || row.Center().X >= column.X {
		t.Fatalf("expected the new row in the left pane: row=%v column=%v", row, column)
	}
}

func TestChatContextMenuSnapshot(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false); locales.SetCurrent("en") })
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			// Render the menu in-window so the snapshot includes its contents.
			tt.SetSystemMenus(false)
			tt.SetLocale("zh-Hans")
			app.Appearance = theme
			app.Refresh()
			tt.Advance(time.Second)
			tt.RightClickAt(ui.Point{X: 350, Y: 205})
			tt.Advance(time.Second)
			if !tt.HasText("向右分屏") {
				t.Fatalf("missing split action: %q", tt.Texts())
			}
			writePNG(t, filepath.Join(dir, "chat-context-home-"+theme+".png"), tt.Image())
			tt.Key(0, ui.KeyEscape)
			c := app.C.(*controller.Controller)
			c.SetThreads([]model.Thread{{ID: 1, Agent: appmodel.AgentCodex, ServerID: "review", Title: "检查工作区", HistoryLoaded: true,
				Messages: []model.Message{{ID: 1, Role: "user", Content: "检查一下工作区的改动。"}, {ID: 2, Role: "assistant", Content: "更新了对话页面的右键菜单。", Status: "completed"}},
			}})
			c.SetActive(1)
			tt.Advance(time.Second)
			tt.RightClickAt(ui.Point{X: 660, Y: 285})
			tt.Advance(time.Second)
			if !tt.HasText("复制会话链接") {
				t.Fatalf("missing session action: %q", tt.Texts())
			}
			writePNG(t, filepath.Join(dir, "chat-context-thread-"+theme+".png"), tt.Image())
			if err := tt.Click("向右分屏"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			tt.RightClickAt(ui.Point{X: 480, Y: 255})
			tt.Advance(time.Second)
			if !tt.HasText("放大当前窗格") {
				t.Fatalf("missing zoom action: %q", tt.Texts())
			}
			writePNG(t, filepath.Join(dir, "chat-context-pane-"+theme+".png"), tt.Image())
		})
	}
}
