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
	nativeupdater "github.com/egoist/mygo/plugins/updater/native"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"miya/internal/appmodel"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	conversation "miya/internal/chat/view"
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
	Section         string // empty in chat, otherwise the page title
	modelOpen       bool
	effortOpen      bool
	agentOpen       bool
	permissionsOpen bool
	projectMenuOpen bool
	Notice          string
	noticeText      string
	noticeAt        time.Time
	focusComposer   bool
	ShortcutsOpen  bool
	Switcher       conversationSwitcher
	CommandPalette desktopCommandPalette

	Workspace, ProjectName, ProjectPath string
	ExpandedProject                     string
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

	answers        map[string]map[string]string // question answers, by approval ID
	forms          map[string]map[string]string // MCP form field values, by approval ID
	formErrors     map[string]string
	SettingsTab    int
	settingDrafts  map[string]string
	providerEdit   providerEditor
	ServiceRestart ServiceRestartUI
	remoteControl  *remoteControlUI
	MiyaUpdate     MiyaUpdateUI
	WorkspaceHub   *DesktopWorkspaces

	// appearance is "", "light" or "dark"; dark and themed the palette applied.
	Appearance   string
	Dark, themed bool

	// editing is the user message being edited, 0 for none.
	Editing            int
	EditText           string
	EditRestoreFiles   bool
	editRestorePreview svcproto.RestorePreview
	editInput          conversation.InlineThreadInput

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
	openWindow         func()
	quitting           bool

	panel       *panelState
	panelWidth  float32
	nextSurface int
	repoStatus  repoStatusState

	terminalInput terminalInputSession

	chromeCookieSyncNote string
	chromeProfiles       []chromeProfileOption
	chromeDefaultProfile string
	chromeProfilesLoaded bool
	panelNamespace       string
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
		Workspace:           c.State().Cwd,
		ProjectName:         filepath.Base(c.State().Cwd),
		ProjectPath:         c.State().Cwd,
		ExpandedProject:     c.State().Cwd,
		threadListExpanded:  map[string]bool{},
		automationRunsShown: map[string]bool{},
		answers:             map[string]map[string]string{},
		forms:               map[string]map[string]string{},
		formErrors:          map[string]string{},
		settingDrafts:       map[string]string{},
		Appearance:          prefs.NormalizeAppearance(prefs.Load("appearance")),
		showProjectIcons:    prefs.ProjectIconsShown(),
	}
	c.SetPanelHandler(app.handlePanelRequest)
	app.ResolveTitle = app.desktopReferenceTitle
	app.OnRetry = func(req appmodel.RetryRequest) {
		if err := c.RetryResponse(req); err != nil {
			app.Notice = err.Error()
		}
	}
	app.OnHandoff = app.HandoffToNewThread
	app.DesktopAccessory = app.collaborationToggle
	app.UserGroup = app.userGroupView
	app.MemoryNotice = app.memoryNoticeView
	app.PasteAttachments = app.pasteAttachmentsData
	app.SetNotice = func(s string) { app.Notice = s }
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
	app.NeedsReadFrame = func(t model.Thread, state *ui.ListState, groups int) bool {
		return !app.ProjectDialog && !app.Switcher.Open && !app.ShortcutsOpen && !app.CommandPalette.Open && !t.Busy && !t.Loading && t.HistoryLoaded && groups > 0 && c.DesktopThreadUnread(t) && state.AtEnd()
	}
	app.Md = markdown.Options{
		OnLink:    app.OpenMessageLink,
		LoadImage: func(src string) (ui.ImageSource, error) { return widgets.LoadImage(widgets.ImageSourcePath(src)) },
		Menu:      app.quoteMenu,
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
		mygo.Use(nativeupdater.Plugin)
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
		w := mygo.NewWindow(mygo.WindowOptions{
			Title:                "Miya",
			Width:                1180,
			Height:               820,
			MinWidth:             780,
			MinHeight:            580,
			TitleBarStyle:        mygo.TitleBarHidden,
			TrafficLightPosition: &mygo.Point{X: 18, Y: 20},
			BackgroundColor:      windowBackground(app.activeWorkspaceApp()),
			StateKey:             "main",
			Content:              ui.View(app.Render),
		})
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
	app.modelOpen, app.effortOpen, app.agentOpen, app.permissionsOpen, app.projectMenuOpen = false, false, false, false, false
}

