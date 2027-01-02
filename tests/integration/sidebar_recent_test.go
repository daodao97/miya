package integration

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/controller"
	projectmodel "miya/internal/project/model"
	"miya/internal/widgets"
	"miya/locales"
)

func TestSidebarRecentDisclosureMovesProjectsTogether(t *testing.T) {
	// Keep a different conversation in the open project below Recent.
	current := []model.Thread{{ID: 5, Title: "Project session", Agent: appmodel.AgentCodex, Loading: true}}
	check := func(t *testing.T, tt *ui.Tester, project, next string) {
		t.Helper()
		tt.Advance(time.Second)
		first, ok := tt.Find("First session")
		if !ok {
			t.Fatal("missing recent session")
		}
		// Reversing a fold should reveal the same list from its top edge.
		// A second copy would start below the still-exiting list.
		for range 2 {
			if err := tt.Click("Recent"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(64 * time.Millisecond)
		}
		if r, ok := tt.Find("First session"); !ok || math.Abs(float64(r.Y-first.Y)) > 2 {
			t.Errorf("reopening Recent moved its first session from %.1f to %.1f", first.Y, r.Y)
		}
		checkSidebarDisclosure(t, tt, "Recent", "Projects", project, "Project session", next)
	}
	t.Run("desktop", func(t *testing.T) {
		app, parent := testApp(t)
		defer parent.Close()
		c := app.C.(*controller.Controller)
		other := t.TempDir()
		c.SetProjects([]projectmodel.Project{{Name: "demo", Path: c.Cwd}, {Name: "Next project", Path: other}})
		c.SetThreads(current)
		c.ProjectCache = map[string][]model.Thread{other: sidebarDisclosureThreads()}
		tt := ui.NewTester(app.SidebarView, 260, 844)
		defer tt.Close()
		check(t, tt, "demo", "Next project")
	})
	t.Run("phone", func(t *testing.T) {
		m := testMobileApp()
		m.State.Projects[0].Threads = current
		m.State.Projects[1].Threads = sidebarDisclosureThreads()
		tt := ui.NewTester(m.ViewRoot, 390, 844)
		defer tt.Close()
		openMobileDrawer(t, tt)
		check(t, tt, "Project proj-a", "Project proj-b")
	})
}

func TestSidebarRecentAndBotIconsDesktop(t *testing.T) {
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, _ := testApp(t)
			c := app.C.(*controller.Controller)
			c.Connecting = true
			c.Run = func(func()) {}
			c.LoadDesktopUnread()
			c.InitBots(t.TempDir())
			scout, err := c.CreateBot(bot.CreateInput{Name: "Miya", Agent: appmodel.AgentCodex, Policy: "on-request"})
			if err != nil {
				t.Fatal(err)
			}
			other := t.TempDir()
			c.SetProjects([]projectmodel.Project{
				{Name: "miya", Path: c.Cwd},
				{Name: "web-app", Path: other},
			})
			current := []model.Thread{
				{ID: 1, Agent: appmodel.AgentClaude, ServerID: "run-1", Title: "优化侧边栏布局", Busy: true, LastActivityAt: 900},
				{ID: 2, Agent: appmodel.AgentCodex, ServerID: "rec-1", Title: "修复构建缓存问题", LastActivityAt: 800},
				{ID: 3, Agent: appmodel.AgentClaude, ServerID: "rec-2", Title: "梳理组件设计规范", LastActivityAt: 600},
				{ID: 4, Agent: appmodel.AgentCodex, ServerID: "auto-1", Title: "定时巡检任务", Automation: "nightly", LastActivityAt: 850},
				{ID: 5, Agent: appmodel.AgentCodex, ServerID: "old-1", Title: "更早的历史会话", LastActivityAt: 100},
			}
			otherThreads := []model.Thread{
				{ID: 10, Agent: appmodel.AgentClaude, ServerID: "rec-other-1", Title: "跨项目最近对话", LastActivityAt: 750},
				{ID: 11, Agent: appmodel.AgentCodex, ServerID: "rec-other-2", Title: "接口性能排查", LastActivityAt: 500},
				{ID: 12, Agent: appmodel.AgentCodex, ServerID: "rec-other-3", Title: "权限边界审查", LastActivityAt: 400},
				{ID: 13, Agent: appmodel.AgentCodex, ServerID: "rec-other-4", Title: "超过上限的旧会话", LastActivityAt: 200},
			}
			c.SetThreads(current)
			c.ProjectCache = map[string][]model.Thread{
				c.Cwd:          current,
				other:          otherThreads,
				scout.HomePath: {{ID: 20, Agent: appmodel.AgentCodex, ServerID: "bot-home", Title: "Bot 私有对话", LastActivityAt: 999}},
			}
			app.ExpandedProject = ""
			app.Appearance = theme
			app.ApplyAppearance()

			recent := app.SidebarRecentThreads()
			wantIDs := []int{2, 10, 3, 11, 12}
			if len(recent) != len(wantIDs) {
				t.Fatalf("recent count = %d, want %d: %+v", len(recent), len(wantIDs), recent)
			}
			for i, id := range wantIDs {
				if recent[i].ID != id {
					t.Fatalf("recent[%d].ID = %d, want %d", i, recent[i].ID, id)
				}
			}

			tt := ui.NewTesterWith(app.SidebarView, 260, 760, ui.TesterOptions{Dark: theme == "dark"})
			defer tt.Close()
			tt.SetScale(2)
			tt.Frame()
			tt.Advance(time.Second)

			// Unified Messages & Work items icon lives beside the sidebar toggle
			// at the top; New bot stays a 32x32 icon button on the Bots header.
			for _, label := range []string{"Messages & Work items", "New bot"} {
				r, ok := tt.Find(label)
				if !ok || r.W != 32 || r.H != 32 {
					t.Fatalf("expected 32x32 icon button %q, got ok=%v rect=%v", label, ok, r)
				}
			}

			// Section ordering: In progress -> Recent -> Projects.
			inProgress, okRun := tt.Find("In progress")
			recentHeader, okRec := tt.Find("Recent")
			projectsHeader, okProj := tt.Find("Projects")
			if !okRun || !okRec || !okProj {
				t.Fatalf("missing sidebar sections: run=%v rec=%v proj=%v texts=%v", okRun, okRec, okProj, tt.Texts())
			}
			if !(inProgress.Y < recentHeader.Y && recentHeader.Y < projectsHeader.Y) {
				t.Fatalf("unexpected section order: inProgress=%v recent=%v projects=%v", inProgress.Y, recentHeader.Y, projectsHeader.Y)
			}
			if !tt.HasText("跨项目最近对话") || tt.HasText("Bot 私有对话") || tt.HasText("定时巡检任务") || tt.HasText("超过上限的旧会话") {
				t.Fatalf("unexpected recent rows: %v", tt.Texts())
			}

			// Snapshot expanded Chinese sidebar for visual inspection.
			t.Cleanup(func() { locales.SetCurrent("en") })
			locales.SetCurrent("zh-Hans")
			zh := ui.NewTesterWith(app.SidebarView, 260, 760, ui.TesterOptions{Dark: theme == "dark"})
			defer zh.Close()
			zh.SetScale(2)
			zh.Frame()
			zh.Advance(time.Second)
			saveMobileNativeSnapshot(t, zh, "sidebar-recent-desktop-"+theme+"-zh")

			// Collapse Recent and verify rows hide and snapshot collapsed state.
			if err := zh.Click("最近"); err != nil {
				t.Fatal(err)
			}
			zh.Advance(time.Second)
			if !app.RecentCollapsed || zh.HasText("跨项目最近对话") {
				t.Fatalf("Recent did not collapse: collapsed=%v texts=%v", app.RecentCollapsed, zh.Texts())
			}
			saveMobileNativeSnapshot(t, zh, "sidebar-recent-desktop-"+theme+"-collapsed-zh")

			// Expand Recent again and open a cross-project session from it.
			if err := zh.Click("最近"); err != nil {
				t.Fatal(err)
			}
			zh.Advance(time.Second)
			if app.RecentCollapsed || !zh.HasText("跨项目最近对话") {
				t.Fatalf("Recent did not re-expand: collapsed=%v texts=%v", app.RecentCollapsed, zh.Texts())
			}
			if err := zh.Click("跨项目最近对话"); err != nil {
				t.Fatal(err)
			}
			locales.SetCurrent("en")
			if c.Cwd != other || c.Active() != 10 {
				t.Fatalf("clicking recent session did not switch workspace/thread: cwd=%q active=%d", c.Cwd, c.Active())
			}
		})
	}
}

