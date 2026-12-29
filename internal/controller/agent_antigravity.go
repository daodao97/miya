package controller

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"miya/internal/agent"
	"miya/internal/agent/antigravity"
	"miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/chat/history"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/prefs"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
)

type antigravityProfileCache struct {
	model, effort       string
	modelSet, effortSet bool
	catalog             map[string]agent.SessionMetadata
	probes              map[string]time.Time
}

type antigravityState struct {
	model, effort, binary, problem string
	runs                           map[int]*antigravity.Run
	catalog                        map[string]agent.SessionMetadata
	probes                         map[string]time.Time
	profiles                       map[string]*antigravityProfileCache
}

type antigravityAgentHost struct {
	agentWorkspace
	profileID string
}

const antigravityCatalogTTL = 10 * time.Minute

var _ antigravity.Host = antigravityAgentHost{}

func (c *Controller) normalizeAntigravityProfileID(profileID string) string {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		return c.DefaultProfileID(catalog.Antigravity)
	}
	return pid
}

func (c *Controller) isPrimaryAntigravityProfile(profileID string) bool {
	pid := c.normalizeAntigravityProfileID(profileID)
	return pid == c.DefaultProfileID(catalog.Antigravity) || pid == profile.LegacyID(catalog.Antigravity)
}

func (c *Controller) antigravityProfileCache(profileID string) *antigravityProfileCache {
	pid := c.normalizeAntigravityProfileID(profileID)
	if c.Antigravity.profiles == nil {
		c.Antigravity.profiles = map[string]*antigravityProfileCache{}
	}
	cache, ok := c.Antigravity.profiles[pid]
	if !ok {
		m := prefs.Load("antigravityModel:" + pid)
		e := prefs.Load("antigravityEffort:" + pid)
		cache = &antigravityProfileCache{
			model:     m,
			effort:    e,
			modelSet:  m != "",
			effortSet: e != "",
		}
		c.Antigravity.profiles[pid] = cache
	}
	return cache
}

func (c *Controller) antigravityAdapterFor(profileID string) *antigravity.Adapter {
	return antigravity.New(antigravityAgentHost{agentWorkspace: agentWorkspace{c}, profileID: c.normalizeAntigravityProfileID(profileID)})
}

func (c *Controller) antigravityAdapter() *antigravity.Adapter {
	return c.antigravityAdapterFor("")
}

func (c *Controller) loadAntigravitySettings() {
	c.Antigravity.model = prefs.Load("antigravityModel")
	c.Antigravity.effort = prefs.Load("antigravityEffort")
}

