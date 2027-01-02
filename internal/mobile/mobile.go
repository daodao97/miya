package mobile

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/imagepicker"
	"github.com/egoist/mygo/plugins/scanner"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"miya/internal/agent"
	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	conversation "miya/internal/chat/view"
	"miya/internal/desktop/control"
	"miya/internal/icloudsync"
	"miya/internal/interaction"
	"miya/internal/memory/manager"
	"miya/internal/notification"
	phonecache "miya/internal/phone/cache"
	phoneproto "miya/internal/phone/protocol"
	phoneproxy "miya/internal/phone/proxy"
	phonetransfer "miya/internal/phone/transfer"
	"miya/internal/prefs"
	projectregistry "miya/internal/project/registry"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
	"miya/internal/textutil"
	"miya/internal/thumbnail"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// The phone shows one desktop's projects and conversations, sends messages
// into them and answers their approvals. The desktop's background service
// runs the agents; the phone holds only what the desktop sent it.
type App struct {
	pageRequests            pageRequests
	viewRevision            *ui.Signal[uint64]
	composerEditor          ui.Element
	restoreComposerFocus    bool
	navContext              *ui.Context
	DesktopPreviews         map[string]*MobileWindowPreview
	DesktopRequest          string
	desktopOpening          remote.Request
	desktopOpenTimer        *time.Timer
	background              bool
	DesktopApproval         MobileDesktopApproval
	ConversationMenu        bool
	conversationMenuProject string
	projectPickerOpen       bool
	projectPickerQuery      string
	paired                  mobilePairedAgents
	filesProxy              *phoneproxy.PhoneFileProxy
	FilesCancel             context.CancelFunc
	DesktopPage             *MobileDesktopPage
	desktopSend             func(*remote.Conn, remote.Request) error
	desktopClient           func(*remote.Conn, string) *control.Client
	// desktopClosing are leases closed on this connection whose desktop-close
	// a reopen sends first, so the Mac revokes them before the new open.
	DesktopClosing               []string
	WebPort                      string
	WebRef                       model.ThreadRef
	WebDetails                   bool
	WebProject                   string
	WebManual                    bool
	WebServices                  *mobileWebServices
	FileRefs                     *MobileFileReferences
	projectIcons                 *mobileProjectIcons
	approvalID                   json.RawMessage
	Options                      map[string]remote.SendOptions
	ApprovalPending              map[string]bool
	ApprovalFields               map[string]map[string]string
	questionDrafts               map[string]*interaction.QuestionDraft
	readPending                  map[string]uint64
	CompletionRead               appmodel.DesktopRead
	CompletionReceived           appmodel.DesktopRead
	BadgeRevision                uint64
	badgeApplied                 int
	setBadgeCount                func(int)
	pushOpenRef                  remote.Request
	pushID, pushToken, pushError string
	PushDisabled, pushRequesting bool
	// pushLive: Android receives notifications over the paired connection,
	// kept open in the background by keepRunning (mygo.Power.KeepRunning).
	pushLive          bool
	keepRunning       func()
	streamKeepRunning func()
	observedBusy      map[string]model.Thread
	submittedTurns    map[int]int64
	completedNotified map[string]int64
	platformOS        string
	keepRunningFn     func(string) func()
	completionHaptic  func(failed bool)
	localNoticeFn     func(notification.LiveMessage)
	liveShown         map[string]*mygo.Notification
	pushOpen    int
	// pendingNotification: a notification tapped before loadSaved finished.
	pendingNotification  map[string]string
	win                  *mygo.Window
	DesktopAuthenticate  func(context.Context) error
	Store                phonecache.SecretStore
	Desktops             MobileDesktops
	desktopSessions      map[string]phonecache.Session
	DesktopWrites        desktopPersistence
	desktopError         string
	desktopActionID      string
	desktopActionsOpen   bool
	renamingDesktop      string
	desktopNameDraft     string
	confirmRemoveDesktop string
	confirmPrompt        func(title, message, confirmLabel string, destructive bool, onConfirm func())
	activeNavPath        string
	DesktopNotice        string
	desktopLoadFailed    bool
	DialDesktop          func(context.Context, string) (*remote.Conn, error)
	// view renders a conversation with the desktop's own message views, over
	// a controller that only holds what the desktop sent.
	View *conversation.View
	// compose is what the composer shows in place of its text; wheel and
	// effort are the panel's dial and the effort bar. shownCompose is what
	// it showed the frame before, morphing that this frame changes it.
	compose      composerMode
	shownCompose composerMode
	morphing     bool
	morphUntil   time.Time
	wheel        wheelState
	effort       effortState
	recent       recentState
	Viewer       *mobileViewer
	FormErrors   map[string]string
	Nav          *ui.Router
	Pal          mobilePalette
	Dark         bool
	// themed reports pal and the theme set for the current appearance.
	themed    bool
	textScale float32

	Loaded             bool
	Link, Host         string
	State              phoneproto.State
	Memories           MobileMemory
	Bots               MobileBots
	Autos              mobileAutomations
	Git                *mobileGitState
	Collaborations     widgets.CollaborationUI
	CollaborationCalls map[string]*MobileCollaborationCall
	// TranslateCalls wait for the desktop to translate a reply, by request ID;
	// LookupCalls for the translations it keeps.
	TranslateCalls map[string]func(string, error)
	LookupCalls    map[string]func(map[string]string)
	// selected is the phone's workspace for new conversations.
	Selected              string
	ExpandedProject       string
	RecentCollapsed       bool
	OtherProjectsExpanded bool
	projectsExpanded      bool
	ThreadListExpanded    map[string]bool
	AutomationRunsShown   map[string]bool // projects whose settled automation runs are listed
	DrawerSearch          bool
	DrawerQuery           string
	drawerSearchQuery     string
	drawerSearchBusy      bool
	drawerSearchResult    appmodel.OmnibarSearchResult
	drawerBrowseScroll    *ui.ScrollState
	drawerSearchScroll    *ui.ScrollState
	drawerSavedScrollY    float32
	drawerWasSearching    bool
	appUpdate           mobileUpdate
	nextUpdateCheck     time.Time
	Menu                bool
	QuotaOpen           bool
	quotaAgent          string
	quotaDrawerShown    bool
	// drawerOffset is where the list page's row rests or is dragged to:
	// 0 closed, drawerW open.
	DrawerOffset   ui.Point
	DrawerW        float32
	DrawerDragging bool
	// drawerVisible makes a tap on the list beside the drawer close it.
	DrawerVisible bool
	// Last committed target, so each action gives feedback before animation.
	drawerFeedbackOpen bool
	// rowPressed is whether the list page's row was pressed last frame.
	rowPressed bool

	// The conversation page shows open, or a new conversation in newProject
	// when open is 0.
	Open            int
	Title           string
	NewProject      string
	NewAgent        string
	NewProfileID    string
	SwitchThreadID  int
	SwitchAgent     string
	SwitchProfileID string
	pendingRetry    *remote.Request
	Draft           string
	InlineInput     conversation.InlineThreadInput
	mentionOnly     bool
	voice           *mobileVoice
	voiceStart      func(context.Context) (mobileVoiceSession, error)
	voicePermission string
	VoiceAutoSend   bool
	pairInput       mobileTextField
	// images are photos to attach to the next message, as cache copies.
	Images []string
	// previewPaths maps desktop image sources to phone-local thumbnails.
	// An empty value reserves an in-flight lookup or download.
	PreviewPaths   map[string]string
	PreviewRetries map[string]int
	mdImages       mobileMarkdownImages
	// commands are Claude Code\'s slash commands, by project; asked
	// marks those requested on this connection.
	Commands map[string][]model.ComposerChoice
	// msgCache keeps conversations\' messages by ServerID, most recent
	// last in msgKeys, so reopening one sends only what changed.
	MsgCache map[string][]model.Message
	msgKeys  []string
	// dataDir is the app\'s user data; cacheDir the current desktop\'s
	// conversations on disk, and dirty what is yet to be written there.
	DataDir, CacheDir string
	cacheWork         mobileCacheWork
	Dirty             map[string]any
	flushTimer        *time.Timer
	Asked             map[string]bool
	Sending           bool
	Outbox            []*mobilePendingSend
	sending           *mobilePendingSend
	lastApprovalWrite chan struct{}
	nextSendID        int
	composerEpoch     uint64
	pendingProjection *mobileSendProjection
	SendErr           string

	Conn       *remote.Conn
	Cancel     context.CancelFunc
	Generation int
	Connected  bool
	// offline is true after an attempt fails or an explicit disconnect, and
	// false during initial launch or a brief silent reconnect after a drop.
	offline           bool
	pingReply         bool
	desktopUDP        bool
	resumeSessionID   string
	resumeDesktop     string
	lastRecvSeq       uint64
	resumingSession   bool
	lanProbeCancel    context.CancelFunc
	icloudSyncing     bool
	icloudWatchCancel context.CancelFunc
	route             mobileRouteState
	Status            string
	RetryAt           time.Time
	RetryError        string
	// wake cuts the current connection's reconnect wait short; nil when
	// no connection is running.
	Wake     chan struct{}
	net      mobileNetworkPath
	err      string
	scanning bool
	Paste    string
}

type incompatibleError struct{}

func (incompatibleError) Error() string {
	return tr("Incompatible desktop version. Update both the mobile and desktop apps.")
}

var ErrIncompatible error = incompatibleError{}

// mobilePalette holds the phone's colors for one appearance, aligned with
// iOS system semantic colors (systemBackground, systemGroupedBackground,
// systemBlue, systemGreen, systemOrange, systemRed, opaqueSeparator).
type mobilePalette struct {
	Bg, surface, ink, muted, line, sep, bubble, ok, warn, danger mygostyle.Color
	// The switch track keeps its native green, independently of text contrast.
	switchOn mygostyle.Color
	// link colors links and iOS tint actions, unified with UIKit chrome.
	link mygostyle.Color
	// drawer stands out from the page behind its scrim.
	Drawer mygostyle.Color
}

var LightPalette = mobilePalette{
	Bg: mygostyle.Hex("#ffffff"), surface: mygostyle.Hex("#f2f2f7"), ink: mygostyle.Hex("#141416"), muted: mygostyle.Hex("#65656c"),
	line: mygostyle.Hex("#e5e5ea"), sep: mygostyle.Hex("#c6c6c8"), bubble: mygostyle.Hex("#f2f2f7"),
	switchOn: mygostyle.Hex("#34c759"), ok: mygostyle.Hex("#18693b"), warn: mygostyle.Hex("#855000"), danger: mygostyle.Hex("#b1202b"), Drawer: mygostyle.Hex("#ffffff"),
	link: mygostyle.Hex("#007aff"),
}

var DarkPalette = mobilePalette{
	Bg: mygostyle.Hex("#000000"), surface: mygostyle.Hex("#1c1c1e"), ink: mygostyle.Hex("#f5f5f7"), muted: mygostyle.Hex("#a9a9b1"),
	line: mygostyle.Hex("#2c2c2e"), sep: mygostyle.Hex("#38383a"), bubble: mygostyle.Hex("#1c1c1e"),
	switchOn: mygostyle.Hex("#30d158"), ok: mygostyle.Hex("#4cc38a"), warn: mygostyle.Hex("#f5b95c"), danger: mygostyle.Hex("#ff8484"), Drawer: mygostyle.Hex("#000000"),
	link: mygostyle.Hex("#0a84ff"),
}

// applyPalette follows the system appearance. The phone runs only this
// window, so the shared colors the message views read are set here too.
func (m *App) paletteTheme(dark bool) (mobilePalette, *ui.Theme) {
	p, t := LightPalette, ui.LightTheme()
	if dark {
		p, t = DarkPalette, ui.DarkTheme()
	}
	t.Background, t.Surface, t.SurfaceHover, t.Border = p.Bg, p.surface, p.line, p.line
	t.Text, t.TextMuted = p.ink, p.muted
	widgets.ApplyActionPalette(t)
	t.Danger, t.Success, t.Warning = p.danger, p.ok, p.warn
	t.FontSize = m.Font(16)
	return p, t
}

func (m *App) ApplyPalette(dark bool) {
	p, t := m.paletteTheme(dark)
	m.Pal, m.Dark, m.themed = p, dark, true
	widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line = p.Bg, p.Bg, p.Bg, p.ink, p.muted, p.line
	widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger = p.surface, p.surface, p.bubble, p.danger
	m.View.Theme = t
	m.View.Md.Theme = widgets.MobileMarkdownTheme(t.FontSize, widgets.LinkInk, p.muted, p.surface, p.line)
}

func NewMobileApp() *App {
	m := &App{badgeApplied: -1, VoiceAutoSend: prefs.Load(voiceAutoSendPreference) != "off"}
	m.Viewer = newMobileViewer()
	m.View = conversation.NewConversationView(m.Viewer)
	m.View.Mobile = true
	m.View.Pages = m.agentPages()
	m.FormErrors = map[string]string{}
	m.View.Md = markdown.Options{
		OnLink:    m.openMessageLink,
		CodeLink:  localWebCodeLink,
		LoadImage: m.loadMarkdownImage,
	}
	m.View.ImagePreview = m.messageImagePreview
	m.View.OnHandoff = m.handoffToNewThread
	m.View.Translate = m.translateReply
	m.View.LookupTranslations = m.lookupTranslations
	m.View.TranslationRevision = func() uint64 { return m.State.TranslationRevision }
	m.View.TranslatingElsewhere = func(key string) bool { return slices.Contains(m.State.Translating, key) }
	widgets.SaveTranslationSettings = m.saveTranslationSettings
	m.View.CanTranslate = func() bool { return m.Connected && m.State.Translate }
	m.View.WorkingAccessory = m.collaborationToggle
	m.View.OnRetry = m.retryResponse
	m.View.OnPrompt = m.sendInteractivePrompt
	m.View.ReferenceThread = func(ref model.ThreadRef) (model.Thread, bool) {
		t, _, ok := m.referencedThread(ref)
		return t, ok
	}

	return m
}

type mygoSecretStore struct{}

func (mygoSecretStore) Get(key string) ([]byte, error)   { return mygo.Secrets.Get(key) }
func (mygoSecretStore) Set(key string, val []byte) error { return mygo.Secrets.Set(key, val) }
func (mygoSecretStore) Delete(key string) error          { return mygo.Secrets.Delete(key) }

