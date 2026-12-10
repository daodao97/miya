package controller

import (
	"context"
	"maps"
	"time"

	agyquota "miya/internal/agent/antigravity/quota"
	"miya/internal/agent/catalog"
	claudelogin "miya/internal/agent/claude/login"
	codexlogin "miya/internal/agent/codex/login"
	pinative "miya/internal/agent/pi/native"
	"miya/internal/uiruntime"
)

const agentAccountRefreshInterval = 5 * time.Minute

func (c *Controller) startAgentAccountChecks() {
	c.AgentAccounts = map[string]bool{}
	c.refreshAgentAccounts()
	ctx := c.Ctx
	go func() {
		ticker := time.NewTicker(agentAccountRefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				c.Dispatch(c.refreshAgentAccounts)
			}
		}
	}()
}

// Take the launch settings on the controller executor and run credential checks
// off it. A check for old settings cannot overwrite a newer result.
func (c *Controller) refreshAgentAccounts() {
	if c.Ctx == nil || c.Ctx.Err() != nil || c.AgentAccounts == nil || c.Remote != nil {
		return
	}
	if c.agentAccountsCancel != nil {
		c.agentAccountsCancel()
	}
	parent, cancel := context.WithCancel(c.Ctx)
	c.agentAccountsCancel = cancel
	for _, id := range catalog.IDs() {
		if !c.AgentEnabled(id) {
			continue
		}
		check := c.agentAccountCheck(id)
		go func() {
			ctx, stop := context.WithTimeout(parent, 15*time.Second)
			defer stop()
			available := check(ctx)
			c.Dispatch(func() {
				if parent.Err() != nil || c.AgentAccounts[id] == available {
					return
				}
				accounts := maps.Clone(c.AgentAccounts)
				accounts[id] = available
				c.AgentAccounts = accounts
				c.agentAvailabilityChanged()
			})
		}()
	}
}

func (c *Controller) agentAccountCheck(id string) func(context.Context) bool {
	unavailable := func(context.Context) bool { return false }
	switch id {
	case catalog.Codex:
		if _, ok := c.Providers.cfg.For(id); ok {
			return func(context.Context) bool { return true }
		}
		if c.Client == nil || c.Ready == nil || !c.Ready() {
			return unavailable
		}
		p := codexlogin.Provider{Client: c.Client}
		return func(ctx context.Context) bool {
			identity, err := p.Check(ctx)
			return err == nil && identity.LoggedIn
		}
	case catalog.Claude:
		if c.ClaudeBinary == "" {
			return unavailable
		}
		if _, ok := c.Providers.cfg.For(id); ok || pinative.ProviderFromClaude(c.ClaudeArgs, c.ClaudeEnv).Token != "" {
			return func(context.Context) bool { return true }
		}
		p := claudelogin.Provider{Binary: c.ClaudeBinary, Env: c.ClaudeEnv}
		return func(ctx context.Context) bool {
			identity, err := p.Check(ctx)
			return err == nil && identity.LoggedIn
		}
	case catalog.Pi:
		binary, args, env := c.Pi.Binary, c.Pi.Args, c.Pi.Env
		if binary == "" {
			return unavailable
		}
		if c.piProvider().Usable() {
			return func(context.Context) bool { return true }
		}
		return func(ctx context.Context) bool { return pinative.HasAvailableModels(ctx, binary, args, env) }
	case catalog.Antigravity:
		binary, _ := c.agentBinary(id)
		return func(ctx context.Context) bool { return binary != "" && agyquota.SignedIn(ctx, binary) }
	case catalog.GeminiWeb:
		binary, _ := c.agentBinary(id)
		return func(context.Context) bool { return binary != "" }
	}
	return unavailable
}

func (c *Controller) agentAvailabilityChanged() {
	if c.Revision != nil && c.SetRevision != nil {
		c.SetRevision(c.Revision() + 1)
		return
	}
	uiruntime.Invalidate()
}
