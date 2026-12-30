package integration

import (
	"encoding/json"
	"fmt"
	"image/color"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/notification"
	phoneproto "miya/internal/phone/protocol"
	projectmodel "miya/internal/project/model"
)

func TestSidebarActivitySharedBetweenDesktopAndPhone(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	c.SetProjects([]projectmodel.Project{{Name: "current", Path: c.Cwd}, {Name: "other", Path: "/other"}})
	c.DesktopUnread = map[string]int64{}
	var threads []model.Thread
	for id := 1; id <= 7; id++ {
		threads = append(threads, model.Thread{ID: id, ServerID: fmt.Sprint(id), Busy: true, LastActivityAt: 100})
	}
	for id := 10; id <= 16; id++ {
		thread := model.Thread{ID: id, ServerID: fmt.Sprint(id), CompletedAtMs: 200, LastActivityAt: int64(id)}
		threads = append(threads, thread)
		c.DesktopUnread[appmodel.DesktopUnreadKey(thread)] = 200
	}
	threads = append(threads, model.Thread{ID: 30, Busy: true, Loading: true}, model.Thread{ID: 31})
	c.SetThreads(threads)
	other := []model.Thread{{ID: 20, ServerID: "other-running", Busy: true, LastActivityAt: 100}, {ID: 21, ServerID: "other-done", CompletedAtMs: 200}}
	c.ProjectCache = map[string][]model.Thread{"/other": other}
	c.DesktopUnread[appmodel.DesktopUnreadKey(other[1])] = 200
	m := testMobileApp()
	m.PushDisabled = true
	apply := func() {
		t.Helper()
		data, err := json.Marshal(c.PhoneSnapshot())
		if err != nil {
			t.Fatal(err)
		}
		var state phoneproto.State
		if err := json.Unmarshal(data, &state); err != nil {
			t.Fatal(err)
		}
		m.ApplyPhoneState(state)
	}
	apply()
	_, running, completed := app.SidebarActivityThreads()
	_, phoneRunning, phoneCompleted := m.SidebarActivityThreads()
	if len(running) != 8 || len(completed) != 8 || !reflect.DeepEqual(running, phoneRunning) || !reflect.DeepEqual(completed, phoneCompleted) {
		t.Fatal("desktop and phone activity must share filtering, ordering and the complete cross-project lists")
	}
	if len(m.State.Notifications.Unread) != 0 || m.State.CompletionUnread == nil {
		t.Fatal("shared completions should arrive independently of push notification registration")
	}
	c.SetProjects([]projectmodel.Project{{Name: "other", Path: "/other"}})
	apply()
	_, running, completed = app.SidebarActivityThreads()
	_, phoneRunning, phoneCompleted = m.SidebarActivityThreads()
	if !reflect.DeepEqual(running, phoneRunning) || !reflect.DeepEqual(completed, phoneCompleted) {
		t.Fatal("an unregistered current project should have the same activity order on both clients")
	}
	key := appmodel.DesktopUnreadKey(other[1])
	snapshot := c.PhoneSnapshot()
	snapshot.CompletionUnread[key] = 0
	if c.DesktopUnread[key] != 200 {
		t.Fatal("a phone snapshot must not alias the controller's unread state")
	}
	c.MarkDesktopRead(appmodel.DesktopRead{Key: key, Version: 200})
	apply()
	_, _, completed = m.SidebarActivityThreads()
	if len(completed) != 7 {
		t.Fatal("reading a desktop completion should remove it from the phone's activity too")
	}
	c.DesktopUnread = map[string]int64{}
	apply()
	_, _, completed = m.SidebarActivityThreads()
	if m.State.CompletionUnread == nil || len(completed) != 0 {
		t.Fatal("an empty shared unread map must survive the phone wire format")
	}
}

