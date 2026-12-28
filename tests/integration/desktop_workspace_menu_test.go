//go:build !windows

package integration

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/remote"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
	desktopui "miya/internal/ui"
	"miya/internal/widgets"
	"miya/locales"
)

func workspaceMenuWindow(t *testing.T, active int) (*desktopui.App, *ui.Tester, *testDispatch) {
	t.Helper()
	app, hub, dispatch := desktopWorkspaceFixture(t)
	for _, name := range []string{"mac-mini", "mbp-home"} {
		if _, err := hub.Store.Remember(testDesktopLink(), name); err != nil {
			t.Fatal(err)
		}
	}
	hub.Store.Active = hub.Store.Items[active].ID
	hub.CheckComputer = func(_ context.Context, link string) workspaces.ComputerCheck {
		only := remote.IsAgentOnlyLink(link)
		return workspaces.ComputerCheck{WorkspaceOK: !only, AgentOnly: only, CatalogOK: true, Agents: []string{model.AgentCodex, model.AgentClaude, catalog.Pi}}
	}
	hub.Connect = func(context.Context, workspaces.Workspace) (*svcclient.Client, svcproto.State, error) {
		return nil, svcproto.State{}, errors.New("unexpected connection")
	}
	v := ui.NewTester(app.Render, 1180, 820)
	t.Cleanup(v.Close)
	v.Advance(time.Second)
	return app, v, dispatch
}

func workspaceClick(t *testing.T, v *ui.Tester, label string) {
	t.Helper()
	if err := v.Click(label); err != nil {
		t.Fatalf("click %q: %v, visible %q", label, err, v.Texts())
	}
	v.Advance(time.Second)
}

func TestDesktopComputerRename(t *testing.T) {
	app, v, _ := workspaceMenuWindow(t, 0)
	hub := app.WorkspaceHub
	original := hub.Store.Clone()
	c := app.C.(*controller.Controller)
	remote := original.Items[2]
	c.SelectPairedAgent(model.AgentDevice{ID: remote.ID, Name: remote.Name}, svcproto.AgentOption{Agent: model.AgentCodex, ProfileID: "home", ProfileName: "Studio"})
	c.RememberDraft("keep this draft")
	v.Advance(time.Second)
	if !v.HasExactText("Run agent on mbp-home") {
		t.Fatal("initial agent computer not visible", v.Texts())
	}
	workspaceClick(t, v, "Switch workspace")
	if local, ok := v.AccessByRole(ui.RoleMenuItemRadio, "This computer"); !ok || !local.Checked {
		t.Fatal("this computer is not marked as the current workspace")
	}
	if _, ok := v.Find("More · This computer"); ok || v.HasExactText("Local") || v.HasText("Rename workspace") {
		t.Fatal("local or duplicate rename menu present")
	}
	workspaceClick(t, v, "Manage paired computers…")
	workspaceClick(t, v, "mbp-home")
	if hub.Busy || hub.Open || v.HasText("Remote desktop") {
		t.Fatal("actions for a different computer tried to switch the workspace")
	}
	workspaceClick(t, v, "Rename computer")
	if hub.Open || !v.Focused("Computer name") || v.HasText("Connection code") {
		t.Fatal("wrong workspace dialog", v.Texts())
	}
	if field, ok := v.AccessByRole(ui.RoleTextField, "Computer name"); !ok || field.Value != "mbp-home" {
		t.Fatalf("wrong computer in dialog: %q", field.Value)
	}
	v.Key(ui.Cmd, ui.KeyA)
	v.Type("   ")
	if save, ok := v.AccessNamed("Save"); !ok || !save.Disabled {
		t.Fatal("blank name can be saved")
	}
	v.Type("Home study  ")
	workspaceClick(t, v, "Save")
	workspaceClick(t, v, "Close paired computers")
	saved, err := workspaces.Load()
	if err != nil || len(saved.Items) != 3 || saved.Items[1] != original.Items[1] || saved.Items[2].Name != "Home study" || saved.Items[2].ID != original.Items[2].ID || saved.Items[2].Link != original.Items[2].Link {
		t.Fatalf("rename was not persisted for the correct computer: %v", err)
	}
	if hub.Open || hub.Busy || hub.Active != app || saved.Active != workspaces.Local || c.Draft() != "keep this draft" {
		t.Fatal("rename changed the active workspace or its draft")
	}
	if d := c.CurrentAgentDevice(); d.ID != remote.ID || d.ProfileID != "home" || !v.HasExactText("Run agent on Home study") {
		t.Fatal("paired agent lost its selection or still shows the previous alias", v.Texts())
	}
	workspaceClick(t, v, "Switch workspace")
	if !v.HasExactText("Home study") || v.HasExactText("mbp-home") {
		t.Fatal("menu still shows the old name", v.Texts())
	}
}

