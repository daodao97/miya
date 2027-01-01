package desktopui

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/controller"
	"miya/internal/widgets"
)

func TestSettingsWindowFollowsAppearanceSwitch(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	defer widgets.ApplyDesktopPalette(false)
	c := controller.NewMirrorController()
	defer c.Cancel()
	app := NewChatAppWithController(c)
	app.Appearance = "light"
	hub := app.EnsureDesktopWorkspaces()

	tt := ui.NewTester(hub.settingsWindowView, 780, 700)
	defer tt.Close()
	tt.Advance(200 * time.Millisecond)

	sample := func() color.RGBA {
		img := tt.Image()
		// Sample neutral canvas area near bottom-left of settings window.
		return color.RGBAModel.Convert(img.At(120, 620)).(color.RGBA)
	}
	lightPx := sample()
	if lightPx.R < 200 || lightPx.G < 200 || lightPx.B < 200 {
		t.Fatalf("expected light settings canvas, got %+v", lightPx)
	}

	app.setAppearance("dark")
	tt.Advance(200 * time.Millisecond)
	darkPx := sample()
	if darkPx.R > 80 || darkPx.G > 80 || darkPx.B > 80 {
		t.Fatalf("settings window stayed light after switching to dark mode: got %+v", darkPx)
	}
	if dir := os.Getenv("MIYA_SNAPSHOT"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err == nil {
			if f, err := os.Create(filepath.Join(dir, "settings-window-dark.png")); err == nil {
				_ = png.Encode(f, tt.Image())
				_ = f.Close()
			}
		}
	}

	app.setAppearance("light")
	tt.Advance(200 * time.Millisecond)
	backPx := sample()
	if backPx.R < 200 || backPx.G < 200 || backPx.B < 200 {
		t.Fatalf("settings window did not return to light mode: got %+v", backPx)
	}
	if dir := os.Getenv("MIYA_SNAPSHOT"); dir != "" {
		if f, err := os.Create(filepath.Join(dir, "settings-window-light.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}
}
