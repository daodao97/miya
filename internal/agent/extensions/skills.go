package extensions

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"miya/internal/agent/catalog"
)

func cuaSkill() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".cua-driver", "skills", Cua)
}
func validSkill(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(path, "SKILL.md"))
	return err == nil && info.Mode().IsRegular()
}

func (c client) skillDir(on bool) string {
	if on {
		return filepath.Join(c.dir, "skills")
	}
	// A sibling preserves relative symlink targets and keeps disabled files
	// outside recursive skill discovery.
	return filepath.Join(c.dir, "skills.miya-disabled")
}
func (c client) sharedDir() string {
	if c.id == catalog.Claude {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".agents", "skills")
}
func (c client) skills(out entries) error {
	for _, dir := range []string{c.skillDir(false), c.skillDir(true), c.sharedDir()} {
		if dir == "" {
			continue
		}
		files, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, f := range files {
			if !strings.HasPrefix(f.Name(), ".") && validSkill(filepath.Join(dir, f.Name())) {
				out.put(f.Name(), c.id, Cell{On: dir != c.skillDir(false), Shared: dir == c.sharedDir()})
			}
		}
	}
	return nil
}

func (c client) setSkill(name string, on bool) error {
	if shared := c.sharedDir(); shared != "" && validSkill(filepath.Join(shared, name)) {
		return ErrUnsupported
	}
	dst := filepath.Join(c.skillDir(on), name)
	src := filepath.Join(c.skillDir(!on), name)
	if validSkill(dst) && !validSkill(src) {
		return nil
	}
	if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
		return ErrConflict
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	if validSkill(src) {
		return os.Rename(src, dst)
	}
	if !on {
		return ErrConflict
	}
	if _, err := os.Lstat(src); !errors.Is(err, os.ErrNotExist) {
		return ErrConflict
	}
	if name == Cua && validSkill(cuaSkill()) {
		return os.Symlink(cuaSkill(), dst)
	}
	// A new agent gets an independent copy, so disabling the original
	// later cannot break this agent's skill.
	for _, id := range Agents {
		other, err := local(id)
		if err != nil {
			continue
		}
		for _, dir := range []string{other.skillDir(true), other.skillDir(false), other.sharedDir()} {
			if dir == "" {
				continue
			}
			path := filepath.Join(dir, name)
			if !validSkill(path) {
				continue
			}
			tmp, err := os.MkdirTemp(c.dir, ".miya-skill-*")
			if err != nil {
				return err
			}
			defer os.RemoveAll(tmp)
			if err = os.CopyFS(tmp, os.DirFS(path)); err != nil {
				return err
			}
			if _, err = os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
				return ErrConflict
			}
			return os.Rename(tmp, dst)
		}
	}
	return ErrConflict
}

// DisableShared takes a skill out of shared discovery only after the user
// confirms. Keep the original directory (or link) intact and give every
// reader its own switch. Existing private definitions take precedence.
func DisableShared(name, id string) (err error) {
	mu.Lock()
	defer mu.Unlock()
	target, err := local(id)
	if err != nil || !validName(name) || target.sharedDir() == "" {
		return os.ErrInvalid
	}
	shared := filepath.Join(target.sharedDir(), name)
	saved := filepath.Join(target.sharedDir()+".miya-shared", name)
	if !validSkill(shared) {
		return ErrConflict
	}
	if _, err := os.Lstat(saved); !errors.Is(err, os.ErrNotExist) {
		return ErrConflict
	}
	if err = os.MkdirAll(filepath.Dir(saved), 0700); err != nil {
		return err
	}

	var added, existing []string
	moved := false
	defer func() {
		if err == nil {
			return
		}
		if moved {
			if restore := os.Rename(saved, shared); restore != nil {
				err = errors.Join(err, restore)
				return
			}
		}
		for _, path := range added {
			if link, e := os.Readlink(path); e == nil && link == saved {
				err = errors.Join(err, os.Remove(path))
			}
		}
	}()
	own := false
	for _, agent := range Agents {
		c, e := local(agent)
		if e != nil {
			return e
		}
		active := filepath.Join(c.skillDir(true), name)
		if validSkill(active) {
			existing = append(existing, active)
			if agent == id {
				own = true
			}
			continue
		}
		if c.sharedDir() == "" {
			continue
		}
		dst := filepath.Join(c.skillDir(agent != id), name)
		if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		if err = os.Symlink(saved, dst); err != nil {
			return err
		}
		added = append(added, dst)
	}
	if err = os.Rename(shared, saved); err != nil {
		return err
	}
	moved = true
	// An existing private link might depend on the old shared path.
	for _, path := range append(existing, added...) {
		if !validSkill(path) {
			return ErrConflict
		}
	}
	if own {
		return target.setSkill(name, false)
	}
	return nil
}
