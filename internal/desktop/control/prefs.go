package control

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// All viewers on this phone share these preferences.
var desktopPrefsMu sync.Mutex

type desktopPrefs struct {
	PointerMode        string `json:"pointerMode"`
	TouchMode          string `json:"touchMode,omitempty"`
	DataSaver          bool   `json:"dataSaver,omitempty"`
	PreferPhoneDisplay bool   `json:"preferPhoneDisplay,omitempty"`
}

func validPointerMode(mode string) bool { return mode == "trackpad" || mode == "touch" }

func validTouchMode(mode string) bool { return mode == "move" || mode == "scroll" || mode == "drag" }

func ReadPrefs(path string) desktopPrefs {
	desktopPrefsMu.Lock()
	defer desktopPrefsMu.Unlock()
	return readDesktopPrefs(path)
}

func readDesktopPrefs(path string) desktopPrefs {
	prefs := desktopPrefs{PointerMode: "trackpad", TouchMode: "move"}
	if path == "" {
		return prefs
	}
	data, err := os.ReadFile(path)
	var saved desktopPrefs
	if err == nil && json.Unmarshal(data, &saved) == nil {
		prefs.DataSaver = saved.DataSaver
		prefs.PreferPhoneDisplay = saved.PreferPhoneDisplay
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
	return updateDesktopPrefs(path, func(p *desktopPrefs) { p.PointerMode = mode })
}

func WriteTouchMode(path, touchMode string) error {
	if path == "" || !validTouchMode(touchMode) {
		return nil
	}
	return updateDesktopPrefs(path, func(p *desktopPrefs) { p.TouchMode = touchMode })
}

func WriteDataSaver(path string, enabled bool) error {
	if path == "" {
		return nil
	}
	return updateDesktopPrefs(path, func(p *desktopPrefs) { p.DataSaver = enabled })
}

func WritePreferPhoneDisplay(path string, enabled bool) error {
	if path == "" {
		return nil
	}
	return updateDesktopPrefs(path, func(p *desktopPrefs) { p.PreferPhoneDisplay = enabled })
}

// Touch and picture settings may be saved concurrently. Keep each read,
// change and write together so changing one never reverts another.
func updateDesktopPrefs(path string, update func(*desktopPrefs)) error {
	desktopPrefsMu.Lock()
	defer desktopPrefsMu.Unlock()
	prefs := readDesktopPrefs(path)
	update(&prefs)
	data, _ := json.Marshal(prefs)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
