package extensions

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"miya/internal/agent/catalog"
)

func TestDeleteTOML(t *testing.T) {
	for _, tc := range []struct{ name, before, want string }{
		{"last", "[mcp_servers.demo]\ncommand='demo'", ""},
		{"crlf", "[mcp_servers.demo]\r\ncommand='demo'\r\n# keep\r\n[other]\r\nvalue=2\r\n", "# keep\r\n[other]\r\nvalue=2\r\n"},
		{"parent", "[mcp_servers]\ndemo.command='rm'\nother.command='keep'\n", "[mcp_servers]\nother.command='keep'\n"},
		{"dotted", "mcp_servers.demo = { command = 'rm' }\nkey = 'keep'\n", "key = 'keep'\n"},
		{"inline", "mcp_servers = {demo={command='rm'},other={command='keep'}}\n", "mcp_servers = {other={command='keep'}}\n"},
		{"inline last", "mcp_servers = {other={command='keep'}, demo={command='rm'}}\n", "mcp_servers = {other={command='keep'}}\n"},
		{"multiline", `title = """
[mcp_servers.demo]
"""
  [mcp_servers.'demo'] # delete
command = "test"
args = [
  "one",
  "two",
]
[mcp_servers.demo.env]
PASSWORD = """abc
[other]
"""
# Keep this comment
[mcp_servers.'demo.help']
command='keep'
[mcp_servers.demo.http_headers]
header = 'also remove'
`, `title = """
[mcp_servers.demo]
"""
# Keep this comment
[mcp_servers.'demo.help']
command='keep'
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := deleteTOML([]byte(tc.before), "demo")
			if err != nil || string(got) != tc.want {
				t.Fatalf("deleteTOML: %v\n got %q\nwant %q", err, got, tc.want)
			}
		})
	}
}

func TestDeleteServerSelectedAgents(t *testing.T) {
	setup(t)
	claude, _ := local(catalog.Claude)
	write(t, claude.config, `{"big":9007199254740993,"mcpServers":{"demo":{"command":"tool","env":{"SECRET":"secret"}},"miya":{"command":"miya"}}}`)
	for _, id := range Agents {
		set(t, MCP, "demo", id, true)
	}
	set(t, MCP, "demo", catalog.Pi, false)
	set(t, MCP, "demo", catalog.Claude, false)
	targets := findRow(t, Scan().Servers, "demo").Targets
	if len(targets) != 4 || !targets[1].Disabled || !targets[2].Disabled {
		t.Fatal(targets)
	}
	if err := Delete(targets[:3], nil); err != nil {
		t.Fatal(err)
	}
	if got := findRow(t, Scan().Servers, "demo"); len(got.Targets) != 1 || !got.Cells[catalog.Antigravity].On {
		t.Fatal(got)
	}
	if data := get(t, claude.config); !strings.Contains(data, "9007199254740993") || !strings.Contains(data, "miya") {
		t.Fatal("unrelated config changed")
	}
	if strings.Contains(get(t, claude.parkedPath()), "secret") {
		t.Fatal("parked credentials retained")
	}
	if err := Delete(targets[3:], nil); err != nil {
		t.Fatal(err)
	}
	if rows := Scan().Servers; len(rows) != 1 || rows[0].Name != Cua || len(rows[0].Targets) != 0 {
		t.Fatal(rows)
	}
}

func TestDeleteIsBoundToDisplayedDefinition(t *testing.T) {
	home := setup(t)
	c, _ := local(catalog.Codex)
	pi, _ := local(catalog.Pi)
	write(t, c.config, "[mcp_servers.demo]\ncommand='original'\n")
	set(t, MCP, "demo", pi.id, true)
	row := findRow(t, Scan().Servers, "demo")
	write(t, pi.config, `{"mcpServers":{"demo":{"command":"replacement"}}}`)
	if err := Delete(row.Targets, nil); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if !strings.Contains(get(t, c.config), "original") || !strings.Contains(get(t, pi.config), "replacement") {
		t.Fatal("partial edit")
	}
	write(t, filepath.Join(home, ".codex/skills/demo/SKILL.md"), "one")
	skill := findRow(t, Scan().Skills, "demo")
	write(t, filepath.Join(home, ".codex/skills/demo/SKILL.md"), "replacement")
	if err := Delete(skill.Targets, func(string) error { t.Fatal("trash called"); return nil }); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, ".codex/skills/.system/bundled/SKILL.md"), "bundled")
	if row := findRow(t, Scan().Skills, "bundled"); len(row.Targets) != 0 {
		t.Fatal(row)
	}
	if err := Delete([]DeleteTarget{{kind: MCP, Agent: c.id, name: "miya"}}, nil); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	if err := Delete([]DeleteTarget{{kind: Skill, Agent: c.id, name: "../outside"}}, nil); err == nil {
		t.Fatal("invalid name accepted")
	}
}

func TestDeleteSkillMovesOnlySelectedEntries(t *testing.T) {
	home := setup(t)
	c, _ := local(catalog.Claude)
	base := filepath.Join(home, ".agents/skills/demo")
	write(t, filepath.Join(base, "SKILL.md"), "shared")
	write(t, filepath.Join(c.skillDir(false), "demo/SKILL.md"), "disabled")
	if err := os.MkdirAll(c.skillDir(true), 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(c.skillDir(true), "demo")
	if err := os.Symlink(base, link); err != nil {
		t.Fatal(err)
	}
	targets := findRow(t, Scan().Skills, "demo").Targets
	if len(targets) != 3 || !targets[0].Shared || !targets[1].Disabled || !targets[2].Link {
		t.Fatal(targets)
	}
	trash := func(path string) error {
		dir := t.TempDir()
		return os.Rename(path, filepath.Join(dir, filepath.Base(path)))
	}
	if err := Delete(targets[2:], trash); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) || !validSkill(base) {
		t.Fatal("symlink target removed")
	}
	if err := Delete(targets[1:2], func(string) error { return os.ErrPermission }); !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	if !validSkill(filepath.Join(c.skillDir(false), "demo")) {
		t.Fatal("permanent delete fallback")
	}
	if err := Delete(targets[:2], trash); err != nil {
		t.Fatal(err)
	}
	if got := Scan().Skills; len(got) != 0 {
		t.Fatal(got)
	}
}

func TestDeleteExternalPreservesManagedAndOtherCopies(t *testing.T) {
	home := setup(t)
	config := filepath.Join(home, ".localmcp/localmcp.json")
	write(t, config, `{"skills":{"dir":"skills"},"mcpServers":{"tool":{"command":"local"},"other":{"command":"keep"}}}`)
	write(t, filepath.Join(home, ".localmcp/skills/review/SKILL.md"), "local")
	write(t, filepath.Join(home, ".claude/plugins/cache/demo/tools/1.0.0/skills/review/SKILL.md"), "plugin")
	write(t, filepath.Join(home, ".claude/settings.json"), `{"enabledPlugins":{"tools@demo":true}}`)
	write(t, filepath.Join(home, ".cursor/mcp.json"), `{"mcpServers":{"tool":{"command":"other"}}}`)
	write(t, filepath.Join(home, "Library/Application Support/Claude/claude_desktop_config.json"), `{"mcpServers":{"tool":{"command":"desktop"}}}`)
	before := Scan()
	servers := findRow(t, before.Servers, "tool").Targets
	if len(servers) != 3 || servers[0].Agent != "LocalMCP" {
		t.Fatal(servers)
	}
	if err := Delete(servers[:1], nil); err != nil {
		t.Fatal(err)
	}
	if got := get(t, config); strings.Contains(got, "\"tool\"") || !strings.Contains(got, "keep") || !strings.Contains(got, "skills") {
		t.Fatal(got)
	}
	if got := findRow(t, Scan().Servers, "tool"); len(got.Targets) != 2 {
		t.Fatal(got)
	}
	skills := findRow(t, before.Skills, "review").Targets
	if len(skills) != 1 || skills[0].Agent != "LocalMCP" {
		t.Fatal(skills)
	}
	if err := Delete(skills, func(path string) error { return os.Rename(path, filepath.Join(home, "trash")) }); err != nil {
		t.Fatal(err)
	}
	if r := findRow(t, Scan().Skills, "review"); len(r.Targets) != 0 || !r.Cells[catalog.Claude].On {
		t.Fatal(r)
	}
}

func TestDeleteServerRollback(t *testing.T) {
	home := setup(t)
	codex, _ := local(catalog.Codex)
	pi, _ := local(catalog.Pi)
	doc := "[mcp_servers.demo]\ncommand='keep'\n"
	write(t, codex.config, doc)
	path := filepath.Join(home, "other.json")
	write(t, path, `{"mcpServers":{"demo":{"command":"keep"}}}`)
	if err := os.MkdirAll(pi.dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, pi.config); err != nil {
		t.Fatal(err)
	}
	if err := Delete(findRow(t, Scan().Servers, "demo").Targets, nil); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	if get(t, codex.config) != doc || !strings.Contains(get(t, path), "keep") {
		t.Fatal("failed to restore original config")
	}
}

func TestDeleteClaudeBothCopies(t *testing.T) {
	setup(t)
	claude, _ := local(catalog.Claude)
	write(t, claude.config, `{"projects":{"/project":{"mcpServers":{"demo":{"command":"keep"}}}},"mcpServers":{"demo":{"command":"active"}}}`)
	write(t, claude.parkedPath(), `{"demo":{"command":"parked"}}`)
	targets := findRow(t, Scan().Servers, "demo").Targets
	if len(targets) != 1 || targets[0].Disabled {
		t.Fatal(targets)
	}
	if err := Delete(targets, nil); err != nil {
		t.Fatal(err)
	}
	if data := get(t, claude.config); strings.Contains(data, "active") || !strings.Contains(data, "keep") || strings.Contains(get(t, claude.parkedPath()), "parked") {
		t.Fatal(data)
	}
	if r := findRow(t, Scan().Servers, "demo"); len(r.Targets) != 0 || r.Cells[claude.id].Managed != Project {
		t.Fatal(r)
	}
}

func TestDeleteSkillLinkedDependency(t *testing.T) {
	home := setup(t)
	dir := filepath.Join(home, ".codex/skills/demo")
	link := filepath.Join(home, ".claude/skills/demo")
	write(t, filepath.Join(dir, "SKILL.md"), "source")
	if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	targets := findRow(t, Scan().Skills, "demo").Targets
	trash := func(path string) error { return os.Rename(path, filepath.Join(t.TempDir(), "moved")) }
	if err := Delete(targets[:1], trash); !errors.Is(err, ErrLinkedSkill) || !validSkill(link) {
		t.Fatal(err)
	}
	if err := Delete(targets, trash); err != nil {
		t.Fatal(err)
	}
	if len(Scan().Skills) != 0 {
		t.Fatal("linked skill still present")
	}
}