func mobileMain() {
	widgets.ConfigureInterfaceLanguage()
	m := NewMobileApp()
	m.Store = mygoSecretStore{}
	m.PushDisabled = prefs.Load("phone-notifications") == "off"
	mygo.App.OnOpenURL(func(raw string) {
		uiruntime.RunOnMain(func() {
			if _, err := remote.ParseLink(raw); err == nil {
				m.Connect(raw)
				m.Refresh()
			}
		})
	})
	mygo.App.WhenReady(func() {
		m.win = mygo.NewWindow(mygo.WindowOptions{Title: "Miya", Width: 390, Height: 844, ExtendIntoSafeArea: true, Content: ui.View(m.ViewRoot)})
		uiruntime.SetAppWindow(m.win)
		m.watchNetwork()
		m.setBadgeCount = mygo.App.SetBadgeCount
		m.setupPush()
		go m.loadSaved()
		m.checkMobileUpdate()

	})
	// Write cached conversations before iOS suspends the app, which may end it.
	// Keep the paired connection and Tailcat tunnel open across backgrounding;
	// enterForeground probes liveness and silently reconnects only if needed.
	mygo.App.OnDidEnterBackground(func() {
		uiruntime.RunOnMain(func() {
			m.enterBackground(runtime.GOOS == "android")
		})
	})
	mygo.App.OnDidBecomeActive(func() {
		uiruntime.RunOnMain(func() {
			m.activateNotifications()
			m.checkMobileUpdate()
			m.requestPush()
		})
	})
	mygo.App.OnWillEnterForeground(func() {
		uiruntime.RunOnMain(func() {
			m.enterForeground()
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// loadSaved reads the tunnel secret and the paired desktop off the main
// thread, as Keychain reads may block.
func (m *App) loadSaved() {
	var pushID string
	dataDir, _ := mygo.App.Path(mygo.PathUserData)
	if m.Store != nil {
		if saved, err := m.Store.Get("notification-device"); err == nil {
			pushID = string(saved)
		}
		if len(pushID) != 32 {
			var data [16]byte
			if _, err := rand.Read(data[:]); err == nil {
				pushID = fmt.Sprintf("%x", data[:])
				_ = m.Store.Set("notification-device", []byte(pushID))
			}
		}
		secret, err := m.Store.Get("tunnel-secret")
		if errors.Is(err, mygo.ErrSecretNotFound) || err == nil && len(secret) != 32 {
			secret = make([]byte, 32)
			rand.Read(secret)
			err = m.Store.Set("tunnel-secret", secret)
		}
		if err == nil {
			remote.SetClientSecret(secret)
			if dir, err := mygo.App.Path(mygo.PathUserData); err == nil {
				remote.SetKeySlotFile(filepath.Join(dir, "client-key-slot"))
			}
		}
	}
	saved, migrated, desktopErr := ReadMobileDesktops(m.Store)
	if migrated {
		if item, ok := saved.find(saved.Active); ok {
			phonecache.MigrateOptions(dataDir, item.Link)
		}
	}
	synced, _ := icloudsync.Load()
	uiruntime.RunOnMain(func() { m.finishLoadWithSynced(saved, synced, pushID, dataDir, desktopErr) })
}

// finishLoad applies what loadSaved read, on the main thread, and connects to
// the active desktop. A notification tapped before (the one that launched the
// app) opens once connected: connecting resets the desktop state, and only the
// saved desktops tell which desktop the notification names.
func (m *App) finishLoad(saved MobileDesktops, pushID, dataDir string, desktopErr error) {
	m.finishLoadWithSynced(saved, icloudsync.Registry{}, pushID, dataDir, desktopErr)
}

func (m *App) finishLoadWithSynced(saved MobileDesktops, synced icloudsync.Registry, pushID, dataDir string, desktopErr error) {
	m.Loaded = true
	m.pushID = pushID
	m.DataDir = dataDir
	m.desktopLoadFailed = desktopErr != nil
	pending := m.pendingNotification
	m.pendingNotification = nil
	if desktopErr != nil {
		m.desktopError, m.err = desktopErr.Error(), desktopErr.Error()
		return
	}
	m.desktopError = ""
	m.restoreDesktops(saved)
	m.applySyncedDesktops(synced)
	if item, ok := m.Desktops.find(m.Desktops.Active); ok && m.Link == "" {
		m.Connect(item.Link)
	}
	if m.Link == "" {
		m.watchICloudWhileUnpaired()
	}
	m.SaveDesktops()
	if pending != nil {
		m.OpenNotification(pending)
	}
	m.requestPush()
}

// onMain runs f on the main thread unless a newer connection replaced gen.
func (m *App) onMain(gen int, f func()) {
	uiruntime.RunOnMain(func() {
		if m.Generation == gen {
			f()
			m.Refresh()
		}
	})
}

func (m *App) Connect(link string) {
	if m.desktopLoadFailed {
		m.err = tr("Reload the saved desktop list first")
		return
	}
	item, err := m.Desktops.Remember(link, "")
	if err != nil {
		m.err = err.Error()
		return
	}
	link = item.Link
	changed := link != m.Link
	if changed && m.Link != "" {
		m.saveDesktopSession()
		m.PersistState()
		m.FlushCache(true)
	}
	m.readPending = nil
	m.ApprovalPending = nil
	m.disconnectDesktop(false, !changed && m.DesktopPage != nil && m.DesktopPage.suspended)
	m.interruptPendingSend(!changed)
	m.PreviewPaths = nil
	m.PreviewRetries = nil
	if changed {
		m.ResetDesktopState()
	}
	m.Desktops.Active = item.ID
	m.stopICloudWatch()
	m.Link, m.err, m.Status = link, "", tr("Connecting to desktop…")
	m.offline, m.pingReply = false, false
	m.cancelLANProbe()
	m.route.reset(m.Desktops.LANAddrsFor(link), false)
	m.OpenDiskCache(link)
	if m.Host != "" {
		_, _ = m.Desktops.Remember(link, m.Host)
	}
	if m.Host == "" {
		m.Host = item.Name
	}
	if changed {
		m.loadDesktopOptions()
		m.restoreDesktopSession(item.ID)
	}
	m.updateBadge()
	m.SaveDesktops()
	m.Asked = nil
	ctx, cancel := context.WithCancel(context.Background())
	m.Cancel = cancel
	m.Wake = make(chan struct{}, 1)
	go m.Run(ctx, m.Generation, link, m.Wake)
}

// ForceReconnect tears down any pooled tunnel and re-warms network routes
// before reconnecting to the current desktop (used by Settings -> Reconnect).
func (m *App) ForceReconnect() {
	if m.Link == "" {
		return
	}
	remote.ReleaseTunnel(m.Link)
	remote.NetworkChanged()
	m.Connect(m.Link)
}

// Background flushes caches and releases live desktop control and its
// sensitive state, while keeping the paired connection and Tailcat tunnel open
// so returning to the app can reuse them without a visible reconnect. On iOS,
// active streaming also acquires a short background task (~30s) so in-flight
// responses can continue streaming and alert on completion.
func (m *App) enterBackground(_ bool) {
	m.background = true
	m.cancelVoice()
	m.FlushCache(true)
	m.suspendDesktopPage()
	m.updateStreamKeepRunning()
}

func (m *App) enterForeground() {
	m.background = false
	m.updateKeepRunning()
	m.updateStreamKeepRunning()
	m.syncFromICloud()
	switch {
	case m.Link != "" && m.Cancel == nil:
		m.Connect(m.Link)
	case m.Cancel != nil && !m.Connected:
		m.retryNow()
	case m.Cancel != nil && m.Connected && m.Conn != nil:
		m.probeConnection()
		m.maybeProbeLAN()
		m.resumeDesktopPage()
	default:
		m.resumeDesktopPage()
	}
}

func (m *App) Disconnect() {
	m.DisconnectDesktop(false)
}

func (m *App) DisconnectDesktop(unregister bool) {
	defer m.Refresh()
	m.offline = true
	m.resumeSessionID, m.resumeDesktop, m.lastRecvSeq, m.resumingSession = "", "", 0, false
	link := m.Link
	m.disconnectDesktop(unregister, false)
	m.interruptPendingSend(false)
	if unregister && link != "" {
		remote.ReleaseTunnel(link)
	}
}

func (m *App) disconnectDesktop(unregister, preserveDesktop bool) {
	defer m.updateKeepRunning()
	defer m.updateStreamKeepRunning()
	m.cancelLANProbe()
	m.pingReply = false
	m.cancelVoice()
	if !preserveDesktop {
		m.DesktopApproval = MobileDesktopApproval{}
	}
	m.interruptAutomationRequest()
	m.interruptTranslations()
	m.clearFileReferences()
	m.clearWebServices()
	if !m.RetryAt.IsZero() {
		m.Status = ""
	}
	m.RetryAt, m.RetryError = time.Time{}, ""
	if m.FilesCancel != nil {
		m.FilesCancel()
		m.FilesCancel = nil
	}
	if m.DesktopPage != nil && !preserveDesktop {
		m.DesktopFinish(m.DesktopPage, tr("Disconnected from your Mac. Return to the conversation to reopen."))
	}
	if m.filesProxy != nil {
		m.filesProxy.Close()
		m.filesProxy = nil
	}
	m.Generation++
	conn, cancel := m.Conn, m.Cancel
	m.Cancel, m.Wake = nil, nil
	if unregister && conn != nil {
		registration, _ := json.Marshal(notification.Registration{ID: m.pushID, Token: m.pushToken, Disabled: true})
		hasPushID := m.pushID != ""
		go func() {
			if hasPushID {
				_ = conn.Send(remote.Request{Op: "push", Push: registration})
			}
			if cancel != nil {
				cancel()
			}
			conn.Close()
		}()
	} else {
		if cancel != nil {
			cancel()
		}
		if conn != nil {
			go conn.Close()
		}
	}
	m.stopDesktopOpen()
	m.Conn, m.Connected = nil, false
	m.DesktopClosing = nil // leases end with their connection
	m.DesktopPreviews = nil
	m.Autos.Loading = false
	m.Bots.Loading = false
	m.Bots.Saving = false
	m.Bots.PendingID = ""
}

// forget unpairs the desktop.
func (m *App) Forget() {
	m.RemoveDesktop(m.CurrentDesktopID())
}

func (m *App) Run(ctx context.Context, gen int, link string, wake <-chan struct{}) {
	rapidDrops := 0
	for attempt := 0; ; attempt++ {
		if attempt > 0 {
			m.onMain(gen, func() {
				m.RetryAt, m.RetryError = time.Time{}, ""
				m.Status = tr("Reconnecting to desktop…")
			})
		}
		dial := m.DialDesktop
		if dial == nil {
			opts := m.route.options()
			dial = func(dctx context.Context, raw string) (*remote.Conn, error) {
				return remote.ConnectWithOptions(dctx, raw, opts)
			}
		}
		conn, err := dial(ctx, link)
		greeted := false
		connectedAt := time.Now()
		if err == nil {
			if ctx.Err() != nil {
				conn.Close()
				return
			}
			greeted, err = m.read(gen, conn)
			conn.Close()
			if greeted {
				attempt = 0
				if time.Since(connectedAt) >= 5*time.Second {
					rapidDrops = 0
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		// A live connection that dropped (e.g. socket ended while suspended,
		// network switched, or LAN upgrade) reconnects quietly across brief
		// cellular blips before falling back to visible exponential backoff.
		const maxSilentRapidDrops = 3
		if greeted && !errors.Is(err, ErrIncompatible) && rapidDrops < maxSilentRapidDrops {
			dropIdx := rapidDrops
			rapidDrops++
			m.onMain(gen, func() {
				m.cancelLANProbe()
				m.suspendDesktopPage()
				m.stopDesktopOpen()
				m.Conn, m.Connected, m.pingReply, m.desktopUDP = nil, false, false, false
				m.Status = tr("Reconnecting to desktop…")
				m.RetryAt, m.RetryError = time.Time{}, ""
				m.DesktopPreviews = nil
				m.interruptAutomationRequest()
				m.interruptTranslations()
				if m.filesProxy != nil {
					m.filesProxy.SetConn(nil)
				}
				m.interruptPendingSend(true)
			})
			if dropIdx > 0 {
				retryPace := time.Duration(dropIdx) * 200 * time.Millisecond
				paceTimer := time.NewTimer(retryPace)
				select {
				case <-ctx.Done():
					paceTimer.Stop()
					return
				case <-paceTimer.C:
				case <-wake:
					paceTimer.Stop()
				}
			}
			continue
		}
		rapidDrops = 0
		delay := min(time.Second<<min(attempt, 4), 15*time.Second)
		if errors.Is(err, ErrIncompatible) {
			delay = 15 * time.Second
		}
		message := fmt.Sprintf(tr("Disconnected. Retrying in %d seconds."), int(delay.Seconds()))
		if err != nil {
			message += ": " + err.Error()
		}
		retryAt := time.Now().Add(delay)
		retryError := ""
		if err != nil {
			retryError = err.Error()
		}
		m.onMain(gen, func() {
			m.cancelLANProbe()
			m.suspendDesktopPage()
			m.stopDesktopOpen()
			m.Conn, m.Connected, m.offline, m.pingReply, m.desktopUDP, m.Status = nil, false, true, false, false, message
			m.DesktopPreviews = nil
			m.interruptAutomationRequest()
			m.interruptTranslations()
			m.RetryAt, m.RetryError = retryAt, retryError
			if m.filesProxy != nil {
				m.filesProxy.SetConn(nil)
			}
			m.interruptPendingSend(true)
			if m.sending != nil && m.sending.waitingForConnection && !m.sending.checkingReceipt {
				m.sending.stage = tr("Will send when the desktop reconnects…")
			}
		})
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-wake:
			// Someone needs the desktop now: a send, or a network that came back.
			timer.Stop()
		}
	}
}

// read delivers the desktop's frames until the connection ends. greeted
// reports whether the desktop answered, so a dropped link retries promptly.
func (m *App) read(gen int, conn *remote.Conn) (greeted bool, err error) {
	for {
		// The desktop sends at least a ping every 15 seconds.
		conn.SetReadDeadline(time.Now().Add(45 * time.Second))
		var f remote.Frame
		if err := conn.Receive(&f); err != nil {
			return greeted, err
		}
		if f.Seq > 0 {
			seq := f.Seq
			m.onMain(gen, func() {
				if m.Conn == conn && seq > m.lastRecvSeq {
					m.lastRecvSeq = seq
				}
			})
		}
		switch f.Type {
		case "hello":
			if f.Version != remote.ProtocolVersion {
				return greeted, ErrIncompatible
			}
			greeted = true
			if err := conn.EnableAttachments(f.AttachmentToken); err != nil {
				return greeted, err
			}
			// The desktop compresses everything after hello.
			conn.DecompressReceives()
			host := f.Host
			pingReply := f.PingReply
			echoUDP := f.EchoUDP
			desktopUDP := f.DesktopUDP
			serverSessionID := f.SessionID
			updatedLink := f.UpdatedLink
			lanAddrs := remote.NormalizeLANAddrs(f.LANAddrs)
			m.route.recordConnected(conn.Transport(), lanAddrs)
			conn.StartPathHealthMonitor(echoUDP, func() { go conn.Close() })
			m.onMain(gen, func() {
				m.Host, m.Connected, m.offline, m.pingReply, m.desktopUDP, m.Status, m.err = host, true, false, pingReply, desktopUDP, "", ""
				m.RetryAt, m.RetryError = time.Time{}, ""
				m.clearDisconnectedSendError()
				if updatedLink != "" && updatedLink != m.Link {
					if oldID, e1 := workspaces.IDFromLink(m.Link); e1 == nil {
						if newID, e2 := workspaces.IDFromLink(updatedLink); e2 == nil && oldID == newID {
							m.Link = updatedLink
						}
					}
				}
				_, _ = m.Desktops.Remember(m.Link, host)
				lanChanged := len(lanAddrs) > 0 && m.Desktops.SetLANAddrs(m.Link, lanAddrs)
				if lanChanged || len(lanAddrs) > 0 {
					linkCopy, nameCopy, addrsCopy := m.Link, m.DesktopName(), append([]string(nil), lanAddrs...)
					go func() {
						_ = icloudsync.PublishDesktop(linkCopy, nameCopy, addrsCopy)
					}()
				}
				m.Conn = conn
				m.pendingRetry = nil
				m.CompletionRead = appmodel.DesktopRead{}
				m.CompletionReceived = appmodel.DesktopRead{}
				m.Autos.Loading, m.Autos.RequestedAt = false, time.Time{}
				m.Memories.loading, m.Memories.RequestedAt = false, time.Time{}
				if m.filesProxy != nil {
					m.filesProxy.SetConn(conn)
				}
				m.PreviewPaths = nil // Retry previews requested while offline.
				m.PreviewRetries = nil
				m.retryOfflineMarkdownImages()
				clientID, clientName, clientOS := m.localClientIdentity()
				canAttemptResume := serverSessionID != "" && m.resumeSessionID != "" && m.resumeDesktop == m.Link
				if canAttemptResume {
					m.resumingSession = true
					resumeReq := remote.Request{
						Op:         "resume",
						SessionID:  m.resumeSessionID,
						ClientID:   clientID,
						ClientName: clientName,
						ClientOS:   clientOS,
						ResumeSeq:  m.lastRecvSeq,
						StateDelta: true,
					}
					go conn.Send(resumeReq)
				} else {
					m.resumingSession = false
					m.resumeSessionID = serverSessionID
					m.resumeDesktop = m.Link
					m.lastRecvSeq = 0
					go conn.Send(remote.Request{
						Op:         "capabilities",
						ClientID:   clientID,
						ClientName: clientName,
						ClientOS:   clientOS,
						StateDelta: serverSessionID != "",
					})
					if open := m.Open; open != 0 {
						r := m.SubscribeRequest(open)
						go conn.Send(r)
					}
					m.BadgeRevision = 0
					m.syncPush()
				}
				m.SaveDesktops()
				m.startLANUpgradeWatch(gen, conn)
			})
		case "resumed":
			sid, seq, resumeErr := f.SessionID, f.Seq, f.Error
			m.onMain(gen, func() {
				if m.Conn != conn {
					return
				}
				m.resumingSession = false
				if resumeErr == "" && sid != "" {
					m.resumeSessionID = sid
					m.resumeDesktop = m.Link
					if seq > m.lastRecvSeq {
						m.lastRecvSeq = seq
					}
					// Always sync the currently open thread subscription: the user
					// may have opened or switched conversations while offline.
					if open := m.Open; open != 0 {
						r := m.SubscribeRequest(open)
						go conn.Send(r)
					}
					m.resumeDesktopPage()
					m.resumePendingSend()
					return
				}
				// Warm session expired or superseded on the desktop; fall back to normal bootstrap.
				m.resumeSessionID = sid
				m.resumeDesktop = m.Link
				if resumeErr != "superseded" {
					m.lastRecvSeq = 0
				}
				if open := m.Open; open != 0 {
					r := m.SubscribeRequest(open)
					go conn.Send(r)
				}
				m.BadgeRevision = 0
				m.syncPush()
			})
		case "desktop-open":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.receiveDesktopControl(conn, data, message) })
		case "desktop-preview":
			var p control.Preview
			if json.Unmarshal(f.Data, &p) == nil {
				var image ui.ImageSource
				message := f.Error
				if len(p.Data) > 0 && len(p.Data) <= thumbnail.MaxBytes {
					image, _ = ui.DecodeImage(p.Data)
					if image == nil {
						message = tr("Unable to decode window preview")
					}
				}
				m.onMain(gen, func() { m.ReceiveWindowPreview(conn, p, image, message) })
			}
		case "desktop-action":
			var p control.Preview
			if json.Unmarshal(f.Data, &p) == nil {
				message := f.Error
				m.onMain(gen, func() { m.receiveWindowAction(conn, p, message) })
			}
		case "desktop-voice":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveDesktopVoice(conn, data, message) })
		case "memory":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveMemory(data, message) })
		case "omnibar-search":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveOmnibarSearch(data, message) })
		case "bots":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveBots(data, message) })
		case "automation-briefing":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveBriefing(data, message) })
		case "project-git":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.receiveProjectGit(conn, data, message) })
		case "automations":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveAutomations(data, message) })
		case "collaboration":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveCollaboration(data, message) })
		case "automation-run":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveAutomationRun(data, message) })
		case "automation-review":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveAutomationReview(data, message) })
		case "translate":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveTranslation(data, message) })
		case "agent-ui":
			m.pageRequests.receive(f.Data)
		case "translation-lookup":
			data := f.Data
			m.onMain(gen, func() { m.ReceiveTranslationLookup(data) })
		case "automation-draft", "automation-create":
			op, data, message := f.Type, f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveAutomationForm(op, data, message) })
		case "action":
			m.onMain(gen, func() { m.receiveAction(f) })
		case "responded":
			var result phoneproto.ApprovalReply
			if json.Unmarshal(f.Data, &result) == nil {
				message := f.Error
				m.onMain(gen, func() { m.ApprovalAnswered(result.ID, message) })
			}
		case "read":
			var n notification.PhoneState
			if json.Unmarshal(f.Data, &n) == nil {
				m.onMain(gen, func() {
					m.ApplyNotifications(n)
					m.PersistState()
				})
			}
		case "notice":
			var n notification.LiveMessage
			if json.Unmarshal(f.Data, &n) == nil {
				m.onMain(gen, func() { m.showLiveNotice(n) })
			}
		case "push":
			message := f.Error
			m.onMain(gen, func() { m.pushError = message; m.readPending = nil; m.markOpenRead() })
		case "state":
			var s phoneproto.State
			if json.Unmarshal(f.Data, &s) == nil {
				m.onMain(gen, func() {
					m.ApplyPhoneState(s)
				})
			}
		case "state-delta":
			raw := append([]byte(nil), f.Data...)
			m.onMain(gen, func() {
				if next, derr := phoneproto.ApplyStateDelta(m.State, raw); derr == nil {
					m.ApplyPhoneState(next)
				} else if m.Conn == conn {
					// Self-heal immediately if state-delta ever diverges from base state.
					go conn.Send(remote.Request{Op: "resync", StateDelta: true})
				}
			})
		case "thread":
			var d phoneproto.ThreadDelta
			if json.Unmarshal(f.Data, &d) == nil {
				id := f.Thread
				m.onMain(gen, func() {
					m.ReceiveThread(id, d)
				})
			}
		case "image":
			var preview thumbnail.Image
			if json.Unmarshal(f.Data, &preview) == nil {
				if f.Error != "" {
					m.onMain(gen, func() { m.RetryImage(preview.Source, conn) })
					continue
				}
				if f.Attachment != "" {
					id := f.Attachment
					go func() {
						data, err := conn.ReadAttachment(conn.Context(), id)
						if err != nil {
							m.onMain(gen, func() { m.RetryImage(preview.Source, conn) })
							return
						}
						preview.Data = data
						m.onMain(gen, func() {
							if m.Conn == conn {
								m.ReceiveImage(preview)
							}
						})
					}()
				} else {
					m.onMain(gen, func() { m.ReceiveImage(preview) })
				}
			}
		case "commands":
			var pc phoneproto.Commands
			if json.Unmarshal(f.Data, &pc) == nil {
				m.onMain(gen, func() {
					if m.Commands == nil {
						m.Commands = map[string][]model.ComposerChoice{}
					}
					if pc.Commands == nil {
						pc.Commands = []model.ComposerChoice{}
					}
					if pc.Agent == "" {
						pc.Agent = agentmeta.LegacyCommandAgent()
					}
					m.Commands[agent.CommandKey(pc.Agent, pc.Project)] = pc.Commands
				})
			}
		case "paired-agents":
			frame := f
			m.onMain(gen, func() { m.receivePairedAgents(frame) })
		case "sent", "send-receipt":
			m.onMain(gen, func() { m.receiveSendFrame(f) })
		}
	}
}

