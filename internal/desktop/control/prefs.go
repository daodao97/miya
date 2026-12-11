package control

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// The pointer mode is a phone-local preference; it is never sent to the Mac.
var desktopPrefsMu sync.Mutex

type desktopPrefs struct {
	PointerMode string `json:"pointerMode"`
	TouchMode   string `json:"touchMode,omitempty"`
}

func validPointerMode(mode string) bool { return mode == "trackpad" || mode == "touch" }

func validTouchMode(mode string) bool { return mode == "move" || mode == "scroll" || mode == "drag" }

func ReadPrefs(path string) desktopPrefs {
	prefs := desktopPrefs{PointerMode: "trackpad", TouchMode: "move"}
	if path == "" {
		return prefs
	}
	desktopPrefsMu.Lock()
	data, err := os.ReadFile(path)
	desktopPrefsMu.Unlock()
	var saved desktopPrefs
	if err == nil && json.Unmarshal(data, &saved) == nil {
		if validPointerMode(saved.PointerMode) {
			prefs.PointerMode = saved.PointerMode
		}
		if validTouchMode(saved.TouchMode) {
			prefs.TouchMode = saved.TouchMode
		}
	}
	return prefs
}

func WritePrefs(path, mode string) error {
	if path == "" || !validPointerMode(mode) {
		return nil
	}
	prefs := ReadPrefs(path)
	prefs.PointerMode = mode
	return writeDesktopPrefs(path, prefs)
}

func WriteTouchMode(path, touchMode string) error {
	if path == "" || !validTouchMode(touchMode) {
		return nil
	}
	prefs := ReadPrefs(path)
	prefs.TouchMode = touchMode
	return writeDesktopPrefs(path, prefs)
}

func writeDesktopPrefs(path string, prefs desktopPrefs) error {
	data, _ := json.Marshal(prefs)
	desktopPrefsMu.Lock()
	defer desktopPrefsMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
