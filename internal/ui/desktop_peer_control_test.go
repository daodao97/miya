package desktopui

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/remote"
	"miya/internal/widgets"
)

func testPeerJPEG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 320; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type peerTestRig struct {
	t      *testing.T
	p      *peerDesktop
	tt     *ui.Tester
	mu     sync.Mutex
	queued []func()
	notify chan struct{}
}

func newPeerTestRig(t *testing.T, p *peerDesktop) *peerTestRig {
	t.Helper()
	rig := &peerTestRig{
		t:      t,
		p:      p,
		notify: make(chan struct{}, 32),
	}
	p.updateFn = func(fn func()) {
		rig.mu.Lock()
		rig.queued = append(rig.queued, fn)
		rig.mu.Unlock()
		select {
		case rig.notify <- struct{}{}:
		default:
		}
	}
	t.Cleanup(func() { p.end("") })
	return rig
}

func (r *peerTestRig) drain() {
	for {
		r.mu.Lock()
		if len(r.queued) == 0 {
			r.mu.Unlock()
			return
		}
		batch := r.queued
		r.queued = nil
		r.mu.Unlock()
		for _, fn := range batch {
			fn()
		}
		r.tt.Frame()
	}
}

func (r *peerTestRig) waitFor(desc string, cond func() bool) {
	r.t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		r.drain()
		if cond() {
			return
		}
		select {
		case <-r.notify:
		case <-deadline.C:
			r.t.Fatalf("timed out waiting for %s (busy=%v live=%v picker=%q status=%q frameError=%q image=%v)",
				desc, r.p.busy, r.p.live, r.p.picker, r.p.status, r.p.frameError, r.p.image != nil)
		}
	}
}

func startPeerControlServer(t *testing.T, srv *control.Server) (*control.Client, chan struct{}, func()) {
	t.Helper()
	httpSrv := httptest.NewServer(srv)
	t.Cleanup(httpSrv.Close)
	dial := func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", httpSrv.Listener.Addr().String())
	}
	done := make(chan struct{})
	leaseCtx, leaseCancel := context.WithCancel(context.Background())
	token, err := srv.OpenWindow(leaseCtx, &desktop.Window{})
	if err != nil {
		t.Fatal(err)
	}
	srv.AllowPick(token)
	client := control.NewClient(dial, token)
	closeLease := func() {
		leaseCancel()
		select {
		case <-done:
		default:
			close(done)
		}
	}
	t.Cleanup(closeLease)
	return client, done, closeLease
}

