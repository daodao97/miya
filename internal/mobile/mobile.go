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
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
	"miya/internal/textutil"
	"miya/internal/thumbnail"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// The phone shows one desktop's projects and conversations, sends messages
// into them and answers their approvals. The desktop's background service
// runs the agents; the phone holds only what the desktop sent it.
type App struct {
	viewRevision            *ui.Signal[uint64]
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
	readPending                  map[string]uint64
	CompletionRead               appmodel.DesktopRead
	CompletionReceived           appmodel.DesktopRead
	BadgeRevision                uint64
	badgeApplied                 int
	pushOpenRef                  remote.Request
	pushID, pushToken, pushError string
	PushDisabled, pushRequesting bool
	// pushLive: Android receives notifications over the paired connection,
	// kept open in the background by keepRunning (mygo.Power.KeepRunning).
	pushLive    bool
	keepRunning func()
	liveShown   map[string]*mygo.Notification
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
	renamingDesktop      string
	desktopNameDraft     string
	confirmRemoveDesktop string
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
	themed            bool
	textScale         float32
	instantNavigation bool
	lastNavLocation   string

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
	Selected            string
	ExpandedProject     string
	projectsExpanded    bool
	ThreadListExpanded  map[string]bool
	AutomationRunsShown map[string]bool // projects whose settled automation runs are listed
	DrawerSearch        bool
	DrawerQuery         string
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
	// pressX is where the last press on the list page began, across it.
	pressX float32
	// rowPressed is whether the list page's row was pressed last frame.
	rowPressed bool
	// pressOpen is whether the drawer was open as that press began.
	pressOpen bool

	// The conversation page shows open, or a new conversation in newProject
	// when open is 0.
	Open            int
	Title           string
	NewProject      string
	NewAgent        string
	Draft           string
	InlineInput     conversation.InlineThreadInput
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

var ErrIncompatible = errors.New(tr("Incompatible desktop version. Update both the mobile and desktop apps."))

// mobilePalette holds the phone's colors for one appearance, aligned with
// iOS system semantic colors (systemBackground, systemGroupedBackground,
// systemBlue, systemGreen, systemOrange, systemRed, opaqueSeparator).
type mobilePalette struct {
	Bg, surface, ink, muted, line, sep, bubble, ok, warn, danger mygostyle.Color
	// link colors links and iOS tint actions, unified with UIKit chrome.
	link mygostyle.Color
	// drawer stands out from the page behind its scrim.
	Drawer mygostyle.Color
}

var LightPalette = mobilePalette{
	Bg: mygostyle.Hex("#ffffff"), surface: mygostyle.Hex("#f2f2f7"), ink: mygostyle.Hex("#141416"), muted: mygostyle.Hex("#8e8e93"),
	line: mygostyle.Hex("#e5e5ea"), sep: mygostyle.Hex("#c6c6c8"), bubble: mygostyle.Hex("#f2f2f7"),
	ok: mygostyle.Hex("#34c759"), warn: mygostyle.Hex("#ff9500"), danger: mygostyle.Hex("#ff3b30"), Drawer: mygostyle.Hex("#ffffff"),
	link: mygostyle.Hex("#007aff"),
}

var DarkPalette = mobilePalette{
	Bg: mygostyle.Hex("#000000"), surface: mygostyle.Hex("#1c1c1e"), ink: mygostyle.Hex("#f5f5f7"), muted: mygostyle.Hex("#8e8e93"),
	line: mygostyle.Hex("#2c2c2e"), sep: mygostyle.Hex("#38383a"), bubble: mygostyle.Hex("#1c1c1e"),
	ok: mygostyle.Hex("#30d158"), warn: mygostyle.Hex("#ff9f0a"), danger: mygostyle.Hex("#ff453a"), Drawer: mygostyle.Hex("#000000"),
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
	t.Text, t.TextMuted, t.Accent, t.AccentText = p.ink, p.muted, p.ink, p.Bg
	t.Danger, t.Success, t.Warning = p.danger, p.ok, p.warn
	t.FontSize = m.Font(17)
	return p, t
}

func (m *App) ApplyPalette(dark bool) {
	p, t := m.paletteTheme(dark)
	m.Pal, m.Dark, m.themed = p, dark, true
	widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line = p.Bg, p.Bg, p.Bg, p.ink, p.muted, p.line
	widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger = p.surface, p.surface, p.bubble, p.danger
	m.View.Theme = t
	m.View.Md.Theme = &markdown.Theme{Link: p.link}
}

func NewMobileApp() *App {
	m := &App{badgeApplied: -1, VoiceAutoSend: prefs.Load(voiceAutoSendPreference) != "off"}
	m.Viewer = newMobileViewer()
	m.View = conversation.NewConversationView(m.Viewer)
	m.View.Mobile = true
	m.FormErrors = map[string]string{}
	m.View.Md = markdown.Options{
		OnLink:    m.openMessageLink,
		CodeLink:  localWebCodeLink,
		LoadImage: func(src string) (ui.ImageSource, error) { return widgets.LoadImage(widgets.ImageSourcePath(src)) },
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
	m.View.OnRetry = func(req appmodel.RetryRequest) {
		r := m.ThreadRequest("retry", req.ThreadID)
		r.MessageID = req.MessageID
		m.sendPhoneAction(r)
	}
	m.View.ReferenceThread = func(ref model.ThreadRef) (model.Thread, bool) {
		t, _, ok := m.referencedThread(ref)
		return t, ok
	}

	return m
}

func mobileMain() {
	widgets.ConfigureInterfaceLanguage()
	m := NewMobileApp()
	m.Store = mygo.Secrets
	m.PushDisabled = prefs.Load("phone-notifications") == "off"
	mygo.App.OnOpenURL(func(raw string) {
		uiruntime.RunOnMain(func() {
			if _, err := remote.ParseLink(raw); err == nil {
				m.Connect(raw)
			}
		})
	})
	mygo.App.WhenReady(func() {
		m.win = mygo.NewWindow(mygo.WindowOptions{Title: "Miya", Width: 390, Height: 844, ExtendIntoSafeArea: true, Content: ui.View(m.ViewRoot)})
		uiruntime.SetAppWindow(m.win)
		m.watchNetwork()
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
			m.checkMobileUpdate()
			m.requestPush()
			m.markCompletionRead()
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
// so returning to the app can reuse them without a visible reconnect.
func (m *App) enterBackground(_ bool) {
	m.background = true
	// Pushes set the icon's badge while the app is away: the next unread
	// state the desktop sends sets it again, even if the count is unchanged.
	m.badgeApplied = -1
	m.cancelVoice()
	m.FlushCache(true)
	m.suspendDesktopPage()
}

func (m *App) enterForeground() {
	m.background = false
	m.updateKeepRunning()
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
	link := m.Link
	m.disconnectDesktop(unregister, false)
	m.interruptPendingSend(false)
	if unregister && link != "" {
		remote.ReleaseTunnel(link)
	}
}

func (m *App) disconnectDesktop(unregister, preserveDesktop bool) {
	defer m.updateKeepRunning()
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
		// network switched, or LAN upgrade) reconnects immediately and silently
		// before falling back to visible exponential backoff.
		if greeted && !errors.Is(err, ErrIncompatible) && rapidDrops == 0 {
			rapidDrops++
			m.onMain(gen, func() {
				m.cancelLANProbe()
				m.suspendDesktopPage()
				m.stopDesktopOpen()
				m.Conn, m.Connected, m.pingReply = nil, false, false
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
			m.Conn, m.Connected, m.offline, m.pingReply, m.Status = nil, false, true, false, message
			m.DesktopPreviews = nil
			m.interruptAutomationRequest()
			m.interruptTranslations()
			m.RetryAt, m.RetryError = retryAt, retryError
			if m.filesProxy != nil {
				m.filesProxy.SetConn(nil)
			}
			m.interruptPendingSend(true)
			if m.sending != nil && m.sending.waitingForConnection {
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
			lanAddrs := remote.NormalizeLANAddrs(f.LANAddrs)
			m.route.recordConnected(conn.Transport(), lanAddrs)
			conn.StartPathHealthMonitor(echoUDP, func() { go conn.Close() })
			m.onMain(gen, func() {
				m.Host, m.Connected, m.offline, m.pingReply, m.Status, m.err = host, true, false, pingReply, "", ""
				m.RetryAt, m.RetryError = time.Time{}, ""
				m.clearDisconnectedSendError()
				_, _ = m.Desktops.Remember(m.Link, host)
				lanChanged := len(lanAddrs) > 0 && m.Desktops.SetLANAddrs(m.Link, lanAddrs)
				if lanChanged || len(lanAddrs) > 0 {
					linkCopy, nameCopy, addrsCopy := m.Link, m.DesktopName(), append([]string(nil), lanAddrs...)
					go func() {
						_ = icloudsync.PublishDesktop(linkCopy, nameCopy, addrsCopy)
					}()
				}
				m.Conn = conn
				m.CompletionRead = appmodel.DesktopRead{}
				m.CompletionReceived = appmodel.DesktopRead{}
				m.Autos.Loading, m.Autos.RequestedAt = false, time.Time{}
				m.Memories.loading, m.Memories.RequestedAt = false, time.Time{}
				if m.filesProxy != nil {
					m.filesProxy.SetConn(conn)
				}
				m.PreviewPaths = nil // Retry previews requested while offline.
				m.PreviewRetries = nil
				if open := m.Open; open != 0 {
					r := m.SubscribeRequest(open)
					go conn.Send(r)
				}
				m.BadgeRevision = 0
				m.syncPush()
				m.SaveDesktops()
				m.startLANUpgradeWatch(gen, conn)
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
		case "memory":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveMemory(data, message) })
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
		case "translation-lookup":
			data := f.Data
			m.onMain(gen, func() { m.ReceiveTranslationLookup(data) })
		case "automation-draft", "automation-create":
			op, data, message := f.Type, f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveAutomationForm(op, data, message) })
		case "action":
			message := f.Error
			m.onMain(gen, func() {
				if message != "" {
					m.SendErr = message
				}
			})
		case "responded":
			var result phoneproto.ApprovalReply
			if json.Unmarshal(f.Data, &result) == nil {
				message := f.Error
				m.onMain(gen, func() { m.ApprovalAnswered(result.ID, message) })
			}
		case "read":
			var n notification.PhoneState
			if json.Unmarshal(f.Data, &n) == nil {
				m.onMain(gen, func() { m.ApplyNotifications(n) })
			}
		case "notice":
			var n notification.LiveMessage
			if json.Unmarshal(f.Data, &n) == nil {
				m.onMain(gen, func() { m.showLiveNotice(n) })
			}
		case "push":
			message := f.Error
			m.onMain(gen, func() { m.pushError = tr(message); m.readPending = nil; m.markOpenRead() })
		case "state":
			var s phoneproto.State
			if json.Unmarshal(f.Data, &s) == nil {
				m.onMain(gen, func() {
					m.ApplyPhoneState(s)
				})
			}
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
		case "sent":
			id, msg := f.Thread, f.Error
			m.onMain(gen, func() { m.Sent(id, msg) })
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
	m.ApplyNotifications(s.Notifications)
	if m.Open != 0 && cur.ServerID != "" {
		for _, p := range s.Projects {
			for _, t := range p.Threads {
				if t.ServerID == cur.ServerID && model.ThreadAgent(t) == model.ThreadAgent(cur) && t.ID != m.Open {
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
			delete(m.ApprovalPending, id)
			delete(m.FormErrors, id)
		}
	}
	m.Viewer.setApprovals(s.Approvals)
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
}

// The list and conversation stream may arrive in separate frames. Share
// their live turn flags while keeping history and read receipts on the stream.
func applyPhoneTurnActivity(dst *model.Thread, src model.Thread) bool {
	if dst.ID != src.ID || src.ServerID == "" || dst.ServerID != src.ServerID || model.ThreadAgent(*dst) != model.ThreadAgent(src) {
		return false
	}
	if dst.Busy == src.Busy && dst.StopRequested == src.StopRequested {
		return false
	}
	dst.Busy, dst.StopRequested = src.Busy, src.StopRequested
	return true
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
	v := m.Viewer
	v.SetThreads([]model.Thread{t})
	v.SetActive(t.ID)
	if messagesChanged {
		v.setRevision(v.Revision() + 1)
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

func (m *App) resetComposer() {
	m.cancelVoice()
	m.composerEpoch++
	m.clearImages()
	m.Draft, m.SendErr = "", ""
	m.compose = composeText
}

func (m *App) OpenThread(t model.Thread) {
	defer m.Refresh()
	m.Collaborations.ClosePopovers()
	m.DrawerSearch, m.DrawerQuery = false, ""
	_, project := m.find(t.ID)
	if t.ServerID != "" {
		_, project, _ = m.referencedThread(model.ThreadRef{Source: m.State.ReferenceSource, Backend: model.ThreadAgent(t), SessionID: t.ServerID})
	}
	if project.Path != "" {
		m.Selected, m.ExpandedProject, m.projectsExpanded = project.Path, project.Path, true
	}
	cur := m.Viewer.Current()
	if m.Open == t.ID && cur.ServerID == t.ServerID && model.ThreadAgent(cur) == model.ThreadAgent(t) && m.Router().Path() == "/thread" {
		m.Menu = false
		return
	}
	m.DesktopRequest = ""
	m.Open, m.Title, m.NewProject, m.Menu = t.ID, t.Title, "", false
	m.resetComposer()
	// Show what the phone holds at once; the desktop sends what changed.
	if cached := m.CachedMessages(t.ServerID); len(cached) > 0 {
		t.Messages, t.HistoryLoaded = cached, true
	} else {
		t.Loading = true
	}
	m.ShowThread(t)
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
	if m.Nav != nil && m.Nav.Path() != "/" {
		// Resetting/replacing a draft reuses one controller; there is no
		// independent outgoing conversation to animate in this case.
		m.instantNavigation = true
	}
	m.Router().Reset("/")
	m.leave()
}

func (m *App) Router() *ui.Router {
	if m.Nav == nil {
		m.Nav = ui.NewRouter("/")
		// TODO(mygo 1.0): ui.PageStack is not in 1.0: see docs/ui/migration.md
		m.Nav.Transition = ui.PageStack
		// Pages push and pop on a spring that does not bounce, as
		// UINavigationController's: a slide that an edge swipe let go
		// part of the way keeps going from there.
		page := widgets.SpringSmooth
		m.Nav.Animation = &page
	}
	return m.Nav
}

func (m *App) Send() { m.sendDraft(false) }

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
		m.Router().Push("/thread")
	}
	r := m.ThreadRequest("send", m.Open)
	if offline && r.Thread != 0 && r.ServerID == "" {
		m.SendErr = tr("Available once the session is created")
		return
	}
	r.Text = text
	r.Steer = steer
	agent := m.composerAgent()
	if m.Open != 0 {
		agent = model.ThreadAgent(m.Viewer.Current())
	}
	for _, option := range m.State.Agents {
		if option.Agent == agent {
			o := m.SendOptions(agent)
			r.Options = &o
			break
		}
	}
	if m.Open == 0 {
		r.Project, r.Agent = m.NewProject, agent
	}
	m.BeginSend(r, m.Images)
	if offline {
		m.sending.waitingForConnection = true
		m.sending.stage = tr("Will send when the desktop reconnects…")
		return
	}
	m.transmitSend(m.sending)
}

func (m *App) stop() {
	if conn, id := m.Conn, m.Open; conn != nil && id != 0 {
		r := m.ThreadRequest("stop", id)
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
	m.watchReconnectCountdown(ctx)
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
	if m.voice != nil && (m.voice.owner != m.voiceOwner() || !m.voicePage() || m.Menu || m.ConversationMenu || m.projectPickerOpen) {
		m.cancelVoice()
	}
	widgets.UseInterfaceLanguage()
	m.View.Md.LinkMenu = widgets.MessageLinkMenu(m.ComposerProject())
	m.textScale = c.Preferences().TextScale
	// Before SetTheme, the theme is the system's appearance.
	if dark := c.Theme().Dark; !m.themed || dark != m.Dark || m.View.Theme.FontSize != m.Font(17) {
		m.ApplyPalette(dark)
	}
	_, lightTheme := m.paletteTheme(false)
	_, darkTheme := m.paletteTheme(true)
	c.SetThemes(lightTheme, darkTheme)
	p := m.Pal
	safe := c.SafeArea()
	pageColor := p.Bg
	if m.Loaded && m.Link != "" {
		if m.Router().Path() == "/" {
			pageColor = m.HomeBackground()
		} else if mobileGroupedPage(m.Router().Path()) {
			pageColor = m.settingsBackground()
		}
	}
	// MyGo uses the opaque root fill for the surrounding iOS safe area,
	// including the status bar and home indicator.
	// TODO(mygo 1.0): .Background(pageColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	c.Root().Style(mygostyle.Background(pageColor))
	shell := ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Background(pageColor), mygostyle.TextColor(p.ink), mygostyle.FontSize(m.Font(15)))
	if !m.Loaded || m.Link == "" {
		shell.Style(safeAreaPadding(safe))
	}
	// Keep the router full-window so it can animate pages of different
	// layouts. Each page applies the live insets to its own content.
	shell.Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case !m.Loaded:
			ui.Spinner().Style(mygostyle.Margin(mygostyle.AutoMargin))
		case m.Link == "":
			m.pairView()
		default:
			nav := m.Router()
			ui.Watch(nav.Path, func(path, _ string) {
				nav.DisableBackGesture = mobilePageHasDrawer(path) || path == "/desktop"
				if m.voice != nil && !m.voicePage() {
					m.cancelVoice()
				}
				if m.DesktopPage != nil && !m.DesktopPage.Floating && path != "/desktop" {
					m.CloseDesktopPage(false)
				}
			})
			path, location := nav.Path(), nav.Location()
			// Drawer destinations share the edge gesture; child pages pop.
			// Remote gestures own the desktop page edges; leave with its back button.
			nav.DisableBackGesture = mobilePageHasDrawer(path) || path == "/desktop"
			transition := nav.Transition
			// TODO(mygo 1.0): ui.PageStack is not in 1.0: see docs/ui/migration.md
			if m.instantNavigation {
				nav.Transition = ui.PageNone
			} else if runtime.GOOS == "ios" && transition == ui.PageStack && !nav.DisableBackGesture && location == m.lastNavLocation {
				// MyGo registers edge back in Auto mode. Stack still sets the slide direction when the route changes.
				nav.Transition = ui.PageAuto
			}
			m.lastNavLocation, m.instantNavigation = location, false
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
			nav.Transition = transition
			// Leaving the remote desktop page ends its lease.
			// Push and Back update the path at once, so this runs as the page is left.
			// A floating session keeps its lease until closed or restored.
			if m.DesktopPage != nil && !m.DesktopPage.Floating && m.Router().Path() != "/desktop" {
				m.CloseDesktopPage(false)
			}
		}
	})
	m.conversationActionsSheet()
	m.projectPickerSheet()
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
				seconds := int((remaining + time.Second - 1) / time.Second)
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
	// TODO(mygo 1.0): phoneCard no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): .Background(m.Pal.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
	// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := m.phoneButton().Style(mygostyle.MinHeight(44), mygostyle.Padding(10, 16), mygostyle.Radius(22), mygostyle.Background(bg), mygostyle.Justify(mygostyle.Center)).Label(label)
	b.Children(func() {
		// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(mygostyle.FontSize(m.Font(14)), mygostyle.FontWeight(500), mygostyle.TextColor(fg))
	})
	return b
}

func (m *App) menuIcon() {
	ui.Column().Style(mygostyle.Gap(4)).Children(func() {
		for i := range 3 {
			// TODO(mygo 1.0): .Background(m.Pal.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Key(i).Style(mygostyle.Width(18), mygostyle.Height(2), mygostyle.Radius(1), mygostyle.Background(m.Pal.ink))
		}
	})
}

func (m *App) pairView() {
	p := m.Pal
	ui.ScrollView().Key("pair-scroll").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Grow(1), mygostyle.MinHeight(0)).Children(func() {
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(460), mygostyle.Justify(mygostyle.Center), mygostyle.Gap(16), mygostyle.Padding(28, 24, 32, 24)).Children(func() {
			// TODO(mygo 1.0): .Background(p.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(mygostyle.Width(64), mygostyle.Height(64), mygostyle.Radius(16), mygostyle.Background(p.surface), mygostyle.Justify(mygostyle.Center), mygostyle.Align(mygostyle.Center)).Children(func() {
				widgets.Icon("terminal-2", 30, p.ink)
			})
			// TODO(mygo 1.0): .FontSize(m.Font(26)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Connect to Miya")).Style(mygostyle.FontSize(m.Font(26)), mygostyle.FontWeight(700), mygostyle.Margin(6, 0, 0, 0))
			// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Open Miya on your desktop, enable mobile connections in Settings → Phone, then scan the QR code.")).Style(mygostyle.FontSize(m.Font(15)), mygostyle.TextColor(p.muted), mygostyle.LineHeight(1.5))
			// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): .Background(p.link) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			scan := m.phoneButton().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(50), mygostyle.Radius(mobileRadiusCard), mygostyle.Background(p.link), mygostyle.Justify(mygostyle.Center), mygostyle.Gap(8)).Label(tr("Scan to connect"))
			scan.Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if m.scanning {
					ui.Spinner().Style(mygostyle.TextColor(mygostyle.RGB(255, 255, 255)))
				}
				// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Scan to connect")).Style(mygostyle.FontSize(m.Font(16)), mygostyle.FontWeight(600), mygostyle.TextColor(mygostyle.RGB(255, 255, 255)))
			})
			scan.OnClick(func() {
				defer m.Refresh()
				m.scan()
			})
			// TODO(mygo 1.0): .Background(p.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(10), mygostyle.Padding(12), mygostyle.Background(p.surface), mygostyle.Radius(mobileRadiusCard)).Children(func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.Paste in a *ui.Signal and pass it
				// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(m.groupedSurface()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(p.line) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
				input := ui.TextInput(widgets.ValueSignal(&m.Paste)).Placeholder(tr("Or paste a connection code")).Keyboard(ui.KeyboardASCII).Autocorrect(false).Capitalize(ui.CapitalizeNone).ReturnKey(ui.ReturnGo)
				input.Key("paste").Label(tr("Desktop connection code")).Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(44), mygostyle.Padding(10, 12), mygostyle.FontSize(m.Font(16)), mygostyle.Background(m.groupedSurface()), mygostyle.BorderWidth(0.5), mygostyle.BorderColor(p.line), mygostyle.Radius(mobileRadiusControl))

				m.pairInput.restore(input)
				// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
				input.OnSubmit(func() {
					if strings.TrimSpace(m.Paste) != "" {
						m.pair(m.Paste)
					}
				})
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
					// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
					// TODO(mygo 1.0): .Background(m.groupedSurface()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					pasteBtn := m.phoneButton().Style(mygostyle.Grow(1), mygostyle.Basis(0), mygostyle.MinWidth(0), mygostyle.MinHeight(44), mygostyle.Radius(mobileRadiusControl), mygostyle.Background(m.groupedSurface()), mygostyle.Justify(mygostyle.Center)).KeepFocus().Label(tr("Paste"))
					pasteBtn.Children(func() {
						// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.link) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(tr("Paste")).Style(mygostyle.FontSize(m.Font(15)), mygostyle.FontWeight(500), mygostyle.TextColor(p.link))
					})
					pasteBtn.OnClick(func() {
						defer m.Refresh()
						m.pairInput.paste(input, &m.Paste, false)
					})
					// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
					// TODO(mygo 1.0): .Background(p.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					connectBtn := m.phoneButton().Style(mygostyle.Grow(1), mygostyle.Basis(0), mygostyle.MinWidth(0), mygostyle.MinHeight(44), mygostyle.Radius(mobileRadiusControl), mygostyle.Background(p.ink), mygostyle.Justify(mygostyle.Center)).Label(tr("Connect"))
					connectBtn.Children(func() {
						// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.Bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(tr("Connect")).Style(mygostyle.FontSize(m.Font(15)), mygostyle.FontWeight(600), mygostyle.TextColor(p.Bg))
					})
					connectBtn.OnClick(func() {
						defer m.Refresh()
						m.pair(m.Paste)
					})
				})
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.err != "" {
				// TODO(mygo 1.0): .TextColor(p.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
				ui.Text(m.err).Key("pair-error").Style(mygostyle.TextColor(p.danger), mygostyle.FontSize(m.Font(14)), mygostyle.LineHeight(1.4)).Style(widgets.Reveal)
			}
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
	prevPath := m.activeNavPath
	m.activeNavPath = "/"
	defer func() { m.activeNavPath = prevPath }()
	ui.Column().Key("home-nav").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(56), mygostyle.Padding(0, 12), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Row().Key("nav-leading").Style(mygostyle.MinWidth(44), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Start)).Children(func() {
				// TODO(mygo 1.0): this handler changes m.Menu, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				m.navAction("menu", tr("Desktop connections"), "layout-sidebar").OnClick(func() {
					defer m.Refresh()
					m.Menu = !m.DrawerVisible
				})
			})
			ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Align(mygostyle.Center), mygostyle.Gap(2)).Children(func() {
				// TODO(mygo 1.0): .FontSize(min(m.Font(16), 22)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Miya").Style(mygostyle.FontSize(min(m.Font(16), 22)), mygostyle.FontWeight(600), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
				ui.Row().Style(mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
					dot, label := p.muted, m.HeaderConnectionLine()
					if label == "" {
						dot, label = p.ok, m.DesktopName()
						if label == "" {
							label = tr("Connected")
						}
					}
					// Connecting, connected and retrying cross over in place.
					// TODO(mygo 1.0): .Background(dot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
					ui.Box().Key("dot").Style(mygostyle.Width(6), mygostyle.Height(6), mygostyle.Radius(3), mygostyle.Background(dot)).Style(widgets.HoverColors)
					// TODO(mygo 1.0): .FontSize(min(m.Font(12), 15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(strings.TrimSuffix(label, ".local")).Style(mygostyle.FontSize(min(m.Font(12), 15)), mygostyle.TextColor(p.muted), mygostyle.SingleLine(true), mygostyle.Ellipsis("…")).ContentTransition(ui.ContentTransition{})
				})
			})
			ui.Row().Key("nav-trailing").Style(mygostyle.MinWidth(44), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.End)).Children(func() {
				more := m.navAction("more", tr("More"), "dots")
				m.conversationActions(more, m.selectedProject().Path)
			})
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(m.State.Projects) == 0 {
		ui.Column().Style(mygostyle.Grow(1), mygostyle.Justify(mygostyle.Center), mygostyle.Align(mygostyle.Center)).Children(func() {
			if m.Connected {
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("No projects on this desktop yet")).Style(mygostyle.TextColor(p.muted))
			} else {
				ui.Spinner()
			}
		})
		return
	}
	m.newConversationView(m.selectedProject(), drawerVisible)
	m.composer(m.composerAgent())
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
// A clickable element takes the presses on it, so a drag starting on one
// would not reach the row: the edge and the scrim are plain areas that let
// drags through, as the drawer's empty space does.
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
		// TODO(mygo 1.0): .Background(p.Drawer) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		// TODO(mygo 1.0): DragOffset is gone: .Draggable(offset, options) writes the offset, a *ui.Signal[ui.Point]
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
		ui.Watch(dragging.Get, func(active, _ bool) { m.DrawerDragging = active })
		row.Children(func() {
			// TODO(mygo 1.0): .Background(p.Drawer) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Key("drawer").Style(mygostyle.Width(drawerWidth), mygostyle.Height(mygostyle.Fill), mygostyle.Background(p.Drawer), mygostyle.Dynamic(func() mygostyle.Attr {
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
			// TODO(mygo 1.0): .Background(background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Radius(32 * shown) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			main := ui.Column().Key("main").Style(mygostyle.Width(func() float32 { return screen.Get().Width }), mygostyle.Height(mygostyle.Fill), mygostyle.Background(bg), safeAreaPadding(safe), mygostyle.Overflow(mygostyle.Clip), mygostyle.Dynamic(func() mygostyle.Attr { return mygostyle.Radius(32*shown(), 0, 0, 32*shown()) }))
			main.Children(func() {
				switch path {
				case "/thread":
					m.threadView(drawerVisible)
				case "/bots":
					m.botsPage()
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
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				ui.Show(func() bool { return shown() > 0.001 }, func() {
					ui.Box().Key("scrim").Label(tr("Close sidebar")).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.Background(func() mygostyle.Color {
						return mygostyle.RGBA(0, 0, 0, 0.45*shown())
					}))
				}, func() {
					ui.Box().Key("edge").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Left(0), mygostyle.Bottom(0), mygostyle.Width(24))
				})
			})
		})
		row.OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				m.pressOpen = m.Menu && ev.X >= bounds.W
				m.pressX = ev.X
			case ui.PointerRelease:
				if m.pressOpen && !dragging.Peek() && max(ev.X-m.pressX, m.pressX-ev.X) < 8 {
					m.Menu = false
					m.Refresh()
				}
				m.pressOpen = false
			case ui.PointerCancel:
				m.pressOpen = false
			}
		})
	})
}

