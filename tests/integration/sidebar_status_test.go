package integration

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	projectmodel "miya/internal/project/model"
	svcproto "miya/internal/service/protocol"
)

func TestUnavailableProjectKeepsCurrentHistory(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	current := c.Cwd
	missing := filepath.Join(t.TempDir(), "missing")
	c.SetProjects([]projectmodel.Project{{Name: "demo", Path: current}, {Name: "missing project", Path: missing}})
	c.SetThreads([]model.Thread{{ID: 1, Title: "Current conversation"}})
	tt := ui.NewTester(app.Render, 1180, 820)

	if err := tt.Click("missing project"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if c.Cwd != current || app.ExpandedProject != current || c.HistoryStatus() != "" ||
		!tt.HasText("Current conversation") || tt.HasText("History unavailable") {
		t.Fatalf("failed project selection disturbed current history: %v", tt.Texts())
	}
	if !strings.Contains(app.Notice, missing) || !tt.HasText("Project selection failed") {
		t.Fatalf("missing project selection notice: %q", app.Notice)
	}
}

func TestCollapsedProjectShowsRunningConversation(t *testing.T) {
	app, _ := testApp(t)
	app.ExpandedProject = ""
	app.C.(*controller.Controller).SetThreads([]model.Thread{{ID: 1, Busy: true}})
	tt := ui.NewTester(app.SidebarView, 260, 750)
	tt.Frame()
	if _, ok := tt.Find("Project activity: demo"); !ok {
		t.Fatal("project run status should stay visible outside hover")
	}
	project, _ := tt.Find("demo")
	tt.MoveTo(ui.Point{X: project.X + 4, Y: project.Y + project.H/2})
	if _, ok := tt.Find("Project activity: demo"); ok {
		t.Fatal("project actions should replace run status on hover")
	}
	app.ExpandedProject = app.Workspace
	tt.Frame()
	if _, ok := tt.Find("Project activity: demo"); ok {
		t.Fatal("expanded projects show status on the individual conversation")
	}
	app.ExpandedProject = ""
	app.C.(*controller.Controller).SetThreads([]model.Thread{{ID: 1}})
	tt.Frame()
	if _, ok := tt.Find("Project activity: demo"); ok {
		t.Fatal("a finished conversation should restore the collapse arrow")
	}
}

func TestProjectMenuStaysOpenWhenPointerLeavesRow(t *testing.T) {
	for _, action := range []string{"Archive project", "Delete project"} {
		t.Run(action, func(t *testing.T) {
			app, tt := testApp(t)
			project, ok := tt.Find("demo")
			if !ok {
				t.Fatal("project row is missing")
			}
			tt.MoveTo(ui.Point{X: project.X + project.W/2, Y: project.Y + project.H/2})
			if err := tt.Click("Project actions"); err != nil {
				t.Fatal(err)
			}
			item, ok := tt.Find(action)
			if !ok {
				t.Fatalf("project menu is missing %q", action)
			}
			tt.MoveTo(ui.Point{X: item.X + item.W/2, Y: item.Y + item.H/2})
			if err := tt.Click(action); err != nil {
				t.Fatal(err)
			}
			if len(app.C.State().Projects()) != 0 {
				t.Fatalf("%q did not remove the project from the sidebar", action)
			}
		})
	}
}

func TestProjectRunningStateReachesServiceWindow(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	c.SetProjects([]projectmodel.Project{{Name: "demo", Path: c.Cwd}, {Name: "background", Path: "/background"}})
	c.ProjectCache = map[string][]model.Thread{"/background": {{ID: 2, Agent: appmodel.AgentClaude, Busy: true}}}
	c.SetThreads([]model.Thread{{ID: 1, Busy: true, Loading: true}})
	mirror := controller.NewMirrorController()
	t.Cleanup(mirror.Cancel)
	apply := func() {
		t.Helper()
		data, err := json.Marshal(c.SnapshotState())
		if err != nil {
			t.Fatal(err)
		}
		var state svcproto.State
		if err := json.Unmarshal(data, &state); err != nil {
			t.Fatal(err)
		}
		mirror.ApplyState(state)
	}
	apply()
	if !mirror.ProjectBusy("/background") || mirror.ProjectBusy(c.Cwd) {
		t.Fatal("background runs should reach the window; loading history should not count as running")
	}
	c.ProjectCache["/background"][0].Busy = false
	apply()
	if mirror.ProjectBusy("/background") {
		t.Fatal("the window should clear status after the background run finishes")
	}
}
