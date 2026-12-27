package extensions

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"miya/internal/agent/catalog"
)

func findRow(t *testing.T, rows []Row, name string) Row {
	t.Helper()
	for _, r := range rows {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("missing %q in %+v", name, rows)
	return Row{}
}

func TestClaudeInstalledPlugin(t *testing.T) {
	home := setup(t)
	c, _ := local(catalog.Claude)
	root := filepath.Join(c.dir, "plugins/cache/example/tools/1.0.0")
	registry := fmt.Sprintf(`{"version":2,"plugins":{"tools@example":[{"scope":"user","installPath":%q}]}}`, root)
	write(t, filepath.Join(c.dir, "plugins/installed_plugins.json"), registry)
	write(t, filepath.Join(c.dir, "plugins/marketplaces/example/plugins/uninstalled/skills/unused/SKILL.md"), "catalog")
	write(t, filepath.Join(c.dir, "plugins/cache/example/tools/0.1/skills/obsolete/SKILL.md"), "old")
	write(t, filepath.Join(root, ".claude-plugin/plugin.json"), `{
		"skills":["./extras","../outside"],"mcpServers":[
			"./servers.json",{"demo":{"command":"node","args":["${CLAUDE_PLUGIN_ROOT}/index.js"],"env":{"SECRET":"hidden-value"}}},
			{"needs-secret":{"command":"tool","env":{"TOKEN":"${user_config.token}"}}}
		]}`)
	write(t, filepath.Join(root, ".mcp.json"), `{"mcpServers":{"demo":{"command":"old"},"miya":{"command":"reserved"}}}`)
	write(t, filepath.Join(root, "servers.json"), `{"docs":{"type":"http","url":"https://example.org","headers":{"key":"hidden-value"}}}`)
	write(t, filepath.Join(root, "skills/analyze/SKILL.md"), "analyze")
	write(t, filepath.Join(root, "skills/analyze/bin/check"), "script")
	write(t, filepath.Join(root, "extras/review/SKILL.md"), "review")
	write(t, filepath.Join(root, "../outside/bad/SKILL.md"), "escape")
	if err := os.Symlink(filepath.Join(root, "../outside/bad"), filepath.Join(root, "skills/escape")); err != nil {
		t.Fatal(err)
	}

	list := Scan()
	if list.Incomplete || len(list.Skills) != 2 || len(list.Servers) != 4 {
		t.Fatalf("wrong plugin inventory: %+v", list)
	}
	for _, r := range []Row{findRow(t, list.Skills, "analyze"), findRow(t, list.Skills, "review"), findRow(t, list.Servers, "demo")} {
		if cell := r.Cells[c.id]; !cell.On || !cell.Locked || cell.Managed != Installed || len(r.Sources) != 1 || r.Sources[0].Name != "tools" {
			t.Fatal(r)
		}
	}
	raw, _ := json.Marshal(list)
	if bytes.Contains(raw, []byte("hidden-value")) || bytes.Contains(raw, []byte(home)) {
		t.Fatal("configuration leaked")
	}
	if err := Set(MCP, "needs-secret", catalog.Pi, true); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	set(t, MCP, "demo", catalog.Codex, true)
	set(t, MCP, "docs", catalog.Codex, true)
	codex, _ := local(catalog.Codex)
	cfg, err := codex.readServers()
	if err != nil || cfg.servers["demo"]["command"] != "node" || !strings.Contains(string(cfg.raw), filepath.ToSlash(root)+"/index.js") || cfg.servers["docs"]["http_headers"] == nil {
		t.Fatal(err, cfg)
	}
	set(t, Skill, "analyze", catalog.Codex, true)
	set(t, Skill, "analyze", catalog.Codex, false)
	write(t, filepath.Join(root, "skills/analyze/bin/check"), "changed")
	set(t, Skill, "analyze", catalog.Codex, true)
	if get(t, filepath.Join(codex.skillDir(true), "analyze/bin/check")) != "script" {
		t.Fatal("did not restore the independent copy")
	}
	for _, tc := range []struct {
		kind Kind
		name string
	}{{MCP, "demo"}, {Skill, "review"}} {
		if err := Set(tc.kind, tc.name, c.id, true); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("modified a managed installation: %v", err)
		}
	}
	if get(t, filepath.Join(c.dir, "plugins/installed_plugins.json")) != registry {
		t.Fatal("registry changed")
	}
	write(t, filepath.Join(c.dir, "settings.json"), `{"enabledPlugins":{"tools@example":false}}`)
	if cell := findRow(t, Scan().Skills, "analyze").Cells[c.id]; cell.On || !cell.Locked || cell.Managed != Disabled {
		t.Fatal(cell)
	}
	set(t, Skill, "review", catalog.Pi, true)
}

