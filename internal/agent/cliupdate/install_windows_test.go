package cliupdate

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"miya/internal/agent/catalog"
)

func TestWindowsCodexInstallUsesOfficialInstaller(t *testing.T) {
	tools := t.TempDir()
	t.Setenv("PATH", tools)
	t.Setenv("NoDefaultCurrentDirectoryInExePath", "1")
	shell := put(t, filepath.Join(tools, "powershell.exe"), "fixture")
	for _, npmPresent := range []bool{false, true} {
		if npmPresent {
			put(t, filepath.Join(tools, "npm.cmd"), "@echo fixture")
		}
		p, err := installPlan(context.Background(), catalog.Codex, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if p.via != "self" || !strings.EqualFold(p.args[0], shell) ||
			!slices.Contains(p.env, "CODEX_NON_INTERACTIVE=1") ||
			!strings.Contains(p.shown(), "https://chatgpt.com/codex/install.ps1") {
			t.Fatalf("npm present in PATH = %t: unexpected installer %+v", npmPresent, p)
		}
		info := Check(context.Background(), catalog.Codex, "", nil)
		if !info.Install || info.Error != "" || info.Command != p.shown() {
			t.Fatalf("Codex install unavailable in settings: %+v", info)
		}
	}
}

func TestWindowsAntigravityInstallUsesOfficialInstaller(t *testing.T) {
	tools := t.TempDir()
	t.Setenv("PATH", tools)
	t.Setenv("NoDefaultCurrentDirectoryInExePath", "1")
	shell := put(t, filepath.Join(tools, "powershell.exe"), "fixture")
	p, err := installPlan(context.Background(), catalog.Antigravity, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.via != "self" || !strings.EqualFold(p.args[0], shell) ||
		p.scriptURL != "https://antigravity.google/cli/install.ps1" ||
		!slices.Equal(p.args[1:], []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", "-"}) {
		t.Fatalf("unexpected Antigravity Windows installer: %+v", p)
	}
	info := Check(context.Background(), catalog.Antigravity, "", nil)
	if !info.Install || info.Missing || info.Error != "" || info.Via != "self" || info.Command != p.shown() {
		t.Fatalf("Antigravity install unavailable in settings: %+v", info)
	}
}

func TestWindowsPiInstallUsesOfficialInstaller(t *testing.T) {
	tools := t.TempDir()
	t.Setenv("PATH", tools)
	t.Setenv("NoDefaultCurrentDirectoryInExePath", "1")
	shell := put(t, filepath.Join(tools, "powershell.exe"), "fixture")
	p, err := installPlan(context.Background(), catalog.Pi, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.via != "self" || !strings.EqualFold(p.args[0], shell) ||
		p.scriptURL != "https://pi.dev/install.ps1" ||
		!slices.Equal(p.args[1:], []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", "-"}) {
		t.Fatalf("unexpected Pi Windows installer: %+v", p)
	}
	info := Check(context.Background(), catalog.Pi, "", nil)
	if !info.Install || info.Missing || info.Error != "" || info.Via != "self" || info.Command != p.shown() {
		t.Fatalf("Pi install unavailable in settings: %+v", info)
	}
}
