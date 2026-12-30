package integration

import (
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	projectmodel "miya/internal/project/model"
	svcproto "miya/internal/service/protocol"
	serviceserver "miya/internal/service/server"
	"miya/internal/widgets"
)

func sidebarDisclosureThreads() []model.Thread {
	return []model.Thread{
		{ID: 1, Title: "First session", Agent: appmodel.AgentClaude},
		{ID: 2, Title: "Second session", Agent: appmodel.AgentClaude},
		{ID: 3, Title: "Third session", Agent: appmodel.AgentClaude},
		{ID: 4, Title: "Fourth session", Agent: appmodel.AgentClaude},
	}
}

func TestSidebarProjectDisclosureDoesNotCoverNextProject(t *testing.T) {
	t.Run("desktop", func(t *testing.T) {
		app, _ := testApp(t)
		app.RecentCollapsed = true
		c := app.C.(*controller.Controller)
		icons := false
		c.ProjectIconsShown = &icons
		c.SetProjects([]projectmodel.Project{{Name: "demo", Path: c.Cwd}, {Name: "Next project", Path: t.TempDir()}})
		c.SetThreads(sidebarDisclosureThreads())
		tt := ui.NewTester(app.SidebarView, 260, 844)
		defer tt.Close()
		checkSidebarDisclosure(t, tt, "demo", "Next project")
	})
	t.Run("phone", func(t *testing.T) {
		m := testMobileApp()
		m.RecentCollapsed = true
		m.State.Projects[0].Threads = sidebarDisclosureThreads()
		tt := ui.NewTester(m.ViewRoot, 390, 844)
		defer tt.Close()
		openMobileDrawer(t, tt)
		checkSidebarDisclosure(t, tt, "Project proj-a", "Project proj-b")
	})
}

func checkSidebarDisclosure(t *testing.T, tt *ui.Tester, toggle, next string, followers ...string) {
	t.Helper()
	click := func() {
		t.Helper()
		if err := tt.Click(toggle); err != nil {
			t.Fatal(err)
		}
	}
	// Only the session icons are orange in these fixtures. Inspect the
	// painted pixels since element bounds include the clipped part of a fold.
	hasSessionIcon := func(r ui.Rect) bool {
		im := tt.Image()
		for y := int(math.Ceil(float64(r.Y))); y < int(r.Y+r.H); y++ {
			for x := int(math.Ceil(float64(r.X))); x < int(r.X+r.W); x++ {
				p := im.RGBAAt(x, y)
				if int(p.R)-int(p.G) > 25 && int(p.G)-int(p.B) > 8 {
					return true
				}
			}
		}
		return false
	}
	tt.Advance(time.Second)
	first, ok := tt.Find("First session")
	if !ok || !hasSessionIcon(ui.Rect{X: 0, Y: first.Y - 12, W: 180, H: first.H + 24}) {
		t.Fatal("test setup did not paint an orange session icon")
	}
	opened, ok := tt.Find(next)
	if !ok {
		t.Fatalf("missing %s", next)
	}
	offsets := make(map[string]float32)
	for _, label := range followers {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %s", label)
		}
		offsets[label] = r.Y - opened.Y
	}
	click()
	tt.Advance(time.Second)
	closed, _ := tt.Find(next)
	if opened.Y <= closed.Y+32 || tt.HasText("First session") {
		t.Fatal("test setup did not collapse the sessions")
	}
	for _, opening := range []bool{true, false} {
		click()
		moved := false
		for range 26 {
			row, ok := tt.Find(next)
			if !ok || hasSessionIcon(row) {
				t.Fatalf("session painted in %s while opening=%t at %v", next, opening, row)
			}
			for label, offset := range offsets {
				r, ok := tt.Find(label)
				if !ok || math.Abs(float64(r.Y-row.Y-offset)) > 1 {
					t.Fatalf("%s moved apart from %s while opening=%t: offset %.1f, want %.1f", label, next, opening, r.Y-row.Y, offset)
				}
			}
			moved = moved || row.Y > closed.Y+4 && row.Y < opened.Y-4
			tt.Frame()
		}
		if !moved {
			t.Fatalf("%s did not move with the disclosure, opening=%t", next, opening)
		}
		tt.Advance(time.Second)
	}
}

