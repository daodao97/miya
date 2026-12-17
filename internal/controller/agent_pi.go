package controller

import (
	"strings"
	"time"

	"miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	piagent "miya/internal/agent/pi"
	pinative "miya/internal/agent/pi/native"
	"miya/internal/agent/profile"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/prefs"
	"miya/internal/uiruntime"
)

// piState is pi's launch command and its choices, as Claude's are kept.
type piState struct {
	Command, Binary, Error string
	Args, Env              []string
	Model, Effort          string
	Runs                   map[int]*pinative.Client

	provider   pinative.Provider
	providerAt time.Time

	commands piCommandCache
}

type piAgentHost struct {
	agentWorkspace
	profileID string
}

var _ piagent.Host = piAgentHost{}

func (h piAgentHost) Snapshot() piagent.State { return h.Controller.piSnapshotForProfile(h.profileID) }

// piSnapshot is how pi runs here: its command, provider and models.
func (c *Controller) piSnapshot() piagent.State {
	return c.piSnapshotForProfile("")
}
func (h piAgentHost) Run(id int) *pinative.Client { return h.Pi.Runs[id] }
func (h piAgentHost) SetRun(id int, run *pinative.Client) {
	if run == nil {
		delete(h.Pi.Runs, id)
		return
	}
	if h.Pi.Runs == nil {
		h.Pi.Runs = map[int]*pinative.Client{}
	}
	h.Pi.Runs[id] = run
}
func (h piAgentHost) SetCommand(v string) { h.setPiCommandForProfile(h.profileID, v) }
func (h piAgentHost) Commands(project string, load bool) ([]model.ComposerChoice, bool) {
	return h.piHostCommands(h.profileID, project, load)
}
func (h piAgentHost) SetModel(v string)  { h.setPiModelForProfile(h.profileID, v) }
func (h piAgentHost) SetEffort(v string) { h.setPiEffortForProfile(h.profileID, v) }
func (h piAgentHost) ReserveExecutionEpoch(id, epoch string) string {
	return claudeAgentHost{agentWorkspace: h.agentWorkspace, profileID: h.profileID}.ReserveExecutionEpoch(id, epoch)
}
func (h piAgentHost) NoteRuntime(t model.Thread) { h.noteRuntime(t) }

// Pi conversations report delegated work as Claude Code's do: by the
// conversation's turns.
func (h piAgentHost) ManagedStarted(id int) { h.managedClaudeStarted(id) }
func (h piAgentHost) ManagedResult(id int, state dg.State, turn string) {
	h.managedClaudeResult(id, state, turn)
}
func (h piAgentHost) Discover()                           { h.loadPiSessions() }
func (h piAgentHost) RemoveThread(id int, session string) { h.removeThreadLocal(id, session) }

// piProvider is the Claude Code provider pi reuses. The settings files are
// read again after a few seconds, so edits apply without a restart.
func (c *Controller) piProvider() pinative.Provider {
	if p, ok := c.piConfiguredProvider(); ok {
		return p
	}
	if time.Since(c.Pi.providerAt) > 5*time.Second {
		c.Pi.provider = pinative.ProviderFromClaude(c.ClaudeArgs, c.ClaudeEnv)
		c.Pi.providerAt = time.Now()
	}
	return c.Pi.provider
}

// applyPiCommand resolves pi's command for the processes started after it.
func (c *Controller) applyPiCommand(line string) {
	c.agentUpdatesAt = time.Time{}
	c.Pi.Command = strings.TrimSpace(line)
	cmd, err := claude.ParseCommandFor(c.Pi.Command, "pi")
	c.Pi.Binary, c.Pi.Args, c.Pi.Env, c.Pi.Error = cmd.Path, cmd.Args, cmd.Env, ""
	if err != nil {
		c.Pi.Binary, c.Pi.Error = "", err.Error()
	}
	c.forgetInstalls()
	c.invalidateProfileRuntimes()
	uiruntime.Invalidate()
}

func (c *Controller) SetPiCommand(line string) {
	if c.Remote != nil {
		c.forward("piCommand", line)
		return
	}
	c.applyPiCommand(line)
	c.updateProfileField(profile.LegacyID(catalog.Pi), func(p *profile.Profile) {
		p.Command = c.Pi.Command
		p.ConfigDir = envValue(c.Pi.Env, "PI_CODING_AGENT_DIR")
		p.Env = envSliceToMap(c.Pi.Env)
	})
	prefs.Save("piCommand", c.Pi.Command)
	c.refreshAgentAccounts()
	if c.Ctx != nil {
		c.loadPiSessions()
	}
}

func (c *Controller) setAgentChoice(key string, field *string, v string) {
	*field = v
	if c.Remote != nil {
		c.forward(key, v)
	} else {
		prefs.Save(key, v)
	}
	uiruntime.Invalidate()
}

func (c *Controller) loadPiSettings() {
	c.applyPiCommand(prefs.Load("piCommand"))
	c.Pi.Model, c.Pi.Effort = prefs.Load("piModel"), prefs.Load("piEffort")
}

func textFirst(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
