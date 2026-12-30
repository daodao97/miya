package controller

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"miya/internal/agent/account"
	"miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	"miya/internal/agent/cliupdate"
	codex "miya/internal/agent/codex/native"
	codexprojection "miya/internal/agent/codex/projection"
	integrations "miya/internal/agent/integrations"
	"miya/internal/agent/login"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/agent/profile"
	"miya/internal/agentui"
	"miya/internal/appdir"
	"miya/internal/appmodel"
	"miya/internal/automation"
	"miya/internal/bot"
	threadlist "miya/internal/chat/history"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/desktop/control"
	"miya/internal/mcp/access"
	"miya/internal/memory/manager"
	"miya/internal/notification"
	"miya/internal/prefs"
	"miya/internal/pressure"
	projectmodel "miya/internal/project/model"
	projectregistry "miya/internal/project/registry"
	"miya/internal/runtime/tracker"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/statecard"
	"miya/internal/textutil"
	"miya/internal/translate"
	"miya/internal/uiruntime"
)

type Controller struct {
	phoneReceipts phoneReceipts
	phoneSessions phoneSessionStore
	// Unsent attachment paths are local to the window, like the composer.
	draftAttachments map[int][]string

	uiStore      *agentui.Store
	panelHandler func(svcproto.PanelRequest) svcproto.PanelResult
	appmodel.WindowState
	// CheckAgentCLI and UpgradeAgentCLI read and update an agent CLI's
	// version, off the main thread: cliupdate.Check and cliupdate.Upgrade
	// when nil. Tests replace them so that no package manager runs.
	CheckAgentCLI   func(ctx context.Context, id, bin string, env []string) cliupdate.Info
	UpgradeAgentCLI func(ctx context.Context, id, bin string, env []string) cliupdate.Info
	desktopMu             sync.Mutex
	Desktop               *control.Server
	desktopVoice          *desktopVoiceSession
	DesktopVoiceCuaAgents func() []string
	runtimeMu       sync.Mutex
	runtimePath     string
	runtime         *tracker.Manager
	mem             manager.Manager // memory state; reach it through memories

	// cards are the conversations' state cards, in the process that keeps
	// them: nil in a window of the service. See statecards.go.
	cards *statecard.Store

	// waiting is the service's list of the conversations that wait for the
	// person, in a window of the service. See WaitingThreads.
	waiting         map[string]string
	waitingVersions map[string]int64

	// auto is the automations, in the controller that runs them.
	Auto *automation.Runner

	bgWg sync.WaitGroup
	// miyaPending are the answers Miya's own cards wait for.
	miyaPending map[string]chan bool
	miyaSerial  int
	// threadHistory holds referenced conversations' prefetched messages.
	threadHistory map[string][]model.Message

	referenceLoading map[model.ThreadRef]bool

	ReferenceDir     string
	ForkedReferences map[model.ThreadRef]referenceSession
	// handoffs track work explicitly delegated to another conversation.
	Handoffs []handoff
	// delegationParent is the conversation that handed each its work.
	DelegationParent    map[int]int
	Collaboration       *collaborationState
	CollaborationRemote *model.CollaborationStatus
	mcpSessionAccess    access.Grants
	approvalScopes      map[string]string
	sessionGrants       map[string]bool
	fastMode               bool
	Push                   *notification.Hub
	phoneOriginatedThreads map[int]bool
	desktopUnreadLoaded    bool
	// Pressure tells background model work to hold back; only the
	// background service has one.
	Pressure              *pressure.Monitor
	ClaudeBinary          string
	ClaudeError           string
	ClaudeArgs, ClaudeEnv []string
	ClaudeCommand         string
	Profiles              profile.Config
	ProfileViewsCache     []profile.View
	ProfileError          string
	memoryProfileID       string
	CodexRuntimes         *CodexRuntimeManager
	primaryCodexProfileID string
	claudeProfiles        map[string]*claudeProfileRuntime
	piProfiles        map[string]*piProfileRuntime
	// claudeModel and claudeEffort are Claude Code's choices, "" its default.
	ClaudeModel, ClaudeEffort string
	// claudeDefaultModel is the model Claude Code uses when none is chosen.
	claudeDefaultModel string
	// claudeModels are the models Claude Code last reported, read again
	// after claudeModelsTried.
	claudeModels      []claude.Model
	claudeModelsTried time.Time

	ClaudeRuns map[int]*claude.Client
	// Pi is the pi agent's command, choices and running processes.
	Pi                  piState
	Antigravity         antigravityState
	AgentAccounts       map[string]bool
	agentAccountsCancel context.CancelFunc
	// Providers are the model providers configured in Miya.
	Providers providerState
	// agents records which agents the user turned on or off, and installs
	// caches whether their CLIs are installed.
	agents           agentSwitches
	installs         map[string]agentInstall
	agentUpdates     map[string]cliupdate.Info
	agentUpdatesAt   time.Time
	agentEnvironment cliupdate.Environment
	// claudeCmdCache keeps Claude Code\'s slash commands, by project.
	ClaudeCmdCache    map[string]ClaudeCommandList
	claudeCmdLoading  map[string]bool
	ClaudeHistoryDone chan struct{}
	// onDraftReturned gives a message that could not be sent back to the window.
	OnDraftReturned func(id int, text string, attachments []string)
	Mirror          *svcclient.Mirror
	// remoteAtomic mirrors WindowState.Remote for lock-free reads off the main thread.
	remoteAtomic atomic.Pointer[svcclient.Client]
	// run runs dispatched work; nil uses runOnMain.
	Run          func(func())
	AccountCache account.Display
	logins       *login.Manager

	// Account display lives in WindowState; quota* tracks composer refreshes.
	accountVersion     int
	accountCancel      context.CancelFunc
	QuotaLimits        account.Limits
	quotaStatus        string
	quotaVersion       int
	quotaCancel        context.CancelFunc
	phoneQuota         phoneQuotaState
	DraftPermission    func() string
	SetDraftPermission func(string)
	SelectedProfile        func() string
	SetSelectedProfile     func(string)
	pendingSwitchThreadID  int
	pendingSwitchAgent     string
	pendingSwitchProfileID string

	SetProjects func([]projectmodel.Project)
	SetBots     func([]bot.View)

	SetThreads func([]model.Thread)

	SetDraft func(string)

	SetModel func(string)

	SetEffort        func(string)
	PermissionPolicy func() string

	Locale    func() string
	SetLocale func(string)
	Models    func() []codex.Model
	SetModels func([]codex.Model)

	SetAttachments func([]string)
	Status         func() string

	SetReady func(bool)

	SetApprovals func([]codex.Approval)

	Client *codex.Client

	Serial             int
	connectionID       int
	Closed             bool
	RemoteTerminals    atomic.Int64
	remoteWorkCommands atomic.Int64
	pairedWorkers      atomic.Int64
	paired             pairedState

	Connecting       bool
	connectionCancel context.CancelFunc

	DesktopReadPending map[string]int64 // window acknowledgements awaiting a service snapshot
	idleCompaction     idleCompactionState
	checkpoints        checkpointControllerState
	autoResume         autoResumeState
	botsState          botControllerState
	uiFollowUpReceipts map[string]map[string]any

	SetRevision func(int)
}

