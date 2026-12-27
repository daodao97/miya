package controller

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"miya/internal/agent"
	"miya/internal/agent/catalog"
	claudeagent "miya/internal/agent/claude"
	piagent "miya/internal/agent/pi"
	"miya/internal/agent/profile"
	"miya/internal/appdir"
	threadlist "miya/internal/chat/history"
	"miya/internal/chat/model"
)

// loadProfiles loads and migrates legacy agent/provider settings into the
// versioned profile store while keeping existing provider configs intact.
// If profiles.json exists but cannot be read or parsed, loadProfiles records
// ProfileError and refuses to overwrite the existing file.
func (c *Controller) loadProfiles() {
	existing, err := profile.Load()
	if err != nil {
		c.ProfileError = err.Error()
		c.Profiles = profile.Config{}
		c.ProfileViewsCache = nil
		return
	}
	c.ProfileError = ""
	seeds := c.legacyProfileSeeds()
	migrated := profile.MigrateFromLegacy(existing, c.Providers.cfg, seeds)
	if err := profile.Save(migrated); err != nil {
		c.ProfileError = err.Error()
	}
	if c.Remote == nil {
		for _, p := range migrated.Profiles {
			if p.Archived {
				continue
			}
			if dir, err := profile.ResolveHomeDir(p); err == nil && dir != "" {
				_ = os.MkdirAll(dir, 0o700)
			}
		}
	}
	c.Profiles = migrated
	c.ProfileViewsCache = migrated.Views(c.Providers.cfg)
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for _, kv := range env {
		if val, ok := strings.CutPrefix(kv, prefix); ok {
			return val
		}
	}
	return ""
}

