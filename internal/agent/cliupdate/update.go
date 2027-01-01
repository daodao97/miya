// Package cliupdate checks and updates the installed agents through their
// original installer. Unknown installations are never replaced by a global install.
package cliupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/processenv"
	"miya/locales"
)

func tr(s string) string { return locales.T(s) }

type Info struct {
	Install  bool   `json:"install,omitempty"`
	Missing  bool   `json:"missing,omitempty"`
	Path     string `json:"path,omitempty"`
	Version  string `json:"version,omitempty"`
	Latest   string `json:"latest,omitempty"`
	Via      string `json:"via,omitempty"`
	Command  string `json:"command,omitempty"`
	Update   bool   `json:"update,omitempty"`
	Checking bool   `json:"checking,omitempty"`
	Updating bool   `json:"updating,omitempty"`
	Error    string `json:"error,omitempty"`
	Previous string `json:"previous,omitempty"`
}

type spec struct {
	packages     []string
	brew         string
	manifest     func(goos, goarch string) string
	installSh    string
	installShell string
	installPs1   string
}

func (s spec) hasInstaller() bool {
	return len(s.packages) > 0 || s.installSh != "" || s.installPs1 != ""
}

var specs = map[string]spec{
	catalog.Codex:       {packages: []string{"@openai/codex"}, brew: "codex"},
	catalog.Claude:      {packages: []string{"@anthropic-ai/claude-code"}, brew: "claude-code", installSh: "https://claude.ai/install.sh", installPs1: "https://claude.ai/install.ps1"},
	catalog.Pi:          {packages: []string{"@earendil-works/pi-coding-agent", "@mariozechner/pi-coding-agent"}, brew: "pi-coding-agent", installSh: "https://pi.dev/install.sh", installShell: "sh", installPs1: "https://pi.dev/install.ps1"},
	catalog.Antigravity: {manifest: antigravityManifest, installSh: "https://antigravity.google/cli/install.sh", installPs1: "https://antigravity.google/cli/install.ps1"},
}

type plan struct {
	via, pkg, prefix string
	cask             bool
	args             []string
	env              []string
	scriptURL        string
	manifestURL      string
	timeout          time.Duration
}

func executable(path string) bool { st, err := os.Stat(path); return err == nil && !st.IsDir() }
func manager(name, dir string) string {
	names := []string{name}
	if runtime.GOOS == "windows" {
		names = []string{name + ".cmd", name + ".exe", name}
	}
	for _, candidate := range names {
		if dir != "" && filepath.IsAbs(dir) {
			p := filepath.Join(dir, candidate)
			if executable(p) {
				return p
			}
		}
	}
	for _, candidate := range names {
		if p, err := processenv.LookPath(candidate); err == nil {
			return p
		}
	}
	return ""
}

// installedPlan follows symlinks before identifying the installer, including
// npm under Homebrew's node, which belongs to npm rather than to Homebrew.
func installedPlan(id, bin string, env []string) *plan {
	s, ok := specs[id]
	if !ok || bin == "" {
		return nil
	}
	if processenv.IsWSL(bin) {
		return nil
	}
	if runtime.GOOS == "windows" {
		if target := processenv.NodeShim(bin); target != "" {
			bin = target
		}
	}
	real, err := filepath.EvalSymlinks(bin)
	if err != nil {
		return nil
	}
	slash := filepath.ToSlash(real)
	if s.manifest != nil {
		st, err := os.Stat(real)
		if err != nil || !st.Mode().IsRegular() || !filepath.IsAbs(real) || !standalonePath(slash) {
			return nil
		}
		if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(real), ".exe") {
			return nil
		}
		return s.manifestPlan(bin, runtime.GOOS, runtime.GOARCH, env)
	}
	makePlan := func(via, pkg string, args ...string) *plan { return &plan{via: via, pkg: pkg, args: args, env: env} }
	if id == catalog.Claude && (strings.Contains(slash, "/.local/share/claude/versions/") || strings.HasSuffix(strings.ToLower(slash), "/.local/bin/claude.exe")) || id == catalog.Codex && strings.Contains(slash, "/.codex/packages/standalone/") {
		return makePlan("self", s.packages[0], bin, "update")
	}
	if id == catalog.Pi && isManagedPiInstall(real) {
		return makePlan("self", s.packages[0], bin, "update")
	}
	for _, kind := range []string{"Cellar", "Caskroom"} {
		mark := "/" + kind + "/" + s.brew + "/"
		if i := strings.Index(slash, mark); i >= 0 {
			brew := filepath.FromSlash(slash[:i] + "/bin/brew")
			if !executable(brew) {
				return nil
			}
			p := makePlan("brew", s.brew, brew, "upgrade")
			p.cask = kind == "Caskroom"
			if p.cask {
				p.args = append(p.args, "--cask")
			}
			p.args = append(p.args, s.brew)
			return p
		}
	}
	for _, pkg := range s.packages {
		mark := "/node_modules/" + pkg + "/"
		i := strings.Index(slash, mark)
		if i < 0 {
			continue
		}
		modules := filepath.FromSlash(slash[:i] + "/node_modules")
		// Only a matching package directory proves ownership.
		var manifest struct{ Name string }
		b, err := os.ReadFile(filepath.Join(modules, filepath.FromSlash(pkg), "package.json"))
		if err != nil || json.Unmarshal(b, &manifest) != nil || manifest.Name != pkg {
			return nil
		}
		lower := strings.ToLower(slash)
		if strings.Contains(lower, "/.volta/") || strings.Contains(lower, "/yarn/") || strings.Contains(lower, "/.yarn/") {
			return nil
		}
		for _, via := range []string{"bun", "pnpm"} {
			owned := via == "bun" && strings.Contains(lower, "/.bun/") || via == "pnpm" && (strings.Contains(lower, "/pnpm/") || strings.Contains(lower, "/.pnpm/"))
			if owned {
				m := manager(via, filepath.Dir(bin))
				if m == "" {
					return nil
				}
				return makePlan(via, pkg, m, "add", "-g", pkg+"@latest")
			}
		}
		prefix := filepath.Dir(modules)
		if runtime.GOOS != "windows" {
			if filepath.Base(prefix) != "lib" {
				return nil
			}
			prefix = filepath.Dir(prefix)
		}
		dir := prefix
		if runtime.GOOS != "windows" {
			dir = filepath.Join(prefix, "bin")
		}
		npm := manager("npm", dir)
		if npm == "" {
			return nil
		}
		p := makePlan("npm", pkg, npm, "install", "-g", "--prefix", prefix, pkg+"@latest")
		p.prefix = filepath.Dir(npm)
		return p
	}
	return nil
}

