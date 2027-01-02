package mobile

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"miya/internal/appdir"
	"miya/internal/fsutil"
)

var (
	mobileClientIDMu  sync.Mutex
	cachedMobileID    string
	cachedMobileIDDir string
)

func (m *App) localClientIdentity() (id, name, osName string) {
	osName = runtime.GOOS
	if m != nil && m.platformOS != "" {
		osName = m.platformOS
	}
	host, _ := os.Hostname()
	name = strings.TrimSuffix(strings.TrimSpace(host), ".local")
	if strings.EqualFold(name, "localhost") || name == "127.0.0.1" {
		name = ""
	}
	if name == "" {
		switch osName {
		case "ios":
			name = "iPhone"
		case "android":
			name = "Android"
		}
	}

	dir := appdir.Dir()
	mobileClientIDMu.Lock()
	defer mobileClientIDMu.Unlock()
	if cachedMobileID != "" && cachedMobileIDDir == dir {
		return cachedMobileID, name, osName
	}
	path := ""
	if dir != "" {
		path = filepath.Join(dir, "client-id")
		if raw, err := os.ReadFile(path); err == nil {
			if saved := strings.TrimSpace(string(raw)); saved != "" {
				cachedMobileID, cachedMobileIDDir = saved, dir
				return saved, name, osName
			}
		}
	}
	var b [16]byte
	_, _ = rand.Read(b[:])
	id = hex.EncodeToString(b[:])
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err == nil {
			_ = fsutil.WritePrivateFileIfChanged(path, []byte(id+"\n"))
		}
	}
	cachedMobileID, cachedMobileIDDir = id, dir
	return id, name, osName
}
