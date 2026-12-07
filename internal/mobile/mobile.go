package mobile

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/imagepicker"
	"github.com/egoist/mygo/plugins/scanner"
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
	pendingNotification map[string]string
	win                 *mygo.Window
	DesktopAuthenticate func(context.Context) error
	Store               phonecache.SecretStore
	Desktops            MobileDesktops
	desktopSessions     map[string]phonecache.Session
	DesktopWrites       desktopPersistence
	desktopError         string
	renamingDesktop      string
	desktopNameDraft     string
	confirmRemoveDesktop string
	activeNavPath        string
	DesktopNotice        string
	desktopLoadFailed   bool
	DialDesktop         func(context.Context, string) (*remote.Conn, error)
	// view renders a conversation with the desktop's own message views, over
	// a controller that only holds what the desktop sent.
	View *conversation.View
	// composerH is the height of the composer floating over the messages,
	// in the previous frame.
	composerH float32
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
	voiceShown      *mobileVoice // the overlay's: the voice's, or the last one's as it fades out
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
	Status         string
	RetryAt        time.Time
	RetryError     string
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
	Bg, surface, ink, muted, line, sep, bubble, ok, warn, danger ui.Color
	// link colors links and iOS tint actions, unified with UIKit chrome.
	link ui.Color
	// drawer stands out from the page behind its scrim.
	Drawer ui.Color
}

var LightPalette = mobilePalette{
	Bg: ui.Hex("#ffffff"), surface: ui.Hex("#f2f2f7"), ink: ui.Hex("#141416"), muted: ui.Hex("#8e8e93"),
	line: ui.Hex("#e5e5ea"), sep: ui.Hex("#c6c6c8"), bubble: ui.Hex("#f2f2f7"),
	ok: ui.Hex("#34c759"), warn: ui.Hex("#ff9500"), danger: ui.Hex("#ff3b30"), Drawer: ui.Hex("#ffffff"),
	link: ui.Hex("#007aff"),
}

var DarkPalette = mobilePalette{
	Bg: ui.Hex("#000000"), surface: ui.Hex("#1c1c1e"), ink: ui.Hex("#f5f5f7"), muted: ui.Hex("#8e8e93"),
	line: ui.Hex("#2c2c2e"), sep: ui.Hex("#38383a"), bubble: ui.Hex("#1c1c1e"),
	ok: ui.Hex("#30d158"), warn: ui.Hex("#ff9f0a"), danger: ui.Hex("#ff453a"), Drawer: ui.Hex("#000000"),
	link: ui.Hex("#0a84ff"),
}

// applyPalette follows the system appearance. The phone runs only this
// window, so the shared colors the message views read are set here too.
func (m *App) ApplyPalette(dark bool) {
	p, t := LightPalette, ui.LightTheme()
	if dark {
		p, t = DarkPalette, ui.DarkTheme()
	}
	m.Pal, m.Dark, m.themed = p, dark, true
	widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line = p.Bg, p.Bg, p.Bg, p.ink, p.muted, p.line
	widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger = p.surface, p.surface, p.bubble, p.danger
	t.Background, t.Surface, t.SurfaceHover, t.Border = p.Bg, p.surface, p.line, p.line
	t.Text, t.TextMuted, t.Accent, t.AccentText = p.ink, p.muted, p.ink, p.Bg
	t.Danger, t.Success, t.Warning = p.danger, p.ok, p.warn
	t.FontSize = m.Font(17)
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
	m.View.ImagePreview = m.MessageImage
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
	m.receivePendingSends(m.Viewer.Current())
	// Only a live delta confirms that the phone has the completed contents;
	// sidebar metadata combined with cached messages does not.
	if appmodel.SameMessageOrder(m.Viewer.Current().Messages, d.Order) {
		m.CompletionReceived = m.completionVersion(d.Thread)
		m.markCompletionRead()
	}
}

func (m *App) ShowThread(t model.Thread) {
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
	m.voiceShown = nil // another composer: nothing of this one fades out over it
	m.composerEpoch++
	m.clearImages()
	m.Draft, m.SendErr = "", ""
	m.compose = composeText
}