func envSliceToMap(env []string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make(map[string]string, len(env))
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || strings.TrimSpace(k) == "" {
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (c *Controller) legacyProfileSeeds() []profile.LegacySeed {
	var seeds []profile.LegacySeed
	for _, desc := range catalog.All() {
		seed := profile.LegacySeed{
			Agent:   desc.ID,
			Enabled: c.AgentEnabled(desc.ID),
		}
		switch desc.ID {
		case catalog.Codex:
			if c.Model != nil {
				seed.Model = c.Model()
			}
			if c.Effort != nil {
				seed.Effort = c.Effort()
			}
		case catalog.Claude:
			seed.Command = c.ClaudeCommand
			seed.ConfigDir = envValue(c.ClaudeEnv, "CLAUDE_CONFIG_DIR")
			seed.Env = envSliceToMap(c.ClaudeEnv)
			seed.Model = c.ClaudeModel
			seed.Effort = c.ClaudeEffort
		case catalog.Pi:
			seed.Command = c.Pi.Command
			seed.ConfigDir = envValue(c.Pi.Env, "PI_CODING_AGENT_DIR")
			seed.Env = envSliceToMap(c.Pi.Env)
			seed.Model = c.Pi.Model
			seed.Effort = c.Pi.Effort
		case catalog.Antigravity:
			seed.Model = c.Antigravity.model
			seed.Effort = c.Antigravity.effort
		}
		seeds = append(seeds, seed)
	}
	return seeds
}

// syncLegacyProfileEnabled keeps the legacy profile's Enabled/Default state in
// sync with Stage-1 SetAgentEnabled calls without overwriting a corrupt store.
func (c *Controller) syncLegacyProfileEnabled(agentID string, on bool) {
	if c.ProfileError != "" || len(c.Profiles.Profiles) == 0 {
		return
	}
	legID := profile.LegacyID(agentID)
	changed := false
	for i := range c.Profiles.Profiles {
		if c.Profiles.Profiles[i].ID == legID {
			if c.Profiles.Profiles[i].Enabled != on {
				c.Profiles.Profiles[i].Enabled = on
				changed = true
			}
			break
		}
	}
	if c.Profiles.Defaults == nil {
		c.Profiles.Defaults = map[string]string{}
	}
	if on {
		if c.Profiles.Defaults[agentID] == "" {
			c.Profiles.Defaults[agentID] = legID
			changed = true
		}
	} else if c.Profiles.Defaults[agentID] == legID {
		delete(c.Profiles.Defaults, agentID)
		changed = true
	}
	if !changed {
		return
	}
	c.ProfileViewsCache = c.Profiles.Views(c.Providers.cfg)
	if c.Remote == nil {
		if err := profile.Save(c.Profiles); err != nil {
			c.ProfileError = err.Error()
		}
	}
}

// syncLegacyProfilesFromProviders refreshes legacy profile provider bindings
// during Stage-1 compatibility when legacy provider.Config.Use changes.
func (c *Controller) syncLegacyProfilesFromProviders() {
	if c.ProfileError != "" || len(c.Profiles.Profiles) == 0 {
		return
	}
	changed := false
	for i := range c.Profiles.Profiles {
		p := &c.Profiles.Profiles[i]
		if !p.Legacy || p.ID != profile.LegacyID(p.Agent) {
			continue
		}
		chosenID := strings.TrimSpace(c.Providers.cfg.Use[p.Agent])
		wantMode := profile.AuthNative
		if chosenID != "" {
			wantMode = profile.AuthProvider
		}
		if p.AuthMode != wantMode || p.ProviderID != chosenID {
			p.AuthMode = wantMode
			p.ProviderID = chosenID
			changed = true
		}
	}
	c.ProfileViewsCache = c.Profiles.Views(c.Providers.cfg)
	if changed && c.Remote == nil {
		if err := profile.Save(c.Profiles); err != nil {
			c.ProfileError = err.Error()
		}
	}
}

// ProfileViews returns live credential-free profile views for UI, mobile, and MCP.
func (c *Controller) ProfileViews() []profile.View {
	if c.Remote != nil || c.Mirror != nil {
		return append([]profile.View(nil), c.ProfileViewsCache...)
	}
	views := c.Profiles.Views(c.Providers.cfg)
	c.ProfileViewsCache = views
	return append([]profile.View(nil), views...)
}

// DefaultProfileID returns the configured default profile ID for agentID,
// falling back to the deterministic legacy profile ID only when no profile
// store is initialized or no explicit default is configured.
func (c *Controller) DefaultProfileID(agentID string) string {
	norm := catalog.Normalize(agentID)
	if norm == "" {
		norm = strings.ToLower(strings.TrimSpace(agentID))
	}
	if p, ok := c.Profiles.DefaultFor(norm); ok && p.ID != "" {
		return p.ID
	}
	if explicit := strings.TrimSpace(c.Profiles.Defaults[norm]); explicit != "" {
		return explicit
	}
	return profile.LegacyID(norm)
}

// BackendForProfile resolves the adapter for a specific profileID without
// silently falling back to another profile or adapter when missing/invalid.
func (c *Controller) BackendForProfile(profileID string) (agent.Adapter, error) {
	id := strings.TrimSpace(profileID)
	if id == "" {
		return nil, fmt.Errorf("profile id is required")
	}
	if !profile.ValidID(id) {
		return nil, fmt.Errorf("invalid profile id %q", id)
	}
	if len(c.Profiles.Profiles) == 0 {
		// A service window resolves Pi controls from credential-free views.
		if p := c.mirroredProfile(catalog.Pi, id); p != nil {
			if !p.Enabled || p.Archived {
				return nil, fmt.Errorf("Pi profile %q is unavailable", id)
			}
			return piagent.New(piAgentHost{agentWorkspace: agentWorkspace{c}, profileID: id}), nil
		}
		// Compatibility path when a controller was initialized without profiles.
		for _, b := range c.Adapters() {
			if profile.LegacyID(b.ID()) == id {
				return b, nil
			}
		}
		return nil, fmt.Errorf("profile %q not found", id)
	}
	p, ok := c.Profiles.Find(id)
	if !ok {
		return nil, fmt.Errorf("profile %q not found", id)
	}
	if p.Archived {
		return nil, fmt.Errorf("profile %q is archived", id)
	}
	if !p.Enabled {
		return nil, fmt.Errorf("profile %q is disabled", id)
	}
	if err := profile.Validate(p, c.Providers.cfg); err != nil {
		return nil, fmt.Errorf("profile %q invalid: %w", id, err)
	}
	if ref := strings.TrimSpace(p.ReuseClaudeProfileID); ref != "" {
		if err := profile.ValidateReuseClaudeProfile(ref, c.Profiles, c.Providers.cfg); err != nil {
			return nil, fmt.Errorf("profile %q invalid: %w", id, err)
		}
	}
	switch p.Agent {
	case catalog.Codex:
		return c.codexAdapterFor(p.ID), nil
	case catalog.Claude:
		return claudeagent.New(claudeAgentHost{agentWorkspace: agentWorkspace{c}, profileID: p.ID}), nil
	case catalog.Pi:
		return piagent.New(piAgentHost{agentWorkspace: agentWorkspace{c}, profileID: p.ID}), nil
	case catalog.Antigravity:
		return c.antigravityAdapterFor(p.ID), nil
	}
	for _, b := range c.Adapters() {
		if b.ID() == p.Agent {
			return b, nil
		}
	}
	return nil, fmt.Errorf("adapter for agent %q not found", p.Agent)
}

func (c *Controller) threadRefWithProfile(t model.Thread) model.ThreadRef {
	ref := model.ThreadRef{
		Source:    c.ReferenceSource,
		Backend:   model.ThreadAgent(t),
		SessionID: t.ServerID,
	}
	if strings.TrimSpace(t.ProfileID) != "" {
		ref.ProfileID = strings.TrimSpace(t.ProfileID)
	}
	return ref
}

// resolveSendProfile resolves and validates the target agent/profile for a send
// request (supporting explicit in-conversation agent/profile switches) while
// rejecting agent/profile mismatches and archived/disabled/invalid profiles
// without silent fallback.
func (c *Controller) resolveSendProfile(t model.Thread, req *model.SendRequest) error {
	if req == nil {
		return nil
	}
	reqAgent := catalog.Normalize(req.Agent)
	if reqAgent == "" {
		reqAgent = strings.TrimSpace(req.Agent)
	}
	reqProfile := strings.TrimSpace(req.ProfileID)

	if t.ID != 0 {
		targetAgent, targetProfile, err := c.resolveTargetProfileForThread(t, reqAgent, reqProfile)
		if err != nil {
			return err
		}
		req.Agent = targetAgent
		req.ProfileID = targetProfile
		return nil
	}

	if reqProfile != "" {
		if !profile.ValidID(reqProfile) {
			return fmt.Errorf("invalid profile id %q", reqProfile)
		}
		if len(c.Profiles.Profiles) == 0 {
			b, err := c.BackendForProfile(reqProfile)
			if err != nil {
				return err
			}
			if reqAgent != "" && b.ID() != reqAgent {
				return fmt.Errorf("profile %q belongs to agent %q, not %q", reqProfile, b.ID(), reqAgent)
			}
			if reqAgent == "" {
				req.Agent = b.ID()
			}
			req.ProfileID = reqProfile
			return nil
		}
		p, ok := c.Profiles.Find(reqProfile)
		if !ok {
			return fmt.Errorf("profile %q not found", reqProfile)
		}
		if reqAgent != "" && p.Agent != reqAgent {
			return fmt.Errorf("profile %q belongs to agent %q, not %q", reqProfile, p.Agent, reqAgent)
		}
		if _, err := c.BackendForProfile(reqProfile); err != nil {
			return err
		}
		if reqAgent == "" {
			req.Agent = p.Agent
		}
		req.ProfileID = p.ID
		return nil
	}

	targetAgent := reqAgent
	if targetAgent == "" {
		if c.Agent != nil {
			targetAgent = c.CurrentAgent()
		}
		if targetAgent == "" {
			targetAgent = catalog.Default().ID
		}
	}
	if _, ok := catalog.Lookup(targetAgent); !ok {
		return fmt.Errorf("unknown agent %q", targetAgent)
	}
	if len(c.Profiles.Profiles) > 0 {
		defID := c.DefaultProfileID(targetAgent)
		if _, err := c.BackendForProfile(defID); err != nil {
			return err
		}
		req.ProfileID = defID
	} else {
		req.ProfileID = profile.LegacyID(targetAgent)
	}
	return nil
}

// repairCachedThreadProfiles heals cached threads whose ProfileID was omitted
// by older builds of threadlist.Write. When a thread has no recorded ProfileID
// and its session does not exist in the agent's legacy home directory, but
// exists in exactly one non-legacy profile's storage, bind it back to that
// profile and persist the repaired cache.
func (c *Controller) repairCachedThreadProfiles() {
	if len(c.Profiles.Profiles) == 0 || len(c.ProjectCache) == 0 {
		return
	}
	type agentProfiles struct {
		legacy    *profile.Profile
		nonLegacy []profile.Profile
	}
	byAgent := map[string]*agentProfiles{}
	hasNonLegacy := false
	for i := range c.Profiles.Profiles {
		p := c.Profiles.Profiles[i]
		if p.Archived {
			continue
		}
		group := byAgent[p.Agent]
		if group == nil {
			group = &agentProfiles{}
			byAgent[p.Agent] = group
		}
		if p.Legacy || p.ID == profile.LegacyID(p.Agent) {
			cp := p
			group.legacy = &cp
		} else {
			group.nonLegacy = append(group.nonLegacy, p)
			hasNonLegacy = true
		}
	}
	if !hasNonLegacy {
		return
	}
	repaired := false
	for project, threads := range c.ProjectCache {
		for i := range threads {
			t := &threads[i]
			if strings.TrimSpace(t.ProfileID) != "" || strings.TrimSpace(t.ServerID) == "" {
				continue
			}
			agentID := model.ThreadAgent(*t)
			group := byAgent[agentID]
			if group == nil || len(group.nonLegacy) == 0 {
				continue
			}
			if group.legacy != nil && profileHasSession(*group.legacy, t.ServerID) {
				continue
			}
			matched := ""
			matches := 0
			for _, p := range group.nonLegacy {
				if profileHasSession(p, t.ServerID) {
					matched = p.ID
					matches++
					if matches > 1 {
						break
					}
				}
			}
			if matches == 1 && matched != "" {
				t.ProfileID = matched
				repaired = true
			}
		}
		c.ProjectCache[project] = threads
	}
	if repaired {
		threadlist.Persist(c.ProjectCache)
	}
}

func profileHasSession(p profile.Profile, sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || strings.ContainsAny(sid, `/\`) || strings.Contains(sid, "..") {
		return false
	}
	dir, _ := profile.EffectiveHomeDir(p)
	switch p.Agent {
	case catalog.Antigravity:
		if dir != "" {
			if _, err := os.Stat(filepath.Join(dir, "antigravity-cli", "conversations", sid+".db")); err == nil {
				return true
			}
			if _, err := os.Stat(filepath.Join(dir, "antigravity-cli", "brain", sid)); err == nil {
				return true
			}
		}
		file := fmt.Sprintf("%x.json", sha256.Sum256([]byte(sid)))
		var record string
		if p.Legacy || p.ID == profile.LegacyID(catalog.Antigravity) {
			record = filepath.Join(appdir.Dir(), "antigravity", file)
		} else {
			record = filepath.Join(appdir.Dir(), "antigravity", "profiles", p.ID, file)
		}
		if _, err := os.Stat(record); err == nil {
			return true
		}
		return false
	case catalog.Claude:
		if dir == "" {
			return false
		}
		matches, _ := filepath.Glob(filepath.Join(dir, "projects", "*", sid+".jsonl"))
		return len(matches) > 0
	case catalog.Pi:
		if dir == "" {
			return false
		}
		matches, _ := filepath.Glob(filepath.Join(dir, "sessions", "*", "*"+sid+"*.jsonl"))
		return len(matches) > 0
	default:
		return false
	}
}
