package nsui

import (
	"context"
	"runtime"
	"sync"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"miya/internal/agent"
	"miya/internal/agent/cliupdate"
	"miya/internal/agent/login"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/agent/quota"
	"miya/internal/appmodel"
	"miya/internal/automation"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	"miya/internal/memory/manager"
	"miya/internal/nswidgets"
	"miya/internal/prefs"
	projectaccess "miya/internal/project/access"
	"miya/internal/runtime/tracker"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
	"miya/internal/translate"
	"miya/internal/uiruntime"
)

// Host is what the NSGo desktop needs of a window's controller.
type Host interface {
	requestsHost
	AddAttachments(paths []string)
	RemoveAttachment(path string)
	BackendReady() bool
	CurrentAgent() string
	CurrentAgentControls() agent.Controls
	AgentSpeedBadge(agent string) string
	CurrentPermissionPolicy() string
	SetCurrentPermissionPolicy(policy string)
	Resume(t model.Thread, after *model.SendRequest)
	RemoveQueued(threadID int, queuedID int)
	ResumeQueue(id int)
	SteerQueued(threadID int, queuedID int)
	CanRewind(t model.Thread, m model.Message) bool
	Rewind(threadID int, messageID int, text string)
	PrefetchReference(ref model.ThreadRef)
	ThreadRefProjects() []model.ProjectSnapshot
	SavedReferenceTitle(ref model.ThreadRef) (string, bool)
	RunThreadCommand(command string) string
	TaskAction(threadID int, taskID string, action string) string
	PrepareTaskAction(threadID int, taskID string, action string) any
	TaskWaitingApproval(t model.Thread) bool
	CollaborationCapabilities() *model.CollaborationStatus
	CollaborationUserOp(r appmodel.CollaborationRequest) (any, error)
	AutomationOp(op string, r automation.Request) (any, error)
	EnabledAgents() []string
	ThreadWithID(id int) model.Thread
	State() *appmodel.WindowState
	Current() model.Thread
	SelectThread(t model.Thread)
	RetryResponse(req appmodel.RetryRequest) error
	RememberDraft(value string)
	SendDraft(steer bool) int
	Stop()
	NewThread()
	EnsurePhoneHost()
	AgentSettings() []agent.Setting
	Agents() []agent.Availability
	SetAgentEnabled(id string, on bool)
	RecheckAgents()
	EnsureAgentUpdates()
	AgentUpdates() map[string]cliupdate.Info
	AgentUpdateBusy() bool
	UpgradeAgent(string)
	AgentEnvironment() cliupdate.Environment
	SetAgentEnvironment(string)
	ProviderViews() []provider.View
	ProviderUse() map[string]string
	SaveProvider(provider.Edit) error
	DeleteProvider(string) error
	EnableProvider(agent, id string, on bool) error
	ProviderModelsFetch(provider.Edit) func(context.Context) ([]string, error)
	SelectedPermissionPolicy() string
	RefreshAccount()
	AccountLoginTarget() func(login.Request) (login.State, error)
	RemoteHost() bool
	AskAccountReset()
	CancelAccountReset()
	ConfirmAccountReset()
	PhoneControls() (st svcproto.PhoneStatus, act func(string), ok bool)
	AllThreads() []model.Thread
	ThreadRef(model.Thread) model.ThreadRef
	ThreadWorkspace(id int) string
	ChangeWorkspace(path string) error
	Memories() *manager.Manager
	Connect()
	ProjectBusy(path string) bool
	RenameProject(path string, name string)
	ArchiveProject(path string)
	DeleteProject(path string)
	ArchiveThread(t model.Thread)
	DeleteThread(t model.Thread)
	DesktopThreadUnread(t model.Thread) bool
	WaitingThreads() appmodel.Waiting
	BotViews() []bot.View
	BotForPath(path string) (bot.Bot, bool)
	CreateBot(bot.CreateInput) (bot.View, error)
	UpdateBot(bot.UpdateInput) (bot.View, error)
	BotDetail(id string) (bot.Detail, error)
	SaveBotFiles(bot.FilesUpdate) (bot.Detail, error)
	UndoBotMemory(id string) (bot.Detail, error)
	ResetBotChat(id string) error
	DeleteBot(id string, removeFiles bool) error
	OpenBot(id string, fresh bool) error
	ConfigureBotLookAround(bot.LookAroundUpdate) (bot.Detail, error)
	RunBotLookAroundNow(id string) error
	TidyBotMemory(id string) (bot.Detail, bot.TidyResult, error)
	SaveBotChannel(bot.ChannelSaveInput) (bot.Detail, error)
	DeleteBotChannel(botID, channelID string) (bot.Detail, error)
	ReadDesktopThread(t model.Thread)
	MirroredHistory(id int) bool
	WorkspaceFiles() projectaccess.Files
	ReadRuntime(ctx context.Context, ref model.ThreadRef, project string) (tracker.ConversationRuntime, error)
	Runtimes() *tracker.Manager
	Translate(translate.Request) (string, error)
	TranslationLookup([]string) (map[string]string, error)
	ProfileViews() []profile.View
	ProfileDefaults() map[string]string
	ProfileStoreError() string
	SaveProfile(profile.Edit) (profile.View, error)
	ArchiveProfile(profileID string, archived bool) error
	SetProfileProvider(profileID, providerID string, on bool) error
	ProfileUsage(profileID string) profile.Usage
	CurrentProfileID() string
	SelectProfile(profileID string)
	SelectThreadAgent(agentID string)
	SelectThreadProfile(string)
	SetDefaultProfile(agentID, profileID string) error
	SetProfileEnabled(profileID string, enabled bool) error
	DeleteProfile(profileID string) error
	MemoryProfileID() string
	SetMemoryProfileID(profileID string)
	AgentModels(string) []agent.ModelOption
	AvailableAgents() []string
	ProviderError() string
	CanEditInBranch(t model.Thread, m model.Message) bool
	EditInBranch(threadID, messageID int, text string) (int, error)
	ForkThread(threadID, messageID int) (int, error)
	AskAside(threadID int, question string) (int, error)
	RestorePreviewFetch(threadID, messageID int) func() svcproto.RestorePreview
	RewindWithRestore(threadID, messageID int, text string, restoreFiles bool)
	SetPanelHandler(func(svcproto.PanelRequest) svcproto.PanelResult)
	Dispatch(f func())
	SendPrompt(text string) int
	ApprovalDetail(a interaction.Request) string
	WaitingVersion(t model.Thread) int64
	DismissWaiting(t model.Thread, version int64)
	BotModelChoices(agentID, profileID string) ([]string, []string)
	SetQueueSeparate(id, head int, separate bool)
	SetTranslationSettings(s translate.Settings)
	SetProjectIconsShown(bool)
}