var versionRE = regexp.MustCompile(`(?:^|[^\w.])v?(\d+\.\d+\.\d+(?:-[0-9A-Za-z][0-9A-Za-z.-]*)?)`)

func parseVersion(out string) string {
	m := versionRE.FindStringSubmatch(out)
	if len(m) > 1 {
		return m[1]
	}
	return ""
}
func newer(a, b string) bool {
	if parseVersion(a) != a || parseVersion(b) != b {
		return false
	}
	an, ap, _ := strings.Cut(a, "-")
	bn, bp, _ := strings.Cut(b, "-")
	x, y := strings.Split(an, "."), strings.Split(bn, ".")
	for i := range x {
		p, _ := strconv.Atoi(x[i])
		q, _ := strconv.Atoi(y[i])
		if p != q {
			return p > q
		}
	}
	if ap == bp {
		return false
	}
	if ap == "" {
		return true
	}
	if bp == "" {
		return false
	}
	x, y = strings.Split(ap, "."), strings.Split(bp, ".")
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] == y[i] {
			continue
		}
		p, e := strconv.Atoi(x[i])
		q, f := strconv.Atoi(y[i])
		if e == nil && f == nil {
			return p > q
		}
		if e == nil {
			return false
		}
		if f == nil {
			return true
		}
		return x[i] > y[i]
	}
	return len(x) > len(y)
}

// boundedOutput also limits memory if an updater prints an unbounded log.
type boundedOutput struct{ data []byte }

func (b *boundedOutput) Write(p []byte) (int, error) {
	n := len(p)
	b.data = append(b.data, p...)
	if len(b.data) > 16<<10 {
		b.data = append([]byte(nil), b.data[len(b.data)-(16<<10):]...)
	}
	return n, nil
}
func run(ctx context.Context, args, env []string, prefix string) (string, error) {
	return runInput(ctx, args, env, prefix, "")
}
func runInput(ctx context.Context, args, env []string, prefix, input string) (string, error) {
	cmd := processenv.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = processenv.Environ(args[0], env...)
	// With nil Stdin, os/exec connects the command to the null device.
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	if prefix != "" && !processenv.IsWSL(args[0]) {
		for _, entry := range cmd.Env {
			if strings.HasPrefix(entry, "PATH=") {
				cmd.Env = append(cmd.Env, "PATH="+prefix+string(os.PathListSeparator)+strings.TrimPrefix(entry, "PATH="))
				break
			}
		}
	}
	// Updaters may launch a child that inherits stdout; do not wait indefinitely.
	cmd.WaitDelay = 2 * time.Second
	var out boundedOutput
	cmd.Stdout = &out
	cmd.Stderr = &out
	processenv.Prepare(cmd)
	detachTTY(cmd)
	err := cmd.Run()
	return strings.TrimSpace(string(out.data)), err
}

func isManagedPiMarker(data []byte) bool {
	var marker struct{ Kind string }
	trimmed := strings.TrimPrefix(string(data), "\ufeff")
	return json.Unmarshal([]byte(trimmed), &marker) == nil && marker.Kind == "pi-managed-install"
}

