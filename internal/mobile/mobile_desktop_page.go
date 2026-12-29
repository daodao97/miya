package mobile

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/keyboardbar"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

type DesktopPoint struct{ X, Y float64 }

const (
	TouchModeMove   = 0 // single-finger tap clicks, swipe moves screen, long-press right-clicks/drags, two-finger swipe scrolls Mac
	TouchModeScroll = 1 // single-finger tap clicks, swipe scrolls Mac, long-press right-clicks/drags, two-finger pinch/pan controls viewport
	TouchModeDrag   = 2 // single-finger tap clicks, swipe live-drags on Mac, two-finger swipe scrolls Mac
)

func touchModeFromPref(mode string) int {
	switch mode {
	case "scroll":
		return TouchModeScroll
	case "drag":
		return TouchModeDrag
	default:
		return TouchModeMove
	}
}

func touchModePref(mode int) string {
	switch mode {
	case TouchModeScroll:
		return "scroll"
	case TouchModeDrag:
		return "drag"
	default:
		return "move"
	}
}

type desktopPointer struct {
	active                       bool
	startX, startY, lastX, lastY float32
	at                           time.Time
	moved, drag                  bool
	longPress                    bool
	liveDragging                 bool
	fromOK                       bool
	from, dragAt                 DesktopPoint
	seq                          int
}

type desktopGesture struct {
	active           bool
	mode             int // 0 undecided, 1 viewport pinch/pan, 2 two-finger remote scroll
	startX, startY   float32
	hasStart         bool
	curScale         float32 // latest cumulative Scale reported by backend
	lastScale        float32 // last cumulative Scale applied to Zoom
	lastDX, lastDY   float32 // last cumulative DX/DY applied
	anchorX, anchorY float32
	hasAnchor        bool
	scrollAt         DesktopPoint
	hasScrollAt      bool
	cooldownUntil    time.Time
}

type MobileDesktopPage struct {
	Client   *control.Client
	Conn     *remote.Conn
	released bool
	Ctx      context.Context
	Cancel   context.CancelFunc
	gen      int

	Phase                          string // connecting, picker, live, error, paused, ended
	suspended, resuming, restoring bool
	resumeBlocked                  bool
	resumePicker                   bool
	owner                          remote.Request
	desktopLink                    string
	Title, Detail                  string
	Busy                           bool

	WindowOnly bool
	Window     desktop.Window
	Windows    []desktop.Window

	Active, Polling   bool
	Image             ui.ImageSource
	ImageHash         [32]byte
	Status            string
	frameQuality      desktopFrameQuality
	frameScale        float32
	frameStream       bool
	streamOptions     bool
	lastStreamOpts    desktop.FrameOptions
	lastStreamOptsAt  time.Time
	streamRetryAt     time.Time
	streamState       desktopStreamState
	pollRecoverStreak int
	streamCtx         context.Context
	streamCancel      context.CancelFunc
	stream            *control.FrameStream
	streamOptsCh      chan desktop.FrameOptions
	nextPoll          uint64

	Zoom, PanX, panY   float32
	View               ui.Rect
	Trackpad           bool
	DataSaver          bool
	PreferPhoneDisplay bool
	cursorShape        string
	TouchMode          int
	Cursor             DesktopPoint
	pointer            desktopPointer
	lastTap            time.Time
	lastTapX, lastTapY float32
	scrollX, scrollY   float32
	gesture            desktopGesture

	text     string
	modifier string
	moreKeys bool
	// keyboard shows the text field and keys; otherwise the screen gets the room.
	keyboard bool
	// textFocused records last frame's text field focus: while the system
	// keyboard is up the floating controls hide so the smaller screen stays clear.
	textFocused bool
	// focusText raises the system keyboard once; more opens the options panel.
	focusText, More   bool
	controlsCollapsed bool
	// appSwitcher shows an in-place app/window switcher over the live full desktop.
	appSwitcher        bool
	appSwitcherLoading bool
	runningWindows     []desktop.Window
	runningErr         string
	// overlays are the floating controls over the screen, in viewport DIPs;
	// touches there never reach the Mac.
	overlays []ui.Rect
	// secret hides typed text; authorization windows start with it on.
	Secret bool
	// pickable leases came from the menu and may choose any window.
	Pickable                bool
	AppsAvailable           bool
	PickerTab               int // 0 windows, 1 applications
	Apps                    []desktop.Application
	appIcons                map[string]ui.ImageSource
	AppSearch, appStatus    string
	pendingLaunchApp        *desktop.Application
	DisplaysAvailable       bool
	VirtualDisplayAvailable bool
	virtualResizeBusy       bool
	wantVirtualW            int
	wantVirtualH            int
	Displays                []desktop.Display
	Display                 desktop.Display
	targetRevision          int
	// thumbs holds picker previews by window; nil marks one that failed.
	Thumbs    map[string]ui.ImageSource
	ThumbBusy bool

	// taps are recent clicks shown as a fading ripple where they landed.
	Taps    []desktopTap
	Queue   []desktop.Input
	Sending bool

	actions                                  control.Actions
	actionsFresh, actionsBusy, actionPending bool
	actionsUnsupported                       bool
	actionStatus                             string

	Unlock  DesktopUnlockState
	Privacy mobileDesktopPrivacy
	Voice   desktopVoiceUI

	// Floating keeps the session in an in-app floating window while other
	// pages show; leaving the page then does not end control.
	Floating bool
	float    desktopFloat
}

func (m *App) desktopPrefsFile() string {
	if m.DataDir == "" {
		return ""
	}
	return filepath.Join(m.DataDir, "desktop-control.json")
}

func (m *App) desktopUIOpen() bool { return m.FilesCancel != nil || m.DesktopPage != nil }

func (m *App) newDesktopPage(conn *remote.Conn, token string) *MobileDesktopPage {
	ctx, cancel := context.WithCancel(context.Background())
	client := control.NewClient(conn.DialFiles, token)
	if m.desktopClient != nil {
		client = m.desktopClient(conn, token)
	}
	if conn != nil && conn.HasDesktopUDP() {
		client.SetUDPDialer(conn.DialDesktopUDP)
	}
	prefs := control.ReadPrefs(m.desktopPrefsFile())
	p := &MobileDesktopPage{Client: client, Conn: conn, Ctx: ctx, Cancel: cancel, gen: m.Generation,
		Zoom: 1, Cursor: DesktopPoint{.5, .5},
		Trackpad:           prefs.PointerMode != "touch",
		TouchMode:          touchModeFromPref(prefs.TouchMode),
		DataSaver:          prefs.DataSaver,
		PreferPhoneDisplay: prefs.PreferPhoneDisplay,
	}
	p.Unlock.Key = DesktopUnlockKey(m.CurrentDesktopID())
	p.owner, p.desktopLink = m.desktopOpening, m.Link
	return p
}

func (m *App) openDesktopPage(conn *remote.Conn, token string) {
	p := m.newDesktopPage(conn, token)
	m.DesktopPage = p
	m.Router().Push("/desktop")
	m.DesktopInitialize(p)
}

// closeDesktopPage revokes the lease and forgets the page. back also leaves
// the page, as when the approval it served has been resolved.
func (m *App) CloseDesktopPage(back bool) {
	p := m.DesktopPage
	if p == nil {
		return
	}
	m.DesktopPage = nil
	if p.resuming {
		m.stopDesktopOpen()
	}
	m.DesktopApproval = MobileDesktopApproval{}
	m.desktopRelease(p)
	if p.Phase != "ended" {
		go p.Client.Stop()
	}
	p.Cancel()
	p.Image, p.Queue, p.text, p.Unlock.Text = nil, nil, "", ""
	p.Voice = desktopVoiceUI{}
	if m.voice != nil && m.voice.desktopToken != "" {
		m.cancelVoice()
	}
	if back && m.Router().Path() == "/desktop" {
		m.Router().Back()
	}
}

// desktopDo runs work off the main thread and applies its result only while
// the same page is still open and has not ended.
func (m *App) desktopDo(p *MobileDesktopPage, work func(ctx context.Context) func()) {
	ctx := p.Ctx
	go func() {
		apply := work(ctx)
		// A closed page queues nothing more on the main thread.
		if ctx.Err() != nil {
			return
		}
		m.onMain(p.gen, func() {
			if ctx.Err() != nil || m.DesktopPage != p || p.Phase == "ended" {
				return
			}
			apply()
			uiruntime.Invalidate()
		})
	}()
}

func (m *App) desktopAfter(p *MobileDesktopPage, d time.Duration, f func()) {
	ctx := p.Ctx
	time.AfterFunc(d, func() {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		m.onMain(p.gen, func() {
			if m.DesktopPage == p && p.Phase != "ended" {
				f()
				uiruntime.Invalidate()
			}
		})
	})
}

func (m *App) DesktopStage(p *MobileDesktopPage, phase, title, detail string, busy bool) {
	p.Phase, p.Title, p.Detail, p.Busy = phase, title, detail, busy
	m.Refresh()
}

func (m *App) desktopFail(p *MobileDesktopPage, title string, err error) {
	if control.Status(err) == 410 {
		m.DesktopFinish(p, err.Error())
		return
	}
	p.stopStreaming()
	p.Active = false
	m.DesktopStage(p, "error", title, err.Error(), false)
}

// desktopFinish keeps the page with its reason; the lease is already gone
// or is revoked here, and the last frame and any typed text are dropped.
func (m *App) DesktopFinish(p *MobileDesktopPage, message string) {
	if p.Phase == "ended" {
		return
	}
	p.suspended, p.resuming, p.restoring = false, false, false
	p.Active, p.Image, p.Queue, p.text, p.Unlock.Text = false, nil, nil, "", ""
	p.Voice = desktopVoiceUI{}
	if m.voice != nil && m.voice.desktopToken != "" {
		m.cancelVoice()
	}
	m.DesktopStage(p, "ended", tr("Control session ended"), message, false)
	p.Cancel()
	go p.Client.Stop()
	m.desktopRelease(p)
	uiruntime.Invalidate()
}

func (m *App) applyDesktopSession(p *MobileDesktopPage, s control.Session, displays []desktop.Display) {
	p.frameStream, p.streamOptions = s.FrameStream, s.StreamOptions
	p.Pickable, p.AppsAvailable = s.Pick, s.Apps
	p.DisplaysAvailable, p.Displays = s.Pick && s.Displays, displays
	p.VirtualDisplayAvailable = p.DisplaysAvailable && s.VirtualDisplay
	m.DesktopInitPrivacy(p, s)
}

