package integration

import (
	"fmt"
	"testing"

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
			tt.Frame()
			saveReconnectSnapshot(t, tt, fmt.Sprintf("settings-%s-%s", item.name, appearance))
		}
	}
}
