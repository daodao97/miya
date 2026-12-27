package transcript

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DiscoverProjectsIn returns existing project directories found in configDir's
// local projects folder, ordered by most recently active first.
func DiscoverProjectsIn(configDir string, limit int) []string {
	root := ConfigDirFor(configDir)
	if root == "" {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(root, "projects"))
	if err != nil {
		return nil
	}
	type candidate struct {
		path string
		mod  time.Time
	}
	var dirs []candidate
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		dirs = append(dirs, candidate{
			path: filepath.Join(root, "projects", entry.Name()),
			mod:  info.ModTime(),
		})
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].mod.After(dirs[j].mod) })
	// Bound scanning on machines with many historical Claude Code folders.
	maxScan := 32
	if limit > 0 && limit*3 > maxScan {
		maxScan = limit * 3
	}
	if len(dirs) > maxScan {
		dirs = dirs[:maxScan]
	}
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		cwd := projectCwdFromDir(d.path)
		if cwd == "" || seen[cwd] {
			continue
		}
		st, err := os.Stat(cwd)
		if err != nil || !st.IsDir() {
			continue
		}
		seen[cwd] = true
		out = append(out, cwd)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// DiscoverProjects returns existing project directories found in Claude Code's
// local projects folder, ordered by most recently active first.
func DiscoverProjects(limit int) []string {
	return DiscoverProjectsIn("", limit)
}

func projectCwdFromDir(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	type fileInfo struct {
		path string
		mod  time.Time
	}
	var files []fileInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, fileInfo{path: filepath.Join(dir, e.Name()), mod: info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	for i, f := range files {
		if i >= 3 {
			break
		}
		var cwd string
		_ = ReadLines(f.path, 64<<10, func(e Entry) bool {
			if c := strings.TrimSpace(e.Cwd); c != "" {
				cwd = c
				return false
			}
			return true
		})
		if cwd != "" {
			return filepath.Clean(cwd)
		}
	}
	return ""
}