// drawerContent is the drawer: the desktop, its agent quotas, the
// projects to show, and the connection's actions.
func (m *App) drawerContent(settledOpen func() bool) {
	c := ui.Current()
	p := m.Pal
	query := widgets.ValueSignal(&m.DrawerQuery)
	searchOpen := func() bool {
		m.revision().Get()
		return m.DrawerSearch
	}
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 10, 0, 10), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
		ui.DynamicOn(m.revision().Get, func(_ uint64) { m.drawerDesktopSwitcher() })
		label := func() string {
			m.revision().Get()
			if m.DrawerSearch {
				return tr("Close search")
			}
			return tr("Search conversations")
		}
		// TODO(mygo 1.0): this handler changes m.DrawerSearch, m.DrawerQuery, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		m.circle("search", label(), func() { widgets.Icon("search", 22, p.ink) }).Label(label).OnClick(func() {
			defer m.Refresh()
			m.DrawerSearch = !m.DrawerSearch
			query.Set("")
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	ui.Show(searchOpen, func() {
		// The field opens down from the switcher, as a search bar does; it
		// takes the focus as it starts to show.
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		ui.Box().Key("drawer-query-wrap").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 10, 0, 10)).Style(widgets.Disclosure).Children(func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.DrawerQuery in a *ui.Signal and pass it
			// TODO(mygo 1.0): .Background(p.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			search := ui.TextInput(query).Placeholder(tr("Search conversation titles")).ReturnKey(ui.ReturnSearch).Capitalize(ui.CapitalizeNone)
			search.Key("drawer-query").Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(44), mygostyle.Padding(10, 12), mygostyle.Radius(12), mygostyle.Background(p.surface), mygostyle.BorderWidth(0), mygostyle.BorderColor(p.surface), mygostyle.FontSize(m.Font(16))).Label(tr("Search conversations")).AutoFocus().KeyboardDismiss(ui.KeyboardDismissInteractive)
			search.OnSubmit(func() {
				c.Blur()
			})
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if m.err != "" {
		// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(m.err).Key("drawer-error").Style(mygostyle.Padding(0, 10, 0, 10), mygostyle.FontSize(m.Font(13)), mygostyle.TextColor(widgets.Danger), mygostyle.LineHeight(1.4)).Style(widgets.Disclosure)
	}
	m.drawerQuotas(settledOpen)

	// Reserve touch drags before the conversation buttons take their presses.
	// A finger's pan comes to this handler first, as a precise scroll;
	// stationary taps press the buttons, and vertical scrolls go on to the list.
	// It slides as the search field, an error or the quotas open above it.
	drawerList := ui.ScrollView().Key("drawer-projects").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Grow(1), mygostyle.MinHeight(0)).Style(widgets.Follow)
	widgets.ScrollbarsWhileScrolling(drawerList)
	// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
	drawerList.OnScroll(func(ev ui.ScrollEvent) bool {
		// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
		if ev.Precise && !ev.Momentum && ev.DX > 8 && ev.DX > max(ev.DY, -ev.DY) {
			m.Menu = false
			m.Refresh()
			return true
		}
		return false
	}).Children(func() {
		ui.Show(searchOpen, func() {
			ui.Column().Key("drawer-search").Style(mygostyle.Width(mygostyle.Fill), widgets.CrossFade).Children(func() {
				matches := ui.NewMemoFunc(func() []appmodel.ThreadReference {
					m.revision().Get()
					return appmodel.MatchingThreadRefs(m.allPhoneProjects(), 0, strings.TrimSpace(query.Get()))
				}, nil)
				ui.Show(func() bool { return len(matches.Get()) == 0 }, func() {
					ui.Text(tr("No matching conversations")).Style(mygostyle.Padding(12, 10), mygostyle.FontSize(m.Font(14)), mygostyle.TextColor(p.muted))
				})
				ui.ForStore(matches, func(match appmodel.ThreadReference) int { return match.ID }, func(match *ui.Store[appmodel.ThreadReference]) {
					m.drawerThread(func() model.Thread { return match.Get().Thread })
				})
			})
		}, func() {
			ui.Column().Key("drawer-browse").Style(mygostyle.Width(mygostyle.Fill), widgets.CrossFade).Children(func() {
				// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
				automations := m.phoneButton().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(48), mygostyle.Padding(0, 10), mygostyle.Gap(12), mygostyle.Radius(12)).Label(tr("Automations"))
				automations.Children(func() {
					widgets.Icon("clock", 21, p.ink)
					// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Automations")).Style(mygostyle.FontSize(m.Font(17)), mygostyle.FontWeight(400))
				})
				// TODO(mygo 1.0): this handler changes m.Autos.RequestedAt, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				automations.OnClick(func() {
					defer m.Refresh()
					m.Autos.RequestedAt = time.Time{}
					m.OpenDrawerPage("/automations")
				})
				ui.Box().Key("navigation-separator").Style(mygostyle.Height(16))
				ui.Show(func() bool {
					m.revision().Get()
					return m.State.BotsSupported
				}, m.drawerBots)
				// TODO(mygo 1.0): drawerActivity no longer takes a context: give the key to the element it makes with .Key
				m.drawerActivity()
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Projects")).Key("projects-title").Style(mygostyle.FontSize(m.Font(13)), mygostyle.FontWeight(500), mygostyle.TextColor(p.muted), mygostyle.Padding(0, 10), mygostyle.Margin(0, 0, 6, 0)).Style(widgets.Follow)
				ui.Watch(func() bool {
					m.revision().Get()
					return !m.projectsExpanded && len(m.State.Projects) > 0
				}, func(initialize, _ bool) {
					if initialize {
						m.ExpandedProject, m.projectsExpanded = m.selectedProject().Path, true
						m.Refresh()
					}
				})
				ui.ForStore(func() []model.ProjectSnapshot {
					m.revision().Get()
					return m.State.Projects
				}, func(p model.ProjectSnapshot) string { return p.Path }, m.drawerProject)
			})
		})
	})
	ui.Row().Key("drawer-footer").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 10, 0, 10), mygostyle.Gap(12), mygostyle.Align(mygostyle.Center)).Children(func() {
		// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
		// TODO(mygo 1.0): .Background(p.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(p.Bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		newThread := m.phoneButton().Style(mygostyle.MinWidth(0), mygostyle.Shrink(1), mygostyle.MinHeight(46), mygostyle.Padding(0, 18), mygostyle.Gap(10), mygostyle.Radius(23), mygostyle.Background(p.ink), mygostyle.TextColor(p.Bg)).Label(tr("New thread"))
		newThread.Children(func() {
			widgets.Icon("edit", 20, p.Bg)
			// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			label := ui.Text(tr("New thread")).Style(mygostyle.FontSize(m.Font(16)), mygostyle.FontWeight(600), mygostyle.MinWidth(0), mygostyle.Shrink(1), mygostyle.Ellipsis("…"))
			if m.textScale > 1.3 {
				// TODO(mygo 1.0): .MaxLines is an attribute now: put s.MaxLines(…) in the element's Style, given a signal or a function of the state
				label.Style(mygostyle.MaxLines(2))
			} else {
				// TODO(mygo 1.0): .SingleLine is an attribute now: put s.SingleLine(…) in the element's Style, given a signal or a function of the state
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
var drawerMotion = widgets.SpringSmooth

// showProject selects the phone's workspace and toggles its conversation list.
func (m *App) ShowProject(path string) {
	m.Selected, m.projectsExpanded = path, true
	if m.ExpandedProject == path {
		m.ExpandedProject = ""
	} else {
		m.ExpandedProject = path
	}
}

func (m *App) threadView(drawerVisible func() bool) {
	p := m.Pal
	cur := m.Viewer.Current()
	listed, proj := m.find(m.Open)
	title, agent := m.Title, cur.Agent
	if listed.Title != "" {
		title = listed.Title
	}
	if agent == "" {
		agent = listed.Agent
	}
	if m.Open == 0 {
		title, agent, proj = tr("New conversation"), m.composerAgent(), m.project(m.NewProject)
	}
	if agent == "" && m.Open != 0 {
		agent = model.ThreadAgent(listed)
	}
	if title == "" {
		title = tr("Conversations")
	}
	sub := proj.Name
	if agent != "" {
		sub = appmodel.AgentName(agent)
		if proj.Name != "" {
			sub += " · " + proj.Name
		}
	}
	if line := m.HeaderConnectionLine(); line != "" {
		sub = line
	}
	m.navBar(navBarOptions{
		Path:          "/thread",
		Title:         msgfmt.NativeText(title),
		Subtitle:      sub,
		TrailingCount: 1,
		Trailing: func() {
			more := m.navAction("more", tr("More"), "dots")
			m.conversationActions(more, proj.Path)
		},
	})
	// In a conversation the messages scroll under the composer, which
	// floats over their bottom; a new or pending one keeps it below them.
	pendingThread, pending := m.PendingSendThread(cur)
	floating := !pending && m.Open != 0
	// Only the opaque part of the floating bar obscures the last message.
	composerHeight := ui.NewSignal[float32](0)
	ui.Column().Key("conversation-body").Style(mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Width(mygostyle.Fill)).Children(func() {
		ui.Column().Style(mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Width(mygostyle.Fill)).Children(func() {
			if pending {
				m.View.MessageList(func() model.Thread { return pendingThread })
				m.pendingSendStatus()
			} else if m.Open == 0 {
				m.newConversationView(proj, drawerVisible)
			} else {
				m.View.MessageListWithOverlay(m.Viewer.Current, func() float32 {
					return max(0, composerHeight.Get()-composerFade)
				})
			}
		})
		// The bar moves with the composer's box as it opens and closes, on
		// the same spring: the box grows up from the page's bottom.
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		bar := ui.Column().Key("composer-overlay").Style(mygostyle.Width(mygostyle.Fill)).Style(m.composerMorph())
		if floating {
			// The parent already stops at the safe edge, including while the
			// keyboard animates. Anchor the bar there as its height changes.
			bar.Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.Padding(composerFade, 0, 0, 0),
				mygostyle.Dynamic(func() mygostyle.Attr {
					fade := min(1, composerFade/max(composerHeight.Get(), composerFade))
					return ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
						{Color: p.Bg.Alpha(0), At: 0}, {Color: p.Bg.Alpha(0.85), At: fade * 0.6}, {Color: p.Bg, At: fade},
					}})
				}))
			ui.Watch(bar.Size().Get, func(size, _ ui.Size) {
				composerHeight.Set(size.Height)
			})
		}
		bar.Children(func() {
			m.View.Footer()
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, a := range m.ApprovalsFor(cur.ServerID) {
				if inComposer(a) {
					continue // the composer asks it
				}
				// A request rises into place over the composer as it comes,
				// and fades as it is answered.
				ui.Column().Key("approval:" + string(a.ID)).Style(mygostyle.Width(mygostyle.Fill)).Style(widgets.Reveal).Children(func() { m.approvalCard(a) })
			}
			m.composer(agent)
		})
	})
}

func (m *App) newConversationView(proj model.ProjectSnapshot, drawerVisible func() bool) {
	c := ui.Current()
	p := m.Pal
	items := ui.NewMemoFunc(func() []homeActivityItem {
		m.revision().Get()
		if m.Menu || drawerVisible() {
			return nil
		}
		return m.homeActivityItems()
	}, slices.Equal[[]homeActivityItem])
	hasActivity := ui.NewMemo(func() bool { return len(items.Get()) > 0 })
	activeIntro := mygostyle.Padding(28, 16, 20, 16)
	emptyIntro := mygostyle.Of(mygostyle.MinHeight(220), mygostyle.Justify(mygostyle.Center), mygostyle.Padding(24))
	ui.ScrollView().Key("draft-intro").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
		intro := ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Gap(14))
		intro.Style(mygostyle.Dynamic(func() mygostyle.Attr {
			if hasActivity.Get() {
				return activeIntro
			}
			return emptyIntro
		}))
		intro.Children(func() {
			ui.DynamicOn(func() string {
				m.revision().Get()
				return m.composerAgent()
			}, func(id string) {
				if id != "" {
					widgets.AgentIcon(id, 46)
				}
			})
			// TODO(mygo 1.0): .FontSize(m.Font(28)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Let’s build")).Style(mygostyle.FontSize(m.Font(28)), mygostyle.FontWeight(600))
			// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
			pick := m.phoneButton().Style(mygostyle.MaxWidth(mygostyle.Percent(100)), mygostyle.Padding(4, 8), mygostyle.Gap(6), mygostyle.Background(mygostyle.Transparent)).Label(tr("Select project"))
			pick.Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(proj.Name).Style(mygostyle.MinWidth(0), mygostyle.FontSize(m.Font(17)), mygostyle.FontWeight(500), mygostyle.TextColor(p.ink), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
				widgets.Icon("chevron-down", 15, p.muted)
			})
			// TODO(mygo 1.0): this handler changes m.projectPickerOpen, m.projectPickerQuery, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			pick.OnClick(func() {
				defer m.Refresh()
				c.Blur()
				m.projectPickerOpen, m.projectPickerQuery = true, ""
			})
			ui.Show(hasActivity, func() { m.homeActivityCards(items.Get) })
		})
	})
}