const (
	threadPageSize    = 20
	maxVisibleThreads = 200
)

func newChatController() *Controller {
	c := &Controller{WindowState: appmodel.WindowState{ProjectCache: make(map[string][]model.Thread)}, fastMode: prefs.Load("codexServiceTier") == "fast"}
	c.ReferenceSource, c.LastSubmitError = model.ReferenceSourceForService()
	c.ReferenceDir = appdir.Dir()
	c.LoadForkedReferences()
	var setProjects func([]projectmodel.Project)
	c.Projects, setProjects = uiruntime.CreateSignal([]projectmodel.Project{})
	c.SetProjects = func(projects []projectmodel.Project) {
		setProjects(projects)
		projectregistry.SaveProjectOrder(projects)
	}
	c.InitBots("")
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{})
	c.InstallNotifications()
	c.Active, c.SetActive = uiruntime.CreateSignal(0)
	c.Agent, c.SetAgent = uiruntime.CreateSignal("codex")
	c.SelectedProfile, c.SetSelectedProfile = uiruntime.CreateSignal("")
	c.memoryProfileID = prefs.Load("memoryProfileID")
	c.applyClaudeCommand(claude.LoadCommand())
	c.ClaudeModel, c.ClaudeEffort = prefs.Load("claudeModel"), prefs.Load("claudeEffort")
	c.claudeDefaultModel = prefs.Load("claudeDefaultModel")
	c.claudeModels = loadClaudeModels()
	c.loadPiSettings()
	c.loadAntigravitySettings()
	c.Translation = translate.LoadSettings(prefs.Load)
	c.loadProjectIconPreference()
	c.loadProviders()
	c.agents = loadAgentSwitches()
	c.Draft, c.SetDraft = uiruntime.CreateSignal("")
	c.Model, c.SetModel = uiruntime.CreateSignal("")
	c.Effort, c.SetEffort = uiruntime.CreateSignal("")
	c.loadProfiles()
	c.CodexRuntimes = NewCodexRuntimeManager()
	c.DraftPermission, c.SetDraftPermission = uiruntime.CreateSignal("")
	initialPermissionPolicy := prefs.LoadPermissionPolicy()
	var setPermissionPolicy func(string)
	c.PermissionPolicy, setPermissionPolicy = uiruntime.CreateSignal(initialPermissionPolicy)
	c.SetPermissionPolicy = func(policy string) {
		policy = agentpolicy.Normalize(policy)
		setPermissionPolicy(policy)
		prefs.SavePermissionPolicy(policy)
	}
	initialLocale := prefs.LoadLocale()
	var setLocale func(string)
	c.Locale, setLocale = uiruntime.CreateSignal(initialLocale)
	c.SetLocale = func(locale string) {
		locale = prefs.NormalizeLocale(locale)
		setLocale(locale)
		prefs.SaveLocale(locale)
	}
	c.Models, c.SetModels = uiruntime.CreateSignal([]codex.Model{})
	c.Attachments, c.SetAttachments = uiruntime.CreateSignal([]string{})
	c.OnDraftReturned = c.RestoreDraft
	c.HistoryStatus, c.SetHistoryStatus = uiruntime.CreateSignal("Loading conversations…")
	c.Revision, c.SetRevision = uiruntime.CreateSignal(0)
	c.Status, c.SetStatus = uiruntime.CreateSignal(textutil.FirstNonEmpty(c.LastSubmitError, "Connecting to Codex…"))
	c.quotaStatus = "Loading quota…"
	c.Ready, c.SetReady = uiruntime.CreateSignal(false)
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]codex.Approval{})
	c.installApprovalNotifications()
	c.Cwd = os.Getenv("QUICKGUI_WORKSPACE")
	if c.Cwd == "" {
		c.Cwd, _ = os.Getwd()
	}
	c.Cwd, _ = filepath.Abs(c.Cwd)
	c.Cwd = defaultWorkspace(c.Cwd)
	// The service is started for a workspace; a bare controller (tests,
	// standalone runs) must not overwrite the remembered project.
	if os.Getenv("QUICKGUI_WORKSPACE") != "" && c.Cwd != "/" {
		prefs.Save(lastWorkspaceKey, c.Cwd)
	}
	c.ProjectCache = threadlist.Load()
	c.repairCachedThreadProfiles()
	c.LoadDesktopUnread()
	c.AssignCachedThreadIDs()
	projects := projectregistry.LoadProjects(c.Cwd, integrations.Projects())
	cachedPaths := make([]string, 0, len(c.ProjectCache))
	for path := range c.ProjectCache {
		cachedPaths = append(cachedPaths, path)
	}
	sort.Strings(cachedPaths)
	for _, path := range cachedPaths {
		if c.isInternalWorkspace(path) {
			continue
		}
		found := false
		for _, project := range projects {
			if project.Path == path {
				found = true
				break
			}
		}
		if !found {
			projects = append(projects, projectmodel.Project{Name: filepath.Base(path), Path: path})
		}
	}
	visibleProjects := projects[:0]
	for _, p := range projects {
		if !c.isInternalWorkspace(p.Path) {
			visibleProjects = append(visibleProjects, p)
		}
	}
	restored := projectregistry.RestoreProjectOrder(visibleProjects)
	c.SetProjects(projectregistry.ApplyPinned(restored, projectregistry.LoadPinnedProjects()))
	if cached := c.ProjectCache[c.Cwd]; len(cached) > 0 {
		c.SetThreads(cached)
		c.SetHistoryStatus("")
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	c.Ctx = baseCtx
	var cancelOnce sync.Once
	c.Cancel = func() {
		cancelOnce.Do(func() {
			c.Closed = true
			if c.agentAccountsCancel != nil {
				c.agentAccountsCancel()
			}
			baseCancel()
			if c.CodexRuntimes != nil {
				c.CodexRuntimes.CloseAll()
			}
			if c.Client != nil {
				c.Client.Close()
			}
			c.bgWg.Wait()
			c.closeRuntimes()
		})
	}
	uiruntime.OnCleanup(func() {
		for _, t := range c.Threads() {
			c.BackendOf(t).Suspend(t)
		}
		c.Cancel()
	})
	c.discoverAll()
	c.startAgentAccountChecks()
	return c
}