func (m *App) DesktopInitialize(p *MobileDesktopPage) {
	m.DesktopStage(p, "connecting", tr("Connecting to Mac"), tr("If your Mac is asleep, its screen will wake first."), true)
	m.desktopDo(p, func(ctx context.Context) func() {
		s, err := p.Client.Session(ctx)
		if err != nil {
			return func() { m.desktopFail(p, tr("Connection incomplete"), err) }
		}
		var displays []desktop.Display
		if s.Pick && s.Displays {
			displays, err = p.Client.Displays(ctx)
			if err != nil {
				return func() { m.desktopFail(p, tr("Unable to load desktops"), err) }
			}
		}
		if p.restoring {
			var windows []desktop.Window
			if p.WindowOnly && p.Window.ID != 0 {
				windows, err = p.Client.Windows(ctx)
			}
			return func() { m.initializeResumedDesktop(p, s, displays, windows, err) }
		}
		if s.Pick && s.WindowOnly && s.Window != nil && s.Window.ID == 0 {
			return func() {
				p.WindowOnly = true
				m.applyDesktopSession(p, s, displays)
				m.desktopChoose(p)
			}
		}
		if !s.WindowOnly || s.Window == nil {
			return func() {
				p.WindowOnly = false
				m.applyDesktopSession(p, s, displays)
				if p.DisplaysAvailable {
					if s.Display != nil {
						for _, display := range displays {
							if display.ID == s.Display.ID && display.UUID == s.Display.UUID {
								m.DesktopSelectDisplay(p, display)
								return
							}
						}
					} else if p.VirtualDisplayAvailable && p.PreferPhoneDisplay {
						m.desktopAutoOpenPhoneDisplay(p, displays)
						return
					} else if len(displays) == 1 {
						m.DesktopSelectDisplay(p, displays[0])
						return
					}
					m.DesktopPresentDisplays(p, displays)
					return
				}
				m.desktopStart(p)
			}
		}
		want := *s.Window
		windows, err := p.Client.Windows(ctx)
		return func() {
			p.WindowOnly, p.Secret = true, true
			m.applyDesktopSession(p, s, displays)
			p.keyboard = true // authorization windows usually need a password
			if err != nil {
				m.desktopFail(p, tr("Connection incomplete"), err)
				return
			}
			p.Windows = windows
			for _, w := range windows {
				if w.ID == want.ID && w.PID == want.PID {
					m.desktopSelect(p, w)
					return
				}
			}
			m.DesktopFinish(p, tr("The permission window closed. Return to the conversation to view the result."))
		}
	})
}

func (m *App) desktopChoose(p *MobileDesktopPage) {
	// Switching revokes input: the next window needs its own frame first.
	p.InvalidateTarget()
	p.PickerTab, p.appStatus = 0, ""
	m.DesktopStage(p, "picker", tr("Select a window to control"), "", true)
	m.desktopDo(p, func(ctx context.Context) func() {
		windows, err := p.Client.Windows(ctx)
		return func() {
			if err != nil {
				m.desktopFail(p, tr("Unable to load windows"), err)
				return
			}
			p.Windows, p.Busy, p.Thumbs = windows, false, nil
			m.desktopLoadThumbs(p)
		}
	})
}

func (m *App) desktopSelect(p *MobileDesktopPage, w desktop.Window) {
	p.InvalidateTarget()
	m.DesktopStage(p, "connecting", tr("Opening window"), tr("Checking the connection and system permissions."), true)
	m.desktopDo(p, func(ctx context.Context) func() {
		err := p.Client.SelectWindow(ctx, w)
		return func() {
			if err != nil {
				m.desktopFail(p, tr("Unable to open window"), err)
				return
			}
			p.Window, p.WindowOnly, p.Zoom, p.PanX, p.panY = w, true, 1, 0, 0
			p.Display = desktop.Display{}
			m.desktopStart(p)
		}
	})
}

func (m *App) desktopStart(p *MobileDesktopPage) {
	if p.Active {
		return
	}
	title := tr("Connecting to Mac")
	if p.WindowOnly {
		title = tr("Opening window")
	}
	m.DesktopStage(p, "connecting", title, tr("If your Mac is asleep, its screen will wake first."), true)
	m.desktopDo(p, func(ctx context.Context) func() {
		err := p.Client.Start(ctx)
		return func() {
			if err != nil {
				m.desktopFail(p, tr("Controls unavailable"), err)
				return
			}
			p.Active, p.Status = true, tr("Loading screen…")
			m.DesktopCheckSavedUnlock(p)
			m.DesktopStage(p, "live", "", "", false)
			m.DesktopPoll(p)
			m.desktopRefreshActions(p)
		}
	})
}

func (m *App) desktopRetry(p *MobileDesktopPage) {
	if p.suspended {
		p.resumeBlocked = false
		m.resumeDesktopPage()
		return
	}
	switch {
	case p.Active:
		m.DesktopPoll(p)
	case p.WindowOnly && p.Window.ID != 0:
		m.desktopStart(p)
	default:
		m.DesktopInitialize(p)
	}
}

func (p *MobileDesktopPage) ConnectedStatus() string {
	if p.WindowOnly {
		return tr("Connected · ") + textutil.FirstNonEmpty(p.Window.Title, p.Window.App, tr("Permission window"))
	}
	if p.Display.ID != 0 {
		return tr("Connected · ") + p.displayTitle()
	}
	return tr("Connected · Full desktop")
}

// desktopPoll fetches frames one at a time; a slow frame never blocks input.
func (m *App) DesktopPoll(p *MobileDesktopPage) {
	if !p.Active || p.Polling {
		return
	}
	p.nextPoll++
	if p.frameStream && (!p.Floating || p.streamOptions) && p.canStartDesktopStream() && (p.streamRetryAt.IsZero() || !time.Now().Before(p.streamRetryAt)) {
		if p.streamCtx == nil {
			p.streamRetryAt = time.Time{}
			m.startDesktopStream(p)
		}
		return
	}
	p.Polling = true
	revision := p.targetRevision
	options := p.frameOptions()
	previousImage, previousHash := p.Image, p.ImageHash
	m.desktopDo(p, func(ctx context.Context) func() {
		started := time.Now()
		var data []byte
		var locked bool
		var err error
		if options.MaxEdge == 0 {
			data, locked, err = p.Client.Frame(ctx)
		} else {
			frameCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			data, locked, err = p.Client.FrameWithOptions(frameCtx, options)
			cancel()
		}
		var image ui.ImageSource
		var hash [32]byte
		if err == nil {
			hash = sha256.Sum256(data)
			image = previousImage
			if image == nil || hash != previousHash {
				image, _ = ui.DecodeImage(data)
			}
			if image == nil {
				err = fmt.Errorf("%s", tr("Unable to decode the screen. Retrying."))
			}
		}
		elapsed := time.Since(started)
		return func() {
			if revision == p.targetRevision {
				if p.Active && options.MaxEdge != 0 {
					p.frameQuality.observe(elapsed, err)
				}
				m.finishDesktopPoll(p, hash, image, locked, err, elapsed)
			}
		}
	})
}

func (m *App) ReceiveDesktopFrame(p *MobileDesktopPage, data []byte, image ui.ImageSource, locked bool, err error) {
	defer m.Refresh()
	m.finishDesktopPoll(p, sha256.Sum256(data), image, locked, err, 0)
}

func (m *App) finishDesktopPoll(p *MobileDesktopPage, hash [32]byte, image ui.ImageSource, locked bool, err error, elapsed time.Duration) {
	p.Polling = false
	delay := m.applyDesktopFrame(p, hash, image, locked, err)
	if err == nil && !locked && p.frameStream && p.streamState.exhausted() {
		p.pollRecoverStreak++
		if p.pollRecoverStreak >= 6 {
			p.pollRecoverStreak = 0
			p.streamState.failures = desktopStreamRetries
			p.streamRetryAt = time.Now().Add(4 * time.Second)
		}
	} else if err != nil {
		p.pollRecoverStreak = 0
	}
	if !p.Active || p.streamCtx != nil {
		return
	}
	if p.Floating {
		delay = max(delay, DesktopFloatPollInterval)
	} else if err == nil {
		delay = max(0, delay-elapsed)
	}
	p.nextPoll++
	poll := p.nextPoll
	m.desktopAfter(p, delay, func() {
		if p.nextPoll == poll {
			m.DesktopPoll(p)
		}
	})
}

func (m *App) applyDesktopFrame(p *MobileDesktopPage, hash [32]byte, image ui.ImageSource, locked bool, err error) time.Duration {
	if !p.Active {
		return 0
	}
	if locked {
		m.DesktopLockChanged(p, true)
	}
	delay := 300 * time.Millisecond
	switch status := control.Status(err); {
	case err == nil:
		if p.Image == nil || hash != p.ImageHash {
			p.Image, p.ImageHash = image, hash
		}
		p.Status = p.ConnectedStatus()
		m.DesktopLockChanged(p, locked)
	case status == 410:
		m.DesktopFinish(p, err.Error())
		return 0
	case status == 409 && !p.WindowOnly && p.DisplaysAvailable:
		m.desktopChooseDisplays(p)
		p.appStatus = tr("The display changed or disconnected. Select a desktop.")
		return 0
	case status == 403:
		m.desktopFail(p, tr("Permission required on Mac"), err)
		return 0
	case status == 423:
		delay = 750 * time.Millisecond
		p.Status = tr("Mac is locked")
	case status == 429:
		delay = 350 * time.Millisecond
		p.Status = tr("Waiting for Mac…")
	default:
		delay = 1500 * time.Millisecond
		p.Status = err.Error()
	}
	return delay
}

func (m *App) desktopRefreshActions(p *MobileDesktopPage) {
	if !p.WindowOnly || !p.Active || p.actionsBusy || p.actionsUnsupported {
		return
	}
	p.actionsBusy = true
	revision := p.targetRevision
	m.desktopDo(p, func(ctx context.Context) func() {
		a, err := p.Client.Actions(ctx)
		return func() {
			if revision != p.targetRevision {
				return
			}
			p.actionsBusy = false
			switch status := control.Status(err); {
			case err == nil:
				p.actions, p.actionsFresh = a, true
			case status == 410:
				m.DesktopFinish(p, err.Error())
				return
			case status == 404 || status == 403:
				p.actionsUnsupported, p.actionsFresh = true, false
				return
			default:
				p.actionsFresh = false
				p.actionStatus = err.Error()
			}
			m.desktopAfter(p, 2*time.Second, func() { m.desktopRefreshActions(p) })
		}
	})
}

func (m *App) desktopPressAction(p *MobileDesktopPage, a desktop.Action) {
	if p.actionPending || !p.actionsFresh || !a.Enabled || !p.Active {
		return
	}
	p.actionPending, p.actionStatus = true, tr("Checking permission result…")
	w := p.actions.Window
	m.desktopDo(p, func(ctx context.Context) func() {
		err := p.Client.PressAction(ctx, a.ID, w)
		return func() {
			p.actionPending, p.actionsFresh = false, false
			if control.Status(err) == 410 {
				m.DesktopFinish(p, err.Error())
				return
			}
			if err != nil {
				p.actionStatus = tr("Permission result unconfirmed. Check the window state and retry.") + err.Error()
			} else {
				p.actionStatus = tr("Check the window instructions. If permission is still pending, retry here.")
			}
			m.desktopRefreshActions(p)
		}
	})
}

