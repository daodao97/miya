package desktopui

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"miya/internal/appmodel"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	conversation "miya/internal/chat/view"
	"miya/internal/interaction"
	"miya/internal/prefs"
	projectmodel "miya/internal/project/model"
	svcproto "miya/internal/service/protocol"
	"miya/internal/textutil"
	"miya/internal/translate"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
	"miya/locales"
)

// chatApp holds what only the interface needs; conversations, connections
// and settings stay in the controller.
type App struct {
	C Host
	*conversation.View

	Sidebar         bool
	sidebarWidth    float32
	compactPanels   *ui.Memo[bool]
	Section         string // empty in chat, otherwise the page title
	modelOpen       bool
	effortOpen      bool
	agentOpen       bool
	agentDevice     agentDeviceMenu
	sharingScope    string
	profileOpen     bool
	permissionsOpen bool
	projectMenuOpen bool
	Notice          string
	noticeText      string
	noticeAt        time.Time
	focusComposer   bool
	ShortcutsOpen   bool
	Switcher        conversationSwitcher
	CommandPalette  desktopCommandPalette

	Workspace, ProjectName, ProjectPath string
	ExpandedProject                     string
	RecentCollapsed                     bool
	OtherProjectsExpanded               bool
	ProjectDialog                       bool
	ProjectError                        string
	projectBrowse                       bool
	projectBrowseLoading                bool
	projectDirectories                  []svcproto.HostEntry
	threadListExpanded                  map[string]bool
	automationRunsShown                 map[string]bool // projects whose settled automation runs are listed
	projectIcons                        map[string]*projectIconEntry
	showProjectIcons                    bool
	desktopReadIntent                   appmodel.DesktopRead // a completed result the user chose to view
	desktopReadPainted                  appmodel.DesktopRead

	answers          map[string]*interaction.QuestionDraft // question answers, by approval ID
	forms            map[string]map[string]string          // MCP form field values, by approval ID
	formErrors       map[string]string
	SettingsTab      int
	extensions       extensionState
	settingDrafts    map[string]string
	providerEdit     providerEditor
	providerRowErr   string
	profileEdit      profileEditor
	profileActionErr string
	ServiceRestart   ServiceRestartUI
	remoteControl    *remoteControlUI
	MiyaUpdate       MiyaUpdateUI
	WorkspaceHub     *DesktopWorkspaces

	// appearance is "", "light" or "dark"; dark and themed the palette applied.
	Appearance      string
	Dark, themed    bool
	appliedFontSize float32

	editSession *ui.Signal[*messageEdit]
	EditText    string

	Complete           completion
	recall             promptRecall
	Memories           MemoryUI
	MemoryNotes        map[string]*MemoryNoticeUI
	MemoryRevisionSeen uint64
	Bots               botsUI
	Autos              automationsUI
	NotifPolicy        notificationPolicyUI
	Webhook            webhookUI
	Collaborations     widgets.CollaborationUI
	account            accountView
	Usage              *DesktopUsage
	UsageStats         *usageStatsUI
	openWindow         func()
	quitting           bool

	panel       *panelState
	panelWidth  float32
	nextSurface int
	repoStatus  repoStatusState

	panes                *PaneLayout
	paneTreeRev          *ui.Signal[uint64]
	draggingPaneID       *ui.Signal[int]
	paneResizing         *ui.Signal[bool]
	dismissedDelegations map[int]map[int]bool // parentThreadID -> dismissed workerThreadIDs

	terminalInput terminalInputSession

	chromeCookieSyncNote string
	chromeProfiles       []chromeProfileOption
	chromeDefaultProfile string
	chromeProfilesLoaded bool
	panelNamespace       string

	rev *ui.Signal[uint64]
}

// Bump notifies reactive views bound to App's mutable UI fields.
func (app *App) Bump() {
	if app == nil {
		return
	}
	app.revSignal().Update(func(v uint64) uint64 { return v + 1 })
}

// Refresh notifies reactive views after external or test mutations of App fields.
func (app *App) Refresh() { app.Bump() }

func (app *App) revSignal() *ui.Signal[uint64] {
	if app.rev == nil {
		app.rev = ui.NewSignal[uint64](0)
	}
	return app.rev
}

func (app *App) ensureSignals() {
	app.revSignal()
	app.ensurePanes()
}

