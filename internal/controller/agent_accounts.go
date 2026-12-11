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
	"miya/internal/agent/profile"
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
		c.goBg(func() {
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
		})
	}
}

func (c *Controller) agentAccountCheck(id string) func(context.Context) bool {
	if len(c.Profiles.Profiles) > 0 {
		var checks []func(context.Context) bool
		for _, p := range c.Profiles.Profiles {
			if p.Agent != id || !p.Enabled || p.Archived {
				continue
			}
			if check := c.profileAccountCheck(p); check != nil {
				checks = append(checks, check)
			}
		}
		if len(checks) > 0 {
			return func(ctx context.Context) bool {
				for _, check := range checks {
					if check(ctx) {
						return true
					}
				}
				return false
			}
		}
	}
	return c.legacyAgentAccountCheck(id)
}

func (c *Controller) profileAccountCheck(p profile.Profile) func(context.Context) bool {
	if p.AuthMode == profile.AuthProvider {
		if _, ok := c.Providers.cfg.TargetFor(p.Agent, p.ProviderID); ok {
			return func(context.Context) bool { return true }
		}
		return nil
	}
	switch p.Agent {
	case catalog.Codex:
		cl := c.codexClientForProfile(p.ID)
		if cl == nil || !c.codexReadyForProfile(p.ID) {
			return nil
		}
		prov := codexlogin.Provider{Client: cl}
		return func(ctx context.Context) bool {
			identity, err := prov.Check(ctx)
			return err == nil && identity.LoggedIn
		}
	case catalog.Claude:
		st := c.claudeSnapshotForProfile(p.ID)
		if st.Binary == "" || st.Error != "" {
			return nil
		}
		if pinative.ProviderFromClaude(st.Args, st.Env).Token != "" {
			return func(context.Context) bool { return true }
		}
		prov := claudelogin.Provider{Binary: st.Binary, Home: st.ConfigDir, Env: st.Env}
		return func(ctx context.Context) bool {
			identity, err := prov.Check(ctx)
			return err == nil && identity.LoggedIn
		}
	case catalog.Pi:
		st := c.piSnapshotForProfile(p.ID)
		if st.Binary == "" || st.Error != "" {
			return nil
		}
		if st.Provider.Usable() {
			return func(context.Context) bool { return true }
		}
		binary, args, env := st.Binary, st.Args, st.Env
		return func(ctx context.Context) bool { return pinative.HasAvailableModels(ctx, binary, args, env) }
	case catalog.Antigravity:
		st := c.antigravityStateForProfile(p.ID)
		if st.Binary == "" || st.Problem != "" {
			return nil
		}
		binary, env := st.Binary, st.Env
		return func(ctx context.Context) bool { return agyquota.SignedInWithEnv(ctx, binary, env) }
	}
	return nil
}

func (c *Controller) legacyAgentAccountCheck(id string) func(context.Context) bool {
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
