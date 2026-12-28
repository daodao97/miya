package desktopui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/tailscale/tailcat"

	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
	"miya/internal/widgets"
	"miya/locales"
)

type sharingHost struct {
	Host
	status svcproto.PhoneStatus
	action string
}

func (h *sharingHost) PhoneControls() (svcproto.PhoneStatus, func(string), bool) {
	return h.status, func(action string) { h.action = action }, true
}

func shareCodes() (string, string) {
	a, b := tailcat.NewPrivateKey(), tailcat.NewPrivateKey()
	a.Public.RegionID, b.Public.RegionID = 1, 1
	return remote.AgentLink(a.Public.Addr()), remote.Link(b.Public.Addr())
}

func sharingWindow(t *testing.T) (*App, *sharingHost, *ui.Tester) {
	t.Helper()
	app, _, v, _ := pairedUI(t)
	h := &sharingHost{Host: app.C, status: svcproto.PhoneStatus{AgentSharingSupported: true}}
	app.C = h
	app.Section, app.SettingsTab = "Settings", PhoneSettingsTab
	app.Refresh()
	v.Advance(time.Second)
	return app, h, v
}

func TestSharingScope(t *testing.T) {
	app, h, v := sharingWindow(t)
	agent, full := shareCodes()
	click := func(label, action string) {
		t.Helper()
		h.action = ""
		deviceClick(t, v, tr(label))
		if h.action != action {
			t.Fatalf("%q: got %q instead of %q", label, h.action, action)
		}
	}
	if v.HasText(tr("Generate workspace code")) {
		t.Fatal("first-time sharing defaulted to full workspace access")
	}
	click("Generate agent code", "agent-start")
	h.status.AgentBusy, h.status.AgentEnabled = true, true
	h.status.Enabled, h.status.Link = true, full
	app.Refresh()
	v.Advance(time.Second)
	if v.HasText(tr("Copy connection code")) || v.HasText(tr("Copy agent code")) || !v.HasText(tr("Generating connection code…")) {
		t.Fatal("agent start displayed the existing full code", v.Texts())
	}
	h.status.AgentBusy, h.status.AgentLink = false, agent
	app.Refresh()
	v.Advance(time.Second)
	click("Copy agent code", "")
	if v.Clipboard() != agent {
		t.Fatal("wrong code for agent grant")
	}
	click("Reset code", "agent-reset")
	click("Stop sharing", "agent-stop")
	click("Allow remote workspace", "")
	click("Copy connection code", "")
	if v.Clipboard() != full {
		t.Fatal("wrong code for full grant")
	}
	click("Reset code", "reset")
	click("Stop sharing", "stop")
	h.status.Enabled, h.status.Link = false, ""
	app.Refresh()
	v.Advance(time.Second)
	click("Generate workspace code", "start")
	click("Share agents only", "")
	h.status.AgentLink = full
	app.Refresh()
	v.Advance(time.Second)
	if v.HasText(tr("Copy agent code")) || v.HasText(tr("Copy connection code")) {
		t.Fatal("mismatched grant offered for copying")
	}
	h.status = svcproto.PhoneStatus{Enabled: true, Link: full}
	app.Refresh()
	v.Advance(time.Second)
	if v.HasText(tr("Share agents only")) || v.HasText(tr("Copy agent code")) {
		t.Fatal("legacy service offered agent-only pairing")
	}
	click("Copy connection code", "")
	if v.Clipboard() != full {
		t.Fatal("legacy full code changed")
	}
}

func TestSharingScopeSnapshot(t *testing.T) {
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
			app, h, v := sharingWindow(t)
			app.Appearance = theme
			v.SetLocale("zh-Hans")
			v.Resize(1080, 810)
			v.SetScale(1)
			shot := func(page string) {
				t.Helper()
				app.Refresh()
				v.Advance(time.Second)
				f, err := os.Create(filepath.Join(dir, "sharing-"+page+"-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := png.Encode(f, v.Image()); err != nil {
					t.Fatal(err)
				}
			}
			shot("new")
			h.status.AgentLink, h.status.Link = shareCodes()
			h.status.AgentEnabled, h.status.Enabled = true, true
			shot("agent")
			deviceClick(t, v, tr("Allow remote workspace"))
			shot("workspace")
		})
	}
}