// track subscribes the current reactive scope to App UI revisions and, when
// attached, controller state revisions.
func (app *App) track() {
	app.revSignal().Get()
	if app.C != nil && app.C.State() != nil && app.C.State().Revision != nil {
		app.C.State().Revision()
	}
}

func (app *App) setNotice(msg string) {
	app.Notice = msg
	app.Bump()
}

// boundBool creates a *ui.Signal[bool] synchronized bidirectionally with plain
// bool storage on App. Call in a component body (never inside a binding).
func (app *App) boundBool(read func() bool, write func(bool)) *ui.Signal[bool] {
	sig := ui.NewSignal(read())
	ui.Watch(func() bool {
		app.revSignal().Get()
		return read()
	}, func(v, _ bool) {
		if sig.Peek() != v {
			sig.Set(v)
		}
	})
	ui.Watch(sig.Get, func(v, _ bool) {
		if read() != v {
			write(v)
			app.Bump()
		}
	})
	return sig
}

func newChatApp() *App {
	c := environment.NewWindow()
	app := NewChatAppWithController(c)
	app.EnsureDesktopWorkspaces()
	return app
}

func NewChatAppWithController(c Host) *App {
	app := &App{
		C:                   c,
		View:                conversation.NewConversationView(c),
		Sidebar:             true,
		sidebarWidth:        260,
		Workspace:           c.State().Cwd,
		ProjectName:         filepath.Base(c.State().Cwd),
		ProjectPath:         c.State().Cwd,
		ExpandedProject:     c.State().Cwd,
		threadListExpanded:  map[string]bool{},
		automationRunsShown: map[string]bool{},
		answers:             map[string]*interaction.QuestionDraft{},
		forms:               map[string]map[string]string{},
		formErrors:          map[string]string{},
		settingDrafts:       map[string]string{},
		Appearance:          prefs.NormalizeAppearance(prefs.Load("appearance")),
		showProjectIcons:    prefs.ProjectIconsShown(),
		rev:                 ui.NewSignal[uint64](0),
	}
	widgets.SyncDesktopMessageFontSize()
	app.Pages = app.agentPages()
	c.SetPanelHandler(app.handlePanelRequest)
	app.ResolveTitle = app.desktopReferenceTitle
	app.OnRetry = func(req appmodel.RetryRequest) {
		if err := c.RetryResponse(req); err != nil {
			app.setNotice(err.Error())
		}
	}
	app.OnPrompt = func(text string) {
		if id := c.SendPrompt(text); id != 0 {
			app.ListFor(id).ScrollToEnd()
			app.Bump()
		}
	}
	app.OnHandoff = app.HandoffToNewThread
	app.DesktopAccessory = app.collaborationToggle
	app.UserGroup = app.userGroupView
	app.OnCloseFind = func() {
		app.focusComposer = true
		app.Bump()
	}
	app.View.IMName = func() string {
		app.track()
		b, _ := app.chatBot()
		return b.Name
	}
	app.View.IMAvatar = func(name string) (string, bool) {
		app.track()
		for _, v := range app.C.BotViews() {
			if strings.EqualFold(v.Name, name) {
				return v.Avatar, v.Builtin
			}
		}
		return "", false
	}
	app.MemoryNotice = app.memoryNoticeView
	app.PasteAttachments = app.pasteAttachmentsData
	app.SetNotice = app.setNotice
	app.LookupTranslations = func(keys []string, done func(map[string]string)) bool {
		go func() {
			found, err := c.TranslationLookup(keys)
			if err == nil && len(found) > 0 {
				c.Dispatch(func() { done(found) })
			}
		}()
		return true
	}
	app.TranslationRevision = func() uint64 { return c.State().TranslationRevision }
	app.TranslatingElsewhere = func(key string) bool { return slices.Contains(c.State().Translating, key) }
	app.Translate = func(t model.Thread, text, lang string, done func(string, error)) {
		choice := widgets.Translation()
		r := translate.Request{Text: text, Lang: lang, Agent: textutil.FirstNonEmpty(choice.Agent, model.ThreadAgent(t)), Model: choice.Model,
			Project: textutil.FirstNonEmpty(t.Project, c.State().Cwd)}
		go func() {
			out, err := c.Translate(r)
			c.Dispatch(func() { done(out, err) })
		}()
	}
	app.OnConversationPaint = app.recordDesktopReadFrame
	app.CopyImage = app.copyMessageImage
	if !c.RemoteHost() {
		app.RevealFile = app.RevealMessageFile
	}
	app.Md = markdown.Options{
		OnLink:    app.OpenMessageLink,
		LoadImage: func(src string) (ui.ImageSource, error) { return widgets.LoadImage(widgets.ImageSourcePath(src)) },
		Menu:      app.quoteMenu,
		Block:     app.MarkdownImageBlock,
	}
	if c.RemoteHost() {
		app.ImagePreview = app.remoteMessageImage
		app.Md.LoadImage = app.loadRemoteImage
	}
	app.account.init(app)
	uiruntime.OnCleanup(app.account.stopLogins)
	app.panelWidth = 460
	c.State().CommandsChanged = app.refreshCommandChoices
	uiruntime.OnCleanup(app.closePanels)
	return app
}