func (app *App) newThread() {
	app.C.NewThread()
	app.Section = ""
	app.closeMenus()
	app.focusComposer = true
}

func (app *App) switchWorkspace(path string) bool {
	if path == "" || path == app.C.State().Cwd {
		return true
	}
	if err := app.C.ChangeWorkspace(path); err != nil {
		app.Notice = tr("Project selection failed") + ": " + err.Error()
		return false
	}
	if _, isBot := app.C.BotForPath(path); isBot {
		app.Workspace = path
		app.ExpandedProject = ""
		return true
	}
	app.Workspace, app.ProjectPath, app.ExpandedProject = path, path, path
	for _, p := range app.C.State().Projects() {
		if p.Path == path {
			app.ProjectName = p.Name
			break
		}
	}
	return true
}

func (app *App) openThreadByRef(ref model.ThreadRef, notFound string, onFound func()) {
	for _, t := range app.C.AllThreads() {
		if app.C.ThreadRef(t) != ref {
			continue
		}
		if project := app.C.ThreadWorkspace(t.ID); project != app.C.State().Cwd {
			if err := app.C.ChangeWorkspace(project); err != nil {
				app.Notice = err.Error()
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
		return
	}
	app.Notice = notFound
}

func (app *App) SelectThread(t model.Thread) {
	if !app.switchWorkspace(app.C.ThreadWorkspace(t.ID)) {
		return
	}
	// A reply not read yet is read from its start, not its end.
	if app.C.DesktopThreadUnread(t) && !t.Busy {
		app.RevealLatestReply(t.ID)
	}
	app.C.SelectThread(t)
	app.RequestDesktopRead(t)
	app.Section = ""
	app.closeMenus()
	app.focusComposer = true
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
		app.Notice = ""
		clear := func() { c.RememberDraft("") }
		if name, rest, _ := strings.Cut(command, " "); name == "goal" {
			app.Notice = c.RunThreadCommand(command)
			return
		} else if name == "btw" || name == "aside" {
			question := strings.TrimSpace(rest)
			if question == "" {
				app.Notice = tr("Usage: /btw <question>")
				return
			}
			clear()
			if id, err := c.AskAside(c.Current().ID, question); err != nil {
				app.Notice = err.Error()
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
				app.Notice = err.Error()
			} else if id != 0 {
				app.ListFor(id).ScrollToEnd()
			}
		case "model":
			clear()
			app.effortOpen = false
			app.modelOpen = true
		case "permissions":
			clear()
			app.openSettings(-1)
		case "mention":
			c.RememberDraft("@")
			app.Complete.edit(app, "@")
		case "diff":
			clear()
			app.openSurface(app.Panel(), surfaceDiff)
		case "status":
			clear()
			controls := c.CurrentAgentControls()
			app.Notice = fmt.Sprintf("Model: %s · Thinking: %s · Permissions: %s · Tokens: %d", controls.Model(), controls.Effort(), permissionChoiceTitle(c.CurrentPermissionPolicy()), c.Current().Tokens)
		case "fast", "fast on", "fast off":
			clear()
			app.Notice = c.RunThreadCommand(command)
		case "compact", "review":
			app.Notice = c.RunThreadCommand(command)
		default:
			app.Notice = "Unknown command. Type / to choose a supported command."
		}
		return
	}
	app.Notice = ""
	before, cwd := c.State().Active(), c.State().Cwd
	if id := c.SendDraft(steer); id != 0 {
		app.ListFor(id).ScrollToEnd()
		if before == 0 {
			app.adoptDraftPanel(cwd, id)
		}
	}
	if c.State().LastSubmitError != "" {
		app.Notice = c.State().LastSubmitError
	}
	app.Section = ""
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
				return
			}
			if len(paths) > 0 {
				app.ProjectPath = paths[0]
				if strings.TrimSpace(app.ProjectName) == "" {
					app.ProjectName = filepath.Base(paths[0])
				}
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
		return
	}
	if err := c.ChangeWorkspace(path); err != nil {
		app.ProjectError = err.Error()
		return
	}
	app.Workspace = c.State().Cwd
	app.ProjectName = name
	app.ExpandedProject = c.State().Cwd
	c.RenameProject(c.State().Cwd, name)
	app.ProjectDialog = false
	app.ProjectError = ""
	app.Section = ""
}

