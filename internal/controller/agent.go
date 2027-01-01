package controller

import (
	"strings"

	"miya/internal/agent"
	"miya/internal/agent/catalog"
	claudeagent "miya/internal/agent/claude"
	codex "miya/internal/agent/codex/native"
	piagent "miya/internal/agent/pi"
	"miya/internal/appmodel"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	svcproto "miya/internal/service/protocol"
)

// Adapters returns integrations bound to this workspace. No adapter captures
// another window's mutable state or shares it through a global registry.
func (c *Controller) Adapters() []agent.Adapter {
	return []agent.Adapter{
		c.codexAdapterFor(c.DefaultProfileID(catalog.Codex)),
		claudeagent.New(claudeAgentHost{agentWorkspace: agentWorkspace{c}, profileID: c.DefaultProfileID(catalog.Claude)}),
		piagent.New(piAgentHost{agentWorkspace: agentWorkspace{c}, profileID: c.DefaultProfileID(catalog.Pi)}),
		c.antigravityAdapterFor(c.DefaultProfileID(catalog.Antigravity)),
	}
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
	if t.AgentDevice.ID != "" {
		return pairedAdapter{c, t}
	}
	agentID := model.ThreadAgent(t)
	pid := model.ThreadProfileID(t)
	switch agentID {
	case catalog.Codex:
		return c.codexAdapterFor(pid)
	case catalog.Claude:
		return claudeagent.New(claudeAgentHost{agentWorkspace: agentWorkspace{c}, profileID: pid})
	case catalog.Pi:
		return piagent.New(piAgentHost{agentWorkspace: agentWorkspace{c}, profileID: pid})
	case catalog.Antigravity:
		return c.antigravityAdapterFor(pid)
	}
	return c.BackendFor(agentID)
}

// agentStatus is an agent's state now, for features outside the controller.
func (c *Controller) agentStatus(id string) model.AgentStatus {
	return c.agentStatusForProfile(id, "")
}