func (m *App) OpenThread(t model.Thread) {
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
		m.Nav.Transition = ui.TransitionStack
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
	if m.Sending || m.voice != nil {
		return
	}
	text := strings.TrimSpace(m.Draft)
	if text == "" && len(m.Images) == 0 {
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
	if len(m.State.Agents) > 0 {
		o := m.SendOptions(agent)
		r.Options = &o
	}
	if m.Open == 0 {
		r.Project, r.Agent = m.NewProject, m.NewAgent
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

func (m *App) ViewRoot(c *ui.Context) {
	if m.voice != nil && (m.voice.owner != m.voiceOwner() || !m.voicePage() || m.Menu || m.ConversationMenu || m.projectPickerOpen) {
		m.cancelVoice()
	}
	widgets.UseInterfaceLanguage(c)
	m.View.Md.LinkMenu = widgets.MessageLinkMenu(c, m.ComposerProject())
	m.updateReconnectCountdown(c)
	m.textScale = c.Preferences().TextScale
	// Before SetTheme, the theme is the system's appearance.
	if dark := c.Theme().Dark; !m.themed || dark != m.Dark {
		m.ApplyPalette(dark)
	}
	m.View.Theme.FontSize = m.Font(17)
	c.SetTheme(m.View.Theme)
	p := m.Pal
	// Honor any safe-area padding supplied by the host.
	safe := safeAreaOf(c)
	pageColor := p.Bg
	contentSafe := safe
	if m.Loaded && m.Link != "" {
		if m.Router().Path() == "/" {
			pageColor = m.HomeBackground()
		} else if mobileGroupedPage(m.Router().Path()) {
			pageColor = m.settingsBackground()
		}
		// Keep the router's bounds fixed throughout navigation. Each page
		// owns its safe-area padding, including the outgoing page, so a
		// history change cannot resize or vertically shift the list.
		contentSafe = safeArea{}
	}
	// MyGo uses the opaque root fill for the surrounding iOS safe area,
	// including the status bar and home indicator.
	c.Root().Background(pageColor)
	ui.Column(c).Fill().Padding(contentSafe.Top, contentSafe.Right, contentSafe.Bottom, contentSafe.Left).Background(pageColor).TextColor(p.ink).FontSize(m.Font(15)).Children(func() {
		switch {
		case !m.Loaded:
			ui.Spinner(c).Margin(ui.Auto)
		case m.Link == "":
			m.pairView(c)
		default:
			nav := m.Router()
			path, location := nav.Path(), nav.Location()
			// Drawer destinations share the edge gesture; child pages pop.
			// Remote gestures own the desktop page edges; leave with its back button.
			nav.DisableBackGesture = mobilePageHasDrawer(path) || path == "/desktop"
			transition := nav.Transition
			if m.instantNavigation {
				nav.Transition = ui.TransitionNone
			} else if runtime.GOOS == "ios" && transition == ui.TransitionStack && !nav.DisableBackGesture && location == m.lastNavLocation {
				// MyGo registers edge back in Auto mode. Stack still sets the slide direction when the route changes.
				nav.Transition = ui.TransitionAuto
			}
			m.lastNavLocation, m.instantNavigation = location, false
			nav.View(c, func(page *ui.Route) {
				page.Page().Background(p.Bg).Padding(safe.Top, safe.Right, safe.Bottom, safe.Left)
				if mobileGroupedPage(page.Path()) {
					page.Page().Background(m.settingsBackground())
				}
				if mobilePageHasDrawer(page.Path()) {
					page.Page().Padding(0)
					m.listPage(c, page.Path())
					return
				}
				switch page.Path() {
				case "/settings/language":
					m.languageSettingsPage(c)
				case "/settings/voice":
					m.voiceSettingsPage(c)
				case "/settings/translation":
					m.translationSettingsPage(c)
				case "/automation":
					m.automationsPage(c, true)
				case "/automation/new":
					m.automationCreatePage(c)
				case "/git":
					m.projectGitPage(c)
				case "/web":
					m.webPage(c)
				case "/approval":
					m.approvalPage(c)
				case "/desktop":
					m.DesktopPageView(c)
				case "/desktop/add":
					m.addDesktopView(c)
				default:
					page.Page().Padding(0)
					m.listPage(c, "/")
				}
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
	m.conversationActionsSheet(c)
	m.projectPickerSheet(c)
	m.desktopFloatView(c)
	// Release the conversation after navigation reaches the new-conversation page.
	if m.Nav != nil && m.Nav.Path() == "/" && !m.Nav.Transitioning() && (m.Open != 0 || m.NewProject != "") {
		m.leave()
		c.Invalidate()
	}
}

// Derive the label from the retry deadline so a delayed frame or a return
// from the background catches up immediately, instead of counting ticks.
func (m *App) updateReconnectCountdown(c *ui.Context) {
	if m.RetryAt.IsZero() {
		return
	}
	remaining := m.RetryAt.Sub(c.Now())
	if remaining <= 0 {
		m.Status = tr("Reconnecting to desktop…")
		return
	}
	seconds := int((remaining + time.Second - 1) / time.Second)
	m.Status = fmt.Sprintf(tr("Disconnected. Retrying in %d seconds."), seconds)
	if m.RetryError != "" {
		m.Status += ": " + m.RetryError
	}
	c.After(remaining - time.Duration(seconds-1)*time.Second)
}

// circle is a round floating button, as the header's.
func (m *App) circle(c *ui.Context, key, label string, child func()) ui.Element {
	b := m.phoneCard(c.Key(key)).Size(44, 44).Padding(0).Radius(22).Background(m.Pal.surface).Justify(ui.Center).Label(label)
	b.Children(child)
	return b
}

// pill is a rounded text button; primary fills it with the ink color.
func (m *App) pill(c *ui.Context, key, label string, primary bool) ui.Element {
	bg, fg := m.Pal.surface, m.Pal.ink
	if primary {
		bg, fg = m.Pal.ink, m.Pal.Bg
	}
	b := m.phoneButton(c.Key(key)).MinHeight(44).Padding(10, 16).Radius(22).Background(bg).Justify(ui.Center).Label(label)
	b.Children(func() { ui.Text(c, label).FontSize(m.Font(14)).FontWeight(500).TextColor(fg) })
	return b
}

func (m *App) menuIcon(c *ui.Context) {
	ui.Column(c).Gap(4).Children(func() {
		for i := range 3 {
			ui.Box(c.Key(i)).Size(18, 2).Radius(1).Background(m.Pal.ink)
		}
	})
}

func (m *App) pairView(c *ui.Context) {
	p := m.Pal
	ui.Scroll(c.Key("pair-scroll")).FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().MinHeight(460).Justify(ui.Center).Gap(16).Padding(28, 24, 32, 24).Children(func() {
			ui.Row(c).Size(64, 64).Radius(16).Background(p.surface).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				widgets.Icon(c, "terminal-2", 30, p.ink)
			})
			ui.Text(c, tr("Connect to Miya")).FontSize(m.Font(26)).FontWeight(700).Margin(6, 0, 0, 0)
			ui.Text(c, tr("Open Miya on your desktop, enable mobile connections in Settings → Phone, then scan the QR code.")).FontSize(m.Font(15)).TextColor(p.muted).LineHeight(1.5)
			scan := m.phoneButton(c.Key("scan")).FillWidth().MinHeight(50).Radius(mobileRadiusCard).Background(p.link).Justify(ui.Center).Gap(8).Label(tr("Scan to connect"))
			scan.Children(func() {
				if m.scanning {
					ui.Spinner(c).TextColor(ui.RGB(255, 255, 255))
				}
				ui.Text(c, tr("Scan to connect")).FontSize(m.Font(16)).FontWeight(600).TextColor(ui.RGB(255, 255, 255))
			})
			if scan.Clicked() {
				m.scan()
			}
			ui.Column(c).FillWidth().Gap(10).Padding(12).Background(p.surface).Radius(mobileRadiusCard).Children(func() {
				input := ui.TextInput(c.Key("paste"), &m.Paste).Label(tr("Desktop connection code")).Placeholder(tr("Or paste a connection code")).
					FillWidth().MinHeight(44).Padding(10, 12).FontSize(m.Font(16)).Background(m.groupedSurface()).Border(0.5, p.line).Radius(mobileRadiusControl).
					Keyboard(ui.KeyboardASCII).Autocorrect(false).Capitalize(ui.CapitalizeNone).ReturnKey(ui.ReturnGo)
				m.pairInput.restore(input)
				if input.Submitted() && strings.TrimSpace(m.Paste) != "" {
					m.pair(m.Paste)
				}
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					pasteBtn := m.phoneButton(c.Key("paste-code")).Grow(1).Basis(0).MinWidth(0).MinHeight(44).Radius(mobileRadiusControl).Background(m.groupedSurface()).Justify(ui.Center).KeepFocus().Label(tr("Paste"))
					pasteBtn.Children(func() { ui.Text(c, tr("Paste")).FontSize(m.Font(15)).FontWeight(500).TextColor(p.link) })
					if pasteBtn.Clicked() {
						m.pairInput.paste(c, input, &m.Paste, false)
					}
					connectBtn := m.phoneButton(c.Key("paste-connect")).Grow(1).Basis(0).MinWidth(0).MinHeight(44).Radius(mobileRadiusControl).Background(p.ink).Justify(ui.Center).Label(tr("Connect"))
					connectBtn.Children(func() { ui.Text(c, tr("Connect")).FontSize(m.Font(15)).FontWeight(600).TextColor(p.Bg) })
					if connectBtn.Clicked() {
						m.pair(m.Paste)
					}
				})
			})
			if m.err != "" {
				ui.Text(c.Key("pair-error"), m.err).TextColor(p.danger).FontSize(m.Font(14)).LineHeight(1.4).Transition(widgets.Reveal)
			}
			if m.desktopLoadFailed {
				if m.secondaryActionButton(c, "reload-desktops", tr("Reload desktops"), false).Clicked() {
					go m.loadSaved()
				}
			}
		})
	})
}

func (m *App) listView(c *ui.Context) {
	p := m.Pal
	prevPath := m.activeNavPath
	m.activeNavPath = "/"
	defer func() { m.activeNavPath = prevPath }()
	ui.Column(c.Key("home-nav")).FillWidth().Shrink(0).Children(func() {
		ui.Row(c).FillWidth().MinHeight(56).Padding(0, 12).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Row(c.Key("nav-leading")).MinWidth(44).AlignItems(ui.Center).Justify(ui.Start).Children(func() {
				if m.navAction(c, "menu", tr("Desktop connections"), "layout-sidebar").Clicked() {
					m.Menu = !m.DrawerVisible
				}
			})
			ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(2).Children(func() {
				ui.Text(c, "Miya").FontSize(min(m.Font(16), 22)).FontWeight(600).SingleLine().Ellipsis("…")
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					dot, label := p.muted, m.HeaderConnectionLine()
					if label == "" {
						dot, label = p.ok, m.DesktopName()
						if label == "" {
							label = tr("Connected")
						}
					}
					// Connecting, connected and retrying cross over in place.
					ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(dot).Transition(widgets.HoverColors)
					ui.Text(c, strings.TrimSuffix(label, ".local")).FontSize(min(m.Font(12), 15)).TextColor(p.muted).SingleLine().Ellipsis("…").ContentTransition(ui.ContentTransition{})
				})
			})
			ui.Row(c.Key("nav-trailing")).MinWidth(44).AlignItems(ui.Center).Justify(ui.End).Children(func() {
				more := m.navAction(c, "more", tr("More"), "dots")
				m.conversationActions(c, more, m.selectedProject().Path)
			})
		})
	})
	if len(m.State.Projects) == 0 {
		ui.Column(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			if m.Connected {
				ui.Text(c, tr("No projects on this desktop yet")).TextColor(p.muted)
			} else {
				ui.Spinner(c)
			}
		})
		return
	}
	m.newConversationView(c, m.selectedProject())
	m.composer(c, m.composerAgent(), false)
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
func (m *App) listPage(c *ui.Context, path string) {
	p := m.Pal
	safe := safeAreaOf(c)
	screen := c.Root().Bounds().W
	w := min(float32(320), screen*0.84)
	m.DrawerW = w
	if m.Link == "" {
		m.Menu = false
	}
	want := float32(0)
	if m.Menu {
		want = w
	}
	if !m.DrawerDragging && m.DrawerOffset.X != want {
		// The menu button, a project or the scrim moved it: animate there.
		m.DrawerOffset = ui.Point{X: want}
	}
	ui.Box(c.Key("drawer-clip")).Fill().Clip().Children(func() {
		row := ui.Row(c.Key("drawer-row")).Width(w+screen).Shrink(0).FillHeight().Margin(0, 0, 0, -w).AlignItems(ui.Stretch).Background(p.Drawer)
		// The drawer is always drawn by a finger sliding along the edge of the
		// page; a control that drags its own value, such as the effort bar's
		// track, keeps the drags it starts on it (mygo's touch layer).
		row.Draggable(&m.DrawerOffset, ui.DraggableOptions{
			Axis:   ui.Horizontal,
			Bounds: &ui.Rect{W: w},
			// Shown within its bounds: a throw's spring overshoots its rest,
			// which swung the page far past the left edge as the drawer closed.
			Rigid:     true,
			Snap:      ui.Nearest(ui.Point{}, ui.Point{X: w}),
			Animation: drawerMotion,
		})
		shown := max(0, min(1, row.DragOffset().X/w))
		if _, _, ended := row.DragEnded(); ended {
			m.Menu = m.DrawerOffset.X > w/2
		}
		m.DrawerDragging = row.Dragging()
		m.DrawerVisible = shown > 0.001
		quotaShown := m.DrawerVisible || m.Menu || m.DrawerDragging
		if quotaShown && !m.quotaDrawerShown && m.Connected && m.Conn != nil {
			m.sendPhoneAction(remote.Request{Op: "quota"})
		}
		if !quotaShown {
			m.QuotaOpen = false
		}
		m.quotaDrawerShown = quotaShown
		row.Children(func() {
			ui.Column(c.Key("drawer")).Width(w).FillHeight().Background(p.Drawer).Padding(safe.Top+12, 14, safe.Bottom+16, safe.Left+14).Gap(12).Children(func() {
				if m.DrawerVisible || m.Menu || m.DrawerDragging {
					m.drawerContent(c)
				}
			})
			background := m.HomeBackground()
			if path != "/" {
				background = p.Bg
			}
			if mobileGroupedPage(path) {
				background = m.settingsBackground()
			}
			if m.Dark {
				background = background.Mix(ui.Hex("#141414"), shown)
			}
			// Keep the same clip while moving, and restore the resting page
			// continuously instead of changing its surface on the final frame.
			main := ui.Column(c.Key("main")).Width(screen).FillHeight().Background(background).
				Padding(safe.Top, safe.Right, safe.Bottom, safe.Left).Radius(32*shown, 0, 0, 32*shown).Clip()
			main.Children(func() {
				switch path {
				case "/thread":
					m.threadView(c)
				case "/bots":
					m.botsPage(c)
				case "/memory":
					m.memoryPage(c)
				case "/automations":
					m.automationsPage(c, false)
				case "/settings":
					m.settingsView(c)
				case "/desktops":
					m.desktopsView(c)
				default:
					m.listView(c)
				}
				if m.DrawerVisible {
					// The scrim covers the list: a tap on it closes the drawer,
					// a drag on it moves the drawer.
					ui.Box(c.Key("scrim")).Label(tr("Close sidebar")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(ui.RGBA(0, 0, 0, 0.45*shown))
				} else {
					// Reserve the left edge for pulling out the drawer.
					ui.Box(c.Key("edge")).Absolute().Top(0).Left(0).Bottom(0).Width(24)
				}
			})
		})
		// A finger moves a few points as it taps, which MyGo counts as a drag
		// and no click; letting go of a press that began on the scrim closes
		// the drawer either way.
		// Only while the drawer shows: asking for clicks makes the row a
		// click target, which would keep the edge from pulling it out.
		// A finger leaves no pointer over the scrim once it lifts, so where
		// the press began decides, and only a press on an open drawer: one
		// pulling it out from the edge ends right of it too.
		if m.DrawerVisible {
			pressed := row.Pressed()
			clicked := row.Clicked()
			if pressed && !m.rowPressed {
				m.pressX, m.pressOpen = -1, m.Menu
				if x, _, ok := row.PointerPosition(); ok {
					m.pressX = x
				}
			}
			released := m.rowPressed && !pressed
			m.rowPressed = pressed
			if m.pressOpen && m.pressX >= w && (clicked || released) {
				m.Menu, m.pressOpen = false, false
			}
		} else {
			m.rowPressed, m.pressOpen = false, false
		}
	})
	// Buttons and scrim taps commit during this frame; drags commit on
	// release. Give feedback now, without waiting for the slide to finish.
	if !m.DrawerDragging && m.drawerFeedbackOpen != m.Menu {
		m.drawerFeedbackOpen = m.Menu
		mobileFeedback(mygo.Haptics.Light)
	}
}

// drawerContent is the drawer: the desktop, its agent quotas, the
// projects to show, and the connection's actions.
func (m *App) drawerContent(c *ui.Context) {
	p := m.Pal
	ui.Row(c).FillWidth().PaddingX(10).Gap(8).AlignItems(ui.Center).Children(func() {
		m.drawerDesktopSwitcher(c)
		label := tr("Search conversations")
		if m.DrawerSearch {
			label = tr("Close search")
		}
		if m.circle(c, "search", label, func() { widgets.Icon(c, "search", 22, p.ink) }).Clicked() {
			m.DrawerSearch = !m.DrawerSearch
			m.DrawerQuery = ""
		}
	})
	if m.DrawerSearch {
		// The field opens down from the switcher, as a search bar does; it
		// takes the focus as it starts to show.
		ui.Box(c.Key("drawer-query-wrap")).FillWidth().PaddingX(10).Transition(widgets.Disclosure).Children(func() {
			search := ui.TextInput(c.Key("drawer-query"), &m.DrawerQuery).FillWidth().MinHeight(44).Padding(10, 12).Radius(12).
				Background(p.surface).Border(0, p.surface).FontSize(m.Font(16)).Label(tr("Search conversations")).Placeholder(tr("Search conversation titles")).AutoFocus().
				ReturnKey(ui.ReturnSearch).Capitalize(ui.CapitalizeNone).KeyboardDismiss(ui.KeyboardDismissInteractive)
			if search.Submitted() {
				c.Blur()
			}
		})
	}
	if m.err != "" {
		ui.Text(c.Key("drawer-error"), m.err).PaddingX(10).FontSize(m.Font(13)).TextColor(widgets.Danger).LineHeight(1.4).Transition(widgets.Disclosure)
	}
	m.drawerQuotas(c.Key("drawer-quotas"))

	// Reserve touch drags before the conversation buttons take their presses.
	// A finger's pan comes to this handler first, as a precise scroll;
	// stationary taps press the buttons, and vertical scrolls go on to the list.
	// It slides as the search field, an error or the quotas open above it.
	drawerList := ui.Scroll(c.Key("drawer-projects")).FillWidth().Grow(1).MinHeight(0).Transition(widgets.Follow)
	widgets.ScrollbarsWhileScrolling(c, drawerList)
	drawerList.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputScroll && ev.Precise && !ev.Momentum && ev.DX > 8 && ev.DX > max(ev.DY, -ev.DY) {
			m.Menu = false
			return true
		}
		return false
	}).Children(func() {
		// Searching and browsing cross over each other; within each, rows
		// come, go and make room (drawerThread).
		mode := "drawer-browse"
		if m.DrawerSearch {
			mode = "drawer-search"
		}
		ui.Column(c.Key(mode)).FillWidth().Transition(widgets.CrossFade).Children(func() {
			if m.DrawerSearch {
				matches := appmodel.MatchingThreadRefs(m.allPhoneProjects(), 0, strings.TrimSpace(m.DrawerQuery))
				if len(matches) == 0 {
					ui.Text(c.Key("no-matches"), tr("No matching conversations")).Padding(12, 10).FontSize(m.Font(14)).TextColor(p.muted).Transition(widgets.CrossFade)
				}
				for _, match := range matches {
					m.drawerThread(c.Key(match.ID), match.Thread)
				}
				return
			}
			automations := m.phoneButton(c.Key("automations")).FillWidth().MinHeight(48).Padding(0, 10).Gap(12).Radius(12).Label(tr("Automations"))
			automations.Children(func() {
				widgets.Icon(c, "clock", 21, p.ink)
				ui.Text(c, tr("Automations")).FontSize(m.Font(17)).FontWeight(400)
			})
			if automations.Clicked() {
				m.Autos.RequestedAt = time.Time{}
				m.OpenDrawerPage("/automations")
			}
			ui.Box(c.Key("navigation-separator")).Height(16)
			if m.State.BotsSupported {
				m.drawerBots(c.Key("bots-section"))
			}
			m.drawerActivity(c.Key("activity"))
			ui.Text(c.Key("projects-title"), tr("Projects")).FontSize(m.Font(13)).FontWeight(500).TextColor(p.muted).Padding(0, 10).Margin(0, 0, 6, 0).Transition(widgets.Follow)
			if !m.projectsExpanded && len(m.State.Projects) > 0 {
				m.ExpandedProject, m.projectsExpanded = m.selectedProject().Path, true
			}
			for _, pr := range m.State.Projects {
				m.drawerProject(c.Key("drawer:"+pr.Path), pr)
			}
		})
	})
	ui.Row(c.Key("drawer-footer")).FillWidth().PaddingX(10).Gap(12).AlignItems(ui.Center).Children(func() {
		newThread := m.phoneButton(c.Key("new-thread")).MinWidth(0).Shrink(1).MinHeight(46).Padding(0, 18).Gap(10).Radius(23).Background(p.ink).TextColor(p.Bg).Label(tr("New thread"))
		newThread.Children(func() {
			widgets.Icon(c, "edit", 20, p.Bg)
			label := ui.Text(c, tr("New thread")).FontSize(m.Font(16)).FontWeight(600).MinWidth(0).Shrink(1).Ellipsis("…")
			if m.textScale > 1.3 {
				label.MaxLines(2)
			} else {
				label.SingleLine()
			}
		})
		if newThread.Clicked() {
			m.StartConversation(m.selectedProject().Path, m.composerAgent())
		}
		ui.Spacer(c)
		if m.circle(c, "settings", tr("Settings"), func() { widgets.Icon(c, "settings", 21, p.ink) }).Size(46, 46).Radius(23).Clicked() {
			m.OpenDrawerPage("/settings")
		}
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

func (m *App) threadView(c *ui.Context) {
	p := m.Pal
	cur := m.Viewer.Current()
	listed, proj := m.find(m.Open)
	title, agent, busy := m.Title, cur.Agent, cur.Busy || listed.Busy
	if listed.Title != "" {
		title = listed.Title
	}
	if agent == "" {
		agent = listed.Agent
	}
	if m.Open == 0 {
		title, agent, busy, proj = tr("New conversation"), m.NewAgent, false, m.project(m.NewProject)
	}
	if agent == "" {
		agent = m.defaultAgent()
	}
	if title == "" {
		title = tr("Conversations")
	}
	sub := appmodel.AgentName(agent)
	if proj.Name != "" {
		sub += " · " + proj.Name
	}
	if line := m.HeaderConnectionLine(); line != "" {
		sub = line
	}
	m.navBar(c, navBarOptions{
		Path:          "/thread",
		Title:         msgfmt.NativeText(title),
		Subtitle:      sub,
		TrailingCount: 1,
		Trailing: func() {
			more := m.navAction(c, "more", tr("More"), "dots")
			m.conversationActions(c, more, proj.Path)
		},
	})
	// In a conversation the messages scroll under the composer, which
	// floats over their bottom; a new or pending one keeps it below them.
	pendingThread, pending := m.PendingSendThread(cur)
	floating := !pending && m.Open != 0
	// The bar reaches under the home indicator, past the bottom of the
	// messages, which keep room only for what is above it.
	safe := safeAreaOf(c)
	m.View.BottomInset = 0
	if floating {
		// The fade over the bar's top may cover the list's own padding.
		m.View.BottomInset = max(0, m.composerH-safe.Bottom-composerFade)
	}
	ui.Column(c.Key("conversation-body")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			if pending {
				m.View.MessageList(c, pendingThread)
				m.pendingSendStatus(c)
			} else if m.Open == 0 {
				m.newConversationView(c, proj)
			} else {
				m.View.MessageList(c, cur)
			}
		})
		// The bar moves with the composer's box as it opens and closes, on
		// the same spring: the box grows up from the page's bottom.
		bar := ui.Column(c.Key("composer-overlay")).FillWidth().Transition(m.composerMorph(c))
		if floating {
			// What scrolls under the bar fades out over its top, so the
			// turn's status and the composer read on the page's own color.
			fade := min(1, 28/max(m.composerH, 28))
			bar.Absolute().Left(0).Right(0).Bottom(-safe.Bottom).Padding(composerFade, 0, safe.Bottom, 0).
				LinearGradient(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
					{Color: p.Bg.Alpha(0), At: 0}, {Color: p.Bg.Alpha(0.85), At: fade * 0.6}, {Color: p.Bg, At: fade},
				}})
		}
		bar.Children(func() {
			m.View.Footer()
			for _, a := range m.ApprovalsFor(cur.ServerID) {
				if inComposer(a) {
					continue // the composer asks it
				}
				// A request rises into place over the composer as it comes,
				// and fades as it is answered.
				ui.Column(c.Key("approval:" + string(a.ID))).FillWidth().Transition(widgets.Reveal).Children(func() { m.approvalCard(c, a) })
			}
			m.composer(c, agent, busy)
		})
		h := float32(0)
		if floating {
			h = bar.LayoutBounds().H
		}
		if h != m.composerH {
			m.composerH = h
			c.After(0)
		}
	})
}

