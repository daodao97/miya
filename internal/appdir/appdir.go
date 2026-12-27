// Package appdir locates the directory where Miya keeps its service state.
package appdir

import (
	"os"
	"path/filepath"
)

// DefaultIsolatedName may be set at link time (-X miya/internal/appdir.DefaultIsolatedName=Miya-NSGo)
// when packaging a side-by-side app bundle so it keeps its own state, socket,
// and caches without colliding with the primary Miya installation.
var DefaultIsolatedName string

// Dir keeps the service's lock, socket and log: $MIYA_ISOLATED_DIR for an
// isolated instance, else $MIYA_DIR, else DefaultIsolatedName (if set) or Miya
// in the user's configuration directory.
func Dir() string {
	if d := os.Getenv("MIYA_ISOLATED_DIR"); d != "" {
		return d
	}
	if d := os.Getenv("MIYA_DIR"); d != "" {
		return d
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = os.TempDir()
	}
	name := "Miya"
	if DefaultIsolatedName != "" {
		name = DefaultIsolatedName
	}
	return filepath.Join(base, name)
}

// Isolated reports whether this instance uses an isolated directory of its own
// (via MIYA_ISOLATED_DIR or a side-by-side DefaultIsolatedName build).
// An isolated instance keeps all of Miya's state in Dir and leaves the
// user's login items alone; agents' own files, such as ~/.codex/config.toml,
// stay shared. MIYA_DIR alone does not isolate: a server keeps its service
// state there and its settings and history where they always were.
func Isolated() bool {
	return os.Getenv("MIYA_ISOLATED_DIR") != "" || DefaultIsolatedName != ""
}

// File is where Miya keeps one of its files that predate Dir:
// ~/.codex/name for the installed app, so existing state keeps working, or
// Dir()/name for an isolated instance. It is "" without a home directory.
func File(name string) string {
	if Isolated() {
		return filepath.Join(Dir(), name)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".codex", name)
}
