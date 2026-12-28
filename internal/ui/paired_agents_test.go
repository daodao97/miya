package desktopui

import (
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"miya/internal/agent"
	"miya/internal/chat/model"
	"miya/internal/controller"
	projectmodel "miya/internal/project/model"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
	"miya/internal/widgets"
	"miya/locales"
)

func pairedUI(t *testing.T) (*App, *controller.Controller, *ui.Tester, <-chan func()) {
	t.Helper()
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	app, view := motionApp(t)
	t.Cleanup(view.Close)
	c := app.C.(*controller.Controller)
	c.ApplyState(svcproto.State{Cwd: "/projects/Studio", Projects: []projectmodel.Project{{Name: "Studio", Path: "/projects/Studio"}}, AgentAccounts: map[string]bool{}})
	app.ProjectName, app.ProjectPath, app.Workspace = "Studio", c.Cwd, c.Cwd
	m := app.EnsureDesktopWorkspaces()
	m.Store = workspaces.Defaults()
	m.Store.Items = append(m.Store.Items, workspaces.Workspace{ID: "remote-desktop", Name: "Mac mini", Link: "test-link"})
	dispatch := make(chan func(), 20)
	c.Run = func(fn func()) { dispatch <- fn }
	app.agentDevice.lookup = func(ctx context.Context, link string) ([]svcproto.AgentOption, error) {
		if link != "test-link" {
			return nil, errors.New("unexpected link")
		}
		return []svcproto.AgentOption{
			{Agent: model.AgentCodex, ProfileID: "dev", ProfileName: "Studio", Model: "gpt-5.4", Effort: "high", Models: []agent.ModelOption{{Value: "gpt-5.4", Label: "GPT-5.4", Efforts: []string{"low", "high"}}, {Value: "gpt-5.4-mini", Label: "GPT-5.4 mini", Efforts: []string{"low"}, DefaultEffort: "low"}}},
			{Agent: model.AgentClaude, ProfileID: "other", ProfileName: "Personal"},
		}, nil
	}
	app.Refresh()
	view.Advance(time.Second)
	return app, c, view, dispatch
}

func deviceClick(t *testing.T, v *ui.Tester, name string) {
	t.Helper()
	if err := v.Click(name); err != nil {
		t.Fatalf("%s: %v, %q", name, err, v.Texts())
	}
	v.Advance(time.Second)
}
func deviceLoaded(t *testing.T, v *ui.Tester, events <-chan func()) {
	t.Helper()
	select {
	case f := <-events:
		f()
	case <-time.After(3 * time.Second):
		t.Fatal("no catalog response")
	}
	v.Advance(time.Second)
}

func TestAgentDeviceSelection(t *testing.T) {
	app, c, view, events := pairedUI(t)
	if c.CurrentAgent() != "" {
		t.Fatal("expected no local agent")
	}
	deviceClick(t, view, tr("Agent computer"))
	deviceClick(t, view, "Mac mini")
	deviceLoaded(t, view, events)
	deviceClick(t, view, "Codex · Studio")
	if app.agentDevice.open || view.HasText("Claude Code · Personal") {
		t.Fatal("account selection left its popover open")
	}
	if c.CurrentAgentDevice().ID != "remote-desktop" || c.CurrentAgent() != model.AgentCodex || !c.BackendReady() || !view.HasText("GPT-5.4") {
		t.Fatalf("paired controls missing %q, %v", view.Texts(), c.CurrentAgentDevice())
	}
	deviceClick(t, view, "GPT-5.4")
	deviceClick(t, view, "GPT-5.4 mini")
	if c.CurrentAgentControls().Effort() != "low" || c.CurrentAgentControls().Model() != "gpt-5.4-mini" {
		t.Fatal("wrong paired settings")
	}
	if len(app.CommandChoices("mention")) != 1 || len(app.CommandChoices("fork")) != 0 || len(app.CommandChoices("permissions")) != 0 {
		t.Fatal("paired command menu does not match the available actions")
	}
	c.RememberDraft("/fork")
	app.SendDraft(false)
	if c.Draft() != "/fork" || app.Notice == "" {
		t.Fatal("native command was not blocked")
	}
	deviceClick(t, view, tr("Agent computer"))
	deviceClick(t, view, tr("This computer"))
	if c.CurrentAgentDevice().ID != "" || c.CurrentAgent() != "" {
		t.Fatal("return to local agent failed")
	}
}

