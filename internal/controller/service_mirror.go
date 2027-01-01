package controller

import (
	"context"
	"errors"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"miya/internal/agent/catalog"
	codex "miya/internal/agent/codex/native"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/prefs"
	projectmodel "miya/internal/project/model"
	"miya/internal/remote"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
	"miya/internal/statecard"
	"miya/internal/uiruntime"
)

// A window's controller mirrors the service: its signals hold the state the
// service pushes, and what would change the state is forwarded instead,
// guarded by c.remote at the top of each such method. Window state (the
// open conversation, the draft, the attachments) stays in the window.
// Service-backed windows never run agents themselves when a connection fails.
// Standalone operation is explicit, or used on platforms without the service.
func NewWindowController() *Controller {
	store, err := workspaces.Load()
	if err != nil {
		c := NewMirrorController()
		c.setRemote(svcclient.NewClosedClient())
		c.SetStatus(err.Error())
		uiruntime.OnCleanup(func() { c.Cancel(); c.Remote.Close() })
		return c
	}
	if link := store.Current().Link; link != "" {
		c := NewServiceWindow("", func() (*svcclient.Client, svcproto.State, error) { return workspaces.ConnectRemoteService(link) })
		c.Mirror.RemoteHost = true
		c.Mirror.ForceReconnect = func() { remote.ReleaseTunnel(link) }
		uiruntime.OnCleanup(func() { c.Cancel(); c.Remote.Close() })
		return c
	}
	return NewLocalWindowController()
}

func localWindowWorkspace() (workspace, explicit string) {
	explicit = os.Getenv("QUICKGUI_WORKSPACE")
	workspace = explicit
	if workspace == "" {
		workspace, _ = os.Getwd()
	}
	workspace, _ = filepath.Abs(workspace)
	if explicit == "" {
		workspace = defaultWorkspace(workspace)
	}
	return
}

// lastWorkspaceKey remembers the project last made current.
const lastWorkspaceKey = "last-workspace"