func TestPeerDesktopConnectTransitionsFromConnectingToLive(t *testing.T) {
	frame := testPeerJPEG(t, color.RGBA{R: 34, G: 112, B: 224, A: 255})
	displays := []desktop.Display{{ID: 1, UUID: "disp-main", Name: "Built-in Retina", Width: 1512, Height: 982, Main: true}}
	var captures atomic.Int32
	srv := &control.Server{Native: control.Native{
		Authorize: func() error { return nil },
		Displays:  func() ([]desktop.Display, error) { return displays, nil },
		Windows:   func() ([]desktop.Window, error) { return []desktop.Window{{ID: 7, PID: 42, App: "Safari", Title: "Docs"}}, nil },
		Apps:      func() ([]desktop.Application, error) { return []desktop.Application{{ID: "com.apple.Safari", Name: "Safari", BundleID: "com.apple.Safari"}}, nil },
		OpenApp:   func(context.Context, string) error { return nil },
		Capture:   func() ([]byte, error) { return frame, nil },
		CaptureDisplay: func(desktop.Display) ([]byte, error) {
			captures.Add(1)
			return frame, nil
		},
		CaptureFrame: func(_ context.Context, _ *desktop.Display, _ *desktop.Window, _ desktop.FrameOptions) ([]byte, error) {
			captures.Add(1)
			return frame, nil
		},
		Input:        func(desktop.Input) error { return nil },
		InputDisplay: func(desktop.Display, desktop.Input) error { return nil },
		InputWindow:  func(desktop.Window, desktop.Input) error { return nil },
	}}

	releaseOpen := make(chan struct{})
	p := &peerDesktop{name: "mbp-home"}
	rig := newPeerTestRig(t, p)
	p.openPairedFn = func(ctx context.Context, _ *remote.Conn) (*control.Client, <-chan struct{}, error) {
		select {
		case <-releaseOpen:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
		client, done, _ := startPeerControlServer(t, srv)
		return client, done, nil
	}

	// Mirror openPeerDesktop: connect starts before the window's first mount.
	p.connect()
	rig.tt = ui.NewTester(p.view, 1120, 750)
	rig.tt.Frame()

	if !rig.tt.HasText(tr("Connecting to Mac")) {
		t.Fatalf("expected initial connecting status %q", tr("Connecting to Mac"))
	}
	if _, ok := rig.tt.Find(tr("Full desktop")); ok {
		t.Fatal("toolbar controls appeared before connection completed")
	}

	// Unblock OpenPaired and verify the view leaves "Connecting to Mac" and renders a live frame.
	close(releaseOpen)
	rig.waitFor("live stream frame", func() bool {
		return p.live && !p.busy && p.image != nil && captures.Load() > 0
	})
	if rig.tt.HasText(tr("Connecting to Mac")) {
		t.Fatal("window stayed stuck on Connecting to Mac after live frame arrived")
	}
	if !rig.tt.HasText("Built-in Retina") {
		t.Fatal("toolbar did not update to selected display name")
	}
	if _, ok := rig.tt.Find(tr("Full desktop")); !ok {
		t.Fatal("toolbar Full desktop button missing after connect")
	}
	if _, ok := rig.tt.Find(tr("Windows")); !ok {
		t.Fatal("toolbar Windows button missing after connect")
	}
	if _, ok := rig.tt.Find(tr("Apps")); !ok {
		t.Fatal("toolbar Apps button missing after connect")
	}
	if _, ok := rig.tt.Find(tr("Remote desktop")); !ok {
		t.Fatal("live viewport missing after connect")
	}
}

func TestPeerDesktopConnectFailureShowsErrorAndReconnects(t *testing.T) {
	frame := testPeerJPEG(t, color.RGBA{R: 48, G: 164, B: 96, A: 255})
	displays := []desktop.Display{{ID: 1, UUID: "disp-1", Name: "Studio Display", Width: 2560, Height: 1440, Main: true}}
	srv := &control.Server{Native: control.Native{
		Authorize:      func() error { return nil },
		Displays:       func() ([]desktop.Display, error) { return displays, nil },
		Capture:        func() ([]byte, error) { return frame, nil },
		CaptureDisplay: func(desktop.Display) ([]byte, error) { return frame, nil },
		Input:          func(desktop.Input) error { return nil },
		InputDisplay:   func(desktop.Display, desktop.Input) error { return nil },
	}}

	var attempt atomic.Int32
	p := &peerDesktop{name: "mbp-home"}
	rig := newPeerTestRig(t, p)
	p.openPairedFn = func(ctx context.Context, _ *remote.Conn) (*control.Client, <-chan struct{}, error) {
		if attempt.Add(1) == 1 {
			return nil, nil, context.DeadlineExceeded
		}
		client, done, _ := startPeerControlServer(t, srv)
		return client, done, nil
	}

	p.connect()
	rig.tt = ui.NewTester(p.view, 1120, 750)
	rig.tt.Frame()

	rig.waitFor("timeout error state", func() bool {
		return !p.busy && p.status == tr("Remote desktop is not responding. Try again.")
	})
	if !rig.tt.HasText(tr("Remote desktop is not responding. Try again.")) {
		t.Fatalf("expected timeout status text, got status=%q", p.status)
	}
	if err := rig.tt.Click(tr("Reconnect")); err != nil {
		t.Fatalf("clicking Reconnect failed: %v", err)
	}
	rig.waitFor("reconnected live frame", func() bool {
		return p.live && !p.busy && p.image != nil
	})
	if !rig.tt.HasText("Studio Display") {
		t.Fatal("toolbar did not update after reconnect")
	}
}

func TestPeerDesktopPickerSearchUnlockAndDisconnect(t *testing.T) {
	frame := testPeerJPEG(t, color.RGBA{R: 70, G: 90, B: 130, A: 255})
	displays := []desktop.Display{
		{ID: 1, UUID: "disp-1", Name: "Built-in", Width: 1512, Height: 982, Main: true},
		{ID: 2, UUID: "disp-2", Name: "Studio Display", Width: 2560, Height: 1440},
	}
	apps := []desktop.Application{
		{ID: "com.apple.Safari", Name: "Safari", BundleID: "com.apple.Safari"},
		{ID: "com.apple.Terminal", Name: "Terminal", BundleID: "com.apple.Terminal"},
	}
	var locked atomic.Bool
	srv := &control.Server{Native: control.Native{
		Authorize:      func() error { return nil },
		Displays:       func() ([]desktop.Display, error) { return displays, nil },
		Windows:        func() ([]desktop.Window, error) { return nil, nil },
		Apps:           func() ([]desktop.Application, error) { return apps, nil },
		OpenApp:        func(context.Context, string) error { return nil },
		Capture:        func() ([]byte, error) { return frame, nil },
		CaptureDisplay: func(desktop.Display) ([]byte, error) { return frame, nil },
		Input:          func(desktop.Input) error { return nil },
		InputDisplay:   func(desktop.Display, desktop.Input) error { return nil },
		Locked:         func() (bool, error) { return locked.Load(), nil },
	}}

	var closeLease func()
	p := &peerDesktop{name: "mbp-home"}
	rig := newPeerTestRig(t, p)
	p.openPairedFn = func(ctx context.Context, _ *remote.Conn) (*control.Client, <-chan struct{}, error) {
		client, done, closer := startPeerControlServer(t, srv)
		closeLease = closer
		return client, done, nil
	}

	p.connect()
	rig.tt = ui.NewTester(p.view, 1120, 750)
	rig.tt.Frame()

	// Multiple displays should open the display picker without a Back button.
	rig.waitFor("display picker", func() bool {
		return !p.busy && p.picker == "displays"
	})
	if _, ok := rig.tt.Find(tr("Back")); ok {
		t.Fatal("Back button should not be shown before any target is live")
	}
	studioLabel := "Desktop 2 · Studio Display · 2560 × 1440"
	if err := rig.tt.Click(studioLabel); err != nil {
		t.Fatalf("selecting display failed: %v", err)
	}
	rig.waitFor("live frame after display pick", func() bool {
		return p.live && !p.busy && p.image != nil
	})

	// Open Apps picker and verify live search filtering and Back resuming live view.
	if err := rig.tt.Click(tr("Apps")); err != nil {
		t.Fatalf("opening Apps picker failed: %v", err)
	}
	rig.waitFor("apps picker", func() bool {
		return !p.busy && p.picker == "apps"
	})
	if _, ok := rig.tt.Find("Safari"); !ok {
		t.Fatal("Safari missing from apps picker")
	}
	if _, ok := rig.tt.Find("Terminal"); !ok {
		t.Fatal("Terminal missing from apps picker")
	}
	if err := rig.tt.Click(tr("Search apps")); err != nil {
		t.Fatalf("focusing Search apps failed: %v", err)
	}
	rig.tt.Type("term")
	rig.tt.Frame()
	if _, ok := rig.tt.Find("Safari"); ok {
		t.Fatal("Search apps did not filter out Safari")
	}
	if _, ok := rig.tt.Find("Terminal"); !ok {
		t.Fatal("Search apps filtered out matching Terminal")
	}
	if err := rig.tt.Click(tr("Back")); err != nil {
		t.Fatalf("clicking Back failed: %v", err)
	}
	rig.waitFor("live view restored after Back", func() bool {
		return p.live && p.picker == "" && p.image != nil
	})

	// Lock screen updates UI reactively and enables Unlock as password is typed.
	locked.Store(true)
	rig.waitFor("locked screen", func() bool {
		return p.locked && p.image == nil
	})
	if !rig.tt.HasText(tr("Mac is locked")) {
		t.Fatal("locked screen text did not render")
	}
	if _, ok := rig.tt.Find(tr("Mac login password")); !ok {
		t.Fatal("unlock password input did not render")
	}
	if err := rig.tt.Click(tr("Mac login password")); err != nil {
		t.Fatalf("focusing password input failed: %v", err)
	}
	rig.tt.Type("secret")
	rig.tt.Frame()
	if got := p.currentPassword(); got != "secret" {
		t.Fatalf("password signal did not update: %q", got)
	}

	// Lease disconnect should end the session cleanly and show Reconnect.
	closeLease()
	rig.waitFor("disconnected state", func() bool {
		return !p.live && !p.busy && p.status == tr("Connection lost. Reconnect to retry.")
	})
	if _, ok := rig.tt.Find(tr("Reconnect")); !ok {
		t.Fatal("Reconnect button missing after disconnect")
	}
}

func TestPeerDesktopStreamFallbackStartsPolling(t *testing.T) {
	frame := testPeerJPEG(t, color.RGBA{R: 180, G: 80, B: 60, A: 255})
	displays := []desktop.Display{{ID: 1, UUID: "disp-1", Name: "Main", Width: 1280, Height: 720, Main: true}}
	var httpFrames atomic.Int32
	srv := &control.Server{Native: control.Native{
		Authorize:      func() error { return nil },
		Displays:       func() ([]desktop.Display, error) { return displays, nil },
		Capture:        func() ([]byte, error) { return frame, nil },
		CaptureDisplay: func(desktop.Display) ([]byte, error) { httpFrames.Add(1); return frame, nil },
		CaptureFrame:   func(context.Context, *desktop.Display, *desktop.Window, desktop.FrameOptions) ([]byte, error) { httpFrames.Add(1); return frame, nil },
		Input:          func(desktop.Input) error { return nil },
		InputDisplay:   func(desktop.Display, desktop.Input) error { return nil },
	}}
	// Reject WebSocket /stream upgrades so startStreaming fails and must fall back to HTTP polling.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == control.Prefix+"/stream" {
			http.Error(w, "stream unavailable", http.StatusServiceUnavailable)
			return
		}
		srv.ServeHTTP(w, r)
	})
	httpSrv := httptest.NewServer(handler)
	t.Cleanup(httpSrv.Close)
	dial := func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", httpSrv.Listener.Addr().String())
	}

	p := &peerDesktop{name: "mbp-home"}
	rig := newPeerTestRig(t, p)
	p.openPairedFn = func(ctx context.Context, _ *remote.Conn) (*control.Client, <-chan struct{}, error) {
		token, err := srv.OpenWindow(ctx, &desktop.Window{})
		if err != nil {
			return nil, nil, err
		}
		srv.AllowPick(token)
		return control.NewClient(dial, token), nil, nil
	}

	p.connect()
	rig.tt = ui.NewTester(p.view, 1120, 750)
	rig.tt.Frame()

	rig.waitFor("HTTP polling fallback frame", func() bool {
		return p.live && !p.session.FrameStream && p.image != nil && httpFrames.Load() > 0
	})
}