func (c *Controller) SelectedPermissionPolicy() string {
	if c.PermissionPolicy == nil {
		return "on-request"
	}
	return agentpolicy.Normalize(c.PermissionPolicy())
}

func (c *Controller) rememberProject(path string) {
	if c.isInternalWorkspace(path) {
		return
	}
	if items, added := projectregistry.Remember(c.Projects(), path); added {
		c.SetProjects(items)
		integrations.RememberProject(path)
	}
}

func (c *Controller) RenameProject(path, name string) {
	if c.Remote != nil {
		c.forward("renameProject", svcproto.ProjectRequest{Path: path, Name: name})
		return
	}
	if items, changed := projectregistry.Rename(c.Projects(), path, name); changed {
		c.SetProjects(items)
	}
}

func (c *Controller) ToggleProjectPin(path string) {
	if c.Remote != nil {
		c.forward("pinProject", svcproto.ProjectRequest{Path: path})
		return
	}
	if items, changed := projectregistry.TogglePinned(c.Projects(), path); changed {
		c.SetProjects(items)
		projectregistry.SavePinnedProjects(projectregistry.PinnedPaths(items))
	}
}

// removeThreadLocal removes a thread from the visible list and its persisted
// project cache. The Codex archive call is intentionally separate so the UI
// can also remove locally-created threads that have no server ID yet.
func (c *Controller) removeThreadLocal(id int, serverID string) {
	delete(c.draftAttachments, id)
	c.cancelIdleCompaction(id)
	c.cancelAutoResume(id)
	if serverID != "" {
		c.clearActiveTurn(serverID)
	}
	target := c.ThreadWithID(id)
	targetAgent := model.ThreadAgent(target)
	targetProfile := model.ThreadProfileID(target)
	project := c.ThreadWorkspace(id)
	c.checkpointRemoveThread(id, serverID, project)
	withoutThread := func(items []model.Thread) []model.Thread {
		filtered := make([]model.Thread, 0, len(items))
		for _, item := range items {
			if item.ID == id || (serverID != "" && item.ServerID == serverID &&
				(target.ID == 0 || (model.ThreadAgent(item) == targetAgent && model.ThreadProfileID(item) == targetProfile))) {
				continue
			}
			filtered = append(filtered, item)
		}
		return filtered
	}
	if project == c.Cwd {
		filtered := withoutThread(c.Threads())
		c.SetThreads(filtered)
		if c.Active() == id {
			if len(filtered) > 0 {
				c.SelectThread(filtered[0])
			} else {
				c.NewThread()
			}
		}
	}
	if c.ProjectCache != nil && project != "" {
		c.ProjectCache[project] = withoutThread(c.ProjectCache[project])
	}
	if project != c.Cwd {
		c.updateForegroundPressure(c.Threads())
		if c.Revision != nil {
			c.SetRevision(c.Revision() + 1)
		}
	}
	threadlist.Persist(c.ProjectCache)
	c.RefreshProjectOrder()
}

