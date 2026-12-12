package extensions

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"miya/internal/agent/catalog"
)

// DeleteTarget is one actual installation, not an empty checkbox. Keep a
// snapshot of its identity so confirmation cannot delete a replacement.
type DeleteTarget struct {
	Agent                  string
	Disabled, Shared, Link bool

	kind         Kind
	name         string
	version      [sha256.Size]byte
	file, marker os.FileInfo
}

func (t DeleteTarget) client() (client, error) {
	if _, ok := catalog.Lookup(t.Agent); ok {
		return local(t.Agent)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return client{}, err
	}
	for _, c := range externalClients(home) {
		if c.id == t.Agent {
			return c, nil
		}
	}
	return client{}, os.ErrInvalid
}

type targets map[string][]DeleteTarget

func (t targets) addServer(c client, cfg *config, name string) {
	if !validName(name) || name == "miya" {
		return
	}
	s := cfg.servers[name]
	version, err := serverVersion(c, cfg, name)
	if err == nil {
		t[name] = append(t[name], DeleteTarget{Agent: c.id, Disabled: s == nil || !s.enabled(c.id), kind: MCP, name: name, version: version})
	}
}

func serverVersion(c client, cfg *config, name string) ([sha256.Size]byte, error) {
	data, err := json.Marshal([]any{c.config, cfg.servers[name], cfg.parked[name]})
	return sha256.Sum256(data), err
}