func TestDesktopWorkspaceMenuLongList(t *testing.T) {
	app, v, _ := workspaceMenuWindow(t, 0)
	v.Resize(780, 580)
	hub := app.WorkspaceHub
	for i := range 20 {
		if _, err := hub.Store.Remember(testDesktopLink(), fmt.Sprintf("Studio-%02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	workspaceClick(t, v, "Switch workspace")
	if first, ok := v.AccessNamed("Studio-19"); !ok || !first.Offscreen {
		t.Fatal("the workspace list should scroll within the menu")
	}
	v.Key(0, ui.KeyEnd)
	v.Key(0, ui.KeyUp)
	v.Advance(time.Second)
	row, ok := v.AccessNamed("Studio-19")
	if !ok || !row.Focused || row.Offscreen || row.Bounds.H < 24 {
		t.Fatalf("keyboard navigation did not reveal the last computer: %+v", row.Bounds)
	}
	if manage, ok := v.AccessNamed("Manage paired computers…"); !ok || manage.Offscreen || manage.Bounds.Y < row.Bounds.Y+row.Bounds.H {
		t.Fatal("the footer should be visible outside the scrollable list")
	}
	workspaceClick(t, v, "Manage paired computers…")
	if err := v.Focus("mac-mini"); err != nil {
		t.Fatal(err)
	}
	v.Key(0, ui.KeyEnd)
	v.Advance(time.Second)
	if row, ok := v.AccessByRole(ui.RoleRadio, "Studio-19"); !ok || !row.Checked || row.Offscreen {
		t.Fatalf("last computer did not scroll into view: %+v", row)
	}
	workspaceClick(t, v, "Rename computer")
	if field, ok := v.AccessByRole(ui.RoleTextField, "Computer name"); !ok || field.Value != "Studio-19" {
		t.Fatal("the scrolled actions targeted another computer")
	}
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Second)
	if v.HasText("Computer name") || hub.Open || hub.Busy || hub.Store.Active != workspaces.Local {
		t.Fatal("dismissing rename changed the local workspace")
	}
}

func TestDesktopWorkspaceMenuKeyboard(t *testing.T) {
	app, v, _ := workspaceMenuWindow(t, 1)
	if err := v.Focus("Switch workspace"); err != nil {
		t.Fatal(err)
	}
	v.Key(0, ui.KeyDown)
	v.Advance(time.Second)
	if action, ok := v.AccessNamed("Remote desktop"); !ok || !action.Disabled {
		t.Fatal("a disconnected workspace must retain its disabled desktop action")
	}
	v.Key(0, ui.KeyEnd)
	v.Key(0, ui.KeyEnter)
	v.Advance(time.Second)
	if row, ok := v.AccessByRole(ui.RoleRadio, "mac-mini"); !ok || !row.Checked {
		t.Fatal("manager did not select the current remote", v.Texts())
	}
	if err := v.Focus("mac-mini"); err != nil {
		t.Fatal(err)
	}
	v.Key(0, ui.KeyDown)
	v.Advance(time.Second)
	if row, ok := v.AccessByRole(ui.RoleRadio, "mbp-home"); !ok || !row.Checked {
		t.Fatal("keyboard did not select the next paired computer")
	}
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Second)
	if v.HasText("Paired computers") || app.WorkspaceHub.Open || app.WorkspaceHub.Busy || app.WorkspaceHub.Store.Active != app.WorkspaceHub.Store.Items[1].ID {
		t.Fatal("Escape did not dismiss the manager without switching")
	}
}

func TestDesktopWorkspaceMenuSelectAndCancel(t *testing.T) {
	app, v, _ := workspaceMenuWindow(t, 0)
	hub := app.WorkspaceHub
	started := make(chan string, 1)
	stopped := make(chan struct{})
	hub.Connect = func(ctx context.Context, w workspaces.Workspace) (*svcclient.Client, svcproto.State, error) {
		started <- w.ID
		<-ctx.Done()
		close(stopped)
		return nil, svcproto.State{}, ctx.Err()
	}
	workspaceClick(t, v, "Switch workspace")
	workspaceClick(t, v, "mac-mini")
	select {
	case id := <-started:
		if id != hub.Store.Items[1].ID || !hub.Busy || hub.Open || !v.HasText("Connecting to mac-mini") {
			t.Fatal("the workspace row did not start the requested connection", v.Texts())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("selecting the name did not start a connection")
	}
	workspaceClick(t, v, "Cancel connection")
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("cancelling the connection did not stop the request")
	}
	if hub.Busy || hub.Store.Active != workspaces.Local || v.HasText("Connecting to mac-mini") {
		t.Fatal("cancellation did not restore the local workspace")
	}
}

func TestDesktopWorkspaceMenuSnapshot(t *testing.T) {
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
			app, v, dispatch := workspaceMenuWindow(t, 0)
			app.Appearance = theme
			v.Resize(1180, 820)
			v.SetScale(2)
			v.SetLocale("zh-Hans")
			app.Refresh()
			v.Advance(time.Second)
			capture := func(name string, width int) {
				screen := v.Image()
				trigger, ok := v.Find("切换工作空间")
				if !ok {
					t.Fatal("missing workspace switcher")
				}
				left := int(trigger.X) - 35
				area := image.Rect(2*left, screen.Bounds().Max.Y-2*252, 2*(left+width), screen.Bounds().Max.Y)
				f, err := os.Create(filepath.Join(dir, name+"-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := png.Encode(f, screen.SubImage(area)); err != nil {
					t.Fatal(err)
				}
			}
			workspaceClick(t, v, "切换工作空间")
			if err := v.Hover("mac-mini"); err != nil {
				t.Fatal(err)
			}
			v.Advance(250 * time.Millisecond)
			capture("workspace", 420)
			workspaceClick(t, v, "管理配对电脑…")
			workspaceClick(t, v, "mbp-home")
			checked := func() {
				t.Helper()
				for until := time.Now().Add(2 * time.Second); time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
					dispatch.drain()
					v.Advance(100 * time.Millisecond)
					if v.HasText(locales.T("Service ready")) {
						return
					}
				}
				t.Fatal("no completed check", v.Texts())
			}
			center := func(name string) {
				screen := v.Image()
				b := screen.Bounds()
				x, y := b.Dx()/2, b.Dy()/2
				f, err := os.Create(filepath.Join(dir, name+"-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := png.Encode(f, screen.SubImage(image.Rect(x-630, y-375, x+630, y+375))); err != nil {
					t.Fatal(err)
				}
			}
			checked()
			center("computers")
			workspaceClick(t, v, "重命名电脑")
			center("computer-rename")
			workspaceClick(t, v, "取消")
			workspaceClick(t, v, "移除配对…")
			center("computer-remove")
			workspaceClick(t, v, "取消")
			workspaceClick(t, v, "添加电脑")
			center("computer-add")
			v.Type("Mac Studio")
			workspaceClick(t, v, "连接码")
			v.Type(testDesktopLink() + "&scope=agent")
			workspaceClick(t, v, "配对")
			checked()
			if !v.HasText("仅共享 Agent") {
				t.Fatal("missing grant", v.Texts())
			}
			center("computer-agent")
			workspaceClick(t, v, "关闭配对电脑")
			hub := app.WorkspaceHub
			hub.Store.Items[1].Name = "mac-mini-" + strings.Repeat("设计室", 7)
			hub.Store.Active = hub.Store.Items[1].ID
			app.Refresh()
			v.Advance(time.Second)
			workspaceClick(t, v, "切换工作空间")
			capture("workspace-current", 420)
			workspaceClick(t, v, "管理配对电脑…")
			checked()
			center("computer-long")
			workspaceClick(t, v, "关闭配对电脑")
			v.SetLocale("en")
			app.Refresh()
			v.Advance(time.Second)
			workspaceClick(t, v, "Switch workspace")
			workspaceClick(t, v, "Manage paired computers…")
			workspaceClick(t, v, "mbp-home")
			checked()
			center("computer-english")
		})
	}
}