func (c *Controller) ArchiveThread(t model.Thread) {
	if c.Remote != nil {
		c.forward("archive", t.ID)
		return
	}
	c.stopFollowUps(t)
	c.BackendOf(t).Archive(t)
}

func (c *Controller) DeleteThread(t model.Thread) {
	if c.Remote != nil {
		c.forward("delete", t.ID)
		return
	}
	c.stopFollowUps(t)
	c.stateCardThreadDeleted(t)
	c.endAgentUI(t, true)
	c.BackendOf(t).Delete(t)
}

func (c *Controller) removeProject(path string, deleteConfig bool) {
	path, _ = filepath.Abs(path)
	next := projectregistry.Remove(c.Projects(), path)
	c.SetProjects(next)
	projectregistry.SavePinnedProjects(projectregistry.PinnedPaths(next))
	delete(c.ProjectCache, path)
	threadlist.Persist(c.ProjectCache)
	if deleteConfig {
		integrations.ForgetProject(path)
	}
}

func (c *Controller) ArchiveProject(path string) {
	if c.Remote != nil {
		c.forward("archiveProject", svcproto.ProjectRequest{Path: path})
		return
	}
	for _, thread := range append([]model.Thread(nil), c.ProjectCache[path]...) {
		c.ArchiveThread(thread)
	}
	c.removeProject(path, false)
}

func (c *Controller) DeleteProject(path string) {
	if c.Remote != nil {
		c.forward("deleteProject", svcproto.ProjectRequest{Path: path})
		return
	}
	for _, thread := range append([]model.Thread(nil), c.ProjectCache[path]...) {
		c.DeleteThread(thread)
	}
	c.removeProject(path, true)
}

func (c *Controller) goBg(fn func()) {
	if c.Closed {
		return
	}
	c.bgWg.Add(1)
	go func() {
		defer c.bgWg.Done()
		fn()
	}()
}

func (c *Controller) Dispatch(f func()) {
	// Workers can post a result while the controller is closing. Read
	// Closed only on the controller's queue, where it is written.
	run := c.Run
	if run == nil {
		run = uiruntime.RunOnMain
	}
	run(func() {
		if !c.Closed {
			f()
		}
	})
}

func (c *Controller) NextID() int { c.Serial++; return c.Serial }

// Keep published IDs across launches: older phones subscribe by this number.
// Repair invalid/duplicate cache entries above the highest restored ID.
func (c *Controller) AssignCachedThreadIDs() {
	paths := make([]string, 0, len(c.ProjectCache))
	for path, threads := range c.ProjectCache {
		paths = append(paths, path)
		for _, t := range threads {
			c.Serial = max(c.Serial, t.ID)
		}
	}
	sort.Strings(paths)
	seen := map[int]bool{}
	for _, path := range paths {
		threads := c.ProjectCache[path]
		for i := range threads {
			if threads[i].ID <= 0 || seen[threads[i].ID] {
				threads[i].ID = c.NextID()
			}
			seen[threads[i].ID] = true
		}
		c.ProjectCache[path] = threads
	}
}

func (c *Controller) Current() model.Thread {
	for _, t := range c.Threads() {
		if t.ID == c.Active() {
			return t
		}
	}
	return model.Thread{Title: tr("New thread"), Project: filepath.Base(c.Cwd)}
}

func (c *Controller) ProjectBusy(path string) bool {
	threads := c.ProjectCache[path]
	if path == c.Cwd {
		threads = c.Threads()
	} else if c.Mirror != nil {
		return c.Mirror.ProjectBusy[path]
	}
	for _, t := range threads {
		if t.Busy && !t.Loading {
			return true
		}
	}
	return false
}

