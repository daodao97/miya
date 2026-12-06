package controller

import (
	"strings"

	"miya/internal/agent"
	claudeagent "miya/internal/agent/claude"
	codexagent "miya/internal/agent/codex"
	codex "miya/internal/agent/codex/native"
	piagent "miya/internal/agent/pi"
	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	svcproto "miya/internal/service/protocol"
)

// Adapters returns integrations bound to this workspace. No adapter captures
// another window's mutable state or shares it through a global registry.
func (c *Controller) Adapters() []agent.Adapter {
	return []agent.Adapter{codexagent.New(codexAgentHost{agentWorkspace{c}}), claudeagent.New(claudeAgentHost{agentWorkspace{c}}), piagent.New(piAgentHost{agentWorkspace{c}}), c.antigravityAdapter()}
}

func (c *Controller) BackendFor(id string) agent.Adapter {
	for _, b := range c.Adapters() {
		if b.ID() == id {
			return b
		}
	}
	return c.Adapters()[0]
}

func (c *Controller) BackendOf(t model.Thread) agent.Adapter {
	return c.BackendFor(model.ThreadAgent(t))
}

// agentStatus is an agent's state now, for features outside the controller.
func (c *Controller) agentStatus(id string) model.AgentStatus {
	b := c.BackendFor(id)
	return model.AgentStatus{ID: b.ID(), Name: b.Name(), Ready: b.Ready(), Model: b.Model(), Effort: b.Effort(),
		ModelChoices: b.ModelChoices(), EffortChoices: b.EffortChoices()}
}

// agentStatuses follows the adapter factory order.
func (c *Controller) agentStatuses() []model.AgentStatus {
	var out []model.AgentStatus
	for _, b := range c.Adapters() {
		out = append(out, c.agentStatus(b.ID()))
	}
	return out
}

// modelEffortChoices returns the thinking levels supported by modelID on b,
// falling back to b.EffortChoices when the model is not listed in ModelOptions.
func modelEffortChoices(b agent.Adapter, modelID string) []string {
	for _, option := range b.ModelOptions() {
		if option.Value == modelID {
			return option.Efforts
		}
	}
	return b.EffortChoices()
}

// agentList is list_agents' result: each agent, whether it is ready, and its
// model and thinking choices, then the Bots of the caller's project.
func (c *Controller) agentList(project string) map[string]any {
	var agents []map[string]any
	for _, b := range c.Adapters() {
		st := c.agentStatus(b.ID())
		entry := map[string]any{"id": st.ID, "name": st.Name, "ready": st.Ready, "models": st.ModelChoices, "efforts": st.EffortChoices}
		modelEfforts := map[string][]string{}
		for _, option := range b.ModelOptions() {
			if option.Value == "" {
				continue
			}
			efforts := []string{}
			for _, e := range option.Efforts {
				if e != "" {
					efforts = append(efforts, e)
				}
			}
			modelEfforts[option.Value] = efforts
		}
		if len(modelEfforts) > 0 {
			entry["model_efforts"] = modelEfforts
		}
		agents = append(agents, entry)
	}
	out := map[string]any{"agents": agents}
	if bots := c.botList(project); len(bots) > 0 {
		out["bots"] = bots
	}
	return out
}

// stopAgentRun asks a conversation's agent to stop its turn.
func (c *Controller) stopAgentRun(t model.Thread) { c.BackendOf(t).Stop(t) }

func (c *Controller) ApprovalOwner(a codex.Approval) agent.Adapter { return c.BackendFor(a.Owner()) }

// currentAgent is the open conversation's agent, or the one chosen for a
// new conversation.
func (c *Controller) CurrentAgent() string {
	if t := c.Current(); t.ID != 0 {
		return model.ThreadAgent(t)
	}
	// An empty conversation opened from a Bot is for the Bot's agent.
	if c.bots.draft != "" {
		if b, ok := c.CurrentBot(); ok {
			return b.Agent
		}
	}
	if c.Agent != nil {
		if id := c.BackendFor(c.Agent()).ID(); c.AgentEnabled(id) {
			return id
		}
		return c.EnabledAgents()[0]
	}
	return c.Adapters()[0].ID()
}