// defaultWorkspace replaces the filesystem root, the working directory of an
// app opened from the Dock or Finder, with the project last made current,
// else the home directory. A window that starts the background service passes
// its workspace on, so the root would become the service's current project.
func defaultWorkspace(path string) string {
	if path != "/" && path != "" {
		return path
	}
	if last := prefs.Load(lastWorkspaceKey); last != "" && last != "/" {
		if st, err := os.Stat(last); err == nil && st.IsDir() {
			return last
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	return path
}

func LocalWindowConnection() (*svcclient.Client, svcproto.State, error) {
	workspace, explicit := localWindowWorkspace()
	cl, st, err := svcclient.Connect(workspace)
	if err == nil && explicit != "" && st.Cwd != workspace {
		var result svcproto.WorkspaceResult
		if err = cl.Call("workspace", workspace, &result); err == nil && result.Error != "" {
			err = errors.New(result.Error)
		}
		if err == nil {
			err = cl.Call("state", nil, &st)
		}
		if err != nil {
			cl.Close()
		}
	}
	return cl, st, err
}

func NewLocalWindowController() *Controller {
	if os.Getenv("MIYA_SERVICE") != "0" && runtime.GOOS != "windows" {
		workspace, _ := localWindowWorkspace()
		c := NewServiceWindow(workspace, LocalWindowConnection)
		uiruntime.OnCleanup(func() { c.Cancel(); c.Remote.Close() })
		return c
	}
	c := newChatController()
	c.StartStateCards(statecard.Dir())
	return c
}

func NewServiceWindow(workspace string, connect func() (*svcclient.Client, svcproto.State, error)) *Controller {
	c := NewMirrorController()
	c.Cwd = workspace
	c.Mirror.Reconnect = connect
	cl, st, err := connect()
	if err == nil {
		c.AttachService(cl, st)
		return c
	}
	log.Printf("miya: waiting for background service: %v", err)
	// A closed transport keeps every action on the remote path. A nil remote
	// would make a mirror fall through to the local agent implementations.
	c.setRemote(svcclient.NewClosedClient())
	c.SetStatus("Waiting for background service: " + err.Error())
	c.watchService(c.Remote)
	return c
}

func NewMirrorController() *Controller {
	c := &Controller{WindowState: appmodel.WindowState{ProjectCache: map[string][]model.Thread{}}, Mirror: &svcclient.Mirror{Messages: map[int][]model.Message{}, Drafts: map[int]string{}, WakeReconnect: make(chan struct{}, 1)}}
	c.Ctx, c.Cancel = context.WithCancel(context.Background())
	c.Agent, c.SetAgent = uiruntime.CreateSignal(c.Adapters()[0].ID())
	c.SelectedProfile, c.SetSelectedProfile = uiruntime.CreateSignal("")
	c.DraftPermission, c.SetDraftPermission = uiruntime.CreateSignal("")
	c.Projects, c.SetProjects = uiruntime.CreateSignal([]projectmodel.Project{})
	c.Bots, c.SetBots = uiruntime.CreateSignal([]bot.View{})
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{})
	c.InstallNotifications()
	c.Active, c.Mirror.SetActive = uiruntime.CreateSignal(0)
	c.SetActive = func(id int) {
		if id != c.Active() {
			c.Mirror.SetActive(id)
			c.forward("subscribe", id)
		}
	}
	c.Draft, c.SetDraft = uiruntime.CreateSignal("")
	c.Model, c.SetModel = uiruntime.CreateSignal("")
	c.Effort, c.Mirror.SetEffort = uiruntime.CreateSignal("")
	c.SetEffort = func(v string) { c.Mirror.SetEffort(v); c.forward("effort", v) }
	c.PermissionPolicy, c.Mirror.SetPolicy = uiruntime.CreateSignal("on-request")
	c.SetPermissionPolicy = func(v string) {
		v = agentpolicy.Normalize(v)
		c.Mirror.SetPolicy(v)
		c.forward("policy", v)
	}
	locale, setLocale := uiruntime.CreateSignal("en")
	c.Locale = locale
	c.Mirror.SetLocale = func(v string) {
		v = prefs.NormalizeLocale(v)
		setLocale(v)
	}
	c.SetLocale = func(v string) { c.Mirror.SetLocale(v); c.forward("locale", prefs.NormalizeLocale(v)) }
	c.Models, c.SetModels = uiruntime.CreateSignal([]codex.Model{})
	c.Attachments, c.SetAttachments = uiruntime.CreateSignal([]string{})
	c.Status, c.SetStatus = uiruntime.CreateSignal("")
	c.Ready, c.SetReady = uiruntime.CreateSignal(false)
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]codex.Approval{})
	c.installApprovalNotifications()
	c.HistoryStatus, c.SetHistoryStatus = uiruntime.CreateSignal("")
	c.Revision, c.SetRevision = uiruntime.CreateSignal(0)
	c.OnDraftReturned = c.RestoreDraft
	return c
}

func (c *Controller) setRemote(cl *svcclient.Client) {
	c.Remote = cl
	c.remoteAtomic.Store(cl)
}

func (c *Controller) remoteClient() *svcclient.Client {
	return c.remoteAtomic.Load()
}

func (c *Controller) forward(op string, args any) { c.Remote.Notify(op, args) }