func (c *Controller) applyThreadUpdate(path string, active bool, src []model.Thread, idx int, fn func(*model.Thread)) {
	items := append([]model.Thread(nil), src...)
	old := items[idx]
	before := threadlist.MetaOf(old)
	items[idx].Messages = append([]model.Message(nil), old.Messages...)
	items[idx].Tasks = append([]model.ThreadTask(nil), old.Tasks...)
	fn(&items[idx])
	next := &items[idx]
	if next.ServerID != "" {
		next.PendingBranch = nil
	}
	if next.ExecutionID != "" && len(next.Messages) >= len(old.Messages) {
		for j := len(old.Messages); j < len(next.Messages); j++ {
			if next.Messages[j].ExecutionID == "" {
				next.Messages[j].ExecutionID = next.ExecutionID
			}
		}
	}
	if next.Automation != "" && !next.AutomationUserReply {
		// Live input and Miya's saved messages retain senders. A native
		// history without them can make every automated prompt look human.
		knownSenders := old.HistoryLoaded && !old.Loading
		for j := len(old.Messages); j < len(next.Messages); j++ {
			m := next.Messages[j]
			if m.From != nil && m.From.Kind == model.SourceAutomation {
				knownSenders = true
			}
			if knownSenders && m.ExecutionID == "" && msgfmt.IsUserPrompt(m) {
				next.AutomationUserReply = true
				break
			}
		}
	}
	if !next.Busy {
		next.RunKey = ""
	} else if !old.Busy || old.RunKey == "" || (old.TurnID != "" && next.TurnID != "" && old.TurnID != next.TurnID) {
		next.RunKey = textutil.NewID()
	}
	if len(next.Queue) == 0 {
		next.QueueSeparate, next.QueueHeld = false, false
	} else if old.Busy && !next.Busy && next.QueueSeparate && next.Status != "" {
		next.QueueHeld = true
	}
	next.LiveOperation = msgfmt.LiveOperation(*next)
	notification.UpdateCompletionBody(old, next)
	if old.ServerID != next.ServerID && old.ServerID != "" {
		c.stopFollowUps(old)
		c.rememberForkedReference(old, path)
	}
	if old.Busy && !next.Busy || !old.StopRequested && next.StopRequested || old.ServerID != next.ServerID {
		c.endAgentUI(old, false)
	}
	c.stateCardThreadUpdated(old, *next)
	if active {
		c.SetThreads(items)
		if c.ProjectCache != nil && c.Cwd != "" {
			c.ProjectCache[c.Cwd] = append([]model.Thread(nil), items...)
		}
	} else {
		c.ProjectCache[path] = items
		if old.Busy != next.Busy {
			c.updateForegroundPressure(c.Threads())
		}
		c.RecordDesktopCompletion(old, *next)
	}
	// Streamed text changes no metadata: reorder and write the sidebar's
	// cache only when what it keeps changed, not for every delta.
	if threadlist.MetaOf(*next) != before {
		c.RefreshProjectOrder()
		threadlist.Persist(c.ProjectCache)
	}
	c.stateChanged()
	if !active && next.Automation == "" && !c.isBotDelegatedCompletion(old, *next) {
		if n, ok := notification.Completion(old, *next); ok {
			c.deliverNotice(n, "completion")
		}
	}
	if old.Busy && !next.Busy && len(next.Queue) > 0 {
		done := next.ID
		c.Dispatch(func() { c.drainQueue(done) })
	}
	c.idleCompactionOnThreadUpdate(old, *next)
	c.checkpointOnThreadUpdate(old, *next, path)
	c.autoResumeOnThreadUpdate(old, *next, path)
	c.botOnThreadUpdate(old, *next, path)
	c.trackedThreadOnUpdate(old, *next, path)
	if active && len(c.Handoffs) > 0 {
		c.refreshHandoffs(next.ID)
	}
}

func (c *Controller) Update(id int, fn func(*model.Thread)) {
	cur := c.Threads()
	for i := range cur {
		if cur[i].ID == id {
			c.applyThreadUpdate(c.Cwd, true, cur, i, fn)
			return
		}
	}
	// Background projects retain live sessions and must receive stream and
	// asynchronous request results even while another project is selected.
	for path, cached := range c.ProjectCache {
		if path == c.Cwd {
			continue
		}
		for i := range cached {
			if cached[i].ID == id {
				c.applyThreadUpdate(path, false, cached, i, fn)
				return
			}
		}
	}
}

func (c *Controller) RefreshProjectOrder() {
	if c.Projects == nil || c.SetProjects == nil {
		return
	}
	orig := c.Projects()
	projects := append([]projectmodel.Project(nil), orig...)
	latest := make(map[string]int64, len(projects))
	for _, p := range projects {
		var result int64
		for _, t := range c.ProjectCache[p.Path] {
			if t.LastActivityAt > result {
				result = t.LastActivityAt
			}
		}
		latest[p.Path] = result
	}
	projects = projectregistry.SortPreservingPinned(projects, func(a, b projectmodel.Project) bool {
		return latest[a.Path] > latest[b.Path]
	})
	for i, project := range projects {
		if project != orig[i] {
			c.SetProjects(projects)
			return
		}
	}
}

func (c *Controller) Connect() {
	c.ConnectProfile(c.DefaultProfileID(catalog.Codex))
}

