package extensions

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"miya/internal/agent/catalog"
)

// Source describes an installation outside the four agent switches. Only
// display metadata reaches the settings view.
type Source struct {
	Agent, Name string
	State       SourceState
}

type SourceState int

const (
	Installed SourceState = iota + 1
	Disabled
	Cached
	Builtin
	Project
)

type definition struct {
	Source
	path   string
	server server
}

type sources struct {
	servers, skills             map[string][]definition
	incomplete                  bool
	serverTargets, skillTargets targets
}

func discover() *sources {
	d := &sources{
		servers: make(map[string][]definition), skills: make(map[string][]definition),
		serverTargets: targets{}, skillTargets: targets{},
	}
	for _, id := range Agents {
		c, err := local(id)
		if err != nil {
			continue
		}
		switch id {
		case catalog.Claude:
			d.claude(c)
		case catalog.Codex:
			d.skillDir(Source{Agent: id, State: Builtin}, filepath.Join(c.skillDir(true), ".system"))
			d.codex(c)
		case catalog.Antigravity:
			base := filepath.Join(filepath.Dir(c.dir), "antigravity-cli", "builtin")
			d.skillDir(Source{Agent: id, State: Builtin}, filepath.Join(base, "skills"))
			d.antigravity(c)
		case catalog.Pi:
			d.pi(c)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		d.external(home)
	}
	return d
}

func (d *sources) jsonFile(path string, dst any) bool {
	b, err := read(path)
	if err != nil || b != nil && (!json.Valid(b) || decode(b, dst) != nil) {
		d.incomplete = true
		return false
	}
	return b != nil
}

func (d *sources) dirs(dir string) []string {
	files, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		d.incomplete = true
	}
	var paths []string
	for _, f := range files {
		if validName(f.Name()) && (f.IsDir() || f.Type()&os.ModeSymlink != 0) {
			paths = append(paths, filepath.Join(dir, f.Name()))
		}
	}
	return paths
}

func (d *sources) skillDir(src Source, dir string) {
	for _, p := range d.dirs(dir) {
		d.skill(src, p)
	}
}

func (d *sources) skill(src Source, path string) {
	name := filepath.Base(path)
	if !validName(name) || !validSkill(path) {
		return
	}
	for _, old := range d.skills[name] {
		if old.path == path {
			return
		}
	}
	d.skills[name] = append(d.skills[name], definition{Source: src, path: path})
}

func (d *sources) addServers(src Source, servers map[string]server) {
	for name, s := range servers {
		if name != "miya" && validName(name) && s != nil {
			origin := src
			if origin.State == Installed && !s.enabled(origin.Agent) {
				origin.State = Disabled
			}
			d.servers[name] = append(d.servers[name], definition{Source: origin, server: s})
		}
	}
}

// External clients have no toggle column. Their own explicit user
// registrations can still be selected in the delete dialog.
func externalClients(home string) []client {
	var clients []client
	for _, item := range []struct{ name, path string }{
		{"LocalMCP", ".localmcp/localmcp.json"},
		{"Cursor", ".cursor/mcp.json"},
		{"Claude Desktop", "Library/Application Support/Claude/claude_desktop_config.json"},
	} {
		path := filepath.Join(home, item.path)
		clients = append(clients, client{id: item.name, dir: filepath.Dir(path), config: path})
	}
	return clients
}

func (d *sources) external(home string) {
	for _, c := range externalClients(home) {
		src := Source{Name: c.id, State: Installed}
		dir := c.skillDir(true)
		cfg, err := c.readServers()
		if err != nil {
			d.incomplete = true
		} else {
			d.addServers(src, cfg.servers)
			for name := range cfg.servers {
				d.serverTargets.addServer(c, cfg, name)
			}
			if c.id == "LocalMCP" && cfg.root["skills"] != nil {
				var skills struct{ Dir string }
				if json.Unmarshal(cfg.root["skills"], &skills) == nil && skills.Dir != "" {
					dir = resolveDir(c.dir, skills.Dir)
				}
			}
		}
		if c.id == "Claude Desktop" {
			continue
		}
		for _, path := range d.dirs(dir) {
			d.skill(src, path)
			// A custom path may point at a managed package or shared tree.
			if dir == c.skillDir(true) {
				d.skillTargets.addSkill(c, dir, filepath.Base(path))
			}
		}
	}
}

