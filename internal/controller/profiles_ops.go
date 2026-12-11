package controller

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/chat/model"
	"miya/internal/prefs"
	"miya/internal/uiruntime"
)

func cloneProfiles(cfg profile.Config) profile.Config {
	out := profile.Config{
		Version:  cfg.Version,
		Defaults: maps.Clone(cfg.Defaults),
		Profiles: make([]profile.Profile, len(cfg.Profiles)),
	}
	if out.Version == 0 {
		out.Version = profile.CurrentVersion
	}
	if out.Defaults == nil {
		out.Defaults = map[string]string{}
	}
	for i, p := range cfg.Profiles {
		p.Env = maps.Clone(p.Env)
		out.Profiles[i] = p
	}
	return out
}

// ProfileStoreError returns the last profile store load/save error, if any.
func (c *Controller) ProfileStoreError() string { return c.ProfileError }

// ProfileDefaults returns a copy of the configured default profile per agent.
func (c *Controller) ProfileDefaults() map[string]string {
	return maps.Clone(c.Profiles.Defaults)
}

// ProviderReferencingProfiles returns IDs of active (non-archived, non-legacy)
// profiles referencing providerID.
func (c *Controller) ProviderReferencingProfiles(providerID string) []string {
	pid := strings.TrimSpace(providerID)
	if pid == "" {
		return nil
	}
	var out []string
	for _, p := range c.Profiles.Profiles {
		if p.Archived || p.Legacy {
			continue
		}
		if p.AuthMode == profile.AuthProvider && p.ProviderID == pid {
			out = append(out, p.ID)
		}
	}
	return out
}

// ProviderAllReferencingProfiles returns IDs of all non-archived profiles
// (including legacy) referencing providerID, for display in Settings.
func (c *Controller) ProviderAllReferencingProfiles(providerID string) []string {
	pid := strings.TrimSpace(providerID)
	if pid == "" {
		return nil
	}
	var out []string
	for _, p := range c.Profiles.Profiles {
		if p.Archived {
			continue
		}
		if p.AuthMode == profile.AuthProvider && p.ProviderID == pid {
			out = append(out, p.ID)
		}
	}
	return out
}

// ProfileUsage reports existing threads, bots, automations, and other profiles
// that reference profileID.
func (c *Controller) ProfileUsage(profileID string) profile.Usage {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		return profile.Usage{}
	}
	var u profile.Usage
	for _, t := range c.AllThreads() {
		if model.ThreadProfileID(t) == pid {
			u.Threads++
		}
	}
	if c.botsState.store != nil {
		for _, b := range c.botsState.store.All() {
			bp := strings.TrimSpace(b.ProfileID)
			if bp == "" && b.Agent != "" {
				bp = profile.LegacyID(b.Agent)
			}
			if bp == pid {
				u.Bots++
			}
		}
	}
	if c.Auto != nil {
		for _, a := range c.Auto.Store.Automations {
			ap := strings.TrimSpace(a.ProfileID)
			if ap == "" && a.Agent != "" {
				ap = profile.LegacyID(a.Agent)
			}
			if ap == pid {
				u.Automations++
			}
		}
	}
	for _, p := range c.Profiles.Profiles {
		if p.ID != pid && !p.Archived && strings.TrimSpace(p.ReuseClaudeProfileID) == pid {
			u.ProfileIDs = append(u.ProfileIDs, p.ID)
		}
	}
	return u
}

func uniqueProfileID(cfg profile.Config, agent, name string) string {
	base := profile.NormalizeID(agent + "-" + name)
	if !profile.ValidID(base) {
		base = profile.NormalizeID(agent + "-profile")
	}
	exists := func(id string) bool {
		if id == profile.LegacyID(agent) {
			return true
		}
		_, ok := cfg.Find(id)
		return ok
	}
	if !exists(base) {
		return base
	}
	for i := 2; i < 1000; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if len(cand) > 64 {
			cand = fmt.Sprintf("%s-%d", base[:60], i)
		}
		if profile.ValidID(cand) && !exists(cand) {
			return cand
		}
	}
	return profile.NormalizeID("")
}