func TestSidebarActivityAcrossProjects(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	c.LoadDesktopUnread()
	c.SetProjects([]projectmodel.Project{{Name: "demo", Path: c.Cwd}, {Name: "other", Path: "/other"}})
	current := []model.Thread{{ID: 1, Title: "当前运行", Busy: true, LastActivityAt: 20}, {ID: 2, Title: "加载历史", Busy: true, Loading: true}}
	for id := 3; id <= 9; id++ {
		current = append(current, model.Thread{ID: id, Title: fmt.Sprintf("待查看 %d", id), LastActivityAt: int64(id)})
		c.DesktopUnread[appmodel.DesktopUnreadKey(current[len(current)-1])] = 100
	}
	c.SetThreads(current)
	c.ProjectCache = map[string][]model.Thread{
		c.Cwd: current, // must not duplicate the current project's entries
		"/other": {
			{ID: 10, Title: "其他项目运行", Busy: true, LastActivityAt: 30},
			{ID: 11, Title: "其他项目完成", Agent: appmodel.AgentClaude, ServerID: "claude-11", LastActivityAt: 40},
		},
	}
	c.DesktopUnread[appmodel.DesktopUnreadKey(c.ProjectCache["/other"][1])] = 100
	_, running, completed := app.SidebarActivityThreads()
	if len(running) != 2 || running[0].ID != 10 || running[1].ID != 1 {
		t.Fatalf("wrong running conversations: %+v", running)
	}
	if len(completed) != 8 || completed[0].ID != 11 {
		t.Fatalf("completed conversations were duplicated, truncated or unsorted: %+v", completed)
	}
	app.ExpandedProject = ""
	tt := ui.NewTester(app.SidebarView, 260, 1000)
	tt.Frame()
	for _, label := range []string{"In progress", "Completed", "其他项目运行", "其他项目完成", "待查看 3"} {
		if !tt.HasText(label) {
			t.Fatalf("missing %q in %v", label, tt.Texts())
		}
	}
	for _, label := range []string{"In progress", "Completed"} {
		group, _ := tt.Find(label)
		projects, _ := tt.Find("Projects")
		if group.Y >= projects.Y {
			t.Fatal("activity groups should precede Projects")
		}
	}
	if _, ok := tt.Find("Unread: 其他项目完成"); !ok {
		t.Fatal("unread completion has no green dot")
	}
	c.DesktopUnread = nil
	c.ProjectCache = nil
	c.SetThreads(nil)
	tt.Advance(time.Second)
	if tt.HasText("In progress") || tt.HasText("Completed") {
		t.Fatal("empty activity groups should be hidden")
	}
}

func TestDesktopUnreadCompletionPersistenceAndReadVersions(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	c.LoadDesktopUnread()
	c.InstallNotifications()
	c.SetThreads([]model.Thread{{ID: 1, ServerID: "session", Busy: true}, {ID: 2, Busy: true, Loading: true}})
	c.Update(1, func(t *model.Thread) { t.Busy, t.CompletedAtMs = false, 100 })
	c.Update(2, func(t *model.Thread) { t.Busy, t.Loading, t.CompletedAtMs = false, false, 100 })
	finished := c.ThreadWithID(1)
	if !c.DesktopThreadUnread(finished) || c.DesktopThreadUnread(c.ThreadWithID(2)) {
		t.Fatal("completion should be unread; loaded history should not")
	}
	c.ProjectCache = map[string][]model.Thread{"/other": {{ID: 3, ServerID: "background", Busy: true}}}
	c.Update(3, func(t *model.Thread) { t.Busy, t.CompletedAtMs = false, 150 })
	if !c.DesktopThreadUnread(c.ThreadWithID(3)) {
		t.Fatal("background completion was not recorded")
	}
	restored := &controller.Controller{}
	restored.LoadDesktopUnread()
	remapped := finished
	remapped.ID = 77
	if !restored.DesktopThreadUnread(remapped) {
		t.Fatal("restart or reassigned sidebar ID lost unread state")
	}
	otherAgent := remapped
	otherAgent.Agent = appmodel.AgentClaude
	if restored.DesktopThreadUnread(otherAgent) {
		t.Fatal("unread state leaked across backends")
	}
	c.Update(1, func(t *model.Thread) { t.Busy = true })
	c.Update(1, func(t *model.Thread) { t.Busy, t.CompletedAtMs = false, 200 })
	c.MarkDesktopRead(appmodel.DesktopRead{Key: appmodel.DesktopUnreadKey(finished), Version: 100})
	if !c.DesktopThreadUnread(finished) {
		t.Fatal("stale read acknowledgement cleared a newer completion")
	}
	c.ReadDesktopThread(finished)
	if c.DesktopThreadUnread(finished) {
		t.Fatal("opening the completed conversation did not clear unread state")
	}
	restored.LoadDesktopUnread()
	if restored.DesktopThreadUnread(remapped) {
		t.Fatal("read state did not persist")
	}
}

