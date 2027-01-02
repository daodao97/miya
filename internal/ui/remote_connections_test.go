package desktopui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/controller"
	svcproto "miya/internal/service/protocol"
	"miya/locales"
)

func TestRemoteConnectionsSettingsShowsActiveAndHistory(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := controller.NewMirrorController()
	defer c.Cancel()
	app := NewChatAppWithController(c)

	now := time.Now().UnixMilli()
	agentLink, wsLink := shareCodes()

	h := &sharingHost{
		Host: app.C,
		status: svcproto.PhoneStatus{
			AgentSharingSupported: true,
			AgentEnabled:          true,
			AgentLink:             agentLink,
			Enabled:               true,
			Link:                  wsLink,
			Peers:                 1,
			ActiveConnections: []svcproto.RemoteConnection{
				{
					ID:          "conn-agent-1",
					ClientID:    "mac-air",
					Name:        "MacBook-Air",
					Kind:        "desktop",
					Scope:       "agent",
					OS:          "darwin",
					Transport:   "tailcat",
					Activity:    "claude",
					ConnectedAt: now - 3*60*1000,
					LastSeenAt:  now,
				},
				{
					ID:          "conn-phone-1",
					ClientID:    "ddphone-id",
					Name:        "ddphone",
					Kind:        "phone",
					Scope:       "workspace",
					OS:          "ios",
					Transport:   "lan",
					RemoteAddr:  "192.168.1.24",
					Activity:    "remote-desktop",
					ConnectedAt: now - 15*60*1000,
					LastSeenAt:  now,
				},
			},
			ConnectionHistory: []svcproto.RemoteHistoryEntry{
				{
					Key:              "agent|id:mac-air",
					ClientID:         "mac-air",
					Name:             "MacBook-Air",
					Kind:             "desktop",
					Scope:            "agent",
					OS:               "darwin",
					Transport:        "tailcat",
					Agents:           []string{"claude", "codex"},
					Connections:      5,
					FirstConnectedAt: now - 2*24*3600*1000,
					LastConnectedAt:  now - 2*60*1000,
					LastDurationSec:  240,
				},
				{
					Key:              "workspace|id:ddphone-id",
					ClientID:         "ddphone-id",
					Name:             "ddphone",
					Kind:             "phone",
					Scope:            "workspace",
					OS:               "ios",
					Transport:        "lan",
					RemoteAddr:       "192.168.1.24",
					Connections:      12,
					FirstConnectedAt: now - 5*24*3600*1000,
					LastConnectedAt:  now - 25*60*1000,
					LastDurationSec:  1680,
				},
			},
		},
	}
	app.C = h
	app.Section = "Settings"
	app.SettingsTab = remoteControlSettingsTab

	var confirmTitle string
	app.confirmPrompt = func(title, _ string, _ string, onConfirm func()) {
		confirmTitle = title
		onConfirm()
	}

	tt := ui.NewTester(app.renderWorkspace, 780, 920)
	defer tt.Close()
	tt.Frame()

	for _, want := range []string{
		"Connected now",
		"Connection history",
		"MacBook-Air",
		"ddphone",
		"Agents only",
		"Workspace",
		"Running Claude Code",
		"Used Claude Code, Codex",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in remote connections settings, got %v", want, tt.Texts())
		}
	}

	// Capture Light + Dark snapshots in zh-Hans when MIYA_SNAPSHOT is set.
	if dir := os.Getenv("MIYA_SNAPSHOT"); dir != "" {
		locales.SetCurrent("zh-Hans")
		defer locales.SetCurrent("en")
		for _, tc := range []struct {
			name string
			dark bool
		}{
			{"remote-connections-light.png", false},
			{"remote-connections-dark.png", true},
		} {
			app.Appearance = map[bool]string{false: "light", true: "dark"}[tc.dark]
			app.themed = false
			tt.SetDark(tc.dark)
			app.Bump()
			tt.Frame()
			f, err := os.Create(filepath.Join(dir, tc.name))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
			_ = f.Close()
		}
		locales.SetCurrent("en")
		app.Appearance = "light"
		app.themed = false
		tt.SetDark(false)
		app.Bump()
		tt.Frame()
	}

	// Clicking Disconnect dispatches disconnect:<id>.
	if err := tt.Click("Disconnect"); err != nil {
		t.Fatalf("click Disconnect: %v", err)
	}
	if h.action != "disconnect:conn-agent-1" {
		t.Fatalf("expected disconnect:conn-agent-1 action, got %q", h.action)
	}

	// Clicking Clear history prompts confirmation and dispatches clear-history.
	if err := tt.Click("Clear history"); err != nil {
		t.Fatalf("click Clear history: %v", err)
	}
	if confirmTitle != "Clear connection history" {
		t.Fatalf("expected confirmation prompt, got %q", confirmTitle)
	}
	if h.action != "clear-history" {
		t.Fatalf("expected clear-history action, got %q", h.action)
	}
}
