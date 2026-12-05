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
	r := quota.Reading{Agent: p.ID()}
	binary, err := cli.FindBinary(catalog.For(catalog.Antigravity).Command)
	if err != nil {
		return r, errors.New("Antigravity CLI was not found.")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Print mode handles /usage within the CLI without opening an ACP session.
	cmd := processenv.CommandContext(ctx, binary, "-p", "/usage", "--output-format", "json")
	cmd.Env, cmd.Dir, cmd.Stderr = processenv.Environ(binary), os.TempDir(), io.Discard
	cmd.WaitDelay = time.Second
	cli.IsolateReader(cmd)
	processenv.Prepare(cmd)
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		return r, errors.New("Failed to read Antigravity usage. Check CLI sign-in.")
	}
	r.Windows, err = parseUsage(out)
	if err == nil {
		r.Plan = readPlan(ctx, binary)
	}
	return r, err
}