// attachService starts mirroring a connected service.
func (c *Controller) AttachService(cl *svcclient.Client, st svcproto.State) {
	c.setRemote(cl)
	c.LastSubmitError = ""
	c.agentUpdatesAt = time.Time{}
	c.DesktopReadPending = nil
	c.Mirror.Messages = map[int][]model.Message{}
	c.ApplyState(st)
	// While a conversation streams the service pushes every few tens of
	// milliseconds; events that arrive before the main thread runs are
	// applied together, in one dispatch.
	inbox := &svcclient.Inbox{}
	cl.SetEvents(func(m svcproto.Envelope) {
		if inbox.Push(m) {
			c.Dispatch(func() {
				for _, m := range inbox.Take() {
					c.serviceEvent(cl, m)
				}
			})
		}
	})
	c.forward("subscribe", c.Active())
	if len(c.Mirror.ExtraSubs) > 0 {
		c.forward("subscribeExtra", c.Mirror.ExtraSubs)
	}
	if c.panelHandler != nil {
		c.forward(svcproto.PanelRegisterOp, nil)
	}
	c.watchService(cl)
	c.StartNotificationPresence(cl)
}

func (c *Controller) serviceEvent(cl *svcclient.Client, m svcproto.Envelope) {
	if c.Remote != cl {
		return
	}
	switch {
	case m.State != nil:
		c.ApplyState(*m.State)
	case m.Messages != nil:
		c.applyMessages(*m.Messages)
	case m.Draft != nil:
		c.RestoreDraft(m.Draft.Thread, m.Draft.Text, m.Draft.Attachments)
	case m.PanelRequest != nil && c.panelHandler != nil:
		result := c.panelHandler(*m.PanelRequest)
		result.ID = m.PanelRequest.ID
		go cl.Notify(svcproto.PanelResultOp, result)
	}
}

// ReconnectService wakes watchService immediately (dropping any cached remote
// tunnel) when the user clicks Reconnect on a disconnected service window.
func (c *Controller) ReconnectService() {
	if c.Remote == nil || c.Mirror == nil || c.Remote.Connected() {
		return
	}
	c.SetStatus("Background service disconnected. Reconnecting…")
	if c.Mirror.ForceReconnect != nil {
		go c.Mirror.ForceReconnect()
	}
	if c.Mirror.WakeReconnect != nil {
		select {
		case c.Mirror.WakeReconnect <- struct{}{}:
		default:
		}
	}
}

// watchService reconnects after the service went away, as when it was
// replaced by a newer build; conversations it ran keep their state there.
func (c *Controller) watchService(cl *svcclient.Client) {
	reconnect := c.Mirror.Reconnect
	if reconnect == nil {
		return
	}
	wake := c.Mirror.WakeReconnect
	go func() {
		select {
		case <-cl.Done():
		case <-c.Ctx.Done():
			return
		}
		c.Dispatch(func() {
			if c.Ctx.Err() == nil && c.Remote == cl && cl.HasTransport() {
				c.SetReady(false)
				c.SetStatus("Background service disconnected. Reconnecting…")
			}
		})
		for wait := 200 * time.Millisecond; ; wait = min(wait*2, 5*time.Second) {
			timer := time.NewTimer(wait)
			select {
			case <-timer.C:
			case <-wake:
				timer.Stop()
				wait = 200 * time.Millisecond
			case <-c.Ctx.Done():
				timer.Stop()
				return
			}
			next, st, err := reconnect()
			if err != nil {
				continue
			}
			c.Dispatch(func() {
				if c.Ctx.Err() != nil {
					next.Close()
					return
				}
				c.AttachService(next, st)
			})
			return
		}
	}()
}

