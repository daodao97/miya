package desktopui

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/controller"
	"miya/internal/prefs"
	projectmodel "miya/internal/project/model"
	svcproto "miya/internal/service/protocol"
)

func TestSidebarProjectIconReplacesFolderAfterLoading(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	logo := `<svg viewBox="0 0 24 24"><path d="M2 4h20v4H14v12h-4V8H2z"/></svg>`
	if err := os.WriteFile(filepath.Join(root, "logo.svg"), []byte(logo), 0644); err != nil {
		t.Fatal(err)
	}
	host := controller.NewMirrorController()
	defer host.Cancel()
	app := NewChatAppWithController(host)
	project := projectmodel.Project{Name: "Project", Path: root}
	view := ui.NewTester(func() { app.projectRow(project) }, 240, 40)
	if app.projectIcons[root] != nil || app.projectIconsShown() {
		t.Fatal("the project row must default to a folder")
	}
	settingsApp := NewChatAppWithController(host)
	settingsApp.WorkspaceHub = &DesktopWorkspaces{root: app}
	const settingsWidth = 500
	settings := ui.NewTester(settingsApp.projectIconSettings, float32(settingsWidth), 100)
	switchIcons := func() {
		t.Helper()
		label, ok := settings.Find(tr("Show project icons"))
		if !ok {
			t.Fatal("project icon setting is missing")
		}
		settings.ClickAt(ui.Point{X: settingsWidth - 12, Y: label.Y + label.H/2})
		view.Frame()
	}
	switchIcons()
	entry := app.projectIcons[root]
	if entry == nil {
		t.Fatal("the project row did not request its icon")
	}
	select {
	case <-entry.done:
	case <-time.After(3 * time.Second):
		t.Fatal("the project icon did not load")
	}
	// The test has waited for the loaded data. Publish its revision on the
	// test UI thread as the background loader does through Context.Post.
	app.Bump()
	view.Frame()
	if entry.bitmap == nil {
		t.Fatal("the project row did not render the logo")
	}
	withLogo := view.Image()
	switchIcons()
	if prefs.ProjectIconsShown() || NewChatAppWithController(host).projectIconsShown() {
		t.Fatal("turning off project icons did not persist")
	}
	if string(view.Image().Pix) == string(withLogo.Pix) {
		t.Fatal("turning off project icons did not restore the folder")
	}
	switchIcons()
	if !prefs.ProjectIconsShown() || !NewChatAppWithController(host).projectIconsShown() {
		t.Fatal("turning project icons back on did not persist")
	}
	if string(view.Image().Pix) != string(withLogo.Pix) {
		t.Fatal("turning project icons back on did not restore the logo")
	}

	// Remove the asset and expire the previous result to exercise the same row's fallback.
	if err := os.Remove(filepath.Join(root, "logo.svg")); err != nil {
		t.Fatal(err)
	}
	entry.expires = time.Time{}
	app.Bump()
	view.Frame()
	reloaded := app.projectIcons[root]
	if reloaded == entry {
		t.Fatal("the expired project icon was not requested again")
	}
	entry = reloaded
	select {
	case <-entry.done:
	case <-time.After(3 * time.Second):
		t.Fatal("the project icon did not refresh")
	}
	app.Bump()
	view.Frame()
	if entry.bitmap != nil {
		t.Fatal("the project row kept a deleted logo")
	}
	if fallback := view.Image(); string(fallback.Pix) == string(withLogo.Pix) {
		t.Fatal("the folder and project logo rendered identically")
	}
}

func TestRemoteProjectIconDecodesColorAndLegacyMask(t *testing.T) {
	pixels := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	blue := color.NRGBA{R: 15, G: 60, B: 200, A: 255}
	pixels.SetNRGBA(7, 7, blue)
	var output bytes.Buffer
	if err := png.Encode(&output, pixels); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		response any
		template bool
	}{
		{svcproto.HostProjectIcon{PNG: output.Bytes()}, false},
		{output.Bytes(), true},
	} {
		raw, err := json.Marshal(test.response)
		if err != nil {
			t.Fatal(err)
		}
		icon := decodeRemoteProjectIcon(raw)
		if icon == nil || icon.Template != test.template {
			t.Fatalf("wrong icon mode, want template=%v", test.template)
		}
		if got := color.NRGBAModel.Convert(icon.Image.At(7, 7)); got != blue {
			t.Fatalf("got pixel %v, want %v", got, blue)
		}
	}
}
