package quota

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/cli"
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

func usageResponse(ctx context.Context, binary string) ([]byte, error) {
	return usageResponseWithEnv(ctx, binary, nil)
}

func usageResponseWithEnv(ctx context.Context, binary string, env []string) ([]byte, error) {
	if !SignedInWithEnv(ctx, binary, env) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errUsageUnavailable
	}
	// The usage subcommand returns an error when signed out instead of starting login.
	args := []string{"usage", "--json"}
	childEnv := append([]string(nil), env...)
	if dir := strings.TrimSpace(explicitEnvValue(env, "ANTIGRAVITY_GEMINI_DIR")); dir != "" {
		args = append(args, "--gemini-dir", dir)
	} else if isLeakedMiyaProfileDir(os.Getenv("ANTIGRAVITY_GEMINI_DIR")) {
		if dir := profileDirFromEnv(env); dir != "" {
			args = append(args, "--gemini-dir", dir)
			childEnv = append(childEnv, "ANTIGRAVITY_GEMINI_DIR="+dir, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=")
		}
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