// desktopSend keeps input in order. Consecutive moves keep the latest;
// consecutive scrolls add up, so a fast swipe cannot flood the Mac.
func (m *App) DesktopSend(p *MobileDesktopPage, in desktop.Input) {
	if !p.Active || p.Floating || p.Image == nil || p.Unlock.Locked || p.Unlock.Busy || p.streamCtx != nil && p.stream == nil {
		return
	}
	// Manual desktop interaction immediately preempts an automated voice turn
	// so the user and agent never fight over the Mac cursor.
	if in.Kind != "move" && (p.Voice.Sending || (p.Voice.State.Running && !p.Voice.State.Stopping)) {
		m.StopDesktopVoice(p)
	}
	if n := len(p.Queue); n > 0 {
		last := &p.Queue[n-1]
		if (in.Kind == "move" || in.Kind == "dragMove") && last.Kind == in.Kind {
			*last = in
			return
		}
		if in.Kind == "scroll" && last.Kind == "scroll" {
			last.DeltaX = desktopClampInt(last.DeltaX + in.DeltaX)
			last.DeltaY = desktopClampInt(last.DeltaY + in.DeltaY)
			last.X, last.Y = in.X, in.Y
			return
		}
		if n >= 64 {
			if in.Kind != "dragEnd" {
				p.Status = tr("Too many actions. Please wait.")
				return
			}
			// Never drop dragEnd, or the Mac's mouse button could remain held.
			p.Queue[n-1] = in
			m.desktopPump(p)
			return
		}
	}
	p.Queue = append(p.Queue, in)
	p.markTap(in, time.Now())
	m.desktopPump(p)
}

func (m *App) desktopPump(p *MobileDesktopPage) {
	if p.Sending || len(p.Queue) == 0 || !p.Active || p.Floating || p.Unlock.Locked || p.Unlock.Busy {
		return
	}
	revision, display := p.targetRevision, p.Display
	stream, streamCtx := p.stream, p.streamCtx
	if p.WindowOnly {
		display = desktop.Display{}
	}
	if stream != nil && stream.HasFastUDPInput() {
		batch := append([]desktop.Input(nil), p.Queue...)
		p.Queue = p.Queue[:0]
		p.Sending = true
		m.desktopDo(p, func(_ context.Context) func() {
			inputCtx, cancel := context.WithTimeout(streamCtx, 5*time.Second)
			defer cancel()
			var lastErr error
			var lastReliable desktop.Input
			var hadReliable bool
			for _, item := range batch {
				err := stream.SendInput(inputCtx, item, display)
				if item.Kind != "move" && item.Kind != "dragMove" && item.Kind != "scroll" {
					hadReliable = true
					lastReliable = item
					if err != nil {
						lastErr = err
					}
				} else if control.Status(err) == 410 {
					lastErr = err
				}
			}
			return func() {
				if revision != p.targetRevision {
					return
				}
				p.Sending = false
				if stream != p.stream {
					m.desktopPump(p)
					return
				}
				if control.Status(lastErr) == 410 {
					m.DesktopFinish(p, lastErr.Error())
					return
				}
				if lastErr != nil && hadReliable {
					p.Status = tr("Delivery unconfirmed. Check the screen before retrying.") + lastErr.Error()
				}
				if hadReliable {
					_ = lastReliable
					p.actionsFresh = false
					m.desktopRefreshActions(p)
				}
				m.desktopPump(p)
			}
		})
		return
	}
	in := p.Queue[0]
	p.Queue = p.Queue[1:]
	p.Sending = true
	m.desktopDo(p, func(ctx context.Context) func() {
		send := p.Client.InputForDisplay
		if stream != nil {
			ctx, send = streamCtx, stream.SendInput
		}
		inputCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		err := send(inputCtx, in, display)
		if control.Status(err) == 429 && in.Kind != "move" && in.Kind != "dragMove" && in.Kind != "scroll" && control.Wait(inputCtx, 15*time.Millisecond) {
			err = send(inputCtx, in, display)
		}
		return func() {
			if revision != p.targetRevision {
				return
			}
			p.Sending = false
			if stream != p.stream {
				m.desktopPump(p)
				return
			}
			switch {
			case control.Status(err) == 410:
				m.DesktopFinish(p, err.Error())
				return
			case err != nil && in.Kind != "move" && in.Kind != "dragMove" && in.Kind != "scroll":
				p.Status = tr("Delivery unconfirmed. Check the screen before retrying.") + err.Error()
			case err == nil && in.Kind == "text" && stream == nil:
				p.Status = tr("Sent to the window. Check the screen to confirm.")
			}
			if in.Kind != "move" && in.Kind != "dragMove" && in.Kind != "scroll" {
				p.actionsFresh = false
				m.desktopRefreshActions(p)
			}
			m.desktopPump(p)
		}
	})
}

func desktopClampInt(v int) int { return max(-1000, min(1000, v)) }

func desktopClamp(v, lo, hi float32) float32 { return max(lo, min(hi, v)) }

func desktopDist(dx, dy float32) float32 {
	return float32(math.Hypot(float64(dx), float64(dy)))
}

func desktopFitSize(image ui.ImageSource, view ui.Rect) (float32, float32) {
	if image == nil {
		return 0, 0
	}
	iw, ih := ui.ImageSize(image)
	if iw <= 0 || ih <= 0 || view.W <= 0 || view.H <= 0 {
		return 0, 0
	}
	scale := min(view.W/iw, view.H/ih)
	return iw * scale, ih * scale
}

// ImageRect is where the frame shows inside the viewport, in local DIPs.
func (p *MobileDesktopPage) ImageRect() (ui.Rect, bool) {
	w, h := desktopFitSize(p.Image, p.View)
	if w == 0 || h == 0 {
		return ui.Rect{}, false
	}
	w, h = w*p.Zoom, h*p.Zoom
	maxX, maxY := max(0, (w-p.View.W)/2), max(0, (h-p.View.H)/2)
	p.PanX, p.panY = desktopClamp(p.PanX, -maxX, maxX), desktopClamp(p.panY, -maxY, maxY)
	return ui.Rect{X: (p.View.W-w)/2 + p.PanX, Y: (p.View.H-h)/2 + p.panY, W: w, H: h}, true
}

func (p *MobileDesktopPage) point(x, y float32) (DesktopPoint, bool) {
	r, ok := p.ImageRect()
	if !ok || !r.Contains(ui.Point{X: x, Y: y}) {
		return DesktopPoint{}, false
	}
	return DesktopPoint{X: float64(desktopClamp((x-r.X)/r.W, 0, 1)), Y: float64(desktopClamp((y-r.Y)/r.H, 0, 1))}, true
}

func (p *MobileDesktopPage) SetZoom(z float32) {
	p.Zoom = desktopClamp(z, 1, 4)
	if p.Zoom <= 1.001 {
		p.Zoom, p.PanX, p.panY = 1, 0, 0
	}
}

// ZoomAt scales around (anchorX, anchorY) in viewport DIPs so the point under
// the fingers stays anchored while zooming into corners or small controls.
func (p *MobileDesktopPage) ZoomAt(z, anchorX, anchorY float32) {
	oldZoom := max(float32(1), p.Zoom)
	newZoom := desktopClamp(z, 1, 4)
	if r, ok := p.ImageRect(); ok && p.View.W > 0 && p.View.H > 0 && r.W > 0 && r.H > 0 {
		nx := (anchorX - r.X) / r.W
		ny := (anchorY - r.Y) / r.H
		ratio := newZoom / oldZoom
		p.PanX = anchorX - p.View.W/2 - (nx-0.5)*r.W*ratio
		p.panY = anchorY - p.View.H/2 - (ny-0.5)*r.H*ratio
	}
	p.SetZoom(newZoom)
}

// moveCursor accelerates faster swipes, as the previous page did.
func (p *MobileDesktopPage) moveCursor(dx, dy float32) {
	r, ok := p.ImageRect()
	if !ok {
		return
	}
	gain := 1.1 + min(1.4, desktopDist(dx, dy)/24)
	p.Cursor.X = float64(desktopClamp(float32(p.Cursor.X)+dx*gain/r.W, 0, 1))
	p.Cursor.Y = float64(desktopClamp(float32(p.Cursor.Y)+dy*gain/r.H, 0, 1))
	// Keep the cursor comfortably inside the viewport when zoomed in.
	cx, cy := r.X+float32(p.Cursor.X)*r.W, r.Y+float32(p.Cursor.Y)*r.H
	const margin = 44
	if cx < margin {
		p.PanX += margin - cx
	} else if cx > p.View.W-margin {
		p.PanX -= cx - (p.View.W - margin)
	}
	if cy < margin {
		p.panY += margin - cy
	} else if cy > p.View.H-margin {
		p.panY -= cy - (p.View.H - margin)
	}
}

func (m *App) DesktopAtCursor(p *MobileDesktopPage, kind string) {
	m.DesktopSend(p, desktop.Input{Kind: kind, X: p.Cursor.X, Y: p.Cursor.Y})
}

func (m *App) desktopEndLiveDrag(p *MobileDesktopPage, at DesktopPoint) {
	if !p.pointer.liveDragging {
		return
	}
	p.pointer.liveDragging = false
	m.DesktopSend(p, desktop.Input{Kind: "dragEnd", X: at.X, Y: at.Y})
}

