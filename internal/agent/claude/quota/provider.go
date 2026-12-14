package quota

import (
	"context"
	"errors"
	"strings"
	"time"

	claudelogin "miya/internal/agent/claude/login"
	"miya/internal/agent/cli"
	"miya/internal/agent/quota"
)

type Provider struct{}

func (Provider) ID() string { return "claude" }

func (p Provider) Read(ctx context.Context) (quota.Reading, error) {
	return p.ReadProfile(ctx, quota.Target{Agent: "claude"}, false)
}

func (Provider) ReadProfile(ctx context.Context, target quota.Target, includeAccount bool) (quota.Reading, error) {
	binary := strings.TrimSpace(target.Binary)
	if binary == "" {
		var err error
		binary, err = cli.FindBinary("claude")
		if err != nil {
			return quota.Reading{Agent: "claude", ProfileID: target.ProfileID, ProfileName: target.ProfileName}, errors.New("Could not find claude command")
		}
	}
	home := strings.TrimSpace(target.Home)
	if home == "" {
		var err error
		home, err = cli.ConfigDir("claude")
		if err != nil {
			return quota.Reading{Agent: "claude", ProfileID: target.ProfileID, ProfileName: target.ProfileName}, errors.New("Unable to read the local configuration directory")
		}
	}
	authCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	identity, _ := (claudelogin.Provider{Binary: binary, Home: home, Env: target.Env}).Check(authCtx)
	cancel()
	accountPresent := identity.LoggedIn && (identity.Method == "claude.ai" || identity.Email != "" || identity.Plan != "")
	windows, err := readClaudeWithEnv(ctx, binary, home, target.Env)
	r := quota.Reading{
		Agent:       "claude",
		ProfileID:   target.ProfileID,
		ProfileName: target.ProfileName,
		Windows:     windows,
		SignedIn:    accountPresent || len(windows) != 0,
		Home:        home,
	}
	if includeAccount {
		r.Account = identity.Email
		r.Plan = identity.Plan
	}
	return r, err
}
