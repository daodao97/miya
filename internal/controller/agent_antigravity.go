package controller

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"miya/internal/agent"
	"miya/internal/agent/antigravity"
	"miya/internal/agent/catalog"
	"miya/internal/chat/history"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/prefs"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
)

type antigravityState struct {
	model, effort, binary, problem string
	runs                           map[int]*antigravity.Run
	catalog                        map[string]agent.SessionMetadata
	probes                         map[string]time.Time
}

type antigravityAgentHost struct{ agentWorkspace }

const antigravityCatalogTTL = 10 * time.Minute

var _ antigravity.Host = antigravityAgentHost{}

func (c *Controller) antigravityAdapter() *antigravity.Adapter {
	return antigravity.New(antigravityAgentHost{agentWorkspace{c}})
}

func (c *Controller) loadAntigravitySettings() {
	c.Antigravity.model = prefs.Load("antigravityModel")
	c.Antigravity.effort = prefs.Load("antigravityEffort")
}

func (h antigravityAgentHost) State() antigravity.State {
	s := h.Antigravity
	binary, problem := s.binary, s.problem
	if h.Remote == nil {
		binary, problem = h.agentBinary(catalog.Antigravity)
	}
	return antigravity.State{Binary: binary, Problem: problem, Model: s.model, Effort: s.effort, Enabled: h.AgentEnabled(catalog.Antigravity)}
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
	for id := range h.Antigravity.runs {
		t := h.ThreadWithID(id)
		if t.ServerID == session {
			return id
		}
	}
	return 0
}

func (h antigravityAgentHost) SetModel(v string) {
	h.setAgentChoice("antigravityModel", &h.Antigravity.model, v)
}

func (h antigravityAgentHost) SetEffort(v string) {
	h.setAgentChoice("antigravityEffort", &h.Antigravity.effort, v)
}

func (h antigravityAgentHost) ReserveExecutionEpoch(id, epoch string) string {
	return claudeAgentHost(h).ReserveExecutionEpoch(id, epoch)
}
func (h antigravityAgentHost) ManagedStarted(id int) { h.managedClaudeStarted(id) }
func (h antigravityAgentHost) ManagedResult(id int, state dg.State, turn string) {
	h.managedClaudeResult(id, state, turn)
}
func (h antigravityAgentHost) NoteRuntime(t model.Thread)          { h.noteRuntime(t) }
func (h antigravityAgentHost) RemoveThread(id int, session string) { h.removeThreadLocal(id, session) }

func (h antigravityAgentHost) Metadata(project string, load bool) agent.SessionMetadata {
	s := &h.Antigravity
	meta := s.catalog[project]
	if !load || project == "" || h.Ctx == nil || !h.AgentEnabled(catalog.Antigravity) || time.Now().Before(s.probes[project]) {
		return meta
	}
	if s.probes == nil {
		s.probes = map[string]time.Time{}
	}
	if h.Remote != nil {
		modelAge := time.Since(meta.ModelsUpdatedAt)
		if !meta.Known || modelAge < 0 || modelAge >= antigravityCatalogTTL {
			s.probes[project] = time.Now().Add(20 * time.Second)
			h.forward("antigravityDiscover", project)
		}
		return meta
	}
	binary, _ := h.agentBinary(catalog.Antigravity)
	if binary == "" {
		return meta
	}
	deadline := time.Now().Add(35 * time.Second)
	s.probes[project] = deadline
	go func() {
		ctx, cancel := context.WithTimeout(h.Context(), 30*time.Second)
		defer cancel()
		sessions, m, err := antigravity.Discover(ctx, binary, project)
		h.Dispatch(func() {
			if s.probes[project] != deadline {
				return
			}
			current, _ := h.agentBinary(catalog.Antigravity)
			if binary != current || !h.AgentEnabled(catalog.Antigravity) {
				delete(s.probes, project)
				return
			}
			keep := antigravityCatalogTTL
			if err != nil || !m.Known || len(m.Models) == 0 {
				keep = time.Minute
			}
			s.probes[project] = time.Now().Add(keep)
			h.MergeMetadata(project, m)
			known := map[string]bool{}
			for _, t := range h.projectThreads(project) {
				if model.ThreadAgent(t) == catalog.Antigravity {
					known[t.ServerID] = true
				}
			}
			added := false
			for i := len(sessions) - 1; i >= 0; i-- {
				session := sessions[i]
				if known[session.ID] || !antigravity.Visible(session.ID) {
					continue
				}
				known[session.ID] = true
				added = true
				var updatedAt int64
				if !session.UpdatedAt.IsZero() {
					updatedAt = session.UpdatedAt.UnixMilli()
				}
				h.AddThread(project, model.Thread{ID: h.NextID(), ServerID: session.ID, Agent: catalog.Antigravity,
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
	}()
	return meta
}

func (h antigravityAgentHost) MergeMetadata(project string, meta agent.SessionMetadata) {
	s := &h.Antigravity
	if s.catalog == nil {
		s.catalog = map[string]agent.SessionMetadata{}
	}
	current := s.catalog[project]
	if len(meta.Models) > 0 {
		current.Models = meta.Models
		current.ModelsUpdatedAt = time.Now()
	}
	commandsChanged := meta.Known && (!current.Known || !slices.Equal(current.Commands, meta.Commands))
	if meta.Known {
		current.Commands, current.Known = meta.Commands, true
	}
	s.catalog[project] = current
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
