package registry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"miya/internal/appdir"
	"miya/internal/chat/model"
	"miya/internal/fsutil"
	projectmodel "miya/internal/project/model"
)

func pinnedProjectsPath() string { return appdir.File("quickgui-pinned-projects.json") }

// LoadPinnedProjects reads the user's pinned project paths in pinned order.
func LoadPinnedProjects() []string {
	var paths []string
	data, err := os.ReadFile(pinnedProjectsPath())
	if err != nil || json.Unmarshal(data, &paths) != nil {
		return nil
	}
	seen := make(map[string]bool, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		p, _ = filepath.Abs(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// SavePinnedProjects persists the user's pinned project paths atomically.
func SavePinnedProjects(paths []string) {
	path := pinnedProjectsPath()
	if path == "" {
		return
	}
	seen := make(map[string]bool, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		p, _ = filepath.Abs(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	_ = fsutil.WritePrivateJSON(path, out)
}

// PinnedPaths returns the pinned project paths in their current order.
func PinnedPaths(projects []projectmodel.Project) []string {
	var out []string
	for _, p := range projects {
		if p.Pinned && p.Path != "" {
			out = append(out, p.Path)
		}
	}
	return out
}

// ApplyPinned marks pinned projects and moves them to the front in pinned
// order while keeping unpinned projects in their existing relative order.
// When pinned is empty, every project's Pinned flag is cleared and the
// existing order is returned unchanged.
func ApplyPinned(projects []projectmodel.Project, pinned []string) []projectmodel.Project {
	if len(projects) == 0 {
		return projects
	}
	if len(pinned) == 0 {
		out := make([]projectmodel.Project, len(projects))
		for i, p := range projects {
			p.Pinned = false
			out[i] = p
		}
		return out
	}
	byPath := make(map[string]projectmodel.Project, len(projects))
	for _, p := range projects {
		p.Pinned = false
		byPath[p.Path] = p
	}
	out := make([]projectmodel.Project, 0, len(projects))
	used := make(map[string]bool, len(pinned))
	for _, raw := range pinned {
		clean, _ := filepath.Abs(strings.TrimSpace(raw))
		if clean == "" || used[clean] {
			continue
		}
		if p, ok := byPath[clean]; ok {
			p.Pinned = true
			out = append(out, p)
			used[clean] = true
		}
	}
	for _, p := range projects {
		if used[p.Path] {
			continue
		}
		p.Pinned = false
		out = append(out, p)
	}
	return out
}

// TogglePinned pins or unpins path while keeping all pinned projects at the
// front in their pinned order.
func TogglePinned(projects []projectmodel.Project, path string) ([]projectmodel.Project, bool) {
	path, _ = filepath.Abs(strings.TrimSpace(path))
	idx := -1
	for i, p := range projects {
		if p.Path == path {
			idx = i
			break
		}
	}
	if idx < 0 {
		return projects, false
	}
	pinned := PinnedPaths(projects)
	if projects[idx].Pinned {
		pinned = slices.DeleteFunc(pinned, func(s string) bool { return s == path })
	} else {
		pinned = append(pinned, path)
	}
	return ApplyPinned(projects, pinned), true
}

// SortPreservingPinned keeps pinned projects at the front in their pinned
// order and stably sorts only the unpinned tail.
func SortPreservingPinned(projects []projectmodel.Project, lessUnpinned func(a, b projectmodel.Project) bool) []projectmodel.Project {
	out := append([]projectmodel.Project(nil), projects...)
	pinned := make([]projectmodel.Project, 0, len(out))
	unpinned := make([]projectmodel.Project, 0, len(out))
	for _, p := range out {
		if p.Pinned {
			pinned = append(pinned, p)
		} else {
			unpinned = append(unpinned, p)
		}
	}
	if len(unpinned) > 1 && lessUnpinned != nil {
		sort.SliceStable(unpinned, func(i, j int) bool {
			return lessUnpinned(unpinned[i], unpinned[j])
		})
	}
	return append(pinned, unpinned...)
}

// SplitPinned splits projects into pinned and unpinned slices in order.
func SplitPinned(projects []projectmodel.Project) (pinned, unpinned []projectmodel.Project) {
	for _, p := range projects {
		if p.Pinned {
			pinned = append(pinned, p)
		} else {
			unpinned = append(unpinned, p)
		}
	}
	return pinned, unpinned
}

// SplitPinnedSnapshots splits mobile project snapshots into pinned and unpinned.
func SplitPinnedSnapshots(projects []model.ProjectSnapshot) (pinned, unpinned []model.ProjectSnapshot) {
	for _, p := range projects {
		if p.Pinned {
			pinned = append(pinned, p)
		} else {
			unpinned = append(unpinned, p)
		}
	}
	return pinned, unpinned
}

// MatchingProjects filters projects by case-insensitive substring match on
// project name or path, including projects that have zero conversations.
func MatchingProjects(projects []model.ProjectSnapshot, query string) []model.ProjectSnapshot {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	var out []model.ProjectSnapshot
	for _, p := range projects {
		name := strings.ToLower(p.Name)
		path := strings.ToLower(p.Path)
		if strings.Contains(name, q) || strings.Contains(path, q) {
			out = append(out, p)
		}
	}
	return out
}