func DesktopMain() {
	showFirstLaunch := FirstLaunchDue()
	app := newChatApp()
	var updateMenuItem *mygo.MenuItem
	var firstLaunch *FirstLaunch
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		mygo.Updater.SetKeepPreviousBundles(true)
		mygo.Use(updater.Plugin)
		openLocalUpdater = updater.CheckForUpdates
	}
	widgets.ConfigureInterfaceLanguage()
	mygo.App.OnLocaleChanged(func(tag string) {
		locales.SetCurrent(tag)
		if updateMenuItem != nil {
			updateMenuItem.SetLabel(updater.MenuItem().Label)
		}
		if firstLaunch != nil {
			firstLaunch.invalidate()
		}
		app.activeWorkspaceApp().syncUsageTray()
	})
	mygo.Theme.SetSource(widgets.ThemeSource(app.Appearance))
	// With the background service running, the service serves phones: a
	// window only mirrors the current project.
	app.C.EnsurePhoneHost()
	open := func() {
		if w := mainWindow(); w != nil && !w.IsDestroyed() {
			w.Show()
			w.Focus()
			return
		}
		winOpts := mygo.WindowOptions{
			Title:                "Miya",
			Width:                1180,
			Height:               820,
			MinWidth:             780,
			MinHeight:            580,
			TitleBarStyle:        mygo.TitleBarHidden,
			TrafficLightPosition: &mygo.Point{X: 18, Y: 14},
			BackgroundColor:      windowBackground(app.activeWorkspaceApp()),
			StateKey:             "main",
			Content:              ui.View(app.Render),
		}
		if runtime.GOOS == "darwin" {
			winOpts.Vibrancy = mygo.VibrancySidebar
		}
		w := mygo.NewWindow(winOpts)
		uiruntime.SetAppWindow(w)
		w.OnFocus(func() {
			w.Update(func() {
				active := app.activeWorkspaceApp()
				if active.inConversation() {
					active.RequestDesktopRead(active.C.Current())
					active.MarkVisibleThreadRead()
				}
				if active.Section == "" {
					active.forceRefreshRepoStatus(active.repoRootFor(active.C.Current()))
				}
			})
		})
		w.OnBlur(func() { app.activeWorkspaceApp().terminalInput.leave() })
		w.OnClose(func(e *mygo.CloseEvent) {
			active := app.activeWorkspaceApp()
			active.terminalInput.leave()
			if !app.quitting && runtime.GOOS == "darwin" && active.Usage != nil && active.Usage.tray != nil {
				e.PreventDefault()
				w.Hide()
			}
		})
		w.OnClosed(func() {
			if uiruntime.CurrentWindow() == w {
				uiruntime.SetAppWindow(nil)
			}
		})
	}
	app.openWindow = open
	settingsWindowOpener = (*App).showSettingsWindow
	workspaceWindowOpener = openWorkspaceWindow
	mygo.App.WhenReady(func() {
		widgets.WatchSystemAppearance()
		if runtime.GOOS == "darwin" {
			app.restoreChromeCookieSync()
			items := mygo.App.Menu().Items()
			for _, item := range items {
				if item.Role == mygo.RoleAppMenu {
					updateMenuItem = updater.MenuItem()
					item.Submenu = slices.Insert(item.Submenu, 1, updateMenuItem)
					mygo.App.SetMenu(mygo.NewMenu(items))
					break
				}
			}
		}
		if showFirstLaunch {
			firstLaunch = NewFirstLaunch(app, func() {
				firstLaunch = nil
				open()
				app.activeWorkspaceApp().startUsage()
			})
			firstLaunch.openWindow()
			return
		}
		open()
		app.startUsage()
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if firstLaunch != nil && firstLaunch.window != nil && !firstLaunch.window.IsDestroyed() {
			firstLaunch.window.Show()
			firstLaunch.window.Focus()
			return
		}
		active := app.activeWorkspaceApp()
		if !app.quitting && !hasVisibleWindows && (active.Usage == nil || active.Usage.panel == nil) {
			open()
		}
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		app.quitting = true
		if firstLaunch != nil {
			firstLaunch.Cleanup()
		}
		app.activeWorkspaceApp().stopUsage()
	})
	mygo.App.OnQuit(uiruntime.RunCleanups)
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func (app *App) project() string { return app.ProjectName }

