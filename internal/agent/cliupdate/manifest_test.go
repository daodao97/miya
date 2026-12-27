package cliupdate

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"miya/internal/agent/catalog"
	"miya/internal/processenv"
)

func serveManifest(t *testing.T, status int, body string) {
	t.Helper()
	oldClient, oldBase := http.DefaultClient, antigravityManifestBase
	antigravityManifestBase = "https://releases.example.test/manifests/"
	http.DefaultClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		want := "/manifests/" + runtime.GOOS + "_" + runtime.GOARCH + ".json"
		if r.Method != http.MethodGet || r.URL.Host != "releases.example.test" || r.URL.Path != want {
			t.Errorf("manifest request = %s %s, want GET releases.example.test%s", r.Method, r.URL, want)
		}
		w := httptest.NewRecorder()
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
		return w.Result(), nil
	})}
	t.Cleanup(func() {
		http.DefaultClient = oldClient
		antigravityManifestBase = oldBase
	})
}

func TestAntigravityManifest(t *testing.T) {
	for _, tc := range []struct {
		name, body, want, problem string
		status                    int
	}{
		{name: "release", status: 200, body: `{"version":"1.5.22","url":"https://example.com/agy.tar.gz","sha512":"abc"}`, want: "1.5.22"},
		{name: "not found", status: 404, problem: "404"},
		{name: "invalid version", status: 200, body: `{"version":"1.5.22.1"}`, problem: tr("No release version found")},
		{name: "missing version", status: 200, body: `{}`, problem: tr("No release version found")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serveManifest(t, tc.status, tc.body)
			p := specs[catalog.Antigravity].manifestPlan("agy", runtime.GOOS, runtime.GOARCH, nil)
			info := checkRelease(context.Background(), Info{Version: "1.5.21"}, p)
			if info.Version != "1.5.21" || info.Latest != tc.want || info.Update != (tc.want != "") {
				t.Fatalf("check: %+v", info)
			}
			if tc.problem == "" && info.Error != "" || !strings.Contains(info.Error, tc.problem) {
				t.Fatalf("check error = %q, want %q", info.Error, tc.problem)
			}
		})
	}
}

func TestAntigravitySelfUpdateOwnership(t *testing.T) {
	unix(t)
	home := t.TempDir()
	bin := put(t, filepath.Join(home, ".local/bin/agy"), "#!/bin/sh\necho 1.5.21\n")
	if p := installedPlan(catalog.Antigravity, bin, nil); p == nil || p.via != "self" || !slices.Equal(p.args, []string{bin, "update"}) {
		t.Fatalf("standalone plan: %+v", p)
	}
	for _, dir := range []string{"Cellar/agy/1.5.21/bin", "Caskroom/antigravity/1.5.21", "node_modules/agy/bin", "Antigravity.app/Contents/Resources/bin"} {
		t.Run(dir, func(t *testing.T) {
			target := put(t, filepath.Join(t.TempDir(), dir, "agy"), "#!/bin/sh\necho 1.5.21\n")
			shim := link(t, target, filepath.Join(t.TempDir(), ".local/bin/agy"))
			info := Check(context.Background(), catalog.Antigravity, shim, nil)
			if info.Version != "1.5.21" || info.Via != "" || info.Update || info.Error != "" {
				t.Fatalf("managed installation: %+v", info)
			}
		})
	}
	if p := installedPlan(catalog.Antigravity, filepath.Join(home, "unresolvable"), nil); p != nil {
		t.Fatalf("unresolvable plan: %+v", p)
	}
}

func TestAntigravitySelfUpgradeVerifiesVersion(t *testing.T) {
	unix(t)
	serveManifest(t, 200, `{"version":"1.5.22"}`)
	bin := put(t, filepath.Join(t.TempDir(), ".local/bin/agy"), `#!/bin/sh
[ "$#" -eq 1 ] || exit 9
case "$1" in
  --version) cat "$0.version" ;;
  update)
    [ ! -t 0 ] || exit 9
    if read -r input; then exit 9; fi
    printf '%s\n' "$TEST_AGY_VERSION" > "$0.version"
    ;;
  *) exit 9 ;;
esac
`)
	put(t, bin+".version", "1.5.21\n")
	ctx := context.Background()
	info := Check(ctx, catalog.Antigravity, bin, nil)
	if !info.Update || info.Command != "agy update" || info.Via != "self" || info.Error != "" {
		t.Fatalf("check: %+v", info)
	}
	info = Upgrade(ctx, catalog.Antigravity, bin, []string{"TEST_AGY_VERSION=1.5.21"})
	if info.Version != "1.5.21" || info.Previous != "1.5.21" || !info.Update ||
		info.Error != tr("The updater finished, but a newer installed version could not be verified") {
		t.Fatalf("unchanged version: %+v", info)
	}
	info = Upgrade(ctx, catalog.Antigravity, bin, []string{"TEST_AGY_VERSION=1.5.22"})
	if info.Version != "1.5.22" || info.Previous != "1.5.21" || info.Update || info.Error != "" {
		t.Fatalf("upgrade: %+v", info)
	}
}