// The desktop may renumber threads after a restart or while repairing an old
// cache. Rebind the open page by durable identity before handling its deltas.
func (m *App) ApplyPhoneState(s phoneproto.State) {
	defer m.Refresh()
	if s.Translation != nil {
		// The desktop's: the phone shows and changes them.
		widgets.SetTranslationSettings(*s.Translation)
	}
	m.CloseResolvedDesktopControl(s.Approvals)
	if m.State.MemoryRevision != s.MemoryRevision {
		m.Memories.List = manager.List{}
		m.Memories.RequestedAt = time.Time{}
	}
	for _, old := range m.State.Approvals {
		same := false
		for _, next := range s.Approvals {
			if textutil.SameJSON(old.ID, next.ID) && phoneproto.ApprovalFingerprint(old) == phoneproto.ApprovalFingerprint(next) {
				same = true
				break
			}
		}
		if !same {
			id := string(old.ID)
			delete(m.ApprovalFields, id)
			delete(m.questionDrafts, id)
			if old.Kind() == interaction.Questions && m.Router().Path() == "/approval" && textutil.SameJSON(old.ID, m.approvalID) {
				m.Router().Back()
			}
			delete(m.ApprovalPending, id)
			delete(m.DesktopPreviews, id)
			delete(m.FormErrors, id)
		}
	}
	cur := m.Viewer.Current()
	if cur.ServerID == "" && m.Open != 0 {
		cur, _ = m.find(m.Open)
	}
	notifications := m.State.Notifications
	m.State = s
	m.State.Notifications = notifications
	m.syncPairedState(s)
	m.ApplyNotifications(s.Notifications)
	if m.Open != 0 && cur.ServerID != "" {
		for _, p := range m.allPhoneProjects() {
			for _, t := range p.Threads {
				if samePhoneSession(t, cur) && t.ID != m.Open {
					m.Open, cur.ID = t.ID, t.ID
					m.ShowThread(cur)
					m.Subscribe(t.ID)
				}
			}
		}
	}
	if cur := m.Viewer.Current(); cur.ID == m.Open && cur.ServerID != "" {
		listed, _ := m.find(m.Open)
		if applyPhoneTurnActivity(&cur, listed) {
			m.updateThreadView(cur, false)
		}
	}
	m.openPushThread()
	m.markOpenRead()
	for id := range m.ApprovalFields {
		live := false
		for _, a := range s.Approvals {
			if string(a.ID) == id {
				live = true
				break
			}
		}
		if !live {
			delete(m.ApprovalFields, id)
			delete(m.questionDrafts, id)
			delete(m.ApprovalPending, id)
			delete(m.FormErrors, id)
		}
	}
	m.Viewer.setApprovals(s.Approvals)
	m.observePhoneStateActivity()
	m.PersistState()
	m.resumeDesktopPage()
	m.resumePendingSend()
}

func (m *App) ReceiveThread(id int, d phoneproto.ThreadDelta) {
	defer m.Refresh()
	if m.Open != id {
		return
	}
	cur := m.Viewer.Current()
	if cur.ID == id && cur.ServerID != "" {
		if d.Thread.ServerID == "" || (d.Thread.ServerID == cur.ServerID && (d.Thread.Loading || !d.Thread.HistoryLoaded) && len(d.Order) == 0) {
			// A loading or missing-thread response is not an empty history.
			// Keep the displayed messages and cache until history arrives,
			// including responses from desktops that still send an empty order.
			cur.Status, cur.Loading = d.Thread.Status, d.Thread.Loading
			m.updateThreadView(cur, false)
			return
		}
		if d.Thread.ServerID != cur.ServerID || model.ThreadAgent(d.Thread) != model.ThreadAgent(cur) {
			return
		}
	}
	d.Thread.ID = id
	m.ApplyThread(d)
	if d.Thread.ServerID != "" && !d.Thread.Loading && (d.Thread.HistoryLoaded || len(d.Order) > 0) {
		m.updateListedTurnActivity(d.Thread)
	}
	m.receivePendingSends(m.Viewer.Current())
	// Only a live delta confirms that the phone has the completed contents;
	// sidebar metadata combined with cached messages does not.
	if appmodel.SameMessageOrder(m.Viewer.Current().Messages, d.Order) {
		m.CompletionReceived = m.completionVersion(d.Thread)
		m.markCompletionRead()
	}
	_, proj := m.find(id)
	m.observeThreadActivity(m.Viewer.Current(), proj.Path)
	m.updateStreamKeepRunning()
}

// The list and conversation stream may arrive in separate frames. Share
// their live turn flags while keeping history and read receipts on the stream.
func applyPhoneTurnActivity(dst *model.Thread, src model.Thread) bool {
	if dst.ID != src.ID || src.ServerID == "" || dst.ServerID != src.ServerID || model.ThreadAgent(*dst) != model.ThreadAgent(src) {
		return false
	}
	changed := false
	if dst.Busy != src.Busy || dst.StopRequested != src.StopRequested {
		dst.Busy, dst.StopRequested = src.Busy, src.StopRequested
		changed = true
	}
	if src.LastOutputAtMs > dst.LastOutputAtMs {
		dst.LastOutputAtMs = src.LastOutputAtMs
		changed = true
	}
	if dst.LiveOperation != src.LiveOperation {
		dst.LiveOperation = src.LiveOperation
		changed = true
	}
	return changed
}

func (m *App) updateListedTurnActivity(t model.Thread) {
	updated := func(threads []model.Thread) []model.Thread {
		for i, th := range threads {
			if applyPhoneTurnActivity(&th, t) {
				next := slices.Clone(threads)
				next[i] = th
				return next
			}
		}
		return nil
	}
	projectsChanged, botsChanged := false, false
	for i, p := range m.State.Projects {
		if next := updated(p.Threads); next != nil {
			if !projectsChanged {
				m.State.Projects = slices.Clone(m.State.Projects)
				projectsChanged = true
			}
			m.State.Projects[i].Threads = next
		}
	}
	for path, threads := range m.State.BotThreads {
		if next := updated(threads); next != nil {
			if !botsChanged {
				m.State.BotThreads = maps.Clone(m.State.BotThreads)
				botsChanged = true
			}
			m.State.BotThreads[path] = next
		}
	}
	if projectsChanged || botsChanged {
		m.PersistState()
	}
}

func (m *App) ShowThread(t model.Thread) {
	defer m.Refresh()
	m.updateThreadView(t, true)
}

func (m *App) updateThreadView(t model.Thread, messagesChanged bool) {
	m.updateThreadViewDirty(t, messagesChanged, 0)
}

func (m *App) updateThreadViewDirty(t model.Thread, messagesChanged bool, dirtyFrom int) {
	v := m.Viewer
	v.SetThreads([]model.Thread{t})
	v.SetActive(t.ID)
	if messagesChanged {
		nextRev := v.Revision() + 1
		if dirtyFrom > 0 {
			v.dirtyRev = nextRev
			v.dirtyFrom = dirtyFrom
		} else {
			v.dirtyRev = -1
			v.dirtyFrom = 0
		}
		v.setRevision(nextRev)
	}
	if t.Title != "" {
		m.Title = t.Title
	}
}

func (m *App) Subscribe(id int) {
	m.CompletionRead = appmodel.DesktopRead{}
	m.CompletionReceived = appmodel.DesktopRead{}
	if conn := m.Conn; conn != nil {
		r := m.SubscribeRequest(id)
		go conn.Send(r)
	}
}

// find looks a conversation up in the desktop's state.
func (m *App) find(id int) (model.Thread, model.ProjectSnapshot) {
	for _, p := range m.allPhoneProjects() {
		for _, t := range p.Threads {
			if t.ID == id {
				return t, p
			}
		}
	}
	return model.Thread{}, model.ProjectSnapshot{}
}

func (m *App) project(path string) model.ProjectSnapshot {
	for _, p := range m.allPhoneProjects() {
		if p.Path == path {
			return p
		}
	}
	return model.ProjectSnapshot{Path: path, Name: filepath.Base(path)}
}

// currentProject is the desktop's open project, where a new conversation
// starts.
func (m *App) currentProject() model.ProjectSnapshot {
	for _, p := range m.State.Projects {
		if p.Current {
			return p
		}
	}
	if len(m.State.Projects) > 0 {
		return m.State.Projects[0]
	}
	return model.ProjectSnapshot{}
}

func (m *App) ApprovalsFor(serverID string) []interaction.Request {
	if serverID == "" {
		return nil
	}
	var out []interaction.Request
	for _, a := range m.State.Approvals {
		if a.ThreadID == serverID {
			out = append(out, a)
		}
	}
	return out
}

func (m *App) threadAwaitsUser() bool {
	for _, a := range m.ApprovalsFor(m.Viewer.Current().ServerID) {
		if a.BlocksTurn() {
			return true
		}
	}
	return false
}

func (m *App) resetComposer() {
	m.cancelVoice()
	m.composerEpoch++
	m.mentionOnly = false
	m.clearImages()
	m.Draft, m.SendErr = "", ""
	m.compose = composeText
}

func samePhoneSession(a, b model.Thread) bool {
	return a.ServerID == b.ServerID && model.ThreadAgent(a) == model.ThreadAgent(b) && model.ThreadProfileID(a) == model.ThreadProfileID(b)
}

// A snapshot can reuse an old numeric ID before the active session is
// listed again. Its title, IM sender and composer must agree on the owner.
func (m *App) listedSession(t model.Thread) (model.Thread, model.ProjectSnapshot) {
	listed, project := m.find(t.ID)
	if t.ServerID != "" && !samePhoneSession(listed, t) {
		listed, project, _ = m.referencedThread(model.ThreadRef{Source: m.State.ReferenceSource, Backend: model.ThreadAgent(t), ProfileID: t.ProfileID, SessionID: t.ServerID})
	}
	return listed, project
}

func (m *App) OpenThread(t model.Thread) {
	defer m.Refresh()
	m.Collaborations.ClosePopovers()
	m.DrawerSearch, m.DrawerQuery = false, ""
	_, project := m.listedSession(t)
	if project.Path != "" {
		m.Selected, m.ExpandedProject, m.projectsExpanded = project.Path, project.Path, true
	}
	cur := m.Viewer.Current()
	if m.Open == t.ID && samePhoneSession(cur, t) && m.Router().Path() == "/thread" {
		m.Menu = false
		return
	}
	m.DesktopRequest = ""
	m.resetComposer()
	m.Open, m.Title, m.NewProject, m.Menu = t.ID, t.Title, "", false
	// Show what the phone holds at once; the desktop sends what changed.
	if cached := m.CachedMessages(t.ServerID); len(cached) > 0 {
		t.Messages, t.HistoryLoaded = cached, true
	} else {
		t.Loading = true
	}
	// Update the selected thread before navigating, and switch to /thread
	// before triggering a full refresh so outgoing drawer pages (e.g. /bots)
	// do not call leave() while still seeing their own path.
	m.updateThreadView(t, true)
	m.Subscribe(t.ID)
	m.OpenDrawerPage("/thread")
	m.markOpenRead()
}

// leave closes the conversation page's state, after the router went back.
func (m *App) leave() {
	m.DesktopRequest = ""
	m.Open, m.NewProject = 0, ""
	m.Viewer.SetActive(0)
	m.Subscribe(0)
	m.resetComposer()
}

// home returns to the new-conversation page at once.
func (m *App) Home() {
	defer m.Refresh()
	nav := m.Router()
	transition := nav.Transition
	// Reset reuses the controller, so there is no independent outgoing draft.
	nav.Transition = ui.PageNone
	m.Menu = false
	m.leave()
	nav.Reset("/")
	if ctx := m.navContext; ctx != nil {
		ctx.After(0, func() { nav.Transition = transition })
	} else {
		nav.Transition = transition
	}
}

func (m *App) Router() *ui.Router {
	if m.Nav == nil {
		m.Nav = ui.NewRouter("/")
		m.Nav.Transition = ui.PageSlide
		// Pages push and pop on a spring that does not bounce, as
		// UINavigationController's: a slide that an edge swipe let go
		// part of the way keeps going from there.
		page := widgets.SpringSmooth
		m.Nav.Animation = &page
	}
	return m.Nav
}

func (m *App) Send() { m.sendDraft(false) }

func (m *App) retryTarget() (string, string) {
	if m.SwitchThreadID != m.Open || m.SwitchAgent == "" {
		return "", ""
	}
	// An explicitly selected profile may have become unavailable. Let the
	// host reject it instead of silently substituting the agent's default.
	return m.SwitchAgent, textutil.FirstNonEmpty(m.SwitchProfileID, m.defaultProfileID(m.SwitchAgent))
}

func (m *App) retryResponse(req appmodel.RetryRequest) {
	cur := m.Viewer.Current()
	if cur.ID != req.ThreadID || m.Open != cur.ID || m.pendingRetry != nil {
		return
	}
	r := m.ThreadRequest("retry", req.ThreadID)
	r.MessageID = req.MessageID
	r.ProfileID = model.ThreadProfileID(cur)
	if agent, pid := m.retryTarget(); agent != "" && (agent != r.Agent || pid != r.ProfileID) {
		if !m.State.ProfileRetry {
			m.SendErr = tr("Update Miya on your desktop first. If the background service is busy, it will update when idle.")
			m.Refresh()
			return
		}
		r.Op, r.RequestID = "retry-with-profile", rand.Text()
		r.TargetAgent, r.TargetProfileID = agent, pid
		r.Options = m.composerSendOptions(agent)
		if m.Conn != nil {
			m.pendingRetry = &r
		}
	}
	m.sendPhoneAction(r)
}

