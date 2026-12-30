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
	projectmodel "miya/internal/project/model"
)

func writeSnapshotPNG(t *testing.T, tt *ui.Tester, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopAndMobileProjectPinningAndSearch(t *testing.T) {
	t.Run("desktop_pinned_projects_collapse_unpinned_keep_activity", func(t *testing.T) {
		app, _ := testApp(t)
		app.RecentCollapsed = true
		c := app.C.(*controller.Controller)
		icons := false
		c.ProjectIconsShown = &icons

		pMiya := c.Cwd
		pSub := t.TempDir()
		pRus := t.TempDir()
		pOther := t.TempDir()
		c.SetProjects([]projectmodel.Project{
			{Name: "Miya", Path: pMiya, Pinned: true},
			{Name: "SubAPI", Path: pSub, Pinned: true},
			{Name: "RusLink", Path: pRus},
			{Name: "OtherTool", Path: pOther},
		})
		c.SetThreads([]model.Thread{{ID: 1, ServerID: "m1", Title: "Miya main", LastActivityAt: 500}})
		if c.ProjectCache == nil {
			c.ProjectCache = map[string][]model.Thread{}
		}
		c.ProjectCache[pOther] = []model.Thread{
			{ID: 9, ServerID: "o1", Title: "Urgent task in collapsed project", Busy: true, LastActivityAt: 600},
		}

		tt := ui.NewTester(app.SidebarView, 260, 844)
		defer tt.Close()
		tt.Frame()
		tt.Advance(time.Second)

		if !tt.HasText("Miya") || !tt.HasText("SubAPI") {
			t.Fatal("pinned projects should be visible")
		}
		if !tt.HasText("Other projects (2)") {
			t.Fatal("collapsed unpinned projects toggle should be visible")
		}
		if tt.HasText("RusLink") || tt.HasText("OtherTool") {
			t.Fatal("unpinned projects should be collapsed by default")
		}
		// Active thread from collapsed unpinned project must still appear in Activity.
		if !tt.HasText("Urgent task in collapsed project") {
			t.Fatal("running thread inside collapsed unpinned project must remain visible in Activity")
		}

		if dir := os.Getenv("MIYA_SNAPSHOT"); dir != "" {
			tt.SetDark(false)
			tt.Frame()
			writeSnapshotPNG(t, tt, filepath.Join(dir, "pinned-desktop-light.png"))
			tt.SetDark(true)
			app.Dark = true
			app.Bump()
			tt.Frame()
			tt.Advance(time.Second)
			writeSnapshotPNG(t, tt, filepath.Join(dir, "pinned-desktop-dark.png"))
			tt.SetDark(false)
			app.Dark = false
			app.Bump()
			tt.Frame()
		}

		if err := tt.Click("Other projects (2)"); err != nil {
			t.Fatalf("expand other projects: %v", err)
		}
		tt.Advance(time.Second)
		if !tt.HasText("RusLink") || !tt.HasText("OtherTool") {
			t.Fatal("expanding other projects should reveal unpinned projects")
		}
	})

	t.Run("mobile_pinning_zero_thread_project_search_and_scroll_restore", func(t *testing.T) {
		m := testMobileApp()
		m.RecentCollapsed = true
		projects := []model.ProjectSnapshot{
			{Name: "Miya", Path: "/work/miya", Current: true, Pinned: true, Threads: []model.Thread{
				{ID: 1, ServerID: "t1", Title: "Miya thread", LastActivityAt: 500},
			}},
			{Name: "GPT Pay", Path: "/work/gpt-pay", Pinned: true, Threads: []model.Thread{
				{ID: 2, ServerID: "t2", Title: "GPT Pay check", LastActivityAt: 450},
			}},
			{Name: "SubAPI", Path: "/work/subapi", Pinned: false, Threads: nil}, // zero conversations!
			{Name: "RusLink", Path: "/work/ruslink", Pinned: false, Threads: []model.Thread{
				{ID: 3, ServerID: "t3", Title: "RusLink build running", Busy: true, LastActivityAt: 600},
			}},
		}
		for i := 0; i < 16; i++ {
			projects = append(projects, model.ProjectSnapshot{
				Name:    "ExtraProject-" + string(rune('A'+i)),
				Path:    "/work/extra-" + string(rune('a'+i)),
				Pinned:  false,
				Threads: nil,
			})
		}
		m.State.Projects = projects
		m.Selected = "/work/miya"

		tt := ui.NewTester(m.ViewRoot, 390, 844)
		defer tt.Close()
		tt.Frame()
		openMobileDrawer(t, tt)
		tt.Advance(time.Second)

		if !tt.HasText("Miya") || !tt.HasText("GPT Pay") {
			t.Fatal("mobile pinned projects missing")
		}
		if !tt.HasText("Other projects (18)") {
			t.Fatal("mobile collapsed unpinned toggle missing")
		}
		// Busy thread in collapsed unpinned project stays visible in Activity.
		if !tt.HasText("RusLink build running") {
			t.Fatal("busy thread in collapsed mobile project must remain visible in Activity")
		}

		if dir := os.Getenv("MIYA_SNAPSHOT"); dir != "" {
			tt.SetDark(false)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			tt.Frame()
			tt.Advance(time.Second)
			writeSnapshotPNG(t, tt, filepath.Join(dir, "pinned-mobile-light.png"))
			tt.SetDark(true)
			m.Dark = true
			m.Refresh()
			tt.Frame()
			tt.Advance(time.Second)
			writeSnapshotPNG(t, tt, filepath.Join(dir, "pinned-mobile-dark.png"))
			tt.SetDark(false)
			m.Dark = false
			m.Refresh()
			tt.Frame()
		}

		// Expand other projects, scroll down, open search, search, then clear search and verify scroll is preserved.
		if err := tt.Click("Other projects (18)"); err != nil {
			t.Fatalf("expand mobile other projects: %v", err)
		}
		tt.Advance(time.Second)
		if !tt.HasText("SubAPI") {
			t.Fatal("SubAPI missing after expanding other projects")
		}

		// Scroll down the drawer browse list.
		tt.Scroll(ui.Point{X: 150, Y: 420}, 0, -240)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		rectBefore, ok := tt.Find("Project Miya")
		if !ok {
			t.Fatal("Project Miya not found before search")
		}

		// Open search and search for a project with zero conversations ("SubAPI").
		if err := tt.Click("Search projects and conversations"); err != nil {
			t.Fatalf("open search: %v", err)
		}
		tt.Advance(time.Second)
		m.DrawerQuery = "subapi"
		m.Refresh()
		tt.Frame()
		tt.Advance(time.Second)

		if !tt.HasText("SubAPI") || !tt.HasText("No conversations yet") {
			t.Fatalf("expected zero-thread project SubAPI in search results, texts=%v", tt.Texts())
		}
		if dir := os.Getenv("MIYA_SNAPSHOT"); dir != "" {
			tt.SetDark(false)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			tt.Frame()
			writeSnapshotPNG(t, tt, filepath.Join(dir, "search-project-mobile-light.png"))
			tt.SetDark(true)
			m.Dark = true
			m.Refresh()
			tt.Frame()
			tt.Advance(time.Second)
			writeSnapshotPNG(t, tt, filepath.Join(dir, "search-project-mobile-dark.png"))
			tt.SetDark(false)
			m.Dark = false
			m.Refresh()
			tt.Frame()
		}

		// Clear search query and close search; verify browse list returns to exact original scroll offset.
		m.DrawerQuery = ""
		m.Refresh()
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		if err := tt.Click("Close search"); err != nil {
			t.Fatalf("close search: %v", err)
		}
		tt.Advance(time.Second)
		rectAfter, ok := tt.Find("Project Miya")
		if !ok {
			t.Fatal("Project Miya not found after closing search")
		}
		diff := rectAfter.Y - rectBefore.Y
		if diff < -2 || diff > 2 {
			t.Fatalf("drawer browse scroll position drifted after clearing search: before=%.1f after=%.1f", rectBefore.Y, rectAfter.Y)
		}

		// Search SubAPI again and tap it to start a new conversation in that zero-thread project.
		if err := tt.Click("Search projects and conversations"); err != nil {
			t.Fatalf("reopen search: %v", err)
		}
		tt.Advance(time.Second)
		m.DrawerQuery = "subapi"
		m.Refresh()
		tt.Frame()
		tt.Advance(time.Second)
		if err := tt.Click("Project SubAPI"); err != nil {
			t.Fatalf("click matching zero-thread project: %v", err)
		}
		tt.Advance(time.Second)
		if m.Selected != "/work/subapi" || m.Menu || m.Open != 0 {
			t.Fatalf("tapping zero-thread project should start new conversation in /work/subapi: selected=%q menu=%v open=%d", m.Selected, m.Menu, m.Open)
		}
		_ = appmodel.AgentClaude
	})
}
