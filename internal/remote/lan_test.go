package remote

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tailscale/tailcat"
)

func testPairLink(t *testing.T) (tailcat.Addr, string) {
	t.Helper()
	id := tailcat.NewPrivateKey()
	id.Public.RegionID = 1
	addr := id.Public.Addr()
	return addr, Link(addr)
}

func startTestLANServer(t *testing.T, addr tailcat.Addr, serve func(context.Context, *Conn), files http.Handler) (string, *atomic.Int32) {
	t.Helper()
	serverPub, psk, err := lanCredentials(addr)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := generateLANCertificate()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	mux := newMuxListener(ln.Addr())
	var srv *http.Server
	if files != nil {
		srv = &http.Server{Handler: files, ReadHeaderTimeout: 5 * time.Second}
		go srv.Serve(mux)
	}
	var sessions atomic.Int32
	tlsCfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		MaxVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
	}
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				nc, stream, err := acceptLAN(c, tlsCfg, serverPub, psk)
				if err != nil {
					return
				}
				switch stream {
				case lanStreamPhone:
					sessions.Add(1)
					conn := newConn(nc, nil)
					conn.transport = "lan"
					defer conn.Close()
					if serve != nil {
						serve(ctx, conn)
					}
				case lanStreamFiles:
					if !mux.push(nc) {
						nc.Close()
					}
				case lanStreamProbe:
					nc.Close()
				default:
					nc.Close()
				}
			}(raw)
		}
	}()
	t.Cleanup(func() {
		cancel()
		ln.Close()
		mux.Close()
		if srv != nil {
			srv.Close()
		}
	})
	return ln.Addr().String(), &sessions
}

