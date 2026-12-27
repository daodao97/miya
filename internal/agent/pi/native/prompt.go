package pi

import (
	_ "embed"
	"path/filepath"
	"slices"

	"miya/internal/appdir"
	"miya/internal/fsutil"
)

//go:embed assets/miya-system.md
var systemPromptSource []byte

// systemPromptArgs replaces pi's default prompt while leaving its project
// context and skills loading intact. An explicit launch-command override wins.
func systemPromptArgs(args []string) ([]string, error) {
	if slices.Contains(args, "--system-prompt") {
		return args, nil
	}
	path, err := ensureSystemPrompt()
	if err != nil {
		return nil, err
	}
	return append(slices.Clone(args), "--system-prompt", path), nil
}

func ensureSystemPrompt() (string, error) {
	path := filepath.Join(appdir.Dir(), "pi", "miya-system.md")
	// Multiple conversations can start together; publish only a complete file.
	if err := fsutil.WritePrivateFileIfChanged(path, systemPromptSource); err != nil {
		return "", err
	}
	return path, nil
}
