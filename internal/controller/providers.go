package controller

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	codex "miya/internal/agent/codex/native"
	pinative "miya/internal/agent/pi/native"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/chat/model"
	"miya/internal/uiruntime"
)

// providerState is the providers configured in Miya and what the processes
// of each agent get appended for the one it uses. The service host keeps
// the configuration and its keys; a window mirrors views without keys.
type providerState struct {
	cfg   provider.Config
	views []provider.View
	use   map[string]string
	// claudeArgs are ClaudeArgs with the provider's --settings, made again
	// when claudeFrom changes or after a few seconds, so an edit to a
	// --settings file of the user's own reaches the next turn.
	claudeArgs []string
	claudeFrom string
	claudeAt   time.Time
	codex      provider.Launch
	// codexApplied is the Codex launch the running app-server has;
	// codexStale says it differs and the app-server restarts once idle.
	codexApplied string
	codexStale   bool
	err          string
}

// loadProviders reads the configuration as the controller starts.
func (c *Controller) loadProviders() {
	cfg, err := provider.Load()
	c.Providers.err = ""
	if err != nil {
		c.Providers.err = err.Error()
	}
	c.Providers.cfg = cfg
	c.applyProviders()
	c.Providers.codexApplied = launchKey(c.Providers.codex)
}

// applyProviders makes what the agents' next processes get from the
// configuration.
func (c *Controller) applyProviders() {
	p := &c.Providers
	p.views, p.use = p.cfg.Views(), maps.Clone(p.cfg.Use)
	p.codex = provider.CodexLaunch(p.cfg)
	p.claudeFrom, p.claudeAt = "", time.Time{}
	c.Pi.providerAt = time.Time{}
	c.invalidateProfileRuntimes()
	if c.Memories().Engine != nil {
		c.Memories().Engine.Configure(c.claudeCLIForProfile(c.MemoryProfileID()))
	}
	uiruntime.Invalidate()
}

// ProviderViews are the configured providers, without their keys.
func (c *Controller) ProviderViews() []provider.View { return c.Providers.views }

// ProviderUse is the provider each agent uses, by agent; absent is the
// agent's own configuration.
func (c *Controller) ProviderUse() map[string]string { return c.Providers.use }

// ProviderError is the last failure to read, save or apply providers.
func (c *Controller) ProviderError() string { return c.Providers.err }

// SaveProvider adds or changes a provider.
func (c *Controller) SaveProvider(e provider.Edit) error {
	if c.Remote != nil {
		return c.Remote.Call("providerSave", e, nil)
	}
	cfg := cloneProviders(c.Providers.cfg)
	if _, err := cfg.Apply(e); err != nil {
		return err
	}
	return c.commitProviders(cfg)
}

// DeleteProvider removes a provider. If any active non-legacy profile
// references it, deletion is blocked instead of silently reverting to native auth.
func (c *Controller) DeleteProvider(id string) error {
	if c.Remote != nil {
		return c.Remote.Call("providerDelete", id, nil)
	}
	if refs := c.ProviderReferencingProfiles(id); len(refs) > 0 {
		return fmt.Errorf("provider %q is referenced by active profiles (%s); archive or update them first", id, strings.Join(refs, ", "))
	}
	cfg := cloneProviders(c.Providers.cfg)
	cfg.Delete(id)
	return c.commitProviders(cfg)
}

// EnableProvider turns a provider on or off for one agent. An agent uses
// one provider at a time: turning one on turns off the one it had.
func (c *Controller) EnableProvider(agent, id string, on bool) error {
	u := provider.Use{Agent: agent, ID: id}
	if !on {
		if c.Providers.use[agent] != id {
			return nil
		}
		u.ID = ""
	}
	return c.UseProvider(u)
}

// UseProvider records the provider an agent uses; ID "" is the agent's own
// configuration.
func (c *Controller) UseProvider(u provider.Use) error {
	if c.Remote != nil {
		return c.Remote.Call("providerUse", u, nil)
	}
	cfg := cloneProviders(c.Providers.cfg)
	if err := cfg.Choose(u); err != nil {
		return err
	}
	return c.commitProviders(cfg)
}

