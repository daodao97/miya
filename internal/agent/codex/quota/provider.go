package quota

import (
	"context"
	"errors"
	"strings"

	"miya/internal/agent/cli"
	native "miya/internal/agent/codex/native"
	"miya/internal/agent/quota"
)

type Provider struct{}

func (Provider) ID() string { return "codex" }

func findCodexBinary(override string) (string, error) {
	if bin := strings.TrimSpace(override); bin != "" {
		return bin, nil
	}
	if bin, err := native.Binary(); err == nil {
		return bin, nil
	}
	bin, err := cli.FindBinary("codex")
	if err != nil {
		return "", errors.New("Could not find codex command")
	}
	return bin, nil
}

func (p Provider) Read(ctx context.Context) (quota.Reading, error) {
	return p.ReadProfile(ctx, quota.Target{Agent: "codex"}, true)
}

func (Provider) ReadProfile(ctx context.Context, target quota.Target, _ bool) (quota.Reading, error) {
	binary, err := findCodexBinary(target.Binary)
	if err != nil {
		return quota.Reading{Agent: "codex", ProfileID: target.ProfileID, ProfileName: target.ProfileName}, err
	}
	home := strings.TrimSpace(target.Home)
	if home == "" {
		home, err = cli.ConfigDir("codex")
		if err != nil {
			return quota.Reading{Agent: "codex", ProfileID: target.ProfileID, ProfileName: target.ProfileName}, errors.New("Unable to read the local configuration directory")
		}
	}
	r, err := readCodex(ctx, binary, home)
	r.ProfileID = target.ProfileID
	r.ProfileName = target.ProfileName
	return r, err
}

func (p Provider) Reset(ctx context.Context, attempt quota.ResetAttempt) (quota.ResetResult, error) {
	return p.ResetProfile(ctx, quota.Target{Agent: "codex"}, attempt)
}

func (Provider) ResetProfile(ctx context.Context, target quota.Target, attempt quota.ResetAttempt) (quota.ResetResult, error) {
	binary, err := findCodexBinary(target.Binary)
	if err != nil {
		return quota.ResetResult{}, errors.New("codex command not found")
	}
	home := strings.TrimSpace(target.Home)
	if home == "" {
		home, err = cli.ConfigDir("codex")
	}
	if err != nil || home != attempt.Home {
		return quota.ResetResult{}, errors.New("The Codex configuration directory changed. Refresh and confirm again.")
	}
	res, err := useCodexReset(ctx, binary, home, attempt)
	res.Reading.ProfileID = target.ProfileID
	res.Reading.ProfileName = target.ProfileName
	return res, err
}