func (c *Controller) antigravityStateForProfile(profileID string) antigravity.State {
	pid := c.normalizeAntigravityProfileID(profileID)
	primary := c.isPrimaryAntigravityProfile(pid)
	s := c.Antigravity
	if c.Remote != nil {
		modelVal, effortVal := s.model, s.effort
		if !primary {
			modelVal, effortVal = "", ""
			for _, v := range c.ProfileViews() {
				if v.ID == pid {
					modelVal, effortVal = v.Model, v.Effort
					break
				}
			}
			if modelVal == "" {
				modelVal = s.model
			}
			cache := c.antigravityProfileCache(pid)
			if cache.modelSet {
				modelVal = cache.model
			}
			if cache.effortSet {
				effortVal = cache.effort
			}
		}
		return antigravity.State{
			ProfileID: pid,
			Binary:    s.binary,
			Problem:   s.problem,
			Model:     modelVal,
			Effort:    effortVal,
			Enabled:   c.AgentEnabled(catalog.Antigravity),
		}
	}

	if len(c.Profiles.Profiles) == 0 {
		if pid != profile.LegacyID(catalog.Antigravity) {
			return antigravity.State{ProfileID: pid, Problem: fmt.Sprintf("profile %q not found", pid)}
		}
		binary, problem := c.agentBinary(catalog.Antigravity)
		return antigravity.State{
			ProfileID: pid,
			Binary:    binary,
			Problem:   problem,
			Model:     s.model,
			Effort:    s.effort,
			Enabled:   c.AgentEnabled(catalog.Antigravity),
		}
	}

	p, ok := c.Profiles.Find(pid)
	if !ok {
		return antigravity.State{ProfileID: pid, Problem: fmt.Sprintf("profile %q not found", pid)}
	}
	if p.Agent != catalog.Antigravity {
		return antigravity.State{ProfileID: pid, Problem: fmt.Sprintf("profile %q belongs to agent %q, not %q", pid, p.Agent, catalog.Antigravity)}
	}
	if p.Archived {
		return antigravity.State{ProfileID: pid, Problem: fmt.Sprintf("profile %q is archived", pid)}
	}
	if !p.Enabled {
		return antigravity.State{ProfileID: pid, Problem: fmt.Sprintf("profile %q is disabled", pid)}
	}
	configDir, err := profile.ResolveHomeDir(p)
	if err != nil {
		return antigravity.State{ProfileID: pid, Problem: err.Error()}
	}
	if !p.Legacy && configDir == "" {
		return antigravity.State{ProfileID: pid, Problem: fmt.Sprintf("antigravity profile %q requires an isolated config directory", pid)}
	}

	var provEnv []string
	var provModel string
	switch p.AuthMode {
	case profile.AuthNative, "":
	case profile.AuthProvider:
		target, ok := c.Providers.cfg.TargetFor(catalog.Antigravity, p.ProviderID)
		if !ok {
			return antigravity.State{ProfileID: pid, ConfigDir: configDir, Problem: fmt.Sprintf("antigravity profile %q provider %q is not available", pid, p.ProviderID)}
		}
		provEnv = provider.AntigravityEnv(target)
		provModel = target.Model()
	default:
		return antigravity.State{ProfileID: pid, ConfigDir: configDir, Problem: fmt.Sprintf("unsupported authMode %q", p.AuthMode)}
	}

	var binary, problem string
	var cmdEnv []string
	if strings.TrimSpace(p.Command) != "" {
		cmd, perr := claude.ParseCommandFor(strings.TrimSpace(p.Command), "agy")
		if perr != nil {
			return antigravity.State{ProfileID: pid, ConfigDir: configDir, Problem: perr.Error()}
		}
		binary, cmdEnv = cmd.Path, cmd.Env
	} else {
		binary, problem = c.agentBinary(catalog.Antigravity)
	}

	env := profile.AntigravityIsolatedEnv(profile.MergeEnv(cmdEnv, profile.MapToEnv(p.Env), provEnv), configDir, p.Legacy)

	modelVal, effortVal := p.Model, p.Effort
	if modelVal == "" && provModel != "" {
		modelVal = provModel
	}
	if primary {
		if s.model != "" {
			modelVal = s.model
		}
		if s.effort != "" {
			effortVal = s.effort
		}
	} else {
		cache := c.antigravityProfileCache(pid)
		if cache.modelSet {
			modelVal = cache.model
		}
		if cache.effortSet {
			effortVal = cache.effort
		}
	}

	return antigravity.State{
		ProfileID: pid,
		ConfigDir: configDir,
		Binary:    binary,
		Problem:   problem,
		Model:     modelVal,
		Effort:    effortVal,
		Env:       env,
		Enabled:   c.AgentEnabled(catalog.Antigravity) && p.Enabled,
	}
}

func (h antigravityAgentHost) State() antigravity.State {
	return h.Controller.antigravityStateForProfile(h.profileID)
}

func (h antigravityAgentHost) Run(id int) *antigravity.Run { return h.Antigravity.runs[id] }

func (h antigravityAgentHost) SetRun(id int, run *antigravity.Run) {
	if run == nil {
		delete(h.Antigravity.runs, id)
		return
	}
	if h.Antigravity.runs == nil {
		h.Antigravity.runs = map[int]*antigravity.Run{}
	}
	h.Antigravity.runs[id] = run
}

func (h antigravityAgentHost) ThreadIDForSession(session string) int {
	pid := h.Controller.normalizeAntigravityProfileID(h.profileID)
	for id := range h.Antigravity.runs {
		t := h.ThreadWithID(id)
		if t.ServerID == session && model.ThreadProfileID(t) == pid {
			return id
		}
	}
	return 0
}

func (h antigravityAgentHost) SetModel(v string) {
	pid := h.Controller.normalizeAntigravityProfileID(h.profileID)
	if h.Controller.isPrimaryAntigravityProfile(pid) {
		h.setAgentChoice("antigravityModel", &h.Antigravity.model, v)
		return
	}
	cache := h.Controller.antigravityProfileCache(pid)
	cache.model = v
	cache.modelSet = true
	prefs.Save("antigravityModel:"+pid, v)
	uiruntime.Invalidate()
}

func (h antigravityAgentHost) SetEffort(v string) {
	pid := h.Controller.normalizeAntigravityProfileID(h.profileID)
	if h.Controller.isPrimaryAntigravityProfile(pid) {
		h.setAgentChoice("antigravityEffort", &h.Antigravity.effort, v)
		return
	}
	cache := h.Controller.antigravityProfileCache(pid)
	cache.effort = v
	cache.effortSet = true
	prefs.Save("antigravityEffort:"+pid, v)
	uiruntime.Invalidate()
}

