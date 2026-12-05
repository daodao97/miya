package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	phoneproto "miya/internal/phone/protocol"
	"miya/internal/prefs"
	projectmodel "miya/internal/project/model"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
)

func TestProjectIconPreferenceSyncsWithPairedPhones(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	root := t.TempDir()
	logo := `<svg viewBox="0 0 24 24"><path d="M2 4h20v4H14v12h-4V8H2z"/></svg>`
	if err := os.WriteFile(filepath.Join(root, "logo.svg"), []byte(logo), 0600); err != nil {
		t.Fatal(err)
	}
	c := NewMirrorController()
	defer c.Cancel()
	c.Run = func(f func()) { f() }
	c.Cwd = root
	c.SetProjects([]projectmodel.Project{{Name: "Project", Path: root}})
	c.loadProjectIconPreference()
	handler := c.FileServer()
	iconStatus := func() int {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/"+phoneproto.ProjectFileID(root)+"/"+phoneproto.ProjectIconFile, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w.Code
	}
	check := func(shown bool, status int) {
		t.Helper()
		state := c.PhoneSnapshot()
		if state.ProjectIconsShown == nil || *state.ProjectIconsShown != shown || state.ProjectIcons != shown {
			t.Fatalf("the phone snapshot did not advertise visibility %v", shown)
		}
		if got := iconStatus(); got != status {
			t.Fatalf("phone icon endpoint returned %d, want %d", got, status)
		}
	}
	check(false, http.StatusNoContent)
	before := c.Revision()
	if _, err := c.ServiceRequest(svcproto.Request{Op: "projectIconsShown", Args: json.RawMessage("true")}); err != nil {
		t.Fatal(err)
	}
	if c.Revision() <= before || !prefs.ProjectIconsShown() {
		t.Fatal("the desktop change did not persist and publish")
	}
	c.loadProjectIconPreference()
	check(true, http.StatusOK)

	ps := &phoneSession{ctx: t.Context(), c: c}
	shown := false
	if !ps.onProjectIcons(remote.Request{Op: "project-icons", ProjectIconsShown: &shown}) {
		t.Fatal("the phone settings request ended the connection")
	}
	if prefs.ProjectIconsShown() || c.ProjectIconsShown == nil || *c.ProjectIconsShown {
		t.Fatal("the phone change did not reach the shared host preference")
	}
	check(false, http.StatusNoContent)
}
