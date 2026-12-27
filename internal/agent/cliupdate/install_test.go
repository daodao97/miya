package cliupdate

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"miya/internal/agent/catalog"
	"miya/internal/processenv"
)

func isolateDiscovery(t *testing.T) {
	t.Helper()
	old := findInstalled
	t.Cleanup(func() { findInstalled = old })
	findInstalled = func(name string) (string, error) {
		p := filepath.Join(processenv.ManagedBinDir(), name)
		if _, err := os.Stat(p); err != nil {
			return "", err
		}
		return p, nil
	}
}
func TestInstallUsesOwnedPrefixAndVerifiesBinary(t *testing.T) {
	unix(t)
	isolateDiscovery(t)
	serveVersion(t)
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	tools := t.TempDir()
	t.Setenv("PATH", tools)
	prefix := filepath.Dir(processenv.ManagedBinDir())
	// The fixture models npm's global layout without downloading or installing
	// any real package, and fails if the selected prefix/package is wrong.
	script := fmt.Sprintf(`#!/bin/sh
[ "$1" = install ] && [ "$2" = -g ] && [ "$3" = --prefix ] && [ "$4" = '%s' ] && [ "$5" = @openai/codex@latest ] || exit 9
/bin/mkdir -p "$4/bin" "$4/lib/node_modules/@openai/codex/bin"
printf '{"name":"@openai/codex"}' > "$4/lib/node_modules/@openai/codex/package.json"
printf '#!/bin/sh\necho 1.3.0\n' > "$4/lib/node_modules/@openai/codex/bin/codex"
/bin/chmod 700 "$4/lib/node_modules/@openai/codex/bin/codex"
/bin/ln -s "$4/lib/node_modules/@openai/codex/bin/codex" "$4/bin/codex"
`, prefix)
	put(t, filepath.Join(tools, "npm"), script)
	info := Check(context.Background(), "codex", "", nil)
	if !info.Install || info.Command == "" || info.Error != "" {
		t.Fatalf("not installable: %+v", info)
	}
	info = Upgrade(context.Background(), "codex", "", nil)
	if info.Install || info.Version != "1.3.0" || info.Error != "" || info.Path != filepath.Join(prefix, "bin/codex") {
		t.Fatalf("install not verified: %+v", info)
	}
	// A second click must discover the existing CLI without running an installer.
	put(t, filepath.Join(tools, "npm"), "#!/bin/sh\nexit 99\n")
	again := install(context.Background(), "codex", "", nil)
	if again.Version != "1.3.0" || again.Error != "" {
		t.Fatalf("reinstalled existing CLI: %+v", again)
	}
}
func TestInstallPiUsesOfficialInstallerAndManagedSelfUpdate(t *testing.T) {
	unix(t)
	isolateDiscovery(t)
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	agentDir := filepath.Join(t.TempDir(), ".pi", "agent")
	launcherPath := filepath.Join(agentDir, "bin", "pi")
	markerPath := filepath.Join(agentDir, "install", "managed-install.json")
	installLink := filepath.Join(processenv.ManagedBinDir(), "pi")

	oldClient, oldReg := http.DefaultClient, registry
	registry = "https://registry.example.test/"
	scriptHits := 0
	http.DefaultClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		switch r.URL.String() {
		case "https://pi.dev/install.sh":
			scriptHits++
			w.WriteHeader(http.StatusOK)
			// Verify /dev/tty is detached so non-interactive defaults run cleanly.
			_, _ = fmt.Fprintf(w, `if ( : <>/dev/tty ) 2>/dev/null; then exit 99; fi
mkdir -p %q %q %q
printf '{"kind":"pi-managed-install","schemaVersion":1,"layout":"releases-v1"}\n' > %q
cat <<'EOF' > %q
#!/bin/sh
echo 0.67.1
EOF
chmod 700 %q
ln -s %q %q
`, filepath.Dir(launcherPath), filepath.Dir(markerPath), filepath.Dir(installLink),
				markerPath, launcherPath, launcherPath, launcherPath, installLink)
		case "https://registry.example.test/@earendil-works/pi-coding-agent/latest":
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"version":"0.68.0"}`)
		default:
			t.Errorf("unexpected HTTP request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
		return w.Result(), nil
	})}
	t.Cleanup(func() {
		http.DefaultClient = oldClient
		registry = oldReg
	})

	ctx := context.Background()
	info := Check(ctx, catalog.Pi, "", nil)
	if !info.Install || info.Missing || info.Via != "self" || !strings.HasSuffix(info.Command, "sh < https://pi.dev/install.sh") || info.Error != "" {
		t.Fatalf("missing pi check: %+v", info)
	}
	p, err := installPlan(ctx, catalog.Pi, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.via != "self" || p.scriptURL != "https://pi.dev/install.sh" || filepath.Base(p.args[0]) != "sh" || !slices.Equal(p.args[1:], []string{"-s"}) {
		t.Fatalf("pi install plan = %+v", p)
	}
	info = Upgrade(ctx, catalog.Pi, "", nil)
	if info.Install || info.Version != "0.67.1" || info.Latest != "0.68.0" || !info.Update || info.Via != "self" || info.Command != "pi update" || info.Error != "" || info.Path != installLink {
		t.Fatalf("pi install not verified as managed self-updating install: %+v", info)
	}
	if scriptHits != 1 {
		t.Fatalf("installer script downloads = %d, want 1", scriptHits)
	}
	// A second install call must discover the existing CLI without re-running the installer.
	again := install(ctx, catalog.Pi, "", nil)
	if again.Install || again.Version != "0.67.1" || again.Error != "" || scriptHits != 1 {
		t.Fatalf("reinstalled existing pi CLI: %+v (hits=%d)", again, scriptHits)
	}

	// WSL uses sh -s with https://pi.dev/install.sh and detects managed pi update.
	wslBin := processenv.WSLBinary("Ubuntu test", "pi")
	p, err = installPlan(ctx, catalog.Pi, wslBin, nil)
	if err != nil {
		t.Fatalf("WSL pi install plan: %v", err)
	}
	target, ok := processenv.WSL(p.args[0])
	if !ok || target.Distribution != "Ubuntu test" || target.Binary != "sh" ||
		p.via != "self" || p.scriptURL != "https://pi.dev/install.sh" || !slices.Equal(p.args[1:], []string{"-s"}) {
		t.Fatalf("unexpected WSL pi install plan: %+v", p)
	}
	oldWSL := wslRun
	t.Cleanup(func() { wslRun = oldWSL })
	wslRun = func(_ context.Context, tgt processenv.WSLTarget, script string, args, _ []string) (string, error) {
		if tgt.Distribution == "Ubuntu test" && strings.Contains(script, "cat --") && len(args) == 1 && args[0] == "/home/me/.pi/agent/install/managed-install.json" {
			return `{"kind":"pi-managed-install","schemaVersion":1,"layout":"releases-v1"}`, nil
		}
		return "", os.ErrNotExist
	}
	up := wslInstalledPlan(ctx, catalog.Pi, processenv.WSLTarget{Distribution: "Ubuntu test", Binary: "pi"}, "/home/me/.pi/agent/bin/pi", nil)
	if up == nil || up.via != "self" || up.pkg != "@earendil-works/pi-coding-agent" || !slices.Equal(up.args, []string{wslBin, "update"}) {
		t.Fatalf("unexpected WSL managed pi upgrade plan: %+v", up)
	}
}

func TestInstallZeroExitWithoutBinaryIsFailure(t *testing.T) {
	unix(t)
	isolateDiscovery(t)
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	tools := t.TempDir()
	t.Setenv("PATH", tools)
	put(t, filepath.Join(tools, "npm"), "#!/bin/sh\nexit 0\n")
	info := install(context.Background(), "codex", "", nil)
	if !info.Install || info.Version != "" || info.Error == "" {
		t.Fatalf("false success: %+v", info)
	}
}
func TestWSLPlansStayInSelectedDistribution(t *testing.T) {
	old := wslRun
	t.Cleanup(func() { wslRun = old })
	wslRun = func(_ context.Context, tgt processenv.WSLTarget, script string, args, env []string) (string, error) {
		if tgt.Distribution != "Ubuntu test" {
			t.Fatalf("wrong distribution: %+v", tgt)
		}
		if strings.Contains(script, "cat --") {
			return `{"name":"@openai/codex"}`, nil
		}
		if strings.Contains(script, "HOME/") {
			return "/home/me/node/bin/npm\n/home/me/.local/share/miya/agents/npm", nil
		}
		return "/home/me/node/bin/npm", nil
	}
	bin := processenv.WSLBinary("Ubuntu test", "codex")
	p, err := installPlan(context.Background(), "codex", bin, nil)
	if err != nil {
		t.Fatal(err)
	}
	target, ok := processenv.WSL(p.args[0])
	if !ok || target.Distribution != "Ubuntu test" || target.Binary != "/home/me/node/bin/npm" || p.args[4] != "/home/me/.local/share/miya/agents/npm" {
		t.Fatalf("host installer leaked into WSL: %+v", p)
	}
	p = wslInstalledPlan(context.Background(), "codex", processenv.WSLTarget{Distribution: "Ubuntu test", Binary: "codex"}, "/home/me/node/lib/node_modules/@openai/codex/bin/codex.js", nil)
	if p == nil || p.via != "npm" || p.args[4] != "/home/me/node" || !processenv.IsWSL(p.args[0]) {
		t.Fatalf("wrong upgrade environment: %+v", p)
	}
}
