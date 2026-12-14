package quota

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/cli"
	"miya/internal/agent/profile"
	"miya/internal/agent/quota"
	"miya/internal/processenv"
)

type Provider struct {
	Binary string
	Env    []string
}

func (Provider) ID() string { return catalog.For(catalog.Antigravity).UsageID }

func (p Provider) Read(ctx context.Context) (quota.Reading, error) {
	return p.read(ctx, false)
}

func (p Provider) ReadWithAccount(ctx context.Context) (quota.Reading, error) {
	return p.read(ctx, true)
}

func (p Provider) ReadProfile(ctx context.Context, target quota.Target, includeAccount bool) (quota.Reading, error) {
	sub := Provider{
		Binary: strings.TrimSpace(target.Binary),
		Env:    target.Env,
	}
	if sub.Binary == "" {
		sub.Binary = p.Binary
	}
	if len(sub.Env) == 0 {
		sub.Env = p.Env
	}
	if home := strings.TrimSpace(target.Home); home != "" && envLookup(sub.Env, "ANTIGRAVITY_GEMINI_DIR") == "" {
		sub.Env = profile.AntigravityIsolatedEnv(sub.Env, home, target.Legacy)
	}
	r, err := sub.read(ctx, includeAccount)
	r.ProfileID = target.ProfileID
	r.ProfileName = target.ProfileName
	if strings.TrimSpace(target.Home) != "" {
		r.Home = target.Home
	}
	return r, err
}

func (p Provider) read(ctx context.Context, includeAccount bool) (quota.Reading, error) {
	r := quota.Reading{Agent: p.ID()}
	binary := p.Binary
	if binary == "" {
		var err error
		binary, err = cli.FindBinary(catalog.For(catalog.Antigravity).Command)
		if err != nil {
			return r, errors.New("Antigravity CLI was not found.")
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := usageResponseWithEnv(ctx, binary, p.Env)
	if err != nil {
		return r, err
	}
	reply, err := decodeUsage(out)
	if err != nil {
		return r, err
	}
	r.SignedIn = true
	r.Windows, err = quotaWindows(reply)
	if includeAccount {
		r.Account, r.Plan = subscriptionAccountWithEnv(ctx, binary, p.Env)
	}
	return r, err
}

var errUsageUnavailable = errors.New("Failed to read Antigravity usage. Check CLI sign-in.")

func usageResponseWithEnv(ctx context.Context, binary string, env []string) ([]byte, error) {
	if !SignedInWithEnv(ctx, binary, env) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errUsageUnavailable
	}
	childEnv := append([]string(nil), env...)
	dir := strings.TrimSpace(envLookup(env, "ANTIGRAVITY_GEMINI_DIR"))
	if isLeakedMiyaProfileDir(os.Getenv("ANTIGRAVITY_GEMINI_DIR")) {
		childEnv = append(childEnv, "ANTIGRAVITY_GEMINI_DIR="+dir,
			"AGY_CLI_FORCE_FILE_TOKEN_STORAGE="+explicitEnvValue(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE"))
	}
	// Unlike acp, agy 1.5.30 usage rejects --gemini-dir and looks in
	// ~/.gemini even with ANTIGRAVITY_GEMINI_DIR set. Point only this child
	// at the selected profile without copying credentials or changing them.
	args := []string{"usage", "--json"}
	if target, wsl := processenv.WSL(binary); wsl && dir != "" {
		// HOME and symlinks must be set up inside the distribution.
		const script = `set -e
home=$(mktemp -d)
trap 'rm -f "$home/.gemini"; rmdir "$home"' EXIT
ln -s -- "$1" "$home/.gemini"
shift
HOME="$home" "$@"`
		binary = processenv.WSLBinary(target.Distribution, "sh")
		args = append([]string{"-c", script, "miya-agy-usage", dir, target.Binary}, args...)
	} else if dir != "" {
		dir, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		home, _ := os.UserHomeDir()
		if dir != filepath.Join(home, ".gemini") {
			tmp, err := os.MkdirTemp("", "miya-agy-usage-")
			if err != nil {
				return nil, err
			}
			defer os.RemoveAll(tmp)
			if err := os.Symlink(dir, filepath.Join(tmp, ".gemini")); err != nil {
				return nil, err
			}
			home = tmp
		}
		key := "HOME"
		if runtime.GOOS == "windows" {
			key = "USERPROFILE"
		}
		childEnv = append(childEnv, key+"="+home)
	}
	cmd := processenv.CommandContext(ctx, binary, args...)
	cmd.Env, cmd.Dir, cmd.Stderr = processenv.Environ(binary, childEnv...), os.TempDir(), io.Discard
	cmd.WaitDelay = time.Second
	cli.IsolateReader(cmd)
	processenv.Prepare(cmd)
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errUsageUnavailable
	}
	return out, nil
}
