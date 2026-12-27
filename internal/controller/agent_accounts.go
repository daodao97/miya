package controller

import (
	"context"
	"maps"
	"time"

	agyquota "miya/internal/agent/antigravity/quota"
	"miya/internal/agent/catalog"
	claudelogin "miya/internal/agent/claude/login"
	codexlogin "miya/internal/agent/codex/login"
	codex "miya/internal/agent/codex/native"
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
		var fastChecks, slowChecks []func(context.Context) bool
		hasAgentProfile := false
		for _, p := range c.Profiles.Profiles {
			if p.Agent != id || p.Archived {
				continue
			}
			hasAgentProfile = true
			if !p.Enabled {
				continue
			}
			if check, slow := c.profileAccountCheck(p); check != nil {
				if slow {
					slowChecks = append(slowChecks, check)
				} else {
					fastChecks = append(fastChecks, check)
				}
			}
		}
		checks := append(fastChecks, slowChecks...)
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
		if hasAgentProfile {
			return func(context.Context) bool { return false }
		}
	}
	return c.legacyAgentAccountCheck(id)
}

func checkCodexProvider(ctx context.Context, prov codexlogin.Provider) bool {
	identity, err := prov.Check(ctx)
	if err == nil {
		return identity.LoggedIn
	}
	if prov.Client != nil && ctx.Err() == nil {
		identity, err = prov.Check(ctx)
		return err == nil && identity.LoggedIn
	}
	return false
}

func (c *Controller) profileAccountCheck(p profile.Profile) (func(context.Context) bool, bool) {
	if p.AuthMode == profile.AuthProvider {
		if _, ok := c.Providers.cfg.TargetFor(p.Agent, p.ProviderID); ok {
			return func(context.Context) bool { return true }, false
		}
		return nil, false
	}
	switch p.Agent {
	case catalog.Codex:
		cl := c.codexClientForProfile(p.ID)
		if cl != nil && c.codexReadyForProfile(p.ID) {
			prov := codexlogin.Provider{Client: cl}
			return func(ctx context.Context) bool { return checkCodexProvider(ctx, prov) }, false
		}
		if rt, ok := c.codexRuntimes().Get(p.ID); ok && rt.Connecting {
			return nil, false
		}
		binary, _, configDir, err := c.codexLaunchForProfile(p.ID)
		if err != nil {
			return nil, false
		}
		if binary == "" {
			binary, err = codex.Binary()
			if err != nil {
				return nil, false
			}
		}
		prov := codexlogin.Provider{Binary: binary, Home: configDir}
		return func(ctx context.Context) bool { return checkCodexProvider(ctx, prov) }, true
	case catalog.Claude:
		st := c.claudeSnapshotForProfile(p.ID)
		if st.Binary == "" || st.Error != "" {
			return nil, false
		}
		if pinative.ProviderFromClaude(st.Args, st.Env).Token != "" {
			return func(context.Context) bool { return true }, false
		}
		prov := claudelogin.Provider{Binary: st.Binary, Home: st.ConfigDir, Env: st.Env}
		return func(ctx context.Context) bool {
			identity, err := prov.Check(ctx)
			return err == nil && identity.LoggedIn
		}, false
	case catalog.Pi:
		st := c.piSnapshotForProfile(p.ID)
		if st.Binary == "" || st.Error != "" {
			return nil, false
		}
		if st.Provider.Usable() {
			return func(context.Context) bool { return true }, false
		}
		binary, args, env := st.Binary, st.Args, st.Env
		return func(ctx context.Context) bool { return pinative.HasAvailableModels(ctx, binary, args, env) }, false
	case catalog.Antigravity:
		st := c.antigravityStateForProfile(p.ID)
		if st.Binary == "" || st.Problem != "" {
			return nil, false
		}
		binary, env := st.Binary, st.Env
		return func(ctx context.Context) bool { return agyquota.SignedInWithEnv(ctx, binary, env) }, false
	}
	return nil, false
}

func (c *Controller) legacyAgentAccountCheck(id string) func(context.Context) bool {
	unavailable := func(context.Context) bool { return false }
	switch id {
	case catalog.Codex:
		if _, ok := c.Providers.cfg.For(id); ok {
			return func(context.Context) bool { return true }
		}
		if c.Client != nil && c.Ready != nil && c.Ready() {
			p := codexlogin.Provider{Client: c.Client}
			return func(ctx context.Context) bool { return checkCodexProvider(ctx, p) }
		}
		if c.Connecting {
			return unavailable
		}
		binary, err := codex.Binary()
		if err != nil || binary == "" {
			return unavailable
		}
		p := codexlogin.Provider{Binary: binary}
		return func(ctx context.Context) bool { return checkCodexProvider(ctx, p) }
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