func TestDesktopUnreadServiceSnapshotAndAcknowledgement(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	c.LoadDesktopUnread()
	thread := model.Thread{ID: 2, ServerID: "background", Agent: appmodel.AgentClaude}
	c.SetProjects(append(c.Projects(), projectmodel.Project{Name: "other", Path: "/other"}))
	c.ProjectCache = map[string][]model.Thread{"/other": {thread}}
	c.RecordDesktopCompletion(model.Thread{Busy: true}, model.Thread{ID: 2, ServerID: thread.ServerID, Agent: thread.Agent, CompletedAtMs: 100})
	data, err := json.Marshal(c.SnapshotState())
	if err != nil {
		t.Fatal(err)
	}
	var state svcproto.State
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	mirror := controller.NewMirrorController()
	t.Cleanup(mirror.Cancel)
	mirror.ApplyState(state)
	if !mirror.DesktopThreadUnread(thread) {
		t.Fatal("service did not send background unread state to the window")
	}
	key := appmodel.DesktopUnreadKey(thread)
	mirror.DesktopReadPending = map[string]int64{key: 100}
	mirror.ApplyState(state)
	if mirror.DesktopThreadUnread(thread) {
		t.Fatal("in-flight acknowledgement reappeared after an older snapshot")
	}
	args, _ := json.Marshal(appmodel.DesktopRead{Key: key, Version: 100})
	s := serviceserver.New(c, nil)
	if _, err := s.Handle(nil, svcproto.Request{Op: "desktop-read", Args: args}); err != nil {
		t.Fatal(err)
	}
	mirror.ApplyState(c.SnapshotState())
	if mirror.DesktopThreadUnread(thread) || len(mirror.DesktopReadPending) != 0 {
		t.Fatal("service did not acknowledge read state")
	}
	state.DesktopUnread[key] = 200
	mirror.ApplyState(state)
	if !mirror.DesktopThreadUnread(thread) {
		t.Fatal("a newer completion should become unread again")
	}
}

func TestSidebarActivityOpensOtherProject(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	// This test exercises navigation using cached threads, without discovery IO.
	c.Connecting = true
	c.Run = func(func()) {}
	other := t.TempDir()
	c.SetProjects(append(c.Projects(), projectmodel.Project{Name: "other", Path: other}))
	thread := model.Thread{ID: 2, Title: "跨项目会话", Busy: true, LastActivityAt: 50}
	c.ProjectCache = map[string][]model.Thread{other: {thread}}
	before := append([]projectmodel.Project(nil), c.Projects()...)
	tt := ui.NewTester(app.SidebarView, 260, 750)
	if err := tt.Click(thread.Title); err != nil {
		t.Fatal(err)
	}
	if c.Cwd != other || c.Active() != thread.ID || app.Workspace != other || app.ExpandedProject != other || app.ProjectName != "other" {
		t.Fatal("activity row did not open the conversation in its project")
	}
	if !reflect.DeepEqual(before, c.Projects()) || c.Current().LastActivityAt != 50 {
		t.Fatal("viewing a conversation changed activity order")
	}
}

