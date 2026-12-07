package mobile

import (
	"context"
	"image"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	phoneserver "miya/internal/phone/server"
	projecticon "miya/internal/project/icon"
)

const testPhoneLogo = `<svg viewBox="0 0 24 24"><path fill="currentColor" d="M2 4h20v4H14v12h-4V8H2z"/></svg>`

func TestPhoneProjectIconFetchesRegisteredProject(t *testing.T) {
	mono, color, empty := t.TempDir(), t.TempDir(), t.TempDir()
	const colorLogo = `<svg viewBox="0 0 24 24"><rect width="24" height="24" fill="#2255ff"/><circle cx="12" cy="12" r="7" fill="#fff"/></svg>`
	for path, logo := range map[string]string{mono: testPhoneLogo, color: colorLogo} {
		if err := os.WriteFile(filepath.Join(path, "logo.svg"), []byte(logo), 0600); err != nil {
			t.Fatal(err)
		}
	}
	handler := phoneserver.DesktopFileServer{Projects: func(context.Context) ([]phoneserver.FileProject, error) {
		var projects []phoneserver.FileProject
		for _, path := range []string{mono, color, empty} {
			projects = append(projects, phoneserver.FileProject{ID: phoneproto.ProjectFileID(path), Path: path})
		}
		return projects, nil
	}}
	server := httptest.NewServer(handler)
	defer server.Close()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	for _, test := range []struct {
		path     string
		template bool
	}{{mono, true}, {color, false}} {
		got, err := fetchProjectIcon(t.Context(), client, test.path)
		if err != nil || got == nil || got.Template != test.template {
			t.Fatalf("icon template=%v: got %v, error %v", test.template, got, err)
		}
	}
	if icon, err := fetchProjectIcon(t.Context(), client, empty); icon != nil || err != nil {
		t.Fatalf("empty project: got %v, error %v", icon, err)
	}
	if _, err := fetchProjectIcon(t.Context(), client, t.TempDir()); err == nil {
		t.Fatal("read an icon for an unregistered project")
	}
}

func TestPhoneProjectIconAppearsInDrawerAndPicker(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "logo.svg"), []byte(testPhoneLogo), 0600); err != nil {
		t.Fatal(err)
	}
	graphic := projecticon.Load(t.Context(), root, "Project")
	if graphic == nil {
		t.Fatal("missing test logo")
	}
	project := model.ProjectSnapshot{Name: "Project", Path: root}
	m := &App{Pal: LightPalette, State: phoneproto.State{ProjectIcons: true}}
	state := m.projectIconState()
	if state.shown {
		t.Fatal("project icons must default to hidden")
	}
	state.shown = true
	state.entries = map[string]*mobileProjectIcon{root: {name: project.Name, graphic: graphic}}
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			// TODO(mygo 1.0): drawerProject no longer takes a context: give the key to the element it makes with .Key
			m.drawerProject(ui.NewStore(project))
			// TODO(mygo 1.0): projectPickerRow no longer takes a context: give the key to the element it makes with .Key
			m.projectPickerRow(project, false)
		})
	}, 280, 100)
	withIcon := view.Image()
	state.shown = false
	m.Refresh()
	view.Frame()
	folder := view.Image()
	for _, part := range []image.Rectangle{image.Rect(8, 0, 32, 44), image.Rect(8, 44, 32, 92)} {
		different := false
		for y := part.Min.Y; y < part.Max.Y; y++ {
			for x := part.Min.X; x < part.Max.X; x++ {
				different = different || withIcon.RGBAAt(x, y) != folder.RGBAAt(x, y)
			}
		}
		if !different {
			t.Fatalf("project icon and folder rendered identically in %v", part)
		}
	}
	state.shown = true
	shared := false
	m.State.ProjectIconsShown = &shared
	m.Refresh()
	view.Frame()
	if string(view.Image().Pix) != string(folder.Pix) {
		t.Fatal("the host's setting did not hide the cached mobile icon")
	}
	state.shown = false
	shared = true
	m.Refresh()
	view.Frame()
	if string(view.Image().Pix) != string(withIcon.Pix) {
		t.Fatal("the shared setting did not override the old phone preference")
	}
	state.shown = true
	m.State.ProjectIconsShown = nil
	m.State.ProjectIcons = false
	m.Refresh()
	view.Frame()
	if string(view.Image().Pix) != string(folder.Pix) {
		t.Fatal("an older desktop should show the normal folder")
	}
}
