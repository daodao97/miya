package mobile

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tailscale/tailcat"

	"miya/internal/chat/model"
	"miya/internal/icloudsync"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/service/workspaces"
	"miya/internal/uiruntime"
)

func testMobileLink(t *testing.T) string {
	t.Helper()
	id := tailcat.NewPrivateKey()
	id.Public.RegionID = 1
	return remote.Link(id.Public.Addr())
}

func runMainPump(t *testing.T) (chan func(), func(time.Duration, func() bool) bool) {
	t.Helper()
	t.Cleanup(icloudsync.SetBackend(nil))
	posts := make(chan func(), 128)
	old := uiruntime.RunOnMain
	uiruntime.RunOnMain = func(f func()) { posts <- f }
	t.Cleanup(func() { uiruntime.RunOnMain = old })
	wait := func(timeout time.Duration, cond func() bool) bool {
		deadline := time.After(timeout)
		for !cond() {
			select {
			case f := <-posts:
				f()
			case <-deadline:
				return cond()
			}
		}
		return true
	}
	return posts, wait
}

func TestBackgroundKeepsConnectionAndForegroundProbesAlive(t *testing.T) {
	_, wait := runMainPump(t)
	m := NewMobileApp()
	m.Loaded, m.DataDir = true, t.TempDir()
	link := testMobileLink(t)

	var dials atomic.Int32
	pingSeen := make(chan struct{}, 2)
	var serverWG sync.WaitGroup
	var connMu sync.Mutex
	var dialedConns []*remote.Conn
	m.DialDesktop = func(ctx context.Context, _ string) (*remote.Conn, error) {
		dials.Add(1)
		clientSide, serverSide := net.Pipe()
		sc := remote.NewPipeConn(serverSide)
		serverWG.Add(1)
		go func() {
			defer serverWG.Done()
			defer sc.Close()
			_ = sc.Send(remote.Frame{
				Type:      "hello",
				Version:   remote.ProtocolVersion,
				Host:      "office-mac",
				PingReply: true,
				LANAddrs:  []string{"192.168.1.50:43210"},
			})
			_ = sc.CompressSends()
			for {
				var r remote.Request
				if sc.Receive(&r) != nil {
					return
				}
				if r.Op == "ping" {
					pingSeen <- struct{}{}
					if sc.Send(remote.Frame{Type: "ping"}) != nil {
						return
					}
				}
			}
		}()
		rc := remote.NewPipeConn(clientSide)
		connMu.Lock()
		dialedConns = append(dialedConns, rc)
		connMu.Unlock()
		return rc, nil
	}
	t.Cleanup(func() {
		m.Disconnect()
		connMu.Lock()
		for _, c := range dialedConns {
			_ = c.Close()
		}
		connMu.Unlock()
		serverWG.Wait()
		m.FlushCache(true)
		wait(time.Second, func() bool { return !m.icloudSyncing })
		time.Sleep(50 * time.Millisecond)
	})

	m.Connect(link)
	if !wait(2*time.Second, func() bool { return m.Connected && m.pingReply }) {
		t.Fatalf("did not connect: connected=%v pingReply=%v", m.Connected, m.pingReply)
	}
	if got := m.Desktops.LANAddrsFor(link); len(got) != 1 || got[0] != "192.168.1.50:43210" {
		t.Fatalf("did not learn LANAddrs from hello: %v", got)
	}
	origConn := m.Conn

	// Backgrounding must keep the paired connection alive.
	m.enterBackground(false)
	if !m.Connected || m.Conn != origConn || m.Cancel == nil {
		t.Fatal("enterBackground tore down the paired connection")
	}

	// Returning to foreground probes with Op:ping and reuses the same connection.
	m.enterForeground()
	select {
	case <-pingSeen:
	case <-time.After(2 * time.Second):
		t.Fatal("enterForeground did not send an Op:ping liveness probe")
	}
	time.Sleep(50 * time.Millisecond)
	if !m.Connected || m.Conn != origConn || dials.Load() != 1 {
		t.Fatalf("foreground probe unexpectedly reconnected: connected=%v same=%v dials=%d", m.Connected, m.Conn == origConn, dials.Load())
	}
}