func (c *Controller) ApplyState(s svcproto.State) {
	active := c.Active()
	previousThread := c.ThreadWithID(active)
	hadActive := previousThread.ID != 0
	// The service may switch its working list for another window or phone.
	// Keep this window's selected conversation and workspace together.
	windowCwd := c.Cwd
	projects := make(map[string][]model.Thread, len(s.ProjectThreads)+1)
	for path, threads := range s.ProjectThreads {
		projects[path] = threads
	}
	projects[s.Cwd] = s.Threads
	if c.ReferenceSource != s.ReferenceSource {
		c.draftAttachments = nil
	}
	c.Mirror.ResetForSource(c.ReferenceSource == s.ReferenceSource)
	known := false
	for _, p := range s.Projects {
		known = known || p.Path == windowCwd
	}
	for _, b := range s.Bots {
		known = known || b.HomePath == windowCwd
	}
	for path, threads := range projects {
		known = known || path == windowCwd
		for _, t := range threads {
			if active != 0 && t.ID == active {
				windowCwd = path
				known = true
			}
		}
	}
	if !known {
		windowCwd = s.Cwd
	}
	c.CollaborationRemote = s.Collaboration
	c.ReferenceSource = s.ReferenceSource
	c.MemoryRevision = s.MemoryRevision
	c.BotsRevision = s.BotsRevision
	c.AutomationRevision = s.AutomationRevision
	if c.SetBots != nil {
		c.SetBots(s.Bots)
	}
	c.TurnControls = s.TurnControls
	c.AgentUIs = s.AgentUIs
	c.TranslationRevision = s.TranslationRevision
	c.ProjectIconsShown = s.ProjectIconsShown
	if s.Translation != nil {
		c.Translation = *s.Translation
	}
	c.Translating = s.Translating
	c.fastMode = s.FastMode
	c.Cwd = windowCwd
	// Re-attach cached mirrored messages to every project's thread list so
	// tiled panes (including cross-project ones) never blank on state pushes.
	for path, list := range projects {
		for i := range list {
			if draft, ok := c.Mirror.Drafts[list[i].ID]; ok {
				list[i].Draft = draft
			}
			if m, ok := c.Mirror.Messages[list[i].ID]; ok {
				list[i].Messages = m
			}
		}
		projects[path] = list
	}
	c.ProjectCache = projects
	c.DesktopUnread = s.DesktopUnread
	c.waiting = s.Waiting
	c.waitingVersions = s.WaitingVersions
	for key, version := range c.DesktopReadPending {
		if s.DesktopUnread[key] != version {
			delete(c.DesktopReadPending, key)
		}
	}
	c.Mirror.ProjectBusy = s.ProjectBusy
	threads := append([]model.Thread(nil), projects[windowCwd]...)
	if s.Approvals == nil {
		s.Approvals = []codex.Approval{}
	}
	c.SetProjects(s.Projects)
	c.SetThreads(threads)
	if !sameApprovals(c.Approvals(), s.Approvals) {
		c.SetApprovals(s.Approvals)
	}
	c.SetStatus(s.Status)
	c.SetHistoryStatus(s.HistoryStatus)
	c.SetReady(s.Ready)
	c.SetModels(nativeModels(s.Models))
	c.SetModel(s.Model)
	c.Mirror.SetEffort(s.Effort)
	c.Mirror.SetPolicy(s.PermissionPolicy)
	c.Mirror.SetLocale(s.Locale)
	c.ClaudeCommand, c.ClaudeError, c.ClaudeBinary, c.ClaudeArgs, c.ClaudeEnv = s.ClaudeCommand, s.ClaudeError, s.ClaudeBinary, s.ClaudeArgs, s.ClaudeEnv
	c.ClaudeModel, c.ClaudeEffort = s.ClaudeModel, s.ClaudeEffort
	c.claudeDefaultModel = s.ClaudeDefaultModel
	c.claudeModels = nativeClaudeModels(s.ClaudeModels)
	if c.Pi.Command != s.PiCommand || c.Pi.Binary != s.PiBinary || c.Pi.Error != s.PiError {
		c.forgetInstalls()
	}
	c.Pi.Command, c.Pi.Error, c.Pi.Binary, c.Pi.Args, c.Pi.Env = s.PiCommand, s.PiError, s.PiBinary, s.PiArgs, s.PiEnv
	modelChoicesChanged := c.Pi.Model != s.PiModel || c.Pi.Effort != s.PiEffort ||
		c.Providers.use[catalog.Pi] != s.ProviderUse[catalog.Pi] ||
		!slices.EqualFunc(c.Providers.views, s.Providers, func(a, b provider.View) bool {
			return a.ID == b.ID && slices.Equal(a.Models, b.Models)
		})
	c.Pi.Model, c.Pi.Effort = s.PiModel, s.PiEffort
	c.applyAntigravityServiceState(s.Antigravity)
	c.Providers.views, c.Providers.use, c.Providers.err = s.Providers, s.ProviderUse, s.ProviderError
	profilesChanged := !maps.Equal(c.Profiles.Defaults, s.ProfileDefaults) ||
		!slices.EqualFunc(c.ProfileViewsCache, s.Profiles, func(a, b profile.View) bool {
			return a.ID == b.ID && a.Name == b.Name && a.Agent == b.Agent &&
				a.Enabled == b.Enabled && a.Archived == b.Archived && a.Legacy == b.Legacy &&
				a.AuthMode == b.AuthMode && a.ProviderID == b.ProviderID && a.ProviderName == b.ProviderName &&
				a.ReuseClaudeProfileID == b.ReuseClaudeProfileID && a.Model == b.Model && a.Effort == b.Effort &&
				a.Default == b.Default && a.Usable == b.Usable && a.Reason == b.Reason
		})
	c.ProfileViewsCache = append([]profile.View(nil), s.Profiles...)
	c.Profiles.Defaults = maps.Clone(s.ProfileDefaults)
	c.ProfileError = s.ProfileError
	c.memoryProfileID = s.MemoryProfileID
	c.agentUpdates = s.AgentUpdates
	c.agentEnvironment = s.AgentEnvironment
	availabilityChanged := modelChoicesChanged || profilesChanged || (c.AgentAccounts == nil) != (s.AgentAccounts == nil) ||
		!maps.Equal(c.AgentAccounts, s.AgentAccounts) || !maps.Equal(c.agents, s.AgentEnabled)
	c.AgentAccounts = s.AgentAccounts
	c.agents = agentSwitches{}
	for id, on := range s.AgentEnabled {
		c.agents[id] = on
	}
	c.AccountState, c.AccountReset, c.QuotaLimits, c.quotaStatus = s.Account, s.AccountReset, s.QuotaLimits, s.QuotaStatus
	c.Mirror.Phone = s.Phone
	// Each window owns its selection. When a conversation disappears from
	// the service, discard its stale draft/messages and select a live one.
	if hadActive && c.ThreadWithID(active).ID == 0 {
		delete(c.Mirror.Messages, active)
		delete(c.Mirror.Drafts, active)
		if len(threads) > 0 {
			c.SelectThread(threads[0])
		} else {
			c.NewThread()
		}
	}
	// Bump only when agent choices changed. Ordinary state pushes carry no
	// messages and should not regroup the open conversation.
	if availabilityChanged {
		c.agentAvailabilityChanged()
	}
}