func isManagedPiInstall(real string) bool {
	dir := filepath.Dir(real)
	candidates := []string{
		filepath.Join(dir, "managed-install.json"),
		filepath.Join(filepath.Dir(dir), "install", "managed-install.json"),
	}
	for _, markerPath := range candidates {
		if b, err := os.ReadFile(markerPath); err == nil && isManagedPiMarker(b) {
			return true
		}
	}
	return false
}
func version(ctx context.Context, bin string, env []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := run(ctx, []string{bin, "--version"}, env, filepath.Dir(bin))
	if err != nil {
		return "", fmt.Errorf("%s: %w", out, err)
	}
	v := parseVersion(out)
	if v == "" {
		return "", errors.New(tr("CLI did not report a version"))
	}
	return v, nil
}
func (p *plan) shown() string {
	if p.scriptURL != "" {
		if !processenv.IsWSL(p.args[0]) && strings.EqualFold(filepath.Base(p.args[0]), "powershell.exe") {
			return fmt.Sprintf("irm %s | iex", p.scriptURL)
		}
		return processenv.DisplayBinary(p.args[0]) + " < " + p.scriptURL
	}
	name := filepath.Base(p.args[0])
	if processenv.IsWSL(p.args[0]) {
		name = processenv.DisplayBinary(p.args[0])
	}
	a := append([]string{name}, p.args[1:]...)
	for i, v := range a {
		if strings.ContainsAny(v, " \t") {
			a[i] = strconv.Quote(v)
		}
	}
	return strings.Join(a, " ")
}

var registry = "https://registry.npmjs.org/"

func (p *plan) latest(ctx context.Context) (string, error) {
	v, err := p.releaseVersion(ctx)
	if err != nil {
		return "", err
	}
	if v == "" || parseVersion(v) != v {
		return "", errors.New(tr("No release version found"))
	}
	return v, nil
}

func (p *plan) releaseVersion(ctx context.Context) (string, error) {
	if p.manifestURL != "" {
		return fetchReleaseVersion(ctx, p.manifestURL, tr("Release manifest"))
	}
	if p.via == "brew" {
		args := []string{p.args[0], "info", "--json=v2"}
		if p.cask {
			args = append(args, "--cask")
		}
		args = append(args, p.pkg)
		out, err := run(ctx, args, append(append([]string(nil), p.env...), "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ENV_HINTS=1"), "")
		if err != nil {
			return "", err
		}
		var data struct {
			Formulae []struct{ Versions struct{ Stable string } }
			Casks    []struct{ Version string }
		}
		if err = json.Unmarshal([]byte(out), &data); err != nil {
			return "", err
		}
		if len(data.Formulae) > 0 {
			return parseVersion(data.Formulae[0].Versions.Stable), nil
		}
		if len(data.Casks) > 0 {
			return parseVersion(data.Casks[0].Version), nil
		}
		return "", errors.New(tr("No Homebrew version found"))
	}
	return fetchReleaseVersion(ctx, registry+p.pkg+"/latest", "Registry")
}

func fetchReleaseVersion(ctx context.Context, url, source string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Miya")
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", source, resp.Status)
	}
	var data struct{ Version string }
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data)
	if err != nil {
		return "", err
	}
	return data.Version, nil
}

func Check(ctx context.Context, id, bin string, env []string) Info {
	info := Info{Path: bin}
	if bin == "" {
		return missingInfo(ctx, id, bin, env)
	}
	if processenv.IsWSL(bin) {
		return checkWSL(ctx, id, bin, env)
	}
	v, err := version(ctx, bin, env)
	info.Version = v
	if err != nil {
		info.Error = err.Error()
		return info
	}
	return checkRelease(ctx, info, installedPlan(id, bin, env))
}

func checkRelease(ctx context.Context, info Info, p *plan) Info {
	if p == nil {
		return info
	}
	info.Via, info.Command = p.via, p.shown()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	latest, err := p.latest(ctx)
	if err != nil {
		info.Error = err.Error()
	} else {
		info.Latest = latest
	}
	info.Update = newer(info.Latest, info.Version)
	return info
}

// Upgrade re-detects ownership at the time of the click, never executing a
// command received from the window. Its caller serializes package managers.
func Upgrade(ctx context.Context, id, bin string, env []string) Info {
	before := Check(ctx, id, bin, env)
	if before.Install {
		return install(ctx, id, bin, env)
	}
	if !before.Update {
		if before.Error == "" {
			before.Error = tr("No supported update is available")
		}
		return before
	}
	p := upgradePlan(ctx, id, bin, env)
	if p == nil || p.shown() != before.Command || p.via != before.Via {
		before.Error = tr("Installation changed; check again")
		return before
	}
	runCtx := ctx
	if p.timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, p.timeout)
		defer cancel()
	}
	out, err := run(runCtx, p.args, p.env, p.prefix)
	after := Check(ctx, id, bin, env)
	after.Previous = before.Version
	if err != nil {
		after.Error = fmt.Sprintf("%s: %v\n%s", p.shown(), err, out)
	} else if !newer(after.Version, before.Version) {
		after.Error = tr("The updater finished, but a newer installed version could not be verified")
	}
	return after
}
