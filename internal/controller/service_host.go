package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/integrations"
	"miya/internal/agent/login"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/agentui"
	"miya/internal/appdir"
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/automation"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/desktop"
	"miya/internal/interaction"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/memory"
	"miya/internal/memory/manager"
	"miya/internal/notification"
	"miya/internal/pressure"
	"miya/internal/remote"
	"miya/internal/runtime/tracker"
	webservice "miya/internal/runtime/web"
	svcproto "miya/internal/service/protocol"
	serviceserver "miya/internal/service/server"
	"miya/internal/statecard"
	"miya/internal/translate"
	"miya/internal/uiruntime"
)

func NewService(c *Controller, ex *async.Executor) *serviceserver.Service {
	c.runtimePath = filepath.Join(appdir.Dir(), "runtime.json")
	c.Memories().Store = memory.New(filepath.Join(appdir.Dir(), "memory"))
	s := serviceserver.New(c, ex)
	c.uiStore = agentui.New(filepath.Join(appdir.Dir(), "agent-ui"), uiruntime.Invalidate)
	c.Push = notification.NewHub()
	// A missing or damaged file is not proof that all completions were read.
	if c.desktopUnreadLoaded {
		c.Push.ReconcileCompletions(c.DesktopUnread)
	}
	c.Pressure = pressure.New(integrations.Quotas().Read, func(agent string) string {
		// No guess for an agent the catalog does not know; "" is the default.
		d, ok := catalog.Lookup(agent)
		if agent == "" {
			d, ok = catalog.Default(), true
		}
		if !ok {
			return ""
		}
		return d.UsageID
	})
	c.Run = ex.Push
	c.OnDraftReturned = s.DraftReturned
	c.Memories().Engine = NewMemoryEngine(c)
	c.Collaboration = NewCollaboration(c, filepath.Join(appdir.Dir(), "delegations"))
	c.StartStateCards(statecard.Dir())
	c.startBotServices()
	return s
}