func (app *App) inConversation() bool { return app.Section == "" }

func (app *App) closeMenus() {
	app.agentDevice.close()
	app.modelOpen, app.effortOpen, app.agentOpen, app.profileOpen, app.permissionsOpen, app.projectMenuOpen = false, false, false, false, false, false
	app.Bump()
}

func (app *App) newThread() {
	app.C.NewThread()
	if app.panes != nil && app.panes.DelegationOwner != 0 {
		app.panes.ResetSingle(0, app.C.State().Cwd)
		app.bumpPaneTree()
	} else {
		app.ensurePanes().SyncActiveThread(0, app.C.State().Cwd)
	}
	app.Section = ""
	app.closeMenus()
	app.focusComposer = true
	app.Bump()
}

// The sidebar action and its shortcut always start a project conversation.
// /new can still start a fresh conversation with the current assistant.
func (app *App) newProjectThread() {
	if _, inBot := app.C.BotForPath(app.C.State().Cwd); inBot {
		target := app.ProjectPath
		if _, isBot := app.C.BotForPath(target); target == "" || isBot {
			projects := app.C.State().Projects()
			if len(projects) == 0 {
				app.OpenProjectDialog()
				return
			}
			target = projects[0].Path
		}
		if !app.switchWorkspace(target) {
			return
		}
	}
	app.newThread()
}

func (app *App) switchWorkspace(path string) bool {
	if path == "" || path == app.C.State().Cwd {
		return true
	}
	if err := app.C.ChangeWorkspace(path); err != nil {
		app.setNotice(tr("Project selection failed") + ": " + err.Error())
		return false
	}
	if _, isBot := app.C.BotForPath(path); isBot {
		app.Workspace = path
		app.ExpandedProject = ""
		app.Bump()
		return true
	}
	app.Workspace, app.ProjectPath, app.ExpandedProject = path, path, path
	for _, p := range app.C.State().Projects() {
		if p.Path == path {
			app.ProjectName = p.Name
			break
		}
	}
	app.Bump()
	return true
}

func (app *App) openThreadByRef(ref model.ThreadRef, notFound string, onFound func()) {
	for _, t := range app.C.AllThreads() {
		if app.C.ThreadRef(t) != ref {
			continue
		}
		if project := app.C.ThreadWorkspace(t.ID); project != app.C.State().Cwd {
			if err := app.C.ChangeWorkspace(project); err != nil {
				app.setNotice(err.Error())
				return
			}
			app.Workspace = project
			if _, isBot := app.C.BotForPath(project); isBot {
				app.ExpandedProject = ""
			} else {
				app.ExpandedProject = project
			}
		}
		if onFound != nil {
			onFound()
		}
		app.Section = ""
		app.C.SelectThread(t)
		app.ensurePanes().SyncActiveThread(t.ID, app.C.State().Cwd)
		app.Bump()
		return
	}
	app.setNotice(notFound)
}

