package approval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"miya/internal/textutil"
)

// Request is an approval request as the agent sent it.
type Request struct {
	// Tool is Claude Code's tool name, Input its input; Tool is empty for a
	// Codex request.
	Tool  string
	Input json.RawMessage
	// Command is what the request asks for, for the record.
	Command string
}

// BashCommand is the command of a Claude Bash request.
func BashCommand(ask Request) string {
	var in struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(ask.Input, &in)
	return in.Command
}

// Classify says whether a request stays in dir, the directory the agent
// works in, and names what it asks for.
func Classify(dir string, ask Request) (bool, string) {
	if ask.Tool == "" {
		// Codex asks only for what its workspace sandbox does not allow.
		return false, textutil.FirstNonEmpty(strings.TrimSpace(ask.Command), "an action outside the sandbox")
	}
	var in struct {
		Command      string `json:"command"`
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		URL          string `json:"url"`
	}
	_ = json.Unmarshal(ask.Input, &in)
	switch ask.Tool {
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		path := textutil.FirstNonEmpty(in.FilePath, in.NotebookPath)
		return path != "" && within(dir, path), ask.Tool + " " + path
	case "Bash":
		return in.Command != "" && !OutsideCommand(in.Command), in.Command
	}
	return false, strings.TrimSpace(ask.Tool + " " + in.URL)
}

// within reports whether path is dir or below it, resolving symlinks on
// existing paths (or nearest existing ancestor, including dangling symlinks)
// before comparing.
func within(dir, path string) bool {
	if dir == "" {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	resolvedDir, ok := resolveSymlinks(dir, 40)
	if !ok {
		return false
	}
	resolvedPath, ok := resolveSymlinks(path, 40)
	if !ok {
		return false
	}
	rel, err := filepath.Rel(resolvedDir, resolvedPath)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolveSymlinks(p string, maxHops int) (string, bool) {
	if maxHops <= 0 {
		return "", false
	}
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved, true
	}
	var tail []string
	cur := clean
	for {
		if target, err := os.Readlink(cur); err == nil {
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(cur), target)
			}
			for i := len(tail) - 1; i >= 0; i-- {
				target = filepath.Join(target, tail[i])
			}
			return resolveSymlinks(target, maxHops-1)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean, true
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), true
		}
	}
}