func TestSidebarRecentAndBotIconsMobile(t *testing.T) {
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		t.Run(theme, func(t *testing.T) {
			m := testMobileApp()
			m.Connected = true
			m.State.BotsSupported = true
			m.State.Bots = []bot.View{{ID: "miya", Name: "Miya", HomePath: "/bot/miya", Builtin: true}}
			m.State.BotThreads = map[string][]model.Thread{
				"/bot/miya": {{ID: 99, Agent: appmodel.AgentCodex, ServerID: "bot-home", Title: "Bot 私有对话", LastActivityAt: 999}},
			}
			m.State.Projects[0].Threads = []model.Thread{
				{ID: 1, Agent: appmodel.AgentClaude, ServerID: "run-1", Title: "优化侧边栏布局", Busy: true, LastActivityAt: 900},
				{ID: 2, Agent: appmodel.AgentCodex, ServerID: "rec-1", Title: "修复构建缓存问题", LastActivityAt: 800},
				{ID: 3, Agent: appmodel.AgentCodex, ServerID: "auto-1", Title: "定时巡检任务", Automation: "nightly", LastActivityAt: 850},
			}
			m.State.Projects[1].Threads = []model.Thread{
				{ID: 4, Agent: appmodel.AgentClaude, ServerID: "rec-other-1", Title: "跨项目最近对话", LastActivityAt: 750},
				{ID: 5, Agent: appmodel.AgentCodex, ServerID: "rec-other-2", Title: "接口性能排查", LastActivityAt: 500},
			}

			recent := m.SidebarRecentThreads()
			if len(recent) != 3 || recent[0].ID != 2 || recent[1].ID != 4 || recent[2].ID != 5 {
				t.Fatalf("unexpected mobile recent threads: %+v", recent)
			}

			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetScale(2)
			tt.SetDark(dark)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			openMobileDrawer(t, tt)

			for _, label := range []string{"Messages", "Work items", "New bot"} {
				r, ok := tt.Find(label)
				if !ok || r.W != 44 || r.H != 44 {
					t.Fatalf("expected 44x44 mobile icon button %q, got ok=%v rect=%v", label, ok, r)
				}
			}

			inProgress, okRun := tt.Find("In progress")
			recentHeader, okRec := tt.Find("Recent")
			projectsHeader, okProj := tt.Find("Projects")
			if !okRun || !okRec || !okProj || recentHeader.H < 44 {
				t.Fatalf("missing or undersized mobile drawer sections: run=%v rec=%v(%v) proj=%v", okRun, okRec, recentHeader, okProj)
			}
			if !(inProgress.Y < recentHeader.Y && recentHeader.Y < projectsHeader.Y) {
				t.Fatalf("unexpected mobile section order: inProgress=%v recent=%v projects=%v", inProgress.Y, recentHeader.Y, projectsHeader.Y)
			}
			if !tt.HasText("跨项目最近对话") || tt.HasText("Bot 私有对话") || tt.HasText("定时巡检任务") {
				t.Fatalf("unexpected mobile recent rows: %v", tt.Texts())
			}

			tt.SetLocale("zh-Hans")
			tt.Advance(time.Second)
			saveMobileNativeSnapshot(t, tt, "sidebar-recent-mobile-"+theme+"-zh")

			// Collapse Recent in mobile drawer.
			if err := tt.Click("最近"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if !m.RecentCollapsed || tt.HasText("跨项目最近对话") {
				t.Fatalf("mobile Recent did not collapse: collapsed=%v texts=%v", m.RecentCollapsed, tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "sidebar-recent-mobile-"+theme+"-collapsed-zh")

			// Expand Recent and open a cross-project session from it.
			if err := tt.Click("最近"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if m.RecentCollapsed || !tt.HasText("跨项目最近对话") {
				t.Fatalf("mobile Recent did not re-expand: collapsed=%v texts=%v", m.RecentCollapsed, tt.Texts())
			}
			if err := tt.Click("跨项目最近对话"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if m.Open != 4 || m.Selected != "/b" || m.Menu || m.Router().Path() != "/thread" {
				t.Fatalf("tapping mobile recent session did not open thread: open=%d selected=%q menu=%v path=%q", m.Open, m.Selected, m.Menu, m.Router().Path())
			}
		})
	}
}
