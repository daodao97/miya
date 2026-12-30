package controller

import (
	"path/filepath"
	"testing"

	"miya/internal/appdir"
	"miya/internal/testenv"
)

func TestMain(m *testing.M) {
	testenv.Run(m, false)
}

func TestServiceStateFollowsTemporaryHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AppData", home)
	dir := appdir.Dir()
	if rel, err := filepath.Rel(home, dir); err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("service state %q is outside the test home %q", dir, home)
	}
}