func (m *App) receiveAction(f remote.Frame) {
	r := m.pendingRetry
	if r == nil || r.RequestID != f.RequestID {
		if f.Error != "" {
			m.SendErr = f.Error
		}
		return
	}
	m.pendingRetry = nil
	cur := m.Viewer.Current()
	if m.Open != r.Thread || cur.ID != r.Thread || cur.ServerID != r.ServerID ||
		model.ThreadAgent(cur) != r.Agent || model.ThreadProfileID(cur) != r.ProfileID {
		return
	}
	m.SendErr = f.Error
	if f.Error != "" {
		return
	}
	if agent, pid := m.retryTarget(); agent == r.TargetAgent && pid == r.TargetProfileID {
		m.SwitchThreadID, m.SwitchAgent, m.SwitchProfileID = 0, "", ""
	}
	// The desktop has rebound this subscription. Accept its first snapshot
	// under the new session ID while retaining the page and any unsent draft.
	cur.ID, cur.Agent, cur.ProfileID, cur.ServerID = f.Thread, r.TargetAgent, r.TargetProfileID, ""
	m.Open = f.Thread
	m.updateThreadView(cur, false)
}

func (m *App) composerSendOptions(agent string) *remote.SendOptions {
	if d := m.activeAgentDevice(); d.ID != "" {
		o := m.SendOptions(agent)
		o.Policy = "on-request"
		return &o
	}
	for _, option := range m.State.Agents {
		if option.Agent == agent {
			o := m.SendOptions(agent)
			return &o
		}
	}
	return nil
}

func (m *App) sendDraft(steer bool) {
	defer m.Refresh()
	if m.Sending || m.voice != nil {
		return
	}
	text := strings.TrimSpace(m.Draft)
	if text == "" && len(m.Images) == 0 {
		return
	}
	if m.Open == 0 && m.composerAgent() == "" {
		m.SendErr = tr("Sign in to an agent")
		return
	}
	offline := m.Conn == nil
	if offline && !m.retryNow() {
		m.SendErr = tr("Not connected to desktop")
		return
	}
	if !offline && m.unsupportedAgentTags(text) {
		m.SendErr = tr("Update the Miya background service to use Agent tags")
		return
	}
	if m.Open == 0 && m.NewProject == "" {
		project := m.selectedProject()
		if project.Path == "" {
			m.SendErr = tr("Add a project on your desktop first")
			return
		}
		m.NewProject, m.NewAgent = project.Path, m.composerAgent()
		m.OpenDrawerPage("/thread")
	}
	r := m.ThreadRequest("send", m.Open)
	if offline && r.Thread != 0 && r.ServerID == "" {
		m.SendErr = tr("Available once the session is created")
		return
	}
	r.Text = text
	r.Steer = steer
	paired := m.activeAgentDevice()
	if paired.ID != "" {
		if len(m.Images) > 0 {
			m.SendErr = tr("Paired agents can only read text files inside the selected project")
			return
		}
		r.Steer = false
	}
	agent := m.activeComposerAgent()
	r.Options = m.composerSendOptions(agent)
	if m.Open == 0 {
		r.Project, r.Agent = m.NewProject, agent
		if paired.ID != "" {
			r.AgentDeviceID = paired.ID
			r.AgentDeviceName = paired.Name
			r.AgentProfileName = paired.ProfileName
			r.ProfileID = paired.ProfileID
		} else if len(m.State.Profiles) > 0 {
			r.ProfileID = m.composerProfileID(agent)
		}
	} else if paired.ID == "" && m.SwitchThreadID == m.Open {
		cur := m.Viewer.Current()
		pid := m.composerProfileID(agent)
		if agent != model.ThreadAgent(cur) || (pid != "" && pid != model.ThreadProfileID(cur)) {
			r.Agent = agent
			r.ProfileID = pid
		}
		m.SwitchThreadID, m.SwitchAgent, m.SwitchProfileID = 0, "", ""
	}
	m.BeginSend(r, m.Images)
	if offline {
		m.sending.waitingForConnection = true
		m.sending.stage = tr("Will send when the desktop reconnects…")
		return
	}
	m.transmitSend(m.sending)
}

func (m *App) sendInteractivePrompt(text string) {
	defer m.Refresh()
	text = strings.TrimSpace(text)
	if text == "" || m.Sending || m.voice != nil || m.Open == 0 {
		return
	}
	if m.Conn == nil && !m.retryNow() {
		m.SendErr = tr("Not connected to desktop")
		return
	}
	r := m.ThreadRequest("send", m.Open)
	r.Text = text
	agent := m.activeComposerAgent()
	r.Options = m.composerSendOptions(agent)
	m.BeginSend(r, nil)
	if m.Conn == nil {
		m.sending.waitingForConnection = true
		m.sending.stage = tr("Will send when the desktop reconnects…")
		return
	}
	m.transmitSend(m.sending)
}

func (m *App) stop() {
	if conn, id := m.Conn, m.Open; conn != nil && id != 0 {
		r := m.ThreadRequest("stop", id)
		if m.State.TurnControls {
			t := m.Viewer.Current()
			if t.ID != id || t.RunKey == "" {
				return
			}
			r.Op, r.RunKey = "stop-run", t.RunKey
		}
		go conn.Send(r)
	}
}

func (m *App) scan() {
	if m.scanning {
		return
	}
	m.scanning, m.err = true, ""
	go func() {
		raw, err := scanner.Scan(context.Background(), scanner.Options{Prompt: tr("Scan the QR code in Miya on your desktop"), CancelLabel: tr("Cancel")})
		uiruntime.RunOnMain(func() {
			defer m.Refresh()
			m.scanning = false
			if err != nil {
				m.err = scanError(err)
			} else if raw != "" {
				m.pair(raw)
			}
		})
	}()
}

func (m *App) pair(raw string) {
	if _, err := remote.ParseLink(raw); err != nil {
		m.err = err.Error()
		return
	}
	m.Paste = ""
	m.Connect(raw)
}

// scanError explains a failed scan; closing the scanner is not a failure.
func scanError(err error) string {
	switch {
	case errors.Is(err, scanner.ErrCanceled):
		return ""
	case errors.Is(err, mygo.ErrUnsupported):
		return tr("Scan on your phone, or paste a desktop connection code")
	case errors.Is(err, scanner.ErrCameraDenied):
		return tr("Allow Miya to use the camera in Settings, or paste a connection code")
	case errors.Is(err, scanner.ErrCameraUnavailable):
		return tr("Camera unavailable. Paste a desktop connection code.")
	}
	return tr("Unable to open the camera")
}

func (m *App) ConnectionLine() string {
	switch {
	case m.err != "":
		return m.err
	case m.Status != "":
		return m.Status
	case !m.Connected:
		return tr("Disconnected")
	}
	return ""
}

// isSilentReconnect reports whether the phone is actively connecting or
// recovering from a brief drop before any attempt has failed, while cached
// desktop content is already available to display.
func (m *App) isSilentReconnect() bool {
	return !m.Connected && !m.offline && m.Cancel != nil && m.err == "" && m.RetryAt.IsZero() && (len(m.State.Projects) > 0 || m.Host != "")
}

// HeaderConnectionLine returns the status shown in the home and conversation
// headers. During a brief silent reconnect it stays empty so the header does
// not flicker; Settings continues to show ConnectionLine.
func (m *App) HeaderConnectionLine() string {
	if m.isSilentReconnect() {
		return ""
	}
	return m.ConnectionLine()
}

func (m *App) revision() *ui.Signal[uint64] {
	if m.viewRevision == nil {
		m.viewRevision = ui.NewSignal[uint64](0)
	}
	return m.viewRevision
}

func (m *App) Refresh() {
	if m.viewRevision != nil {
		m.viewRevision.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (m *App) ViewRoot() {
	ctx := ui.Current()
	m.navContext = ctx
	ui.OnCleanup(func() {
		if m.navContext == ctx {
			m.navContext = nil
		}
	})
	m.watchReconnectCountdown(ctx)
	// All incoming bubbles share one lookup as the active chat changes.
	m.View.IMName = ui.NewMemo(func() string {
		m.revision().Get()
		if len(m.State.Bots) == 0 {
			return ""
		}
		return m.chatBot(m.ComposerProject()).Name
	}).Get
	m.View.IMAvatar = func(name string) (string, bool) {
		for _, v := range m.State.Bots {
			if strings.EqualFold(v.Name, name) {
				return v.Avatar, v.Builtin
			}
		}
		return "", false
	}
	type viewKey struct {
		loaded, dark bool
		link         string
		textScale    float32
	}
	ui.DynamicOn(func() viewKey {
		m.revision().Get()
		return viewKey{m.Loaded, ctx.Theme().Dark, m.Link, ctx.Preferences().TextScale}
	}, func(viewKey) { m.buildRoot() })
}

func (m *App) buildRoot() {
	c := ui.Current()
	m.restoreComposerFocus = m.composerEditor.Focused()
	if m.voice != nil && (m.voice.owner != m.voiceOwner() || !m.voicePage() || m.Menu || m.ConversationMenu || m.projectPickerOpen || m.paired.pickerOpen) {
		m.cancelVoice()
	}
	widgets.UseInterfaceLanguage()
	m.View.Md.LinkMenu = widgets.MessageLinkMenu(m.ComposerProject())
	m.textScale = ui.Untrack(c.Preferences).TextScale
	// Before SetTheme, the theme is the system's appearance.
	if dark := ui.Untrack(c.Theme).Dark; !m.themed || dark != m.Dark || m.View.Theme.FontSize != m.Font(16) {
		m.ApplyPalette(dark)
	}
	_, lightTheme := m.paletteTheme(false)
	_, darkTheme := m.paletteTheme(true)
	c.SetThemes(lightTheme, darkTheme)
	p := m.Pal
	safe := c.SafeArea()
	pageColor := func() mygostyle.Color {
		if m.Loaded && m.Link != "" {
			path := m.Router().Path()
			if path == "/" {
				return m.HomeBackground()
			} else if mobileGroupedPage(path) {
				return m.settingsBackground()
			}
		}
		return p.Bg
	}
	// MyGo uses the opaque root fill for the surrounding iOS safe area,
	// including the status bar and home indicator.
	c.Root().Style(mygostyle.Background(pageColor))
	shell := ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Background(pageColor), mygostyle.TextColor(p.ink), mygostyle.FontSize(m.Font(15)))
	if !m.Loaded || m.Link == "" {
		shell.Style(safeAreaPadding(safe))
	}
	// Keep the router full-window so it can animate pages of different
	// layouts. Each page applies the live insets to its own content.
	shell.Children(func() {
		switch {
		case !m.Loaded:
			ui.Spinner().Style(mygostyle.Margin(mygostyle.AutoMargin))
		case m.Link == "":
			m.pairView()
		default:
			nav := m.Router()
			ui.Watch(nav.Path, func(path, _ string) {
				nav.DisableEdgeSwipe = mobilePageHasDrawer(path) || path == "/desktop"
				if m.voice != nil && !m.voicePage() {
					m.cancelVoice()
				}
				if m.DesktopPage != nil && !m.DesktopPage.Floating && path != "/desktop" {
					m.CloseDesktopPage(false)
				}
			})
			path := ui.Untrack(nav.Path)
			// Drawer destinations share the edge gesture; child pages pop.
			// Remote gestures own the desktop page edges; leave with its back button.
			nav.DisableEdgeSwipe = mobilePageHasDrawer(path) || path == "/desktop"
			nav.View(func(page *ui.Route) {
				page.Page().Style(mygostyle.Background(p.Bg))
				if mobileGroupedPage(page.Path()) {
					page.Page().Style(mygostyle.Background(m.settingsBackground()))
				}
				if mobilePageHasDrawer(page.Path()) {
					m.listPage(page.Path())
					return
				}
				switch page.Path() {
				case "/settings/language":
					m.languageSettingsPage()
				case "/settings/voice":
					m.voiceSettingsPage()
				case "/settings/translation":
					m.translationSettingsPage()
				case "/automation":
					m.automationsPage(true)
				case "/automation/new":
					m.automationCreatePage()
				case "/git":
					m.projectGitPage()
				case "/web":
					m.webPage()
				case "/approval":
					m.approvalPage()
				case "/desktop":
					m.DesktopPageView()
				case "/desktop/add":
					m.addDesktopView()
				default:
					m.listPage("/")
					return
				}
				page.Page().Style(safeAreaPadding(safe))
			})
			// Leaving the remote desktop page ends its lease.
			// Push and Back update the path at once, so this runs as the page is left.
			// A floating session keeps its lease until closed or restored.
			if m.DesktopPage != nil && !m.DesktopPage.Floating && ui.Untrack(m.Router().Path) != "/desktop" {
				m.CloseDesktopPage(false)
			}
		}
	})
	m.conversationActionsSheet()
	m.trackThreadSheet()
	m.projectPickerSheet()
	m.pairedAgentPickerSheet()
	m.voiceOverlay()
	ui.DynamicOn(func() bool {
		m.revision().Get()
		return m.DesktopPage != nil && m.DesktopPage.Floating && m.Router().Path() != "/desktop"
	}, func(show bool) {
		if show {
			m.desktopFloatView()
		}
	})
	// Keep the outgoing conversation mounted until its navigation transition ends.
	if m.Nav != nil {
		ui.Watch(func() bool {
			return m.Nav.Path() == "/" && !m.Nav.Transitioning()
		}, func(home, _ bool) {
			if home && (m.Open != 0 || m.NewProject != "") {
				m.leave()
				m.Refresh()
			}
		})
	}
}

func retrySeconds(remaining time.Duration) int {
	return int((remaining + time.Second - 1) / time.Second)
}

// Keep a single timer for the current retry, even as the visible page changes.
func (m *App) watchReconnectCountdown(c *ui.Context) {
	type retry struct {
		at     time.Time
		reason string
	}
	var cancel func()
	clear := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(clear)
	ui.Watch(func() retry {
		m.revision().Get()
		return retry{m.RetryAt, m.RetryError}
	}, func(r, _ retry) {
		clear()
		if r.at.IsZero() {
			return
		}
		var update func()
		update = func() {
			remaining := r.at.Sub(c.Now())
			if remaining <= 0 {
				m.Status = tr("Reconnecting to desktop…")
			} else {
				seconds := retrySeconds(remaining)
				m.Status = fmt.Sprintf(tr("Disconnected. Retrying in %d seconds."), seconds)
				if r.reason != "" {
					m.Status += ": " + r.reason
				}
				cancel = c.After(remaining-time.Duration(seconds-1)*time.Second, update)
			}
			m.Refresh()
		}
		update()
	})
}

// circle is a round floating button, as the header's.
func (m *App) circle(key, label string, child func()) ui.Element {
	b := m.phoneCard().Style(mygostyle.Width(44), mygostyle.Height(44), mygostyle.Padding(0), mygostyle.Radius(22), mygostyle.Background(m.Pal.surface), mygostyle.Justify(mygostyle.Center)).Label(label)
	b.Children(child)
	return b
}

// pill is a rounded text button; primary fills it with the ink color.
func (m *App) pill(key, label string, primary bool) ui.Element {
	bg, fg := m.Pal.surface, m.Pal.ink
	if primary {
		bg, fg = m.Pal.ink, m.Pal.Bg
	}
	b := m.phoneButton().Style(mygostyle.MinHeight(44), mygostyle.Padding(10, 16), mygostyle.Radius(22), mygostyle.Background(bg), mygostyle.Justify(mygostyle.Center)).Label(label)
	b.Children(func() {
		ui.Text(label).Style(mygostyle.FontSize(m.Font(14)), mygostyle.FontWeight(500), mygostyle.TextColor(fg))
	})
	return b
}

func (m *App) pairView() {
	p := m.Pal
	scroll := ui.ScrollView().Key("pair-scroll").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Grow(1), mygostyle.MinHeight(0))
	scroll.Children(func() {
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MaxWidth(480), mygostyle.AlignSelf(mygostyle.Center), mygostyle.MinHeight(mygostyle.Fill), mygostyle.Justify(mygostyle.Center), mygostyle.Gap(16), mygostyle.Padding(24, 24, 40, 24)).Children(func() {
			widgets.Icon("devices", 44, p.link)
			ui.Text(tr("Connect to Miya")).Style(widgets.DisplayTitle(m.Font(26)), mygostyle.Balance(false))
			ui.Text(tr("On your computer, open Miya → Settings → Connections, choose Allow remote workspace, then scan the QR code.")).Style(mygostyle.FontSize(m.Font(15)), mygostyle.TextColor(p.muted), widgets.ProseBody(1.4))
			code := widgets.ValueSignal(&m.Paste)
			hasCode := ui.NewMemo(func() bool { return strings.TrimSpace(code.Get()) != "" })
			scanning := func() bool { m.revision().Get(); return m.scanning }
			scan := m.phoneButton().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(50), mygostyle.Padding(10, 12), mygostyle.Radius(mobileRadiusCard), mygostyle.Background(func() mygostyle.Color {
				if hasCode.Get() {
					return widgets.NavigationSelection
				}
				return widgets.ActionFill
			}), mygostyle.Justify(mygostyle.Center)).Label(tr("Scan to connect")).Disabled(scanning)
			scan.Children(func() {
				ui.Show(scanning, func() {
					ui.Spinner()
				})
				ui.Text(tr("Scan to connect")).Style(mygostyle.FontSize(m.Font(16)), mygostyle.FontWeight(600), mygostyle.MinWidth(0), mygostyle.TextAlign(mygostyle.Center), mygostyle.TextColor(func() mygostyle.Color {
					if hasCode.Get() {
						return widgets.LinkInk
					}
					return widgets.OnAction
				}))
			})
			scan.OnClick(func() {
				defer m.Refresh()
				m.scan()
			})
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Margin(8, 0, 0, 0)).Children(func() {
				ui.Text(tr("Or paste a connection code")).Style(mygostyle.FontSize(m.Font(14)), mygostyle.FontWeight(500), mygostyle.TextColor(p.muted))
				input := m.mobileInputSignal("paste", code, tr("Desktop connection code"), "miya://…", false).Keyboard(ui.KeyboardASCII).Autocorrect(false).Capitalize(ui.CapitalizeNone).ReturnKey(ui.ReturnGo)
				m.pairInput.restore(input)
				submit := func() {
					if raw := strings.TrimSpace(code.Peek()); raw != "" && !m.scanning {
						m.pair(raw)
						m.Refresh()
					}
				}
				input.OnSubmit(submit)
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Align(mygostyle.Stretch)).Children(func() {
					paste := m.phoneButton().Style(mygostyle.Grow(1), mygostyle.Basis(0), mygostyle.Padding(8, 4), mygostyle.Background(p.surface), mygostyle.Justify(mygostyle.Center)).KeepFocus().Label(tr("Paste"))
					paste.Children(func() {
						ui.Text(tr("Paste")).Style(mygostyle.FontSize(m.Font(15)), mygostyle.FontWeight(500), mygostyle.TextColor(widgets.LinkInk), mygostyle.TextAlign(mygostyle.Center))
					})
					paste.OnClick(func() {
						defer m.Refresh()
						m.pairInput.paste(input, &m.Paste, false)
					})
					connect := m.phoneButton().Style(mygostyle.Grow(1), mygostyle.Basis(0), mygostyle.Padding(8, 4), mygostyle.Justify(mygostyle.Center), mygostyle.Background(widgets.ActionFill), mygostyle.TextColor(widgets.OnAction), mygostyle.Disabled(mygostyle.Background(p.line), mygostyle.TextColor(p.muted))).Label(tr("Connect")).Disabled(func() bool { return !hasCode.Get() || scanning() })
					connect.Children(func() {
						ui.Text(tr("Connect")).Style(mygostyle.FontSize(m.Font(15)), mygostyle.FontWeight(600), mygostyle.TextAlign(mygostyle.Center))
					})
					connect.OnClick(submit)
				})
			})
			ui.DynamicOn(func() string { m.revision().Get(); return m.err }, func(message string) {
				if message != "" {
					ui.Text(message).Key("pair-error").Style(mygostyle.TextColor(p.danger), mygostyle.FontSize(m.Font(14)), mygostyle.LineHeight(1.4)).Style(widgets.Reveal)
				}
			})
			if m.desktopLoadFailed {
				m.secondaryActionButton("reload-desktops", tr("Reload desktops"), false).OnClick(func() {
					defer m.Refresh()
					go m.loadSaved()
				})
			}
		})
	})
}

