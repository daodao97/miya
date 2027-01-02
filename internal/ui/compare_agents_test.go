package desktopui

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	tokenusage "miya/internal/chat/usage"
	"miya/internal/widgets"
)

func TestCompareAgentsDialogAndMultiTokenSearchJump(t *testing.T) {
	app, cc, view := localTestApp(t)
	cc.SetThreads([]model.Thread{{
		ID:            11,
		ServerID:      "sess-11",
		Agent:         appmodel.AgentCodex,
		Title:         "API latency audit",
		Project:       cc.State().Cwd,
		HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "Inspect redis connection pool"},
			{ID: 2, Role: "assistant", Content: "Observed intermittent read timeout under heavy load."},
		},
	}})
	cc.SetActive(11)
	app.Refresh()
	view.Frame()

	// Multi-token search across separate messages in the same thread must match.
	matches := switcherMatches(cc.ThreadRefProjects(), "redis timeout")
	if len(matches) != 1 || matches[0].Ref.ID != 11 {
		t.Fatalf("multi-token search expected thread 11, got %+v", matches)
	}
	if !strings.Contains(strings.ToLower(matches[0].Snippet), "timeout") {
		t.Fatalf("expected snippet anchored around longest token 'timeout', got %q", matches[0].Snippet)
	}

	// FindQueryInThread opens the in-conversation find bar for the target thread.
	app.FindQueryInThread(11, "timeout")
	view.Frame()
	if !app.Finding() {
		t.Fatal("FindQueryInThread did not open in-conversation find bar")
	}

	// Compare agents dialog snapshot (light + dark) when 2+ agents are available.
	if len(cc.AvailableAgents()) >= 2 {
		app.OpenCompareAgents()
		view.Frame()
		if !app.CompareDialog.Open {
			t.Fatal("OpenCompareAgents did not open dialog")
		}
		if snapDir := os.Getenv("MIYA_SNAPSHOT"); snapDir != "" {
			_ = os.MkdirAll(snapDir, 0o755)
			for _, dark := range []bool{false, true} {
				app.Dark = dark
				if dark {
					app.Appearance = "dark"
				} else {
					app.Appearance = "light"
				}
				app.ApplyAppearance()
				snap := ui.NewTesterWith(func() {
					ui.Current().SetTheme(widgets.ApplyDesktopPalette(dark))
					app.renderWorkspace()
				}, 1080, 720, ui.TesterOptions{Dark: dark})
				snap.Frame()
				name := "compare-agents-dialog-light.png"
				if dark {
					name = "compare-agents-dialog-dark.png"
				}
				if f, err := os.Create(filepath.Join(snapDir, name)); err == nil {
					_ = png.Encode(f, snap.Image())
					_ = f.Close()
				}
				snap.Close()
			}
			app.Appearance = "light"
			app.ApplyAppearance()
		}
	}
	_ = widgets.AppTheme()
}

func TestComposerContextMeterAndContinueInFreshThread(t *testing.T) {
	app, cc, view := localTestApp(t)
	win := 200000
	cached := 120000
	cc.SetThreads([]model.Thread{{
		ID:            21,
		ServerID:      "sess-21",
		Agent:         appmodel.AgentCodex,
		Title:         "/Users/daodao/work/github/bihu/wild/api.go investigate memory",
		Project:       cc.State().Cwd,
		HistoryLoaded: true,
		Usage: &tokenusage.Usage{
			Last:               tokenusage.Breakdown{TotalTokens: 164000, CachedInputTokens: &cached},
			Total:              tokenusage.Breakdown{TotalTokens: 320000},
			ModelContextWindow: &win,
		},
	}})
	cc.SetActive(21)
	app.Refresh()
	view.Frame()

	// Cleaned path title appears instead of raw /Users/daodao/... path.
	if !view.HasText("wild/api.go · investigate memory") {
		t.Fatalf("expected cleaned path title, got texts: %q", view.Texts())
	}
	// Context meter displays 82%.
	if !view.HasText("82%") {
		t.Fatalf("expected 82%% context meter in composer, got texts: %q", view.Texts())
	}

	app.ContinueInFreshThread()
	view.Frame()
	if cc.Current().ID != 0 {
		t.Fatalf("ContinueInFreshThread did not start a fresh conversation: id=%d", cc.Current().ID)
	}
	if draft := cc.State().Draft(); !strings.Contains(draft, "wild/api.go · investigate memory") {
		t.Fatalf("continuation draft missing cleaned reference title: %q", draft)
	}
}
