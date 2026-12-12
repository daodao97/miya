package desktopui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/agent/extensions"
	"miya/internal/controller"
	"miya/internal/widgets"
)

func TestExtensionSettings(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			app, _ := motionApp(t)
			home := os.Getenv("HOME")
			t.Setenv("USERPROFILE", home)
			for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "ANTIGRAVITY_GEMINI_DIR"} {
				t.Setenv(key, "")
			}
			write := func(path, data string) {
				path = filepath.Join(home, path)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write(".local/bin/cua-driver", "")
			t.Setenv("PATH", filepath.Join(home, ".local/bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
			write(".codex/config.toml", "[mcp_servers.cua-driver]\ncommand='cua-driver'\nargs=['mcp']\n")
			write(".pi/agent/mcp.json", `{"mcpServers":{"docs":{"url":"https://example.org/mcp"}}}`)
			write(".codex/skills/project-icon/SKILL.md", "test")
			write(".claude/skills/project-icon/SKILL.md", "test")
			write(".pi/agent/skills/pi-ultimate-setup/SKILL.md", "test")
			write(".gemini/config/skills/cua-driver/SKILL.md", "test")
			write(".agents/skills/shared-notes/SKILL.md", "shared")
			cc := app.C.(*controller.Controller)
			callbacks := make(chan func(), 8)
			cc.Run = func(fn func()) { callbacks <- fn }
			app.Appearance = appearance
			t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
			hub := app.EnsureDesktopWorkspaces()
			app.SettingsTab = ExtensionsSettingsTab
			tt := ui.NewTester(hub.settingsWindowView, 780, 700)
			tt.Advance(time.Second)
			for _, name := range []string{"MCP servers", "Cua Driver", "Skills", "project-icon", "Pi", "Claude Code", "Antigravity"} {
				if !tt.HasText(name) {
					t.Fatalf("missing %s in %v", name, tt.Texts())
				}
			}
			if dir := os.Getenv("MIYA_SNAPSHOT"); dir != "" {
				for _, width := range []float32{780, 560} {
					if width == 560 {
						tt.SetLocale("zh-Hans")
						app.Bump()
					}
					tt.Resize(width, 760)
					tt.Advance(time.Second)
					suffix := ""
					if width == 560 {
						suffix = "-compact"
					}
					f, err := os.Create(filepath.Join(dir, "extensions-"+appearance+suffix+".png"))
					if err != nil {
						t.Fatal(err)
					}
					if err := png.Encode(f, tt.Image()); err != nil {
						t.Fatal(err)
					}
					f.Close()
				}
				tt.SetLocale("en")
				app.Bump()
				tt.Resize(780, 700)
				tt.Advance(time.Second)
			}
			checkBox := func(label string, checked bool) {
				t.Helper()
				box, ok := tt.AccessByRole(ui.RoleCheckBox, label)
				if !ok || box.Checked != checked {
					t.Fatalf("checkbox %q missing or incorrect, want checked=%t", label, checked)
				}
			}
			checkBox("MCP servers · Cua Driver · Pi", false)
			checkBox("Skills · project-icon · Antigravity", false)
			for _, label := range []string{"MCP servers · Cua Driver · Codex", "Skills · project-icon · Claude Code"} {
				checkBox(label, true)
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				select {
				case fn := <-callbacks:
					fn()
				case <-time.After(3 * time.Second):
					t.Fatal("checkbox update did not finish")
				}
				tt.Advance(time.Second)
				if app.extensions.message != "" {
					t.Fatal(app.extensions.message)
				}
				checkBox(label, false)
			}
			const shared = "Skills · shared-notes · Pi"
			if err := tt.Click(shared); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if !tt.HasText("Confirm") {
				t.Fatal("no shared folder confirmation")
			}
			if err := tt.Click("Cancel"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if tt.HasText("Confirm") {
				t.Fatal("confirmation still showing")
			}
			checkBox(shared, true)
			if err := tt.Click(shared); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if err := tt.Click("Confirm"); err != nil {
				t.Fatal(err)
			}
			select {
			case fn := <-callbacks:
				fn()
			case <-time.After(3 * time.Second):
				t.Fatal("confirmation did not finish")
			}
			tt.Advance(time.Second)
			if app.extensions.message != "" {
				t.Fatal(app.extensions.message)
			}
			checkBox(shared, false)
			l := extensions.Scan()
			if l.Servers[0].Cells[catalog.Codex].On {
				t.Fatal("Codex server is still on")
			}
			for _, r := range l.Skills {
				if r.Name == "shared-notes" && (r.Cells[catalog.Pi].On || !r.Cells[catalog.Antigravity].On) {
					t.Fatal(r)
				}
				if r.Name == "project-icon" && (!r.Cells[catalog.Codex].On || r.Cells[catalog.Claude].On) {
					t.Fatal(r)
				}
			}
		})
	}
}