// SaveProfile creates or updates a Profile, persisting atomically before
// committing in-memory state. Changing AuthMode or ProviderID on a profile
// already referenced by conversations or background tasks is rejected.
func (c *Controller) SaveProfile(e profile.Edit) (profile.View, error) {
	if c.Remote != nil {
		var v profile.View
		err := c.Remote.Call("profileSave", e, &v)
		return v, err
	}
	if c.ProfileError != "" {
		return profile.View{}, fmt.Errorf("profiles store has an error: %s", c.ProfileError)
	}
	cfg := cloneProfiles(c.Profiles)
	name := strings.TrimSpace(e.Name)
	if name == "" {
		return profile.View{}, fmt.Errorf("profile name is required")
	}
	agentID := catalog.Normalize(e.Agent)
	if agentID == "" {
		return profile.View{}, fmt.Errorf("unknown agent %q", e.Agent)
	}
	authMode := e.AuthMode
	if authMode == "" {
		authMode = profile.AuthNative
	}
	provID := strings.TrimSpace(e.ProviderID)
	if authMode == profile.AuthNative {
		provID = ""
	}
	reuseClaude := strings.TrimSpace(e.ReuseClaudeProfileID)

	id := strings.TrimSpace(e.ID)
	idx := -1
	if id != "" {
		for i := range cfg.Profiles {
			if cfg.Profiles[i].ID == id {
				idx = i
				break
			}
		}
	}

	var next profile.Profile
	var prevProfile profile.Profile
	var hadExisting bool
	if idx >= 0 {
		existing := cfg.Profiles[idx]
		prevProfile = existing
		hadExisting = true
		if existing.Agent != agentID {
			return profile.View{}, fmt.Errorf("cannot change profile %q agent from %q to %q", existing.ID, existing.Agent, agentID)
		}
		usage := c.ProfileUsage(existing.ID)
		if !existing.Legacy && usage.InUse() && (existing.AuthMode != authMode || existing.ProviderID != provID) {
			return profile.View{}, fmt.Errorf("cannot change auth mode or provider of profile %q while referenced by existing conversations or tasks; create a new profile instead", existing.ID)
		}
		next = existing
		next.Name = name
		if e.Enabled != nil {
			next.Enabled = *e.Enabled
		}
		next.AuthMode = authMode
		next.ProviderID = provID
		next.ReuseClaudeProfileID = reuseClaude
		if e.Command != nil {
			next.Command = strings.TrimSpace(*e.Command)
		}
		if e.ReplaceEnv {
			next.Env = maps.Clone(e.Env)
		} else if e.Env != nil {
			if next.Env == nil {
				next.Env = map[string]string{}
			}
			for k, v := range e.Env {
				next.Env[k] = v
			}
		}
		next.Model = strings.TrimSpace(e.Model)
		next.Effort = strings.TrimSpace(e.Effort)
		if !next.Legacy && strings.TrimSpace(next.ConfigDir) == "" {
			dir, err := profile.DefaultHomeDir(next.ID)
			if err != nil {
				return profile.View{}, err
			}
			next.ConfigDir = dir
		}
		cfg.Profiles[idx] = next
	} else {
		if id == "" {
			id = uniqueProfileID(cfg, agentID, name)
		} else if !profile.ValidID(id) {
			return profile.View{}, fmt.Errorf("invalid profile id %q", id)
		} else if _, exists := cfg.Find(id); exists {
			return profile.View{}, fmt.Errorf("profile %q already exists", id)
		}
		enabled := true
		if e.Enabled != nil {
			enabled = *e.Enabled
		}
		var cmd string
		if e.Command != nil {
			cmd = strings.TrimSpace(*e.Command)
		}
		configDir := strings.TrimSpace(e.ConfigDir)
		if configDir == "" {
			dir, err := profile.DefaultHomeDir(id)
			if err != nil {
				return profile.View{}, err
			}
			configDir = dir
		}
		next = profile.Profile{
			ID:                   id,
			Name:                 name,
			Agent:                agentID,
			Enabled:              enabled,
			AuthMode:             authMode,
			ProviderID:           provID,
			ReuseClaudeProfileID: reuseClaude,
			ConfigDir:            configDir,
			Command:              cmd,
			Env:                  maps.Clone(e.Env),
			Model:                strings.TrimSpace(e.Model),
			Effort:               strings.TrimSpace(e.Effort),
		}
		cfg.Profiles = append(cfg.Profiles, next)
	}

	if err := profile.Validate(next, c.Providers.cfg); err != nil {
		return profile.View{}, err
	}
	if reuseClaude != "" {
		if err := profile.ValidateReuseClaudeProfile(reuseClaude, cfg, c.Providers.cfg); err != nil {
			return profile.View{}, err
		}
	}
	if (e.MakeDefault || cfg.Defaults[agentID] == "") && next.Enabled && !next.Archived {
		cfg.Defaults[agentID] = next.ID
	}
	if err := c.syncProfileHomeOnChange(prevProfile, hadExisting, next); err != nil {
		return profile.View{}, err
	}
	if err := c.commitProfiles(cfg); err != nil {
		return profile.View{}, err
	}
	if next.Legacy && next.ID == profile.LegacyID(next.Agent) && slices.Contains(provider.Agents, next.Agent) {
		wantUse := ""
		if next.AuthMode == profile.AuthProvider {
			wantUse = next.ProviderID
		}
		if strings.TrimSpace(c.Providers.cfg.Use[next.Agent]) != wantUse {
			if err := c.UseProvider(provider.Use{Agent: next.Agent, ID: wantUse}); err != nil {
				return profile.View{}, err
			}
		}
	}
	for _, v := range c.ProfileViews() {
		if v.ID == next.ID {
			return v, nil
		}
	}
	return profile.View{ID: next.ID, Name: next.Name, Agent: next.Agent}, nil
}

