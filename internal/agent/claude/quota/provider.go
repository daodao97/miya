package quota

import (
	"context"
	"time"

	claudelogin "miya/internal/agent/claude/login"
	"miya/internal/agent/cli"
	"miya/internal/agent/quota"
)

type Provider struct{}

func (Provider) ID() string { return "claude" }

func (Provider) Read(ctx context.Context) (quota.Reading, error) {
	binary, home, err := cli.Location("claude")
	if err != nil {
		return quota.Reading{Agent: "claude"}, err
	}
	authCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	identity, _ := (claudelogin.Provider{Binary: binary, Home: home}).Check(authCtx)
	cancel()
	accountPresent := identity.LoggedIn && (identity.Method == "claude.ai" || identity.Email != "" || identity.Plan != "")
	windows, err := readClaude(ctx, binary, home)
	return quota.Reading{Agent: "claude", Windows: windows, SignedIn: accountPresent || len(windows) != 0}, err
}