func (c *Controller) loadThreadList(ctx context.Context, client *codex.Client, cwd string, generation int) {
	projectPaths := []string{cwd}
	for _, project := range c.Projects() {
		if project.Path != "" && project.Path != cwd {
			projectPaths = append(projectPaths, project.Path)
		}
	}
	watchdog := time.AfterFunc(20*time.Second, func() {
		c.Dispatch(func() {
			if c.Client == client && c.connectionID == generation && c.Cwd == cwd && c.HistoryStatus() == "Loading conversations…" {
				c.SetHistoryStatus("History request timed out. Reconnect to retry.")
			}
		})
	})

	type result struct {
		cwd  string
		data []codex.Thread
		err  error
	}
	var received int
	apply := func(result result) {
		if result.cwd == cwd {
			watchdog.Stop()
		}
		c.Dispatch(func() {
			if c.Client != client || c.connectionID != generation {
				return
			}
			received++
			if c.ProjectCache == nil {
				c.ProjectCache = make(map[string][]model.Thread)
			}

			// Merge this project as soon as its own request completes. The active
			// project is published immediately; slower projects append later.
			projectPath, _ := filepath.Abs(result.cwd)
			items := c.ProjectCache[projectPath]
			if projectPath == c.Cwd {
				items = append([]model.Thread(nil), c.Threads()...)
				for _, local := range c.ProjectCache[projectPath] {
					found := false
					for _, item := range items {
						if item.ID == local.ID || (item.ServerID != "" && item.ServerID == local.ServerID) {
							found = true
							break
						}
					}
					if !found {
						items = append(items, local)
					}
				}
			}
			for _, remote := range result.data {
				found := false
				for i := range items {
					if model.ThreadAgent(items[i]) == appmodel.AgentCodex && items[i].ServerID == remote.ID {
						found = true
						items[i].Title = msgfmt.ConversationTitle(remote.Name, remote.Preview, items[i].Title)
						items[i].Age = time.Unix(remote.UpdatedAt, 0).Format("Jan 2")
						if !items[i].Busy {
							items[i].LastActivityAt = max(items[i].LastActivityAt, remote.UpdatedAt*1000)
						}
						break
					}
				}
				if !found {
					items = append(items, model.Thread{ID: c.NextID(), ServerID: remote.ID, Title: msgfmt.ConversationTitle(remote.Name, remote.Preview, ""), Project: filepath.Base(projectPath), Age: time.Unix(remote.UpdatedAt, 0).Format("Jan 2"), LastActivityAt: remote.UpdatedAt * 1000})
				}
			}
			if len(items) > maxVisibleThreads {
				items = items[:maxVisibleThreads]
			}
			c.ProjectCache[projectPath] = append([]model.Thread(nil), items...)
			if projectPath == c.Cwd {
				c.SetThreads(items)
				if result.err != nil && len(items) == 0 {
					c.SetHistoryStatus("History unavailable: " + result.err.Error())
				} else {
					c.SetHistoryStatus("")
				}
			}
			if received == len(projectPaths) {
				c.RefreshProjectOrder()
			}
			threadlist.Persist(c.ProjectCache)
		})
	}

	sem := make(chan struct{}, 4)
	for _, projectPath := range projectPaths {
		go func() {
			info, err := os.Stat(projectPath)
			if err != nil {
				apply(result{cwd: projectPath, err: err})
				return
			}
			if !info.IsDir() {
				apply(result{cwd: projectPath, err: fmt.Errorf("workspace is not a directory: %s", projectPath)})
				return
			}
			sem <- struct{}{}
			defer func() { <-sem }()
			callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			var history struct {
				Data []codex.Thread `json:"data"`
			}
			err = client.Call(callCtx, "thread/list", map[string]any{
				"cwd": projectPath, "limit": threadPageSize, "sortKey": "updated_at",
				"modelProviders": []string{}, "sourceKinds": []string{"cli", "vscode", "exec", "appServer", "unknown"},
			}, &history)
			if len(history.Data) > threadPageSize {
				history.Data = history.Data[:threadPageSize]
			}
			apply(result{cwd: projectPath, data: history.Data, err: err})
		}()
	}
	go func() {
		<-ctx.Done()
		watchdog.Stop()
	}()
}

