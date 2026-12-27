package extensions

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"miya/internal/agent/catalog"
)

func setup(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "ANTIGRAVITY_GEMINI_DIR"} {
		t.Setenv(key, "")
	}
	t.Setenv("PATH", filepath.Join(home, ".local/bin"))
	write(t, filepath.Join(home, ".local/bin/cua-driver"), "")
	return home
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0700); err != nil {
		t.Fatal(err)
	}
}
func get(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func set(t *testing.T, k Kind, name, id string, on bool) {
	t.Helper()
	if err := Set(k, name, id, on); err != nil {
		t.Fatalf("%s %v %s %v: %v", id, k, name, on, err)
	}
	list := Scan()
	rows := list.Servers
	if k == Skill {
		rows = list.Skills
	}
	for _, r := range rows {
		if r.Name == name && r.Cells[id].On == on {
			return
		}
	}
	t.Fatalf("state not persisted: %s %s %t: %+v", id, name, on, list)
}

func TestCuaIndependentSwitches(t *testing.T) {
	home := setup(t)
	if got := Scan(); len(got.Servers) != 1 || got.Servers[0].Name != Cua || len(got.Skills) != 0 {
		t.Fatal(got)
	}
	write(t, filepath.Join(home, ".cua-driver/skills/cua-driver/SKILL.md"), "version 1")
	for _, id := range Agents {
		set(t, MCP, Cua, id, true)
		set(t, Skill, Cua, id, true)
	}
	for _, id := range Agents {
		set(t, MCP, Cua, id, false)
		set(t, Skill, Cua, id, false)
		list := Scan()
		for _, other := range Agents {
			if list.Servers[0].Cells[other].On != (other != id) || list.Skills[0].Cells[other].On != (other != id) {
				t.Fatal(id, list)
			}
		}
		set(t, MCP, Cua, id, true)
		set(t, Skill, Cua, id, true)
		c, _ := local(id)
		cfg, err := c.readServers()
		if err != nil || cfg.servers[Cua]["command"] != filepath.Join(home, ".local/bin/cua-driver") {
			t.Fatal(cfg, err)
		}
		if info, err := os.Stat(c.config); err != nil || info.Mode().Perm() != 0600 {
			t.Fatal(info, err)
		}
	}
}

func TestCodexPreservesCommentsAndNestedKeys(t *testing.T) {
	setup(t)
	c, _ := local(catalog.Codex)
	before := `# keep this
description = """
[mcp_servers.other]
enabled = false
"""
[mcp_servers.'a.b'] # test
command='example'
args=["-v"]
[mcp_servers.'a.b'.env]
SECRET='never display'
[mcp_servers.other]
enabled = false # unchanged
command="other"
`
	write(t, c.config, before)
	set(t, MCP, "a.b", c.id, false)
	set(t, MCP, "a.b", c.id, true)
	if got := get(t, c.config); got != strings.Replace(before, "# test\n", "# test\nenabled = true\n", 1) {
		t.Fatal(got)
	}
	set(t, MCP, "other", c.id, true)
	if !strings.Contains(get(t, c.config), "enabled = true # unchanged") {
		t.Fatal("comment lost")
	}
	set(t, MCP, "a.b", catalog.Pi, true)
	pi, _ := local(catalog.Pi)
	if !strings.Contains(get(t, pi.config), "never display") {
		t.Fatal("env missing")
	}
	data, _ := json.Marshal(Scan())
	if bytes.Contains(data, []byte("never display")) {
		t.Fatal("secret in presentation model")
	}
}

func TestJSONPreservesOtherSettingsAndClaudeRestoresEachServer(t *testing.T) {
	setup(t)
	for _, id := range []string{catalog.Claude, catalog.Pi, catalog.Antigravity} {
		c, _ := local(id)
		write(t, c.config, `{"big":9007199254740993,"mcpServers":{"demo":{"command":"demo","extra":9007199254740993},"docs":{"url":"https://example.org","headers":{"key":"abc"}},"miya":{"command":"miya"}}}`)
		set(t, MCP, "demo", id, false)
		set(t, MCP, "docs", id, false)
		if id == catalog.Claude && strings.Contains(get(t, c.config), "demo") {
			t.Fatal("disabled server still registered")
		}
		set(t, MCP, "docs", id, true)
		set(t, MCP, "demo", id, true)
		data := get(t, c.config)
		if strings.Count(data, "9007199254740993") != 2 || !strings.Contains(data, "abc") || !strings.Contains(data, "miya") {
			t.Fatal(data)
		}
		if err := Set(MCP, "miya", id, false); err == nil {
			t.Fatal("reserved server")
		}
	}
	set(t, MCP, "docs", catalog.Codex, true)
	c, _ := local(catalog.Codex)
	if !strings.Contains(get(t, c.config), "http_headers") {
		t.Fatal("headers lost")
	}
}

func TestSkillRoundTripAndConflicts(t *testing.T) {
	home := setup(t)
	a, _ := local(catalog.Claude)
	b, _ := local(catalog.Pi)
	write(t, filepath.Join(a.skillDir(true), "my-skill", "SKILL.md"), "original")
	write(t, filepath.Join(a.skillDir(true), "my-skill", "scripts", "sample"), "script")
	write(t, filepath.Join(a.skillDir(true), ".private", "SKILL.md"), "hidden")
	set(t, Skill, "my-skill", b.id, true)
	set(t, Skill, "my-skill", a.id, false)
	if get(t, filepath.Join(b.skillDir(true), "my-skill", "scripts", "sample")) != "script" {
		t.Fatal("broken copy")
	}
	write(t, filepath.Join(a.skillDir(true), "my-skill", "SKILL.md"), "edited")
	if err := Set(Skill, "my-skill", a.id, false); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if get(t, filepath.Join(a.skillDir(false), "my-skill", "SKILL.md")) != "original" {
		t.Fatal("overwritten")
	}
	write(t, filepath.Join(home, ".agents/skills/shared/SKILL.md"), "shared")
	if l := Scan(); len(l.Skills) != 2 || !l.Skills[1].Cells[b.id].Shared {
		t.Fatal(l)
	}
	if err := Set(Skill, "shared", b.id, false); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	if err := DisableShared("shared", b.id); err != nil {
		t.Fatal(err)
	}
	if r := Scan().Skills[1]; r.Cells[b.id].On || !r.Cells[catalog.Codex].On || !r.Cells[catalog.Antigravity].On || r.Cells[a.id].On {
		t.Fatal(r)
	}
	set(t, Skill, "shared", b.id, true)
	set(t, Skill, "shared", catalog.Codex, false)
	for _, name := range []string{"", ".", "..", "../abc", "a/b", ".private"} {
		if Set(Skill, name, a.id, false) == nil {
			t.Fatal(name)
		}
	}
}

func TestBadConfigFailsClosed(t *testing.T) {
	setup(t)
	for _, id := range Agents {
		c, _ := local(id)
		write(t, c.config, "{bad data")
		if err := Set(MCP, Cua, id, true); err == nil {
			t.Fatal(id)
		}
		if get(t, c.config) != "{bad data" {
			t.Fatal("corrupted file replaced")
		}
		if err := replace(c.config, []byte("stale"), nil); !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	}
	if l := Scan(); len(l.Unreadable) != len(Agents) {
		t.Fatal(l)
	}
}

func TestDifferentDefinitionsRequireExplicitConfiguration(t *testing.T) {
	setup(t)
	claude, _ := local(catalog.Claude)
	pi, _ := local(catalog.Pi)
	write(t, claude.config, `{"mcpServers":{"demo":{"command":"one"}}}`)
	write(t, pi.config, `{"mcpServers":{"demo":{"command":"two"}}}`)
	if err := Set(MCP, "demo", catalog.Codex, true); !errors.Is(err, ErrAmbiguous) {
		t.Fatal(err)
	}
	set(t, MCP, "demo", pi.id, false)
	set(t, MCP, "demo", pi.id, true)
	if !strings.Contains(get(t, pi.config), "two") {
		t.Fatal("wrong server restored")
	}
}

func TestSharedRollbackPreservesLinks(t *testing.T) {
	home := setup(t)
	path := filepath.Join(home, ".agents/skills/shared")
	write(t, filepath.Join(path, "SKILL.md"), "shared")
	claude, _ := local(catalog.Claude)
	if err := os.MkdirAll(claude.skillDir(true), 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(claude.skillDir(true), "shared")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := DisableShared("shared", catalog.Pi); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if !validSkill(path) || !validSkill(link) {
		t.Fatal("shared skill not restored")
	}
	for _, id := range Agents {
		if id == catalog.Claude {
			continue
		}
		c, _ := local(id)
		for _, on := range []bool{true, false} {
			if _, err := os.Lstat(filepath.Join(c.skillDir(on), "shared")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal(id, err)
			}
		}
	}
}