func TestDesktopCompletionStaysUnreadWithoutDisplayingMessages(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	c.LoadDesktopUnread()
	c.InstallNotifications()
	c.SetThreads([]model.Thread{{ID: 1, ServerID: "session", Title: "完成后保留待读", Busy: true, HistoryLoaded: true}})
	app.SelectThread(c.ThreadWithID(1))
	c.Update(1, func(t *model.Thread) { t.Busy, t.CompletedAtMs = false, 100 })
	// Sidebar-only frames do not prove that the result has been displayed.
	for i := 0; i < 3; i++ {
		app.MarkRequestedThreadRead()
	}
	tt := ui.NewTester(app.SidebarView, 260, 750)
	tt.Frame()
	if !c.DesktopThreadUnread(c.Current()) || !tt.HasText("Completed") {
		t.Fatal("completion vanished before the user chose to view it")
	}
	if _, ok := tt.Find("Unread: 完成后保留待读"); !ok {
		t.Fatal("the finished conversation should retain its unread dot")
	}
	if err := tt.Click("完成后保留待读"); err != nil {
		t.Fatal(err)
	}
	app.MarkRequestedThreadRead()
	tt.Frame()
	if c.DesktopThreadUnread(c.Current()) || tt.HasText("Completed") {
		t.Fatalf("explicitly viewing the completed result should clear unread: unread=%v busy=%v loading=%v status=%q group=(busy=%v rev=%d completed=%d) revision=%d", c.DesktopUnread, c.Current().Busy, c.Current().Loading, c.Current().Status, app.Groups.Busy, app.Groups.Revision, app.Groups.CompletedAt, c.Revision())
	}
}

func TestDesktopOpenCompletionBecomesReadAfterDisplayingLatest(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.LoadDesktopUnread()
	c.InstallNotifications()
	c.SetThreads([]model.Thread{{ID: 1, ServerID: "session", Title: "当前对话", Busy: true, HistoryLoaded: true,
		Messages: []model.Message{{ID: 10, Role: "user", Content: "请求"}, {ID: 11, Role: "assistant", Content: "回复"}}}})
	app.SelectThread(c.ThreadWithID(1))
	tt.Frame()
	c.Update(1, func(t *model.Thread) { t.Busy, t.CompletedAtMs = false, 100 })
	// The previous frame still showed a running turn.
	app.MarkDisplayedThreadRead()
	if !c.DesktopThreadUnread(c.Current()) {
		t.Fatalf("completion was acknowledged before its finished frame: unread=%v busy=%v loading=%v status=%q group=(busy=%v rev=%d completed=%d) revision=%d", c.DesktopUnread, c.Current().Busy, c.Current().Loading, c.Current().Status, app.Groups.Busy, app.Groups.Revision, app.Groups.CompletedAt, c.Revision())
	}
	tt.Frame()
	if !app.ListFor(1).AtEnd() {
		t.Fatal("the completed result is not on screen")
	}
	// An unfocused/headless window cannot acknowledge it merely by repainting.
	app.MarkVisibleThreadRead()
	if !c.DesktopThreadUnread(c.Current()) {
		t.Fatal("a background window acknowledged the completion")
	}
	// Exercise the displayed-content check after the window focus guard.
	app.MarkDisplayedThreadRead()
	tt.Frame()
	if c.DesktopThreadUnread(c.Current()) || tt.HasText("Completed") {
		t.Fatal("the result already displayed at the end stayed unread")
	}
	if _, ok := tt.Find("Unread: 当前对话"); ok {
		t.Fatal("the viewed conversation still has a green unread dot")
	}
}