func (m *App) DesktopPointerInput(p *MobileDesktopPage, ev widgets.ViewportInput) bool {
	if !p.Active || p.Image == nil || p.Unlock.Locked || p.Unlock.Busy || p.More || p.appSwitcher {
		return false
	}
	g := &p.pointer
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		now := time.Now()
		if p.gesture.active || now.Before(p.gesture.cooldownUntil) {
			return true
		}
		for _, o := range p.overlays {
			if o.Contains(ui.Point{X: ev.X, Y: ev.Y}) {
				return false
			}
		}
		if p.Voice.overlay.W > 0 && p.Voice.overlay.Contains(ui.Point{X: ev.X, Y: ev.Y}) {
			return false
		}
		from, fromOK := p.Cursor, true
		if !p.Trackpad {
			from, fromOK = p.point(ev.X, ev.Y)
		}
		*g = desktopPointer{
			active: true, startX: ev.X, startY: ev.Y, lastX: ev.X, lastY: ev.Y,
			at: now, fromOK: fromOK, from: from, dragAt: from, seq: g.seq + 1,
		}
		seq := g.seq
		if p.Trackpad {
			m.desktopAfter(p, 450*time.Millisecond, func() {
				if p.pointer.active && p.pointer.seq == seq && !p.pointer.moved && !p.gesture.active {
					p.pointer.drag = true
				}
			})
		} else if fromOK && (p.TouchMode == TouchModeMove || p.TouchMode == TouchModeScroll) {
			// Holding a finger still lets the user right-click (release in place)
			// or drag (move while held) without leaving Move-screen / Scroll mode.
			m.desktopAfter(p, 450*time.Millisecond, func() {
				if p.pointer.active && p.pointer.seq == seq && !p.pointer.moved && !p.gesture.active {
					p.pointer.longPress = true
				}
			})
		}
		return true
	case widgets.ViewportMove:
		if !g.active || p.gesture.active {
			return false
		}
		if !g.moved {
			if desktopDist(ev.X-g.startX, ev.Y-g.startY) < 8 {
				return true
			}
			g.moved = true
		}
		dx, dy := ev.X-g.lastX, ev.Y-g.lastY
		g.lastX, g.lastY = ev.X, ev.Y
		if p.Trackpad {
			p.moveCursor(dx, dy)
			g.dragAt = p.Cursor
			if g.drag {
				if !g.liveDragging {
					g.liveDragging = true
					m.DesktopSend(p, desktop.Input{Kind: "dragStart", X: g.from.X, Y: g.from.Y})
				}
				m.DesktopSend(p, desktop.Input{Kind: "dragMove", X: p.Cursor.X, Y: p.Cursor.Y})
			} else {
				m.DesktopAtCursor(p, "move")
			}
			return true
		}
		// Touch mode:
		// 1) Long-press then move, or explicit Drag mode -> real-time remote drag.
		// 2) Default Move-screen mode -> single-finger pans the zoomed viewport;
		//    when unzoomed (1x fit-to-screen, nothing to pan), single-finger
		//    swipe directly scrolls scrollable areas inside the remote window.
		//    Two-finger parallel swipe scrolls at any zoom level.
		// 3) Explicit Click / Scroll mode -> continuous Mac scroll at any zoom.
		switch {
		case g.longPress || p.TouchMode == TouchModeDrag:
			if g.fromOK {
				if at, ok := p.point(ev.X, ev.Y); ok {
					g.dragAt = at
					if !g.liveDragging {
						g.liveDragging = true
						m.DesktopSend(p, desktop.Input{Kind: "dragStart", X: g.from.X, Y: g.from.Y})
					}
					m.DesktopSend(p, desktop.Input{Kind: "dragMove", X: at.X, Y: at.Y})
				}
			}
		case p.TouchMode == TouchModeMove:
			if p.Zoom > 1.001 {
				p.PanX, p.panY = p.PanX+dx, p.panY+dy
			} else if g.fromOK {
				m.desktopScroll(p, g.from, dx*2, dy*2)
			}
		case p.TouchMode == TouchModeScroll:
			if g.fromOK {
				m.desktopScroll(p, g.from, dx*2, dy*2)
			}
		}
		return true
	case ui.InputPointerUp:
		if !g.active {
			return false
		}
		down := *g
		g.active = false
		if ev.Canceled || p.gesture.active {
			if down.liveDragging {
				p.pointer.liveDragging = true
				m.desktopEndLiveDrag(p, down.dragAt)
			}
			// The system or a touch gesture took the press: nothing it did
			// is sent to the desktop.
			return true
		}
		if p.Trackpad {
			if down.liveDragging {
				p.pointer.liveDragging = true
				m.desktopEndLiveDrag(p, p.Cursor)
				p.lastTap = time.Time{}
				return true
			}
			if down.drag {
				p.lastTap = time.Time{}
				return true
			}
			if !down.moved {
				kind := "click"
				if !p.lastTap.IsZero() && time.Since(p.lastTap) < 350*time.Millisecond {
					kind, p.lastTap = "doubleClick", time.Time{}
				} else {
					p.lastTap = time.Now()
				}
				m.DesktopAtCursor(p, kind)
			} else {
				p.lastTap = time.Time{}
			}
			return true
		}
		start, startOK := p.point(down.startX, down.startY)
		end, endOK := p.point(ev.X, ev.Y)
		dx, dy := ev.X-down.startX, ev.Y-down.startY
		if down.liveDragging {
			at := down.dragAt
			if endOK {
				at = end
			}
			p.pointer.liveDragging = true
			m.desktopEndLiveDrag(p, at)
			p.lastTap = time.Time{}
			return true
		}
		switch {
		case down.longPress:
			if !down.moved && startOK {
				m.DesktopSend(p, desktop.Input{Kind: "rightClick", X: start.X, Y: start.Y})
			}
			p.lastTap = time.Time{}
		case !down.moved && desktopDist(dx, dy) <= 10:
			if endOK {
				kind := "click"
				if !p.lastTap.IsZero() && time.Since(p.lastTap) < 350*time.Millisecond && desktopDist(ev.X-p.lastTapX, ev.Y-p.lastTapY) < 24 {
					kind, p.lastTap = "doubleClick", time.Time{}
				} else {
					p.lastTap, p.lastTapX, p.lastTapY = time.Now(), ev.X, ev.Y
				}
				m.DesktopSend(p, desktop.Input{Kind: kind, X: end.X, Y: end.Y})
			}
		case (p.TouchMode == TouchModeScroll || (p.TouchMode == TouchModeMove && p.Zoom <= 1.001)) && desktopDist(dx, dy) > 10:
			// Moves stream scrolls while the finger is down. Only a release
			// without move events needs the full displacement as a fallback.
			if startOK && !down.moved {
				m.desktopScroll(p, start, dx*2, dy*2)
			}
			p.lastTap = time.Time{}
		case p.TouchMode == TouchModeMove && desktopDist(dx, dy) > 10:
			if !down.moved {
				p.PanX, p.panY = p.PanX+dx, p.panY+dy
			}
			p.lastTap = time.Time{}
		default:
			if down.moved {
				p.lastTap = time.Time{}
			}
		}
		return true
	case widgets.ViewportScroll:
		if p.gesture.active || time.Now().Before(p.gesture.cooldownUntil) {
			return true
		}
		// UIKit's keyboard container and touch-scroll arbitration deliver
		// scrolls directly, without a pointer-up. Their deltas are offsets;
		// CGEvent takes the inverse, matching a finger dragging the content.
		switch {
		case p.Trackpad:
			m.desktopScroll(p, p.Cursor, -ev.DX*2, -ev.DY*2)
		case p.TouchMode == TouchModeMove:
			if p.Zoom > 1.001 {
				p.PanX, p.panY = p.PanX-ev.DX, p.panY-ev.DY
			} else if at, ok := p.point(ev.X, ev.Y); ok {
				m.desktopScroll(p, at, -ev.DX*2, -ev.DY*2)
			}
		case p.TouchMode == TouchModeScroll:
			if at, ok := p.point(ev.X, ev.Y); ok {
				m.desktopScroll(p, at, -ev.DX*2, -ev.DY*2)
			}
		}
		return true
	case widgets.ViewportZoom:
		if ev.Scale > 0 {
			if ev.X != 0 || ev.Y != 0 {
				p.ZoomAt(p.Zoom*ev.Scale, ev.X, ev.Y)
			} else {
				p.SetZoom(p.Zoom * ev.Scale)
			}
			m.syncDesktopStreamOptions(p, false)
		}
		return true
	}
	return false
}

func (m *App) desktopScroll(p *MobileDesktopPage, at DesktopPoint, dx, dy float32) {
	p.scrollX, p.scrollY = p.scrollX+dx, p.scrollY+dy
	x, y := int(p.scrollX), int(p.scrollY)
	if x == 0 && y == 0 {
		return
	}
	p.scrollX, p.scrollY = p.scrollX-float32(x), p.scrollY-float32(y)
	m.DesktopSend(p, desktop.Input{Kind: "scroll", X: at.X, Y: at.Y, DeltaX: desktopClampInt(x), DeltaY: desktopClampInt(y)})
}

func (m *App) desktopApplyPinch(p *MobileDesktopPage, scale, x, y float32) {
	if scale <= 0 {
		return
	}
	if x != 0 || y != 0 {
		p.ZoomAt(p.Zoom*scale, x, y)
	} else {
		p.SetZoom(p.Zoom * scale)
	}
}

func (m *App) desktopGestures(p *MobileDesktopPage, events []ui.GestureEvent) bool {
	if p.More || p.appSwitcher {
		return false
	}
	twoFingerScrolls := p.Active && p.Image != nil && (p.Trackpad || p.TouchMode != TouchModeScroll)
	changed := false
	for _, e := range events {
		switch e.Kind {
		case "pinch", "pan":
			switch e.Phase {
			case "begin":
				if p.pointer.active || p.pointer.liveDragging {
					m.desktopEndLiveDrag(p, p.pointer.dragAt)
					p.pointer = desktopPointer{seq: p.pointer.seq + 1}
					changed = true
				}
				if !p.gesture.active {
					mode := 0
					if !twoFingerScrolls {
						mode = 1
					}
					p.gesture = desktopGesture{active: true, mode: mode, curScale: 1, lastScale: 1}
				}
				if e.X != 0 || e.Y != 0 {
					if !p.gesture.hasStart {
						p.gesture.startX, p.gesture.startY, p.gesture.hasStart = e.X, e.Y, true
					}
					if !p.gesture.hasScrollAt {
						if at, ok := p.point(e.X, e.Y); ok {
							p.gesture.scrollAt, p.gesture.hasScrollAt = at, true
						}
					}
				}
				if e.Kind == "pinch" {
					if e.Scale > 0 {
						p.gesture.curScale, p.gesture.lastScale = e.Scale, e.Scale
					} else {
						p.gesture.curScale, p.gesture.lastScale = 1, 1
					}
					if e.X != 0 || e.Y != 0 {
						p.gesture.anchorX, p.gesture.anchorY, p.gesture.hasAnchor = e.X, e.Y, true
					}
				} else {
					p.gesture.lastDX, p.gesture.lastDY = e.DX, e.DY
				}
			case "change":
				// MyGo's mobile surface reports cumulative Scale and cumulative
				// (DX, DY) from twoStart on every touch frame. Convert them into
				// incremental steps so zoom and pan track the fingers 1:1.
				if e.Kind == "pinch" {
					if e.Scale <= 0 {
						continue
					}
					if !p.gesture.active {
						p.gesture = desktopGesture{active: true, mode: 1, curScale: 1, lastScale: 1}
					}
					p.gesture.curScale = e.Scale
					ax, ay := e.X, e.Y
					if p.gesture.hasAnchor {
						ax, ay = p.gesture.anchorX, p.gesture.anchorY
					}
					if e.X != 0 || e.Y != 0 {
						p.gesture.anchorX, p.gesture.anchorY, p.gesture.hasAnchor = e.X, e.Y, true
					}
					if p.gesture.mode == 2 {
						// Once locked into two-finger scrolling, spacing drift
						// between adjacent fingers must never hijack into zoom.
						continue
					}
					if p.gesture.mode == 0 {
						panDist := desktopDist(p.gesture.lastDX, p.gesture.lastDY)
						if p.gesture.hasStart && (e.X != 0 || e.Y != 0) {
							panDist = max(panDist, desktopDist(e.X-p.gesture.startX, e.Y-p.gesture.startY))
						}
						spreadDelta := math.Abs(float64(e.Scale - 1))
						if spreadDelta >= 0.15 || (spreadDelta >= 0.08 && panDist < 4) {
							p.gesture.mode = 1
						} else {
							continue
						}
					}
					prevScale := p.gesture.lastScale
					if prevScale <= 0 {
						prevScale = 1
					}
					stepScale := e.Scale / prevScale
					p.gesture.lastScale = e.Scale
					if stepScale != 1 {
						prevZoom := p.Zoom
						m.desktopApplyPinch(p, stepScale, ax, ay)
						if p.Zoom != prevZoom {
							changed = true
							m.syncDesktopStreamOptions(p, false)
						}
					}
				} else {
					if !p.gesture.active {
						p.gesture = desktopGesture{active: true, mode: 1, curScale: 1, lastScale: 1}
					}
					stepDX, stepDY := e.DX-p.gesture.lastDX, e.DY-p.gesture.lastDY
					if stepDX == 0 && stepDY == 0 {
						continue
					}
					if p.gesture.mode == 0 {
						panDist := desktopDist(e.DX, e.DY)
						spreadDelta := math.Abs(float64(p.gesture.curScale - 1))
						if twoFingerScrolls && panDist >= 10 && spreadDelta < 0.15 {
							p.gesture.mode = 2
						} else {
							// Wait inside the short disambiguation window without
							// consuming lastDX/lastDY so the full swipe flushes
							// immediately once scroll or pinch commits.
							continue
						}
					}
					p.gesture.lastDX, p.gesture.lastDY = e.DX, e.DY
					if p.gesture.mode == 2 {
						if p.Trackpad {
							m.desktopScroll(p, p.Cursor, stepDX*2, stepDY*2)
						} else {
							if !p.gesture.hasScrollAt {
								if at, ok := p.point(e.X, e.Y); ok {
									p.gesture.scrollAt, p.gesture.hasScrollAt = at, true
								}
							}
							if p.gesture.hasScrollAt {
								m.desktopScroll(p, p.gesture.scrollAt, stepDX*2, stepDY*2)
							}
						}
					} else if p.Zoom > 1.001 {
						p.PanX, p.panY = p.PanX+stepDX, p.panY+stepDY
						changed = true
					}
				}
			case "end", "cancel":
				// The mobile backend ends gestures with neutral cumulative values.
				// Ignore them, snap micro-jitter from a two-finger tap back to 1x,
				// and keep a short cooldown so a lagging finger lift never turns
				// into a stray click or cursor jump.
				wasViewport := p.gesture.active && p.gesture.mode == 1
				p.gesture = desktopGesture{
					curScale:      1,
					lastScale:     1,
					cooldownUntil: time.Now().Add(180 * time.Millisecond),
				}
				if p.Zoom < 1.04 && p.Zoom != 1 {
					p.SetZoom(1)
					changed = true
				}
				if wasViewport {
					m.syncDesktopStreamOptions(p, true)
				}
			}
		case "tap":
			if e.Phase == "end" {
				p.gesture.cooldownUntil = time.Now().Add(180 * time.Millisecond)
				if p.Trackpad {
					m.DesktopAtCursor(p, "rightClick")
					changed = true
				} else if at, ok := p.point(e.X, e.Y); ok {
					m.DesktopSend(p, desktop.Input{Kind: "rightClick", X: at.X, Y: at.Y})
					changed = true
				}
			}
		}
	}
	return changed
}

