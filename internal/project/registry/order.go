package registry

import (
	"encoding/json"
	"os"

	"miya/internal/appdir"
	"miya/internal/fsutil"
	projectmodel "miya/internal/project/model"
)

func projectOrderPath() string { return appdir.File("quickgui-project-order.json") }

func RestoreProjectOrder(projects []projectmodel.Project) []projectmodel.Project {
	var paths []string
	data, err := os.ReadFile(projectOrderPath())
	if err != nil || json.Unmarshal(data, &paths) != nil {
		return projects
	}
	byPath := make(map[string]projectmodel.Project, len(projects))
	for _, p := range projects {
		byPath[p.Path] = p
	}
	out := make([]projectmodel.Project, 0, len(projects))
	for _, path := range paths {
		if p, ok := byPath[path]; ok {
			out = append(out, p)
			delete(byPath, path)
		}
	}
	for _, p := range projects {
		if _, ok := byPath[p.Path]; ok {
			out = append(out, p)
			delete(byPath, p.Path)
		}
	}
	return out
}

func SaveProjectOrder(projects []projectmodel.Project) {
	path := projectOrderPath()
	if path == "" {
		return
	}
	paths := make([]string, 0, len(projects))
	for _, p := range projects {
		paths = append(paths, p.Path)
	}
	// Replace atomically so an interrupted write cannot lose the saved order.
	_ = fsutil.WritePrivateJSON(path, paths)
}
