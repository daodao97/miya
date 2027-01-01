package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/controller"
	desktopui "miya/internal/ui"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// syncPanel runs the panel's disk and git work in place, so a frame after a
// click shows its result.
func syncPanel(t *testing.T) {
	t.Helper()
	old := uiruntime.GoAsync
	uiruntime.GoAsync = func(f func()) { f() }
	t.Cleanup(func() { uiruntime.GoAsync = old })
}

// Wait for the panel to reach its edge before clicking a control inside it.
func clickPanelToggle(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Advance(widgets.SpringPane.Spring.SettleTime())
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// testRepo has a commit of a.txt, a staged line, an unstaged line and an
// untracked file.
func testRepo(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	runGit(t, dir, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(dir, "a.txt"), "one\n")
	runGit(t, dir, "add", "a.txt")
	runGit(t, dir, "commit", "-q", "-m", "initial")
	writeFile(t, filepath.Join(dir, "a.txt"), "one\ntwo\n")
	runGit(t, dir, "add", "a.txt")
	writeFile(t, filepath.Join(dir, "a.txt"), "one\ntwo\nthree\n")
	writeFile(t, filepath.Join(dir, "c.txt"), "new\n")
}

func TestBrowserURL(t *testing.T) {
	for in, want := range map[string]string{
		"3000":                 "http://localhost:3000",
		"localhost:5173/docs":  "http://localhost:5173/docs",
		"127.0.0.1:8080":       "http://127.0.0.1:8080",
		"example.com":          "https://example.com",
		"http://example.com/a": "http://example.com/a",
		"  https://go.dev  ":   "https://go.dev",
		"about:blank":          "about:blank",
		"":                     "",
	} {
		if got := desktopui.BrowserURL(in); got != want {
			t.Errorf("browserURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPanelOpensFilesEditsAndSaves(t *testing.T) {
	syncPanel(t)
	app, tt := testApp(t)
	cwd := app.C.(*controller.Controller).Cwd
	writeFile(t, filepath.Join(cwd, "README.md"), "# Demo\n")
	writeFile(t, filepath.Join(cwd, "src", "main.go"), "package main\n")
	clickPanelToggle(t, tt, "Show right panel")
	if !tt.HasText("Open a panel") || !tt.HasText("Open a terminal in this workspace") {
		t.Fatalf("chooser missing: %q", tt.Texts())
	}
	if err := tt.Click("Files"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("src") || !tt.HasText("README.md") {
		t.Fatalf("tree missing: %q", tt.Texts())
	}
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second) // the rows below the folder glide open
	if err := tt.Click("main.go"); err != nil {
		t.Fatalf("expanded folder has no main.go in %q: %v", tt.Texts(), err)
	}
	p := app.Panel()
	ed := p.Project.Editors["src/main.go"]
	if p.Project.Selected != "src/main.go" || ed == nil || ed.State == nil {
		t.Fatalf("file not opened: %q %+v", p.Project.Selected, ed)
	}
	ed.State.Buffer.Set("package main\n\n// edited\n")
	tt.Frame()
	if !p.Dirty(p.Surfaces[p.Active]) {
		t.Fatal("edited file not marked unsaved")
	}
	if err := tt.Click("Save (⌘S)"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(cwd, "src", "main.go"))
	if string(data) != "package main\n\n// edited\n" || ed.State.Buffer.Modified() {
		t.Fatalf("save wrote %q", data)
	}
	if err := tt.Click("Back to file list"); err != nil {
		t.Fatal(err)
	}
	if p.Project.Selected != "" || !tt.HasText("README.md") {
		t.Fatal("did not return to the tree")
	}
	clickPanelToggle(t, tt, "Hide right panel")
	if p.Visible || tt.HasText("README.md") {
		t.Fatal("panel still shown")
	}
}

func TestPanelFileSelection(t *testing.T) {
	for _, name := range []string{"notes.txt", "notes.md"} {
		t.Run(name, func(t *testing.T) {
			syncPanel(t)
			app, tt := testApp(t)
			cwd := app.C.(*controller.Controller).Cwd
			var body strings.Builder
			for i := 0; i < 150; i++ {
				fmt.Fprintf(&body, "Selection line %03d\n\n", i)
			}
			writeFile(t, filepath.Join(cwd, name), body.String())
			for _, label := range []string{"Show right panel", "Files", name} {
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Advance(time.Second)
			}

			tt.Key(ui.Cmd, ui.KeyA)
			tt.Key(ui.Cmd, ui.KeyC)
			if got := tt.Clipboard(); !strings.Contains(got, "Selection line 000") || !strings.Contains(got, "Selection line 149") {
				t.Errorf("select all and copy after opening %s copied %d bytes", name, len(got))
			}

			var r ui.Rect
			if name == "notes.md" {
				r, _ = tt.Find("Selection line 000")
			} else {
				for _, field := range tt.AccessAll() {
					if field.Role == ui.RoleTextField && field.Name == name {
						r = field.Bounds
						break
					}
				}
			}
			if r.H == 0 {
				t.Fatalf("text surface for %s not found", name)
			}
			start := ui.Point{X: r.X + 60, Y: r.Y + 8}
			edge := ui.Point{X: start.X, Y: 819}
			tt.PressButton(start, 0, 1)
			tt.MoveTo(edge)
			tt.Advance(2 * time.Second)
			tt.ReleaseButton(edge, 0)
			tt.Key(ui.Cmd, ui.KeyC)
			selected := tt.Clipboard()
			if !strings.Contains(selected, "Selection line 028") || strings.Contains(selected, "Selection line 149") {
				t.Errorf("drag past the visible text copied %d bytes", len(selected))
			}
			tt.Scroll(ui.Point{X: start.X, Y: 400}, 0, 500)
			tt.Key(ui.Cmd, ui.KeyC)
			if got := tt.Clipboard(); got != selected {
				t.Error("scrolling after release changed the copied selection")
			}
		})
	}
}

func TestPanelNativeSelectAllRepaints(t *testing.T) {
	syncPanel(t)
	app, tt := testApp(t)
	name := "report.md"
	body := strings.Repeat("一行较长的 Markdown 源码，用于验证全选时的绘制。\n", 120)
	writeFile(t, filepath.Join(app.C.(*controller.Controller).Cwd, name), body)
	for _, label := range []string{"Show right panel", "Files", name, "Source"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
	}

	var bounds ui.Rect
	for _, field := range tt.AccessAll() {
		if field.Focused && field.Role == ui.RoleTextField && field.Name == name {
			bounds = field.Bounds
			break
		}
	}
	if bounds.W < 150 || bounds.H < 120 {
		t.Fatalf("focused source editor has bounds %+v", bounds)
	}
	// Sample the third line, away from both the caret and the gutter.
	x, y := int(bounds.X)+100, int(bounds.Y)+43
	before := tt.Image()
	if !tt.Command("selectAll") {
		t.Fatal("the editor did not handle the native Select All command")
	}
	after := tt.Image()
	x1, y1 := x+40, y+10
	changed := false
	for py := y; py < y1; py++ {
		for px := x; px < x1; px++ {
			changed = changed || before.RGBAAt(px, py) != after.RGBAAt(px, py)
		}
	}
	if !changed {
		t.Fatal("native Select All did not repaint the selection in its first frame")
	}
	if !tt.Command("copy") || tt.Clipboard() != body {
		t.Fatal("native Copy did not copy the full document")
	}
}

func TestPanelReviewsChanges(t *testing.T) {
	syncPanel(t)
	app, tt := testApp(t)
	testRepo(t, app.C.(*controller.Controller).Cwd)
	clickPanelToggle(t, tt, "Show right panel")
	if err := tt.Click("Git"); err != nil {
		t.Fatal(err)
	}
	p := app.Panel()
	if p.Project.Changes.Snapshot == nil || len(p.Project.Changes.Snapshot.Files) != 2 {
		t.Fatalf("review not read: %+v %s", p.Project.Changes.Snapshot, p.Project.Changes.Error)
	}
	if !tt.HasText("a.txt") || !tt.HasText("c.txt") || !tt.HasText("New file") || !tt.HasText("2 files") {
		t.Fatalf("changed files missing: %q", tt.Texts())
	}
	if p.Project.Changes.View == nil || p.Project.Changes.Path != "a.txt" || p.Project.Changes.View.New.String() != "one\ntwo\nthree\n" {
		t.Fatalf("first file's diff not shown: %q", p.Project.Changes.Path)
	}
	if err := tt.Click("c.txt"); err != nil {
		t.Fatal(err)
	}
	if p.Project.Changes.Path != "c.txt" || p.Project.Changes.View.Old.String() != "" {
		t.Fatal("untracked file's diff not shown")
	}
}

func TestPanelTabsOpenSwitchAndClose(t *testing.T) {
	syncPanel(t)
	app, tt := testApp(t)
	testRepo(t, app.C.(*controller.Controller).Cwd)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
	}
	add := func(label string) {
		t.Helper()
		click("Add panel tab")
		click(label)
	}
	showing := func(label string) {
		t.Helper()
		if !tt.HasText(label) {
			t.Fatalf("missing panel control %q in %q", label, tt.Texts())
		}
	}
	click("Show right panel")
	click("Files")
	showing("Create file")
	add("Git")
	showing("Review source")
	add("Browser")
	showing("Address")
	click("Files")
	showing("Create file")
	click("CloseFiles")
	showing("Review source")
	click("Browser")
	showing("Address")
	click("CloseGit")
	showing("Address")
	click("CloseBrowser")
	showing("Open a panel")
	if len(app.Panel().Surfaces) != 0 || app.Panel().Active != -1 {
		t.Fatal("closing the last panel did not reset tab selection")
	}
}

func TestPanelIsSharedAcrossConversations(t *testing.T) {
	syncPanel(t)
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.SetThreads([]model.Thread{{ID: 1, Title: "First thread", HistoryLoaded: true, Agent: "claude-code"}, {ID: 2, Title: "Second thread", HistoryLoaded: true, Agent: "claude-code"}})
	c.SetActive(1)
	tt.Frame()
	tt.Advance(time.Second) // the conversations grow into the sidebar
	clickPanelToggle(t, tt, "Show right panel")
	if err := tt.Click("Files"); err != nil {
		t.Fatal(err)
	}
	panel := app.Panel()
	tab := panel.Surfaces[0]
	if err := tt.Click("Second thread"); err != nil {
		t.Fatal(err)
	}
	if p := app.Panel(); c.Active() != 2 || p != panel || !p.Visible || p.Active != 0 ||
		len(p.Surfaces) != 1 || p.Surfaces[0] != tab {
		t.Fatal("switching conversations lost the selected files tab")
	}
	if err := tt.Click("First thread"); err != nil {
		t.Fatal(err)
	}
	if p := app.Panel(); len(p.Surfaces) != 1 || p.Surfaces[0].Kind != desktopui.SurfaceFiles {
		t.Fatal("first conversation lost its tab")
	}
	// Closing the last tab shows the chooser again.
	tt.Advance(time.Second)
	if err := tt.Click("CloseFiles"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Open a panel") {
		t.Fatalf("chooser not back: %q", tt.Texts())
	}
}

func TestWorkspacePanelKeepsChatUsableAtMinimumWidth(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			c := app.C.(*controller.Controller)
			c.SetReady(true)
			c.SetStatus("")
			app.Appearance = appearance
			app.Refresh()
			tt.Frame()
			if err := tt.Click("Show right panel"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			saveReconnectSnapshot(t, tt, "workspace-panel-wide-"+appearance)
			tt.Resize(780, 580)
			tt.Advance(time.Second)
			saveReconnectSnapshot(t, tt, "workspace-panel-compact-"+appearance)
			divider, ok := tt.Find("Resize right panel")
			if !ok || divider.X < 450 || divider.X > 462 {
				t.Fatalf("right panel did not leave space for chat: %v", divider)
			}
			if _, ok := tt.Find("Hide sidebar"); ok || !app.Sidebar {
				t.Fatal("narrow layout should temporarily hide the sidebar")
			}
			if err := tt.Click("Explain this codebase"); err != nil {
				t.Fatal(err)
			}
			draft := c.Draft()
			if draft == "" {
				t.Fatal("suggestion did not populate draft")
			}
			tt.Advance(time.Second)
			if send, ok := tt.AccessByRole(ui.RoleButton, "Send message"); !ok || send.Disabled || send.Bounds.X+send.Bounds.W > divider.X {
				t.Fatalf("send action should remain accessible beside the tools: %+v", send)
			}
			saveReconnectSnapshot(t, tt, "workspace-draft-"+appearance)
			tt.Resize(1180, 820)
			tt.Advance(time.Second)
			if _, ok := tt.Find("Hide sidebar"); !ok || !app.Panel().Visible {
				t.Fatal("expanding should restore the sidebar beside the panel")
			}
			tt.Resize(780, 580)
			tt.Advance(time.Second)
			if err := tt.Click("Show sidebar"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if _, ok := tt.Find("Hide sidebar"); !ok || app.Panel().Visible || c.Draft() != draft {
				t.Fatal("opening sidebar should hide panel and preserve draft")
			}
		})
	}
}

func TestWorkspaceToolSnapshots(t *testing.T) {
	if os.Getenv("MIYA_SNAPSHOT") == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	syncPanel(t)
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	for _, tool := range []string{"Git", "Files", "Background tasks"} {
		t.Run(tool, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			c := app.C.(*controller.Controller)
			c.SetReady(true)
			c.SetStatus("")
			cwd := c.Cwd
			if tool == "Git" {
				testRepo(t, cwd)
			} else if tool == "Files" {
				writeFile(t, filepath.Join(cwd, "README.md"), "# Miya\n")
				writeFile(t, filepath.Join(cwd, "src", "main.go"), "package main\n\nfunc main() {}\n")
			}
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Advance(time.Second)
			}
			click("Show right panel")
			click(tool)
			if tool == "Files" {
				click("src")
				click("main.go")
			}
			for _, mode := range []string{"light", "dark"} {
				app.Appearance = mode
				app.Refresh()
				tt.Resize(1180, 820)
				tt.Advance(time.Second)
				name := "workspace-" + strings.ToLower(strings.ReplaceAll(tool, " ", "-")) + "-" + mode
				saveReconnectSnapshot(t, tt, name)
				tt.Resize(780, 580)
				tt.Advance(time.Second)
				saveReconnectSnapshot(t, tt, name+"-compact")
			}
		})
	}
}
