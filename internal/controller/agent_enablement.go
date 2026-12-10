package controller

import (
	"sort"
	"strings"
	"time"

	"miya/internal/agent"
	agentmeta "miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	codex "miya/internal/agent/codex/native"
	"miya/internal/prefs"
	"miya/internal/processenv"
	"miya/internal/uiruntime"
)

// agentSwitches are the agents the user turned on or off. An agent without
// a choice follows its catalog default.
type agentSwitches map[string]bool

const agentSwitchesKey = "agentEnabled"

// loadAgentSwitches reads "id=1,id=0" from the settings file.
func loadAgentSwitches() agentSwitches { return parseAgentSwitches(prefs.Load(agentSwitchesKey)) }

func parseAgentSwitches(v string) agentSwitches {
	out := agentSwitches{}
	for _, part := range strings.Split(v, ",") {
		id, on, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && id != "" {
			out[id] = on == "1"
		}
	}
	return out
}

func (s agentSwitches) String() string {
	var parts []string
	for id, on := range s {
		v := "0"
		if on {
			v = "1"
		}
		parts = append(parts, id+"="+v)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// agentInstall is whether an agent's CLI was found, and where.
type agentInstall struct {
	Path, Problem string
	at            time.Time
}

// AgentInstall finds an agent's CLI: by its launch command when Miya has
// one for it, otherwise by its executable on PATH or in the usual install
// directories.
func (c *Controller) AgentInstall(id string) (path, problem string) {
	if info, ok := c.agentUpdates[id]; ok {
		if info.Install {
			return "", ""
		}
		if info.Missing {
			return "", tr("CLI not found")
		}
	}
	return c.agentBinary(id)
}

func (c *Controller) agentBinary(id string) (path, problem string) {
	if id == agentmeta.GeminiWeb && c.Remote != nil {
		return c.geminiWeb.binary, c.geminiWeb.problem
	}
	if c.Remote != nil {
		if info, ok := c.agentUpdates[id]; ok {
			return info.Path, ""
		}
		if id == agentmeta.Codex {
			if c.Ready != nil && c.Ready() {
				return "codex", ""
			}
			return "", ""
		}
	}
	switch id {
	case agentmeta.Codex:
		path, err := codex.Binary()
		if err != nil {
			return "", err.Error()
		}
		return path, ""
	case agentmeta.Claude:
		return c.ClaudeBinary, c.ClaudeError
	case agentmeta.Pi:
		return c.Pi.Binary, c.Pi.Error
	}
	if got, ok := c.installs[id]; ok && time.Since(got.at) < 30*time.Second {
		return got.Path, got.Problem
	}
	d, ok := agentmeta.Lookup(id)
	if !ok || d.Command == "" {
		return "", ""
	}
	var err error
	if id == agentmeta.GeminiWeb {
		path, err = processenv.LookPath(d.Command)
	} else {
		var cmd claude.Command
		cmd, err = claude.ParseCommandFor("", d.Command)
		path = cmd.Path
	}
	got := agentInstall{Path: path, at: time.Now()}
	if err != nil {
		got.Problem = err.Error()
	}
	if c.installs == nil {
		c.installs = map[string]agentInstall{}
	}
	c.installs[id] = got
	return got.Path, got.Problem
}

// forgetInstalls makes the next check look for the CLIs again.
func (c *Controller) forgetInstalls() { c.installs = nil }

// RecheckAgents looks for every agent's CLI again, as after installing one.
func (c *Controller) RecheckAgents() {
	c.forgetInstalls()
	if c.Remote == nil {
		c.applyPiCommand(c.Pi.Command)
		c.applyClaudeCommand(c.ClaudeCommand)
		c.CheckAgentUpdates()
		c.antigravityAdapter().Reconnect()
		c.refreshAgentAccounts()
	} else {
		c.forward("recheckAgents", nil)
		c.agentUpdatesAt = time.Now()
	}
	uiruntime.Invalidate()
}

// AgentEnabled reports whether the agent is switched on in Settings.
func (c *Controller) AgentEnabled(id string) bool {
	if on, ok := c.agents[id]; ok {
		return on
	}
	d, ok := agentmeta.Lookup(id)
	if !ok {
		return false
	}
	if d.OptIn {
		if !d.EnableWhenInstalled {
			return false
		}
		if processenv.AgentWSL() != "" && c.Remote == nil {
			return c.agentUpdates[id].Version != "" && !c.agentUpdates[id].Install
		}
		path, _ := c.AgentInstall(id)
		return path != ""
	}
	return true
}

// EnabledAgents lists the enabled agents in catalog order; when none is, the
// default agent stays usable.
func (c *Controller) EnabledAgents() []string {
	var out []string
	for _, id := range agentmeta.IDs() {
		if c.AgentEnabled(id) {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		out = []string{agentmeta.Default().ID}
	}
	return out
}

// AvailableAgents lists the enabled agents with usable credentials.
func (c *Controller) AvailableAgents() []string {
	out := []string{}
	for _, id := range agentmeta.IDs() {
		if c.agentAvailable(id) {
			out = append(out, id)
		}
	}
	return out
}

func (c *Controller) agentAvailable(id string) bool {
	// Older services do not report account availability.
	return c.AgentEnabled(id) && (c.AgentAccounts == nil || c.AgentAccounts[id])
}

// SetAgentEnabled turns an agent on or off for new conversations. Existing
// conversations keep their agent. The last enabled agent cannot be turned off.
func (c *Controller) SetAgentEnabled(id string, on bool) {
	d, ok := agentmeta.Lookup(id)
	if !ok {
		return
	}
	wasEnabled := c.AgentEnabled(id)
	if !on && wasEnabled && len(c.EnabledAgents()) == 1 {
		return
	}
	if c.agents == nil {
		c.agents = agentSwitches{}
	}
	c.agents[id] = on
	if wasEnabled != on {
		if !on {
			delete(c.AgentAccounts, id)
		}
		c.phoneQuotaAgentChanged(d, on)
	}
	if c.Remote != nil {
		c.forward("agentEnabled", map[string]any{"id": id, "enabled": on})
	} else {
		prefs.Save(agentSwitchesKey, c.agents.String())
		if on && c.Ctx != nil {
			c.BackendFor(id).Discover()
			c.refreshAgentAccounts()
		}
	}
	if !on && c.Agent != nil && c.Agent() == id && c.SetAgent != nil {
		c.SetAgent(c.newConversationAgent())
	}
	c.agentAvailabilityChanged()
}

// AgentSwitches are the user's explicit choices, for the service state.
func (c *Controller) AgentSwitches() map[string]bool {
	out := map[string]bool{}
	for id, on := range c.agents {
		out[id] = on
	}
	return out
}

// Agents is every agent with whether it is installed and enabled.
func (c *Controller) Agents() []agent.Availability {
	var out []agent.Availability
	for _, d := range agentmeta.All() {
		path, problem := c.AgentInstall(d.ID)
		out = append(out, agent.Availability{ID: d.ID, Name: d.Name, Path: path, Problem: problem, Enabled: c.AgentEnabled(d.ID)})
	}
	return out
}