func (m *App) desktopKey(p *MobileDesktopPage, key string) {
	m.DesktopSend(p, desktop.Input{Kind: "key", Key: key, Modifier: p.modifier})
	p.modifier = ""
}

func (m *App) desktopSendText(p *MobileDesktopPage) {
	text := p.text
	if text == "" || !p.Active {
		return
	}
	if len(text) > 4096 {
		p.Status = tr("Send up to 4096 bytes of text at a time")
		return
	}
	p.text = ""
	m.DesktopSend(p, desktop.Input{Kind: "text", Text: text})
}

func (m *App) DesktopPageView() {
	ui.DynamicOn(func() *MobileDesktopPage {
		m.revision().Get()
		return m.DesktopPage
	}, m.desktopPageView)
}

func (m *App) desktopPageView(p *MobileDesktopPage) {
	c := ui.Current()
	pal := m.Pal
	if p == nil {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(pal.Bg))
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		type headerKey struct {
			phase, status                                 string
			window                                        desktop.Window
			display                                       desktop.Display
			tab                                           int
			busy, windowOnly, pickable, displaysAvailable bool
		}
		ui.DynamicOn(func() headerKey {
			m.revision().Get()
			return headerKey{p.Phase, p.Status, p.Window, p.Display, p.PickerTab, p.Busy, p.WindowOnly, p.Pickable, p.DisplaysAvailable}
		}, func(headerKey) {
			title := tr("Remote desktop")
			if p.WindowOnly && (p.Window.ID != 0 || p.Phase != "connecting") {
				title = textutil.FirstNonEmpty(p.Window.Title, p.Window.App, tr("Permission window"))
			}
			if !p.WindowOnly && p.Display.ID != 0 {
				title = p.displayTitle()
			}
			if p.Phase == "picker" {
				title = tr("Select window")
				if p.PickerTab == 1 {
					title = tr("Apps")
				}
				if p.PickerTab == 2 {
					title = tr("Full desktop")
				}
			}
			subtitle := ""
			if p.Phase == "live" {
				subtitle = p.Status
			}
			showRefresh := p.Phase == "picker" && !p.Busy
			showMinimize := p.Phase == "live"
			showChoose := !showRefresh && (p.WindowOnly || p.Pickable) && (p.Phase == "live" || p.Phase == "error")
			trailingCount := 0
			if showRefresh {
				trailingCount++
			}
			if showMinimize {
				trailingCount++
			}
			if showChoose {
				trailingCount++
			}
			m.navBar(navBarOptions{
				Path:          "/desktop",
				Title:         title,
				Subtitle:      subtitle,
				TrailingCount: trailingCount,
				Divider:       true,
				Trailing: func() {
					if p.Phase == "picker" && p.Busy {
						ui.Spinner().Style(style.Margin(12))
					}
					if showRefresh {
						m.navAction("desktop-refresh-windows", tr("Refresh list"), "refresh").OnClick(func() {
							defer m.Refresh()
							if p.PickerTab == 1 {
								m.DesktopChooseApps(p)
							} else if p.PickerTab == 2 {
								m.desktopChooseDisplays(p)
							} else {
								m.desktopChoose(p)
							}
						})
					}
					if showMinimize {
						m.navAction("desktop-minimize", tr("Show as floating window"), "picture-in-picture").OnClick(func() {
							c.Blur()
							m.DesktopMinimize(p)
						})
					}
					if showChoose {
						label := tr("Switch window")
						if !p.WindowOnly && p.DisplaysAvailable {
							label = tr("Switch desktop")
						}
						m.navAction("desktop-choose", label, "stack-2").OnClick(func() {
							defer m.Refresh()
							if !p.WindowOnly && p.DisplaysAvailable {
								m.desktopChooseDisplays(p)
							} else {
								m.desktopChoose(p)
							}
						})
					}
				},
			})
		})
		// Connecting, choosing a window and the live screen take each
		// other's place in one slot, crossing over.
		ui.DynamicOn(func() string {
			m.revision().Get()
			return p.Phase
		}, func(phase string) {
			ui.Column().Key("desktop-stage:"+phase).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), widgets.CrossFade).Children(func() {
				switch phase {
				case "live":
					m.desktopLiveView(p)
				case "picker":
					m.desktopPickerView(p)
				default:
					ui.DynamicOn(m.revision().Get, func(_ uint64) { m.desktopStateView(p) })
				}
			})
		})
	})
}

func (m *App) desktopStateView(p *MobileDesktopPage) {
	pal := m.Pal
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Padding(24), style.Gap(14), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		if p.Busy {
			ui.Spinner().Key("busy").Style(widgets.CrossFade)
		}
		ui.Text(p.Title).Key("title").Style(style.FontSize(m.Font(20)), style.FontWeight(600), style.TextAlign(style.Center)).ContentTransition(ui.ContentTransition{})
		if p.Detail != "" {
			ui.Text(p.Detail).Key("detail").Style(style.FontSize(m.Font(15)), style.TextColor(pal.muted), style.TextAlign(style.Center), style.LineHeight(1.5)).
				ContentTransition(ui.ContentTransition{}).Style(widgets.CrossFade)
		}
		if p.Phase == "error" || p.Phase == "paused" && !p.Busy {
			m.pill("desktop-retry", tr("Reconnect"), true).OnClick(func() {
				defer m.Refresh()
				m.desktopRetry(p)
			})
		}
		if p.Phase == "error" || p.Phase == "ended" || p.Phase == "paused" {
			m.pill("desktop-return", tr("Back to conversation"), p.Phase == "ended").OnClick(func() {
				defer m.Refresh()
				m.Router().Back()
			})
		}
	})
}

func (m *App) desktopPickerView(p *MobileDesktopPage) {
	// Thumbnail arrivals and list refreshes must not interrupt a swipe.
	list := ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
	// The picker occupies the same safe area below the navigation bar as
	// the live viewport. Keep its size current even when rotating here.
	ui.Watch(list.Size().Get, func(size, _ ui.Size) {
		if size.Width > 0 && size.Height > 0 {
			p.View = ui.Rect{W: size.Width, H: size.Height}
		}
	})
	ui.Watch(func() int {
		m.revision().Get()
		return p.PickerTab
	}, func(_, _ int) { list.ScrollTo(0, 0) })
	list.Children(func() { m.desktopPickerContent(p) })
}

func (m *App) desktopPickerContent(p *MobileDesktopPage) {
	ui.DynamicOn(m.revision().Get, func(_ uint64) {
		ui.Column().Style(style.Width(style.Fill), style.Padding(16), style.Gap(10)).Children(func() {
			if p.Pickable && (p.AppsAvailable || p.DisplaysAvailable) {
				var tabLabels []string
				var tabIDs []int
				if p.DisplaysAvailable {
					tabLabels = append(tabLabels, tr("Desktops"))
					tabIDs = append(tabIDs, 2)
				}
				tabLabels = append(tabLabels, tr("Windows"))
				tabIDs = append(tabIDs, 0)
				if p.AppsAvailable {
					tabLabels = append(tabLabels, tr("Apps"))
					tabIDs = append(tabIDs, 1)
				}
				selectedIdx := 0
				for i, id := range tabIDs {
					if id == p.PickerTab {
						selectedIdx = i
						break
					}
				}
				m.mobileSegmented("desktop-picker-tabs", tr("Remote desktop"), selectedIdx, p.Busy, func(next int) {
					switch tabIDs[next] {
					case 2:
						m.desktopChooseDisplays(p)
					case 0:
						m.desktopChoose(p)
					case 1:
						m.DesktopChooseApps(p)
					}
				}, tabLabels...)
			}
			// Retain disabled cards during refresh to preserve the scroll range.
			ui.Column().Key(fmt.Sprint("picker-tab-", p.PickerTab)).Disabled(p.Busy).Style(style.Width(style.Fill), style.Gap(10)).Style(widgets.CrossFade).Children(func() {
				m.desktopPickerTab(p)
			})
		})
	})
}

// desktopPickerTab lists the desktops, windows or apps of the tab chosen.
func (m *App) desktopPickerTab(p *MobileDesktopPage) {
	pal := m.Pal
	if p.PickerTab == 2 {
		m.desktopDisplayList(p)
		return
	}
	if p.PickerTab == 1 {
		m.desktopApplicationList(p)
		return
	}
	if p.appStatus != "" {
		ui.Text(p.appStatus).Style(style.FontSize(m.Font(14)), style.TextColor(pal.muted), style.LineHeight(1.5))
	}
	ui.Text(tr("Only the selected window is shared. Complete Touch ID or local confirmation on your Mac when required.")).Style(style.FontSize(m.Font(14)), style.TextColor(pal.muted), style.LineHeight(1.5))
	if len(p.Windows) == 0 && !p.Busy {
		ui.Text(tr("No shareable windows.")).Style(style.FontSize(m.Font(15)), style.TextColor(pal.muted))
	}
	m.desktopWindowGrid(p)
}

// desktopKeyDef is a key cap: cap is drawn, label is read by VoiceOver.
type desktopKeyDef struct{ key, cap, label string }

func desktopKeys() []desktopKeyDef {
	return []desktopKeyDef{
		{"escape", "esc", "Esc"},
		{"tab", "⇥", "Tab"},
		{"backspace", "⌫", tr("Backspace")},
		{"enter", "⏎", tr("Return")},
	}
}

var desktopArrowKeys = []desktopKeyDef{{"left", "←", "←"}, {"up", "↑", "↑"}, {"down", "↓", "↓"}, {"right", "→", "→"}}