func TestDesktopDisplayedReadWaitsForLatestAndVisibleConversation(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.LoadDesktopUnread()
	c.SetThreads([]model.Thread{{ID: 1, ServerID: "session", HistoryLoaded: true, CompletedAtMs: 100, Messages: scrollTestMessages()}})
	c.SetActive(1)
	key := appmodel.DesktopUnreadKey(c.Current())
	c.DesktopUnread[key] = 100
	tt.Frame()
	list := app.ListFor(1)
	list.ScrollTo(10, style.Center)
	tt.Frame()
	app.MarkDisplayedThreadRead()
	if list.AtEnd() || !c.DesktopThreadUnread(c.Current()) {
		t.Fatal("reading older messages acknowledged an unseen latest result")
	}
	list.ScrollToEnd()
	tt.Frame()
	for _, hidden := range []string{"settings", "switcher", "shortcuts", "command-palette", "project-dialog", "mobile"} {
		app.Section = ""
		app.Switcher.Open, app.ShortcutsOpen, app.ProjectDialog, app.Mobile = false, false, false, false
		app.CommandPalette.Open = false
		switch hidden {
		case "settings":
			app.Section = "Settings"
		case "switcher":
			app.Switcher.Open = true
		case "shortcuts":
			app.ShortcutsOpen = true
		case "command-palette":
			app.CommandPalette.Open = true
		case "project-dialog":
			app.ProjectDialog = true
		case "mobile":
			app.Mobile = true
		}
		app.MarkDisplayedThreadRead()
		if !c.DesktopThreadUnread(c.Current()) {
			t.Fatalf("hidden conversation acknowledged by %s", hidden)
		}
	}
	app.Mobile = false
	// Metadata can publish before the new message contents arrive.
	c.DesktopUnread[key] = 200
	app.MarkDisplayedThreadRead()
	if !c.DesktopThreadUnread(c.Current()) {
		t.Fatal("an older displayed result acknowledged a newer completion")
	}
	c.Update(1, func(t *model.Thread) { t.CompletedAtMs = 200 })
	app.MarkDisplayedThreadRead()
	if !c.DesktopThreadUnread(c.Current()) {
		t.Fatalf("new completion metadata was acknowledged before rendering: unread=%v busy=%v loading=%v status=%q group=(busy=%v rev=%d completed=%d) revision=%d", c.DesktopUnread, c.Current().Busy, c.Current().Loading, c.Current().Status, app.Groups.Busy, app.Groups.Revision, app.Groups.CompletedAt, c.Revision())
	}
	tt.Frame()
	app.MarkDisplayedThreadRead()
	if c.DesktopThreadUnread(c.Current()) {
		t.Fatal("reading the latest completed result did not clear unread")
	}
}

func TestDesktopReadIntentWaitsForHistoryAndKeepsNewerCompletion(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	c.LoadDesktopUnread()
	c.InstallNotifications()
	c.SetThreads([]model.Thread{{ID: 1, ServerID: "session", CompletedAtMs: 100}})
	c.SetActive(1)
	c.DesktopUnread[appmodel.DesktopUnreadKey(c.Current())] = 100
	app.SelectThread(c.Current())
	app.MarkRequestedThreadRead()
	if !c.DesktopThreadUnread(c.Current()) {
		t.Fatal("history must arrive before acknowledging a selected result")
	}
	c.Update(1, func(t *model.Thread) { t.HistoryLoaded = true })
	app.Section = "Settings"
	app.MarkRequestedThreadRead()
	if !c.DesktopThreadUnread(c.Current()) {
		t.Fatal("a settings page should not acknowledge hidden conversation content")
	}
	app.Section = ""
	app.MarkRequestedThreadRead()
	if c.DesktopThreadUnread(c.Current()) {
		t.Fatal("loaded history was not acknowledged after selection")
	}
	c.Update(1, func(t *model.Thread) { t.Busy = true })
	c.Update(1, func(t *model.Thread) { t.Busy, t.CompletedAtMs = false, 200 })
	app.RequestDesktopRead(c.Current())
	c.Update(1, func(t *model.Thread) { t.Busy = true })
	c.Update(1, func(t *model.Thread) { t.Busy, t.CompletedAtMs = false, 300 })
	app.MarkRequestedThreadRead()
	if !c.DesktopThreadUnread(c.Current()) {
		t.Fatal("an earlier selection acknowledged a result that completed later")
	}
}