func TestCodexCacheAndBuiltinSources(t *testing.T) {
	setup(t)
	c, _ := local(catalog.Codex)
	dir := filepath.Join(c.dir, "plugins/cache/example/video")
	for _, version := range []string{"1.9.0", "1.10.0"} {
		root := filepath.Join(dir, version)
		write(t, filepath.Join(root, ".codex-plugin/plugin.json"), `{"skills":"./skills/","mcpServers":"./.mcp.json"}`)
		write(t, filepath.Join(root, "skills/clip/SKILL.md"), version)
		write(t, filepath.Join(root, ".mcp.json"), `{"mcpServers":{"video":{"command":"video"}}}`)
	}
	write(t, filepath.Join(c.dir, "skills/.system/docs/SKILL.md"), "builtin")
	write(t, filepath.Join(c.dir, "plugins/cache/example/incomplete/1.0.0/skills/orphan/SKILL.md"), "missing manifest")
	l := Scan()
	if len(l.Skills) != 2 || findRow(t, l.Skills, "clip").Cells[c.id].Managed != Cached || findRow(t, l.Skills, "docs").Cells[c.id].Managed != Builtin {
		t.Fatal(l)
	}
	write(t, c.config, "[plugins.'video@example']\nenabled = true\n")
	if !findRow(t, Scan().Servers, "video").Cells[c.id].On {
		t.Fatal("enabled flag ignored")
	}
	claude, _ := local(catalog.Claude)
	set(t, Skill, "clip", claude.id, true)
	set(t, Skill, "docs", claude.id, true)
	set(t, MCP, "video", claude.id, true)
	if get(t, filepath.Join(claude.skillDir(true), "clip/SKILL.md")) != "1.10.0" {
		t.Fatal("stale version")
	}
	if !strings.Contains(get(t, claude.config), "stdio") {
		t.Fatal("invalid Claude configuration")
	}
}

func TestExternalSourcesAndConflicts(t *testing.T) {
	home := setup(t)
	claude, _ := local(catalog.Claude)
	write(t, claude.config, `{"projects":{"/work/repo":{"mcpServers":{"work":{"command":"project-tool"}}}}}`)
	localConfig := filepath.Join(home, ".localmcp/localmcp.json")
	write(t, localConfig, `{"skills":{"dir":"tools"},"mcpServers":{"local-tool":{"command":"local","env":{"TOKEN":"secret"}}}}`)
	write(t, filepath.Join(home, ".localmcp/tools/demo/SKILL.md"), "local")
	write(t, filepath.Join(home, ".cursor/skills/demo/SKILL.md"), "different")
	write(t, filepath.Join(home, ".gemini/config/plugins/alpha/mcp_config.json"), `{"mcpServers":{"local-tool":{"command":"different"}}}`)
	write(t, filepath.Join(home, ".gemini/config/plugins/alpha/skills/custom/SKILL.md"), "agy")
	write(t, filepath.Join(home, ".gemini/antigravity-cli/builtin/skills/bundled/SKILL.md"), "builtin")
	write(t, filepath.Join(home, ".pi/agent/settings.json"), `{"skills":["~/additional"]}`)
	write(t, filepath.Join(home, "additional/pi-extra/SKILL.md"), "pi")
	l := Scan()
	if l.Incomplete || len(l.Skills) != 4 || findRow(t, l.Servers, "work").Cells[claude.id].Managed != Project {
		t.Fatal(l)
	}
	for _, tc := range []struct {
		kind Kind
		name string
		err  error
	}{{MCP, "local-tool", ErrAmbiguous}, {Skill, "demo", ErrAmbiguousSkill}} {
		if err := Set(tc.kind, tc.name, catalog.Codex, true); !errors.Is(err, tc.err) {
			t.Fatal(err)
		}
	}
	set(t, MCP, "work", catalog.Codex, true)
	set(t, Skill, "pi-extra", catalog.Codex, true)
	set(t, Skill, "custom", catalog.Pi, true)
	set(t, Skill, "bundled", catalog.Pi, true)
	write(t, filepath.Join(home, ".gemini/config/plugins/alpha/mcp_config.json"), `{}`)
	set(t, MCP, "local-tool", catalog.Codex, true)
	write(t, localConfig, "malformed")
	if l := Scan(); !l.Incomplete || !findRow(t, l.Servers, "local-tool").Cells[catalog.Codex].On {
		t.Fatal(l)
	}
	set(t, MCP, "local-tool", catalog.Codex, false)
}

func TestPiPackageSkills(t *testing.T) {
	setup(t)
	pi, _ := local(catalog.Pi)
	write(t, filepath.Join(pi.dir, "settings.json"), `{"packages":["npm:@test/docs@2","git:github.com/example/setup@v1",{"source":"./local","skills":[]}]}`)
	write(t, filepath.Join(pi.dir, "npm/node_modules/@test/docs/package.json"), `{"pi":{"skills":["./custom"]}}`)
	write(t, filepath.Join(pi.dir, "npm/node_modules/@test/docs/custom/help/SKILL.md"), "help")
	write(t, filepath.Join(pi.dir, "npm/node_modules/unused/skills/uninstalled/SKILL.md"), "old")
	write(t, filepath.Join(pi.dir, "git/github.com/example/setup/skills/setup/SKILL.md"), "setup")
	write(t, filepath.Join(pi.dir, "local/skills/local/SKILL.md"), "local")
	list := Scan()
	if len(list.Skills) != 3 || findRow(t, list.Skills, "local").Cells[pi.id].Managed != Disabled {
		t.Fatal(list)
	}
	set(t, Skill, "help", catalog.Claude, true)
	set(t, Skill, "setup", catalog.Codex, true)
}

func TestPrivateSkillAndCachedPluginShareName(t *testing.T) {
	home := setup(t)
	write(t, filepath.Join(home, ".codex/plugins/cache/test/demo/1.0.0/.codex-plugin/plugin.json"), "{}")
	write(t, filepath.Join(home, ".codex/plugins/cache/test/demo/1.0.0/skills/review/SKILL.md"), "plugin review")
	write(t, filepath.Join(home, ".claude/skills/review/SKILL.md"), "private review")
	if err := Set(Skill, "review", catalog.Pi, true); !errors.Is(err, ErrAmbiguousSkill) {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, ".claude/skills/review/SKILL.md"), "plugin review")
	set(t, Skill, "review", catalog.Pi, true)
	set(t, Skill, "review", catalog.Antigravity, true)
}
