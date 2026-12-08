package quota

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/cli"
	"miya/internal/agent/quota"
	"miya/internal/processenv"
)

type Provider struct{}

func (Provider) ID() string { return catalog.For(catalog.Antigravity).UsageID }

func (p Provider) Read(ctx context.Context) (quota.Reading, error) {
	return p.read(ctx, false)
}

func (p Provider) ReadWithAccount(ctx context.Context) (quota.Reading, error) {
	return p.read(ctx, true)
}

func (p Provider) read(ctx context.Context, includeAccount bool) (quota.Reading, error) {
	r := quota.Reading{Agent: p.ID()}
	binary, err := cli.FindBinary(catalog.For(catalog.Antigravity).Command)
	if err != nil {
		return r, errors.New("Antigravity CLI was not found.")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := usageResponse(ctx, binary)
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
		r.Account, r.Plan = subscriptionAccount(ctx, binary)
	}
	return r, err
}

var errUsageUnavailable = errors.New("Failed to read Antigravity usage. Check CLI sign-in.")

func usageResponse(ctx context.Context, binary string) ([]byte, error) {
	if !SignedIn(ctx, binary) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errUsageUnavailable
	}
	// The usage subcommand returns an error when signed out instead of starting login.
	cmd := processenv.CommandContext(ctx, binary, "usage", "--json")
	cmd.Env, cmd.Dir, cmd.Stderr = processenv.Environ(binary), os.TempDir(), io.Discard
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