func desktopLetterKeys() []desktopKeyDef {
	return []desktopKeyDef{
		{"space", "␣", tr("Space")}, {"a", "A", "A"}, {"c", "C", "C"}, {"v", "V", "V"}, {"x", "X", "X"},
		{"z", "Z", "Z"}, {"w", "W", "W"}, {"f", "F", "F"}, {"s", "S", "S"}, {"r", "R", "R"}, {"q", "Q", "Q"}, {"l", "L", "L"},
	}
}

var desktopModifiers = []desktopKeyDef{{"command", "⌘", "⌘"}, {"control", "⌃", "⌃"}, {"shift", "⇧", "⇧"}, {"option", "⌥", "⌥"}}

func (m *App) desktopLiveView(p *MobileDesktopPage) {
	c := ui.Current()
	pal := m.Pal
	stage := ui.Box().Key("desktop-stage").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip), style.Background(pal.Bg))
	ui.Watch(stage.Size().Get, func(size, _ ui.Size) {
		if size.Width > 0 && size.Height > 0 {
			p.View = ui.Rect{W: size.Width, H: size.Height}
			m.syncDesktopStreamOptions(p, true)
			m.syncVirtualDisplaySize(p)
			m.Refresh()
		}
	})

	// Floating controls and panels sit as siblings above the desktop viewport
	// rather than inside it, so vp.TouchPointer() never hijacks panel scrolling
	// and touches on panels never leak to the Mac.
	stage.Children(func() {
		vp := ui.Column().Key("desktop-viewport").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(style.Fill), style.Height(style.Fill), style.Overflow(style.Clip), style.Background(pal.Bg)).Label(tr("Live Mac screen. Tap, swipe, or pinch to zoom."))
		// A cursor change can arrive without a new image. DrawOver isn't a
		// reactive binding, so explicitly invalidate just the local overlay.
		ui.Watch(func() string {
			m.revision().Get()
			if !p.Trackpad {
				return ""
			}
			if p.cursorShape == "" {
				return "default"
			}
			return p.cursorShape
		}, func(_, _ string) { vp.Repaint() })
		vp.OnGesture(func(ev ui.GestureEvent) {
			if m.desktopGestures(p, []ui.GestureEvent{ev}) {
				m.Refresh()
				vp.Repaint()
			}
		})
		if !p.More && !p.appSwitcher {
			// Single finger drives touch/trackpad input directly, while two
			// fingers zoom, pan, or scroll without outer scroll-container interference.
			vp.TouchPointer()
		}
		// Compute image rect after applying this frame's gestures so pinch/pan
		// updates render immediately without a 1-frame lag or dropped last frame.
		widgets.BindViewportInput(vp, func(ev widgets.ViewportInput) bool {
			took := m.DesktopPointerInput(p, ev)
			if took {
				m.Refresh()
				vp.Repaint()
			}
			return took
		})
		vp.DrawOver(func(painter *ui.Painter, box ui.Rect) {
			if scale := painter.Scale(); scale > 0 && scale != p.frameScale {
				p.frameScale = scale
				m.syncDesktopStreamOptions(p, true)
			}
			r, haveImage := p.ImageRect()
			trackpad, cursor := p.Trackpad, p.Cursor
			dragging := p.pointer.active && (p.pointer.drag || p.pointer.liveDragging)
			touchHold := !trackpad && p.pointer.active && (p.pointer.longPress || p.pointer.liveDragging)
			dragAt := p.pointer.dragAt
			taps := p.ActiveTaps(painter.Now())
			if len(taps) > 0 {
				painter.AnimationFrame()
			}
			if haveImage && (trackpad || touchHold || len(taps) > 0) {
				now := time.Now()
				for _, tap := range taps {
					t := float32(now.Sub(tap.when)) / float32(DesktopTapDuration)
					if t < 0 || t >= 1 {
						continue
					}
					x, y := box.X+r.X+float32(tap.At.X)*r.W, box.Y+r.Y+float32(tap.At.Y)*r.H
					radius := 10 + 22*t
					painter.FillPath(new(ui.Path).Circle(x, y, radius), m.Pal.link.Alpha(0.25*(1-t)))
					painter.StrokePath(new(ui.Path).Circle(x, y, radius), 2, m.Pal.link.Alpha(0.9*(1-t)))
				}
				if touchHold {
					x, y := box.X+r.X+float32(dragAt.X)*r.W, box.Y+r.Y+float32(dragAt.Y)*r.H
					painter.FillPath(new(ui.Path).Circle(x, y, 16), m.Pal.link.Alpha(0.22))
					painter.StrokePath(new(ui.Path).Circle(x, y, 16), 2, m.Pal.link.Alpha(0.92))
				}
				if !trackpad {
					return
				}
				x, y := box.X+r.X+float32(cursor.X)*r.W, box.Y+r.Y+float32(cursor.Y)*r.H
				if dragging {
					painter.FillPath(new(ui.Path).Circle(x, y, 14), m.Pal.link.Alpha(0.22))
					painter.StrokePath(new(ui.Path).Circle(x, y, 14), 2, m.Pal.link.Alpha(0.92))
				}
				drawDesktopCursor(painter, p.cursorShape, x, y)
			}
		})
		vp.Children(func() {
			ui.Show(func() bool {
				m.revision().Get()
				return p.Image != nil
			}, func() {
				ui.Image(func() ui.ImageSource {
					m.revision().Get()
					return p.Image
				}).Fit(ui.FillBox).Style(style.Position(style.Absolute), style.Dynamic(func() style.Attr {
					m.revision().Get()
					r, _ := p.ImageRect()
					return style.Of(style.Left(r.X), style.Top(r.Y), style.Width(r.W), style.Height(r.H))
				}))
			}, func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(10), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Show(func() bool {
						m.revision().Get()
						return !p.Unlock.Locked
					}, func() { ui.Spinner() })
					ui.Text(func() string {
						m.revision().Get()
						return p.Status
					}).Style(style.FontSize(m.Font(14)), style.TextColor(pal.muted), style.TextAlign(style.Center), style.MaxLines(3))
				})
			})
		})
		type controlsKey struct {
			view                                                   ui.Rect
			zoomed, trackpad, locked, saved, privacy, apps, picker bool
			collapsed, keyboard, focused, more, switcher           bool
			voiceAvailable                                         bool
		}
		ui.DynamicOn(func() controlsKey {
			m.revision().Get()
			return controlsKey{
				p.View, p.Zoom > 1.01, p.Trackpad, p.Unlock.Locked, p.Unlock.Saved, p.Privacy.Available, p.AppsAvailable, p.Pickable,
				p.controlsCollapsed, p.keyboard, p.textFocused, p.More, p.appSwitcher,
				m.desktopVoiceAvailable(p),
			}
		}, func(key controlsKey) {
			p.overlays = p.overlays[:0]
			if key.locked {
				return
			}
			if key.more || key.switcher {
				backdrop := ui.Box().Key("desktop-overlay-backdrop").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(style.Fill), style.Height(style.Fill), style.Background(style.RGBA(0, 0, 0, 0.08)))
				backdrop.OnClick(func() {
					p.More, p.appSwitcher = false, false
					c.Blur()
					m.Refresh()
				}).OnScroll(func(ui.ScrollEvent) bool { return true })
			}
			m.desktopZoomBadge(p)
			m.desktopControls(p)
		})
		// Render the voice status banner in its own sibling subtree so status
		// transitions never remount the hold-to-speak button inside desktopControls.
		type voiceOverlayKey struct {
			view              ui.Rect
			locked, collapsed bool
			keyboard, focused bool
			more, switcher    bool
			banner            desktopVoiceBannerKey
		}
		ui.DynamicOn(func() voiceOverlayKey {
			m.revision().Get()
			return voiceOverlayKey{
				p.View, p.Unlock.Locked, p.controlsCollapsed,
				p.keyboard, p.textFocused, p.More, p.appSwitcher,
				m.desktopVoiceBannerState(p),
			}
		}, func(key voiceOverlayKey) {
			p.Voice.overlay = ui.Rect{}
			if key.locked || key.more || key.switcher || (key.keyboard && key.focused) || !key.banner.visible() {
				return
			}
			const size, pad = 44, 4
			bottom := float32(size + 2*pad + 16 + 10)
			if key.collapsed {
				bottom = float32(size + 16 + 10)
			}
			m.desktopVoiceBanner(p, bottom)
		})
	})
	type accessoryKey struct {
		hasActions, unlock, typing bool
		actionStatus, unlockStatus string
	}
	ui.DynamicOn(func() accessoryKey {
		m.revision().Get()
		return accessoryKey{p.WindowOnly && !p.actionsUnsupported && len(p.actions.Actions) > 0,
			p.canUnlock() && (p.Unlock.Locked || p.Unlock.Status != ""), !p.Unlock.Locked && p.keyboard,
			p.actionStatus, p.Unlock.Status}
	}, func(key accessoryKey) {

		hasActions := p.WindowOnly && !p.actionsUnsupported && len(p.actions.Actions) > 0
		unlock := p.canUnlock() && (p.Unlock.Locked || p.Unlock.Status != "")
		typing := !p.Unlock.Locked && p.keyboard
		if !typing {
			p.textFocused = false
		}
		if !hasActions && !unlock && !typing && p.actionStatus == "" {
			return // the screen keeps the whole page
		}
		ui.Column().Style(style.Width(style.Fill), style.Padding(8, 12, 8, 12), style.Gap(8)).Children(func() {
			m.desktopUnlockView(p)
			if hasActions {
				ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Justify(style.End), style.Gap(8)).Children(func() {
					for _, a := range p.actions.Actions {
						primary := a.Default && !a.Cancel
						m.ApprovalButton("desktop-action-"+a.ID, a.Label, primary, !a.Enabled || !p.actionsFresh || p.actionPending).OnClick(func() {
							defer m.Refresh()
							m.desktopPressAction(p, a)
						})
					}
				})
			}
			if p.actionStatus != "" {
				ui.Text(p.actionStatus).Style(style.FontSize(m.Font(12)), style.TextColor(pal.muted), style.MaxLines(2))
			}
			if typing {
				m.desktopInputBar(p)
			}
		})

	})
}

func (m *App) desktopZoomBadge(p *MobileDesktopPage) {
	if p.View.W == 0 || p.Zoom <= 1.01 {
		return
	}
	pal := m.Pal
	const w, h = 64, 34
	x, y := p.View.W-w-12, float32(12)
	p.overlays = append(p.overlays, ui.Rect{X: x, Y: y, W: w, H: h})
	badge := m.phoneButton().Style(style.Position(style.Absolute), style.Left(x), style.Top(y), style.Width(w), style.Height(h), style.Padding(0), style.Radius(h/2), style.Justify(style.Center), style.Align(style.Center), style.Background(m.groupedSurface().Alpha(0.92)), style.BorderWidth(0.5), style.BorderColor(pal.sep), style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: style.RGBA(0, 0, 0, 0.2)})).Label(tr("Reset zoom"))
	badge.Children(func() {
		ui.Text(func() string {
			m.revision().Get()
			return fmt.Sprintf("%.1f×", p.Zoom)
		}).Style(style.FontSize(m.Font(13)), style.FontWeight(600))
	})
	badge.OnClick(func() {
		defer m.Refresh()
		p.SetZoom(1)
		m.syncDesktopStreamOptions(p, true)
	})
}