func TestLANDirectAuthFilesAndProbe(t *testing.T) {
	addr, link := testPairLink(t)
	var tailcatCalls atomic.Int32
	oldDial := tailcatDialFn
	tailcatDialFn = func(context.Context, string, tailcat.Addr, uint16) (*Conn, error) {
		tailcatCalls.Add(1)
		return nil, errors.New("tailcat should not be called when LAN succeeds")
	}
	t.Cleanup(func() { tailcatDialFn = oldDial })

	lanAddr, sessions := startTestLANServer(t, addr, func(ctx context.Context, conn *Conn) {
		_ = conn.Send(Frame{Type: "hello", Version: ProtocolVersion, Host: "lan-mac", PingReply: true})
		var req Request
		if conn.Receive(&req) == nil && req.Op == "ping" {
			_ = conn.Send(Frame{Type: "ping"})
		}
		<-ctx.Done()
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "lan-files-ok")
	}))

	// ProbeLAN verifies reachability without spawning a phone session.
	winner, ok := ProbeLAN(context.Background(), link, []string{lanAddr})
	if !ok || winner != lanAddr {
		t.Fatalf("ProbeLAN = (%q, %v), want (%q, true)", winner, ok, lanAddr)
	}
	if sessions.Load() != 0 {
		t.Fatalf("ProbeLAN started %d phone sessions, want 0", sessions.Load())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := ConnectWithOptions(ctx, link, ConnectOptions{LANAddrs: []string{lanAddr}})
	if err != nil {
		t.Fatalf("ConnectWithOptions: %v", err)
	}
	defer conn.Close()
	if conn.Transport() != "lan" || conn.LANAddr() != lanAddr {
		t.Fatalf("transport=%q lanAddr=%q, want lan %q", conn.Transport(), conn.LANAddr(), lanAddr)
	}
	if tailcatCalls.Load() != 0 {
		t.Fatalf("tailcat was dialed %d times despite fast LAN success", tailcatCalls.Load())
	}

	var hello Frame
	if err := conn.Receive(&hello); err != nil || hello.Type != "hello" || !hello.PingReply {
		t.Fatalf("hello = %+v, err = %v", hello, err)
	}
	if err := conn.Send(Request{Op: "ping"}); err != nil {
		t.Fatalf("Send ping: %v", err)
	}
	var pong Frame
	if err := conn.Receive(&pong); err != nil || pong.Type != "ping" {
		t.Fatalf("pong = %+v, err = %v", pong, err)
	}

	// Sub-stream HTTP files also go directly over the authenticated LAN TLS listener.
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return conn.DialFiles(ctx)
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	res, err := client.Get("http://desktop/test")
	if err != nil {
		t.Fatalf("GET over LAN DialFiles: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(body) != "lan-files-ok" {
		t.Fatalf("files body = %q, want %q", body, "lan-files-ok")
	}
}

func TestLANRejectsWrongCredentials(t *testing.T) {
	serverAddr, _ := testPairLink(t)
	_, otherLink := testPairLink(t)
	lanAddr, sessions := startTestLANServer(t, serverAddr, func(ctx context.Context, conn *Conn) {
		_ = conn.Send(Frame{Type: "hello", Version: ProtocolVersion})
		<-ctx.Done()
	}, nil)

	if _, ok := ProbeLAN(context.Background(), otherLink, []string{lanAddr}); ok {
		t.Fatal("ProbeLAN accepted a server with different pairing credentials")
	}
	otherAddr, err := ParseLink(otherLink)
	if err != nil {
		t.Fatal(err)
	}
	if conn, err := dialLANConn(context.Background(), otherAddr, []string{lanAddr}, Port); err == nil {
		conn.Close()
		t.Fatal("dialLANConn connected with mismatched credentials")
	}
	if sessions.Load() != 0 {
		t.Fatalf("unauthorized peer opened %d sessions", sessions.Load())
	}
}

func TestConnectWithOptionsRouteRacing(t *testing.T) {
	addr, link := testPairLink(t)
	oldHeadStart := lanHeadStart
	lanHeadStart = 40 * time.Millisecond
	t.Cleanup(func() { lanHeadStart = oldHeadStart })

	t.Run("LANFailureFallsBackToTailcat", func(t *testing.T) {
		// Allocate and immediately close a local port so LAN dial fails fast.
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		closedAddr := ln.Addr().String()
		ln.Close()

		a, b := net.Pipe()
		t.Cleanup(func() { a.Close(); b.Close() })
		oldDial := tailcatDialFn
		tailcatDialFn = func(context.Context, string, tailcat.Addr, uint16) (*Conn, error) {
			c := newConn(a, nil)
			c.transport = "tailcat"
			return c, nil
		}
		t.Cleanup(func() { tailcatDialFn = oldDial })

		conn, err := ConnectWithOptions(context.Background(), link, ConnectOptions{LANAddrs: []string{closedAddr}})
		if err != nil {
			t.Fatalf("ConnectWithOptions fallback failed: %v", err)
		}
		defer conn.Close()
		if conn.Transport() != "tailcat" {
			t.Fatalf("transport = %q, want tailcat", conn.Transport())
		}
	})

	t.Run("PreferTailcatSkipsLAN", func(t *testing.T) {
		lanAddr, sessions := startTestLANServer(t, addr, nil, nil)
		a, b := net.Pipe()
		t.Cleanup(func() { a.Close(); b.Close() })
		oldDial := tailcatDialFn
		tailcatDialFn = func(context.Context, string, tailcat.Addr, uint16) (*Conn, error) {
			c := newConn(a, nil)
			c.transport = "tailcat"
			return c, nil
		}
		t.Cleanup(func() { tailcatDialFn = oldDial })

		conn, err := ConnectWithOptions(context.Background(), link, ConnectOptions{
			LANAddrs:      []string{lanAddr},
			PreferTailcat: true,
		})
		if err != nil {
			t.Fatalf("ConnectWithOptions PreferTailcat: %v", err)
		}
		defer conn.Close()
		if conn.Transport() != "tailcat" || sessions.Load() != 0 {
			t.Fatalf("PreferTailcat used transport=%q sessions=%d", conn.Transport(), sessions.Load())
		}
	})
}

func TestTunnelPoolReuseAndNetworkPrepCache(t *testing.T) {
	addr, link := testPairLink(t)
	CloseTunnels()
	t.Cleanup(CloseTunnels)

	var opened, closed atomic.Int32
	oldOpen, oldClose, oldTTL := tunnelPool.open, tunnelPool.closeFn, tunnelPool.idleTTL
	tunnelPool.open = func(a, s tailcat.Addr) *tunnel {
		opened.Add(1)
		return &tunnel{}
	}
	tunnelPool.closeFn = func(*tunnel) { closed.Add(1) }
	tunnelPool.idleTTL = time.Hour
	t.Cleanup(func() {
		CloseTunnels()
		tunnelPool.open, tunnelPool.closeFn, tunnelPool.idleTTL = oldOpen, oldClose, oldTTL
	})

	p1, reused := acquireTunnel(addr, addr)
	if reused || opened.Load() != 1 {
		t.Fatalf("first acquire reused=%v opened=%d", reused, opened.Load())
	}
	markTunnelWarm(p1)
	releaseTunnelRef(p1)
	if closed.Load() != 0 {
		t.Fatalf("warm tunnel closed immediately on release")
	}

	p2, reused := acquireTunnel(addr, addr)
	if !reused || p2 != p1 || opened.Load() != 1 {
		t.Fatalf("second acquire did not reuse warm tunnel: reused=%v same=%v opened=%d", reused, p2 == p1, opened.Load())
	}
	releaseTunnelRef(p2)

	// Explicit ReleaseTunnel evicts and closes the idle tunnel.
	ReleaseTunnel(link)
	if closed.Load() != 1 {
		t.Fatalf("ReleaseTunnel closed=%d, want 1", closed.Load())
	}

	// PrepareNetwork is cached within the same network epoch and re-runs after NetworkChanged.
	oldPrep := PrepareNetwork
	var prepCalls atomic.Int32
	PrepareNetwork = func(context.Context, string) error {
		prepCalls.Add(1)
		return nil
	}
	t.Cleanup(func() {
		PrepareNetwork = oldPrep
		invalidateNetworkPrep()
	})
	invalidateNetworkPrep()
	url := RelayURL(link)
	if err := prepareNetworkFor(context.Background(), url, false); err != nil {
		t.Fatal(err)
	}
	if err := prepareNetworkFor(context.Background(), url, false); err != nil {
		t.Fatal(err)
	}
	if prepCalls.Load() != 1 {
		t.Fatalf("prepareNetworkFor ran %d times in same epoch, want 1", prepCalls.Load())
	}
	NetworkChanged()
	if err := prepareNetworkFor(context.Background(), url, false); err != nil {
		t.Fatal(err)
	}
	if prepCalls.Load() != 2 {
		t.Fatalf("prepareNetworkFor ran %d times after NetworkChanged, want 2", prepCalls.Load())
	}
}

func TestNormalizeLANAddrsFiltersInvalidAndPublic(t *testing.T) {
	got := NormalizeLANAddrs([]string{
		"MacBook-Pro.local:42430",
		"macbook-pro.local:42430", // case-insensitive duplicate
		"bad.sub.local:42430",     // multi-label rejected
		"-bad.local:42430",        // invalid label rejected
		"192.168.1.20:8765",
		"192.168.1.20:8765", // duplicate
		"8.8.8.8:8765",      // public IP rejected
		"example.com:8765",  // hostname rejected
		"10.0.0.5:4243",
		"172.16.1.2:0", // invalid port
		"not-an-addr",
	})
	want := "MacBook-Pro.local:42430,192.168.1.20:8765,10.0.0.5:4243"
	if strings.Join(got, ",") != want {
		t.Fatalf("NormalizeLANAddrs = %v, want %s", got, want)
	}
}

func TestLocalMDNSAddr(t *testing.T) {
	cases := []struct {
		host string
		want string
	}{
		{"MacBook-Pro.local", "MacBook-Pro.local:42430"},
		{"MacBook-Pro", "MacBook-Pro.local:42430"},
		{"localhost", ""},
		{"server.example.com", ""},
		{"", ""},
	}
	for _, tc := range cases {
		got := localMDNSAddr(func() (string, error) { return tc.host, nil }, DefaultLANPort)
		if got != tc.want {
			t.Errorf("localMDNSAddr(%q) = %q, want %q", tc.host, got, tc.want)
		}
	}
}
