package integration

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	desktopui "miya/internal/ui"
	"miya/internal/widgets"
)

// MIYA_SNAPSHOT=dir go test ./tests/integration -run TestSettingsSnapshot
// writes every settings page, light and dark, in a tall window to look at.
func TestSettingsSnapshot(t *testing.T) {
	tabs := []struct {
		tab  int
		name string
	}{
		{desktopui.GeneralSettingsTab, "general"},
		{desktopui.AgentsSettingsTab, "agents"},
		{desktopui.AccountSettingsTab, "account"},
		{desktopui.UsageSettingsTab, "usage"},
		{desktopui.PhoneSettingsTab, "phone"},
		{desktopui.MemorySettingsTab, "memory"},
		{desktopui.ExtensionsSettingsTab, "extensions"},
		{desktopui.AdvancedSettingsTab, "advanced"},
	}
	for _, appearance := range []string{"light", "dark"} {
		app, tt := testApp(t)
		t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
		app.Appearance = appearance
		app.Section = "Settings"
		tt.Resize(1180, 1700)
		for _, item := range tabs {
			app.SettingsTab = item.tab
			app.Refresh()
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			saveReconnectSnapshot(t, tt, fmt.Sprintf("settings-%s-%s", item.name, appearance))
		}
	}
}

func TestSettingsToolbarStaysVisibleAndTracksKeyboard(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			app, tt := testApp(t)
			t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
			app.Sidebar = false
			app.Appearance, app.Section = appearance, "Settings"
			tt.Resize(560, 420)
			app.Refresh()
			tt.Frame()
			tt.Advance(time.Second)
			tab, ok := tt.Find("General")
			if !ok || !tt.Checked("General") {
				t.Fatal("general tab not selected")
			}
			previous, ok := tt.Find("Interface language")
			if !ok {
				t.Fatal("missing first setting")
			}
			tt.Scroll(ui.Point{X: 280, Y: 285}, 0, 460)
			tt.Advance(time.Second)
			if now, found := tt.Find("Interface language"); found && now.Y >= previous.Y {
				t.Fatalf("pane did not scroll: %v -> %v", previous, now)
			}
			if now, found := tt.Find("General"); !found || tab != now {
				t.Fatalf("toolbar moved: %v -> %v", tab, now)
			}
			if err := tt.Focus("General"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyRight)
			tt.Advance(time.Second)
			if !tt.Checked("Agents") || app.SettingsTab != desktopui.AgentsSettingsTab {
				t.Fatalf("arrow did not select Agents: %d", app.SettingsTab)
			}
			saveReconnectSnapshot(t, tt, "settings-keyboard-"+appearance)
			tt.Key(0, ui.KeyHome)
			tt.Advance(time.Second)
			if !tt.Checked("General") || app.SettingsTab != desktopui.GeneralSettingsTab {
				t.Fatal("Home did not select General")
			}
			if now, found := tt.Find("Interface language"); !found || now.Y != previous.Y {
				t.Fatalf("pane kept previous tab offset: %v -> %v", previous, now)
			}
			saveReconnectSnapshot(t, tt, "settings-compact-"+appearance)
		})
	}
}