func (c *Controller) CurrentBackend() agent.Adapter { return c.BackendFor(c.CurrentAgent()) }

func (c *Controller) BackendReady() bool { return c.CurrentBackend().Ready() }

func (c *Controller) discoverAll() {
	for _, b := range c.Adapters() {
		b.Discover()
	}
}

func claudeApproval(a codex.Approval) bool { return a.Owner() == model.AgentClaude }

func (c *Controller) CanRewind(t model.Thread, m model.Message) bool {
	return m.Role == "user" && !t.Busy && !t.Loading && !t.ReadOnly && c.BackendOf(t).CanRewind(t, m)
}

// Rewind sends an edited user message of the open conversation in place of
// it and everything after it.
func (c *Controller) Rewind(threadID, messageID int, text string) {
	c.RewindWithRestore(threadID, messageID, text, false)
}

// RewindWithRestore rewinds the conversation to messageID and optionally
// restores modified files to their Git checkpoint before that turn.
func (c *Controller) RewindWithRestore(threadID, messageID int, text string, restoreFiles bool) {
	if c.Remote != nil {
		c.forward("rewind", svcproto.Rewind{Thread: threadID, Message: messageID, Text: text, RestoreFiles: restoreFiles})
		return
	}
	text = strings.TrimSpace(text)
	t := c.ThreadWithID(threadID)
	for _, m := range t.Messages {
		if m.ID == messageID {
			if text == "" && len(msgfmt.MessageAttachments(m)) == 0 {
				return
			}
			if c.CanRewind(t, m) {
				if restoreFiles {
					if err := c.restoreFilesForMessage(t.ID, m.ID); err != nil {
						if c.SetStatus != nil {
							c.SetStatus(tr("Unable to restore files: ") + err.Error())
						}
						return
					}
				}
				c.Update(t.ID, func(t *model.Thread) { t.Busy = true; t.Status = tr("Rewinding conversation…") })
				c.BackendOf(t).Rewind(t, m, text)
			}
			return
		}
	}
}

// finishRewind ends an adapter's rewind: on success it drops the message and
// what followed, lets the adapter record its new history, and sends the text.
func (c *Controller) finishRewind(id, messageID int, text string, err error, apply func(*model.Thread)) {
	req := model.SendRequest{ThreadID: id, Text: text}
	c.Update(id, func(t *model.Thread) {
		t.Busy = false
		if err != nil {
			t.Status = tr("Unable to resend: ") + err.Error()
			return
		}
		t.Status = ""
		for i, m := range t.Messages {
			if m.ID == messageID {
				req.Attachments = msgfmt.MessageAttachments(m)
				req.MemoryControl = m.MemoryControl
				t.Messages = t.Messages[:i]
				break
			}
		}
		if apply != nil {
			apply(t)
		}
	})
	if err != nil {
		return
	}
	if c.Submit(req) == 0 {
		c.ReturnDraft(id, text, req.Attachments)
	}
}

func (c *Controller) ThreadWithID(id int) model.Thread {
	if id == 0 {
		return model.Thread{}
	}
	for _, t := range c.Threads() {
		if t.ID == id {
			return t
		}
	}
	for path, threads := range c.ProjectCache {
		if path == c.Cwd {
			continue
		}
		for _, t := range threads {
			if t.ID == id {
				return t
			}
		}
	}
	return model.Thread{}
}

func (c *Controller) ThreadWorkspace(id int) string {
	if c.Threads != nil {
		for _, t := range c.Threads() {
			if t.ID == id {
				return c.Cwd
			}
		}
	}
	for path, threads := range c.ProjectCache {
		if path == c.Cwd {
			continue
		}
		for _, t := range threads {
			if t.ID == id {
				return path
			}
		}
	}
	return c.Cwd
}

