package extensions

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"

	"github.com/pelletier/go-toml/v2"

	"miya/internal/agent/catalog"
	"miya/internal/fsutil"
	"miya/internal/processenv"
)

type server map[string]any
type config struct {
	raw       []byte
	root      map[string]json.RawMessage
	servers   map[string]server
	parked    map[string]server
	parkedRaw []byte
}

func (s server) enabled(id string) bool {
	if id == catalog.Claude {
		return true
	}
	if id == catalog.Antigravity {
		return s["disabled"] != true
	}
	return s["enabled"] != false
}
func driverPath() string {
	if path, err := processenv.LookPath(Cua); err == nil && filepath.IsAbs(path) {
		return path
	}
	const app = "/Applications/CuaDriver.app/Contents/MacOS/cua-driver"
	if _, err := processenv.LookPath(app); err == nil {
		return app
	}
	return ""
}

func read(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}
func replace(path string, old, data []byte) error {
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return ErrUnsupported
	}
	current, err := read(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(old, current) {
		return ErrConflict
	}
	return fsutil.WritePrivateFileSync(path, data)
}

func decode(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(dst)
}

func (c client) parkedPath() string { return filepath.Join(c.dir, "miya-disabled-mcp.json") }

func (c client) readServers() (*config, error) {
	raw, err := read(c.config)
	if err != nil {
		return nil, err
	}
	cfg := &config{raw: raw, root: map[string]json.RawMessage{}, servers: map[string]server{}, parked: map[string]server{}}
	if c.id == catalog.Codex {
		var doc struct {
			Servers map[string]server `toml:"mcp_servers"`
		}
		if err := toml.Unmarshal(raw, &doc); err != nil {
			return nil, err
		}
		maps.Copy(cfg.servers, doc.Servers)
	} else {
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &cfg.root); err != nil || cfg.root == nil {
				return nil, ErrUnsupported
			}
			if b := cfg.root["mcpServers"]; b != nil {
				if err := decode(b, &cfg.servers); err != nil || cfg.servers == nil {
					return nil, ErrUnsupported
				}
			}
		}
		if c.id == catalog.Claude {
			cfg.parkedRaw, err = read(c.parkedPath())
			if err != nil {
				return nil, err
			}
			if cfg.parkedRaw != nil {
				if !json.Valid(cfg.parkedRaw) || decode(cfg.parkedRaw, &cfg.parked) != nil || cfg.parked == nil {
					return nil, ErrUnsupported
				}
				for _, s := range cfg.parked {
					if s == nil {
						return nil, ErrUnsupported
					}
				}
			}
		}
	}
	for _, s := range cfg.servers {
		if s == nil {
			return nil, ErrUnsupported
		}
	}
	return cfg, nil
}

func (c client) setServer(name string, on bool) error {
	cfg, err := c.readServers()
	if err != nil {
		return err
	}
	s, exists := cfg.servers[name]
	if exists && s.enabled(c.id) == on {
		return nil
	}
	if !exists {
		if !on {
			return nil
		}
		s = cfg.parked[name]
		if s == nil {
			s, err = c.newServer(name)
			if err != nil {
				return err
			}
		}
		cfg.servers[name] = s
	}
	if c.id == catalog.Codex {
		next, err := editTOML(cfg.raw, name, s, exists, on)
		if err != nil {
			return err
		}
		return replace(c.config, cfg.raw, next)
	}
	switch c.id {
	case catalog.Pi:
		s["enabled"] = on
	case catalog.Antigravity:
		s["disabled"] = !on
	case catalog.Claude:
		// Claude has no global disabled flag. Save the entire entry before
		// removing it. A concurrent native edit or interrupted write leaves
		// the active definition authoritative.
		if !on {
			cfg.parked[name] = s
			if err := c.saveParked(cfg); err != nil {
				return err
			}
			delete(cfg.servers, name)
		}
	}
	data, err := cfg.jsonServers()
	if err != nil {
		return err
	}
	if err = replace(c.config, cfg.raw, data); err != nil {
		return err
	}
	if c.id == catalog.Claude && on && cfg.parked[name] != nil {
		delete(cfg.parked, name)
		return c.saveParked(cfg)
	}
	return nil
}
func (cfg *config) jsonServers() ([]byte, error) {
	servers, err := json.Marshal(cfg.servers)
	if err != nil {
		return nil, err
	}
	cfg.root["mcpServers"] = servers
	data, err := json.MarshalIndent(cfg.root, "", "  ")
	return append(data, '\n'), err
}