func (m *App) composerAgent() string {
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
func (m *App) composer(agent string) {
	type composerKey struct {
		agent, approval string
		mode            composerMode
		moreApprovals   int
	}
	ui.DynamicOn(func() composerKey {
		m.revision().Get()
		key := composerKey{agent: agent, mode: m.compose}
		if m.Open == 0 {
			key.agent = m.composerAgent()
		} else if request, more, ok := m.composerRequest(); ok {
			key.approval, key.moreApprovals = phoneproto.ApprovalFingerprint(request), more
		}
		return key
	}, func(key composerKey) { m.renderComposer(key.agent) })
}

func (m *App) renderComposer(agent string) {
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
	owner := fmt.Sprintf("%s:%d:%s", m.ComposerProject(), m.Open, agent)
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
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.SendErr != "" {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
				ui.Text(m.SendErr).Key("send-error").Style(mygostyle.FontSize(m.Font(13)), mygostyle.TextColor(widgets.Danger), mygostyle.Margin(0, 8)).Style(widgets.Reveal)
			}
			m.commandMenu(agent, m.ComposerProject())
			m.threadMenu(m.ComposerProject())
			m.queueView()
			m.taskStatus()
			m.collaborationTasks()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if hint := m.InlineInput.CommandHint(); hint != "" {
				// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(hint).Style(mygostyle.FontSize(m.Font(12)), mygostyle.TextColor(p.muted), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 10))
			}
		})
		// A little translucent: what scrolls under the composer shows through.
		m.noteCompose()
		request, moreRequests, asking := m.composerRequest()
		// TODO(mygo 1.0): .Background(m.composerSurface()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(m.composerEdge()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
		box := ui.Column().Key("composer-box").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(6, 6, 6, 10), mygostyle.Background(m.composerSurface()), mygostyle.BorderWidth(1), mygostyle.BorderColor(m.composerEdge()), mygostyle.Radius(26), mygostyle.Overflow(mygostyle.Clip)).Style(m.composerMorph())
		if asking || m.compose == composeModels || m.compose == composePermissions {
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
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
			effort := textutil.FirstNonEmpty(opts.Effort, selected.DefaultEffort)
			effortName := mobileEffortLabel(effort)
			// AUTO while the agent thinks as it does by default, as Claude
			// Code and pi do until a level is chosen.
			effort = effortCode(effort)
			levels, _ := m.effortLevels(agent)
			hasDraft := ui.NewMemo(func() bool {
				m.revision().Get()
				return strings.TrimSpace(m.Draft) != "" || len(m.Images) > 0
			})
			steerAvailable := func() bool { return busy.Get() && hasDraft.Get() && !asking }
			showEffort := func() bool {
				return len(levels) > 0 && c.Size().Get().Width >= 360 && m.textScale <= 1.3 && !steerAvailable()
			}
			right := func() float32 {
				width := float32(52)
				if steerAvailable() {
					width += 72
				}
				if showEffort() {
					width += max(44, dotWidth(effort, m.Font(1.9))) + 8
				}
				return width
			}
			safe := safeAreaOf()
			width := c.Size().Get().Width - safe.Left - safe.Right - 24 - 16 - 48 - right()
			style := conversation.MentionStyle(m.Font(16))
			m.InlineInput.Style, m.InlineInput.Title = style, m.View.ReferenceTitle
			line := c.ShapeText("M", mygostyle.FontSize(m.Font(16)), 0).Height
			images := ui.NewMemoFunc(func() []string {
				m.revision().Get()
				return slices.Clone(m.Images)
			}, slices.Equal[[]string])
			hasImages := ui.NewMemo(func() bool { return len(images.Get()) > 0 })
			expanded := ui.NewMemo(func() bool {
				m.revision().Get()
				if hasImages.Get() || strings.Contains(m.Draft, "\n") {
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
				placeholder := textutil.FirstNonEmpty(mobileModelLabel(selected), appmodel.AgentName(agent))
				if asking {
					placeholder = tr("Or tell it what to do instead…")
				}
				inputWidth := width
				if expanded.Peek() || ui.Untrack(steerAvailable) {
					inputWidth = c.Size().Get().Width - safe.Left - safe.Right - 24 - 28
				}
				// Clip in a parent: EditorBase's custom drawing can extend beyond
				// its own bounds when it scrolls a long paragraph to the caret.
				ui.Column().Key("editor-clip").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Overflow(mygostyle.Clip)).Children(func() {

					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
					input := m.View.ThreadInput(&m.InlineInput, m.Draft, owner, tr("Message"), placeholder, m.Font(16), inputWidth, 1, 6, func(text string) {
						m.Draft = text
						m.Refresh()
					})
					editor = input.Key("composer")
					ui.Watch(m.revision().Get, func(_, _ uint64) {
						if owner == m.InlineInput.Owner {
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
				// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
				agentButton := m.phoneButton().Style(mygostyle.Width(44), mygostyle.Height(44), mygostyle.Padding(0), mygostyle.Radius(22), mygostyle.Justify(mygostyle.Center)).Label(tr("Model settings"))
				agentButton.Children(func() { widgets.AgentIcon(agent, 24) })
				// TODO(mygo 1.0): this handler changes m.compose, m.wheel.kind, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				agentButton.OnClick(func() {
					defer m.Refresh()
					m.compose, m.wheel.kind = composeModels, ""
				})
			})
			ui.Row().Key("right-tools").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Right(6), mygostyle.Bottom(6),
				mygostyle.Width(func() float32 { return right() - 8 }), mygostyle.MinHeight(44), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), m.crossFade()).Children(func() {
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
					b.Children(func() { dotLabel(effort, m.Font(1.9), p.ink.Alpha(0.72)).Label(effortName) })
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
						look.bg, look.fg = p.ink, p.Bg
						if asking && !look.stop {
							look.bg, look.fg = p.link, mygostyle.RGB(255, 255, 255)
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
		if _, p := m.find(m.Open); p.Path != "" {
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
	if m.agentDescriptor(agent).NativeCommands {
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
	// TODO(mygo 1.0): .Background(p.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Key("commands").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Background(p.surface), mygostyle.Radius(18), mygostyle.Padding(6)).Style(widgets.Reveal).Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case !known:
			ui.Row().Style(mygostyle.Gap(8), mygostyle.Padding(10), mygostyle.Align(mygostyle.Center)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Spinner().Style(mygostyle.FontSize(m.Font(12)))
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Loading commands…")).Style(mygostyle.FontSize(m.Font(13)), mygostyle.TextColor(p.muted))
			})
		case len(shown) == 0:
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("No matching commands")).Style(mygostyle.FontSize(m.Font(13)), mygostyle.TextColor(p.muted), mygostyle.Padding(10))
		default:
			ui.ScrollView().Key("command-list").Style(mygostyle.Width(mygostyle.Fill), mygostyle.MaxHeight(260)).Children(func() {
				ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
					for _, cmd := range shown {
						// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
						item := m.phoneButton().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(52), mygostyle.Padding(0, 10), mygostyle.Radius(12)).Label("/" + cmd.Name)
						item.Children(func() {
							ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(2)).Children(func() {
								// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("/"+cmd.Name).Style(mygostyle.FontSize(m.Font(15)), mygostyle.FontWeight(500), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
								if cmd.Detail != "" {
									// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text(cmd.Detail).Style(mygostyle.FontSize(m.Font(12)), mygostyle.TextColor(p.muted), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"))
								}
							})
						})
						// TODO(mygo 1.0): this handler changes m.Draft, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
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
		if cur.ServerID != t.ServerID || model.ThreadAgent(cur) != model.ThreadAgent(t) {
			p = model.ProjectSnapshot{}
		}
		t = cur
	}
	if _, project, ok := m.referencedThread(model.ThreadRef{Source: m.State.ReferenceSource, Backend: model.ThreadAgent(t), SessionID: t.ServerID}); ok {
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