// addThread adds a new conversation to a project's list: the open
// project's, or a background one's, whose runs go on unseen.
func (c *Controller) AddThread(project string, t model.Thread) {
	if project == "" || project == c.Cwd {
		c.SetThreads(append([]model.Thread{t}, c.Threads()...))
		return
	}
	if c.ProjectCache == nil {
		c.ProjectCache = map[string][]model.Thread{}
	}
	c.ProjectCache[project] = append([]model.Thread{t}, c.ProjectCache[project]...)
	if t.Busy {
		c.updateForegroundPressure(c.Threads())
	}
	if c.Revision != nil {
		c.SetRevision(c.Revision() + 1)
	}
}

// submit sends a message without reading any window's state. It returns
// the conversation that took it, or 0 when it cannot be sent now.
func (c *Controller) Submit(req model.SendRequest) int {
	c.LastSubmitError = ""
	if model.HasAgentReferences(req.Text, req.Parts) {
		capability := c.CollaborationCapabilities()
		if capability == nil || capability.Version < 1 {
			c.LastSubmitError = tr("Update the Miya background service to use Agent tags")
			if c.SetStatus != nil {
				c.SetStatus(c.LastSubmitError)
			}
			return 0
		}
	}
	if c.Remote != nil {
		var id int
		if c.RemoteHost() && len(req.Attachments) > 0 {
			paths, err := c.UploadRemoteAttachments(req.Attachments)
			if err != nil {
				c.LastSubmitError = err.Error()
				return 0
			}
			req.Attachments = paths
		}
		if err := c.Remote.Call("submit", req, &id); err != nil {
			c.LastSubmitError = err.Error()
			c.SetStatus(err.Error())
		}
		return id
	}
	// A message for a Bot goes to the conversation the person talks to it in.
	// The first one starts it, with the Bot's agent, project and settings.
	startBot := ""
	if req.Bot != "" && req.ThreadID == 0 {
		var err error
		if req, startBot, err = c.botRequest(req); err != nil {
			c.LastSubmitError = err.Error()
			if c.SetStatus != nil {
				c.SetStatus(c.LastSubmitError)
			}
			return 0
		}
	}
	_, existingSnapshots := model.SplitReferenceContext(req.Text)
	if len(req.Parts) > 0 && len(existingSnapshots) == 0 {
		var err error
		req.Text, err = composer.PartsText(req.Parts)
		if err != nil {
			c.LastSubmitError = err.Error()
			c.SetStatus(err.Error())
			return 0
		}
	}
	if _, ok, _ := codex.ParseGoalCommand(req.Text); ok && (req.ThreadID == 0 && c.BackendFor(req.Agent).ID() == appmodel.AgentCodex || req.ThreadID != 0 && model.ThreadAgent(c.ThreadWithID(req.ThreadID)) == appmodel.AgentCodex) {
		id, message := c.CodexGoalCommand(req)
		if message != "" {
			c.SetStatus(message)
		}
		return id
	}
	if question, ok := parseAsideCommand(req.Text); ok {
		id, err := c.AskAside(req.ThreadID, question)
		if err != nil {
			c.LastSubmitError = err.Error()
			if c.SetStatus != nil {
				c.SetStatus(err.Error())
			}
			return 0
		}
		return id
	}
	if strings.TrimSpace(req.Text) == "/fork" && req.ThreadID != 0 {
		id, err := c.ForkThread(req.ThreadID, 0)
		if err != nil {
			c.LastSubmitError = err.Error()
			if c.SetStatus != nil {
				c.SetStatus(err.Error())
			}
			return 0
		}
		return id
	}
	// References supply a send-time context snapshot without changing the
	// conversations they refer to. Delegation records its own handoff.
	own, _ := model.SplitReferenceContext(req.Text)
	req.Parts = model.MessageParts(own)
	var err error
	req.Text, _, err = ExpandThreadRefs(req.Text, c.ThreadRef(c.ThreadWithID(req.ThreadID)), c.ResolveReference)
	if err != nil {
		c.LastSubmitError = err.Error()
		c.SetStatus(err.Error())
		return 0
	}
	if startBot != "" {
		return c.startBotThread(startBot, req, false)
	}
	return c.SubmitExpanded(req)
}

