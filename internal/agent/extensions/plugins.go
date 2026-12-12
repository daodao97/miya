package extensions

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/mod/semver"

	"miya/internal/agent/catalog"
)

func (d *sources) claude(c client) {
	// Locally registered project servers live in the user's own file.
	// Never crawl checkouts for untrusted .mcp.json files.
	var config struct {
		Projects map[string]struct{ MCPServers map[string]server }
	}
	if d.jsonFile(c.config, &config) {
		for _, path := range slices.Sorted(maps.Keys(config.Projects)) {
			d.addServers(Source{Agent: c.id, Name: filepath.Base(path), State: Project}, config.Projects[path].MCPServers)
		}
	}
	var registry struct {
		Plugins map[string][]struct{ Scope, InstallPath, ProjectPath string }
	}
	var settings struct{ EnabledPlugins map[string]bool }
	d.jsonFile(filepath.Join(c.dir, "settings.json"), &settings)
	d.jsonFile(filepath.Join(c.dir, "plugins", "installed_plugins.json"), &registry)
	for _, key := range slices.Sorted(maps.Keys(registry.Plugins)) {
		name, _, _ := strings.Cut(key, "@")
		for _, install := range registry.Plugins[key] {
			if !filepath.IsAbs(install.InstallPath) || !validName(name) {
				continue
			}
			src := Source{Agent: c.id, Name: name, State: Installed}
			if install.Scope == "project" || install.Scope == "local" {
				src.State = Project
				if install.ProjectPath != "" {
					src.Name += " · " + filepath.Base(install.ProjectPath)
				}
			} else if enabled, ok := settings.EnabledPlugins[key]; ok && !enabled {
				src.State = Disabled
			}
			d.plugin(src, install.InstallPath)
		}
	}
	// A configured plugin can already be on disk while its registry is
	// being rebuilt. Never treat the marketplace catalog as installed.
	for _, key := range slices.Sorted(maps.Keys(settings.EnabledPlugins)) {
		name, market, ok := strings.Cut(key, "@")
		if !ok || !validName(name) || !validName(market) || len(registry.Plugins[key]) != 0 {
			continue
		}
		state := Installed
		if !settings.EnabledPlugins[key] {
			state = Disabled
		}
		d.cachedPlugin(Source{Agent: c.id, Name: name, State: state}, filepath.Join(c.dir, "plugins", "cache", market, name))
	}
}

func (d *sources) codex(c client) {
	var config struct {
		Plugins map[string]struct {
			Enabled *bool `toml:"enabled"`
		} `toml:"plugins"`
	}
	raw, err := read(c.config)
	if err != nil || toml.Unmarshal(raw, &config) != nil {
		d.incomplete = true
		return
	}
	for _, market := range d.dirs(filepath.Join(c.dir, "plugins", "cache")) {
		for _, dir := range d.dirs(market) {
			name := filepath.Base(dir)
			src := Source{Agent: c.id, Name: name, State: Cached}
			if plugin, ok := config.Plugins[name+"@"+filepath.Base(market)]; ok && plugin.Enabled != nil {
				src.State = Disabled
				if *plugin.Enabled {
					src.State = Installed
				}
			}
			d.cachedPlugin(src, dir)
		}
	}
}

func (d *sources) cachedPlugin(src Source, dir string) {
	versions := d.dirs(dir)
	slices.SortFunc(versions, func(a, b string) int {
		return semver.Compare("v"+filepath.Base(b), "v"+filepath.Base(a))
	})
	for _, root := range versions {
		if d.plugin(src, root) {
			return
		}
	}
}

