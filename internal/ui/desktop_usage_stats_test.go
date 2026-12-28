package desktopui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/controller"
	svcclient "miya/internal/service/client"
	"miya/internal/usagestats"
)

func usageStatsTestLog(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv("MIYA_ISOLATED_DIR", root)
	for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "ANTIGRAVITY_GEMINI_DIR"} {
		t.Setenv(key, "")
	}
	dir := filepath.Join(root, ".codex", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "session.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"token_usage_record","payload":{"model":"gpt-5.4","usage":{"input_tokens":1200,"output_tokens":60}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Deliver one result at a time so the test can inspect a frame before the
// refresh completes, independently of disk speed.
func usageStatsTestApp(t *testing.T) (*App, func()) {
	t.Helper()
	c := controller.NewMirrorController()
	t.Cleanup(c.Cancel)
	results := make(chan func(), 4)
	c.Run = func(f func()) { results <- f }
	return NewChatAppWithController(c), func() {
		t.Helper()
		select {
		case apply := <-results:
			apply()
		case <-time.After(3 * time.Second):
			t.Fatal("usage statistics did not finish loading")
		}
	}
}

func TestUsageStatsReadyOnOpenAndVisibleDuringRefresh(t *testing.T) {
	path := usageStatsTestLog(t)
	first, apply := usageStatsTestApp(t)
	first.preloadUsageStats()
	apply()
	if first.UsageStats.Report == nil || len(first.UsageStats.Report.Buckets) != 1 {
		t.Fatal("first launch did not build the local report")
	}

	// Simulate a relaunch after the logs changed. Before any new scan, the
	// window should restore the persisted totals, not an empty loading card.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	app, apply := usageStatsTestApp(t)
	app.preloadUsageStats()
	apply()
	st := app.UsageStats
	if st.Report == nil || !st.LoadedAt.Equal(first.UsageStats.Report.GeneratedAt) {
		t.Fatal("startup did not restore the original scan timestamp")
	}
	app.openSettings(UsageSettingsTab)
	if st.Busy {
		t.Fatal("opening a fresh report started another scan")
	}
	view := ui.NewTester(app.EnsureDesktopWorkspaces().settingsWindowView, 780, 900)
	t.Cleanup(view.Close)
	checkVisible := func() {
		t.Helper()
		if !view.HasText("Total tokens") || !view.HasText("Activity heatmap") || view.HasText("Scanning agent session logs…") {
			t.Fatalf("cached report not visible: %q", view.Texts())
		}
	}
	checkVisible()

	st.LoadedAt = time.Now().Add(-2 * time.Minute)
	app.openSettings(UsageSettingsTab)
	view.Frame()
	checkVisible()
	if !st.Busy {
		t.Fatal("stale report was not refreshed")
	}
	gen := st.generation
	app.ensureUsageStatsLoaded(false)
	if st.generation != gen {
		t.Fatal("opened a second scan during refresh")
	}
	if err := view.Click("7 days"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	checkVisible()
	apply()
	view.Frame()
	if st.Busy || st.Range != usagestats.Range7Days || !view.HasText("No token usage recorded yet.") {
		t.Fatalf("refresh lost the filter or retained stale data: %q", view.Texts())
	}
	if err := view.Click("Refresh"); err != nil {
		t.Fatal(err)
	}
	if !st.Busy || st.Report == nil {
		t.Fatal("manual refresh should bypass the freshness check and keep the existing report")
	}
	apply()
}

func TestUsageStatsRemoteDoesNotLoadLocalReport(t *testing.T) {
	usageStatsTestLog(t)
	usagestats.ScanLocal(t.Context())
	app, apply := usageStatsTestApp(t)
	c := app.C.(*controller.Controller)
	c.Mirror.RemoteHost = true
	c.Remote = svcclient.NewClosedClient()
	app.preloadUsageStats()
	if app.UsageStats != nil {
		t.Fatal("local preload ran for a remote workspace")
	}
	app.openSettings(UsageSettingsTab)
	apply()
	if st := app.UsageStats; st.Report != nil || st.Busy || st.Err == "" {
		t.Fatal("unavailable server must not fall back to local statistics")
	}
}