func (m *App) newConversationView(c *ui.Context, proj model.ProjectSnapshot) {
	p := m.Pal
	agent := m.composerAgent()
	waiting, running, completed := m.SidebarActivityThreads()
	hasActivity := !m.DrawerVisible && !m.Menu && len(waiting)+len(running)+len(completed) > 0
	ui.Scroll(c.Key("draft-intro")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		intro := ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(14)
		if hasActivity {
			intro.Padding(28, 16, 20, 16)
		} else {
			intro.MinHeight(220).Justify(ui.Center).Padding(24)
		}
		intro.Children(func() {
			widgets.AgentIcon(c, agent, 46)
			ui.Text(c, tr("Let’s build")).FontSize(m.Font(28)).FontWeight(600)
			pick := m.phoneButton(c.Key("pick-project")).MaxWidthPercent(100).Padding(4, 8).Gap(6).Background(ui.Transparent).Label(tr("Select project"))
			pick.Children(func() {
				ui.Text(c, proj.Name).MinWidth(0).FontSize(m.Font(17)).FontWeight(500).TextColor(p.ink).SingleLine().Ellipsis("…")
				widgets.Icon(c, "chevron-down", 15, p.muted)
			})
			if pick.Clicked() {
				c.Blur()
				m.projectPickerOpen, m.projectPickerQuery = true, ""
			}
			if hasActivity {
				m.homeActivityCards(c.Key("home-activity"), waiting, running, completed)
			}
		})
	})
}