func TestSidebarDeduplicatesRunningIndicators(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	c.SetProjects([]projectmodel.Project{{Name: "miya", Path: c.Cwd}})
	app.ExpandedProject = c.Cwd
	c.SetThreads([]model.Thread{
		{ID: 1, Title: "当前运行对话", Busy: true, LastActivityAt: 20},
		{ID: 2, Title: "后台运行对话", Busy: true, LastActivityAt: 10},
	})
	c.SetActive(1)

	tt := ui.NewTester(app.SidebarView, 260, 800)
	defer tt.Close()
	tt.Frame()
	tt.Advance(time.Second)

	// "In progress" rows never duplicate the running dot, and the currently
	// selected conversation omits its project-row running dot. Only the
	// background running conversation in Projects keeps a single dot.
	inProgress, ok := tt.Find("In progress")
	if !ok {
		t.Fatalf("missing In progress heading: %v", tt.Texts())
	}
	projects, ok := tt.Find("Projects")
	if !ok {
		t.Fatalf("missing Projects heading: %v", tt.Texts())
	}
	workingRect, ok := tt.Find(appmodel.Tr("Working…"))
	if !ok {
		t.Fatalf("expected single background running dot in Projects: %v", tt.Texts())
	}
	if workingRect.Y <= projects.Y || workingRect.Y <= inProgress.Y {
		t.Fatalf("running dot should appear only under Projects for background thread, got Y=%.1f (In progress Y=%.1f, Projects Y=%.1f)", workingRect.Y, inProgress.Y, projects.Y)
	}

	// When only the selected thread is running, the sidebar shows zero running dots.
	c.SetThreads([]model.Thread{{ID: 1, Title: "当前运行对话", Busy: true, LastActivityAt: 20}})
	c.SetActive(1)
	tt.Frame()
	tt.Advance(time.Second)
	if tt.HasText(appmodel.Tr("Working…")) {
		t.Fatalf("selected running conversation should not show redundant sidebar running dots: %v", tt.Texts())
	}
}

func TestRunningIndicatorSnapshots(t *testing.T) {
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

	app, tt := testApp(t)
	tt.SetScale(2)
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	c := app.C.(*controller.Controller)
	c.SetReady(true)
	c.SetStatus("")
	c.SetProjects([]projectmodel.Project{{Name: "miya", Path: c.Cwd}, {Name: "other-app", Path: "/tmp/other-app"}})
	app.ProjectName = "miya"
	app.ExpandedProject = c.Cwd
	now := time.Now()
	c.SetThreads([]model.Thread{
		{
			ID: 1, Agent: appmodel.AgentCodex, ServerID: "s1", Title: "提交推送当前所有",
			Busy: true, HistoryLoaded: true, Loaded: true,
			StartedAtMs: now.Add(-3*time.Minute - 22*time.Second).UnixMilli(), LastOutputAtMs: now.UnixMilli(),
			Messages: []model.Message{
				{ID: 1, Role: "user", Content: "ci 失败了"},
				{ID: 2, Role: "assistant", Content: "我会查刚推送的提交在哪一步失败，先复现问题，再做最小修复并推送。", Status: "completed"},
				{ID: 3, Role: "tool", Kind: "tool", Status: "completed", StartedAtMs: now.Add(-140 * time.Second).UnixMilli(), CompletedAtMs: now.Add(-100 * time.Second).UnixMilli(), Presentation: &model.MessagePresentation{Title: "编辑 internal/chat/presentation/activity_icon.go", Action: "edit", Icon: "edit"}},
				{ID: 4, Role: "tool", Kind: "tool", Status: "inProgress", StartedAtMs: now.Add(-90 * time.Second).UnixMilli(), Presentation: &model.MessagePresentation{Title: "go test ./...", Action: "execute", Icon: "terminal-2"}},
				{ID: 5, Role: "assistant", Content: "原先失败的检查和新增回归测试都通过了，继续跑全量测试和竞态检测。", Status: "completed"},
				{ID: 6, Role: "tool", Kind: "tool", Status: "inProgress", StartedAtMs: now.Add(-73 * time.Second).UnixMilli(), Presentation: &model.MessagePresentation{Title: `正在运行 /bin/zsh -lc "sed -n '470,506p' internal/automation/runner.go"`, Action: "execute", Icon: "terminal-2"}},
			},
		},
		{ID: 2, Agent: appmodel.AgentClaude, Title: "后台同步运行中的任务", Busy: true, StartedAtMs: now.Add(-45 * time.Second).UnixMilli()},
		{ID: 3, Agent: appmodel.AgentCodex, Title: "已完成的常规对话"},
	})
	c.SetActive(1)
	app.Refresh()
	tt.Frame()
	tt.Advance(time.Second)
	save("desktop-running-light.png", tt)

	app.Appearance = "dark"
	app.Refresh()
	tt.Advance(time.Second)
	save("desktop-running-dark.png", tt)
}
