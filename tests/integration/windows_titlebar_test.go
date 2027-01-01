package integration

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/controller"
	desktopui "miya/internal/ui"
	"miya/internal/widgets"
)

func TestWindowsTitleBarControlsAvoidOverlap(t *testing.T) {
	defer widgets.ApplyDesktopPalette(false)
	const (
		winWidth     = 1180
		winHeight    = 820
		captionRight = 138
		captionH     = 40
		captionLeftX = winWidth - captionRight // Windows minimize/maximize/close occupy [1042, 1180]
	)
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			c := app.C.(*controller.Controller)
			c.SetReady(true)
			c.SetStatus("")
			app.Appearance = theme
			tt.SetDark(theme == "dark")
			tt.Resize(winWidth, winHeight)
			tt.SetTitleBar(ui.TitleBar{Height: captionH, Right: captionRight, Bottom: captionH})
			app.Refresh()
			tt.Advance(time.Second)

			box := func(label string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing %q", label)
				}
				return r
			}
			assertClearOfCaption := func(name string, r ui.Rect) {
				t.Helper()
				if r.X+r.W > captionLeftX-2 {
					t.Fatalf("%s overlaps Windows caption controls [%d..%d]: %v", name, captionLeftX, winWidth, r)
				}
			}

			// 1. Default borderless view: sidebar stays full-height with New thread
			// flush at the top beside Hide sidebar; right-panel toggle and split
			// button sit tightly beside Windows caption buttons.
			hideSidebar := box("Hide sidebar")
			newThread := box("New thread")
			if newThread.Y > 10 {
				t.Fatalf("New thread on Windows should sit flush near the top edge, got %v", newThread)
			}
			if newThread.X+newThread.W > hideSidebar.X-4 {
				t.Fatalf("New thread overlaps Hide sidebar: newThread=%v hideSidebar=%v", newThread, hideSidebar)
			}
			showPanel := box("Show right panel")
			splitBtn := box("Split workspace")
			assertClearOfCaption("Show right panel", showPanel)
			assertClearOfCaption("Split workspace", splitBtn)
			if gap := captionLeftX - (showPanel.X + showPanel.W); gap > 8 {
				t.Fatalf("gap between Show right panel and Windows caption buttons too wide (%vpx): %v", gap, showPanel)
			}
			if splitBtn.X+splitBtn.W > showPanel.X-2 {
				t.Fatalf("Split workspace overlaps Show right panel: split=%v panel=%v", splitBtn, showPanel)
			}
			saveReconnectSnapshot(t, tt, "windows-titlebar-default-"+theme)

			// 2. Sidebar collapsed: without macOS traffic lights on the left,
			// the sidebar toggle aligns cleanly at x=12.
			if err := tt.Click("Hide sidebar"); err != nil {
				t.Fatal(err)
			}
			tt.MoveTo(ui.Point{X: 500, Y: 400})
			tt.Advance(time.Second)
			showSidebar := box("Show sidebar")
			if showSidebar.X < 10 || showSidebar.X > 16 {
				t.Fatalf("Show sidebar on Windows should sit near x=12 without traffic-light gap, got %v", showSidebar)
			}
			if err := tt.Click("Show sidebar"); err != nil {
				t.Fatal(err)
			}
			tt.MoveTo(ui.Point{X: 500, Y: 400})
			tt.Advance(time.Second)

			// 3. Right panel open with a tab: both Add panel tab and Hide right
			// panel stay tightly clear of Windows caption controls.
			if err := tt.Click("Show right panel"); err != nil {
				t.Fatal(err)
			}
			tt.MoveTo(ui.Point{X: 500, Y: 400})
			tt.Advance(time.Second)
			if err := tt.Click("Files"); err != nil {
				t.Fatal(err)
			}
			tt.MoveTo(ui.Point{X: 500, Y: 400})
			tt.Advance(time.Second)
			hidePanel := box("Hide right panel")
			addTab := box("Add panel tab")
			assertClearOfCaption("Hide right panel", hidePanel)
			assertClearOfCaption("Add panel tab", addTab)
			if addTab.X+addTab.W > hidePanel.X-2 {
				t.Fatalf("Add panel tab overlaps Hide right panel: add=%v hide=%v", addTab, hidePanel)
			}
			saveReconnectSnapshot(t, tt, "windows-titlebar-right-panel-"+theme)

			if err := tt.Click("Hide right panel"); err != nil {
				t.Fatal(err)
			}
			tt.MoveTo(ui.Point{X: 500, Y: 400})
			tt.Advance(time.Second)

			// 4. Tiled mode with sidebar open: borderless full-height island cards
			// rise to y=6 (no top bar!), while the top-right card reserves room
			// inside its own header for Windows caption buttons.
			app.SplitActivePane(desktopui.SplitHorizontal, 0)
			tt.MoveTo(ui.Point{X: 500, Y: 400})
			tt.Advance(time.Second)
			if newSess, ok := tt.Find("New Session"); !ok || newSess.Y > 30 {
				t.Fatalf("tiled pane cards should start near the top edge (no extra bar), got ok=%v rect=%v", ok, newSess)
			}
			saveReconnectSnapshot(t, tt, "windows-titlebar-tiled-"+theme)
		})
	}
}