func (c *Controller) ServiceRequest(req svcproto.Request) (any, error) {
	arg := func(v any) error {
		if len(req.Args) == 0 {
			return nil
		}
		return json.Unmarshal(req.Args, v)
	}
	if mcpproto.IsOperation(req.Op) {
		var request mcpproto.Request
		if err := arg(&request); err != nil {
			return nil, err
		}
		if req.Op == mcpproto.UIOp {
			return c.agentUITool(req.Context, request)
		}
		if req.Op == mcpproto.RemoteWorkOp {
			return c.MCP().RemoteWork(req.Context, request)
		}
		if req.Op == mcpproto.PanelOp || req.Op == mcpproto.PanelControlOp {
			return c.MCP().Panel(req.Context, req.Op, request)
		}
		if req.Op == mcpproto.LayoutOp || req.Op == mcpproto.LayoutControlOp {
			return c.MCP().Layout(req.Context, req.Op, request)
		}
		return c.MCP().Handle(req.Op, request)
	}
	var id int
	var value string
	switch req.Op {
	case "agentUI":
		var q agentui.Request
		if err := arg(&q); err != nil {
			return nil, err
		}
		return async.Reply(func() (any, error) { return c.uiStore.Client(q) }), nil
	case conversationConfigOp:
		var input struct {
			Thread int
			Change mcpproto.AgentConfigChange
		}
		if err := arg(&input); err != nil {
			return nil, err
		}
		return nil, c.setConversationAgentConfig(c.ThreadWithID(input.Thread), input.Change)
	case svcproto.RemoteWorkRunOp:
		var r svcproto.RemoteWorkRun
		if err := arg(&r); err != nil {
			return nil, err
		}
		return c.prepareRemoteWorkRun(req.Context, r)
	case desktop.PermissionStatusOp:
		return async.Reply(func() (any, error) { return desktop.CheckPermissions(), nil }), nil
	case "accountLogin":
		var r login.Request
		if err := arg(&r); err != nil {
			return nil, err
		}
		run := c.AccountLoginTarget()
		return async.Reply(func() (any, error) { return run(r) }), nil
	case "providerSave":
		var e provider.Edit
		if err := arg(&e); err != nil {
			return nil, err
		}
		return nil, c.SaveProvider(e)
	case "providerDelete":
		_ = arg(&value)
		return nil, c.DeleteProvider(value)
	case "providerUse":
		var u provider.Use
		if err := arg(&u); err != nil {
			return nil, err
		}
		return nil, c.UseProvider(u)
	case "providerModels":
		var e provider.Edit
		if err := arg(&e); err != nil {
			return nil, err
		}
		p := c.providerToFetch(e)
		return async.Reply(func() (any, error) { return provider.FetchModels(context.Background(), p) }), nil
	case "profileSave":
		var e profile.Edit
		if err := arg(&e); err != nil {
			return nil, err
		}
		return c.SaveProfile(e)
	case "profileDefault":
		var in struct {
			Agent string `json:"agent"`
			ID    string `json:"id"`
		}
		if err := arg(&in); err != nil {
			return nil, err
		}
		return nil, c.SetDefaultProfile(in.Agent, in.ID)
	case "profileArchive":
		var in struct {
			ID       string `json:"id"`
			Archived bool   `json:"archived"`
		}
		if err := arg(&in); err != nil {
			return nil, err
		}
		return nil, c.ArchiveProfile(in.ID, in.Archived)
	case "profileEnable":
		var in struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		}
		if err := arg(&in); err != nil {
			return nil, err
		}
		return nil, c.SetProfileEnabled(in.ID, in.Enabled)
	case "profileProvider":
		var in struct {
			ProfileID  string `json:"profileId"`
			ProviderID string `json:"providerId"`
			On         bool   `json:"on"`
		}
		if err := arg(&in); err != nil {
			return nil, err
		}
		return nil, c.SetProfileProvider(in.ProfileID, in.ProviderID, in.On)
	case "profileDelete":
		_ = arg(&value)
		return nil, c.DeleteProfile(value)
	case "profileUsage":
		_ = arg(&value)
		return c.ProfileUsage(value), nil
	case "profileConnect":
		_ = arg(&value)
		c.ConnectProfile(value)
		return nil, nil
	case "memoryProfile":
		_ = arg(&value)
		c.SetMemoryProfileID(value)
		return nil, nil
	case "botsList":
		return c.BotViews(), nil
	case "botDetail":
		if err := arg(&value); err != nil {
			return nil, err
		}
		return c.BotDetail(value)
	case "botCreate":
		var in bot.CreateInput
		if err := arg(&in); err != nil {
			return nil, err
		}
		return c.CreateBot(in)
	case "botUpdate":
		var in bot.UpdateInput
		if err := arg(&in); err != nil {
			return nil, err
		}
		return c.UpdateBot(in)
	case "botSaveFiles":
		var in bot.FilesUpdate
		if err := arg(&in); err != nil {
			return nil, err
		}
		return c.SaveBotFiles(in)
	case "botUndoMemory":
		if err := arg(&value); err != nil {
			return nil, err
		}
		return c.UndoBotMemory(value)
	case "botNewChat":
		if err := arg(&value); err != nil {
			return nil, err
		}
		return nil, c.ResetBotChat(value)
	case "botDelete":
		var in struct {
			ID          string `json:"id"`
			RemoveFiles bool   `json:"removeFiles"`
		}
		if err := arg(&in); err != nil {
			return nil, err
		}
		return nil, c.DeleteBot(in.ID, in.RemoveFiles)
	case "botLookAround":
		var in bot.LookAroundUpdate
		if err := arg(&in); err != nil {
			return nil, err
		}
		return c.ConfigureBotLookAround(in)
	case "botLookNow":
		if err := arg(&value); err != nil {
			return nil, err
		}
		return nil, c.RunBotLookAroundNow(value)
	case "botTidyMemory":
		if err := arg(&value); err != nil {
			return nil, err
		}
		detail, res, err := c.TidyBotMemory(value)
		if err != nil {
			return nil, err
		}
		return struct {
			Detail bot.Detail     `json:"detail"`
			Result bot.TidyResult `json:"result"`
		}{Detail: detail, Result: res}, nil
	case "botSaveChannel":
		var in bot.ChannelSaveInput
		if err := arg(&in); err != nil {
			return nil, err
		}
		return c.SaveBotChannel(in)
	case "botDeleteChannel":
		var in struct {
			BotID     string `json:"botId"`
			ChannelID string `json:"channelId"`
		}
		if err := arg(&in); err != nil {
			return nil, err
		}
		return c.DeleteBotChannel(in.BotID, in.ChannelID)
	case "host":
		var r svcproto.HostRequest
		if err := arg(&r); err != nil {
			return nil, err
		}
		return c.PrepareHost(r)
	case "commands":
		_ = arg(&value)
		list, known := c.ClaudeCommandsFor(value)
		return svcproto.HostCommands{Choices: list, Known: known}, nil
	case "antigravityDiscover":
		_ = arg(&value)
		if value != "" && c.knownProject(value) {
			defID := c.DefaultProfileID(catalog.Antigravity)
			antigravityAgentHost{agentWorkspace: agentWorkspace{c}, profileID: defID}.Metadata(value, true)
			for _, p := range c.Profiles.Profiles {
				if p.Agent == catalog.Antigravity && p.Enabled && !p.Archived && p.ID != defID {
					antigravityAgentHost{agentWorkspace: agentWorkspace{c}, profileID: p.ID}.Metadata(value, true)
				}
			}
		}
	case "piCommands":
		_ = arg(&value)
		list, known := c.PiCommandsFor(value)
		return svcproto.HostCommands{Choices: list, Known: known}, nil
	case "notification-presence":
		var present bool
		if err := arg(&present); err != nil {
			return nil, err
		}
		if present && c.Push != nil {
			c.Push.NoteDesktopPresence(time.Now().Add(25 * time.Second))
		}
	case "runtimeValidate":
		var r webservice.Service
		if err := arg(&r); err != nil {
			return nil, err
		}
		manager := c.Runtimes()
		return async.Reply(func() (any, error) {
			ctx, cancel := context.WithTimeout(manager.Context(), 5*time.Second)
			defer cancel()
			return nil, manager.ValidateToken(ctx, r.RuntimeToken, r.Host, r.Port)
		}), nil
	case "runtime":
		var r tracker.Request
		if err := arg(&r); err != nil {
			return nil, err
		}
		return c.PrepareRuntime(r.Ref, r.Project)
	case "notificationPolicy", "notificationQuietHours", "notificationRuleForget":
		var r notification.PolicyRequest
		if err := arg(&r); err != nil {
			return nil, err
		}
		return c.NotificationPolicyOp(req.Op, r)
	case "desktop-read":
		var read appmodel.DesktopRead
		if err := arg(&read); err != nil {
			return nil, err
		}
		c.MarkDesktopRead(read)
	case "dismiss-waiting":
		var r remote.Request
		if err := arg(&r); err != nil {
			return nil, err
		}
		return nil, c.dismissWaiting(r)
	case "collaboration":
		var r appmodel.CollaborationRequest
		if err := arg(&r); err != nil {
			return nil, err
		}
		return c.CollaborationUserOp(r)
	case "memoryList", "memoryGet", "memorySave", "memoryForget", "memoryDelete", "memoryConfigure", "memorySessionConfigure", "memoryPromoteUser", "memoryPromotionPreview", "memoryPromoteFile":
		var r manager.Request
		if err := arg(&r); err != nil {
			return nil, err
		}
		return c.Memories().Op(req.Op, r)
	case "searchOmnibar":
		var r appmodel.OmnibarSearchRequest
		if err := arg(&r); err != nil {
			return nil, err
		}
		return c.PrepareOmnibarSearch(r)
	case "automationList", "automationDraft", "automationSave", "automationToggle", "automationDelete", "automationRunNow", "automationWorktree", "automationWake", "automationWebhook", "automationBriefing", "automationReview":
		var r automation.Request
		if err := arg(&r); err != nil {
			return nil, err
		}
		return c.AutomationOp(req.Op, r)
	case "translate":
		var r translate.Request
		if err := arg(&r); err != nil {
			return nil, err
		}
		return c.prepareTranslate(c.Ctx, r)
	case "translationSettings":
		var s translate.Settings
		if err := arg(&s); err != nil {
			return nil, err
		}
		c.applyTranslationSettings(s)
		return nil, nil
	case "projectIconsShown":
		var shown *bool
		if err := arg(&shown); err != nil {
			return nil, err
		}
		if shown == nil {
			return nil, fmt.Errorf("missing project icon preference")
		}
		c.SetProjectIconsShown(*shown)
		return nil, nil
	case "translationLookup":
		var r translate.Lookup
		if err := arg(&r); err != nil {
			return nil, err
		}
		return translationCache().Lookup(r.Keys), nil
	case "prefetch":
		var ref model.ThreadRef
		if err := arg(&ref); err != nil {
			return nil, err
		}
		c.PrefetchReference(ref)
	case svcproto.AgentCatalogOp:
		if req.Context == nil {
			return nil, errors.New("Paired connection required")
		}
		return c.pairedCatalog(), nil
	case svcproto.AgentTurnOp:
		var turn svcproto.AgentTurn
		if err := arg(&turn); err != nil {
			return nil, err
		}
		return c.preparePairedTurn(req.Context, turn, req.AgentStream)
	case "submit", svcproto.PairedSubmitOp:
		var r model.SendRequest
		if err := arg(&r); err != nil {
			return nil, err
		}
		if (r.AgentDevice.ID != "") != (req.Op == svcproto.PairedSubmitOp) {
			return nil, errors.New("Agent device does not match the selected conversation")
		}
		id := c.Submit(r)
		if id == 0 && c.LastSubmitError != "" {
			return nil, fmt.Errorf("%s", c.LastSubmitError)
		}
		c.clearPhoneOriginatedThread(id)
		return id, nil
	case "retry", "retryWithProfile":
		var r appmodel.RetryRequest
		if err := arg(&r); err != nil {
			return nil, err
		}
		if req.Op == "retryWithProfile" && (r.Agent == "" || r.ProfileID == "") {
			return nil, fmt.Errorf("Missing retry target")
		}
		err := c.retryResponse(r)
		if err == nil {
			c.clearPhoneOriginatedThread(r.ThreadID)
		}
		return nil, err
	case "stopRun":
		var a svcproto.ThreadValue
		if err := arg(&a); err != nil {
			return nil, err
		}
		c.stopRun(a.Thread, a.Value)
	case "stop":
		_ = arg(&id)
		c.StopThread(id)
	case "archive", "delete", "open", "resume":
		_ = arg(&id)
		t := c.ThreadWithID(id)
		if t.ID == 0 {
			return nil, nil
		}
		switch req.Op {
		case "archive":
			c.ArchiveThread(t)
		case "delete":
			c.DeleteThread(t)
		case "open":
			c.BackendOf(t).Open(t)
		case "resume":
			c.Resume(t, nil)
		}
	case "answer":
		var a svcproto.Answer
		if err := arg(&a); err != nil {
			return nil, err
		}
		for _, pending := range c.Approvals() {
			if string(pending.ID) == string(a.ID) {
				if err := interaction.ValidateResponse(pending, a.Response); err != nil {
					return nil, err
				}
				c.Answer(pending, a.Response)
				break
			}
		}
	case "respond":
		var a struct {
			ID       json.RawMessage `json:"id"`
			Result   json.RawMessage `json:"result"`
			Remember bool            `json:"remember,omitempty"`
		}
		_ = arg(&a)
		var result any
		_ = json.Unmarshal(a.Result, &result)
		for _, ap := range c.Approvals() {
			if string(ap.ID) == string(a.ID) {
				if a.Remember {
					if ap.Kind() == interaction.Form {
						return nil, c.RespondMCPAlways(ap)
					}
					reply := interaction.Response{Action: interaction.Allow, Remember: true}
					if err := interaction.ValidateResponse(ap, reply); err != nil {
						return nil, err
					}
					c.Answer(ap, reply)
					return nil, nil
				}
				c.Respond(ap, result)
				break
			}
		}
		if a.Remember {
			return nil, fmt.Errorf("Request already handled or expired")
		}
	case "editInBranch":
		var a svcproto.Rewind
		if err := arg(&a); err != nil {
			return nil, err
		}
		return c.EditInBranch(a.Thread, a.Message, a.Text)
	case "rewind":
		var a svcproto.Rewind
		_ = arg(&a)
		c.RewindWithRestore(a.Thread, a.Message, a.Text, a.RestoreFiles)
	case "checkpointPreview":
		var a svcproto.RestorePreviewRequest
		_ = arg(&a)
		if fetch := c.RestorePreviewFetch(a.Thread, a.Message); fetch != nil {
			return async.Reply(func() (any, error) { return fetch(), nil }), nil
		}
		return svcproto.RestorePreview{}, nil
	case "fork", "forkDraft":
		var a svcproto.ForkRequest
		if err := arg(&a); err != nil {
			return nil, err
		}
		if req.Op == "forkDraft" && a.Message == 0 {
			return nil, errors.New(tr("This message can no longer be edited."))
		}
		draft, err := c.createFork(a.Thread, a.Message)
		if req.Op == "forkDraft" {
			return draft, err
		}
		return draft.Thread, err
	case "aside":
		var a svcproto.AsideRequest
		_ = arg(&a)
		return c.AskAside(a.Thread, a.Question)
	case "task":
		var a svcproto.TaskAction
		if err := json.Unmarshal(req.Args, &a); err != nil {
			return nil, err
		}
		return c.prepareTaskAction(a.Thread, a.Task, a.Action), nil
	case "command":
		var a svcproto.Command
		_ = arg(&a)
		thread, message := c.ThreadCommand(a.Thread, a.Agent, a.Command, a.Policy)
		return svcproto.CommandResult{Thread: thread, Message: message, FastMode: c.fastMode}, nil
	case "workspace":
		_ = arg(&value)
		if err := c.ChangeWorkspace(value); err != nil {
			return svcproto.WorkspaceResult{Error: err.Error()}, nil
		}
		return svcproto.WorkspaceResult{Cwd: c.Cwd}, nil
	case "connect":
		c.Connect()
	case "model", "effort", "policy", "locale", "claudeCommand":
		_ = arg(&value)
		switch req.Op {
		case "model":
			c.SelectModel(value)
		case "effort":
			c.setCodexEffort(value)
		case "policy":
			c.SetPermissionPolicy(value)
		case "locale":
			c.SetLocale(value)
		case "claudeCommand":
			c.SetClaudeCommand(value)
		}
	case "threadPolicy", "draft":
		var a svcproto.ThreadValue
		_ = arg(&a)
		if a.Thread != 0 {
			c.Update(a.Thread, func(t *model.Thread) {
				if req.Op == "draft" {
					t.Draft = a.Value
				} else {
					t.PermissionPolicy = agentpolicy.Normalize(a.Value)
				}
			})
		}
	case "renameProject", "pinProject", "archiveProject", "deleteProject":
		var a svcproto.ProjectRequest
		_ = arg(&a)
		switch req.Op {
		case "renameProject":
			c.RenameProject(a.Path, a.Name)
		case "pinProject":
			c.ToggleProjectPin(a.Path)
		case "archiveProject":
			c.ArchiveProject(a.Path)
		case "deleteProject":
			c.DeleteProject(a.Path)
		}
	case "phone":
		_ = arg(&value)
		DesktopPhone.Do(value)
		uiruntime.Invalidate()
	case "dequeue":
		var a svcproto.Queued
		_ = arg(&a)
		c.RemoveQueued(a.Thread, a.ID)
	case "splitQueue", "combineQueue":
		var a svcproto.Queued
		if err := arg(&a); err != nil {
			return nil, err
		}
		c.SetQueueSeparate(a.Thread, a.ID, req.Op == "splitQueue")
	case "steerQueued":
		var a svcproto.Queued
		_ = arg(&a)
		c.SteerQueued(a.Thread, a.ID)
	case "drainQueue":
		_ = arg(&id)
		c.ResumeQueue(id)
	case "claudeModel":
		_ = arg(&value)
		c.setClaudeModel(value)
	case "piCommand":
		_ = arg(&value)
		c.SetPiCommand(value)
	case "piProfileChoice":
		var choice piProfileChoice
		if err := arg(&choice); err != nil {
			return nil, err
		}
		b, err := c.BackendForProfile(choice.ProfileID)
		if err != nil {
			return nil, err
		}
		if b.ID() != catalog.Pi {
			return nil, fmt.Errorf("profile %q is not a Pi profile", choice.ProfileID)
		}
		if choice.Model != nil {
			b.SetModel(*choice.Model)
		}
		if choice.Effort != nil {
			b.SetEffort(*choice.Effort)
		}
	case "piModel":
		_ = arg(&value)
		c.setPiModelForProfile(profile.LegacyID(catalog.Pi), value)
	case "piEffort":
		_ = arg(&value)
		c.setPiEffortForProfile(profile.LegacyID(catalog.Pi), value)
	case "antigravityModel":
		_ = arg(&value)
		antigravityAgentHost{agentWorkspace: agentWorkspace{c}, profileID: c.DefaultProfileID(catalog.Antigravity)}.SetModel(value)
	case "antigravityEffort":
		_ = arg(&value)
		antigravityAgentHost{agentWorkspace: agentWorkspace{c}, profileID: c.DefaultProfileID(catalog.Antigravity)}.SetEffort(value)
	case "agentEnabled":
		var a struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		}
		_ = arg(&a)
		c.SetAgentEnabled(a.ID, a.Enabled)
	case "agentEnvironment":
		var value string
		if err := arg(&value); err != nil {
			return nil, err
		}
		c.SetAgentEnvironment(value)
	case "checkAgentUpdates":
		c.CheckAgentUpdates()
	case "upgradeAgent":
		_ = arg(&value)
		c.UpgradeAgent(value)
	case "recheckAgents":
		c.RecheckAgents()
	case "claudeEffort":
		_ = arg(&value)
		c.setClaudeEffort(value)
	case "account":
		c.RefreshAccount()
	case "accountAsk":
		c.AskAccountReset()
	case "accountCancel":
		c.CancelAccountReset()
	case "accountConfirm":
		c.ConfirmAccountReset()
	default:
		return nil, fmt.Errorf("unknown operation %q", req.Op)
	}
	return nil, nil
}

