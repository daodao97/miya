package controller

import (
	"context"
	"slices"

	"miya/internal/agent"
	"miya/internal/agent/catalog"
	"miya/internal/chat/composer"
	"miya/internal/chat/history"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	"miya/internal/runtime/tracker"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
)

// Draft and unsent model choices are window-local. Only a submitted turn
// changes the conversation on the project service.
type pairedState struct {
	draft      model.Thread
	options    map[string]svcproto.AgentOption
	choices    map[int]model.AgentConfig
	runs       map[int]*pairedRun
	connect    func(context.Context, string) (*svcclient.Client, error)
	workspaces func() ([]workspaces.Workspace, error)
	catalog    func(context.Context, string) ([]svcproto.AgentOption, error)
}

func (c *Controller) pairedWorkspaces() []workspaces.Workspace {
	if c.RemoteHost() {
		return nil
	}
	var items []workspaces.Workspace
	if c.paired.workspaces != nil {
		var err error
		items, err = c.paired.workspaces()
		if err != nil {
			return nil
		}
	} else {
		store, err := workspaces.Load()
		if err != nil {
			return nil
		}
		items = store.Items
	}
	var out []workspaces.Workspace
	for _, item := range items {
		if item.ID != "" && item.ID != workspaces.Local && item.Link != "" {
			out = append(out, item)
		}
	}
	return out
}

func (c *Controller) pairedWorkspaceByID(id string) (workspaces.Workspace, bool) {
	if id == "" || id == workspaces.Local {
		return workspaces.Workspace{}, false
	}
	for _, w := range c.pairedWorkspaces() {
		if w.ID == id {
			return w, true
		}
	}
	return workspaces.Workspace{}, false
}

func (c *Controller) loadPairedCatalog(ctx context.Context, link string) ([]svcproto.AgentOption, error) {
	if c.paired.catalog != nil {
		return c.paired.catalog(ctx, link)
	}
	return workspaces.AgentCatalog(ctx, link)
}

func pairedProfile(d model.AgentDevice) string {
	return "paired-" + workspaces.CacheName(d.ID+"\x00"+d.ProfileID)
}

func (c *Controller) CurrentAgentDevice() model.AgentDevice {
	if t := c.Current(); t.ID != 0 {
		return t.AgentDevice
	}
	if c.Revision != nil {
		c.Revision()
	}
	return c.paired.draft.AgentDevice
}

func (c *Controller) SelectPairedAgent(d model.AgentDevice, o svcproto.AgentOption) {
	if c.RemoteHost() {
		return
	}
	t := c.Current()
	if d.ID == "" {
		if t.ID != 0 {
			return
		}
		c.clearPairedDraft()
	} else {
		if o.ProfileID == "" || !pairedAgentSupported(o.Agent) {
			return
		}
		d.ProfileID, d.ProfileName = o.ProfileID, o.ProfileName
		pid := pairedProfile(d)
		if t.ID != 0 && (t.AgentDevice.ID != d.ID || t.ProfileID != pid || t.Agent != o.Agent) {
			return
		}
		if c.paired.options == nil {
			c.paired.options = make(map[string]svcproto.AgentOption)
		}
		c.paired.options[pid] = o
		if t.ID == 0 {
			c.ClearThreadSwitch()
			c.clearPairedDraft()
			c.paired.draft = model.Thread{Agent: o.Agent, AgentDevice: d, ProfileID: pid, AgentConfig: model.AgentConfig{Set: true, Model: o.Model, Effort: o.Effort}}
		}
	}
	if c.SetRevision != nil {
		c.SetRevision(c.Revision() + 1)
	}
}

func (c *Controller) clearPairedDraft() {
	c.paired.draft = model.Thread{}
	delete(c.paired.choices, 0)
}

func (c *Controller) bindPairedRequest(req *model.SendRequest) {
	if device := c.CurrentAgentDevice(); device.ID != "" {
		req.AgentDevice, req.ExplicitSettings, req.Project = device, true, c.Cwd
		req.Steer = false
	}
}

func pairedAgentSupported(id string) bool {
	return id == catalog.Codex || id == catalog.Claude || id == catalog.Pi
}

// This adapter has no native backend. Opening, stopping or deleting a
// synthetic ID must never reach a local CLI, even when it has the same name.
type pairedAdapter struct {
	c *Controller
	t model.Thread
}