func (app *App) selectProject(p projectmodel.Project) {
	c := app.C
	if p.Path == app.Workspace && app.ExpandedProject == p.Path {
		app.ExpandedProject = ""
		return
	}
	if err := c.ChangeWorkspace(p.Path); err != nil {
		app.Notice = tr("Project selection failed") + ": " + err.Error()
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
		app.Notice = tr("Project selection failed") + ": " + err.Error()
		return
	}
	app.Workspace = c.State().Cwd
	app.ProjectName = p.Name
	app.ProjectPath = p.Path
	app.ExpandedProject = p.Path
	app.newThread()
}

// view is the window: the sidebar beside the conversation.
func (app *App) Render(ctx *ui.Context) {
	app.activeWorkspaceApp().syncMiyaUpdate(ctx)
	if !app.Mobile {
		hub := app.EnsureDesktopWorkspaces()
		if hub.Active != app {
			hub.Active.Render(ctx)
			return
		}
		ctx = ctx.Key("workspace:" + hub.Store.Active)
	}
	app.renderWorkspace(ctx)
}

// renderWorkspace draws this workspace's window: the main window, or one of
// its own.
func (app *App) renderWorkspace(ctx *ui.Context) {
	app.terminalInput.surface = nil
	widgets.UseInterfaceLanguage(ctx)
	app.Md.LinkMenu = widgets.MessageLinkMenu(ctx, app.C.State().Cwd)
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
	app.ApplyAppearance()
	ctx.SetTheme(app.Theme)
	ui.Row(ctx).Fill().AlignItems(ui.Stretch).Background(widgets.Canvas).TextColor(widgets.Ink).FontSize(13).Children(func() {
		if app.Sidebar {
			app.SidebarView(ctx)
			app.sidebarDivider(ctx)
		}
		ui.Column(ctx).Grow(1).MinWidth(0).FillHeight().Children(func() {
			app.header(ctx)
			// The page crosses to another, keyed by what it shows: the
			// conversation, or a section such as Settings.
			page := "chat"
			if app.Section != "" {
				page = "section:" + app.Section
			}
			ui.Column(ctx.Key("page:" + page)).FillWidth().Grow(1).MinHeight(0).Transition(widgets.CrossFade).Children(func() {
				if app.Section != "" {
					app.sectionView(ctx)
				} else {
					app.chatView(ctx)
				}
			})
			app.toastOverlay(ctx)
		})
		if p := app.Panel(); p.Visible {
			app.rightPanel(ctx, p)
		}
	})
	app.projectDialogView(ctx)
	if hub := app.WorkspaceHub; hub != nil && hub.dialogHost() == app {
		hub.dialog(ctx)
	}
	app.conversationSwitcherView(ctx)
	app.shortcutHelpView(ctx)
	app.commandPaletteView(ctx)
	app.registerDesktopShortcuts(ctx)
	app.terminalInput.update(ctx, selectTerminalInputSource)
}

// The account view and composer quota read through the controller's client.