// desktopControls floats a small capsule over the bottom of the screen, as
// remote desktop apps do; the options panel opens above it.
func (m *App) desktopControls(p *MobileDesktopPage) {
	c := ui.Current()
	if p.View.W == 0 {
		return
	}
	// The system keyboard leaves little screen; its bar has the hide key.
	if p.keyboard && p.textFocused {
		p.More, p.appSwitcher = false, false
		return
	}
	pal := m.Pal
	if p.controlsCollapsed {
		const size = 44
		x, y := p.View.W-size-14, p.View.H-size-16
		p.overlays = append(p.overlays, ui.Rect{X: x, Y: y, W: size, H: size})
		btn := m.phoneButton().Style(style.Position(style.Absolute), style.Left(x), style.Top(y), style.Width(size), style.Height(size), style.Padding(0), style.Radius(size/2), style.Justify(style.Center), style.Align(style.Center), style.Background(m.groupedSurface().Alpha(0.86)), style.BorderWidth(0.5), style.BorderColor(pal.sep), style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 18, Spread: 0, Color: style.RGBA(0, 0, 0, 0.22)})).Label(tr("Show controls"))
		btn.Children(func() { widgets.Icon("dots", 20, pal.ink) })
		btn.OnClick(func() {
			defer m.Refresh()
			p.controlsCollapsed = false
		})
		return
	}
	hasApps := p.Pickable && p.AppsAvailable
	if !hasApps {
		p.appSwitcher = false
	}
	hasVoice := m.desktopVoiceAvailable(p)
	n := float32(4) // keyboard, pointer mode, options, collapse
	if hasApps {
		n++
	}
	if hasVoice {
		n++
	}
	const size, gap, pad = 44, 4, 4
	w, h := n*size+(n-1)*gap+2*pad, float32(size+2*pad)
	x, y := (p.View.W-w)/2, p.View.H-h-16
	p.overlays = append(p.overlays, ui.Rect{X: x, Y: y, W: w, H: h})
	if p.appSwitcher {
		pw := min(p.View.W-24, 360)
		m.desktopAppSwitcherPanel(p, (p.View.W-pw)/2, p.View.H-y+10, pw)
	} else if p.More {
		pw := min(p.View.W-24, 340)
		m.desktopMorePanel(p, (p.View.W-pw)/2, p.View.H-y+10, pw)
	}
	ui.Row().Key("desktop-controls").Style(style.Position(style.Absolute), style.Left(x), style.Top(y), style.Width(w), style.Height(h), style.Padding(pad), style.Gap(gap), style.Align(style.Center), style.Radius(h/2), style.Background(m.groupedSurface().Alpha(0.92)), style.BorderWidth(0.5), style.BorderColor(pal.sep), style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: style.RGBA(0, 0, 0, 0.24)})).Children(func() {
		if hasVoice {
			voiceActive := func() bool {
				m.revision().Get()
				return (m.voice != nil && m.voice.desktopToken != "") || p.Voice.State.Running || p.Voice.Sending
			}
			voiceBtn := m.phoneButton().Key("desktop-voice").Style(
				style.Width(44), style.Height(44), style.Padding(0), style.Radius(22), style.Justify(style.Center),
				style.Background(func() style.Color {
					if voiceActive() {
						return m.Pal.link
					}
					return style.RGBA(0, 0, 0, 0)
				}),
			).Label(tr("Hold to speak"))
			voiceBtn.Children(func() {
				ui.DynamicOn(voiceActive, func(on bool) {
					fg := m.Pal.ink
					if on {
						fg = style.RGBA(255, 255, 255, 1)
					}
					widgets.Icon("microphone", 22, fg)
				})
			})
			m.bindVoice(voiceBtn, func() bool {
				return m.desktopVoicePage() && !p.Voice.Sending
			}, func() {
				defer m.Refresh()
				m.showDesktopVoiceHint(p, tr("Press and hold to speak a desktop command"))
			})
		}
		if hasApps {
			m.desktopControl("desktop-apps", "apps", tr("Open app"), p.appSwitcher).OnClick(func() {
				defer m.Refresh()
				c.Blur()
				if !p.WindowOnly {
					m.DesktopToggleAppSwitcher(p)
				} else {
					m.DesktopChooseApps(p)
				}
			})
		}
		m.desktopControl("desktop-keyboard", "keyboard", tr("Keyboard"), p.keyboard).OnClick(func() {
			defer m.Refresh()
			p.keyboard, p.More, p.appSwitcher, p.moreKeys = !p.keyboard, false, false, false
			p.focusText = p.keyboard
			if !p.keyboard {
				c.Blur()
			}
		})
		label, glyph := tr("Trackpad"), "pointer"
		if !p.Trackpad {
			label, glyph = tr("Touch"), "hand-stop"
		}
		m.desktopControl("desktop-pointer", glyph, tr("Switch control mode, currently ")+label, false).OnClick(func() {
			defer m.Refresh()
			m.desktopEndLiveDrag(p, p.pointer.dragAt)
			p.Trackpad, p.pointer = !p.Trackpad, desktopPointer{}
			m.syncDesktopStreamOptions(p, true)
			prefs := map[bool]string{true: "trackpad", false: "touch"}[p.Trackpad]
			path := m.desktopPrefsFile()
			go func() { _ = control.WritePrefs(path, prefs) }()
		})
		m.desktopControl("desktop-more-options", "dots", tr("More options"), p.More).OnClick(func() {
			defer m.Refresh()
			p.More, p.appSwitcher = !p.More, false
		})
		m.desktopControl("desktop-controls-collapse", "chevron-down", tr("Hide controls"), false).OnClick(func() {
			defer m.Refresh()
			p.controlsCollapsed, p.More, p.appSwitcher = true, false, false
		})
	})
}

// desktopControl is a round icon button in the floating capsule.
func (m *App) desktopControl(key, glyph, label string, on bool) ui.Element {
	fg := m.Pal.ink
	b := m.phoneButton().Key(key).Style(style.Width(44), style.Height(44), style.Padding(0), style.Radius(22), style.Justify(style.Center)).Label(label)
	if on {
		b.Style(style.Background(m.Pal.ink))
		fg = m.Pal.Bg
	}
	b.Children(func() { widgets.Icon(glyph, 22, fg) })
	return b
}

// Keep picture and input preferences out of the live screen's controls.
func (m *App) desktopMorePanel(p *MobileDesktopPage, left, bottom, width float32) {
	pal := m.Pal
	panel := ui.Column().Key("desktop-more-panel").Style(style.Position(style.Absolute), style.Left(left), style.Bottom(bottom), style.Width(width), style.Padding(14), style.Gap(12), style.Radius(mobileRadiusCard), style.Background(m.groupedSurface().Alpha(0.95)), style.BorderWidth(0.5), style.BorderColor(pal.sep), style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: 0, Color: style.RGBA(0, 0, 0, 0.26)}))
	if b := panel.Bounds(); b.H > 0 {
		p.overlays = append(p.overlays, ui.Rect{X: left, Y: p.View.H - bottom - b.H, W: width, H: b.H})
	}
	panel.Children(func() {
		ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(max(44, p.View.H-bottom-36))).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
				ui.DynamicOn(func() bool {
					m.revision().Get()
					return p.DataSaver
				}, func(enabled bool) {
					selected := 0
					if enabled {
						selected = 1
					}
					m.mobileSegmented("desktop-quality", tr("Picture quality"), selected, false, func(next int) {
						p.DataSaver = next == 1
						m.syncDesktopStreamOptions(p, true)
						_ = control.WriteDataSaver(m.desktopPrefsFile(), p.DataSaver)
					}, tr("Auto"), tr("Data Saver"))
				})
				if p.VirtualDisplayAvailable && !p.WindowOnly {
					ui.Row().Key("desktop-more-phone-display").Style(style.Width(style.Fill), style.MinHeight(44), style.Gap(10), style.Align(style.Center)).Children(func() {
						ui.Text(tr("Auto-open phone display")).Style(style.FontSize(m.Font(15)), style.FontWeight(500), style.TextColor(pal.ink), style.Grow(1), style.MinWidth(0))
						m.PhoneSwitch(&p.PreferPhoneDisplay, tr("Auto-open phone display")).OnChange(func() {
							path := m.desktopPrefsFile()
							pref := p.PreferPhoneDisplay
							go func() { _ = control.WritePreferPhoneDisplay(path, pref) }()
							m.Refresh()
						})
					})
				}
				ui.DynamicOn(func() mobileDesktopPrivacy {
					m.revision().Get()
					return p.Privacy
				}, func(mobileDesktopPrivacy) { m.desktopPrivacyView(p) })
				if !p.Trackpad {
					ui.DynamicOn(func() int {
						m.revision().Get()
						return p.TouchMode
					}, func(mode int) {
						m.mobileSegmented("desktop-touch-mode", tr("Touch"), mode, false, func(next int) {
							p.TouchMode = next
							path := m.desktopPrefsFile()
							pref := touchModePref(next)
							go func() { _ = control.WriteTouchMode(path, pref) }()
						}, tr("Move screen"), tr("Click / Scroll"), tr("Drag"))
					})
				}
				if p.canUnlock() && p.Unlock.Saved {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						widgets.Icon("shield-check", 18, pal.ok)
						ui.Text(tr("Password saved for this Mac")).Style(style.Grow(1), style.MinWidth(0), style.FontSize(m.Font(14)), style.MaxLines(1))
						forget := m.phoneButton().Style(style.Padding(0, 8, 0, 8), style.Justify(style.Center)).Label(tr("Forget password")).Disabled(p.Unlock.Busy)
						forget.Children(func() {
							ui.Text(tr("Forget password")).Style(style.FontSize(m.Font(14)), style.FontWeight(500), style.TextColor(pal.danger))
						})
						forget.OnClick(func() {
							defer m.Refresh()
							p.More = false
							m.DesktopForgetUnlock(p)
						})
					})
				}
			})
		})
	})
}