func (m *App) listView(drawerVisible func() bool) {
	p := m.Pal
	// The picker closes over a mounted page. Refresh the editor's owner
	// and More together only when the selected path changes while Home is active,
	// so pushing /thread for another project does not remount Home's composer
	// behind /thread and steal m.InlineInput.
	var lastProjectPath string
	var hasProjectPath bool
	projectPath := ui.NewMemo(func() string {
		m.revision().Get()
		if m.Router().Path() != "/" && hasProjectPath {
			return lastProjectPath
		}
		lastProjectPath, hasProjectPath = m.selectedProject().Path, true
		return lastProjectPath
	})
	m.navBar(navBarOptions{
		Path: "/", Title: "Miya",
		Leading: func() {
			m.navAction("menu", tr("Desktop connections"), "layout-sidebar").Expanded(drawerVisible).OnClick(func() {
				defer m.Refresh()
				m.Menu = !m.DrawerVisible
			})
		},
		SubtitleView: func() {
			c := ui.Current()
			label := ui.NewMemo(func() string {
				m.revision().Get()
				// The full connection error is available in Settings. Keep the
				// countdown readable even between the two buttons on a narrow phone.
				if m.err == "" && !m.RetryAt.IsZero() {
					if wait := m.RetryAt.Sub(c.Now()); wait > 0 {
						return fmt.Sprintf(tr("Offline · Retrying in %ds"), retrySeconds(wait))
					}
					return tr("Reconnecting…")
				}
				return m.HeaderConnectionLine()
			})
			ui.Row().Style(mygostyle.MaxWidth(mygostyle.Percent(100)), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
				ui.Box().Key("dot").Style(mygostyle.Width(6), mygostyle.Height(6), mygostyle.NoShrink(true), mygostyle.Radius(3), mygostyle.Background(func() mygostyle.Color {
					if label.Get() == "" {
						return p.ok
					}
					return p.muted
				})).Style(widgets.HoverColors)
				ui.Text(func() string {
					if status := label.Get(); status != "" {
						return status
					}
					m.revision().Get()
					return textutil.FirstNonEmpty(strings.TrimSuffix(m.DesktopName(), ".local"), tr("Connected"))
				}).Style(widgets.TabularNums, mygostyle.MinWidth(0), mygostyle.FontSize(min(m.Font(12), 15)), mygostyle.TextColor(p.muted), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
			})
		},
		Trailing: func() {
			ui.DynamicOn(projectPath.Get, func(path string) {
				m.conversationActions(m.navAction("more", tr("More"), "dots"), path)
			})
		},
	})
	ui.DynamicOn(projectPath.Get, func(path string) {
		if path != "" {
			m.newConversationView(path, drawerVisible)
			m.composer("/", m.composerAgent)
			return
		}
		ui.Column().Style(mygostyle.Grow(1), mygostyle.Justify(mygostyle.Center), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Show(func() bool { m.revision().Get(); return m.Connected }, func() {
				ui.Text(tr("No projects on this desktop yet")).Style(mygostyle.TextColor(p.muted))
			}, func() {
				ui.Spinner()
			})
		})
	})
}

// selectedProject is where a new conversation starts: the chosen project,
// else the desktop's open project.
func (m *App) selectedProject() model.ProjectSnapshot {
	if m.Selected != "" {
		for _, p := range m.State.Projects {
			if p.Path == m.Selected {
				return p
			}
		}
	}
	return m.currentProject()
}

// listPage puts the drawer beside the list, off screen to its left. The
// row slides right as a finger pulls it from the left edge or the menu
// opens it, pushing the list aside as iOS apps' sidebars do; letting go
// settles it open or closed by where it is and how fast it was thrown.
//
// Keep an edge beside the page for opening the drawer. The scrim dismisses
// it on a tap and lets the row handle horizontal touch gestures.
func (m *App) listPage(path string) {
	c := ui.Current()
	p := m.Pal
	safe := c.SafeArea()
	screen := c.Size()
	drawerWidth := func() float32 { return min(float32(320), screen.Get().Width*0.84) }
	bounds := ui.Rect{W: drawerWidth()}
	ui.Watch(drawerWidth, func(width, _ float32) {
		bounds.W = width
		m.DrawerW = width
	})
	if m.Link == "" {
		m.Menu = false
	}
	want := float32(0)
	if m.Menu {
		want = bounds.W
	}
	if !m.DrawerDragging && m.DrawerOffset.X != want {
		// The menu button, a project or the scrim moved it: animate there.
		m.DrawerOffset = ui.Point{X: want}
	}
	ui.Box().Key("drawer-clip").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Overflow(mygostyle.Clip)).Children(func() {
		row := ui.Row().Key("drawer-row").Style(mygostyle.Width(func() float32 { return drawerWidth() + screen.Get().Width }), mygostyle.NoShrink(true), mygostyle.Height(mygostyle.Fill), mygostyle.Dynamic(func() mygostyle.Attr { return mygostyle.Margin(0, 0, 0, -drawerWidth()) }), mygostyle.Align(mygostyle.Stretch), mygostyle.Background(p.Drawer))
		// The drawer is always drawn by a finger sliding along the edge of the
		// page; a control that drags its own value, such as the effort bar's
		// track, keeps the drags it starts on it (mygo's touch layer).
		offset := widgets.ValueSignal(&m.DrawerOffset)
		shownOffset := ui.NewSignal(m.DrawerOffset)
		dragging := ui.NewSignal(false)
		ui.Watch(func() float32 {
			m.revision().Get()
			if m.Menu {
				return drawerWidth()
			}
			return 0
		}, func(x, _ float32) {
			offset.Set(ui.Point{X: x})
			// Give feedback when a tap or released swipe changes the target,
			// before the drawer finishes its animation.
			if m.drawerFeedbackOpen != m.Menu {
				m.drawerFeedbackOpen = m.Menu
				mobileFeedback(mygo.Haptics.Light)
			}
		})
		row.Draggable(offset, ui.DraggableOptions{
			Axis:  mygostyle.Horizontal,
			Shown: shownOffset, Dragging: dragging,
			OnDragEnd: func(_ ui.Point) {
				m.Menu = offset.Peek().X > bounds.W/2
				m.Refresh()
			},
			Bounds: &bounds,
			// Shown within its bounds: a throw's spring overshoots its rest,
			// which swung the page far past the left edge as the drawer closed.
			Rigid: true,
			Snap: func(p ui.Point) ui.Point {
				if p.X > bounds.W/2 {
					return ui.Point{X: bounds.W}
				}
				return ui.Point{}
			},
			Animation: drawerMotion,
		})
		shown := func() float32 {
			w := drawerWidth()
			if w <= 0 {
				return 0
			}
			return max(0, min(1, shownOffset.Get().X/w))
		}
		drawerVisible := func() bool { return shown() > 0.001 }
		drawerSettledOpen := func() bool {
			w := drawerWidth()
			return !dragging.Get() && offset.Get().X >= w && shownOffset.Get().X >= w-0.5
		}
		ui.Watch(drawerVisible, func(visible, _ bool) {
			m.DrawerVisible = visible
			if visible && !m.quotaDrawerShown && m.Connected && m.Conn != nil {
				m.sendPhoneAction(remote.Request{Op: "quota"})
			}
			if !visible {
				m.QuotaOpen = false
			}
			m.quotaDrawerShown = visible
		})
		ui.Watch(dragging.Get, func(active, _ bool) {
			m.DrawerDragging = active
			// A horizontal drag bypasses the scroll pan that runs KeyboardDismiss.
			if active {
				c.Blur()
			}
		})
		row.Children(func() {
			// mygo rechecks the touch origin on every move. Keep the list
			// sliding under that point from taking over a horizontal drag.
			ui.Column().Key("drawer").IgnoreInput(dragging.Get).Style(mygostyle.Width(drawerWidth), mygostyle.Height(mygostyle.Fill), mygostyle.Background(p.Drawer), mygostyle.Dynamic(func() mygostyle.Attr {
				a := safe.Get()
				return mygostyle.Padding(a.Top+12, 14, a.Bottom+16, a.Left+14)
			}), mygostyle.Gap(12)).Children(func() {
				ui.Show(func() bool { return drawerVisible() || dragging.Get() }, func() {
					m.drawerContent(drawerSettledOpen)
				})
			})
			background := m.HomeBackground()
			if path != "/" {
				background = p.Bg
			}
			if mobileGroupedPage(path) {
				background = m.settingsBackground()
			}
			bg := func() mygostyle.Color {
				if m.Dark {
					return background.Mix(mygostyle.Hex("#141414"), shown())
				}
				return background
			}
			// Keep the same clip while moving, and restore the resting page
			// continuously instead of changing its surface on the final frame.
			main := ui.Column().Key("main").Style(mygostyle.Width(func() float32 { return screen.Get().Width }), mygostyle.Height(mygostyle.Fill), mygostyle.Background(bg), safeAreaPadding(safe), mygostyle.Overflow(mygostyle.Clip), mygostyle.Dynamic(func() mygostyle.Attr { return mygostyle.Radius(32*shown(), 0, 0, 32*shown()) }))
			main.Children(func() {
				switch path {
				case "/thread":
					m.threadView(drawerVisible, bg)
				case "/bots":
					ui.Show(func() bool {
						return m.Router().Path() == "/bots" || m.Router().Transitioning()
					}, m.botsPage)
				case "/memory":
					m.memoryPage()
				case "/automations":
					m.automationsPage(false)
				case "/settings":
					m.settingsView()
				case "/desktops":
					m.desktopsView()
				default:
					m.listView(drawerVisible)
				}
				ui.Show(func() bool { return shown() > 0.001 }, func() {
					ui.Box().Key("scrim").Label(tr("Close sidebar")).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.Background(func() mygostyle.Color {
						return mygostyle.RGBA(0, 0, 0, 0.45*shown())
					})).OnClick(func() {
						m.Menu = false
						m.Refresh()
					})
				}, func() {
					ui.Box().Key("edge").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Left(0), mygostyle.Bottom(0), mygostyle.Width(24))
				})
			})
		})

	})
}

