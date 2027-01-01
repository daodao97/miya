package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/cliupdate"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	desktopui "miya/internal/ui"
	"miya/internal/widgets"
)

func TestAtMentionIndexesProjectFilesAndRefreshes(t *testing.T) {
	app, tt := testApp(t)
	defer tt.Close()
	c := app.C.(*controller.Controller)
	c.SetReady(true)

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.Cwd = root
	app.Refresh()
	tt.Advance(50 * time.Millisecond)

	// Drive the composer completion through the same edit hook typing uses.
	tt.Focus("Message Claude")
	tt.Type("@READ")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(100 * time.Millisecond)
		if tt.HasText("README.md") {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("@ file mention stayed stuck and never refreshed README.md: texts=%v", tt.Texts())
}

func TestComposerPlaceholderUpdatesAfterTurnCompletes(t *testing.T) {
	app, tt := testApp(t)
	defer tt.Close()
	c := app.C.(*controller.Controller)
	c.SetReady(true)
	c.SetThreads([]model.Thread{{
		ID:            1,
		Agent:         appmodel.AgentClaude,
		ServerID:      "s1",
		Title:         "Busy test",
		Busy:          true,
		HistoryLoaded: true,
		Messages:      []model.Message{{ID: 1, Role: "user", Content: "hi"}},
	}})
	c.SetActive(1)
	app.Refresh()
	tt.Advance(100 * time.Millisecond)

	// Verify busy placeholder is active while running.
	if !hasPlaceholderSubstring(tt, "Enter to queue") {
		t.Fatalf("expected busy placeholder while turn running, texts=%v", tt.Texts())
	}

	// Complete the turn: placeholder must revert to idle prompt.
	c.SetThreads([]model.Thread{{
		ID:            1,
		Agent:         appmodel.AgentClaude,
		ServerID:      "s1",
		Title:         "Busy test",
		Busy:          false,
		HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "hi"},
			{ID: 2, Role: "assistant", Content: "done", Status: "completed"},
		},
	}})
	c.SetActive(1)
	app.Refresh()
	tt.Advance(100 * time.Millisecond)

	if hasPlaceholderSubstring(tt, "Enter to queue") {
		t.Fatalf("busy placeholder stuck after turn completed: texts=%v", tt.Texts())
	}
}

func hasPlaceholderSubstring(tt *ui.Tester, sub string) bool {
	for _, info := range tt.AccessAll() {
		if strings.Contains(info.Placeholder, sub) {
			return true
		}
	}
	return false
}

func TestRightPanelTabBarScrollsActiveTabIntoView(t *testing.T) {
	app, tt := testApp(t)
	defer tt.Close()
	c := app.C.(*controller.Controller)
	c.SetReady(true)
	tt.Resize(1040, 760)
	app.Refresh()
	tt.Advance(100 * time.Millisecond)

	// Open the right panel and add multiple tabs to force horizontal overflow.
	if err := tt.Click("Show right panel"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("Files"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	for _, kind := range []string{"Git", "Browser", "Background tasks"} {
		if err := tt.Click("Add panel tab"); err != nil {
			t.Fatalf("open add-surface menu before %s: %v", kind, err)
		}
		tt.Advance(80 * time.Millisecond)
		if err := tt.Click(kind); err != nil {
			t.Fatalf("add %s tab: %v", kind, err)
		}
		tt.Advance(150 * time.Millisecond)
	}

	bar, ok := tt.Find("Right panel tabs")
	if !ok {
		t.Fatal("missing Right panel tabs scrollport")
	}
	activeTab, ok := tt.Find("Background tasks")
	if !ok {
		t.Fatal("missing Background tasks tab")
	}
	if activeTab.X < bar.X-1 || activeTab.X+activeTab.W > bar.X+bar.W+2 {
		t.Fatalf("active tab %v clipped outside tab bar %v", activeTab, bar)
	}
}

func TestWindowsAgentEnvironmentSnapshot(t *testing.T) {
	defer widgets.ApplyDesktopPalette(false)
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, _ := testApp(t)
			h := &updateSettingsHost{
				Host:        app.C,
				environment: cliupdate.Environment{Platform: "windows"},
				info: map[string]cliupdate.Info{
					"codex":       {Version: "1.2.3"},
					"pi":          {Install: true, Command: "irm https://pi.dev/install.ps1 | iex"},
					"antigravity": {Install: true, Command: "irm https://antigravity.google/cli/install.ps1 | iex"},
				},
			}
			app.C = h
			app.Appearance = theme
			app.SettingsTab = desktopui.AgentsSettingsTab
			app.Section = "Settings"
			tt := ui.NewTester(app.Render, 1020, 840)
			defer tt.Close()
			tt.SetDark(theme == "dark")
			app.Refresh()
			tt.Advance(250 * time.Millisecond)

			if !tt.HasText("Run agents in WSL") {
				t.Fatalf("missing visible Run agents in WSL label: %v", tt.Texts())
			}
			saveReconnectSnapshot(t, tt, "windows-agent-env-"+theme)
		})
	}
}