// desktopInputBar is a message-style capsule: the lock toggles password
// entry and the round arrow sends. Keys ride above the system keyboard.
func (m *App) desktopInputBar(p *MobileDesktopPage) {
	c := ui.Current()
	pal := m.Pal
	svc := c
	handler := func(id string) { m.desktopAccessory(p, svc, id) }
	focused := ui.NewSignal(p.textFocused)
	secure := ui.NewSignal(p.Secret)
	text := widgets.ValueSignal(&p.text)
	more := widgets.ValueSignal(&p.moreKeys)
	sendText := func() {
		m.desktopSendText(p)
		text.Set(p.text)
	}
	ui.Row().Key("desktop-input").Style(style.Width(style.Fill), style.MinHeight(46), style.Padding(0, 2), style.Gap(2), style.Align(style.Center), style.Background(pal.surface), style.Radius(23)).Children(func() {
		// A secure field forces iOS's ASCII keyboard without input methods,
		// so hide the text only when the person chooses password entry.
		secretLabel := func() string {
			mode, other := tr("Text"), tr("Password")
			if secure.Get() {
				mode, other = other, mode
			}
			return tr("Current: ") + mode + tr(" input, switch to ") + other + tr(" input")
		}
		secret := m.phoneButton().Style(style.Width(44), style.Height(44), style.Padding(0), style.Radius(22), style.Justify(style.Center)).KeepFocus().Label(secretLabel)
		secret.Children(func() {
			ui.Show(secure.Get, func() { widgets.Icon("lock", 20, pal.ink) },
				func() { widgets.Icon("lock-open", 20, pal.muted) })
		})
		secret.OnClick(func() {
			p.Secret = !p.Secret
			secure.Set(p.Secret)
		})
		field := ui.TextInput(text).Autocorrect(false).Capitalize(ui.CapitalizeNone).ReturnKey(ui.ReturnGo)
		field.Key("desktop-text").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(44), style.Padding(10, 4), style.Background(pal.surface), style.BorderWidth(1), style.BorderColor(pal.surface))

		field.Password(secure).Placeholder(func() string {
			if secure.Get() {
				return tr("Enter password")
			}
			return tr("Enter text to send")
		}).Label(func() string {
			if secure.Get() {
				return tr("Password to send to Mac")
			}
			return tr("Text to send to Mac")
		})
		field.OnFocus(func(on bool) {
			focused.Set(on)
			p.textFocused = on
			m.Refresh()
		})
		if p.focusText {
			field.AutoFocus()
			p.focusText = false
		}
		field.OnSubmit(sendText)
		ready := func() bool { return text.Get() != "" }
		send := m.phoneButton().Style(style.Width(44), style.Height(44), style.Padding(0), style.Radius(22), style.Justify(style.Center)).KeepFocus().Label(tr("Send")).Disabled(func() bool { return !ready() })
		send.Children(func() {
			bg := func() style.Color {
				if ready() {
					return pal.ink
				}
				return pal.line
			}
			ui.Row().Style(style.Width(34), style.Height(34), style.Radius(17), style.Background(bg), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
				widgets.Icon("arrow-up", 18, pal.Bg)
			})
		})
		send.OnClick(sendText)
	})
	// The keys show while the field has the focus, at the bottom of the page,
	// which phones lay out above the software keyboard.
	ui.Show(focused.Get, func() { keyboardbar.Bar(p.accessoryActions(), more, handler) })
}

// accessoryActions are the Mac keys above the software keyboard: the common
// keys, quick app switch (Cmd+Tab), a panel of modifiers, arrows and shortcut
// letters, and hide.
func (p *MobileDesktopPage) accessoryActions() []keyboardbar.Action {
	var actions []keyboardbar.Action
	for _, k := range desktopKeys() {
		actions = append(actions, keyboardbar.Action{ID: "key-" + k.key, Label: k.label, Cap: k.cap})
	}
	if !p.WindowOnly {
		actions = append(actions, keyboardbar.Action{ID: "shortcut-cmd-tab", Label: tr("Switch app"), Cap: "⌘⇥"})
	}
	more := keyboardbar.Action{ID: "more", Label: tr("More"), Cap: "⋯"}
	for _, k := range desktopModifiers {
		more.Items = append(more.Items, keyboardbar.Action{ID: "mod-" + k.key, Label: k.label, Cap: k.cap, Selected: desktopHasModifier(p.modifier, k.key)})
	}
	for _, keys := range [][]desktopKeyDef{desktopArrowKeys, desktopLetterKeys()} {
		for _, k := range keys {
			more.Items = append(more.Items, keyboardbar.Action{ID: "key-" + k.key, Label: k.label, Cap: k.cap})
		}
	}
	return append(actions, more, keyboardbar.Action{ID: "hide", Label: tr("Hide keyboard")})
}

func desktopHasModifier(list, target string) bool {
	if list == "" {
		return false
	}
	for _, part := range strings.Split(list, ",") {
		if part == target {
			return true
		}
	}
	return false
}

func desktopToggleModifier(list, target string) string {
	var kept []string
	found := false
	if list != "" {
		for _, part := range strings.Split(list, ",") {
			if part == target {
				found = true
				continue
			}
			if part != "" {
				kept = append(kept, part)
			}
		}
	}
	if !found {
		kept = append(kept, target)
	}
	return strings.Join(kept, ",")
}

func (m *App) desktopAccessory(p *MobileDesktopPage, svc *ui.Context, id string) {
	if m.DesktopPage != p {
		return
	}
	switch {
	case id == "hide":
		p.keyboard, p.moreKeys = false, false
		svc.Blur()
	case id == "shortcut-cmd-tab":
		m.DesktopSend(p, desktop.Input{Kind: "key", Key: "tab", Modifier: "command"})
	case strings.HasPrefix(id, "mod-"):
		p.modifier = desktopToggleModifier(p.modifier, strings.TrimPrefix(id, "mod-"))
	case strings.HasPrefix(id, "key-"):
		m.desktopKey(p, strings.TrimPrefix(id, "key-"))
	}
	m.Refresh()
}

// desktopSelectFull switches a menu lease to the full desktop.
func (m *App) desktopSelectFull(p *MobileDesktopPage) {
	if !p.Pickable {
		return
	}
	if p.DisplaysAvailable {
		m.desktopChooseDisplays(p)
		return
	}
	p.InvalidateTarget()
	m.DesktopStage(p, "connecting", tr("Connecting to Mac"), tr("Switching to full desktop."), true)
	m.desktopDo(p, func(ctx context.Context) func() {
		err := p.Client.SelectWindow(ctx, desktop.Window{})
		return func() {
			if err != nil {
				m.desktopFail(p, tr("Unable to switch"), err)
				return
			}
			p.Window, p.WindowOnly, p.Zoom, p.PanX, p.panY = desktop.Window{}, false, 1, 0, 0
			p.actions, p.actionsFresh = control.Actions{}, false
			m.desktopStart(p)
		}
	})
}

var SendDesktopClose = func(conn *remote.Conn, token string) {
	go func() { _ = conn.Send(remote.Request{Op: "desktop-close", DesktopToken: token}) }()
}

// desktopRelease also revokes the lease on the control connection, besides
// /stop on the files stream. A reopen first resends these closes on the same
// connection, so the Mac never handles the new open while the old lease lives.
func (m *App) desktopRelease(p *MobileDesktopPage) {
	if p.released || p.Conn == nil {
		return
	}
	p.released = true
	if p.Conn == m.Conn {
		m.DesktopClosing = append(m.DesktopClosing, p.Client.Token())
	}
	SendDesktopClose(p.Conn, p.Client.Token())
}

func desktopWindowKey(w desktop.Window) string { return fmt.Sprintf("%d-%d", w.ID, w.PID) }

// desktopLoadThumbs fetches picker previews one at a time.
func (m *App) desktopLoadThumbs(p *MobileDesktopPage) {
	if !p.Pickable || p.ThumbBusy || p.Phase != "picker" || p.PickerTab != 0 || p.Busy {
		return
	}
	for _, w := range p.Windows {
		key := desktopWindowKey(w)
		if _, done := p.Thumbs[key]; done {
			continue
		}
		p.ThumbBusy = true
		m.desktopDo(p, func(ctx context.Context) func() {
			data, err := p.Client.Thumbnail(ctx, w)
			var img ui.ImageSource
			if err == nil {
				img, _ = ui.DecodeImage(data)
			}
			return func() {
				p.ThumbBusy = false
				if control.Status(err) == 410 {
					m.DesktopFinish(p, err.Error())
					return
				}
				if p.Thumbs == nil {
					p.Thumbs = map[string]ui.ImageSource{}
				}
				p.Thumbs[key] = img
				m.desktopLoadThumbs(p)
			}
		})
		return
	}
}

// desktopWindowGrid shows the full desktop, when offered, and the shareable
// windows as preview cards two to a row.
func (m *App) desktopWindowGrid(p *MobileDesktopPage) {
	var cards []func()
	if p.Pickable && !p.DisplaysAvailable {
		cards = append(cards, func() { m.desktopFullCard(p) })
	}
	for _, w := range p.Windows {
		cards = append(cards, func() { m.desktopWindowCard(p, w) })
	}
	for i := 0; i < len(cards); i += 2 {
		row := cards[i:min(i+2, len(cards))]
		ui.Row().Key(fmt.Sprintf("desktop-window-row-%d", i)).Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Start)).Children(func() {
			for _, card := range row {
				card()
			}
			if len(row) == 1 {
				ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
			}
		})
	}
}

func (m *App) desktopFullCard(p *MobileDesktopPage) {
	pal := m.Pal
	card := m.phoneCard().Style(style.Direction(style.Vertical), style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(6), style.Padding(8), style.Background(pal.surface), style.Radius(12)).Label(tr("Full desktop"))
	card.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.AspectRatio(1.6), style.Radius(8), style.Background(pal.Bg), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			widgets.Icon("device-desktop", 32, pal.muted)
		})
		ui.Text(tr("Full desktop")).Style(style.FontSize(m.Font(14)), style.FontWeight(600), style.LineHeight(1.3), style.MaxLines(2))
	})
	card.OnClick(func() {
		defer m.Refresh()
		m.desktopSelectFull(p)
	})
}

func (m *App) desktopWindowCard(p *MobileDesktopPage, w desktop.Window) {
	pal := m.Pal
	key := desktopWindowKey(w)
	img, loaded := p.Thumbs[key]
	title := textutil.FirstNonEmpty(w.Title, w.App, tr("Untitled window"))
	card := m.phoneCard().Style(style.Direction(style.Vertical), style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(6), style.Padding(8), style.Background(pal.surface), style.Radius(12))
	card.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.AspectRatio(1.6), style.Radius(8), style.Overflow(style.Clip), style.Background(pal.Bg), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			switch {
			case img != nil:
				ui.Image(func() ui.ImageSource { return img }).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
			case !loaded && p.Pickable:
				ui.Spinner()
			default:
				ui.Text(textutil.FirstNonEmpty(w.App, tr("Window"))).Style(style.FontSize(m.Font(12)), style.TextColor(pal.muted), style.MaxLines(1))
			}
		})
		ui.Text(title).Style(style.FontSize(m.Font(14)), style.FontWeight(600), style.LineHeight(1.3), style.MaxLines(2))
		if w.Title != "" && w.App != "" {
			ui.Text(w.App).Style(style.FontSize(m.Font(12)), style.TextColor(pal.muted), style.MaxLines(1))
		}
	})
	card.OnClick(func() {
		defer m.Refresh()
		m.desktopSelect(p, w)
	})
}

type desktopTap struct {
	At   DesktopPoint
	when time.Time
}

const DesktopTapDuration = 450 * time.Millisecond

// markTap remembers where a queued click or drag landed for its ripple.
func (p *MobileDesktopPage) markTap(in desktop.Input, now time.Time) {
	switch in.Kind {
	case "click", "doubleClick", "rightClick", "dragStart", "dragEnd":
		p.Taps = append(p.ActiveTaps(now), desktopTap{DesktopPoint{in.X, in.Y}, now})
	case "drag":
		p.Taps = append(p.ActiveTaps(now), desktopTap{DesktopPoint{in.X, in.Y}, now}, desktopTap{DesktopPoint{in.ToX, in.ToY}, now})
	default:
		return
	}
	if n := len(p.Taps); n > 4 {
		p.Taps = p.Taps[n-4:]
	}
}

func (p *MobileDesktopPage) ActiveTaps(now time.Time) []desktopTap {
	keep := p.Taps[:0]
	for _, tap := range p.Taps {
		if now.Sub(tap.when) < DesktopTapDuration {
			keep = append(keep, tap)
		}
	}
	p.Taps = keep
	return keep
}
