package workspaces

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
	svcproto "miya/internal/service/protocol"
)

var (
	clientIDMu     sync.Mutex
	cachedClientID string
	cachedClientAt string
)

func stableClientID() string {
	dir := appdir.Dir()
	clientIDMu.Lock()
	defer clientIDMu.Unlock()
	if cachedClientID != "" && cachedClientAt == dir {
		return cachedClientID
	}
	path := ""
	if dir != "" {
		path = filepath.Join(dir, "client-id")
		if raw, err := os.ReadFile(path); err == nil {
			if id := strings.TrimSpace(string(raw)); id != "" {
				cachedClientID, cachedClientAt = id, dir
				return id
			}
		}
	}
	var b [16]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err == nil {
			_ = fsutil.WritePrivateFileIfChanged(path, []byte(id+"\n"))
		}
	}
	cachedClientID, cachedClientAt = id, dir
	return id
}

func localClientIdentity(probe bool) svcproto.ClientIdentity {
	host, _ := os.Hostname()
	host = strings.TrimSuffix(strings.TrimSpace(host), ".local")
	return svcproto.ClientIdentity{
		ID:    stableClientID(),
		Name:  host,
		OS:    runtime.GOOS,
		Kind:  "desktop",
		Probe: probe,
	}
}