func TestAntigravityOfficialInstaller(t *testing.T) {
	unix(t)
	isolateDiscovery(t)
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	installPath := filepath.Join(processenv.ManagedBinDir(), "agy")
	scriptHits := 0
	oldClient, oldBase := http.DefaultClient, antigravityManifestBase
	antigravityManifestBase = "https://releases.example.test/manifests/"
	http.DefaultClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		switch r.URL.String() {
		case "https://antigravity.google/cli/install.sh":
			scriptHits++
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, "mkdir -p %q\ncat <<'EOF' > %q\n#!/bin/sh\necho 1.5.30\nEOF\nchmod 700 %q\n",
				filepath.Dir(installPath), installPath, installPath)
		case "https://releases.example.test/manifests/" + runtime.GOOS + "_" + runtime.GOARCH + ".json":
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"version":"1.5.30"}`)
		default:
			t.Errorf("unexpected HTTP request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
		return w.Result(), nil
	})}
	t.Cleanup(func() {
		http.DefaultClient = oldClient
		antigravityManifestBase = oldBase
	})

	ctx := context.Background()
	info := Check(ctx, catalog.Antigravity, "", nil)
	if !info.Install || info.Missing || info.Via != "self" || !strings.HasSuffix(info.Command, "bash < https://antigravity.google/cli/install.sh") || info.Error != "" {
		t.Fatalf("missing CLI check: %+v", info)
	}
	info = Upgrade(ctx, catalog.Antigravity, "", nil)
	if info.Install || info.Version != "1.5.30" || info.Latest != "1.5.30" || info.Via != "self" || info.Error != "" || info.Path != installPath {
		t.Fatalf("install not verified: %+v", info)
	}
	if scriptHits != 1 {
		t.Fatalf("installer script downloads = %d, want 1", scriptHits)
	}
	// A second install call must discover the existing CLI without re-running the installer.
	again := install(ctx, catalog.Antigravity, "", nil)
	if again.Install || again.Version != "1.5.30" || again.Error != "" || scriptHits != 1 {
		t.Fatalf("reinstalled existing CLI: %+v (hits=%d)", again, scriptHits)
	}
	// WSL uses the Linux install.sh inside the chosen WSL distribution.
	wslBin := processenv.WSLBinary("Ubuntu test", "agy")
	p, err := installPlan(ctx, catalog.Antigravity, wslBin, nil)
	if err != nil {
		t.Fatalf("WSL install plan: %v", err)
	}
	target, ok := processenv.WSL(p.args[0])
	if !ok || target.Distribution != "Ubuntu test" || target.Binary != "bash" ||
		p.via != "self" || p.scriptURL != "https://antigravity.google/cli/install.sh" ||
		!slices.Equal(p.args[1:], []string{"-s"}) {
		t.Fatalf("unexpected WSL install plan: %+v", p)
	}
	// Unknown agents still report Missing without an installer.
	if unknown := Check(ctx, "unknown-agent", "", nil); !unknown.Missing || unknown.Install || unknown.Command != "" {
		t.Fatalf("unknown agent: %+v", unknown)
	}
	if _, err := os.Stat(installPath); err != nil {
		t.Fatalf("expected installed agy binary at %s: %v", installPath, err)
	}
}

func TestAntigravityWSLUsesDistributionArchitecture(t *testing.T) {
	old := wslRun
	t.Cleanup(func() { wslRun = old })
	target := processenv.WSLTarget{Distribution: "Ubuntu test", Binary: "agy"}
	real := "/home/me/.local/bin/agy"
	for _, tc := range []struct{ machine, arch string }{{"x86_64", "amd64"}, {"aarch64", "arm64"}, {"i686", ""}} {
		wslRun = func(_ context.Context, distro processenv.WSLTarget, script string, _, _ []string) (string, error) {
			if distro != target || script != "uname -m" {
				t.Fatalf("architecture probe = %+v %q", distro, script)
			}
			return tc.machine, nil
		}
		p := wslInstalledPlan(context.Background(), catalog.Antigravity, target, real, nil)
		if tc.arch == "" {
			if p != nil {
				t.Fatalf("unsupported architecture: %+v", p)
			}
			continue
		}
		wantArgs := []string{processenv.WSLBinary(target.Distribution, real), "update"}
		if p == nil || p.via != "self" || !strings.HasSuffix(p.manifestURL, "/linux_"+tc.arch+".json") ||
			!slices.Equal(p.args, wantArgs) {
			t.Fatalf("WSL plan: %+v", p)
		}
	}
}