func (d *sources) antigravity(c client) {
	var cfg struct {
		Plugins map[string]struct{ Enabled bool }
	}
	d.jsonFile(filepath.Join(c.dir, "config.json"), &cfg)
	for _, dir := range d.dirs(filepath.Join(c.dir, "plugins")) {
		src := Source{Agent: c.id, Name: filepath.Base(dir), State: Installed}
		var manifest struct{ Disabled bool }
		d.jsonFile(filepath.Join(dir, "plugin.json"), &manifest)
		if p, ok := cfg.Plugins[src.Name]; ok {
			manifest.Disabled = !p.Enabled
		}
		if manifest.Disabled {
			src.State = Disabled
		}
		d.skillDir(src, filepath.Join(dir, "skills"))
		var doc struct{ MCPServers map[string]server }
		if d.jsonFile(filepath.Join(dir, "mcp_config.json"), &doc) {
			d.addServers(src, doc.MCPServers)
		}
	}
}

func (d *sources) plugin(src Source, root string) bool {
	// A manifest can name custom paths. Resolve every file through
	// the installation root so relative paths and links cannot escape it.
	base, err := os.OpenRoot(root)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			d.incomplete = true
		}
		return false
	}
	defer base.Close()
	readJSON := func(rel string, dst any) bool {
		info, err := base.Stat(rel)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		raw, err := base.ReadFile(rel)
		if err != nil || !json.Valid(raw) || decode(raw, dst) != nil {
			d.incomplete = true
			return false
		}
		return true
	}
	var manifest struct{ Skills, MCPServers any }
	if src.Agent == catalog.Codex {
		if !readJSON(".codex-plugin/plugin.json", &manifest) && !readJSON("plugin.json", &manifest) {
			return false
		}
	} else {
		readJSON(".claude-plugin/plugin.json", &manifest)
	}
	addSkill := func(rel string) bool {
		if info, err := base.Stat(filepath.Join(rel, "SKILL.md")); err == nil && info.Mode().IsRegular() {
			d.skill(src, filepath.Join(root, rel))
			return true
		}
		return false
	}
	seen := map[string]bool{}
	for _, item := range append([]any{"skills"}, components(manifest.Skills)...) {
		rel, ok := item.(string)
		rel = filepath.Clean(rel)
		if !ok || !filepath.IsLocal(rel) || seen[rel] {
			continue
		}
		seen[rel] = true
		if addSkill(rel) {
			continue
		}
		files, err := fs.ReadDir(base.FS(), filepath.ToSlash(rel))
		if err != nil {
			continue
		}
		for _, f := range files {
			if validName(f.Name()) && (f.IsDir() || f.Type()&os.ModeSymlink != 0) {
				addSkill(filepath.Join(rel, f.Name()))
			}
		}
	}
	servers := make(map[string]server)
	files := []any{".mcp.json"}
	if src.Agent == catalog.Codex {
		files = append(files, "mcp.json")
	}
	for _, item := range append(files, components(manifest.MCPServers)...) {
		if rel, ok := item.(string); ok {
			if !strings.HasSuffix(rel, ".json") {
				continue
			}
			if !readJSON(rel, &item) {
				continue
			}
		}
		doc, _ := item.(map[string]any)
		if wrapped, ok := doc["mcpServers"].(map[string]any); ok {
			doc = wrapped
		}
		for name, entry := range doc {
			if s, ok := entry.(map[string]any); ok && (s["command"] != nil || s["url"] != nil || s["serverUrl"] != nil) {
				expandPluginRoot(s, root)
				servers[name] = s
			}
		}
	}
	d.addServers(src, servers)
	return true
}

func components(v any) []any {
	if v == nil {
		return nil
	}
	if list, ok := v.([]any); ok {
		return list
	}
	return []any{v}
}

func expandPluginRoot(value any, root string) any {
	switch v := value.(type) {
	case string:
		return strings.NewReplacer("${CLAUDE_PLUGIN_ROOT}", root, "${PLUGIN_ROOT}", root).Replace(v)
	case []any:
		for i, item := range v {
			v[i] = expandPluginRoot(item, root)
		}
	case map[string]any:
		for k, item := range v {
			v[k] = expandPluginRoot(item, root)
		}
	}
	return value
}