// SetVisibleThreads keeps additional split-pane thread IDs subscribed so the
// background service streams their messages alongside the active conversation.
func (c *Controller) SetVisibleThreads(ids []int) {
	if c.Mirror == nil {
		return
	}
	var cleaned []int
	for _, id := range ids {
		if id > 0 && !slices.Contains(cleaned, id) {
			cleaned = append(cleaned, id)
		}
	}
	if slices.Equal(c.Mirror.ExtraSubs, cleaned) {
		return
	}
	c.Mirror.ExtraSubs = cleaned
	if c.Remote != nil {
		c.forward("subscribeExtra", cleaned)
	}
}

func (c *Controller) applyMessages(m svcproto.ThreadMessages) {
	if m.Thread != c.Active() && (c.Mirror == nil || !slices.Contains(c.Mirror.ExtraSubs, m.Thread)) {
		return // for a conversation the window is not showing
	}
	if c.Mirror.Messages == nil {
		c.Mirror.Messages = map[int][]model.Message{}
	}
	known := map[int]model.Message{}
	if !m.Reset {
		for _, x := range c.Mirror.Messages[m.Thread] {
			known[x.ID] = x
		}
	}
	for _, x := range m.Changed {
		known[x.ID] = x
	}
	list := make([]model.Message, 0, len(m.Order))
	for _, id := range m.Order {
		if x, ok := known[id]; ok {
			list = append(list, x)
		}
	}
	c.Mirror.Messages[m.Thread] = list
	// Bound cached message lists without evicting the active or visible panes.
	if len(c.Mirror.Messages) > 32 {
		activeID := c.Active()
		for id := range c.Mirror.Messages {
			if len(c.Mirror.Messages) <= 24 {
				break
			}
			if id == activeID || id == m.Thread || slices.Contains(c.Mirror.ExtraSubs, id) {
				continue
			}
			delete(c.Mirror.Messages, id)
		}
	}
	items := append([]model.Thread(nil), c.Threads()...)
	updated := false
	for i := range items {
		if items[i].ID == m.Thread {
			items[i].Messages = list
			updated = true
		}
	}
	if updated {
		c.SetThreads(items)
	}
	for path, cached := range c.ProjectCache {
		for i := range cached {
			if cached[i].ID == m.Thread {
				cached[i].Messages = list
			}
		}
		c.ProjectCache[path] = cached
	}
	c.SetRevision(c.Revision() + 1)
}