// drawerContent is the drawer: the desktop, its agent quotas, the
// projects to show, and the connection's actions.
func (m *App) drawerContent(settledOpen func() bool) {
	c := ui.Current()
	p := m.Pal
	if m.drawerBrowseScroll == nil {
		m.drawerBrowseScroll = ui.NewScrollState()
	}
	if m.drawerSearchScroll == nil {
		m.drawerSearchScroll = ui.NewScrollState()
	}
	query := widgets.ValueSignal(&m.DrawerQuery)
	ui.Watch(func() string {
		m.revision().Get()
		return m.DrawerQuery
	}, func(v, _ string) {
		if query.Peek() != v {
			query.Set(v)
		}
	})
	searchOpen := func() bool {
		m.revision().Get()
		return m.DrawerSearch
	}
	searchActive := func() bool {
		return searchOpen() && strings.TrimSpace(query.Get()) != ""
	}
	ui.Watch(searchActive, func(active, prev bool) {
		if active && !prev {
			m.drawerSavedScrollY = m.drawerBrowseScroll.Y()
			m.drawerWasSearching = true
		} else if !active && prev && m.drawerWasSearching {
			saved := m.drawerSavedScrollY
			m.drawerWasSearching = false
			m.drawerBrowseScroll.ScrollTo(0, saved)
		}
	})
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 10, 0, 10), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.DynamicOn(m.revision().Get, func(_ uint64) { m.drawerDesktopSwitcher() })
		label := func() string {
			m.revision().Get()
			if m.DrawerSearch {
				return tr("Close search")
			}
			return tr("Search projects and conversations")
		}
		m.circle("search", label(), func() { widgets.Icon("search", 22, p.ink) }).Label(label).OnClick(func() {
			defer m.Refresh()
			if !m.DrawerSearch {
				m.drawerSavedScrollY = m.drawerBrowseScroll.Y()
			}
			m.DrawerSearch = !m.DrawerSearch
			query.Set("")
			if !m.DrawerSearch && m.drawerWasSearching {
				saved := m.drawerSavedScrollY
				m.drawerWasSearching = false
				m.drawerBrowseScroll.ScrollTo(0, saved)
			}
		})
	})
	ui.Show(searchOpen, func() {
		// The field opens down from the switcher, as a search bar does; it
		// takes the focus as it starts to show.
		ui.Box().Key("drawer-query-wrap").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 10, 0, 10)).Style(widgets.Disclosure).Children(func() {
			var cancelDeep func()
			ui.OnCleanup(func() {
				if cancelDeep != nil {
					cancelDeep()
					cancelDeep = nil
				}
			})
			search := ui.TextInput(query).Placeholder(tr("Search projects, history, or memory")).ReturnKey(ui.ReturnSearch).Capitalize(ui.CapitalizeNone)
			search.Key("drawer-query").Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(44), mygostyle.Padding(10, 12), mygostyle.Radius(12), mygostyle.Background(p.surface), mygostyle.BorderWidth(0), mygostyle.BorderColor(p.surface), mygostyle.FontSize(m.Font(16))).Label(tr("Search projects and conversations")).AutoFocus().KeyboardDismiss()
			search.OnChange(func() {
				if cancelDeep != nil {
					cancelDeep()
					cancelDeep = nil
				}
				q := query.Peek()
				if len([]rune(strings.TrimSpace(q))) < 2 {
					m.requestOmnibarSearch(q)
					return
				}
				cancelDeep = c.After(110*time.Millisecond, func() {
					m.requestOmnibarSearch(q)
				})
			})
			search.OnSubmit(func() {
				if cancelDeep != nil {
					cancelDeep()
					cancelDeep = nil
				}
				m.requestOmnibarSearch(query.Peek())
				c.Blur()
			})
		})
	})
	if m.err != "" {
		ui.Text(m.err).Key("drawer-error").Style(mygostyle.Padding(0, 10, 0, 10), mygostyle.FontSize(m.Font(13)), mygostyle.TextColor(widgets.Danger), mygostyle.LineHeight(1.4)).Style(widgets.Disclosure)
	}
	m.drawerQuotas(settledOpen)

	// Reserve touch drags before the conversation buttons take their presses.
	// A finger's pan comes to this handler first, as a precise scroll;
	// stationary taps press the buttons, and vertical scrolls go on to the list.
	// Keep the browse ScrollView mounted while searching so clearing or closing
	// search returns to the exact prior scroll offset.
	drawerSwipeClose := func(ev ui.ScrollEvent) bool {
		if ev.Precise && !ev.Momentum && ev.DX > 8 && ev.DX > max(ev.DY, -ev.DY) {
			m.Menu = false
			m.Refresh()
			return true
		}
		return false
	}
	ui.Box().Key("drawer-list-host").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Grow(1), mygostyle.MinHeight(0)).Style(widgets.Follow).Children(func() {
		drawerList := ui.ScrollView().Key("drawer-projects").TrackScroll(m.drawerBrowseScroll).KeyboardDismiss().
			Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).
			IgnoreInput(searchActive).AccessHidden(searchActive)
		widgets.ScrollbarsWhileScrolling(drawerList)
		drawerList.OnScroll(drawerSwipeClose).Children(func() {
			ui.Column().Key("drawer-browse").Style(mygostyle.Width(mygostyle.Fill), widgets.CrossFade).Children(func() {
				automations := m.phoneButton().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(48), mygostyle.Padding(0, 10), mygostyle.Gap(12), mygostyle.Radius(12)).Label(tr("Automations"))
				automations.Children(func() {
					widgets.Icon("clock", 21, p.ink)
					ui.Text(tr("Automations")).Style(mygostyle.FontSize(m.Font(17)), mygostyle.FontWeight(400))
				})
				automations.OnClick(func() {
					defer m.Refresh()
					m.Autos.RequestedAt = time.Time{}
					m.OpenDrawerPage("/automations")
				})
				ui.Box().Key("navigation-separator").Style(mygostyle.Height(4))
				ui.Show(func() bool {
					m.revision().Get()
					return m.State.BotsSupported
				}, m.drawerBots)
				m.drawerActivity()
				m.drawerRecent()
				ui.Text(tr("Projects")).Key("projects-title").Style(mygostyle.FontSize(m.Font(13)), mygostyle.FontWeight(500), mygostyle.TextColor(p.muted), mygostyle.Padding(0, 10), mygostyle.Margin(6, 0, 4, 0))
				ui.Watch(func() bool {
					m.revision().Get()
					return !m.projectsExpanded && len(m.State.Projects) > 0
				}, func(initialize, _ bool) {
					if initialize {
						m.ExpandedProject, m.projectsExpanded = m.selectedProject().Path, true
						m.Refresh()
					}
				})
				projectGroups := ui.NewMemoFunc(func() struct{ pinned, unpinned []model.ProjectSnapshot } {
					m.revision().Get()
					pinned, unpinned := projectregistry.SplitPinnedSnapshots(m.State.Projects)
					return struct{ pinned, unpinned []model.ProjectSnapshot }{pinned, unpinned}
				}, nil)
				ui.Show(func() bool { return len(projectGroups.Get().pinned) == 0 }, func() {
					ui.ForStore(func() []model.ProjectSnapshot {
						return projectGroups.Get().unpinned
					}, func(p model.ProjectSnapshot) string { return p.Path }, m.drawerProject)
				}, func() {
					ui.ForStore(func() []model.ProjectSnapshot {
						return projectGroups.Get().pinned
					}, func(p model.ProjectSnapshot) string { return p.Path }, m.drawerProject)
					ui.Show(func() bool { return len(projectGroups.Get().unpinned) > 0 }, func() {
						expanded := func() bool {
							m.revision().Get()
							return m.OtherProjectsExpanded
						}
						ui.Column().Key("other-projects").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Margin(4, 0, 0, 0), widgets.Disclosure).Children(func() {
							toggle := m.phoneButtonBase().Key("other-projects-toggle").
								Role(ui.RoleDisclosure).Expanded(expanded).
								Label(func() string { return fmt.Sprintf(tr("Other projects (%d)"), len(projectGroups.Get().unpinned)) }).
								Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(44), mygostyle.Padding(0, 10), mygostyle.Gap(8), mygostyle.Radius(10), widgets.HoverColors, mygostyle.Pressed(mygostyle.Background(p.surface)))
							toggle.Children(func() {
								ui.Text(func() string { return fmt.Sprintf(tr("Other projects (%d)"), len(projectGroups.Get().unpinned)) }).
									Style(mygostyle.FontSize(m.Font(13)), mygostyle.FontWeight(500), mygostyle.TextColor(p.muted), mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
								ui.Row().Key("chevron-slot").Style(mygostyle.Width(16), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Children(func() {
									widgets.Turn(widgets.Icon("chevron-right", 12, p.muted).Key("chevron"), expanded, 90)
								})
							})
							toggle.OnClick(func() {
								m.OtherProjectsExpanded = !m.OtherProjectsExpanded
								m.Refresh()
							})
							ui.Show(expanded, func() {
								ui.Column().Key("other-projects-list").Style(mygostyle.Width(mygostyle.Fill), widgets.Disclosure).Children(func() {
									ui.ForStore(func() []model.ProjectSnapshot {
										return projectGroups.Get().unpinned
									}, func(p model.ProjectSnapshot) string { return p.Path }, m.drawerProject)
								})
							})
						})
					})
				})
			})
		})

		ui.Show(searchActive, func() {
			searchList := ui.ScrollView().Key("drawer-search-scroll").TrackScroll(m.drawerSearchScroll).KeyboardDismiss().
				Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.Left(0), mygostyle.Background(p.Drawer))
			widgets.ScrollbarsWhileScrolling(searchList)
			searchList.OnScroll(drawerSwipeClose).Children(func() {
				ui.Column().Key("drawer-search").Style(mygostyle.Width(mygostyle.Fill), widgets.CrossFade).Children(func() {
					matchedProjects := ui.NewMemoFunc(func() []model.ProjectSnapshot {
						m.revision().Get()
						return projectregistry.MatchingProjects(m.State.Projects, strings.TrimSpace(query.Get()))
					}, nil)
					matches := ui.NewMemoFunc(func() []appmodel.ThreadReference {
						m.revision().Get()
						return appmodel.MatchingThreadRefs(m.allPhoneProjects(), 0, strings.TrimSpace(query.Get()))
					}, nil)
					ui.Show(func() bool { return len(matchedProjects.Get()) > 0 }, func() {
						ui.Text(tr("Projects")).Key("search-projects-heading").Style(mygostyle.FontSize(m.Font(13)), mygostyle.FontWeight(500), mygostyle.TextColor(p.muted), mygostyle.Padding(4, 10))
						ui.ForStore(matchedProjects, func(proj model.ProjectSnapshot) string { return proj.Path }, func(proj *ui.Store[model.ProjectSnapshot]) {
							path := proj.Peek().Path
							name := proj.Select(func(p *model.ProjectSnapshot) string { return p.Name })
							ui.Row().Key("search-project:" + path).Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(48), mygostyle.Padding(0, 4, 0, 10), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
								openBtn := m.phoneButtonBase().Key("open").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.MinHeight(44), mygostyle.Padding(0, 6), mygostyle.Gap(10), mygostyle.Radius(10), widgets.HoverColors, mygostyle.Pressed(mygostyle.Background(p.surface))).
									Label(func() string { return tr("Project ") + name.Get() })
								openBtn.Children(func() {
									m.drawProjectIconFrom(proj.Get)
									ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(1)).Children(func() {
										ui.Text(name).Style(mygostyle.FontSize(m.Font(15)), mygostyle.FontWeight(500), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
										ui.Show(func() bool { return len(proj.Get().Threads) == 0 }, func() {
											ui.Text(tr("No conversations yet")).Style(mygostyle.FontSize(m.Font(12)), mygostyle.TextColor(p.muted), mygostyle.SingleLine(true))
										})
									})
								})
								openBtn.OnClick(func() {
									defer m.Refresh()
									c.Blur()
									if len(proj.Peek().Threads) == 0 {
										m.StartConversation(path, m.composerAgent())
										return
									}
									m.DrawerSearch, m.DrawerQuery = false, ""
									m.Selected, m.ExpandedProject, m.projectsExpanded = path, path, true
									if !proj.Peek().Pinned {
										m.OtherProjectsExpanded = true
									}
								})
								newBtn := m.phoneButtonBase().Key("new").Style(mygostyle.Width(44), mygostyle.Height(44), mygostyle.NoShrink(true), mygostyle.Radius(10), mygostyle.Justify(mygostyle.Center), mygostyle.Align(mygostyle.Center), widgets.HoverColors, mygostyle.Pressed(mygostyle.Background(p.surface))).
									Label(func() string { return tr("New thread") + " · " + name.Get() })
								newBtn.Children(func() {
									widgets.Icon("edit", 18, p.link)
								})
								newBtn.OnClick(func() {
									defer m.Refresh()
									c.Blur()
									m.StartConversation(path, m.composerAgent())
								})
							})
						})
					})
					ui.Show(func() bool { return len(matches.Get()) > 0 }, func() {
						ui.Show(func() bool { return len(matchedProjects.Get()) > 0 }, func() {
							ui.Text(tr("Conversations")).Key("search-threads-heading").Style(mygostyle.FontSize(m.Font(13)), mygostyle.FontWeight(500), mygostyle.TextColor(p.muted), mygostyle.Padding(8, 10, 4, 10))
						})
						ui.ForStore(matches, func(match appmodel.ThreadReference) int { return match.ID }, func(match *ui.Store[appmodel.ThreadReference]) {
							m.drawerThread(func() model.Thread { return match.Get().Thread })
						})
					})
					ui.Dynamic(func() {
						m.revision().Get()
						q := strings.TrimSpace(query.Get())
						seen := make(map[int]bool, len(matches.Get()))
						for _, mt := range matches.Get() {
							seen[mt.ID] = true
						}
						deepShown := m.drawDrawerDeepSearch(q, seen, c.Blur)
						if len(matchedProjects.Get()) == 0 && len(matches.Get()) == 0 && !deepShown {
							ui.Text(tr("No matching projects or conversations")).Style(mygostyle.Padding(12, 10), mygostyle.FontSize(m.Font(14)), mygostyle.TextColor(p.muted))
						}
					})
				})
			})
		})
	})
	ui.Row().Key("drawer-footer").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 10, 0, 10), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
		newThread := m.phoneButton().Style(mygostyle.MinWidth(0), mygostyle.Shrink(1), mygostyle.MinHeight(46), mygostyle.Padding(0, 18), mygostyle.Gap(10), mygostyle.Radius(23), mygostyle.Background(p.ink), mygostyle.TextColor(p.Bg)).Label(tr("New thread"))
		newThread.Children(func() {
			widgets.Icon("edit", 20, p.Bg)
			label := ui.Text(tr("New thread")).Style(mygostyle.FontSize(m.Font(16)), mygostyle.FontWeight(600), mygostyle.MinWidth(0), mygostyle.Shrink(1), mygostyle.Ellipsis("…"))
			if m.textScale > 1.3 {
				label.Style(mygostyle.MaxLines(2))
			} else {
				label.Style(mygostyle.SingleLine(true))
			}
		})
		newThread.OnClick(func() {
			defer m.Refresh()
			m.StartConversation(m.selectedProject().Path, m.composerAgent())
		})
		ui.Spacer()
		m.circle("settings", tr("Settings"), func() { widgets.Icon("settings", 21, p.ink) }).Style(mygostyle.Width(46), mygostyle.Height(46), mygostyle.Radius(23)).OnClick(func() {
			defer m.Refresh()
			m.OpenDrawerPage("/settings")
		})
	})
}

// drawerMotion settles the drawer as iOS does: a spring that does not
// bounce, keeping the speed of a throw.
var drawerMotion = ui.Animation{Duration: 280 * time.Millisecond, Ease: ui.EaseOut}

// showProject selects the phone's workspace and toggles its conversation list.
func (m *App) ShowProject(path string) {
	m.Selected, m.projectsExpanded = path, true
	if m.ExpandedProject == path {
		m.ExpandedProject = ""
	} else {
		m.ExpandedProject = path
	}
}

func (m *App) threadView(drawerVisible func() bool, pageBg func() mygostyle.Color) {
	p := m.Pal
	type threadHeading struct {
		title, subtitle, project, botID string
	}
	// Switching conversations keeps the /thread page mounted.
	heading := ui.NewMemo(func() threadHeading {
		m.revision().Get()
		var title, agent string
		var project model.ProjectSnapshot
		if m.Open == 0 {
			title, agent, project = tr("New conversation"), m.composerAgent(), m.project(m.NewProject)
		} else {
			cur := m.Viewer.Current()
			if cur.ID != m.Open {
				cur = model.Thread{ID: m.Open}
			}
			listed, proj := m.listedSession(cur)
			title = textutil.FirstNonEmpty(listed.Title, m.Title, tr("Conversations"))
			agent = textutil.FirstNonEmpty(cur.Agent, model.ThreadAgent(listed))
			project = proj
			if project.Path == "" && m.NewProject != "" {
				project = m.project(m.NewProject)
			}
		}
		b := m.chatBot(project.Path)
		projectName := project.Name
		if b.ID != "" {
			// The bot's home is named after the bot, already shown as the title.
			title, projectName = b.Name, ""
		}
		subtitle := projectName
		if b.Paused {
			subtitle = tr("Paused")
		} else if agent != "" {
			subtitle = appmodel.AgentName(agent)
			if d := m.activeAgentDevice(); d.ID != "" {
				if d.ProfileName != "" {
					subtitle += " · " + d.ProfileName
				}
				subtitle += " · " + m.pairedDeviceDisplayName(d)
			} else if pid := m.composerProfileID(agent); pid != "" && pid != profile.LegacyID(agent) {
				if v, ok := m.profileView(pid); ok && v.Name != "" {
					subtitle += " · " + v.Name
				}
			}
			if projectName != "" {
				subtitle += " · " + projectName
			}
		}
		return threadHeading{
			title:    msgfmt.NativeText(title),
			subtitle: textutil.FirstNonEmpty(m.HeaderConnectionLine(), subtitle),
			project:  project.Path,
			botID:    b.ID,
		}
	})
	ui.DynamicOn(heading.Get, func(h threadHeading) {
		m.navBar(navBarOptions{
			Path:          "/thread",
			Title:         h.title,
			Subtitle:      h.subtitle,
			TrailingCount: 1,
			Trailing: func() {
				if h.botID != "" {
					m.navAction("bot-settings", tr("Bot settings"), "settings").OnClick(func() {
						defer m.Refresh()
						m.openBotDetailMobile(h.botID)
						m.OpenDrawerPage("/bots")
					})
					return
				}
				more := m.navAction("more", tr("More"), "dots")
				m.conversationActions(more, h.project)
			},
		})
	})
	// In a conversation the messages scroll under the composer, which
	// floats over their bottom; a new or pending one keeps it below them.
	pendingThread := func() (model.Thread, bool) {
		m.revision().Get()
		return m.PendingSendThread(m.Viewer.Current())
	}
	floating := ui.NewMemo(func() bool {
		t, pending := pendingThread()
		if pending || m.Open == 0 {
			return false
		}
		// A bot can already have a session before the first message.
		empty := t.HistoryLoaded && !t.Busy && !t.Loading && t.Status == "" && len(t.Messages) == 0
		return !empty || m.View.IMName() == ""
	})
	// Only the opaque part of the floating bar obscures the last message.
	composerHeight := ui.NewSignal[float32](0)
	ui.Column().Key("conversation-body").Style(mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Width(mygostyle.Fill)).Children(func() {
		m.botSummaryBannerMobile()
		ui.Column().KeyboardDismiss().Style(mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Width(mygostyle.Fill)).Children(func() {
			ui.DynamicOn(floating.Get, func(floating bool) {
				if floating {
					m.View.MessageListWithOverlay(m.Viewer.Current, func() float32 {
						return max(composerHeight.Get(), 88)
					})
					return
				}
				ui.Show(func() bool {
					_, pending := pendingThread()
					return pending
				}, func() {
					m.View.MessageList(func() model.Thread {
						thread, _ := pendingThread()
						return thread
					})
					ui.Dynamic(func() {
						m.revision().Get()
						m.pendingSendStatus()
					})
				}, func() {
					ui.DynamicOn(func() string { return heading.Get().project }, func(path string) {
						m.newConversationView(path, drawerVisible)
					})
				})
			})
		})
		// The bar moves with the composer's box as it opens and closes, on
		// the same spring: the box grows up from the page's bottom.
		bar := ui.Column().Key("composer-overlay").Style(mygostyle.Width(mygostyle.Fill)).Style(m.composerMorph())
		// The parent already stops at the safe edge while the keyboard animates.
		bar.Style(mygostyle.Dynamic(func() mygostyle.Attr {
			if !floating.Get() {
				return mygostyle.Attr{}
			}
			fade := min(1, composerFade/max(composerHeight.Get(), composerFade))
			fill := p.Bg
			if pageBg != nil {
				fill = pageBg()
			}
			return mygostyle.Of(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.Padding(composerFade, 0, 0, 0),
				ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
					{Color: fill.Alpha(0), At: 0}, {Color: fill.Alpha(0.85), At: fade * 0.6}, {Color: fill, At: fade},
				}}))
		}))
		ui.Watch(bar.Size().Get, func(size, _ ui.Size) {
			composerHeight.Set(size.Height)
		})
		bar.Children(func() {
			m.View.Footer()
			// Streaming can continue while a question is on screen. Only play
			// the card's entrance when the request actually arrives.
			ui.For(func() []interaction.Request {
				m.revision().Get()
				return m.ApprovalsFor(m.Viewer.Current().ServerID)
			}, func(a interaction.Request) string { return string(a.ID) }, func(a interaction.Request) {
				if inComposer(a) {
					return
				}
				ui.Column().Key("approval:"+string(a.ID)).Style(mygostyle.Width(mygostyle.Fill), widgets.Reveal).Children(func() {
					if a.Kind() == interaction.Questions {
						m.approvalCard(a)
						return
					}
					ui.DynamicOn(m.revision().Get, func(uint64) { m.approvalCard(a) })
				})
			})
			m.composer("/thread", m.activeComposerAgent)
		})
		m.View.AgentOverlay()
	})
}