func (app *App) SelectThread(t model.Thread) {
	if app.panes != nil && app.panes.IsMulti() {
		if existing := app.panes.FindByThread(t.ID); existing != nil && existing.ID != app.panes.ActiveID {
			app.ActivatePane(existing.ID)
			return
		}
		// When navigating from the sidebar to an unrelated conversation while in
		// an automatic delegation split, cleanly exit the old parent's split.
		if app.panes.DelegationOwner != 0 && t.ID != app.panes.DelegationOwner && app.panes.FindByThread(t.ID) == nil {
			app.panes.ResetSingle(t.ID, app.C.ThreadWorkspace(t.ID))
			app.bumpPaneTree()
		}
	}
	if !app.switchWorkspace(app.C.ThreadWorkspace(t.ID)) {
		return
	}
	// A reply not read yet is read from its start, not its end.
	if app.C.DesktopThreadUnread(t) && !t.Busy {
		app.RevealLatestReply(t.ID)
	}
	app.C.SelectThread(t)
	app.ensurePanes().SyncActiveThread(t.ID, app.C.State().Cwd)
	app.RequestDesktopRead(t)
	app.Section = ""
	app.closeMenus()
	app.focusComposer = true
	app.syncDelegationPanes()
	app.Bump()
}

// send runs a slash command or sends the draft.
func (app *App) send() { app.SendDraft(false) }

// sendDraft runs a slash command or sends the draft; while a turn runs, it
// steers it, or queues the draft when steer is false.
func (app *App) SendDraft(steer bool) {
	c := app.C
	// In a Claude Code conversation, the commands Miya does not run itself
	// (skills, custom commands, /compact…) go to Claude Code as messages.
	if command, ok := composer.SlashCommand(c.State().Draft()); ok && !c.CurrentAgentControls().Commands(c.State().Cwd, false).TakesCommand(command) {
		if c.CurrentAgentDevice().ID != "" {
			choices := app.knownCommandChoices(command)
			if !slices.ContainsFunc(choices, func(v model.ComposerChoice) bool { return v.Name == command }) {
				if command == "model" {
					app.setNotice(tr("Refresh models from the agent computer first"))
				} else {
					app.setNotice(tr("Native commands are unavailable for paired agents"))
				}
				return
			}
		}
		app.setNotice("")
		clear := func() { c.RememberDraft("") }
		if name, rest, _ := strings.Cut(command, " "); name == "goal" {
			app.setNotice(c.RunThreadCommand(command))
			return
		} else if name == "btw" || name == "aside" {
			question := strings.TrimSpace(rest)
			if question == "" {
				app.setNotice(tr("Usage: /btw <question>"))
				return
			}
			clear()
			if id, err := c.AskAside(c.Current().ID, question); err != nil {
				app.setNotice(err.Error())
			} else if id != 0 {
				app.ListFor(id).ScrollToEnd()
			}
			return
		}
		switch command {
		case "new":
			app.newThread()
		case "fork":
			clear()
			if id, err := c.ForkThread(c.Current().ID, 0); err != nil {
				app.setNotice(err.Error())
			} else if id != 0 {
				app.ListFor(id).ScrollToEnd()
			}
		case "model":
			clear()
			app.effortOpen = false
			app.modelOpen = true
			app.Bump()
		case "permissions":
			clear()
			app.openSettings(-1)
		case "mention":
			c.RememberDraft("@")
			app.Complete.edit(app, "@")
			app.Bump()
		case "diff":
			clear()
			app.openSurface(app.Panel(), surfaceDiff)
		case "status":
			clear()
			controls := c.CurrentAgentControls()
			app.setNotice(fmt.Sprintf("Model: %s · Thinking: %s · Permissions: %s · Tokens: %d", controls.Model(), controls.Effort(), permissionChoiceTitle(c.CurrentPermissionPolicy()), c.Current().Tokens))
		case "fast", "fast on", "fast off":
			clear()
			app.setNotice(c.RunThreadCommand(command))
		case "compact", "review":
			app.setNotice(c.RunThreadCommand(command))
		default:
			app.setNotice("Unknown command. Type / to choose a supported command.")
		}
		return
	}
	app.Notice = ""
	before, cwd := c.State().Active(), c.State().Cwd
	if id := c.SendDraft(steer); id != 0 {
		app.ListFor(id).ScrollToEnd()
		app.ensurePanes().SyncActiveThread(id, cwd)
		if before == 0 {
			app.adoptDraftPanel(cwd, id)
		}
	}
	if c.State().LastSubmitError != "" {
		app.Notice = c.State().LastSubmitError
	}
	app.Section = ""
	app.Bump()
}