func (c *Controller) remoteWorkspace(path string) error {
	var res svcproto.WorkspaceResult
	if err := c.Remote.Call("workspace", path, &res); err != nil {
		return err
	}
	if res.Error != "" {
		return errors.New(res.Error)
	}
	c.saveDraftAttachments()
	c.SetAttachments(nil)
	if res.Cwd != c.Cwd {
		// The reply can precede its state push. Move both project lists
		// together so cross-project activity never loses the incoming
		// project's conversations in the intervening frames.
		if c.ProjectCache == nil {
			c.ProjectCache = map[string][]model.Thread{}
		}
		outgoing := make([]model.Thread, len(c.Threads()))
		for i, thread := range c.Threads() {
			outgoing[i] = model.ListThread(thread)
		}
		c.ProjectCache[c.Cwd] = outgoing
		c.Cwd = res.Cwd
		next := append([]model.Thread(nil), c.ProjectCache[c.Cwd]...)
		for i := range next {
			if m, ok := c.Mirror.Messages[next[i].ID]; ok {
				next[i].Messages = m
			}
		}
		c.SetThreads(next)
	}
	c.SetActive(0)
	c.SetDraft("")
	return nil
}

// mirroredHistory reports whether this window has received conversation
// id's messages from the service; a controller that is no mirror has them.
func (c *Controller) MirroredHistory(id int) bool {
	if c.Mirror == nil {
		return true
	}
	_, received := c.Mirror.Messages[id]
	return received
}

// phoneControls are the phone connection the settings show and the action
// that changes it: this Mac's bridge, or a remote server's through its
// service. ok is false where neither applies.
func (c *Controller) PhoneControls() (st svcproto.PhoneStatus, act func(string), ok bool) {
	switch {
	case DesktopPhone != nil && !c.RemoteHost():
		return DesktopPhone.Status(), DesktopPhone.Do, true
	case c.Remote != nil && c.Mirror != nil:
		return c.Mirror.Phone, func(a string) { c.forward("phone", a) }, true
	}
	return svcproto.PhoneStatus{}, nil, false
}

func (c *Controller) SetPanelHandler(handler func(svcproto.PanelRequest) svcproto.PanelResult) {
	c.panelHandler = handler
	if c.Remote != nil && handler != nil {
		c.forward(svcproto.PanelRegisterOp, nil)
	}
}

func sameApprovals(a, b []codex.Approval) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if phoneproto.ApprovalFingerprint(a[i]) != phoneproto.ApprovalFingerprint(b[i]) {
			return false
		}
	}
	return true
}