func (m *App) newConversationView(project string, drawerVisible func() bool) {
	if b := m.chatBot(project); b.ID != "" {
		ui.Dynamic(func() {
			m.revision().Get()
			widgets.BotWelcomeInteractive(m.chatBot(project), m.State.Bots, m.Font(16), true, func(prompt string) {
				m.Draft = prompt
				m.Refresh()
			})
		})
		return
	}
	c := ui.Current()
	p := m.Pal
	projectName := ui.NewMemo(func() string {
		m.revision().Get()
		return m.project(project).Name
	})
	items := ui.NewMemoFunc(func() []homeActivityItem {
		m.revision().Get()
		return m.homeActivityItems()
	}, slices.Equal[[]homeActivityItem])
	hasActivity := ui.NewMemo(func() bool { return len(items.Get()) > 0 })
	intro := ui.ScrollView().Key("draft-intro").KeyboardDismiss().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0))
	// Keep the page intact as it slides, but only expose the drawer's copy
	// of each conversation to input and assistive technology.
	intro.IgnoreInput(drawerVisible).AccessHidden(drawerVisible)
	intro.Children(func() {
		// Size the greeting against the viewport, independently of the live
		// activity list. Both can still scroll when the keyboard takes the space.
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(mygostyle.Percent(52)), mygostyle.Justify(mygostyle.Center), mygostyle.Align(mygostyle.Center), mygostyle.Padding(16, 20)).Children(func() {
			ui.DynamicOn(func() string {
				m.revision().Get()
				return m.composerAgent()
			}, func(id string) {
				if id != "" {
					widgets.AgentIcon(id, 52)
				}
			})
			ui.Text(tr("Let’s build")).Style(widgets.DisplayTitle(m.Font(16)+10), mygostyle.LetterSpacing(0), mygostyle.Margin(12, 0, 0, 0), mygostyle.TextAlign(mygostyle.Center))
			pick := m.phoneButton().Style(mygostyle.MaxWidth(mygostyle.Percent(100)), mygostyle.Padding(2, 10), mygostyle.Gap(6), mygostyle.Background(mygostyle.Transparent)).Label(tr("Select project")).Description(projectName)
			pick.Children(func() {
				widgets.Icon("folder", 17, p.muted)
				ui.Text(projectName).Style(mygostyle.MinWidth(0), mygostyle.FontSize(m.Font(16)), mygostyle.FontWeight(500), mygostyle.TextColor(p.muted), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
				widgets.Icon("chevron-down", 14, p.muted)
			})
			pick.OnClick(func() {
				defer m.Refresh()
				c.Blur()
				mobileFeedback(mygo.Haptics.Selection)
				m.projectPickerOpen, m.projectPickerQuery = true, ""
			})
			m.newConversationPairedPicker(project)
		})
		ui.Show(hasActivity, func() { m.homeActivityCards(items.Get) })
	})
}

func (m *App) composerAgent() string {
	if m.Open == 0 && m.paired.selectedDevice.ID != "" && m.paired.selectedOption.Agent != "" && m.chatBot(m.ComposerProject()).ID == "" {
		return m.paired.selectedOption.Agent
	}
	for _, id := range []string{m.NewAgent, m.State.Agent} {
		if id == "" {
			continue
		}
		if m.State.Agents == nil || slices.ContainsFunc(m.State.Agents, func(a phoneproto.AgentOptions) bool { return a.Agent == id }) {
			return id
		}
	}
	for _, id := range m.availableAgentIDs() {
		return id
	}
	return ""
}

// composerFade is the room over the floating composer where the messages
// scrolling under it fade out.
const composerFade = 18

// composer is the floating message box: the agent, the text, the model's
// effort, and a button that sends, or stops a running turn.
func (m *App) composer(route string, agent func() string) {
	type composerKey struct {
		agent, profile, approval string
		device                   string
		pairedModels             int
		pairedLoading            bool
		pairedProblem            string
		bot                      botComposer
		mode                     composerMode
		moreApprovals            int
		locked                   bool
		inactive                 bool
		claim                    int
	}
	var lastKey composerKey
	var hasKey bool
	var wasInactive bool
	ui.DynamicOn(func() composerKey {
		m.revision().Get()
		if m.Router().Path() != route {
			wasInactive = true
			if hasKey {
				return lastKey
			}
			return composerKey{inactive: true}
		}
		ag := agent()
		d := m.activeAgentDevice()
		key := composerKey{
			agent:  ag,
			device: d.ID + ":" + d.ProfileID + ":" + d.Name,
			mode:   m.compose,
			claim:  lastKey.claim,
		}
		if wasInactive {
			wasInactive = false
			key.claim++
		}
		if d.ID != "" {
			key.pairedModels = len(m.pairedAgentOptions(d, ag).Models)
			key.pairedLoading = m.paired.loading
			key.pairedProblem = m.paired.problem
		}
		if len(m.State.Bots) > 0 {
			key.bot = m.botComposer()
		}
		if m.compose == composeModels || m.compose == composePermissions {
			key.profile = m.composerProfileID(ag)
			key.locked = m.threadSwitchLocked()
		}
		if m.Open != 0 {
			if request, more, ok := m.composerRequest(); ok {
				key.approval, key.moreApprovals = phoneproto.ApprovalFingerprint(request), more
			}
		}
		lastKey, hasKey = key, true
		return key
	}, func(key composerKey) {
		if key.inactive {
			return
		}
		m.renderComposer(route, key.agent, key.bot)
	})
}

func (m *App) renderComposer(route, agent string, chat botComposer) {
	if m.Open == 0 && agent == "" {
		ui.Text(tr("Sign in to an agent")).Style(mygostyle.Padding(12), mygostyle.TextAlign(mygostyle.Center), mygostyle.TextColor(m.Pal.muted))
		return
	}
	c := ui.Current()
	p := m.Pal
	busy := ui.NewMemo(func() bool {
		m.revision().Get()
		if m.Open == 0 {
			return false
		}
		if t := m.Viewer.Current(); t.ID == m.Open {
			return t.Busy
		}
		t, _ := m.find(m.Open)
		return t.Busy
	})
	m.InlineInput.Commands, _ = m.composerCommands(agent, m.ComposerProject())
	owner := fmt.Sprintf("%s:%s:%d:%s", route, m.ComposerProject(), m.Open, agent)
	if m.InlineInput.Doc != nil && m.InlineInput.Owner == owner {
		m.InlineInput.Sync(m.Draft, func(text string) { m.Draft = text })
	}
	padding := mygostyle.Dynamic(func() mygostyle.Attr {
		m.revision().Get()
		top := float32(6)
		if len(m.Outbox) > 0 || m.View.TurnStatusVisible(m.Viewer.Current()) {
			top = 0
		}
		return mygostyle.Padding(top, 12, 10, 12)
	})
	// Keyed: what comes before it in the bar (the turn's status, approvals)
	// comes and goes, and must not move the editor to another identity, which
	// would take its focus and close the keyboard.
	ui.Column().Key("composer-column").Style(mygostyle.Width(mygostyle.Fill), padding, mygostyle.Gap(6)).Children(func() {
		ui.DynamicOn(m.revision().Get, func(_ uint64) {
			if m.SendErr != "" {
				ui.Text(m.SendErr).Key("send-error").Style(mygostyle.FontSize(m.Font(13)), mygostyle.TextColor(widgets.Danger), mygostyle.Margin(0, 8)).Style(widgets.Reveal)
			}
			m.commandMenu(agent, m.ComposerProject())
			m.threadMenu(m.ComposerProject())
		})
		// Keep the queue mounted across stream updates so its entrance
		// animation only runs when the queue appears.
		m.queueView(busy, chat.group)
		// Switching threads reuses this composer, but each task list
		// needs its own scroll position and action targets.
		ui.DynamicOn(m.Viewer.Active, m.taskStatus)
		m.collaborationTasks()
		ui.DynamicOn(m.revision().Get, func(_ uint64) {
			if hint := m.InlineInput.CommandHint(); hint != "" {
				ui.Text(hint).Style(mygostyle.FontSize(m.Font(12)), mygostyle.TextColor(p.muted), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 10))
			}
		})
		// A little translucent: what scrolls under the composer shows through.
		m.noteCompose()
		request, moreRequests, asking := m.composerRequest()
		box := ui.Column().Key("composer-box").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(6, 6, 6, 10), mygostyle.Background(m.composerSurface()), mygostyle.BorderWidth(1), mygostyle.BorderColor(m.composerEdge()), mygostyle.Radius(26), mygostyle.Overflow(mygostyle.Clip)).Style(m.composerMorph())
		if asking || m.compose == composeModels || m.compose == composePermissions {
			box.Style(mygostyle.Padding(10, 10, 6, 10)).Style(mygostyle.Radius(30))
		}
		box.Children(func() {
			if asking {
				m.requestPanel(request, moreRequests)
			}
			switch m.compose {
			case composeModels, composePermissions:
				m.composerPanel(agent)
				return
			case composeEffort:
				m.effortBar(agent)
				return
			}
			opts := m.SendOptions(agent)
			selected := mobileSelectedModel(m.agentOptions(agent), opts.Model)
			modelName := textutil.FirstNonEmpty(mobileModelLabel(selected), appmodel.AgentName(agent))
			effort := textutil.FirstNonEmpty(opts.Effort, selected.DefaultEffort)
			effortName := mobileEffortLabel(effort)
			// AUTO while the agent thinks as it does by default, as Claude
			// Code and pi do until a level is chosen.
			effort = effortCode(effort)
			effortPitch := m.Font(1.9)
			// Leave the editor room for the model name even at larger text sizes.
			effortWidth := min(dotWidth(effort, effortPitch), c.Size().Peek().Width/5)
			levels, _ := m.effortLevels(agent)
			hasDraft := ui.NewMemo(func() bool {
				m.revision().Get()
				return strings.TrimSpace(m.Draft) != "" || len(m.Images) > 0
			})
			awaitingUser := ui.NewMemo(func() bool {
				m.revision().Get()
				return m.threadAwaitsUser()
			})
			steerAvailable := func() bool {
				return !chat.group && busy.Get() && hasDraft.Get() && !asking && !awaitingUser.Get() && m.activeAgentDevice().ID == ""
			}
			showEffort := func() bool {
				return chat.id == "" && len(levels) > 0 && c.Size().Get().Width >= 360 && m.textScale <= 1.3 && !steerAvailable()
			}
			right := func() float32 {
				width := float32(52)
				if chat.mention {
					width += 52
				}
				if steerAvailable() {
					width += 72
				}
				if showEffort() {
					width += max(44, effortWidth) + 8
				}
				return width
			}
			// Rotation changes the horizontal insets. Keep the editor mounted
			// while its available width and tool placement follow the viewport.
			boxWidth := ui.NewMemo(func() float32 {
				safe := c.SafeArea().Get()
				return c.Size().Get().Width - safe.Left - safe.Right - 24
			})
			compactWidth := func() float32 { return boxWidth.Get() - 16 - 48 - right() }
			style := conversation.MentionStyle(m.Font(16))
			m.InlineInput.Style, m.InlineInput.Title = style, m.View.ReferenceTitle
			line := c.ShapeText("M", mygostyle.FontSize(m.Font(16)), 0).Height
			placeholder := modelName
			var promptWidth float32
			switch {
			case asking:
				placeholder = tr("Or tell it what to do instead…")
			case chat.id != "":
				placeholder = tr("Message")
			case m.Open == 0:
				placeholder = tr("Message…")
				// At accessibility sizes put the tools below the editor if
				// the prompt would otherwise wrap inside a one-line field.
				promptWidth = c.ShapeText(placeholder, style.Font.Style(), 0).Width
			}
			images := ui.NewMemoFunc(func() []string {
				m.revision().Get()
				return slices.Clone(m.Images)
			}, slices.Equal[[]string])
			hasImages := ui.NewMemo(func() bool { return len(images.Get()) > 0 })
			expanded := ui.NewMemo(func() bool {
				m.revision().Get()
				width := compactWidth()
				if promptWidth > width || hasImages.Get() || strings.Contains(m.Draft, "\n") {
					return true
				}
				text := m.InlineInput.Text(m.Draft)
				if text.Len() > 0 {
					if a := text.AttributesAt(0).Attachment; a != nil && a.Width > width {
						return true
					}
				}
				h := ui.ShapeRichText(conversation.InlineThreadSpans(text, m.Font(16)), style.Font.Style(), max(1, width)).Height
				return h > line*1.5
			})
			var editor ui.Element
			canHold := func() bool { return !editor.Focused() }
			ui.Show(hasImages, func() {
				ui.Row().Key("attachments-row").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Stretch)).Children(func() {
					ui.Dynamic(func() { m.attachmentStack(images.Get()) })
					spacer := ui.Box().Key("attachments-voice").Style(mygostyle.Grow(1), mygostyle.MinWidth(0))
					m.bindVoice(spacer, canHold, nil)
				})
			})
			area := ui.Column().Key("input-area").Style(mygostyle.Width(mygostyle.Fill), m.crossFade(), mygostyle.Dynamic(func() mygostyle.Attr {
				if expanded.Get() || steerAvailable() {
					return mygostyle.Of(mygostyle.MinHeight(0), mygostyle.Justify(mygostyle.Start), mygostyle.Padding(4, 8, 54, 4))
				}
				return mygostyle.Of(mygostyle.MinHeight(44), mygostyle.Justify(mygostyle.Center), mygostyle.Padding(0, right(), 0, 48))
			}))
			area.Children(func() {
				inputWidth := ui.Untrack(compactWidth)
				if expanded.Peek() || ui.Untrack(steerAvailable) {
					inputWidth = boxWidth.Peek() - 28
				}
				// Clip in a parent: EditorBase's custom drawing can extend beyond
				// its own bounds when it scrolls a long paragraph to the caret.
				ui.Column().Key("editor-clip").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Overflow(mygostyle.Clip)).Children(func() {

					input := m.View.ThreadInput(&m.InlineInput, m.Draft, owner, tr("Message"), placeholder, m.Font(16), inputWidth, 1, 6, func(text string) {
						m.Draft = text
						m.Refresh()
					})
					editor = input.Key("composer")
					m.composerEditor = editor
					if m.restoreComposerFocus {
						editor.AutoFocus()
						m.restoreComposerFocus = false
					}
					ui.Watch(m.revision().Get, func(_, _ uint64) {
						if m.Router().Path() == route && owner == m.InlineInput.Owner {
							m.InlineInput.Commands, _ = m.composerCommands(agent, m.ComposerProject())
							m.InlineInput.Sync(m.Draft, nil)
						}
					})
					// Keep the rich text editor's pointer handling for selection
					// once it has focus.
					hold := ui.Box().Key("voice-hold").Role(ui.RoleNone).Label(func() string {
						if input.Focused() {
							return ""
						}
						return tr("Message")
					}).
						Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.Left(0)).
						PassThrough(input.Focused)
					m.bindVoice(hold, func() bool { return !input.Focused() }, func() { input.Focus() })
					// EditorBase padding does not inset its text. Center it
					// using the enclosing column instead.
					input.Style(mygostyle.MinHeight(0)).Style(mygostyle.Padding(0))
				})
			})
			// When expanded (e.g. with attached images), the single-line text
			// editor leaves empty padding below it and beside the attachment
			// stack. Accept long-press voice input across those non-button
			// composer areas while the editor is unfocused.
			m.bindVoice(area, canHold, nil)
			ui.Row().Key("left-tools").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(4), mygostyle.Bottom(6), mygostyle.Width(44), mygostyle.MinHeight(44), mygostyle.Align(mygostyle.Center)).Children(func() {
				// The agent opens the panel in place, where it stays as the
				// rest changes; adding images is there too.
				agentButton := m.phoneButton().Style(mygostyle.Width(44), mygostyle.Height(44), mygostyle.Padding(0), mygostyle.Radius(22), mygostyle.Justify(mygostyle.Center)).Label(tr("Model settings"))
				if chat.id == "" && m.Open == 0 {
					agentButton.Description(modelName)
				}
				agentButton.Children(func() {
					if chat.id != "" {
						widgets.Icon("plus", 23, p.ink)
					} else {
						widgets.AgentIcon(agent, 24)
					}
				})
				agentButton.OnClick(func() {
					defer m.Refresh()
					m.ensurePairedCatalogForOpenThread()
					m.compose, m.wheel.kind = composeModels, ""
				})
			})
			ui.Row().Key("right-tools").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Right(6), mygostyle.Bottom(6),
				mygostyle.Width(func() float32 { return right() - 8 }), mygostyle.MinHeight(44), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), m.crossFade()).Children(func() {
				if chat.mention {
					m.mentionButton(editor)
				}
				ui.Show(steerAvailable, func() {
					b := m.phoneButton().KeepFocus().Style(mygostyle.Width(64), mygostyle.Height(44), mygostyle.Padding(0), mygostyle.Justify(mygostyle.Center)).Label(tr("Steer now")).Disabled(func() bool {
						m.revision().Get()
						return m.Sending || m.voice != nil
					})
					b.Children(func() {
						ui.Text(tr("Steer")).Style(mygostyle.FontSize(m.Font(12)), mygostyle.TextColor(p.ink))
					})
					b.OnClick(func() { m.sendFromComposer(true) })
				})
				ui.Show(showEffort, func() {
					b := m.phoneButton().Style(mygostyle.MinHeight(44), mygostyle.NoShrink(true), mygostyle.Padding(0)).Label(tr("Reasoning effort"))
					b.Children(func() { dotLabel(effort, effortPitch, effortWidth, p.ink.Alpha(0.72)).Label(effortName) })
					b.OnClick(func() {
						m.compose, m.effort = composeEffort, effortState{}
						m.Refresh()
					})
				})
				type sendLook struct {
					label, icon string
					bg, fg      mygostyle.Color
					enabled     bool
					stop        bool
					sending     bool
				}
				send := ui.NewMemo(func() sendLook {
					m.revision().Get()
					draft, running := hasDraft.Get(), busy.Get()
					look := sendLook{label: tr("Send"), icon: "arrow-up", bg: m.raised(), fg: p.ink.Alpha(0.35), sending: m.Sending}
					look.stop = running && !draft
					look.enabled = !m.Sending && m.voice == nil && (look.stop || (m.Connected || m.Cancel != nil) && draft)
					switch {
					case look.stop:
						look.label, look.icon = tr("Stop"), "x"
					case asking:
						look.label = tr("Deny and reply")
					case running:
						look.label = tr("Add to queue")
					}
					if look.enabled {
						look.bg, look.fg = widgets.ActionFill, widgets.OnAction
						if look.stop {
							look.bg, look.fg = p.ink, p.Bg
						}
					}
					return look
				})
				// Keep the button and editor mounted while typing so a tap
				// cannot dismiss the keyboard before the finger lifts.
				b := m.phoneButton().KeepFocus().Style(mygostyle.Width(44), mygostyle.Height(44), mygostyle.NoShrink(true), mygostyle.Padding(0), mygostyle.Radius(22),
					mygostyle.Background(func() mygostyle.Color { return send.Get().bg }), mygostyle.Justify(mygostyle.Center)).
					Label(func() string { return send.Get().label }).Disabled(func() bool { return !send.Get().enabled })
				b.Children(func() {
					ui.DynamicOn(send.Get, func(look sendLook) {
						if look.sending {
							ui.Spinner().Style(mygostyle.FontSize(m.Font(12)), mygostyle.TextColor(look.fg))
						} else {
							widgets.Icon(look.icon, 20, look.fg)
						}
					})
				})
				b.OnClick(func() {
					look := send.Get()
					if !look.enabled {
						return
					}
					switch {
					case look.stop:
						m.stop()
					case asking:
						m.denyAndReply(request)
						m.Refresh()
					default:
						m.sendFromComposer(false)
					}
				})
			})
		})
	})
}