// busy reports a turn running or starting, which quitting would end.
func (c *Controller) ServiceBusy() bool {
	if c.AgentUpdateBusy() {
		return true
	}
	if c.logins != nil && c.logins.Busy() {
		return true
	}
	if c.Collaboration != nil && c.Collaboration.Context().Err() == nil && c.Collaboration.Pending() > 0 {
		return true
	}
	if c.RemoteTerminals.Load() > 0 || c.remoteWorkCommands.Load() > 0 || c.pairedWorkers.Load() > 0 || translating.Load() > 0 {
		return true
	}
	if c.desktopBusy() {
		return true
	}
	if c.runtimeBusy() {
		return true
	}
	if c.Memories().Calls > 0 || c.Memories().Engine != nil && c.Memories().Engine.Busy() || len(c.ClaudeRuns) > 0 {
		return true
	}
	for _, t := range c.Threads() {
		if t.Busy || t.TaskPending || model.ActiveGoal(t) {
			return true
		}
	}
	for path, threads := range c.ProjectCache {
		if path == c.Cwd {
			continue
		}
		for _, t := range threads {
			if t.Busy || t.TaskPending || model.ActiveGoal(t) {
				return true
			}
		}
	}
	return false
}

func (c *Controller) ServiceStop() {
	c.uiStore.Stop()
	c.stopIdleCompactions()
	c.stopCheckpoints()
	c.stopAutoResumes()
	c.stopBotRuntime()
	if c.logins != nil {
		c.logins.Close()
	}
	if c.Collaboration != nil {
		c.Collaboration.Stop()
	}
	if c.Memories().Engine != nil {
		c.Memories().Engine.Stop()
	}
}
func (c *Controller) ServicePause() {
	if c.Memories().Engine != nil {
		c.Memories().Engine.Pause()
	}
}
func (c *Controller) ServiceKeepAlive() bool {
	return DesktopPhone.Connected() || DesktopPhone.SharingAgents() || c.Auto.Enabled() || c.hasActiveBotChannels() ||
		c.Collaboration != nil && c.Collaboration.Manager != nil && c.Collaboration.Manager.HasPendingFollowUps()
}

