package integration

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/permissionflow"

	"miya/internal/controller"
	"miya/internal/desktop"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/widgets"
)

func TestRemoteControlSettingsChecksServicePermissions(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) { checkServicePermissions(t, theme) })
	}
}

func checkServicePermissions(t *testing.T, theme string) {
	app, tt := testApp(t)
	defer tt.Close()
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	app.Appearance = theme
	tt.SetDark(theme == "dark")
	d := &testDispatch{}
	c := app.C.(*controller.Controller)
	c.Run = d.push
	conn, peer := net.Pipe()
	client := svcclient.NewClient(conn)
	t.Cleanup(func() { client.Close(); peer.Close() })
	c.Remote = client
	go func() {
		defer peer.Close()
		decode, encode := json.NewDecoder(peer), json.NewEncoder(peer)
		permissions := desktop.Permissions{
			Supported:       true,
			ScreenRecording: permissionflow.Denied,
			Accessibility:   permissionflow.Granted,
		}
		for {
			var req svcproto.Request
			if decode.Decode(&req) != nil {
				return
			}
			reply := map[string]any{"id": req.ID}
			if req.Op == desktop.PermissionStatusOp {
				reply["result"] = permissions
				if permissions.ScreenRecording == permissionflow.Denied {
					permissions.ScreenRecording = permissionflow.Granted
				} else if permissions.Accessibility == permissionflow.Granted {
					permissions.Accessibility = permissionflow.Denied
				} else {
					permissions.Accessibility = permissionflow.Granted
				}
			}
			if encode.Encode(reply) != nil {
				return
			}
		}
	}()

	app.Section = "Settings"
	app.Refresh()
	tt.Frame()
	if err := tt.Click("Connections"); err != nil {
		t.Fatal(err)
	}
	waitForStatus := func(want string, unwanted string) {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			d.drain()
			tt.Frame()
			if tt.HasText(want) && (unwanted == "" || !tt.HasText(unwanted)) {
				return
			}
		}
		t.Fatalf("expected %q without %q, got %q", want, unwanted, tt.Texts())
	}
	waitForStatus("Not granted", "")
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"Screen Recording", "Accessibility", "Granted"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in %q", want, tt.Texts())
		}
	}
	if theme == "light" {
		saveReconnectSnapshot(t, tt, "settings-remote-control")
	}
	if err := tt.Click("Check again"); err != nil {
		t.Fatal(err)
	}
	waitForStatus("Granted", "Not granted")
	granted := 0
	for _, label := range tt.Texts() {
		if label == "Granted" {
			granted++
		}
	}
	if granted != 2 || tt.HasText("Open System Settings") {
		t.Fatalf("expected both service grants without a settings prompt: %q", tt.Texts())
	}
	saveReconnectSnapshot(t, tt, "settings-remote-granted-"+theme)
	if err := tt.Click("General"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Connections"); err != nil {
		t.Fatal(err)
	}
	waitForStatus("Not granted", "Granted · restart required")
	tt.Advance(3 * time.Second)
	waitForStatus("Granted", "Not granted")
	client.Close()
	waitForStatus("Background service disconnected", "Granted")
}
