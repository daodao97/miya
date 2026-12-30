package delegation

import (
	"path"
	"path/filepath"
	"slices"
	"strings"
)

func normalizeWritePaths(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > 50 {
		return nil, errCode("INVALID_ARGUMENT", "write_paths may declare at most 50 paths")
	}
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		s := strings.TrimSpace(p)
		if s == "" {
			continue
		}
		s = strings.ReplaceAll(s, "\\", "/")
		if s == "*" || s == "." || s == "./" {
			s = "."
		} else {
			if strings.HasPrefix(s, "/") || filepath.IsAbs(s) {
				return nil, errCode("INVALID_ARGUMENT", "write_paths must be workspace-relative paths")
			}
			s = path.Clean(s)
			if s == ".." || strings.HasPrefix(s, "../") {
				return nil, errCode("INVALID_ARGUMENT", "write_paths cannot escape the workspace")
			}
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out, nil
}

// WritePathsOverlap reports whether two normalized workspace-relative write
// scopes overlap (same file, ancestor/descendant directory, or whole workspace ".").
func WritePathsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == "." || b == "." || a == b {
		return true
	}
	return strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func firstOverlappingWritePath(a, b []string) (string, bool) {
	for _, x := range a {
		for _, y := range b {
			if WritePathsOverlap(x, y) {
				if x == "." {
					return y, true
				}
				return x, true
			}
		}
	}
	return "", false
}