func (m *App) composerAgent() string {
	if m.NewAgent != "" {
		return m.NewAgent
	}
	if m.State.Agent != "" {
		return m.State.Agent
	}
	return m.defaultAgent()
}

// composerFade is the room over the floating composer where the messages
// scrolling under it fade out.
const composerFade = 18

// composer is the floating message box: the agent, the text, the model's
// effort, and a button that sends, or stops a running turn.
func (m *App) composer(c *ui.Context, agent string, busy bool) {
	p := m.Pal
	m.InlineInput.Commands, _ = m.composerCommands(agent, m.ComposerProject())
	owner := fmt.Sprintf("%s:%d:%s", m.ComposerProject(), m.Open, agent)
	if m.InlineInput.Doc != nil && m.InlineInput.Owner == owner {
		m.InlineInput.Sync(m.Draft, func(text string) { m.Draft = text })
	}
	topPadding := float32(6)
	if len(m.Outbox) > 0 || m.View.TurnStatusVisible(m.Viewer.Current()) {
		topPadding = 0
	}
	// Keyed: what comes before it in the bar (the turn's status, approvals)
	// comes and goes, and must not move the editor to another identity, which
	// would take its focus and close the keyboard.
	ui.Column(c.Key("composer-column")).FillWidth().Padding(topPadding, 12, 10, 12).Gap(6).Children(func() {
		m.voiceStatus(c)
		if m.SendErr != "" {
			ui.Text(c.Key("send-error"), m.SendErr).FontSize(m.Font(13)).TextColor(widgets.Danger).Margin(0, 8).Transition(widgets.Reveal)
		}
		m.commandMenu(c, agent, m.ComposerProject())
		m.threadMenu(c, m.ComposerProject())
		m.queueView(c)
		m.taskStatus(c)
		m.collaborationTasks(c)
		if hint := m.InlineInput.CommandHint(); hint != "" {
			ui.Text(c, hint).FontSize(m.Font(12)).TextColor(p.muted).FillWidth().Wrap().Padding(0, 10)
		}
		// A little translucent: what scrolls under the composer shows through.
		m.noteCompose(c)
		request, moreRequests, asking := m.composerRequest()
		box := ui.Column(c.Key("composer-box")).FillWidth().Padding(6, 6, 6, 10).Background(m.composerSurface()).
			Border(1, m.composerEdge()).Radius(26).Clip().Transition(m.composerMorph(c))
		if asking || m.compose == composeModels || m.compose == composePermissions {
			box.Padding(10, 10, 6, 10).Radius(30)
		}
		box.Children(func() {
			if asking {
				m.requestPanel(c, request, moreRequests)
			}
			switch m.compose {
			case composeModels, composePermissions:
				m.composerPanel(c, agent)
				return
			case composeEffort:
				m.effortBar(c, agent)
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
			hasDraft := strings.TrimSpace(m.Draft) != "" || len(m.Images) > 0
			steerAvailable := busy && hasDraft && !asking
			showEffort := len(levels) > 0 && c.Root().Bounds().W >= 360 && m.textScale <= 1.3 && !steerAvailable
			right := float32(52)
			if steerAvailable {
				right += 72
			}
			if showEffort {
				right += max(44, dotWidth(effort, m.Font(1.9))) + 8
			}
			safe := safeAreaOf(c)
			width := c.Root().Bounds().W - safe.Left - safe.Right - 24 - 16 - 48 - right
			style := conversation.MentionStyle(c, m.Font(16))
			m.InlineInput.Style, m.InlineInput.Title = style, m.View.ReferenceTitle
			text := m.InlineInput.Text(m.Draft)
			_, h := ui.ShapeRichText(conversation.InlineThreadSpans(text, m.Font(16)), style.Font, max(1, width)).Size()
			_, line := c.MeasureText(0, ui.Span{Text: "M", Size: m.Font(16)})
			// Attachments stack over the text, which goes under them.
			expanded := strings.Contains(m.Draft, "\n") || h > line*1.5 || steerAvailable || len(m.Images) > 0
			if text.Len() > 0 {
				if a := text.AttributesAt(0).Attachment; a != nil && a.Width > width {
					expanded = true
				}
			}
			var voiceSpacer ui.Element
			if len(m.Images) > 0 {
				ui.Row(c.Key("attachments-row")).FillWidth().AlignItems(ui.Stretch).Children(func() {
					m.attachmentStack(c, agent)
					voiceSpacer = ui.Box(c.Key("attachments-voice")).Grow(1).MinWidth(0)
				})
			}
			area := ui.Column(c.Key("input-area")).FillWidth().MinHeight(44).Justify(ui.Center).Padding(0, right, 0, 48).Transition(m.crossFade())
			if expanded {
				area.MinHeight(0).Justify(ui.Start).Padding(4, 8, 54, 4)
			}
			var editor ui.Element
			area.Children(func() {
				placeholder := textutil.FirstNonEmpty(mobileModelLabel(selected), appmodel.AgentName(agent))
				if asking {
					placeholder = tr("Or tell it what to do instead…")
				}
				inputWidth := width
				if expanded {
					inputWidth = c.Root().Bounds().W - safe.Left - safe.Right - 24 - 28
				}
				// Clip in a parent: EditorBase's custom drawing can extend beyond
				// its own bounds when it scrolls a long paragraph to the caret.
				ui.Column(c.Key("editor-clip")).FillWidth().Clip().Children(func() {
					m.InlineInput.InputHook = m.voiceInput
					input := m.View.ThreadInput(c.Key("composer"), &m.InlineInput, m.Draft, owner, tr("Message"), placeholder, m.Font(16), inputWidth, 1, 6, func(text string) { m.Draft = text })
					editor = input
					// EditorBase padding does not inset its text. Center it
					// using the enclosing column instead.
					input.MinHeight(0).Padding(0)
				})
			})
			// When expanded (e.g. with attached images), the single-line text
			// editor leaves empty padding below it and beside the attachment
			// stack. Accept long-press voice input across those non-button
			// composer areas while the editor is unfocused.
			if !editor.Focused() {
				area.HandleInput(m.voiceInput).TouchSelection()
				if len(m.Images) > 0 {
					voiceSpacer.HandleInput(m.voiceInput).TouchSelection()
				}
			}
			ui.Row(c.Key("left-tools")).Absolute().Left(4).Bottom(6).Width(44).MinHeight(44).AlignItems(ui.Center).Children(func() {
				// The agent opens the panel in place, where it stays as the
				// rest changes; adding images is there too.
				agentButton := m.phoneButton(c.Key("agent")).Size(44, 44).Padding(0).Radius(22).Justify(ui.Center).Label(tr("Model settings"))
				agentButton.Children(func() { widgets.AgentIcon(c, agent, 24) })
				if agentButton.Clicked() {
					m.compose, m.wheel.kind = composeModels, ""
				}
			})
			ui.Row(c.Key("right-tools")).Absolute().Right(6).Bottom(6).Width(right - 8).MinHeight(44).Gap(8).AlignItems(ui.Center).Transition(m.crossFade()).Children(func() {
				if steerAvailable {
					b := m.phoneButton(c.Key("steer")).KeepFocus().Size(64, 44).Padding(0).Justify(ui.Center).Label(tr("Steer now")).Disabled(m.Sending || m.voice != nil)
					b.Children(func() { ui.Text(c, tr("Steer")).FontSize(m.Font(12)).TextColor(p.ink) })
					if b.Clicked() {
						m.sendFromComposer(c, true)
					}
				}
				if showEffort {
					b := m.phoneButton(c.Key("effort")).MinHeight(44).Shrink(0).Padding(0).Label(tr("Reasoning effort"))
					b.Children(func() { dotLabel(c, effort, m.Font(1.9), p.ink.Alpha(0.72)).Label(effortName) })
					if b.Clicked() {
						m.compose, m.effort = composeEffort, effortState{}
					}
				}
				canSend := (m.Connected || m.Cancel != nil) && !m.Sending && m.voice == nil && hasDraft
				// Crisp contrast when ready to send, quiet surface when empty.
				on := p.ink
				bg, fg, name, label := m.raised(), p.ink.Alpha(0.35), "arrow-up", tr("Send")
				if busy && !hasDraft {
					bg, fg, name, label = on, p.Bg, "x", tr("Stop")
				} else if asking {
					bg, fg, label = p.link, ui.RGB(255, 255, 255), tr("Deny and reply")
				} else if busy {
					bg, fg, label = on, p.Bg, tr("Add to queue")
				} else if canSend {
					bg, fg = on, p.Bg
				}
				// KeepFocus: a tap must not take the focus from the editor, which
				// would close the keyboard and move the button from under the
				// finger before it lifts, and the tap would send nothing.
				b := m.phoneButton(c.Key("send")).KeepFocus().Size(44, 44).Shrink(0).Padding(0).Radius(22).Background(bg).Justify(ui.Center).Label(label).Disabled(m.voice != nil || m.Sending)
				b.Children(func() {
					if m.Sending {
						ui.Spinner(c).FontSize(m.Font(12)).TextColor(fg)
					} else {
						widgets.Icon(c, name, 20, fg)
					}
				})
				if b.Clicked() {
					if busy && !hasDraft {
						m.stop()
					} else if asking && canSend {
						m.denyAndReply(c, request)
					} else if canSend {
						m.sendFromComposer(c, false)
					}
				}
			})
		})
	})
}

// sendFromComposer sends the draft from the composer's button, and puts the
// keyboard away once it went, as chat apps do; a send that fails keeps it, to
// try again. The button keeps the editor's focus as it is pressed, for the
// keyboard not to move it from under the finger before it lifts.
func (m *App) sendFromComposer(c *ui.Context, steer bool) {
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
		return
	}
	go func() {
		paths, err := imagepicker.Pick(context.Background(), imagepicker.Options{Kind: imagepicker.Any, Limit: -1})
		uiruntime.RunOnMain(func() {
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
func (m *App) commandMenu(c *ui.Context, agent, project string) {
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
	ui.Column(c.Key("commands")).FillWidth().Background(p.surface).Radius(18).Padding(6).Transition(widgets.Reveal).Children(func() {
		switch {
		case !known:
			ui.Row(c).Gap(8).Padding(10).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).FontSize(m.Font(12))
				ui.Text(c, tr("Loading commands…")).FontSize(m.Font(13)).TextColor(p.muted)
			})
		case len(shown) == 0:
			ui.Text(c, tr("No matching commands")).FontSize(m.Font(13)).TextColor(p.muted).Padding(10)
		default:
			ui.Scroll(c.Key("command-list")).FillWidth().MaxHeight(260).Children(func() {
				ui.Column(c).FillWidth().Children(func() {
					for _, cmd := range shown {
						item := m.phoneButton(c.Key("cmd:"+cmd.Name)).FillWidth().MinHeight(52).Padding(0, 10).Radius(12).Label("/" + cmd.Name)
						item.Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, "/"+cmd.Name).FontSize(m.Font(15)).FontWeight(500).SingleLine().Ellipsis("…")
								if cmd.Detail != "" {
									ui.Text(c, cmd.Detail).FontSize(m.Font(12)).TextColor(p.muted).SingleLine().Ellipsis("…")
								}
							})
						})
						if item.Clicked() {
							m.Draft = "/" + cmd.Name + " "
						}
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
