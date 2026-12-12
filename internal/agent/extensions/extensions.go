// Package extensions manages the local CLIs' user-wide MCP servers and skills.
// It never sends configuration (which can include credentials) to a workspace.
package extensions

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"miya/internal/agent/catalog"
	"miya/internal/agent/profile"
)

const Cua = "cua-driver"

var Agents = [...]string{catalog.Codex, catalog.Claude, catalog.Pi, catalog.Antigravity}

type Kind int

const (
	MCP Kind = iota
	Skill
)

type Cell struct {
	On     bool
	Locked bool
	Shared bool
}
type Row struct {
	Name  string
	Cells map[string]Cell
}
type List struct {
	Servers, Skills []Row
	Unreadable      []string
	MissingDriver   bool
}

type client struct {
	id, dir, config string
}

func local(id string) (client, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return client{}, err
	}
	d, err := profile.EffectiveHomeDir(profile.Profile{Agent: id, Legacy: true})
	if err != nil || d == "" {
		return client{}, os.ErrInvalid
	}
	var path string
	switch id {
	case catalog.Codex:
		path = filepath.Join(d, "config.toml")
	case catalog.Claude:
		path = filepath.Join(home, ".claude.json")
		if os.Getenv("CLAUDE_CONFIG_DIR") != "" {
			path = filepath.Join(d, ".claude.json")
		}
	case catalog.Pi:
		path = filepath.Join(d, "mcp.json")
	case catalog.Antigravity:
		d = filepath.Join(d, "config")
		path = filepath.Join(d, "mcp_config.json")
	default:
		return client{}, os.ErrInvalid
	}
	return client{id, d, path}, nil
}

var mu sync.Mutex
var ErrAmbiguous = errors.New("multiple server definitions")
var ErrConflict = errors.New("configuration changed")
var ErrUnsupported = errors.New("unsupported configuration")

type entries map[string]map[string]Cell

func (e entries) put(name, id string, c Cell) {
	if e[name] == nil {
		e[name] = map[string]Cell{}
	}
	e[name][id] = c
}
func (e entries) rows(failed map[string]bool) []Row {
	var rows []Row
	for name, cells := range e {
		for id := range failed {
			cells[id] = Cell{Locked: true}
		}
		rows = append(rows, Row{name, cells})
	}
	slices.SortFunc(rows, func(a, b Row) int {
		if a.Name == b.Name {
			return 0
		}
		if a.Name == Cua {
			return -1
		}
		if b.Name == Cua {
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return rows
}

func Scan() List {
	mu.Lock()
	defer mu.Unlock()
	var l List
	servers, skills := entries{Cua: {}}, entries{}
	failedMCP, failedSkills := map[string]bool{}, map[string]bool{}
	driver := driverPath()
	if validSkill(cuaSkill()) {
		skills[Cua] = map[string]Cell{}
	}
	for _, id := range Agents {
		c, err := local(id)
		if err != nil {
			failedMCP[id], failedSkills[id] = true, true
		} else {
			cfg, err := c.readServers()
			if err != nil {
				failedMCP[id] = true
			} else {
				for name := range cfg.parked {
					if name != "miya" {
						servers.put(name, id, Cell{})
					}
				}
				for name, s := range cfg.servers {
					if name != "miya" {
						servers.put(name, id, Cell{On: s.enabled(id)})
					}
				}
				if _, exists := servers[Cua][id]; driver == "" && !exists {
					l.MissingDriver = true
					servers.put(Cua, id, Cell{Locked: true})
				}
			}
			if err := c.skills(skills); err != nil {
				failedSkills[id] = true
			}
		}
		if failedMCP[id] || failedSkills[id] {
			l.Unreadable = append(l.Unreadable, id)
		}
	}
	l.Servers = servers.rows(failedMCP)
	l.Skills = skills.rows(failedSkills)
	return l
}

// Set re-reads the target at click time and never overwrites an existing
// definition with another agent's version.
func Set(kind Kind, name, id string, on bool) error {
	mu.Lock()
	defer mu.Unlock()
	if !validName(name) {
		return os.ErrInvalid
	}
	c, err := local(id)
	if err != nil {
		return err
	}
	switch kind {
	case MCP:
		if name != "miya" {
			return c.setServer(name, on)
		}
	case Skill:
		return c.setSkill(name, on)
	}
	return os.ErrInvalid
}

func validName(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "\x00\r\n")
}
