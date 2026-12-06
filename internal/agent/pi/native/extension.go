package pi

import (
	_ "embed"
	"os"
	"path/filepath"

	"miya/internal/appdir"
	"miya/internal/fsutil"
)

//go:embed assets/miya-provider.ts
var extensionSource []byte

// EnsureExtension writes Miya's provider extension where pi can load it and
// returns its path. It holds no credentials.
func EnsureExtension() (string, error) {
	dir := appdir.Dir()
	if dir == "" {
		return "", os.ErrNotExist
	}
	path := filepath.Join(dir, "pi", "miya-provider.ts")
	if err := fsutil.WritePrivateFileIfChanged(path, extensionSource); err != nil {
		return "", err
	}
	return path, nil
}