// ProviderModelsFetch returns the request for a provider's models, as
// edited, to run off the main thread; an edit without a key uses the saved
// provider's. It is made on the main thread, which owns the configuration.
func (c *Controller) ProviderModelsFetch(e provider.Edit) func(context.Context) ([]string, error) {
	if remote := c.Remote; remote != nil {
		return func(context.Context) ([]string, error) {
			var out []string
			err := remote.Call("providerModels", e, &out)
			return out, err
		}
	}
	p := c.providerToFetch(e)
	return func(ctx context.Context) ([]string, error) { return provider.FetchModels(ctx, p) }
}

// providerToFetch is the provider an edit describes, with the saved key
// when the edit has none.
func (c *Controller) providerToFetch(e provider.Edit) provider.Provider {
	p := provider.Provider{APIKey: strings.TrimSpace(e.APIKey)}
	for _, ep := range e.Endpoints {
		if u := strings.TrimRight(strings.TrimSpace(ep.BaseURL), "/"); u != "" {
			p.Endpoints = append(p.Endpoints, provider.Endpoint{API: ep.API, BaseURL: u})
		}
	}
	if p.APIKey == "" {
		if saved, ok := c.Providers.cfg.Find(e.ID); ok {
			p.APIKey = saved.APIKey
		}
	}
	return p
}

// commitProviders saves cfg and applies it.
func (c *Controller) commitProviders(cfg provider.Config) error {
	if err := provider.Save(cfg); err != nil {
		c.Providers.err = err.Error()
		uiruntime.Invalidate()
		return err
	}
	prevLegacyProvider := make(map[string]bool)
	for _, p := range c.Profiles.Profiles {
		if p.Legacy && p.AuthMode == profile.AuthProvider {
			prevLegacyProvider[p.ID] = true
		}
	}
	c.Providers.cfg, c.Providers.err = cfg, ""
	c.syncLegacyProfilesFromProviders()
	for _, p := range c.Profiles.Profiles {
		if p.Archived {
			continue
		}
		if p.AuthMode == profile.AuthProvider {
			if err := c.syncProfileHomeSettings(p, false); err != nil {
				c.Providers.err = err.Error()
			}
		} else if p.Legacy && prevLegacyProvider[p.ID] {
			if err := c.syncProfileHomeSettings(p, true); err != nil {
				c.Providers.err = err.Error()
			}
		}
	}
	c.applyProviders()
	c.restartCodexForProviders()
	c.refreshAgentAccounts()
	return nil
}

func cloneProviders(cfg provider.Config) provider.Config {
	out := provider.Config{Providers: slices.Clone(cfg.Providers), Use: maps.Clone(cfg.Use)}
	for i := range out.Providers {
		out.Providers[i].Models = slices.Clone(out.Providers[i].Models)
	}
	return out
}

// claudeLaunchArgsChecked returns the Claude Code command's arguments with the
// configured provider's --settings file. On failure it returns an explicit
// error and never silently falls back to the user's native account.
func (c *Controller) claudeLaunchArgsChecked() ([]string, error) {
	p, ok := c.Providers.cfg.For(catalog.Claude)
	if c.Remote != nil || !ok {
		return c.ClaudeArgs, nil
	}
	profileID := c.DefaultProfileID(catalog.Claude)
	from := profileID + "\x00" + p.ID + "\x00" + strings.Join(c.ClaudeArgs, "\x00")
	if from == c.Providers.claudeFrom && time.Since(c.Providers.claudeAt) < 5*time.Second {
		return c.Providers.claudeArgs, nil
	}
	args, err := provider.ClaudeArgsForProfile(p, profileID, c.ClaudeArgs)
	if err != nil {
		// Without its settings file Claude Code would reach the user's own
		// account in place of the provider: report the failure instead of
		// falling back silently.
		c.Providers.err = "Claude Code provider: " + err.Error()
		return nil, err
	}
	c.Providers.claudeArgs, c.Providers.claudeFrom, c.Providers.claudeAt = args, from, time.Now()
	return args, nil
}

// claudeCLI is Claude Code's command for Miya's own uses of it — memory
// extraction, automations — on the default Claude profile.
func (c *Controller) claudeCLI() claude.CLI {
	return c.claudeCLIForProfile("")
}

