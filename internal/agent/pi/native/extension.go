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

//go:embed assets/miya-questions.ts
var questionSource []byte

// EnsureExtension writes Miya's provider extension where pi can load it and
// returns its path. It holds no credentials.
func EnsureExtension() (string, error) {
	return extensionFile("miya-provider.ts", extensionSource)
}

func extensionFile(name string, source []byte) (string, error) {
	dir := appdir.Dir()
	if dir == "" {
		return "", os.ErrNotExist
	}
	path := filepath.Join(dir, "pi", name)
	if err := fsutil.WritePrivateFileIfChanged(path, source); err != nil {
		return "", err
	}
	return path, nil
}