func (h antigravityAgentHost) ReserveExecutionEpoch(id, epoch string) string {
	return claudeAgentHost{agentWorkspace: h.agentWorkspace}.ReserveExecutionEpoch(id, epoch)
}
func (h antigravityAgentHost) ManagedStarted(id int) { h.managedClaudeStarted(id) }
func (h antigravityAgentHost) ManagedResult(id int, state dg.State, turn string) {
	h.managedClaudeResult(id, state, turn)
}
func (h antigravityAgentHost) NoteRuntime(t model.Thread)          { h.noteRuntime(t) }
func (h antigravityAgentHost) RemoveThread(id int, session string) { h.removeThreadLocal(id, session) }

func (h antigravityAgentHost) catalogAndProbes() (*map[string]agent.SessionMetadata, *map[string]time.Time) {
	pid := h.Controller.normalizeAntigravityProfileID(h.profileID)
	if h.Controller.isPrimaryAntigravityProfile(pid) {
		return &h.Antigravity.catalog, &h.Antigravity.probes
	}
	cache := h.Controller.antigravityProfileCache(pid)
	return &cache.catalog, &cache.probes
}

func (c *Controller) antigravityProfileProviderModels(pid string) []agent.ModelOption {
	var provID string
	for _, v := range c.ProfileViews() {
		if v.ID == pid {
			if v.AuthMode == profile.AuthProvider {
				provID = strings.TrimSpace(v.ProviderID)
			}
			break
		}
	}
	if provID == "" {
		if p, ok := c.Profiles.Find(pid); ok && p.AuthMode == profile.AuthProvider {
			provID = strings.TrimSpace(p.ProviderID)
		}
	}
	if provID == "" {
		return nil
	}
	var models []string
	for _, pv := range c.ProviderViews() {
		if pv.ID == provID {
			models = pv.Models
			break
		}
	}
	if len(models) == 0 {
		if pv, ok := c.Providers.cfg.Find(provID); ok {
			models = pv.Models
		}
	}
	if len(models) == 0 {
		return nil
	}
	efforts := []string{"", "low", "medium", "high"}
	out := make([]agent.ModelOption, 0, len(models)+1)
	out = append(out, agent.ModelOption{Value: "", Label: tr("Default model"), Efforts: efforts})
	for _, m := range models {
		m = strings.TrimSpace(m)
		if m != "" {
			out = append(out, agent.ModelOption{Value: m, Label: m, Efforts: efforts})
		}
	}
	return out
}

func latestAntigravityModels(catalog map[string]agent.SessionMetadata) ([]agent.ModelOption, time.Time) {
	var best []agent.ModelOption
	var bestAt time.Time
	var bestProject string
	for project, entry := range catalog {
		if len(entry.Models) == 0 {
			continue
		}
		if len(best) == 0 || entry.ModelsUpdatedAt.After(bestAt) || (entry.ModelsUpdatedAt.Equal(bestAt) && project < bestProject) {
			best = entry.Models
			bestAt = entry.ModelsUpdatedAt
			bestProject = project
		}
	}
	return best, bestAt
}