// MIYA_SNAPSHOT=/tmp/miya-snap go test ./internal/ui -run TestPeerDesktopSnapshots
func TestPeerDesktopSnapshots(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	img, err := ui.DecodeImage(testPeerJPEG(t, color.RGBA{R: 38, G: 96, B: 184, A: 255}))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		setup func() *peerDesktop
	}{
		{
			name: "live",
			setup: func() *peerDesktop {
				return &peerDesktop{
					name:    "mbp-home",
					target:  "Built-in Retina",
					client:  &control.Client{},
					session: control.Session{Pick: true, Displays: true, Apps: true, Privacy: true},
					live:    true,
					image:   img,
				}
			},
		},
		{
			name: "picker",
			setup: func() *peerDesktop {
				return &peerDesktop{
					name:    "mbp-home",
					client:  &control.Client{},
					session: control.Session{Pick: true, Displays: true, Apps: true, Privacy: true},
					picker:  "displays",
					displays: []desktop.Display{
						{ID: 1, UUID: "d1", Name: "Built-in Retina", Width: 1512, Height: 982, Main: true},
						{ID: 2, UUID: "d2", Name: "Studio Display", Width: 2560, Height: 1440},
					},
				}
			},
		},
		{
			name: "locked",
			setup: func() *peerDesktop {
				return &peerDesktop{
					name:    "mbp-home",
					target:  "Built-in Retina",
					client:  &control.Client{},
					session: control.Session{Pick: true, Displays: true, Apps: true, Privacy: true},
					live:    true,
					locked:  true,
				}
			},
		},
		{
			name: "error",
			setup: func() *peerDesktop {
				return &peerDesktop{
					name:   "mbp-home",
					status: errors.New(tr("Remote desktop is not responding. Try again.")).Error(),
				}
			},
		},
	}
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		widgets.ApplyDesktopPalette(dark)
		for _, tc := range cases {
			p := tc.setup()
			p.app = &App{Appearance: mode}
			tt := ui.NewTester(p.view, 960, 620)
			tt.Frame()
			out := filepath.Join(dir, "peer-desktop-"+tc.name+"-"+mode+".png")
			f, err := os.Create(out)
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				f.Close()
				t.Fatal(err)
			}
			f.Close()
		}
	}
}