func (t targets) addSkill(c client, dir, name string) {
	if !validName(name) {
		return
	}
	shared := dir == c.sharedDir()
	if shared {
		for _, target := range t[name] {
			if target.Shared {
				return
			}
		}
	}
	// Never remove a private entry through a redirected skills directory.
	// In particular it could be an alias of ~/.agents/skills.
	parent, err := os.Lstat(dir)
	if err != nil || !parent.IsDir() {
		return
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err != nil {
		return
	}
	marker, err := os.Stat(filepath.Join(path, "SKILL.md"))
	if err != nil || !marker.Mode().IsRegular() {
		return
	}
	t[name] = append(t[name], DeleteTarget{
		Agent: c.id, Disabled: dir == c.skillDir(false), Shared: shared, Link: info.Mode()&os.ModeSymlink != 0,
		kind: Skill, name: name, file: info, marker: marker,
	})
}

// Delete applies a single row's confirmed selection. Plugin and built-in
// files never produce a target. Skills go through the platform's
// trash API, with no permanent deletion fallback.
func Delete(selection []DeleteTarget, trash func(string) error) error {
	if len(selection) == 0 {
		return os.ErrInvalid
	}
	for _, t := range selection {
		if t.kind != selection[0].kind || t.name != selection[0].name || !validName(t.name) {
			return os.ErrInvalid
		}
	}
	if selection[0].kind == Skill {
		return deleteSkills(selection, trash)
	}
	if selection[0].kind != MCP {
		return os.ErrInvalid
	}
	mu.Lock()
	defer mu.Unlock()
	var edits []fileEdit
	seen := map[string]bool{}
	for _, t := range selection {
		c, err := t.client()
		if err != nil {
			return err
		}
		if seen[c.config] {
			return ErrConflict
		}
		seen[c.config] = true
		changes, err := t.serverEdits(c)
		if err != nil {
			return err
		}
		edits = append(edits, changes...)
	}
	for i, edit := range edits {
		if err := replace(edit.path, edit.before, edit.after); err != nil {
			// Undo only our own writes. Do not clobber concurrent native edits.
			for j := i - 1; j >= 0; j-- {
				e := edits[j]
				err = errors.Join(err, replace(e.path, e.after, e.before))
			}
			return err
		}
	}
	return nil
}

var ErrLinkedSkill = errors.New("another installed link needs this skill")
var ErrPartialDelete = errors.New("only some selected skills were moved to trash")

// Preflight the whole selection and check identity again before each move.
// The trash callback runs on the desktop event loop, which also runs Scan.
func deleteSkills(selection []DeleteTarget, trash func(string) error) error {
	if trash == nil {
		return ErrUnsupported
	}
	seen := map[string]bool{}
	var links, folders []DeleteTarget
	for _, t := range selection {
		path, err := t.skillPath()
		if err != nil {
			return err
		}
		if seen[path] {
			return ErrConflict
		}
		seen[path] = true
		if t.Link {
			links = append(links, t)
		} else {
			folders = append(folders, t)
		}
	}
	// An unselected client can have a link to another client's folder.
	// Removing the folder would silently break its installation too.
	if len(folders) > 0 {
		for _, row := range Scan().Skills {
			if row.Name != selection[0].name {
				continue
			}
			for _, target := range row.Targets {
				if !target.Link {
					continue
				}
				path, err := target.skillPath()
				if err != nil {
					return err
				}
				if seen[path] {
					continue
				}
				resolved, err := os.Stat(path)
				if err != nil {
					return ErrConflict
				}
				for _, folder := range folders {
					if os.SameFile(resolved, folder.file) {
						return ErrLinkedSkill
					}
				}
			}
		}
	}
	// Move links first while their targets can still be verified.
	for i, t := range append(links, folders...) {
		path, err := t.skillPath()
		if err == nil {
			err = trash(path)
		}
		if err != nil {
			if i > 0 {
				return errors.Join(ErrPartialDelete, err)
			}
			return err
		}
	}
	return nil
}

func (t DeleteTarget) skillPath() (string, error) {
	mu.Lock()
	defer mu.Unlock()
	c, err := t.client()
	if err != nil {
		return "", err
	}
	dir := c.skillDir(!t.Disabled)
	if t.Shared {
		dir = c.sharedDir()
	}
	if dir == "" || t.file == nil || t.marker == nil {
		return "", ErrUnsupported
	}
	path := filepath.Join(dir, t.name)
	parent, err := os.Lstat(dir)
	if err != nil || !parent.IsDir() {
		return "", ErrConflict
	}
	info, err := os.Lstat(path)
	if err != nil || !sameSkillFile(t.file, info) {
		return "", ErrConflict
	}
	marker, err := os.Stat(filepath.Join(path, "SKILL.md"))
	if err != nil || !sameSkillFile(t.marker, marker) {
		return "", ErrConflict
	}
	return path, nil
}

func sameSkillFile(old, current os.FileInfo) bool {
	return os.SameFile(old, current) && old.ModTime().Equal(current.ModTime()) && old.Size() == current.Size()
}

type fileEdit struct {
	path          string
	before, after []byte
}

func (t DeleteTarget) serverEdits(c client) ([]fileEdit, error) {
	if t.name == "miya" {
		return nil, ErrUnsupported
	}
	cfg, err := c.readServers()
	if err != nil {
		return nil, err
	}
	version, err := serverVersion(c, cfg, t.name)
	if err != nil || version != t.version {
		return nil, ErrConflict
	}
	var edits []fileEdit
	if cfg.servers[t.name] != nil {
		delete(cfg.servers, t.name)
		var next []byte
		if c.id == catalog.Codex {
			next, err = deleteTOML(cfg.raw, t.name)
		} else {
			next, err = cfg.jsonServers()
		}
		if err != nil {
			return nil, err
		}
		edits = append(edits, fileEdit{c.config, cfg.raw, next})
	}
	// Claude may have a parked copy as well after an interrupted toggle.
	if cfg.parked[t.name] != nil {
		delete(cfg.parked, t.name)
		data, err := json.Marshal(cfg.parked)
		if err != nil {
			return nil, err
		}
		edits = append(edits, fileEdit{c.parkedPath(), cfg.parkedRaw, data})
	}
	if len(edits) == 0 {
		return nil, ErrConflict
	}
	return edits, nil
}