// submitExpanded starts or queues req, its references already expanded.
func (c *Controller) SubmitExpanded(req model.SendRequest) int {
	req.Text = strings.TrimSpace(req.Text)
	if req.Text == "" && len(req.Attachments) == 0 {
		return 0
	}
	if req.Text == "" {
		req.Text = "Please inspect the attached file(s)."
	}
	t := c.ThreadWithID(req.ThreadID)
	if req.ThreadID != 0 && t.ID == 0 || t.ReadOnly || t.TaskPending {
		return 0
	}
	// A managed input is one independent execution, never an ordinary queued
	// message. In particular resume may reveal a still-running native turn.
	if req.ExecutionID != "" && (t.Busy || t.Loading || c.managedTargetUnavailable(t) || c.Collaboration.Reservation(t.ID) != "" && c.Collaboration.Reservation(t.ID) != req.ExecutionID) {
		return 0
	}
	if reservation := c.Collaboration.Reservation(t.ID); reservation != "" && reservation != req.ExecutionID {
		return c.enqueue(t.ID, req)
	}
	if t.Busy || t.Loading {
		if req.Steer && t.Busy && !t.Loading && c.BackendOf(t).Steer(t, req) {
			return t.ID
		}
		return c.enqueue(t.ID, req)
	}
	b := c.BackendOf(t)
	if t.ID == 0 {
		b = c.BackendFor(req.Agent)
	}
	if !b.Ready() {
		return 0
	}
	if req.Policy == "" {
		req.Policy = c.permissionForThread(t)
	}
	if t.AgentConfig.Set && !req.ExplicitSettings && !req.KeepSessionSettings {
		req.Model, req.Effort = t.AgentConfig.Model, t.AgentConfig.Effort
		req.ExplicitSettings = true
	}
	if req.Model == "" && !req.ExplicitSettings {
		req.Model = b.Model()
	}
	if req.Effort == "" && !req.ExplicitSettings {
		req.Effort = b.Effort()
	}
	// Every message to a Bot's conversation carries the Bot's charter, worked
	// out here so that no window supplies another.
	req.Charter, req.BotID, req.BotHome, req.Dirs = "", "", "", nil
	if owner, ok := c.botOf(t, req.Bot); ok {
		req.Charter, req.BotID, req.BotHome = bot.Charter(owner), owner.ID, owner.Project
		here := req.Project
		if t.ID != 0 {
			here = c.ThreadWorkspace(t.ID)
		}
		for _, p := range owner.AllProjects() {
			if p != here {
				req.Dirs = append(req.Dirs, p)
			}
		}
	}
	cwd := c.Cwd
	if t.ID != 0 {
		cwd = c.ThreadWorkspace(t.ID)
	} else if req.Project != "" {
		cwd = req.Project
	}
	tempCheckpointKey := c.checkpointBeforeSend(t, &req, cwd)
	id := b.Send(req)
	c.checkpointAfterSend(tempCheckpointKey, id)
	return id
}

// returnDraft gives back a message that could not be sent.
func (c *Controller) ReturnDraft(id int, text string, attachments []string) {
	if c.OnDraftReturned != nil {
		c.OnDraftReturned(id, text, attachments)
	}
}

// restoreDraft puts a returned message back in the window's composer when
// it shows that conversation and holds nothing newer.
func (c *Controller) RestoreDraft(id int, text string, attachments []string) {
	if c.Active() == id && strings.TrimSpace(c.Draft()) == "" {
		if c.RemoteHost() {
			attachments = append([]string(nil), attachments...)
			for i, path := range attachments {
				attachments[i] = "miya-server:" + path
			}
		}
		c.RememberDraft(text)
		c.SetAttachments(attachments)
	}
}

func registeredBackend(id string) bool { return model.RegisteredBackend(id) }