func (app *App) attachFiles() {
	cwd := app.C.State().Cwd
	if app.C.RemoteHost() {
		cwd, _ = os.UserHomeDir()
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:      app.hostWindow(),
			Title:       tr("Add files"),
			DefaultPath: cwd,
			ButtonLabel: tr("Attach"),
			Multiple:    true,
		})
		if err == nil && len(paths) > 0 {
			app.C.Dispatch(func() { app.C.AddAttachments(paths) })
		}
	}()
}

// pasteAttachments turns files or an image on the clipboard into
// attachments. It reports whether it found any, so that text pastes as text.
func (app *App) pasteAttachmentsData(clipboard transfer.Data) bool {
	if paths, err := clipboard.Files(); err == nil && len(paths) > 0 {
		app.C.AddAttachments(paths)
		return true
	}
	data, err := clipboard.Read(transfer.PNG)
	if err != nil || len(data) == 0 {
		return false
	}
	file, err := os.CreateTemp("", "miya-clipboard-*.png")
	if err != nil {
		return false
	}
	name := file.Name()
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		_ = os.Remove(name)
		return false
	}
	_ = file.Close()
	app.C.AddAttachments([]string{name})
	return true
}

func (app *App) OpenProjectDialog() {
	app.ProjectPath = app.Workspace
	app.ProjectError = ""
	app.ProjectDialog = true
	app.projectBrowse, app.projectDirectories = false, nil
	app.closeMenus()
}

func (app *App) browseProject() {
	if app.C.RemoteHost() {
		app.browseServerProject(app.ProjectPath)
		return
	}
	start := app.Workspace
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            app.hostWindow(),
			Title:             tr("Select project directory"),
			DefaultPath:       start,
			ButtonLabel:       tr("Choose"),
			Directory:         true,
			CreateDirectories: true,
		})
		app.C.Dispatch(func() {
			if err != nil {
				app.ProjectError = "Folder selection failed: " + err.Error()
				app.Bump()
				return
			}
			if len(paths) > 0 {
				app.ProjectPath = paths[0]
				if strings.TrimSpace(app.ProjectName) == "" {
					app.ProjectName = filepath.Base(paths[0])
				}
				app.Bump()
			}
		})
	}()
}

func (app *App) confirmProject() {
	c := app.C
	path := strings.TrimSpace(app.ProjectPath)
	name := strings.TrimSpace(app.ProjectName)
	if name == "" {
		app.ProjectError = "Enter a project name."
		app.Bump()
		return
	}
	if err := c.ChangeWorkspace(path); err != nil {
		app.ProjectError = err.Error()
		app.Bump()
		return
	}
	app.Workspace = c.State().Cwd
	app.ProjectName = name
	app.ExpandedProject = c.State().Cwd
	c.RenameProject(c.State().Cwd, name)
	app.ProjectDialog = false
	app.ProjectError = ""
	app.Section = ""
	app.Bump()
}

func (app *App) selectProject(p projectmodel.Project) {
	c := app.C
	if p.Path == c.State().Cwd {
		if app.ExpandedProject == p.Path {
			app.ExpandedProject = ""
		} else {
			app.ExpandedProject = p.Path
		}
		app.Bump()
		return
	}
	if err := c.ChangeWorkspace(p.Path); err != nil {
		app.setNotice(tr("Project selection failed") + ": " + err.Error())
		return
	}
	app.Workspace = c.State().Cwd
	app.ProjectName = p.Name
	app.ProjectPath = p.Path
	app.ExpandedProject = p.Path
	app.Section = ""
	app.closeMenus()
}

func (app *App) newThreadIn(p projectmodel.Project) {
	c := app.C
	if err := c.ChangeWorkspace(p.Path); err != nil {
		app.setNotice(tr("Project selection failed") + ": " + err.Error())
		return
	}
	app.Workspace = c.State().Cwd
	app.ProjectName = p.Name
	app.ProjectPath = p.Path
	app.ExpandedProject = p.Path
	app.newThread()
}

// Render is the window: the sidebar beside the conversation.
func (app *App) Render() {
	app.ensureSignals()
	if app.Mobile {
		app.renderWorkspace()
		return
	}
	hub := app.EnsureDesktopWorkspaces()
	ui.DynamicOn(func() string {
		app.revSignal().Get()
		return hub.Store.Active
	}, func(id string) {
		active := hub.Active
		if active == nil {
			active = app
		}
		active.ensureSignals()
		ui.Column().Key("workspace:"+id).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			active.renderWorkspace()
		})
	})
}

