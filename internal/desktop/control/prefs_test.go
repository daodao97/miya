package control

import (
	"path/filepath"
	"testing"

	"miya/internal/desktop"
)

func TestDesktopInputAcceptsCursorMove(t *testing.T) {
	if err := (desktop.Input{Kind: "move", X: .5, Y: .5}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (desktop.Input{Kind: "move", X: 1.5}).Validate(); err == nil {
		t.Fatal("out-of-range move accepted")
	}
}

func TestDesktopPrefsRememberPointerModeOnPhone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs", "desktop-control.json")
	if got := ReadPrefs(path); got.PointerMode != "trackpad" || got.TouchMode != "move" {
		t.Fatalf("default prefs = %+v", got)
	}
	if err := WritePrefs(path, "touch"); err != nil || ReadPrefs(path).PointerMode != "touch" {
		t.Fatal("touch mode not remembered", err)
	}
	if err := WriteTouchMode(path, "scroll"); err != nil {
		t.Fatal(err)
	}
	if got := ReadPrefs(path); got.PointerMode != "touch" || got.TouchMode != "scroll" {
		t.Fatalf("touch sub-mode or pointer mode lost: %+v", got)
	}
	if err := WritePrefs(path, "trackpad"); err != nil || ReadPrefs(path).TouchMode != "scroll" {
		t.Fatalf("pointer mode update lost touch sub-mode: %+v", ReadPrefs(path))
	}
	if err := WritePrefs(path, "bogus"); err != nil || ReadPrefs(path).PointerMode != "trackpad" {
		t.Fatal("invalid mode overwrote the preference", err)
	}
	if err := WriteTouchMode(path, "bogus"); err != nil || ReadPrefs(path).TouchMode != "scroll" {
		t.Fatal("invalid touch sub-mode overwrote the preference", err)
	}
}

func TestDesktopDataSaverPreference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desktop-control.json")
	if err := WritePrefs(path, "touch"); err != nil || ReadPrefs(path).DataSaver {
		t.Fatal("data saver should be off by default", err)
	}
	if err := WriteDataSaver(path, true); err != nil {
		t.Fatal(err)
	}
	if err := WriteTouchMode(path, "drag"); err != nil {
		t.Fatal(err)
	}
	if got := ReadPrefs(path); got.PointerMode != "touch" || got.TouchMode != "drag" || !got.DataSaver {
		t.Fatalf("picture and pointer preferences should be independent: %+v", got)
	}
	if err := WriteDataSaver(path, false); err != nil || ReadPrefs(path).DataSaver {
		t.Fatal("automatic quality did not persist", err)
	}
}