// changeWorkspace changes the selected project while keeping Codex sessions
// alive on the shared app-server. The native directory picker validates that
// the user selected a directory, but keep this check here as well because the
// controller is also used by tests and other callers.
func (c *Controller) ChangeWorkspace(path string) error {
	if c.Remote != nil {
		return c.remoteWorkspace(path)
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("workspace path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("workspace is not a directory: %s", abs)
	}
	if abs == c.Cwd {
		return nil
	}

	c.saveDraftAttachments()
	c.SetAttachments(nil)
	if c.ProjectCache == nil {
		c.ProjectCache = make(map[string][]model.Thread)
	}
	cached := append([]model.Thread(nil), c.Threads()...)
	for i := range cached {
		// A running conversation goes on in the background, as Codex's do;
		// its frames follow it to the project it stays in.
		if cached[i].AgentDevice.ID != "" || cached[i].Busy || c.ClaudeRuns[cached[i].ID] != nil {
			continue
		}
		if model.ThreadAgent(cached[i]) != appmodel.AgentCodex {
			c.BackendOf(cached[i]).Suspend(cached[i])
			cached[i].Loaded = false
			cached[i].Loading = false
			cached[i].Busy = false
			cached[i].TurnID = ""
		}
	}
	c.ProjectCache[c.Cwd] = cached
	c.Cwd = abs
	if !c.isInternalWorkspace(abs) {
		prefs.Save(lastWorkspaceKey, abs)
	}
	c.rememberProject(abs)
	cachedThreads := append([]model.Thread(nil), c.ProjectCache[abs]...)
	c.SetThreads(cachedThreads)
	if len(cachedThreads) > 0 {
		c.SetHistoryStatus("")
	} else {
		c.SetHistoryStatus("Loading conversations…")
	}
	c.SetActive(0)
	c.SetDraft("")
	refreshed := false
	for _, rt := range c.codexRuntimes().All() {
		if rt.Ready && rt.Client != nil {
			c.loadThreadListForProfile(rt.ProfileID, c.parentContext(), rt.Client, abs, rt.Generation)
			refreshed = true
		}
	}
	if !refreshed && c.Ready != nil && c.Ready() && c.Client != nil {
		c.loadThreadList(c.Ctx, c.Client, abs, c.connectionID)
	}
	c.discoverAll()
	return nil
}

func (c *Controller) SelectModel(value string) {
	if c.Remote != nil {
		c.SetModel(value)
		c.forward("model", value)
		return
	}
	c.SetModel(value)
	c.SetEffort("")
	for _, m := range c.Models() {
		if m.Model == value {
			c.SetEffort(SavedCodexEffort(m))
			return
		}
	}
}

func (c *Controller) NewThread() {
	c.clearPairedDraft()
	c.saveDraftAttachments()
	if c.SetDraftPermission != nil {
		c.SetDraftPermission("")
	}
	c.SetActive(0)
	c.SetDraft("")
	c.SetAttachments(nil)
}

func (c *Controller) RememberDraft(value string) {
	c.SetDraft(value)
	if c.Remote != nil {
		if c.Active() != 0 {
			if c.Mirror != nil {
				if c.Mirror.Drafts == nil {
					c.Mirror.Drafts = map[int]string{}
				}
				c.Mirror.Drafts[c.Active()] = value
			}
			c.forward("draft", svcproto.ThreadValue{Thread: c.Active(), Value: value})
		}
		return
	}
	c.Update(c.Active(), func(t *model.Thread) { t.Draft = value })
}

func (c *Controller) AddAttachments(paths []string) {
	items := append([]string(nil), c.Attachments()...)
	seen := make(map[string]bool, len(items))
	for _, path := range items {
		seen[path] = true
	}
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path != "" && !seen[path] {
			items = append(items, path)
			seen[path] = true
		}
	}
	c.SetAttachments(items)
}

func (c *Controller) RemoveAttachment(path string) {
	items := make([]string, 0, len(c.Attachments()))
	for _, item := range c.Attachments() {
		if item != path {
			items = append(items, item)
		}
	}
	c.SetAttachments(items)
}

func (c *Controller) AttachmentInputs(paths []string) []map[string]any {
	inputs := make([]map[string]any, 0, len(paths))
	for _, path := range paths {
		if strings.HasPrefix(mime.TypeByExtension(filepath.Ext(path)), "image/") {
			inputs = append(inputs, map[string]any{"type": "localImage", "path": path})
			continue
		}
		inputs = append(inputs, map[string]any{"type": "text", "text": "Attached file: " + path, "text_elements": []any{}})
	}
	return inputs
}

// Keep attachments across conversation switches without copying paths to
// the service or another window. A deleted thread has no draft to save.
func (c *Controller) saveDraftAttachments() {
	id := c.Active()
	if id == 0 || len(c.Attachments()) == 0 {
		return
	}
	if c.ThreadWithID(id).ID == 0 {
		// The window can already own a fork's draft while the service
		// still has its first thread snapshot in flight.
		if c.Mirror == nil {
			return
		}
		if _, pending := c.Mirror.Drafts[id]; !pending {
			return
		}
	}
	if c.draftAttachments == nil {
		c.draftAttachments = make(map[int][]string)
	}
	c.draftAttachments[id] = c.Attachments()
}

func (c *Controller) SelectThread(t model.Thread) {
	c.clearPairedDraft()
	c.saveDraftAttachments()
	// Viewing history does not count as conversation activity.
	if latest := c.ThreadWithID(t.ID); latest.ID != 0 {
		t = latest
	}
	c.SetActive(t.ID)
	draft := t.Draft
	if c.Mirror != nil {
		if local, ok := c.Mirror.Drafts[t.ID]; ok {
			draft = local
		}
	}
	c.SetDraft(draft)
	c.SetAttachments(c.draftAttachments[t.ID])
	delete(c.draftAttachments, t.ID)
	if c.Remote != nil {
		c.forward("open", t.ID)
		return
	}
	c.BackendOf(t).Open(t)
}

// resume continues a Codex thread, then submits after, when given.
func (c *Controller) Resume(t model.Thread, after *model.SendRequest) {
	if c.Remote != nil {
		c.forward("resume", t.ID)
		return
	}
	if t.AgentDevice.ID != "" {
		c.openPaired(t)
		return
	}
	c.codexAdapterFor(model.ThreadProfileID(t)).Resume(t, after)
}

func (c *Controller) HistoryMessages(remote codex.Thread) []model.Message {
	out := codexprojection.HistoryMessages(remote)
	for i := range out {
		out[i].ID = c.NextID()
	}
	return out
}

// send submits the window's draft in its open conversation.
func (c *Controller) Send() { c.SendDraft(false) }