// SetDefaultProfile changes the default profile for agentID without mutating
// any existing conversation's bound ProfileID.
func (c *Controller) SetDefaultProfile(agentID, profileID string) error {
	if c.Remote != nil {
		return c.Remote.Call("profileDefault", map[string]string{"agent": agentID, "id": profileID}, nil)
	}
	if c.ProfileError != "" {
		return fmt.Errorf("profiles store has an error: %s", c.ProfileError)
	}
	normAgent := catalog.Normalize(agentID)
	if normAgent == "" {
		return fmt.Errorf("unknown agent %q", agentID)
	}
	pid := strings.TrimSpace(profileID)
	cfg := cloneProfiles(c.Profiles)
	p, ok := cfg.Find(pid)
	if !ok {
		return fmt.Errorf("profile %q not found", pid)
	}
	if p.Agent != normAgent {
		return fmt.Errorf("profile %q belongs to agent %q, not %q", pid, p.Agent, normAgent)
	}
	if p.Archived {
		return fmt.Errorf("profile %q is archived", pid)
	}
	if !p.Enabled {
		return fmt.Errorf("profile %q is disabled", pid)
	}
	if err := profile.Validate(p, c.Providers.cfg); err != nil {
		return err
	}
	cfg.Defaults[normAgent] = pid
	return c.commitProfiles(cfg)
}