func resolveDir(base, path string) string {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(base, path)
}

func (d *sources) pi(c client) {
	var settings struct {
		Skills   []string
		Packages []json.RawMessage
	}
	if !d.jsonFile(filepath.Join(c.dir, "settings.json"), &settings) {
		return
	}
	d.piSkills(Source{Agent: c.id, State: Installed}, c.dir, settings.Skills)
	for _, raw := range settings.Packages {
		var pkg struct {
			Source string
			Skills []string
		}
		if json.Unmarshal(raw, &pkg.Source) != nil && json.Unmarshal(raw, &pkg) != nil {
			continue
		}
		dir := piPackageDir(c.dir, pkg.Source)
		if dir == "" {
			continue
		}
		src := Source{Agent: c.id, Name: filepath.Base(dir), State: Installed}
		if pkg.Skills != nil {
			// Filters can enable only a subset. Don't claim an active
			// installation without evaluating the package's glob rules.
			src.State = Cached
			if len(pkg.Skills) == 0 {
				src.State = Disabled
			}
		}
		var manifest struct{ Pi *struct{ Skills []string } }
		d.jsonFile(filepath.Join(dir, "package.json"), &manifest)
		if manifest.Pi == nil {
			d.skillDir(src, filepath.Join(dir, "skills"))
		} else {
			d.piSkills(src, dir, manifest.Pi.Skills)
		}
	}
}

// Only visit packages named in Pi's settings. The npm tree may also
// contain dependencies and the git cache may retain uninstalled packages.
func piPackageDir(base, spec string) string {
	if spec == "" {
		return ""
	}
	switch {
	case strings.HasPrefix(spec, "npm:"):
		base = filepath.Join(base, "npm", "node_modules")
		spec = strings.TrimPrefix(spec, "npm:")
	case strings.HasPrefix(spec, "git:"), strings.HasPrefix(spec, "https://"):
		base = filepath.Join(base, "git")
		spec = strings.TrimPrefix(strings.TrimPrefix(spec, "git:"), "https://")
	default:
		return resolveDir(base, spec)
	}
	if i := strings.LastIndex(spec, "@"); i > 0 {
		spec = spec[:i]
	}
	if !filepath.IsLocal(spec) {
		return ""
	}
	return filepath.Join(base, strings.TrimSuffix(spec, ".git"))
}

func (d *sources) piSkills(src Source, base string, paths []string) {
	for _, path := range paths {
		if path == "" || strings.HasPrefix(path, "-") || strings.HasPrefix(path, "!") || strings.ContainsAny(path, "*?[") {
			continue
		}
		dir := resolveDir(base, strings.TrimPrefix(path, "+"))
		if filepath.Base(dir) == "SKILL.md" {
			dir = filepath.Dir(dir)
		}
		if validSkill(dir) {
			d.skill(src, dir)
		} else {
			d.skillDir(src, dir)
		}
	}
}

// Private switches take precedence over read-only indicators. A managed
// source never allows a click to move a bundled file or edit a plugin.
func mergeSources(rows entries, defs map[string][]definition) map[string][]Source {
	origins := make(map[string][]Source)
	for name, group := range defs {
		if rows[name] == nil {
			rows[name] = map[string]Cell{}
		}
		for _, def := range group {
			if !slices.Contains(origins[name], def.Source) {
				origins[name] = append(origins[name], def.Source)
			}
			if id := def.Agent; id != "" {
				if old, ok := rows[name][id]; !ok || old.Managed != 0 && !old.On {
					rows.put(name, id, Cell{Locked: true, On: def.State == Installed || def.State == Builtin, Managed: def.State})
				}
			}
		}
	}
	return origins
}