// sendFromComposer sends the draft from the composer's button, and puts the
// keyboard away once it went, as chat apps do; a send that fails keeps it, to
// try again. The button keeps the editor's focus as it is pressed, for the
// keyboard not to move it from under the finger before it lifts.
func (m *App) sendFromComposer(steer bool) {
	c := ui.Current()
	m.SendErr = ""
	m.sendDraft(steer)
	if m.SendErr == "" {
		c.Blur()
	}
}

// addPhotos picks photos from the library with the system picker, which
// needs no access to the whole library.
func (m *App) addPhotos() {
	if len(m.Images) >= phonetransfer.MaxImages {
		m.SendErr = fmt.Sprintf(tr("Send up to %d images at a time"), phonetransfer.MaxImages)
		m.Refresh()
		return
	}
	go func() {
		paths, err := imagepicker.Pick(context.Background(), imagepicker.Options{Kind: imagepicker.Any, Limit: -1})
		uiruntime.RunOnMain(func() {
			defer m.Refresh()
			switch {
			case errors.Is(err, mygo.ErrUnsupported):
				m.SendErr = tr("This device does not support image selection")
			case err != nil:
				m.SendErr = tr("Unable to open photos: ") + err.Error()
			}
			before := len(m.Images)
			m.attachPicked(paths)
			if len(m.Images) > before && (m.compose == composeModels || m.compose == composePermissions) {
				m.compose = composeText
			}
		})
	}()
}

// attachPicked attaches photos and videos the person chose, in the order
// chosen. A video can be larger than an attachment may be: that says so
// now, not when sending; past the most a message takes, the rest go.
func (m *App) attachPicked(paths []string) {
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && info.Size() > phonetransfer.MaxImageBytes {
			m.SendErr = fmt.Sprintf(tr("Each photo or video must be at most %d MB"), phonetransfer.MaxImageBytes>>20)
			go os.Remove(p)
			continue
		}
		if len(m.Images) >= phonetransfer.MaxImages {
			m.SendErr = fmt.Sprintf(tr("Send up to %d images at a time"), phonetransfer.MaxImages)
			go os.Remove(p)
			continue
		}
		m.Images = append(m.Images, p)
	}
}

func (m *App) removeImage(i int) {
	if i < 0 || i >= len(m.Images) {
		return
	}
	p := m.Images[i]
	m.Images = append(m.Images[:i:i], m.Images[i+1:]...)
	go os.Remove(p)
}

// clearImages drops the attached photos and their cache copies.
func (m *App) clearImages() {
	for _, p := range m.Images {
		go os.Remove(p)
	}
	m.Images = nil
	clear(m.recent.picked)
}

// thumbnails shows the photos to send above the composer.
// composerProject is the project of the conversation being written in.
func (m *App) ComposerProject() string {
	if m.Open != 0 {
		cur := m.Viewer.Current()
		if cur.ID != m.Open {
			cur = model.Thread{ID: m.Open}
		}
		if _, p := m.listedSession(cur); p.Path != "" {
			return p.Path
		}
	}
	if m.NewProject != "" {
		return m.NewProject
	}
	return m.selectedProject().Path
}

// requestCommands asks the desktop for a project's Claude Code commands,
// once per connection.
func (m *App) requestCommands(id, project string) {
	conn := m.Conn
	key := agent.CommandKey(id, project)
	if project == "" || conn == nil || m.Asked[key] {
		return
	}
	if m.Asked == nil {
		m.Asked = map[string]bool{}
	}
	m.Asked[key] = true
	go conn.Send(remote.Request{Op: "commands", Agent: id, Project: project})
}

func (m *App) composerCommands(id, project string) ([]model.ComposerChoice, bool) {
	if m.activeAgentDevice().ID != "" {
		return nil, true
	}
	if m.agentDescriptor(id).NativeCommands {
		return m.commandChoices(id, project)
	}
	for _, option := range m.State.Agents {
		if option.Agent == id && option.Commands != nil {
			return option.Commands, true
		}
	}
	fallback := agent.DefaultCommands(id)
	return fallback.PhoneChoices, fallback.Known
}

// commandMenu lists commands while the draft is a slash and a command's beginning.
func (m *App) commandMenu(agent, project string) {
	d := m.Draft
	if !strings.HasPrefix(d, "/") || strings.ContainsAny(d, " \n") {
		return
	}
	p := m.Pal
	q := strings.ToLower(d[1:])
	if m.activeAgentDevice().ID == "" && m.agentDescriptor(agent).NativeCommands {
		m.requestCommands(agent, project)
	}
	cmds, known := m.composerCommands(agent, project)
	var shown []model.ComposerChoice
	for _, cmd := range cmds {
		if strings.Contains(strings.ToLower(cmd.Name), q) {
			shown = append(shown, cmd)
		}
	}
	// It rises in over the field as a slash starts a command, and fades
	// once the draft is no longer one, as QuickType's suggestions do.
	ui.Column().Key("commands").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Background(p.surface), mygostyle.Radius(18), mygostyle.Padding(6)).Style(widgets.Reveal).Children(func() {
		switch {
		case !known:
			ui.Row().Style(mygostyle.Gap(8), mygostyle.Padding(10), mygostyle.Align(mygostyle.Center)).Children(func() {
				ui.Spinner().Style(mygostyle.FontSize(m.Font(12)))
				ui.Text(tr("Loading commands…")).Style(mygostyle.FontSize(m.Font(13)), mygostyle.TextColor(p.muted))
			})
		case len(shown) == 0:
			ui.Text(tr("No matching commands")).Style(mygostyle.FontSize(m.Font(13)), mygostyle.TextColor(p.muted), mygostyle.Padding(10))
		default:
			ui.ScrollView().Key("command-list").Style(mygostyle.Width(mygostyle.Fill), mygostyle.MaxHeight(260)).Children(func() {
				ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
					for _, cmd := range shown {
						item := m.phoneButton().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(52), mygostyle.Padding(0, 10), mygostyle.Radius(12)).Label("/" + cmd.Name)
						item.Children(func() {
							ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(2)).Children(func() {
								ui.Text("/"+cmd.Name).Style(mygostyle.FontSize(m.Font(15)), mygostyle.FontWeight(500), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
								if cmd.Detail != "" {
									ui.Text(cmd.Detail).Style(mygostyle.FontSize(m.Font(12)), mygostyle.TextColor(p.muted), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
								}
							})
						})
						item.OnClick(func() {
							defer m.Refresh()
							m.Draft = "/" + cmd.Name + " "
						})
					}
				})
			})
		}
	})
}

// phoneCachedThreads bounds how many conversations the phone keeps.
const phoneCachedThreads = 30

func (m *App) CachedMessages(serverID string) []model.Message {
	if serverID == "" {
		return nil
	}
	if msgs, ok := m.MsgCache[serverID]; ok {
		return msgs
	}
	msgs := m.loadDisk(serverID)
	if len(msgs) > 0 {
		m.keep(serverID, msgs)
	}
	return msgs
}

// remember keeps a conversation's messages, dropping the oldest kept.
func (m *App) Remember(serverID string, msgs []model.Message) {
	m.keep(serverID, msgs)
	m.persist(serverID, msgs)
}

// keep holds a conversation's messages in memory, dropping the oldest.
func (m *App) keep(serverID string, msgs []model.Message) {
	if serverID == "" {
		return
	}
	if m.MsgCache == nil {
		m.MsgCache = map[string][]model.Message{}
	}
	for i, k := range m.msgKeys {
		if k == serverID {
			m.msgKeys = append(m.msgKeys[:i:i], m.msgKeys[i+1:]...)
			break
		}
	}
	m.msgKeys = append(m.msgKeys, serverID)
	m.MsgCache[serverID] = msgs
	for len(m.msgKeys) > phoneCachedThreads {
		delete(m.MsgCache, m.msgKeys[0])
		m.msgKeys = m.msgKeys[1:]
	}
}

// subscribeRequest subscribes to a conversation, saying what the phone
// holds of it so the desktop sends only the rest.
func (m *App) SubscribeRequest(id int) remote.Request {
	r := m.ThreadRequest("subscribe", id)
	if m.resumeSessionID != "" {
		r.StateDelta = true
		r.AckSeq = m.lastRecvSeq
	}
	if id == 0 {
		return r
	}
	for _, msg := range m.CachedMessages(r.ServerID) {
		r.Have = append(r.Have, remote.Seen{ID: msg.ID, FP: svcproto.MessageFingerprint(msg)})
	}
	return r
}

func (m *App) ThreadRequest(op string, id int) remote.Request {
	r := remote.Request{Op: op, Thread: id}
	if id == 0 {
		return r
	}
	t, p := m.find(id)
	// The currently displayed page is authoritative when a new state has
	// already reused its numeric ID for a different conversation.
	if cur := m.Viewer.Current(); cur.ID == id && cur.ServerID != "" {
		if !samePhoneSession(cur, t) {
			p = model.ProjectSnapshot{}
		}
		t = cur
	}
	if _, project, ok := m.referencedThread(model.ThreadRef{Source: m.State.ReferenceSource, Backend: model.ThreadAgent(t), ProfileID: t.ProfileID, SessionID: t.ServerID}); ok {
		p = project
	}
	r.ServerID, r.Agent, r.Project = t.ServerID, model.ThreadAgent(t), p.Path
	return r
}

// applyThread merges a delta into what the phone holds of the conversation.
func (m *App) ApplyThread(d phoneproto.ThreadDelta) {
	t := d.Thread
	var base []model.Message
	if !d.Reset {
		boundIdentity := false
		if cur := m.Viewer.Current(); cur.ID == t.ID && (cur.ServerID == t.ServerID || cur.ServerID == "" && model.ThreadAgent(cur) == model.ThreadAgent(t)) {
			// A new thread's first messages can arrive before its durable ID.
			// Binding that ID changes metadata, not the history already received
			// under its numeric ID; the desktop need not resend those messages.
			base = cur.Messages
			boundIdentity = cur.ServerID == "" && t.ServerID != ""
		}
		if len(base) == 0 {
			base = m.CachedMessages(t.ServerID)
		}
		// Busy, loading, usage and title updates carry no new messages.
		// Reuse the history and its presentation groups instead of copying,
		// regrouping and persisting the entire conversation on each update.
		if len(d.Changed) == 0 && appmodel.SameMessageOrder(base, d.Order) {
			t.Messages = base
			if boundIdentity {
				m.Remember(t.ServerID, base)
			}
			m.updateThreadView(t, false)
			return
		}
		// Fast path for streaming updates and appends: when the existing prefix
		// order is unchanged and only a few messages changed, update in place
		// instead of rebuilding a map and copying the entire history.
		if list, dirtyFrom, ok := applyDeltaFast(base, d); ok {
			t.Messages = list
			m.Remember(t.ServerID, list)
			defer m.Refresh()
			m.updateThreadViewDirty(t, true, dirtyFrom)
			return
		}
	}
	known := make(map[int]model.Message, len(base)+len(d.Changed))
	for _, x := range base {
		known[x.ID] = x
	}
	for _, x := range d.Changed {
		known[x.ID] = x
	}
	list := make([]model.Message, 0, len(d.Order))
	for _, id := range d.Order {
		if x, ok := known[id]; ok {
			list = append(list, x)
		}
	}
	t.Messages = list
	m.Remember(t.ServerID, list)
	m.ShowThread(t)
}

// applyDeltaFast handles the common streaming case where base is a prefix of
// d.Order and only a small set of messages changed or were appended.
func applyDeltaFast(base []model.Message, d phoneproto.ThreadDelta) ([]model.Message, int, bool) {
	const maxFastChanged = 8
	if len(base) == 0 || len(d.Changed) == 0 || len(d.Changed) > maxFastChanged || len(d.Order) < len(base) {
		return nil, 0, false
	}
	// Resolve last-wins for duplicate IDs in d.Changed on the stack.
	var changed [maxFastChanged]model.Message
	nChanged := 0
	for _, c := range d.Changed {
		replaced := false
		for j := 0; j < nChanged; j++ {
			if changed[j].ID == c.ID {
				changed[j] = c
				replaced = true
				break
			}
		}
		if !replaced {
			changed[nChanged] = c
			nChanged++
		}
	}
	// Fast check for the overwhelmingly common single-tail-message update:
	// verify prefix order and record every matched index in base without
	// mutating until all checks succeed.
	type patch struct {
		baseIdx int
		chgIdx  int
	}
	var patches [maxFastChanged]patch
	nPatches := 0
	for i := range base {
		id := base[i].ID
		if id != d.Order[i] {
			return nil, 0, false
		}
		for j := 0; j < nChanged; j++ {
			if changed[j].ID == id {
				if nPatches >= maxFastChanged {
					return nil, 0, false
				}
				patches[nPatches] = patch{baseIdx: i, chgIdx: j}
				nPatches++
				break
			}
		}
	}
	// Verify any appended tail IDs exist in changed.
	appendCount := len(d.Order) - len(base)
	if appendCount > maxFastChanged {
		return nil, 0, false
	}
	var appendIdx [maxFastChanged]int
	for k := 0; k < appendCount; k++ {
		id := d.Order[len(base)+k]
		found := -1
		for j := 0; j < nChanged; j++ {
			if changed[j].ID == id {
				found = j
				break
			}
		}
		if found < 0 {
			return nil, 0, false
		}
		appendIdx[k] = found
	}
	dirtyFrom := len(base)
	for i := 0; i < nPatches; i++ {
		p := patches[i]
		base[p.baseIdx] = changed[p.chgIdx]
		if p.baseIdx < dirtyFrom {
			dirtyFrom = p.baseIdx
		}
	}
	list := base
	for k := 0; k < appendCount; k++ {
		list = append(list, changed[appendIdx[k]])
	}
	return list, dirtyFrom, true
}

func (m *App) allPhoneProjects() []model.ProjectSnapshot {
	if len(m.State.Bots) == 0 {
		return m.State.Projects
	}
	out := make([]model.ProjectSnapshot, 0, len(m.State.Projects)+len(m.State.Bots))
	out = append(out, m.State.Projects...)
	for _, b := range m.State.Bots {
		out = append(out, model.ProjectSnapshot{Name: b.Name, Path: b.HomePath, Threads: m.State.BotThreads[b.HomePath]})
	}
	return out
}