func TestMobileSidebarCompletionUnreadCompatibility(t *testing.T) {
	m := testMobileApp()
	thread := m.State.Projects[0].Threads[0]
	m.State.Notifications.Unread = []notification.Unread{{ServerID: thread.ServerID}}
	_, _, completed := m.SidebarActivityThreads()
	if len(completed) != 1 {
		t.Fatal("older desktops should still use per-phone unread completions")
	}
	m.State.CompletionUnread = map[string]int64{}
	_, _, completed = m.SidebarActivityThreads()
	if len(completed) != 0 {
		t.Fatal("stale push unread state must not override an authoritative shared completion state")
	}
	m.State.CompletionUnread[appmodel.DesktopUnreadKey(thread)] = 100
	m.State.Notifications.Unread = nil
	_, _, completed = m.SidebarActivityThreads()
	if len(completed) != 1 {
		t.Fatal("completion activity should work with push notifications disabled")
	}
}

func mobileActivityFixture() (first, second, done model.Thread) {
	return model.Thread{ID: 1, ServerID: "s1", Title: "Current project running", Busy: true, LastActivityAt: 10},
		model.Thread{ID: 2, ServerID: "s2", Title: "Other project running", Busy: true, LastActivityAt: 20},
		model.Thread{ID: 3, ServerID: "done", Title: "Other project result", CompletedAtMs: 100, LastActivityAt: 30}
}

func TestMobileHomeActivityUpdatesWithoutLeavingCreatePage(t *testing.T) {
	m := testMobileApp()
	_, thread, _ := mobileActivityFixture()
	m.State.Projects[1].Threads = []model.Thread{thread}
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	if !tt.HasText(thread.Title) || !tt.HasText("In progress") {
		t.Fatal("missing running conversation on the create page")
	}
	if err := pressMobileComposer(tt); err != nil {
		t.Fatal(err)
	}
	tt.Type("My draft")

	thread.Busy, thread.CompletedAtMs = false, 100
	state := m.State
	state.Projects = slices.Clone(state.Projects)
	state.Projects[1].Threads = []model.Thread{thread}
	state.CompletionUnread = map[string]int64{appmodel.DesktopUnreadKey(thread): 100}
	m.ApplyPhoneState(state)
	tt.Advance(time.Second)
	if !tt.HasText(thread.Title) || !tt.HasText("Completed") || tt.HasText("In progress") {
		t.Fatalf("completed conversation still has the wrong activity: %q", tt.Texts())
	}

	state.CompletionUnread = map[string]int64{}
	m.ApplyPhoneState(state)
	tt.Advance(time.Second)
	if tt.HasText(thread.Title) || tt.HasText("Completed") || tt.HasText("In progress") {
		t.Fatalf("read completion stayed on the create page: %q", tt.Texts())
	}
	if m.Router().Path() != "/" || !tt.Focused("Message") || m.Draft != "My draft" {
		t.Fatalf("activity update interrupted the draft: path=%q focus=%v draft=%q", m.Router().Path(), tt.Focused("Message"), m.Draft)
	}
}