func (h antigravityAgentHost) Metadata(project string, load bool) agent.SessionMetadata {
	pid := h.Controller.normalizeAntigravityProfileID(h.profileID)
	catalogMap, probesMap := h.catalogAndProbes()
	meta := (*catalogMap)[project]
	if provModels := h.Controller.antigravityProfileProviderModels(pid); len(provModels) > 0 {
		meta.Models = provModels
	} else if bestModels, bestAt := latestAntigravityModels(*catalogMap); len(bestModels) > 0 && (len(meta.Models) == 0 || bestAt.After(meta.ModelsUpdatedAt)) {
		meta.Models = bestModels
	} else if len(meta.Models) == 0 && !h.Controller.isPrimaryAntigravityProfile(pid) {
		if primaryModels, _ := latestAntigravityModels(h.Antigravity.catalog); len(primaryModels) > 0 {
			meta.Models = primaryModels
		}
	}
	st := h.State()
	if !load || project == "" || h.Ctx == nil || !st.Enabled || time.Now().Before((*probesMap)[project]) {
		return meta
	}
	if *probesMap == nil {
		*probesMap = map[string]time.Time{}
	}
	if h.Remote != nil {
		modelAge := time.Since(meta.ModelsUpdatedAt)
		if !meta.Known || modelAge < 0 || modelAge >= antigravityCatalogTTL {
			(*probesMap)[project] = time.Now().Add(20 * time.Second)
			h.forward("antigravityDiscover", project)
		}
		return meta
	}
	binary := st.Binary
	if binary == "" {
		return meta
	}
	env := append([]string(nil), st.Env...)
	deadline := time.Now().Add(35 * time.Second)
	(*probesMap)[project] = deadline
	h.Controller.goBg(func() {
		ctx, cancel := context.WithTimeout(h.Context(), 30*time.Second)
		defer cancel()
		sessions, m, err := antigravity.DiscoverWithEnv(ctx, binary, project, pid, env)
		h.Dispatch(func() {
			_, curProbes := h.catalogAndProbes()
			if (*curProbes)[project] != deadline {
				return
			}
			current := h.State()
			if binary != current.Binary || !current.Enabled {
				delete(*curProbes, project)
				return
			}
			keep := antigravityCatalogTTL
			if err != nil || !m.Known || len(m.Models) == 0 {
				keep = time.Minute
			}
			(*curProbes)[project] = time.Now().Add(keep)
			h.MergeMetadata(project, m)
			known := map[string]bool{}
			unboundLegacy := map[string]int{}
			for _, t := range h.projectThreads(project) {
				if model.ThreadAgent(t) != catalog.Antigravity {
					continue
				}
				if model.ThreadProfileID(t) == pid {
					known[t.ServerID] = true
				} else if pid != profile.LegacyID(catalog.Antigravity) && strings.TrimSpace(t.ProfileID) == "" && t.ServerID != "" {
					unboundLegacy[t.ServerID] = t.ID
				}
			}
			added := false
			for i := len(sessions) - 1; i >= 0; i-- {
				session := sessions[i]
				if known[session.ID] || !antigravity.VisibleFor(pid, session.ID) {
					continue
				}
				if tid, ok := unboundLegacy[session.ID]; ok {
					known[session.ID] = true
					added = true
					h.Update(tid, func(t *model.Thread) {
						t.ProfileID = pid
					})
					continue
				}
				known[session.ID] = true
				added = true
				var updatedAt int64
				if !session.UpdatedAt.IsZero() {
					updatedAt = session.UpdatedAt.UnixMilli()
				}
				h.AddThread(project, model.Thread{ID: h.NextID(), ServerID: session.ID, Agent: catalog.Antigravity, ProfileID: pid,
					Title: textFirst(session.Title, catalog.For(catalog.Antigravity).Name), Project: filepath.Base(project),
					Resumed: true, LastActivityAt: updatedAt})
			}
			if added {
				if h.ProjectCache == nil {
					h.ProjectCache = map[string][]model.Thread{}
				}
				if project == h.Cwd() {
					h.ProjectCache[project] = append([]model.Thread(nil), h.Threads()...)
				}
				history.Persist(h.ProjectCache)
				h.RefreshProjectOrder()
			}
		})
	})
	return meta
}

func (h antigravityAgentHost) MergeMetadata(project string, meta agent.SessionMetadata) {
	catalogMap, _ := h.catalogAndProbes()
	if *catalogMap == nil {
		*catalogMap = map[string]agent.SessionMetadata{}
	}
	current := (*catalogMap)[project]
	if len(meta.Models) > 0 {
		current.Models = meta.Models
		current.ModelsUpdatedAt = time.Now()
	}
	commandsChanged := meta.Known && (!current.Known || !slices.Equal(current.Commands, meta.Commands))
	if meta.Known {
		current.Commands, current.Known = meta.Commands, true
	}
	(*catalogMap)[project] = current
	if commandsChanged && h.CommandsChanged != nil {
		h.CommandsChanged()
	}
	uiruntime.Invalidate()
}

func (c *Controller) antigravityServiceState() *svcproto.AgentSessionState {
	s := c.Antigravity
	binary, problem := c.agentBinary(catalog.Antigravity)
	return &svcproto.AgentSessionState{Binary: binary, Problem: problem, Model: s.model, Effort: s.effort, Catalog: maps.Clone(s.catalog)}
}

func (c *Controller) applyAntigravityServiceState(s *svcproto.AgentSessionState) {
	if s == nil {
		s = &svcproto.AgentSessionState{}
	}
	old := c.Antigravity.catalog[c.Cwd]
	c.Antigravity.binary, c.Antigravity.problem = s.Binary, s.Problem
	c.Antigravity.model, c.Antigravity.effort, c.Antigravity.catalog = s.Model, s.Effort, s.Catalog
	if c.CommandsChanged != nil && (old.Known != s.Catalog[c.Cwd].Known || !slices.Equal(old.Commands, s.Catalog[c.Cwd].Commands)) {
		c.CommandsChanged()
	}
}
