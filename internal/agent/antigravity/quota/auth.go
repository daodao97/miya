package quota

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"miya/internal/appdir"
	"miya/internal/processenv"
)

// SignedIn checks for an existing local Antigravity login without starting agy.
func SignedIn(ctx context.Context, binary string) bool {
	return SignedInWithEnv(ctx, binary, nil)
}

// SignedInWithEnv checks for an Antigravity login using explicit profile env overrides
// (ANTIGRAVITY_GEMINI_DIR, AGY_CLI_FORCE_FILE_TOKEN_STORAGE) without mutating process env.
func SignedInWithEnv(ctx context.Context, binary string, env []string) bool {
	if binary == "" || ctx.Err() != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if target, ok := processenv.WSL(binary); ok {
		return wslLoginWithEnv(ctx, target.Distribution, env)
	}
	if savedTokenIn(profileDirFromEnv(env)) {
		return true
	}
	if fileOnly(envLookup(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE")) {
		return false
	}

	switch runtime.GOOS {
	case "darwin":
		// Without -g or -w, security queries attributes only and cannot request
		// permission to read the OAuth token.
		cmd := processenv.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", "gemini", "-a", "antigravity")
		return cmd.Run() == nil
	case "linux":
		return secretServiceLogin(ctx, "gdbus")
	case "windows":
		systemRoot := os.Getenv("SystemRoot")
		if !filepath.IsAbs(systemRoot) {
			return false
		}
		cmd := processenv.CommandContext(ctx, filepath.Join(systemRoot, "System32", "cmdkey.exe"), "/list:gemini:antigravity")
		processenv.Prepare(cmd)
		out, err := cmd.Output()
		return err == nil && bytes.Contains(bytes.ToLower(out), []byte("gemini:antigravity"))
	}
	return false
}

var savedTokenPaths = []string{
	"antigravity-cli/antigravity-oauth-token",
	"antigravity-cli/jetski-standalone-oauth-token",
	"jetski-standalone-oauth-token",
}

func explicitEnvValue(env []string, key string) string {
	prefix := key + "="
	val := ""
	for _, entry := range env {
		if v, ok := strings.CutPrefix(entry, prefix); ok {
			val = v
		}
	}
	return val
}

func isLeakedMiyaProfileDir(dir string) bool {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return false
	}
	root := filepath.Clean(filepath.Join(appdir.Dir(), "profiles"))
	clean := filepath.Clean(dir)
	return clean == root || strings.HasPrefix(clean, root+string(os.PathSeparator))
}

func envLookup(env []string, key string) string {
	prefix := key + "="
	found := false
	val := ""
	for _, entry := range env {
		if v, ok := strings.CutPrefix(entry, prefix); ok {
			found = true
			val = v
		}
	}
	if found {
		return val
	}
	// If Miya was launched from inside one of its own isolated profile shells
	// (e.g. an agent running install-macos.py), do not let the leaked
	// ANTIGRAVITY_GEMINI_DIR / AGY_CLI_FORCE_FILE_TOKEN_STORAGE hijack the
	// default legacy profile (~/.gemini).
	if isLeakedMiyaProfileDir(os.Getenv("ANTIGRAVITY_GEMINI_DIR")) &&
		(key == "ANTIGRAVITY_GEMINI_DIR" || key == "AGY_CLI_FORCE_FILE_TOKEN_STORAGE") {
		return ""
	}
	return os.Getenv(key)
}

func profileDirFromEnv(env []string) string {
	dir := strings.TrimSpace(envLookup(env, "ANTIGRAVITY_GEMINI_DIR"))
	if dir != "" {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".gemini")
	}
	return ""
}

func profileDir() string {
	return profileDirFromEnv(nil)
}

func savedTokenIn(dir string) bool {
	if dir == "" {
		return false
	}
	for _, path := range savedTokenPaths {
		if fi, err := os.Stat(filepath.Join(dir, path)); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
			return true
		}
	}
	return false
}

func savedToken() bool {
	return savedTokenIn(profileDir())
}

func fileOnly(value string) bool { return value == "1" || strings.EqualFold(value, "true") }

func wslLogin(ctx context.Context, distribution string) bool {
	return wslLoginWithEnv(ctx, distribution, nil)
}

func wslLoginWithEnv(ctx context.Context, distribution string, env []string) bool {
	// Resolve the profile in the Linux account that actually runs agy.
	const script = `
dir=${ANTIGRAVITY_GEMINI_DIR:-"$HOME/.gemini"}
for file in "$@"; do
	if [ -f "$dir/$file" ] && [ -s "$dir/$file" ]; then exit 0; fi
done
case ${AGY_CLI_FORCE_FILE_TOKEN_STORAGE:-} in
	1|[Tt][Rr][Uu][Ee]) exit 1 ;;
esac
exit 2
`
	wslBin := processenv.WSLBinary(distribution, "sh")
	args := append([]string{"-c", script, "miya-agy-auth"}, savedTokenPaths...)
	cmd := processenv.CommandContext(ctx, wslBin, args...)
	if len(env) > 0 {
		cmd.Env = processenv.Environ(wslBin, env...)
	}
	processenv.Prepare(cmd)
	if err := cmd.Run(); err == nil {
		return true
	}
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 2 {
		return false
	}
	if fileOnly(envLookup(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE")) {
		return false
	}
	return secretServiceLogin(ctx, processenv.WSLBinary(distribution, "gdbus"))
}

func secretServiceLogin(ctx context.Context, binary string) bool {
	// SearchItems returns unlocked and locked object paths. Only an unlocked
	// match is usable without an additional prompt.
	cmd := processenv.CommandContext(ctx, binary, "call", "--session",
		"--dest", "org.freedesktop.secrets", "--object-path", "/org/freedesktop/secrets",
		"--method", "org.freedesktop.Secret.Service.SearchItems",
		"{'service': 'gemini', 'username': 'antigravity'}")
	processenv.Prepare(cmd)
	out, err := cmd.Output()
	return err == nil && bytes.HasPrefix(bytes.TrimSpace(out), []byte("([objectpath "))
}