func TestMobileDrawerActivityOpensAcrossProjects(t *testing.T) {
	m := testMobileApp()
	first, second, done := mobileActivityFixture()
	m.State.Projects[0].Threads = []model.Thread{first}
	m.State.Projects[1].Threads = []model.Thread{second, done}
	m.State.CompletionUnread = map[string]int64{appmodel.DesktopUnreadKey(done): 100}
	m.PushDisabled = true
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	openMobileDrawer(t, tt)
	runningHeader, running := tt.Find("In progress")
	completedHeader, completed := tt.Find("Completed")
	projectsHeader, _ := tt.Find("Projects")
	if !running || !completed || runningHeader.Y >= completedHeader.Y || completedHeader.Y >= projectsHeader.Y {
		t.Fatal("shared activity groups should appear above the phone's project list")
	}
	for _, thread := range []model.Thread{second, done} {
		if !m.Menu {
			openMobileDrawer(t, tt)
		}
		if err := tt.Click(thread.Title); err != nil {
			t.Fatal(err)
		}
		if m.Open != thread.ID || m.Selected != "/b" || m.Menu || m.Router().Path() != "/thread" {
			t.Fatal("activity should open the selected conversation in its own project and close the drawer")
		}
		tt.Advance(time.Second)
	}
	openMobileDrawer(t, tt)
	if err := tt.Click(mobileDrawerSearchLabel); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Type("Other project")
	if _, ok := tt.AccessNamed("In progress"); ok {
		t.Fatal("drawer search should show search results instead of duplicate activity sections")
	}
	if _, ok := tt.AccessNamed(second.Title); !ok {
		t.Fatal("search should expose the matching active conversation")
	}
	if err := tt.Click("Close search"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.AccessNamed("In progress"); !ok {
		t.Fatal("closing search should restore the activity sections")
	}
	m.State.Projects[0].Threads[0].Busy = false
	m.State.Projects[1].Threads[0].Busy = false
	m.State.CompletionUnread = map[string]int64{}
	m.Refresh()
	tt.Advance(time.Second)
	for _, label := range []string{"In progress", "Completed"} {
		if _, ok := tt.Find(label); ok {
			t.Fatalf("empty activity group %q should be hidden", label)
		}
	}
}

func TestMobileDrawerActivityFitsAccessibleLayouts(t *testing.T) {
	for _, width := range []int{320, 390} {
		for _, dark := range []bool{false, true} {
			for _, scale := range []float32{1, 1.8} {
				name := fmt.Sprintf("activity-%d-dark-%v-scale-%v", width, dark, scale)
				t.Run(name, func(t *testing.T) {
					m := testMobileApp()
					first, running, done := mobileActivityFixture()
					first.Title = "正在处理其他项目的长标题任务，点击即可查看执行进度"
					running.Title = "正在运行的超长对话标题，用于检查右侧加载图标边距"
					done.Title = "其他项目已经完成的长标题会话，点击即可查看完整结果"
					m.State.Projects[0].Threads = []model.Thread{first, running}
					m.State.Projects[1].Threads = []model.Thread{done}
					m.OpenThread(running)
					m.State.Waiting = map[string]string{appmodel.DesktopUnreadKey(first): ""}
					m.State.CompletionUnread = map[string]int64{appmodel.DesktopUnreadKey(done): 100}
					tt := ui.NewTester(m.ViewRoot, float32(width), 852)
					tt.SetDark(dark)
					setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
					tt.SetPreferences(ui.Preferences{TextScale: scale})
					openMobileDrawer(t, tt)
					for _, title := range []string{first.Title, running.Title, done.Title} {
						row, ok := tt.Find(title)
						if !ok || row.H < 44 || row.X < 0 || row.X+row.W > m.DrawerW+1 {
							t.Fatalf("activity row is missing, too small or outside the drawer: %v", row)
						}
					}
					runningRow, _ := tt.Find(running.Title)
					spinner, ok := tt.Find("Working…")
					trailingGap := runningRow.X + runningRow.W - (spinner.X + spinner.W)
					if !ok || spinner.W != 16 || spinner.H != 16 || trailingGap < 9 || trailingGap > 11 || spinner.Y < runningRow.Y || spinner.Y+spinner.H > runningRow.Y+runningRow.H {
						t.Fatalf("running spinner must fit inside the padded row trailing slot: spinner=%v row=%v", spinner, runningRow)
					}
					orange, green := color.RGBA{217, 119, 6, 255}, color.RGBA{48, 164, 108, 255}
					if dark {
						orange, green = color.RGBA{245, 165, 36, 255}, color.RGBA{61, 214, 140, 255}
					}
					image := tt.Image()
					for _, status := range []struct {
						label string
						title string
						color color.RGBA
					}{
						{"Waiting for you: " + first.Title, first.Title, orange},
						{"Unread: " + done.Title, done.Title, green},
					} {
						row, _ := tt.Find(status.title)
						dot, ok := tt.Find(status.label)
						dotGap := row.X + row.W - (dot.X + dot.W)
						if !ok || dot.W != 8 || dot.H != 8 || dotGap < 13 || dotGap > 15 || dot.Y < row.Y || dot.Y+dot.H > row.Y+row.H {
							t.Fatalf("status %q must sit centered in the padded trailing slot: dot=%v row=%v", status.label, dot, row)
						}
						if got := image.RGBAAt(int(dot.X+4), int(dot.Y+4)); got != status.color {
							t.Fatalf("status %q color: got %v, want %v", status.label, got, status.color)
						}
					}
					saveMobileNativeSnapshot(t, tt, name)
				})
			}
		}
	}
}

func TestMobileDrawerCollapsedProjectStatus(t *testing.T) {
	m := testMobileApp()
	waiting, running, done := mobileActivityFixture()
	m.State.Projects[0].Threads = nil
	m.State.Projects[1].Threads = []model.Thread{waiting, running, done}
	m.State.Waiting = map[string]string{appmodel.DesktopUnreadKey(waiting): ""}
	m.State.CompletionUnread = map[string]int64{appmodel.DesktopUnreadKey(done): 100}
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	openMobileDrawer(t, tt)

	const orange, spinner, green = "Waiting for you: proj-b", "Project activity: proj-b", "Unread: proj-b"
	check := func(want string) {
		t.Helper()
		m.Refresh()
		tt.Frame()
		for _, label := range []string{orange, spinner, green} {
			if _, ok := tt.Find(label); ok != (label == want) {
				t.Fatalf("project status: want %q, unexpected visibility for %q", want, label)
			}
		}
	}
	check(orange)
	m.State.Waiting = nil
	check(spinner)
	projectRow, _ := tt.Find("Project proj-b")
	projectSpinner, ok := tt.Find(spinner)
	if gap := projectRow.X + projectRow.W - (projectSpinner.X + projectSpinner.W); !ok || projectSpinner.W != 16 || projectSpinner.H != 16 || gap < 9 || gap > 11 {
		t.Fatalf("collapsed project spinner must fit inside the padded trailing slot: spinner=%v row=%v", projectSpinner, projectRow)
	}
	m.State.Projects[1].Threads[0].Busy = false
	m.State.Projects[1].Threads[1].Busy = false
	check(green)
	if err := tt.Click("Project proj-b"); err != nil {
		t.Fatal(err)
	}
	check("")
}

func TestDeliveryActivitySnapshots(t *testing.T) {
	const summary = "Added 4 tests for attachment uploads."
	check := func(view *ui.Tester, name string, wantDetails bool) {
		t.Helper()
		view.Frame()
		view.Advance(time.Second)
		saveMobileNativeSnapshot(t, view, "delivery-"+name)
		if view.HasText("Running a command") != wantDetails || view.HasText(summary) != wantDetails {
			t.Errorf("%s want activity details=%v: %v", name, wantDetails, view.Texts())
		}
	}
	// Render both desktop themes before the mobile fixture sets the shared palette.
	for _, theme := range []string{"light", "dark"} {
		app, _ := testApp(t)
		app.Appearance = theme
		app.ApplyAppearance()
		c := app.C.(*controller.Controller)
		rows := []model.Thread{
			{ID: 4, ServerID: "busy", Title: "实现手机端对话列表", Busy: true, LiveOperation: "command"},
			{ID: 5, ServerID: "done", Title: "补充接口测试", Agent: appmodel.AgentClaude, CompletionNoticeBody: summary},
			{ID: 6, ServerID: "tool", Title: "查询数据表", Agent: "pi", Busy: true, LiveOperation: "tool"},
		}
		c.DesktopUnread = map[string]int64{appmodel.DesktopUnreadKey(rows[1]): 200}
		c.SetThreads(rows)
		desktop := ui.NewTesterWith(app.SidebarView, 260, 750, ui.TesterOptions{Dark: theme == "dark"})
		check(desktop, "desktop-"+theme, false)
		if desktop.HasText("Running a tool") {
			t.Errorf("%s desktop sidebar shows a tool subtitle", theme)
		}
		for _, row := range rows {
			if !desktop.HasText(row.Title) {
				t.Errorf("missing sidebar title %q", row.Title)
			}
		}
		desktop.Close()
	}
	for _, theme := range []string{"light", "dark"} {
		m := mobileHomeFixture()
		rows := m.State.Projects[1].Threads
		rows[0].LiveOperation = "command"
		rows[1].CompletionNoticeBody = summary
		phone := ui.NewTester(m.ViewRoot, 390, 844)
		phone.SetDark(theme == "dark")
		setSafeInsets(phone, safeInsets{Top: 59, Bottom: 34})
		check(phone, "phone-"+theme, true)
	}
}