// Environment supplies controller creation at the executable's composition
// root.
type Environment struct {
	Quotas    func() *quota.Service
	NewWindow func() Host
	// NewLocal and NewMirror make the controllers of other workspaces:
	// one running conversations itself, one mirroring a service.
	NewLocal        func() Host
	NewMirror       func() MirrorHost
	LocalConnection func() (*svcclient.Client, svcproto.State, error)
}

// MirrorHost is a controller mirroring a background service.
type MirrorHost interface {
	Host
	ConfigureMirror(remote bool, reconnect func() (*svcclient.Client, svcproto.State, error))
	AttachService(cl *svcclient.Client, st svcproto.State)
}

var environment Environment

func ConfigureEnvironment(e Environment) { environment = e }

// DesktopMain runs the desktop app on NSGo until it quits.
func DesktopMain() {
	nsgo.Run(appMain,
		nsgo.WindowSize(1180, 820),
		nsgo.WindowConstraints(core.WindowConstraints{MinWidth: 780, MinHeight: 580}),
	)
}

// appMain runs once in the app's scope: it bridges the controller to the
// engine, then opens the main window.
func appMain(cx *core.Scope) {
	b := installBridge(cx)
	cx.SetTheme(nswidgets.Theme())
	installPlatformServices(cx)
	restoreChromeCookieSync(cx)
	sampleIdle(cx)
	c := environment.NewWindow()
	// With the background service running, the service serves phones: a
	// window only mirrors the current project.
	c.EnsurePhoneHost()
	store, err := workspaces.Load()
	hub := newWorkspaceHub(cx, c, store, err)
	// Switching workspace shows that workspace's controller in a new shell.
	// The saved language, else the system's; the whole window rebuilds when
	// it changes, as its labels are read while views build.
	cx.SetLocale(prefs.NormalizeInterfaceLanguage(prefs.Load("interfaceLanguage")))
	nsgo.SetMainView(cx, func(cx *core.Scope) core.Node {
		return core.Dynamic(func(cx *core.Scope) core.Node {
			interfaceLanguage(cx)
			return core.Dynamic(func(cx *core.Scope) core.Node {
				h := hub.active.Get()
				usageKey.Provide(cx, hub.usage)
				return root(cx, h, workspaceSelector(cx, hub))
			})
		})
	})
	w := desktop.MainWindow(cx)
	b.setWindow(w)
	// On macOS the app outlives its window, as Mac apps do: closing hides it,
	// keeping the usage tray and the controllers alive, and the Dock shows it
	// again. Elsewhere nothing would bring a hidden window back, so closing
	// it quits.
	if runtime.GOOS == "darwin" {
		w.OnClosing(cx, func(close *desktop.WindowClosing) { close.Cancel(); w.Hide() })
	}
}

// installPlatformServices gives the controller NSGo's notifications. Idle
// time is left unset, so the user counts as present, until Miya reads it
// from the system itself.
func installPlatformServices(cx *core.Scope) {
	var mu sync.Mutex
	clicks := map[string]func(){}
	cx.OnNotificationPress(func(id string) {
		mu.Lock()
		f := clicks[id]
		delete(clicks, id)
		mu.Unlock()
		if f != nil {
			f()
		}
	})
	uiruntime.ShowNotice = func(n uiruntime.Notice) error {
		if n.OnClick != nil {
			mu.Lock()
			clicks[n.ID] = n.OnClick
			mu.Unlock()
		}
		return cx.ShowNotification(core.Notification{ID: n.ID, Title: n.Title, Body: n.Body}, nil)
	}
}
