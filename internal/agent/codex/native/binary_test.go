//go:build !windows

package codex

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBinaryStandaloneAndGlobalNPM(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_BINARY", "")
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		if got, err := Binary(); err != nil || got != want {
			t.Fatalf("Binary() = %q, %v; want %q", got, err, want)
		}
	}
	npm := filepath.Join(home, "prefix/bin/codex")
	pkg := filepath.Join(home, "prefix/lib/node_modules/@openai/codex")
	write(pkg+"/bin/codex.js", "")
	write(pkg+"/package.json", `{"name":"@openai/codex","version":"0.99.0"}`)
	link("../lib/node_modules/@openai/codex/bin/codex.js", npm)
	t.Setenv("PATH", filepath.Dir(npm))
	check(npm)

	local := filepath.Join(home, ".local/bin/codex")
	root := filepath.Join(home, ".codex/packages/standalone/releases/release")
	write(root+"/bin/codex", "")
	link(root, filepath.Join(home, ".codex/packages/standalone/current"))
	link(filepath.Join(home, ".codex/packages/standalone/current/bin/codex"), local)
	check(npm) // no release metadata
	write(root+"/codex-package.json", `{"variant":"codex","entrypoint":"bin/codex","version":"0.100.0"}`)
	check(local)
	t.Setenv("PATH", "/usr/bin:/bin")
	check(local)
	t.Setenv("PATH", filepath.Dir(npm))
	t.Setenv("CODEX_BINARY", npm)
	check(npm)
	t.Setenv("CODEX_BINARY", "")
	wrapper := filepath.Join(home, "custom/codex")
	write(wrapper, "#!/bin/sh\nexit 1\n")
	t.Setenv("PATH", filepath.Dir(wrapper))
	check(wrapper)
	t.Setenv("PATH", filepath.Dir(npm))
	write(pkg+"/package.json", `{"name":"@openai/codex","version":"0.101.0"}`)
	check(npm)
	write(pkg+"/package.json", `{"name":"@openai/codex","version":"invalid"}`)
	check(npm)
}

func TestBinaryFallsBackToStandaloneWithoutLocalSymlink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_BINARY", "")
	t.Setenv("PATH", "/usr/bin:/bin")
	standalone := filepath.Join(home, ".codex/packages/standalone/current/bin/codex")
	if err := os.MkdirAll(filepath.Dir(standalone), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(standalone, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := Binary(); err != nil || got != standalone {
		t.Fatalf("Binary() = %q, %v; want %q", got, err, standalone)
	}
}
