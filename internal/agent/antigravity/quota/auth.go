package quota

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"miya/internal/processenv"
)

// SignedIn checks for an existing local Antigravity login without starting agy.
func SignedIn(ctx context.Context, binary string) bool {
	if binary == "" || ctx.Err() != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if target, ok := processenv.WSL(binary); ok {
		return wslLogin(ctx, target.Distribution)
	}
	if savedToken() {
		return true
	}
	if fileOnly(os.Getenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE")) {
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

func profileDir() string {
	dir := os.Getenv("ANTIGRAVITY_GEMINI_DIR")
	if dir != "" {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".gemini")
	}
	return ""
}

func savedToken() bool {
	dir := profileDir()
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

func fileOnly(value string) bool { return value == "1" || strings.EqualFold(value, "true") }

func wslLogin(ctx context.Context, distribution string) bool {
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
	args := append([]string{"-c", script, "miya-agy-auth"}, savedTokenPaths...)
	cmd := processenv.CommandContext(ctx, processenv.WSLBinary(distribution, "sh"), args...)
	processenv.Prepare(cmd)
	if err := cmd.Run(); err == nil {
		return true
	}
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 2 {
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