func (c client) saveParked(cfg *config) error {
	data, err := json.Marshal(cfg.parked)
	if err != nil {
		return err
	}
	return replace(c.parkedPath(), cfg.parkedRaw, data)
}

// Only transfer portable fields. An explicit switch on a new agent is
// required before a definition (including env or headers) leaves its client.
func (c client) newServer(name string) (server, error) {
	if name == Cua {
		path := driverPath()
		if path == "" {
			return nil, os.ErrNotExist
		}
		s := server{"command": path, "args": []string{"mcp"}}
		if c.id == catalog.Pi {
			s["exposure"] = "deferred"
		}
		if c.id == catalog.Claude {
			s["type"] = "stdio"
		}
		return s, nil
	}
	var candidate server
	consider := func(src server) error {
		next, err := portableServer(src, c.id)
		if err != nil {
			return err
		}
		// A name can refer to different endpoints or credentials. Never
		// silently choose one when enabling it on a third client.
		if candidate != nil && !reflect.DeepEqual(next, candidate) {
			return ErrAmbiguous
		}
		candidate = next
		return nil
	}
	for _, def := range discover().servers[name] {
		if def.Agent == c.id {
			return nil, ErrUnsupported
		}
		if err := consider(def.server); err != nil {
			return nil, err
		}
	}
	for _, id := range Agents {
		if id == c.id {
			continue
		}
		other, err := local(id)
		if err != nil {
			continue
		}
		cfg, err := other.readServers()
		if err != nil {
			continue
		}
		src := cfg.servers[name]
		if src == nil {
			src = cfg.parked[name]
		}
		if src != nil {
			if err := consider(src); err != nil {
				return nil, err
			}
		}
	}
	if candidate == nil {
		return nil, ErrConflict
	}
	return candidate, nil
}

func portableServer(src server, id string) (server, error) {
	// Unresolved plugin secrets and runtime variables cannot be
	// transferred by copying their literal placeholders.
	raw, err := json.Marshal(src)
	if err != nil || bytes.Contains(raw, []byte("${user_config.")) || bytes.Contains(raw, []byte("${CLAUDE_PLUGIN_")) {
		return nil, ErrUnsupported
	}
	dst := server{}
	if src["command"] != nil {
		if cmd, ok := src["command"].(string); !ok || cmd == "" {
			return nil, ErrUnsupported
		}
		for _, k := range []string{"command", "args", "env", "cwd"} {
			if src[k] != nil {
				dst[k] = src[k]
			}
		}
		if id == catalog.Claude {
			dst["type"] = "stdio"
		}
		return dst, nil
	}
	if kind := src["type"]; kind != nil && kind != "http" && kind != "streamable-http" {
		return nil, ErrUnsupported
	}
	url := src["url"]
	if url == nil {
		url = src["serverUrl"]
	}
	if value, ok := url.(string); !ok || value == "" {
		return nil, ErrUnsupported
	}
	dst["url"] = url
	if id == catalog.Claude {
		dst["type"] = "http"
	}
	headers := src["headers"]
	if headers == nil {
		headers = src["http_headers"]
	}
	if headers != nil {
		if id == catalog.Codex {
			dst["http_headers"] = headers
		} else {
			dst["headers"] = headers
		}
	}
	return dst, nil
}