func (b pairedAdapter) ID() string         { return b.t.Agent }
func (b pairedAdapter) Icon() catalog.Icon { return catalog.For(b.ID()).Icon }
func (b pairedAdapter) Name() string       { return model.AgentName(b.ID()) }
func (b pairedAdapter) Runtime(model.Thread) tracker.SnapshotSource {
	return tracker.SnapshotSource{Epoch: "disconnected"}
}
func (b pairedAdapter) Ready() bool               { return !b.c.RemoteHost() && pairedAgentSupported(b.ID()) }
func (b pairedAdapter) Discover()                 {}
func (b pairedAdapter) Problem() (string, bool)   { return "", false }
func (b pairedAdapter) Reconnect()                {}
func (b pairedAdapter) Settings() []agent.Setting { return nil }
func (b pairedAdapter) Commands(string, bool) agent.CommandCatalog {
	out := agent.CommandCatalog{Known: true}
	for _, cmd := range composer.ComposerCommands {
		switch cmd.Name {
		case "new", "mention", "diff", "status":
			out.Choices = append(out.Choices, cmd)
		case "model":
			if b.Caps().Models {
				out.Choices = append(out.Choices, cmd)
			}
		}
	}
	return out
}
func (b pairedAdapter) RunCommand(int, string, string) (int, string) {
	return 0, tr("Native commands are unavailable for paired agents")
}
func (b pairedAdapter) CanRewind(model.Thread, model.Message) bool      { return false }
func (b pairedAdapter) Rewind(model.Thread, model.Message, string)      {}
func (b pairedAdapter) Steer(model.Thread, model.SendRequest) bool      { return false }
func (b pairedAdapter) Reply(interaction.Request, interaction.Response) {}
func (b pairedAdapter) Open(t model.Thread)                             { b.c.openPaired(t) }
func (b pairedAdapter) Stop(t model.Thread) {
	if run := b.c.paired.runs[t.ID]; run != nil {
		run.cancel()
	}
}
func (b pairedAdapter) Suspend(t model.Thread) { b.Stop(t) }
func (b pairedAdapter) Send(req model.SendRequest) int {
	req.AgentDevice, req.Agent, req.ProfileID = b.t.AgentDevice, b.t.Agent, b.t.ProfileID
	return b.c.Submit(req)
}
func (b pairedAdapter) Archive(t model.Thread) {
	b.Stop(t)
	b.c.removeThreadLocal(t.ID, t.ServerID)
}
func (b pairedAdapter) Delete(t model.Thread) {
	if err := history.DeletePaired(t); err != nil {
		b.c.SetStatus(tr("Could not delete the local conversation history"))
		return
	}
	b.Archive(t)
}

func (b pairedAdapter) config() model.AgentConfig {
	if v, ok := b.c.paired.choices[b.t.ID]; ok {
		return v
	}
	return b.t.AgentConfig
}
func (b pairedAdapter) Model() string  { return b.config().Model }
func (b pairedAdapter) Effort() string { return b.config().Effort }
func (b pairedAdapter) Caps() catalog.Capabilities {
	return catalog.Capabilities{Models: len(b.ModelOptions()) > 0, Effort: len(b.EffortChoices()) > 0}
}
func (b pairedAdapter) ModelOptions() []agent.ModelOption {
	return b.c.paired.options[b.t.ProfileID].Models
}
func (b pairedAdapter) ModelChoices() []string {
	var names []string
	for _, m := range b.ModelOptions() {
		names = append(names, m.Value)
	}
	return names
}
func (b pairedAdapter) ModelLabel(id string) string {
	for _, m := range b.ModelOptions() {
		if m.Value == id && m.Label != "" {
			return m.Label
		}
	}
	if id == "" {
		return tr("Default model")
	}
	return id
}
func (b pairedAdapter) EffortChoices() []string {
	for _, m := range b.ModelOptions() {
		if m.Value == b.Model() && len(m.Efforts) > 0 {
			return m.Efforts
		}
	}
	return b.c.paired.options[b.t.ProfileID].Efforts
}
func (b pairedAdapter) choose(v model.AgentConfig) {
	if b.c.paired.choices == nil {
		b.c.paired.choices = map[int]model.AgentConfig{}
	}
	b.c.paired.choices[b.t.ID] = v
	if b.c.SetRevision != nil {
		b.c.SetRevision(b.c.Revision() + 1)
	}
}
func (b pairedAdapter) SetModel(id string) {
	for _, m := range b.ModelOptions() {
		if m.Value != id {
			continue
		}
		v := b.config()
		v.Model = id
		if !slices.Contains(m.Efforts, v.Effort) {
			v.Effort = m.DefaultEffort
		}
		b.choose(v)
		return
	}
}
func (b pairedAdapter) SetEffort(e string) {
	if slices.Contains(b.EffortChoices(), e) {
		v := b.config()
		v.Effort = e
		b.choose(v)
	}
}
