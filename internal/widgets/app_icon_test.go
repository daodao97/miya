package widgets

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestAppIconsParseCleanly(t *testing.T) {
	ids := AppIconIDs()
	if len(ids) == 0 {
		t.Fatal("expected embedded app icons")
	}
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			if !HasAppIcon(id) {
				t.Fatalf("HasAppIcon(%q) = false", id)
			}
			svg := appSVG(id)
			if svg == nil {
				t.Fatalf("appSVG(%q) = nil", id)
			}
			if unsupported := svg.Unsupported(); len(unsupported) > 0 {
				t.Fatalf("app icon %q uses unsupported SVG features: %v", id, unsupported)
			}
			img := svg.Image(32, 32, nil)
			nonZero := 0
			for i := 3; i < len(img.Pix); i += 4 {
				if img.Pix[i] > 0 {
					nonZero++
				}
			}
			if nonZero == 0 {
				t.Fatalf("app icon %q rendered empty image", id)
			}
		})
	}
	if HasAppIcon("") || HasAppIcon("nonexistent-app") {
		t.Fatal("expected unknown app IDs to return false")
	}
	if !HasAppIcon("codex") || !HasAppIcon("claude-code") {
		t.Fatal("expected built-in agent IDs to be recognized")
	}
	// Smoke test rendering inside a real ui.Tester tree.
	tt := ui.NewTester(func() {
		ui.Row().Children(func() {
			for _, id := range ids {
				if !AppIcon(id, 15) {
					t.Errorf("AppIcon(%q) returned false", id)
				}
			}
		})
	}, 480, 64)
	defer tt.Close()
	tt.Frame()
}

func TestTablerIconsParseCleanly(t *testing.T) {
	entries, err := icons.ReadDir("assets/icons")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".svg") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".svg")
		t.Run(name, func(t *testing.T) {
			svg := IconSVG(name)
			if svg == nil {
				t.Fatalf("IconSVG(%q) = nil", name)
			}
			if unsupported := svg.Unsupported(); len(unsupported) > 0 {
				t.Fatalf("icon %q uses unsupported SVG features: %v", name, unsupported)
			}
			img := svg.Image(32, 32, nil)
			nonZero := 0
			for i := 3; i < len(img.Pix); i += 4 {
				if img.Pix[i] > 0 {
					nonZero++
				}
			}
			if nonZero == 0 {
				t.Fatalf("icon %q rendered empty image", name)
			}
		})
	}
}

// MIYA_SNAPSHOT=/tmp/miya-snap go test ./internal/widgets -run TestAppIconsSnapshot
func TestAppIconsSnapshot(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ids := AppIconIDs()
	t.Cleanup(func() { ApplyDesktopPalette(false) })
	sampleRows := []struct {
		app, icon, title string
	}{
		{"", "bulb", "已思考 2s"},
		{"git", "terminal-2", "ls -la && git status -s"},
		{"", "search", "find . -maxdepth 4 -not -path '*/*/*' -o -path './.codex*'"},
		{"", "file-code", "File .codex/config.toml"},
		{"shell", "terminal-2", "zsh -ic 'if [ -n \"$FOCUSBI_TOKEN\" ]; then ..."},
		{"python", "terminal-2", "zsh -ic 'python3 - << \"EOF\"..."},
		{"", "book", "Resource miya://openui/guide"},
		{"", "edit", "File ../../../scratch/focusbi.py"},
		{"", "messages", "MCP Tool list_threads"},
		{"", "robot", "MCP Tool miya_read (list_bots)"},
		{"", "brain", "MCP Tool miya_read (search_memory)"},
		{"", "eye", "MCP Tool miya_read"},
		{"", "message-circle", "MCP Tool read_thread"},
		{"", "plug", "MCP Tool custom_action"},
		{"github", "plug", "MCP Tool github/list_pull_requests"},
	}
	for _, theme := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(Canvas), style.Padding(16), style.Gap(12)).Children(func() {
				// Realistic expanded activity list preview.
				ui.Column().Style(style.Width(style.Fill), style.Gap(4), style.Padding(4, 0, 4, 12), style.BorderColor(Line), style.BorderWidth(0, 0, 0, 1)).Children(func() {
					for i, row := range sampleRows {
						ui.Row().Key(i).Style(style.Width(style.Fill), style.Height(24), style.Align(style.Center), style.Gap(8)).Children(func() {
							if row.app != "" {
								AppIcon(row.app, 14)
							} else {
								Icon(row.icon, 14, Muted)
							}
							ui.Text(row.title).Style(style.Grow(1), style.FontSize(12), style.TextColor(Muted), style.SingleLine(true), style.Ellipsis("…"))
							Icon("chevron-down", 13, Muted)
						})
					}
				})
				ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
					for _, id := range ids {
						ui.Row().Key(id).Style(style.Width(116), style.Height(26), style.Align(style.Center), style.Gap(6), style.Padding(0, 6), style.Radius(6), style.Background(Subtle)).Children(func() {
							AppIcon(id, 15)
							ui.Text(id).Style(style.FontSize(12), style.TextColor(Ink))
						})
					}
				})
			})
		}, 620, 790)
		tt.SetScale(2)
		tt.SetDark(theme.dark)
		tt.Frame()
		f, err := os.Create(filepath.Join(dir, "app-icons-"+theme.name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
		tt.Close()
	}
}