const keepAwakeLookahead = 30 * time.Minute

// ServiceKeepAwake reports whether the host should prevent macOS idle sleep:
// while any turn or operation is active, or when a scheduled automation or
// follow-up is due within keepAwakeLookahead.
func (c *Controller) ServiceKeepAwake() bool {
	if c.ServiceBusy() || c.Auto.HasDueWithin(keepAwakeLookahead) || c.hasAutoResumeDueWithin(keepAwakeLookahead) {
		return true
	}
	horizon := time.Now().Add(keepAwakeLookahead).UnixMilli()
	for _, tasks := range c.followUpTasks() {
		for _, task := range tasks {
			if task.NextRunAtMs > 0 && task.NextRunAtMs <= horizon {
				return true
			}
		}
	}
	return false
}
func (c *Controller) SnapshotState() svcproto.State {
	followUps := c.followUpTasks()
	busy := make(map[string]bool)
	for _, p := range c.Projects() {
		if c.ProjectBusy(p.Path) {
			busy[p.Path] = true
		}
	}
	for _, b := range c.BotViews() {
		if c.ProjectBusy(b.HomePath) {
			busy[b.HomePath] = true
		}
	}
	threads := make([]model.Thread, len(c.Threads()))
	for i, t := range c.Threads() {
		draft := t.Draft
		t = model.ListThread(t)
		t.Draft = draft
		threads[i] = c.withFollowUps(t, followUps)
	}
	projectThreads := make(map[string][]model.Thread, len(c.ProjectCache))
	for path, cached := range c.ProjectCache {
		if path == c.Cwd {
			continue
		}
		items := make([]model.Thread, len(cached))
		for i, t := range cached {
			t = model.ListThread(t)
			// Another window can be working in a registered project or bot.
			// Cache-only entries are for search and must not send queued text.
			if len(t.Queue) != 0 && !c.knownProject(path) {
				t.Queue = nil
			}
			items[i] = c.withFollowUps(t, followUps)
		}
		projectThreads[path] = items
	}
	translation := c.Translation
	waiting, waitingVersions := c.waitingSnapshot()
	return svcproto.State{
		TurnControls:        true,
		AgentUIs:            c.uiStore.List(),
		Collaboration:       c.CollaborationCapabilities(),
		ReferenceSource:     c.ReferenceSource,
		MemoryRevision:      c.MemoryRevision,
		BotsRevision:        c.BotsRevision,
		AutomationRevision:  c.AutomationRevision,
		Bots:                c.BotViews(),
		TranslationRevision: c.TranslationRevision,
		Translation:         &translation,
		ProjectIconsShown:   c.ProjectIconsShown,
		Translating:         translatingKeys(),
		FastMode:            c.fastMode,
		ProjectBusy:         busy,
		ProjectThreads:      projectThreads,
		DesktopUnread:       c.DesktopUnread,
		Waiting:             waiting,
		WaitingVersions:     waitingVersions,
		Cwd:                 c.Cwd, Projects: c.Projects(), Threads: threads, Approvals: c.Approvals(),
		Status: c.Status(), HistoryStatus: c.HistoryStatus(), Ready: c.Ready(),
		Models: snapshotModels(c.Models()), Model: c.Model(), Effort: c.Effort(), PermissionPolicy: c.PermissionPolicy(), Locale: c.Locale(),
		ClaudeCommand: c.ClaudeCommand, ClaudeError: c.ClaudeError, ClaudeBinary: c.ClaudeBinary, ClaudeArgs: c.ClaudeArgs, ClaudeEnv: c.ClaudeEnv, ClaudeModel: c.ClaudeModel, ClaudeEffort: c.ClaudeEffort, ClaudeDefaultModel: c.claudeDefaultModel, ClaudeModels: snapshotClaudeModels(c.claudeModels),
		PiCommand: c.Pi.Command, PiError: c.Pi.Error, PiBinary: c.Pi.Binary, PiArgs: c.Pi.Args, PiEnv: c.Pi.Env, PiModel: c.Pi.Model, PiEffort: c.Pi.Effort, AgentEnabled: c.AgentSwitches(), AgentUpdates: c.AgentUpdates(), AgentEnvironment: c.AgentEnvironment(),
		AgentAccounts: maps.Clone(c.AgentAccounts),
		Antigravity:   c.antigravityServiceState(),
		Providers:     c.ProviderViews(), ProviderUse: c.ProviderUse(), ProviderError: c.ProviderError(),
		Profiles: c.ProfileViews(), ProfileDefaults: c.ProfileDefaults(), ProfileError: c.ProfileError,
		MemoryProfileID: c.MemoryProfileID(),
		Account:         c.AccountState, AccountReset: c.AccountReset, QuotaLimits: c.QuotaLimits, QuotaStatus: c.quotaStatus,
		Phone: DesktopPhone.Status(),
	}
}

func (c *Controller) knownProject(path string) bool {
	if path == c.Cwd {
		return true
	}
	if _, ok := c.BotForPath(path); ok {
		return true
	}
	if c.Projects != nil {
		for _, p := range c.Projects() {
			if p.Path == path {
				return true
			}
		}
	}
	return false
}

var _ serviceserver.Host = (*Controller)(nil)
