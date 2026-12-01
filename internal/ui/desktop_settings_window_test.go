package desktopui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"miya/internal/controller"
	"miya/internal/selfupdate"
	svcclient "miya/internal/service/client"
	"miya/internal/service/workspaces"
)

func TestSettingsWindowOffersRemoteUpdateFromDetachedWorkspace(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	opener := settingsWindowOpener
	settingsWindowOpener = func(*App) {}
	t.Cleanup(func() { settingsWindowOpener = opener })

	local := controller.NewMirrorController()
	remote := controller.NewMirrorController()
	t.Cleanup(local.Cancel)
	t.Cleanup(remote.Cancel)
	remote.Mirror.RemoteHost = true
	remote.Remote = svcclient.NewClosedClient()
	localApp := NewChatAppWithController(local)
	remoteApp := NewChatAppWithController(remote)
	remoteApp.MiyaUpdate.Status = selfupdate.Status{Supported: true, Current: "1.0.0", Latest: "1.1.0", Phase: "available"}

	store := workspaces.Defaults()
	store.Items = append(store.Items, workspaces.Workspace{ID: "remote", Name: "Remote Mac"})
	hub := &DesktopWorkspaces{
		Active:   localApp,
		Store:    store,
		Sessions: map[string]*App{workspaces.Local: localApp, "remote": remoteApp},
		windows:  []*workspaceWindow{{id: "remote"}},
	}
	localApp.WorkspaceHub, remoteApp.WorkspaceHub = hub, hub

	localApp.openSettings(GeneralSettingsTab)
	view := ui.NewTester(hub.settingsWindowView, 780, 900)
	if view.HasText("Miya on this workspace") {
		t.Fatal("local settings show a remote update group")
	}
	remoteApp.openSettings(GeneralSettingsTab)
	view.Frame()
	for _, want := range []string{"Settings · Remote Mac", "Miya on this workspace", "Upgrade target"} {
		if !view.HasText(want) {
			t.Fatalf("remote settings are missing %q", want)
		}
	}
	localApp.openSettings(GeneralSettingsTab)
	view.Frame()
	if view.HasText("Miya on this workspace") {
		t.Fatal("reopening settings from the main window kept the detached workspace")
	}
}