func TestAgentDeviceIgnoresLateResponse(t *testing.T) {
	app, c, v, events := pairedUI(t)
	deviceClick(t, v, tr("Agent computer"))
	deviceClick(t, v, "Mac mini")
	app.closeMenus()
	v.Advance(time.Second)
	deviceLoaded(t, v, events)
	if app.agentDevice.open || len(app.agentDevice.options) != 0 || c.CurrentAgentDevice().ID != "" {
		t.Fatal("late result changed selection")
	}
}

func TestAgentDeviceRefreshAfterDisconnect(t *testing.T) {
	offline := tr("Cannot reach the agent computer. Check that it is online and paired, then retry.")
	update := tr("The remote Miya service needs an update to run paired agents. If Miya is already up to date, retry once background tasks finish.")
	for _, tc := range []struct{ name, failure, message string }{
		{"offline", "private dial details", offline},
		{"old handshake", `unknown operation "agentHello"`, update},
		{"old catalog", `unknown operation "agentCatalog"`, update},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, c, v, events := pairedUI(t)
			lookup := app.agentDevice.lookup
			app.agentDevice.lookup = func(context.Context, string) ([]svcproto.AgentOption, error) {
				return nil, errors.New(tc.failure)
			}
			deviceClick(t, v, tr("Agent computer"))
			deviceClick(t, v, "Mac mini")
			deviceLoaded(t, v, events)
			if c.CurrentAgentDevice().ID != "" || !v.HasText(tr("Retry")) || !v.HasText(tc.message) || v.HasText(tc.failure) {
				t.Fatalf("wrong failure state: %q", v.Texts())
			}
			app.agentDevice.lookup = lookup
			deviceClick(t, v, tr("Retry"))
			deviceLoaded(t, v, events)
			deviceClick(t, v, "Claude Code · Personal")
			if c.CurrentAgentDevice().ProfileID != "other" || c.CurrentAgent() != model.AgentClaude {
				t.Fatalf("wrong account after retry: %+v", c.CurrentAgentDevice())
			}
		})
	}
}

func TestAgentDeviceSnapshot(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false); locales.SetCurrent("en") })
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, c, v, events := pairedUI(t)
			app.Appearance = theme
			v.SetLocale("zh-Hans")
			app.Refresh()
			v.Advance(time.Second)
			capture := func(page string) {
				f, err := os.Create(filepath.Join(dir, "paired-"+page+"-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(f, v.Image())
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			deviceClick(t, v, tr("Agent computer"))
			capture("devices")
			lookup := app.agentDevice.lookup
			app.agentDevice.lookup = func(context.Context, string) ([]svcproto.AgentOption, error) {
				return nil, errors.New(`unknown operation "agentHello"`)
			}
			deviceClick(t, v, "Mac mini")
			deviceLoaded(t, v, events)
			capture("service-update")
			app.agentDevice.lookup = lookup
			deviceClick(t, v, tr("Retry"))
			deviceLoaded(t, v, events)
			capture("accounts")
			deviceClick(t, v, "Codex · Studio")
			capture("selected")
			th := model.Thread{ID: 6, Agent: c.CurrentAgent(), ProfileID: c.CurrentProfileID(), AgentDevice: c.CurrentAgentDevice(), AgentConfig: model.AgentConfig{Set: true, Model: "gpt-5.4", Effort: "high"}, Title: "检查本机项目", Busy: true, HistoryLoaded: true,
				Messages: []model.Message{{ID: 7, Role: "user", Content: "在项目里运行测试，检查最近的修改。"}, {ID: 8, Role: "assistant", Content: "我先运行项目测试。"}}}
			c.SetThreads([]model.Thread{th})
			c.SetActive(th.ID)
			c.AskUser(th, tr("Run this command on the project computer? It can access files outside the project."), "Mac mini · /projects/Studio\ngo test ./...")
			app.Refresh()
			v.Advance(time.Second)
			capture("review")
			c.Remote = svcclient.NewDetachedClient()
			t.Cleanup(c.Remote.Close)
			c.Mirror.Phone = svcproto.PhoneStatus{Link: "miya://connect?preview"}
			app.Section, app.SettingsTab = "Settings", PhoneSettingsTab
			app.Refresh()
			v.Advance(time.Second)
			if !v.HasText(tr("Copy connection code")) {
				t.Fatalf("pairing controls not shown: %q", v.Texts())
			}
			capture("pairing")
		})
	}
}