func TestDesktopComputerMobilePairingScreen(t *testing.T) {
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false); locales.SetCurrent("en") })
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			phone := multiDesktopApp(t)
			v := ui.NewTester(phone.ViewRoot, 390, 844)
			defer v.Close()
			v.SetLocale("zh-Hans")
			v.SetDark(theme == "dark")
			setSafeInsets(v, safeInsets{Top: 59, Bottom: 34})
			v.Advance(time.Second)
			if !v.HasText("允许远程工作区") {
				t.Fatal("phone showed the old pairing path", v.Texts())
			}
			phone.Connect(testDesktopLink() + "&scope=agent")
			phone.Refresh()
			v.Advance(time.Second)
			if !v.HasText("仅共享 Agent") || phone.Link != "" {
				t.Fatal("phone did not explain the scope", v.Texts())
			}
			saveMobileNativeSnapshot(t, v, "pairing-mobile-"+theme)
		})
	}
}

func TestDesktopComputerScopePersistence(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	full := testDesktopLink()
	agent := testDesktopLink() + "&scope=agent"
	if err := workspaces.SaveRemoteServer(full); err != nil {
		t.Fatal(err)
	}
	if err := workspaces.SaveRemoteServer(agent); err != nil {
		t.Fatal(err)
	}
	saved, err := workspaces.Load()
	if err != nil || len(saved.Items) != 3 || saved.Current().Link != full || !saved.Items[2].AgentOnly() {
		t.Fatal("agent-only pairing replaced the current workspace", err)
	}
	saved.Active = saved.Items[2].ID
	if err := saved.Save(); err != nil {
		t.Fatal(err)
	}
	if workspaces.RemoteServerLink() != "" {
		t.Fatal("startup opened an agent-only computer as a workspace")
	}
	mobile := multiDesktopApp(t)
	mobile.Connect(agent)
	if len(mobile.Desktops.Items) != 0 || mobile.Link != "" {
		t.Fatal("phone stored an agent-only desktop")
	}
	if _, err := remote.ParseLink(agent + "&scope=unknown"); err == nil {
		t.Fatal("conflicting scopes accepted")
	}
}