// ArchiveProfile archives or unarchives a profile. Archiving preserves history
// and config directory while blocking new execution until unarchived.
func (c *Controller) ArchiveProfile(profileID string, archived bool) error {
	if c.Remote != nil {
		return c.Remote.Call("profileArchive", map[string]any{"id": profileID, "archived": archived}, nil)
	}
	if c.ProfileError != "" {
		return fmt.Errorf("profiles store has an error: %s", c.ProfileError)
	}
	pid := strings.TrimSpace(profileID)
	cfg := cloneProfiles(c.Profiles)
	idx := -1
	for i := range cfg.Profiles {
		if cfg.Profiles[i].ID == pid {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("profile %q not found", pid)
	}
	cfg.Profiles[idx].Archived = archived
	if archived {
		c.reassignDefaultIfUnavailable(&cfg, cfg.Profiles[idx].Agent, pid)
	} else if cfg.Defaults[cfg.Profiles[idx].Agent] == "" && cfg.Profiles[idx].Enabled {
		cfg.Defaults[cfg.Profiles[idx].Agent] = pid
	}
	return c.commitProfiles(cfg)
}

// SetProfileEnabled enables or disables a profile.
func (c *Controller) SetProfileEnabled(profileID string, enabled bool) error {
	if c.Remote != nil {
		return c.Remote.Call("profileEnable", map[string]any{"id": profileID, "enabled": enabled}, nil)
	}
	if c.ProfileError != "" {
		return fmt.Errorf("profiles store has an error: %s", c.ProfileError)
	}
	pid := strings.TrimSpace(profileID)
	cfg := cloneProfiles(c.Profiles)
	idx := -1
	for i := range cfg.Profiles {
		if cfg.Profiles[i].ID == pid {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("profile %q not found", pid)
	}
	cfg.Profiles[idx].Enabled = enabled
	if !enabled {
		c.reassignDefaultIfUnavailable(&cfg, cfg.Profiles[idx].Agent, pid)
	} else if cfg.Defaults[cfg.Profiles[idx].Agent] == "" && !cfg.Profiles[idx].Archived {
		cfg.Defaults[cfg.Profiles[idx].Agent] = pid
	}
	return c.commitProfiles(cfg)
}

// DeleteProfile permanently removes an unused, non-legacy profile. Referenced
// profiles must be archived instead to preserve history and auditability.
func (c *Controller) DeleteProfile(profileID string) error {
	if c.Remote != nil {
		return c.Remote.Call("profileDelete", profileID, nil)
	}
	if c.ProfileError != "" {
		return fmt.Errorf("profiles store has an error: %s", c.ProfileError)
	}
	pid := strings.TrimSpace(profileID)
	cfg := cloneProfiles(c.Profiles)
	idx := -1
	for i := range cfg.Profiles {
		if cfg.Profiles[i].ID == pid {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("profile %q not found", pid)
	}
	if cfg.Profiles[idx].Legacy {
		return fmt.Errorf("cannot delete legacy profile %q; disable or archive it instead", pid)
	}
	usage := c.ProfileUsage(pid)
	if usage.InUse() {
		return fmt.Errorf("profile %q is still referenced (%d threads, %d bots, %d automations, %d dependent profiles); archive it instead",
			pid, usage.Threads, usage.Bots, usage.Automations, len(usage.ProfileIDs))
	}
	agentID := cfg.Profiles[idx].Agent
	cfg.Profiles = slices.Delete(cfg.Profiles, idx, idx+1)
	c.reassignDefaultIfUnavailable(&cfg, agentID, pid)
	return c.commitProfiles(cfg)
}

func (c *Controller) reassignDefaultIfUnavailable(cfg *profile.Config, agentID, removedID string) {
	if cfg.Defaults[agentID] != removedID {
		return
	}
	delete(cfg.Defaults, agentID)
	for _, p := range cfg.Profiles {
		if p.Agent == agentID && p.Enabled && !p.Archived && profile.Validate(p, c.Providers.cfg) == nil {
			cfg.Defaults[agentID] = p.ID
			return
		}
	}
}

// CurrentProfileID returns the active conversation's bound ProfileID, or the
// composer's selected ProfileID for a new conversation (falling back to the
// current agent's default profile).
func (c *Controller) CurrentProfileID() string {
	if t := c.Current(); t.ID != 0 {
		if _, pid := c.threadSwitchTarget(t.ID); pid != "" {
			return pid
		}
		return model.ThreadProfileID(t)
	}
	agentID := c.CurrentAgent()
	if c.SelectedProfile != nil {
		if pid := strings.TrimSpace(c.SelectedProfile()); pid != "" {
			for _, v := range c.ProfileViews() {
				if v.ID == pid && v.Agent == agentID && v.Enabled && !v.Archived {
					return pid
				}
			}
			if len(c.ProfileViews()) == 0 {
				return pid
			}
		}
	}
	if agentID == "" {
		return ""
	}
	return c.DefaultProfileID(agentID)
}

// SelectProfile selects a profile for new conversations in this window and
// updates the composer's agent selection accordingly. Existing conversations
// never change their bound profile.
func (c *Controller) SelectProfile(profileID string) {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		if c.SetSelectedProfile != nil {
			c.SetSelectedProfile("")
		}
		c.agentAvailabilityChanged()
		return
	}
	for _, v := range c.ProfileViews() {
		if v.ID == pid {
			if c.SetAgent != nil {
				c.SetAgent(v.Agent)
			}
			if c.SetSelectedProfile != nil {
				c.SetSelectedProfile(pid)
			}
			if v.Agent == catalog.Codex {
				c.ConnectProfile(pid)
			}
			c.agentAvailabilityChanged()
			return
		}
	}
}

// MemoryProfileID returns the explicit Claude profile ID configured for memory
// extraction, or "" to use the default Claude profile.
func (c *Controller) MemoryProfileID() string {
	return strings.TrimSpace(c.memoryProfileID)
}

// SetMemoryProfileID persists the Claude profile ID used for memory extraction.
func (c *Controller) SetMemoryProfileID(profileID string) {
	pid := strings.TrimSpace(profileID)
	if c.Remote != nil {
		c.memoryProfileID = pid
		c.forward("memoryProfile", pid)
		return
	}
	c.memoryProfileID = pid
	prefs.Save("memoryProfileID", pid)
	if c.Memories().Engine != nil {
		c.Memories().Engine.Configure(c.claudeCLIForProfile(pid))
	}
	c.stateChanged()
	uiruntime.Invalidate()
}

// SetProfileProvider turns providerID on or off for a specific profile.
// Legacy profiles stay synchronized with provider.Config.Use; non-legacy
// profiles already referenced by conversations or tasks remain locked to their
// current auth mode and provider.
func (c *Controller) SetProfileProvider(profileID, providerID string, on bool) error {
	if c.Remote != nil {
		return c.Remote.Call("profileProvider", struct {
			ProfileID  string `json:"profileId"`
			ProviderID string `json:"providerId"`
			On         bool   `json:"on"`
		}{ProfileID: profileID, ProviderID: providerID, On: on}, nil)
	}
	if c.ProfileError != "" {
		return fmt.Errorf("profiles store has an error: %s", c.ProfileError)
	}
	pid := strings.TrimSpace(profileID)
	provID := strings.TrimSpace(providerID)
	cfg := cloneProfiles(c.Profiles)
	idx := -1
	for i := range cfg.Profiles {
		if cfg.Profiles[i].ID == pid {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("profile %q not found", pid)
	}
	p := cfg.Profiles[idx]
	if p.Archived {
		return fmt.Errorf("profile %q is archived", pid)
	}
	if !slices.Contains(provider.Agents, p.Agent) {
		return fmt.Errorf("agent %q does not support model providers", p.Agent)
	}
	if p.Legacy && p.ID == profile.LegacyID(p.Agent) {
		return c.EnableProvider(p.Agent, provID, on)
	}
	wantMode := profile.AuthNative
	wantProviderID := ""
	if on {
		prov, ok := c.Providers.cfg.Find(provID)
		if !ok {
			return fmt.Errorf("provider %q not found", provID)
		}
		if !provider.Supports(p.Agent, prov.Endpoints) {
			return fmt.Errorf("provider %q does not support %s", prov.Name, p.Agent)
		}
		wantMode = profile.AuthProvider
		wantProviderID = provID
	} else if p.AuthMode != profile.AuthProvider || p.ProviderID != provID {
		return nil
	}
	if p.AuthMode == wantMode && p.ProviderID == wantProviderID {
		return nil
	}
	usage := c.ProfileUsage(p.ID)
	if usage.InUse() {
		return fmt.Errorf("cannot change auth mode or provider of profile %q while referenced by existing conversations or tasks; create a new profile instead", p.ID)
	}
	cfg.Profiles[idx].AuthMode = wantMode
	cfg.Profiles[idx].ProviderID = wantProviderID
	if wantMode == profile.AuthProvider {
		cfg.Profiles[idx].ReuseClaudeProfileID = ""
	}
	if err := profile.Validate(cfg.Profiles[idx], c.Providers.cfg); err != nil {
		return err
	}
	if err := c.syncProfileHomeOnChange(p, true, cfg.Profiles[idx]); err != nil {
		return err
	}
	return c.commitProfiles(cfg)
}

func (c *Controller) syncProfileHomeOnChange(prev profile.Profile, hadPrev bool, next profile.Profile) error {
	if c.Remote != nil || !slices.Contains(provider.Agents, next.Agent) {
		return nil
	}
	wasProvider := hadPrev && prev.AuthMode == profile.AuthProvider
	if next.AuthMode == profile.AuthProvider && !next.Archived {
		if err := c.syncProfileHomeSettings(next, false); err != nil {
			return err
		}
		if wasProvider {
			oldDir, _ := profile.EffectiveHomeDir(prev)
			newDir, _ := profile.EffectiveHomeDir(next)
			if oldDir != "" && oldDir != newDir {
				_ = provider.SyncHomeSettings(prev.Agent, oldDir, nil)
			}
		}
		return nil
	}
	if wasProvider {
		if oldDir, err := profile.EffectiveHomeDir(prev); err == nil && oldDir != "" {
			if err := provider.SyncHomeSettings(prev.Agent, oldDir, nil); err != nil {
				return err
			}
		}
		if newDir, err := profile.EffectiveHomeDir(next); err == nil && newDir != "" {
			oldDir, _ := profile.EffectiveHomeDir(prev)
			if newDir != oldDir {
				return provider.SyncHomeSettings(next.Agent, newDir, nil)
			}
		}
	}
	return nil
}

func (c *Controller) syncProfileHomeSettings(p profile.Profile, clearIfNative bool) error {
	if c.Remote != nil || p.Archived || !slices.Contains(provider.Agents, p.Agent) {
		return nil
	}
	homeDir, err := profile.EffectiveHomeDir(p)
	if err != nil {
		return err
	}
	if homeDir == "" {
		return nil
	}
	if p.AuthMode == profile.AuthProvider {
		target, ok := c.Providers.cfg.TargetFor(p.Agent, p.ProviderID)
		if !ok {
			return fmt.Errorf("provider %q is not available for %s", p.ProviderID, p.Agent)
		}
		return provider.SyncHomeSettings(p.Agent, homeDir, &target)
	}
	if clearIfNative {
		return provider.SyncHomeSettings(p.Agent, homeDir, nil)
	}
	return nil
}

func (c *Controller) commitProfiles(cfg profile.Config) error {
	if err := profile.Save(cfg); err != nil {
		return err
	}
	c.Profiles = cfg
	c.ProfileError = ""
	c.ProfileViewsCache = c.Profiles.Views(c.Providers.cfg)
	c.invalidateProfileRuntimes()
	c.restartCodexForProviders()
	if c.Remote == nil && c.Ctx != nil && c.Ctx.Err() == nil && (c.Client != nil || c.Connecting || len(c.codexRuntimes().All()) > 0) {
		defCodex := c.DefaultProfileID(catalog.Codex)
		if _, err := c.BackendForProfile(defCodex); err == nil && !c.codexReadyForProfile(defCodex) {
			c.ConnectProfile(defCodex)
		}
	}
	if c.Memories().Engine != nil {
		c.Memories().Engine.Configure(c.claudeCLIForProfile(c.MemoryProfileID()))
	}
	c.refreshAgentAccounts()
	c.stateChanged()
	uiruntime.Invalidate()
	return nil
}