// sendDraft submits the window's draft; in a running turn it steers the
// turn, or waits in the queue when steer is false.
func (c *Controller) SendDraft(steer bool) int {
	agent := c.CurrentAgent()
	if agent == "" {
		return 0
	}
	cur := c.Current()
	// A just-created branch can be selected before the service publishes
	// its metadata. Never submit that draft as a new, unrelated thread.
	if cur.ID == 0 && c.Active() != 0 {
		return 0
	}
	controls := c.CurrentAgentControls()
	profileID := c.CurrentProfileID()
	req := model.SendRequest{Steer: steer, ThreadID: cur.ID, Text: c.Draft(), Attachments: append([]string(nil), c.Attachments()...), Agent: agent, ProfileID: profileID, Model: controls.Model(), Effort: controls.Effort(), Policy: c.CurrentPermissionPolicy()}
	c.bindPairedRequest(&req)
	id := c.Submit(req)
	if id != 0 {
		c.clearPairedDraft()
		c.ClearThreadSwitch()
		c.SetActive(id)
		c.RememberDraft("")
		c.SetAttachments(nil)
	}
	return id
}

// SendPrompt submits an interactive prompt (such as an OpenUI @ToAssistant button)
// to the active conversation without modifying or clearing the composer's draft or attachments.
func (c *Controller) SendPrompt(text string) int {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0
	}
	agent := c.CurrentAgent()
	if agent == "" {
		return 0
	}
	cur := c.Current()
	if cur.ReadOnly || cur.Loading || (cur.ID == 0 && c.Active() != 0) {
		return 0
	}
	controls := c.CurrentAgentControls()
	req := model.SendRequest{
		ThreadID:  cur.ID,
		Text:      text,
		Agent:     agent,
		ProfileID: c.CurrentProfileID(),
		Model:     controls.Model(),
		Effort:    controls.Effort(),
		Policy:    c.CurrentPermissionPolicy(),
	}
	c.bindPairedRequest(&req)
	id := c.Submit(req)
	if id != 0 {
		c.clearPairedDraft()
		c.ClearThreadSwitch()
		c.SetActive(id)
	}
	return id
}

func (c *Controller) Stop() { c.StopThread(c.Current().ID) }

// Compare before touching follow-ups, delegation or the adapter.
func (c *Controller) stopRun(id int, key string) {
	if key != "" && c.ThreadWithID(id).RunKey == key {
		c.StopThread(id)
	}
}

func (c *Controller) StopThread(id int) {
	if c.Remote != nil {
		if c.TurnControls {
			c.forward("stopRun", svcproto.ThreadValue{Thread: id, Value: c.ThreadWithID(id).RunKey})
			return
		}
		c.forward("stop", id)
		return
	}
	t := c.ThreadWithID(id)
	// In a Bot chat the stop button belongs to this generation only. In
	// particular a stale stop must never change the owner's receive choice.
	// Other workspaces retain their explicit stop-and-hold semantics.
	_, botChat := c.BotForPath(c.ThreadWorkspace(id))
	if !botChat {
		c.stopFollowUps(t)
	}
	if !t.Busy && c.ClaudeRuns[t.ID] == nil {
		return
	}
	if !botChat && c.Collaboration != nil {
		ref := c.ThreadRef(t).URL()
		if ref != "" && c.Collaboration.HasLiveDelegation(ref) {
			c.Collaboration.SetReceivingPaused(ref, true)
		}
	}
	c.Update(t.ID, func(t *model.Thread) { t.StopRequested = true; t.Status = "Stopping…" })
	c.BackendOf(t).Stop(t)
}

func (c *Controller) permissionForThread(t model.Thread) string {
	if t.PermissionPolicy != "" {
		return agentpolicy.Normalize(t.PermissionPolicy)
	}
	return c.SelectedPermissionPolicy()
}

func (c *Controller) CurrentPermissionPolicy() string {
	if c.CurrentAgentDevice().ID != "" {
		return "on-request"
	}
	t := c.Current()
	if t.ID == 0 && c.DraftPermission != nil && c.DraftPermission() != "" {
		return agentpolicy.Normalize(c.DraftPermission())
	}
	return c.permissionForThread(t)
}

func (c *Controller) SetCurrentPermissionPolicy(policy string) {
	if c.CurrentAgentDevice().ID != "" {
		return
	}
	policy = agentpolicy.Normalize(policy)
	if c.Current().ID == 0 {
		if c.SetDraftPermission != nil {
			c.SetDraftPermission(policy)
		}
		return
	}
	if c.Remote != nil {
		c.forward("threadPolicy", svcproto.ThreadValue{Thread: c.Active(), Value: policy})
		return
	}
	c.Update(c.Active(), func(t *model.Thread) { t.PermissionPolicy = policy })
}

// onMain runs f on the main thread and waits for it.
func (c *Controller) onMain(f func() (any, error)) (any, error) {
	type result struct {
		v   any
		err error
	}
	done := make(chan result, 1)
	c.Dispatch(func() {
		v, err := f()
		done <- result{v, err}
	})
	select {
	case r := <-done:
		return r.v, r.err
	case <-time.After(30 * time.Second):
		return nil, errors.New("Miya is not responding")
	}
}