// renderWorkspace draws this workspace's window: the main window, or one of
// its own.
func (app *App) renderWorkspace() {
	ctx := ui.Current()
	app.ensureSignals()
	widgets.UseInterfaceLanguage()
	app.ApplyAppearance()
	ctx.SetTheme(app.Theme)
	ui.Watch(func() [2]int {
		app.revSignal().Get()
		widgets.SystemDarkSignal.Get()
		dark := 0
		if app.wantsDark() {
			dark = 1
		}
		return [2]int{dark, int(widgets.DesktopMessageFontSize() + 0.5)}
	}, func(_, _ [2]int) {
		app.ApplyAppearance()
		ctx.SetTheme(app.Theme)
	})
	ui.Watch(func() uint64 {
		app.track()
		if app.C != nil && app.C.State() != nil {
			return uint64(app.C.State().Revision()) + app.revSignal().Get()
		}
		return app.revSignal().Get()
	}, func(_, _ uint64) {
		app.syncMiyaUpdate()
		app.Md.LinkMenu = widgets.MessageLinkMenu(app.C.State().Cwd)
		app.MarkVisibleThreadRead()
		// Reply translation is the service's, shared with the phones.
		widgets.SetTranslationSettings(app.C.State().Translation)
		widgets.SaveTranslationSettings = app.C.SetTranslationSettings
		if app.MemoryRevisionSeen != app.C.State().MemoryRevision {
			app.MemoryRevisionSeen = app.C.State().MemoryRevision
			app.MemoryNotes = nil
			app.Memories.List.Entries = nil
			app.Memories.LoadedAt = time.Time{}
		}
		app.syncDelegationPanes()
	})
	// Workspace tools and agent previews share a pane. Hide the sidebar
	// temporarily when three columns would squeeze out the conversation.
	app.compactPanels = ui.NewMemo(func() bool {
		app.revSignal().Get()
		hasPanel := app.AgentPanelVisible() || (app.panel != nil && app.panel.Visible)
		return hasPanel && ctx.Size().Get().Width < app.sidebarWidth+minChatWidth+minPanelWidth+2
	})
	vibrant := func() bool { return ctx.Vibrancy().Get() && !ctx.Preferences().ReduceTransparency }
	ctx.Root().Style(style.Dynamic(func() style.Attr {
		if vibrant() {
			return style.Background(style.Transparent)
		}
		return style.Background(widgets.Canvas)
	}))
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch), style.Background(func() style.Color {
		if vibrant() {
			return style.Transparent
		}
		return widgets.Canvas
	}), style.TextColor(widgets.Ink), style.FontSize(13)).Children(func() {
		ui.Show(app.sidebarVisible, func() {
			app.SidebarView()
			app.sidebarDivider()
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Background(func() style.Color {
			app.revSignal().Get()
			if app.inTiledMode() {
				return widgets.TileTray
			}
			return widgets.Canvas
		})).Children(func() {
			ui.Show(func() bool {
				app.revSignal().Get()
				return !app.inTiledMode()
			}, func() {
				app.header()
			})
			// The page crosses to another, keyed by what it shows: the
			// conversation, the tiled multi-pane canvas, or a section such as Settings.
			ui.DynamicOn(func() string {
				app.revSignal().Get()
				if app.Section != "" {
					return "section:" + app.Section
				}
				if app.inTiledMode() {
					return "tiled"
				}
				return "chat"
			}, func(page string) {
				ui.Column().Key("page:"+page).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), widgets.CrossFade).Children(func() {
					switch page {
					case "tiled":
						app.tiledWorkspaceView()
					case "chat":
						app.chatView()
					default:
						app.sectionView()
					}
				})
			})
		})
		ui.Show(func() bool {
			app.revSignal().Get()
			return app.Panel().Visible || app.AgentPanelVisible()
		}, func() {
			app.rightPanel(app.Panel())
		})
		app.AgentOverlay()
	})
	app.projectDialogView()
	app.profileDialogView()
	app.providerDialogView()
	if hub := app.WorkspaceHub; hub != nil {
		hub.dialog(app)
		hub.computersDialog(app)
	}
	app.conversationSwitcherView()
	app.shortcutHelpView()
	app.commandPaletteView()
	app.registerDesktopShortcuts()
}

// The account view and composer quota read through the controller's client.