func TestForegroundProbeDetectsDeadSocketAndSilentlyReconnects(t *testing.T) {
	_, wait := runMainPump(t)
	oldTimeout := foregroundProbeTimeout
	foregroundProbeTimeout = 80 * time.Millisecond
	t.Cleanup(func() { foregroundProbeTimeout = oldTimeout })

	m := NewMobileApp()
	m.Loaded, m.DataDir = true, t.TempDir()
	m.State = phoneproto.State{Projects: []model.ProjectSnapshot{{Name: "proj", Path: "/p"}}}
	link := testMobileLink(t)

	var dials atomic.Int32
	dialed := make(chan int32, 4)
	var serverWG sync.WaitGroup
	var connMu sync.Mutex
	var dialedConns []*remote.Conn
	m.DialDesktop = func(ctx context.Context, _ string) (*remote.Conn, error) {
		n := dials.Add(1)
		dialed <- n
		clientSide, serverSide := net.Pipe()
		sc := remote.NewPipeConn(serverSide)
		serverWG.Add(1)
		go func() {
			defer serverWG.Done()
			defer sc.Close()
			_ = sc.Send(remote.Frame{
				Type:      "hello",
				Version:   remote.ProtocolVersion,
				Host:      "home-mac",
				PingReply: true,
			})
			_ = sc.CompressSends()
			// On connection #1, ignore Op:ping to simulate a half-open socket
			// killed by iOS while suspended. On #2, stay healthy.
			for {
				var r remote.Request
				if sc.Receive(&r) != nil {
					return
				}
				if n >= 2 && r.Op == "ping" {
					_ = sc.Send(remote.Frame{Type: "ping"})
				}
			}
		}()
		rc := remote.NewPipeConn(clientSide)
		connMu.Lock()
		dialedConns = append(dialedConns, rc)
		connMu.Unlock()
		return rc, nil
	}
	t.Cleanup(func() {
		m.Disconnect()
		connMu.Lock()
		for _, c := range dialedConns {
			_ = c.Close()
		}
		connMu.Unlock()
		serverWG.Wait()
		m.FlushCache(true)
		wait(time.Second, func() bool { return !m.icloudSyncing })
		time.Sleep(50 * time.Millisecond)
	})

	m.Connect(link)
	if !wait(2*time.Second, func() bool { return m.Connected }) {
		t.Fatal("initial connect failed")
	}
	<-dialed // consume #1
	firstConn := m.Conn

	m.enterBackground(false)
	started := time.Now()
	m.enterForeground()

	// Dead socket must fail the 80ms probe and reconnect immediately without
	// waiting for the 1s exponential backoff.
	select {
	case n := <-dialed:
		if n != 2 {
			t.Fatalf("dial #%d, want #2", n)
		}
		if elapsed := time.Since(started); elapsed >= 700*time.Millisecond {
			t.Fatalf("silent reconnect took %v, expected immediate retry after 80ms probe", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dead socket did not trigger fast reconnect after foreground probe")
	}
	if !wait(2*time.Second, func() bool { return m.Connected && m.Conn != nil && m.Conn != firstConn && dials.Load() == 2 }) {
		t.Fatal("silent reconnect did not recover")
	}
	if m.offline || !m.RetryAt.IsZero() {
		t.Fatalf("silent reconnect marked app offline: offline=%v retryAt=%v", m.offline, m.RetryAt)
	}
}

func TestHeaderConnectionLineSilentUntilFirstFailure(t *testing.T) {
	m := NewMobileApp()
	m.Loaded = true
	m.Host = "studio-mac"
	m.State = phoneproto.State{Projects: []model.ProjectSnapshot{{Name: "proj", Path: "/p"}}}
	m.Cancel = func() {}
	m.Connected = false
	m.Status = tr("Connecting to desktop…")

	// Initial connect / first silent reconnect hides flicker in the header
	// while Settings (ConnectionLine) still reports the truthful state.
	if got := m.HeaderConnectionLine(); got != "" {
		t.Fatalf("HeaderConnectionLine during silent reconnect = %q, want empty", got)
	}
	if got := m.ConnectionLine(); got != tr("Connecting to desktop…") {
		t.Fatalf("ConnectionLine = %q, want %q", got, tr("Connecting to desktop…"))
	}

	// After a dial failure, both header and Settings report offline state.
	m.offline = true
	m.RetryAt = time.Now().Add(2 * time.Second)
	m.Status = "Disconnected. Retrying in 2 seconds."
	if got := m.HeaderConnectionLine(); got != m.Status {
		t.Fatalf("HeaderConnectionLine after failure = %q, want %q", got, m.Status)
	}

	// Manual disconnect also surfaces in the header.
	m.Disconnect()
	if got := m.HeaderConnectionLine(); got != tr("Disconnected") {
		t.Fatalf("HeaderConnectionLine after Disconnect = %q, want Disconnected", got)
	}
}

func TestICloudSyncAutoDiscoversAndRetiresDesktops(t *testing.T) {
	_, wait := runMainPump(t)
	m := NewMobileApp()
	m.DataDir = t.TempDir()
	dialed := make(chan string, 4)
	m.DialDesktop = func(ctx context.Context, raw string) (*remote.Conn, error) {
		dialed <- raw
		<-ctx.Done()
		return nil, ctx.Err()
	}
	t.Cleanup(func() {
		m.Disconnect()
		m.FlushCache(true)
		wait(time.Second, func() bool { return !m.icloudSyncing })
		time.Sleep(30 * time.Millisecond)
	})

	link1 := testMobileLink(t)
	id1, _ := workspaces.IDFromLink(link1)
	link2 := testMobileLink(t)
	id2, _ := workspaces.IDFromLink(link2)

	// Brand-new phone with empty local Keychain discovers Mac via iCloud Keychain
	// and connects automatically with its .local + IP LAN routes.
	synced := icloudsync.Registry{
		Version: 1,
		Items: []icloudsync.Desktop{
			{
				ID:        id1,
				Name:      "MacBook-Pro",
				Link:      link1,
				LANAddrs:  []string{"MacBook-Pro.local:42430", "192.168.1.20:42430"},
				UpdatedAt: 1000,
			},
		},
	}
	m.finishLoadWithSynced(MobileDesktops{Version: 1}, synced, "push-id", m.DataDir, nil)
	if m.Link != link1 {
		t.Fatalf("auto-discovery did not connect to synced desktop: link=%q", m.Link)
	}
	if got := m.Desktops.LANAddrsFor(link1); len(got) != 2 || got[0] != "MacBook-Pro.local:42430" {
		t.Fatalf("synced LANAddrs not preserved: %v", got)
	}
	select {
	case got := <-dialed:
		if got != link1 {
			t.Fatalf("dialed %q, want %q", got, link1)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("auto-discovered desktop was not dialed")
	}

	// Resetting QR on Mac retires id1 and publishes id2; applying the updated
	// registry seamlessly switches to id2 without manual re-pairing.
	m.applySyncedDesktops(icloudsync.Registry{
		Version: 1,
		Items: []icloudsync.Desktop{
			{ID: id1, UpdatedAt: 2000, RemovedAt: 2000},
			{ID: id2, Name: "MacBook-Pro", Link: link2, LANAddrs: []string{"MacBook-Pro.local:42430"}, UpdatedAt: 2001},
		},
	})
	if !wait(time.Second, func() bool { return m.Link == link2 }) {
		t.Fatalf("did not switch from retired desktop to replacement: link=%q", m.Link)
	}
	if _, exists := m.Desktops.find(id1); exists {
		t.Fatal("retired desktop remained in Desktops")
	}
}