// claudeCLIForProfile resolves Claude Code's CLI launch for a specific profile
// (or the default Claude profile when profileID is empty). When an explicit
// profileID is invalid or unavailable, it returns an empty CLI without falling
// back to another profile.
func (c *Controller) claudeCLIForProfile(profileID string) claude.CLI {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		pid = c.DefaultProfileID(catalog.Claude)
	}
	snap := c.claudeSnapshotForProfile(pid)
	if snap.Binary == "" || snap.Error != "" {
		return claude.CLI{}
	}
	return claude.CLI{Binary: snap.Binary, Args: append([]string(nil), snap.Args...), Env: append([]string(nil), snap.Env...)}
}

// piConfiguredProvider is the provider chosen for pi, as pi's extension
// registers it.
func (c *Controller) piConfiguredProvider() (pinative.Provider, bool) {
	p, ok := c.Providers.cfg.For(catalog.Pi)
	if !ok {
		return pinative.Provider{}, false
	}
	return pinative.Provider{
		BaseURL: p.BaseURL, Token: p.APIKey, Bearer: p.API == provider.Anthropic,
		Model: p.Model(), Source: p.Name, API: provider.PiAPI(p.API), Name: p.Name, Models: slices.Clone(p.Models),
	}, true
}

// codexLaunch is what the Codex app-server gets for providers.
func (c *Controller) codexLaunch() provider.Launch { return c.Providers.codex }

// codexProviderModels are the models of the provider Codex uses, which
// replace the list Codex reports: it lists OpenAI's own whatever its
// provider is.
func (c *Controller) codexProviderModels() ([]codex.Model, bool) {
	p, ok := c.Providers.cfg.For(catalog.Codex)
	if !ok || len(p.Models) == 0 {
		return nil, false
	}
	out := make([]codex.Model, len(p.Models))
	for i, m := range p.Models {
		out[i] = codex.Model{ID: m, Model: m, DisplayName: m, IsDefault: i == 0}
	}
	return out, true
}

func launchKey(l provider.Launch) string {
	return strings.Join(l.Args, "\x00") + "\x01" + strings.Join(l.Env, "\x00")
}

// codexBusy is whether a Codex conversation is running a turn.
func (c *Controller) codexBusy() bool {
	for _, t := range c.AllThreads() {
		if t.Busy && (t.Agent == "" || t.Agent == model.AgentCodex) {
			return true
		}
	}
	return false
}

// restartCodexForProviders restarts each Codex profile app-server whose launch
// config changed: at once while that profile has no running turn, else after
// its last turn completes (codexTurnSettledForProfile). Unaffected profiles
// keep running without restart, and a running turn is never cut off.
func (c *Controller) restartCodexForProviders() {
	if launchKey(c.Providers.codex) == c.Providers.codexApplied {
		c.Providers.codexStale = false
	} else {
		c.Providers.codexStale = true
	}

	runtimes := c.codexRuntimes().All()
	if len(runtimes) == 0 {
		if !c.Providers.codexStale {
			return
		}
		if c.Client == nil && !c.Connecting {
			// nothing started yet: the next Connect starts with the new launch
			return
		}
		if c.codexBusy() {
			return
		}
		c.restartCodex()
		return
	}

	for _, rt := range runtimes {
		active, applied := c.codexRuntimes().providerCheckInfo(rt.ProfileID)
		if !active {
			continue
		}
		_, launch, _, err := c.codexLaunchForProfile(rt.ProfileID)
		if err == nil && launchKey(launch) == applied {
			c.codexRuntimes().MarkStale(rt.ProfileID, false)
			continue
		}
		c.codexRuntimes().MarkStale(rt.ProfileID, true)
		if c.codexBusyForProfile(rt.ProfileID) {
			continue
		}
		c.restartCodexProfile(rt.ProfileID)
	}
}

// codexTurnSettled restarts a stale app-server once Codex is idle.
func (c *Controller) codexTurnSettled() {
	c.codexTurnSettledForProfile(c.DefaultProfileID(catalog.Codex))
}

// restartCodex closes the primary Codex app-server and starts it again.
func (c *Controller) restartCodex() {
	c.restartCodexProfile(c.DefaultProfileID(catalog.Codex))
}
