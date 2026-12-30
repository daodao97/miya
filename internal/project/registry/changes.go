package registry

import (
	"path/filepath"

	projectmodel "miya/internal/project/model"
)

func Remember(projects []projectmodel.Project, path string) ([]projectmodel.Project, bool) {
	for _, p := range projects {
		if p.Path == path {
			return projects, false
		}
	}
	pinned, unpinned := SplitPinned(projects)
	out := make([]projectmodel.Project, 0, len(projects)+1)
	out = append(out, pinned...)
	out = append(out, projectmodel.Project{Name: filepath.Base(path), Path: path})
	out = append(out, unpinned...)
	return out, true
}

func Rename(projects []projectmodel.Project, path, name string) ([]projectmodel.Project, bool) {
	items := append([]projectmodel.Project(nil), projects...)
	for i := range items {
		if items[i].Path == path {
			items[i].Name = name
			return items, true
		}
	}
	return projects, false
}

func Remove(projects []projectmodel.Project, path string) []projectmodel.Project {
	items := append([]projectmodel.Project(nil), projects...)
	out := items[:0]
	for _, p := range items {
		if p.Path != path {
			out = append(out, p)
		}
	}
	return out
}