// agentStatusForProfile returns the live status of a specific profile (or the
// agent's default profile when profileID is empty).
func (c *Controller) agentStatusForProfile(agentID, profileID string) model.AgentStatus {
	var b agent.Adapter
	if strings.TrimSpace(profileID) != "" && len(c.Profiles.Profiles) > 0 {
		resolved, err := c.BackendForProfile(profileID)
		if err != nil {
			return model.AgentStatus{ID: agentID, Name: model.AgentName(agentID), Ready: false}
		}
		b = resolved
	} else {
		b = c.BackendFor(agentID)
	}
	return model.AgentStatus{ID: b.ID(), Name: b.Name(), Ready: b.Ready(), Model: b.Model(), Effort: b.Effort(),
		ModelChoices: b.ModelChoices(), EffortChoices: b.EffortChoices()}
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

func adapterModelEfforts(b agent.Adapter) map[string][]string {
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
	return modelEfforts
}

// agentList is list_agents' result: each agent, its default profile, all
// non-archived profiles (credential-free), whether each is ready, and its
// model and thinking choices.
func (c *Controller) agentList(_ string) map[string]any {
	agents := []map[string]any{}
	for _, id := range c.AvailableAgents() {
		b := c.BackendFor(id)
		st := c.agentStatus(id)
		entry := map[string]any{
			"id":                 st.ID,
			"name":               st.Name,
			"default_profile_id": c.DefaultProfileID(id),
			"ready":              st.Ready,
			"models":             st.ModelChoices,
			"efforts":            st.EffortChoices,
		}
		if modelEfforts := adapterModelEfforts(b); len(modelEfforts) > 0 {
			entry["model_efforts"] = modelEfforts
		}
		agents = append(agents, entry)
	}
	profiles := []map[string]any{}
	for _, v := range c.ProfileViews() {
		if v.Archived {
			continue
		}
		entry := map[string]any{
			"id":            v.ID,
			"agent":         v.Agent,
			"name":          v.Name,
			"enabled":       v.Enabled,
			"auth_mode":     v.AuthMode,
			"provider_id":   v.ProviderID,
			"provider_name": v.ProviderName,
			"default":       v.Default,
			"usable":        v.Usable,
		}
		if v.Reason != "" {
			entry["reason"] = v.Reason
		}
		if v.Usable {
			if b, err := c.BackendForProfile(v.ID); err == nil {
				entry["ready"] = b.Ready()
				entry["model"] = b.Model()
				entry["effort"] = b.Effort()
				entry["models"] = b.ModelChoices()
				entry["efforts"] = b.EffortChoices()
				if modelEfforts := adapterModelEfforts(b); len(modelEfforts) > 0 {
					entry["model_efforts"] = modelEfforts
				}
			}
		} else {
			entry["ready"] = false
			entry["models"] = []string{}
			entry["efforts"] = []string{}
		}
		profiles = append(profiles, entry)
	}
	return map[string]any{"agents": agents, "profiles": profiles}
}

// stopAgentRun asks a conversation's agent to stop its turn.
func (c *Controller) stopAgentRun(t model.Thread) { c.BackendOf(t).Stop(t) }

func (c *Controller) ApprovalOwner(a codex.Approval) agent.Adapter {
	if strings.TrimSpace(a.ProfileID) != "" {
		return c.BackendOf(model.Thread{Agent: a.Owner(), ProfileID: a.ProfileID})
	}
	return c.BackendFor(a.Owner())
}

// currentAgent is the open conversation's agent, or the one chosen for a
// new conversation.
func (c *Controller) CurrentAgent() string {
	if t := c.Current(); t.ID != 0 {
		if agent, _ := c.threadSwitchTarget(t.ID); agent != "" {
			return agent
		}
		return model.ThreadAgent(t)
	}
	if c.paired.draft.AgentDevice.ID != "" {
		return c.paired.draft.Agent
	}
	return c.newConversationAgent()
}

func (c *Controller) newConversationAgent() string {
	if c.Agent != nil && c.agentAvailable(c.Agent()) {
		return c.Agent()
	}
	for _, id := range c.AvailableAgents() {
		return id
	}
	return ""
}

func (c *Controller) hasProfileBackend(pid string) bool {
	return pid != "" && (len(c.Profiles.Profiles) > 0 || c.mirroredProfile(catalog.Pi, pid) != nil)
}

func (c *Controller) CurrentBackend() agent.Adapter {
	if t := c.Current(); t.ID != 0 {
		if agent, pid := c.threadSwitchTarget(t.ID); pid != "" {
			// A mirror may only have a view of a custom profile. Never expose
			// the outgoing agent's model controls for the incoming profile.
			return c.BackendOf(model.Thread{Agent: agent, ProfileID: pid})
		}
		return c.BackendOf(t)
	}
	if c.paired.draft.AgentDevice.ID != "" {
		return pairedAdapter{c, c.paired.draft}
	}
	if pid := c.CurrentProfileID(); c.hasProfileBackend(pid) {
		if b, err := c.BackendForProfile(pid); err == nil {
			return b
		}
	}
	return c.BackendFor(c.CurrentAgent())
}

func (c *Controller) BackendReady() bool {
	if c.CurrentAgentDevice().ID != "" {
		return c.CurrentBackend().Ready()
	}
	if t := c.Current(); t.ID != 0 {
		pid := c.CurrentProfileID()
		if len(c.Profiles.Profiles) > 0 || pid != model.ThreadProfileID(t) {
			b, err := c.BackendForProfile(pid)
			return err == nil && b.Ready()
		}
		return c.BackendOf(t).Ready()
	}
	id := c.CurrentAgent()
	if id == "" {
		return false
	}
	if pid := c.CurrentProfileID(); c.hasProfileBackend(pid) {
		b, err := c.BackendForProfile(pid)
		return err == nil && b.Ready()
	}
	return c.BackendFor(id).Ready()
}

func (c *Controller) discoverAll() {
	seen := map[string]bool{}
	for _, b := range c.Adapters() {
		seen[c.DefaultProfileID(b.ID())] = true
		b.Discover()
	}
	for _, p := range c.Profiles.Profiles {
		if p.Archived || !p.Enabled || p.Agent == catalog.Codex || p.Agent == catalog.Claude || p.Agent == catalog.Pi || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		if b, err := c.BackendForProfile(p.ID); err == nil {
			b.Discover()
		}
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
	paired := req.AgentDevice.ID != ""
	if paired && c.RemoteHost() {
		return c.pairedError(tr("Open the project on this computer to use a paired agent"))
	}
	if req.ThreadID != 0 && c.ThreadWithID(req.ThreadID).AgentDevice.ID != "" && !paired {
		return c.pairedError(tr("Send from the project computer to use this paired agent"))
	}
	if !paired && model.HasAgentReferences(req.Text, req.Parts) {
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
		op := "submit"
		if paired {
			op = svcproto.PairedSubmitOp
		}
		if err := c.Remote.Call(op, req, &id); err != nil {
			if paired && strings.Contains(err.Error(), `unknown operation "pairedSubmit"`) {
				return c.pairedError(tr("Update Miya on your desktop first. If the background service is busy, it will update when idle."))
			}
			c.LastSubmitError = err.Error()
			c.SetStatus(err.Error())
		}
		return id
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
	// Bypass native command routing and local history expansion. A paired
	// prompt can only refer to files inside its project.
	if paired {
		return c.SubmitExpanded(req)
	}
	if _, ok, _ := codex.ParseGoalCommand(req.Text); ok && (req.ThreadID == 0 && c.BackendFor(req.Agent).ID() == appmodel.AgentCodex || req.ThreadID != 0 && model.ThreadAgent(c.ThreadWithID(req.ThreadID)) == appmodel.AgentCodex) {
		id, message := c.CodexGoalCommand(req)
		if message != "" {
			c.SetStatus(message)
		}
		return id
	}
	if question, ok := parseAsideCommand(req.Text); ok && req.EditBranch == nil {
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
	if strings.TrimSpace(req.Text) == "/fork" && req.ThreadID != 0 && req.EditBranch == nil {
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
	return c.SubmitExpanded(req)
}

// SubmitExpanded starts or queues req, its references already expanded.
func (c *Controller) SubmitExpanded(req model.SendRequest) int {
	return c.submitExpanded(req, -1)
}

// replaceFrom is the failed prompt's index for a cross-profile retry, or -1.
func (c *Controller) submitExpanded(req model.SendRequest, replaceFrom int) int {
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
	if req.AgentDevice.ID != "" || t.AgentDevice.ID != "" {
		return c.submitPaired(t, req, replaceFrom)
	}
	if t.ID != 0 {
		if err := c.resolveSendProfile(t, &req); err != nil {
			c.LastSubmitError = err.Error()
			if c.SetStatus != nil {
				c.SetStatus(c.LastSubmitError)
			}
			return 0
		}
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
		// A new group message has its own recipient set; don't steer it into
		// a turn whose recipients have already been fixed. Nor into a turn
		// waiting on a blocking permission or question answer.
		if req.Steer && t.Busy && !t.Loading && !switchesProfile(t, req) && !c.ThreadAwaitsUser(t) {
			owner, _ := c.BotForPath(c.ThreadWorkspace(t.ID))
			if len(owner.Members) == 0 && c.BackendOf(t).Steer(t, req) {
				return t.ID
			}
		}
		return c.enqueue(t.ID, req)
	}
	// Claude can keep a process alive for background work after the reply.
	// It still owns this thread's events and cannot serve another profile.
	if t.ID != 0 && switchesProfile(t, req) && c.ClaudeRuns[t.ID] != nil {
		c.LastSubmitError = tr("This conversation is running. Try again later.")
		if c.SetStatus != nil {
			c.SetStatus(c.LastSubmitError)
		}
		return 0
	}
	cwd := c.Cwd
	if t.ID != 0 {
		cwd = c.ThreadWorkspace(t.ID)
	} else if req.Project != "" {
		cwd = req.Project
	}
	if t.ID == 0 && strings.TrimSpace(req.ProfileID) != "" {
		if err := c.resolveSendProfile(t, &req); err != nil {
			c.LastSubmitError = err.Error()
			if c.SetStatus != nil {
				c.SetStatus(c.LastSubmitError)
			}
			return 0
		}
	}
	botID, tempBotTurnKey, botErr := c.prepareBotTurn(t, &req, cwd)
	if botErr != nil {
		c.LastSubmitError = botErr.Error()
		if c.SetStatus != nil {
			c.SetStatus(botErr.Error())
		}
		return 0
	}
	if t.ID == 0 {
		if err := c.resolveSendProfile(t, &req); err != nil {
			c.LastSubmitError = err.Error()
			if c.SetStatus != nil {
				c.SetStatus(c.LastSubmitError)
			}
			return 0
		}
	}
	b, err := c.BackendForProfile(req.ProfileID)
	if err != nil {
		c.LastSubmitError = err.Error()
		if c.SetStatus != nil {
			c.SetStatus(c.LastSubmitError)
		}
		return 0
	}
	if !b.Ready() {
		if b.ID() == catalog.Codex && c.Remote == nil && c.Ctx != nil && c.Ctx.Err() == nil && len(c.Profiles.Profiles) > 0 {
			c.ConnectProfile(req.ProfileID)
		}
		return 0
	}
	if t.ID != 0 && switchesProfile(t, req) {
		if note, switched := c.switchThreadProfile(t.ID, req.Agent, req.ProfileID, replaceFrom); switched {
			t = c.ThreadWithID(t.ID)
			if note != "" {
				if req.TurnNote == "" {
					req.TurnNote = note
				} else {
					req.TurnNote = note + "\n\n" + req.TurnNote
				}
			}
		}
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
	if t.PendingBranch != nil && req.EditBranch == nil && t.ServerID == "" {
		req.EditBranch = t.PendingBranch
		// Claude's native fork, when available, was already created on disk.
		if model.ThreadAgent(t) == catalog.Claude {
			req.UseBranchHistory()
		}
	}
	tempCheckpointKey := c.checkpointBeforeSend(t, &req, cwd)
	id := b.Send(req)
	c.checkpointAfterSend(tempCheckpointKey, id)
	if id != 0 && botID != "" {
		if len(req.GroupRecipients) > 0 {
			if c.botsState.recipients == nil {
				c.botsState.recipients = make(map[int][]string)
			}
			c.botsState.recipients[id] = req.GroupRecipients
		} else {
			delete(c.botsState.recipients, id)
		}
	}
	c.finishBotTurnSend(botID, tempBotTurnKey, id)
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
		c.RememberDraft(text)
		c.SetAttachments(c.windowAttachments(attachments))
	}
}

func (c *Controller) windowAttachments(paths []string) []string {
	if !c.RemoteHost() {
		return paths
	}
	paths = append([]string(nil), paths...)
	for i, path := range paths {
		paths[i] = "miya-server:" + path
	}
	return paths
}

func registeredBackend(id string) bool { return model.RegisteredBackend(id) }
