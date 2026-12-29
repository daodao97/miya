package remote

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
)

// Options configures the desktop side.
type Options struct {
	// Service and Terminal are optional desktop-client streams. They are
	// private Tailcat ports, protected by the same pairing capability.
	Service  func(context.Context, *Conn)
	Terminal func(context.Context, *Conn)
	// DesktopUDP accepts authenticated, encrypted datagram flows (on
	// DesktopUDPPort over Tailcat and AES-256-GCM UDP over LAN) for low-latency
	// remote desktop media and input.
	DesktopUDP func(net.Conn)
	// CustomDERP overrides the saved or auto-picked DERP region while preserving
	// the desktop's WireGuard identity. When nil, Start checks LoadCustomDERP.
	CustomDERP *tailcfg.DERPRegion
	// Files serves ordinary HTTP over the same private overlay on FilesPort.
	Files http.Handler
	// AllowRemoteFile authorizes canonical desktop file paths requested via
	// RemoteFileEndpoint. Requests fail closed when nil or returning false.
	AllowRemoteFile func(string) bool
	// StateDir persists the identity and relay, keeping the QR code stable
	// across restarts. Empty uses an ephemeral identity.
	StateDir string
	// Serve runs on its own goroutine for each phone and owns the connection
	// until it returns. ctx ends when the bridge closes.
	Serve func(ctx context.Context, conn *Conn)
	// OnPeers reports the number of connected phones. It must not block.
	OnPeers func(int)
}

// Bridge serves the desktop to phones over its Tailcat overlay and, when
// reachable on the same local network, over a mutually authenticated TLS 1.3
// LAN listener bound to the same pairing capability.
type Bridge struct {
	attachments   attachmentHub
	server        *tailcat.Server
	listener      net.Listener
	listeners     []net.Listener
	lanListener   net.Listener
	lanUDP        *lanUDPHub
	filesTailcat  net.Listener
	filesMux      *muxListener
	files         *http.Server
	lock          *os.File
	regionChanged bool
	agentOnly     bool
	ctx           context.Context
	cancel        context.CancelFunc
	options       Options

	mu     sync.Mutex
	conns  map[*Conn]bool
	closed bool
}

func Start(ctx context.Context, options Options) (*Bridge, error) {
	return startBridge(ctx, options, false)
}

func AgentStateDir(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "agent-only")
}

// StartAgentBridge shares only the relay configuration with the desktop.
// Its distinct, independently revocable identity never serves a workspace,
// phone, terminal, file, desktop media or LAN listener.
func StartAgentBridge(ctx context.Context, dir string, serve func(context.Context, *Conn)) (*Bridge, error) {
	if serve == nil {
		return nil, fmt.Errorf("missing agent service")
	}
	return startBridge(ctx, Options{StateDir: dir, Service: serve}, true)
}

func startBridge(ctx context.Context, options Options, agentOnly bool) (*Bridge, error) {
	b := &Bridge{
		attachments: attachmentHub{allowRemoteFile: options.AllowRemoteFile},
		conns:       map[*Conn]bool{},
		options:     options,
		agentOnly:   agentOnly,
	}
	b.server = &tailcat.Server{
		Logf: quiet,
		OnUDP: func(port uint16) func(tailcat.ConnPacketConn) {
			if agentOnly {
				return nil
			}
			switch port {
			case EchoPort:
				return serveEchoUDP
			case DesktopUDPPort:
				if b.options.DesktopUDP != nil {
					return func(pc tailcat.ConnPacketConn) {
						b.options.DesktopUDP(pc)
					}
				}
			}
			return nil
		},
	}
	customRegion := options.CustomDERP
	if customRegion == nil {
		var derr error
		customRegion, derr = LoadCustomDERP(options.StateDir)
		if derr != nil {
			return nil, derr
		}
	}
	if agentOnly {
		options.StateDir = AgentStateDir(options.StateDir)
	}
	if options.StateDir != "" {
		identity, lock, err := loadIdentity(ctx, options.StateDir)
		if err != nil {
			return nil, err
		}
		b.lock = lock
		b.server.Key, b.server.PresharedKey, b.server.Region = identity.Key, identity.PresharedKey, identity.Region
		if customRegion != nil {
			if identity.Region != nil && !sameDERPRegion(identity.Region, customRegion) {
				b.regionChanged = true
			}
			b.server.Region = customRegion
		} else if identity.Region != nil && identity.Region.RegionID == customDERPRegionID {
			// Custom DERP was cleared: let tailcat re-pick the closest public DERP.
			b.server.Region = nil
			b.regionChanged = true
		}
	} else if customRegion != nil {
		b.server.Region = customRegion
	}
	port := Port
	if agentOnly {
		port = ServicePort
	}
	ln, err := b.server.Listen(ctx, "tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		b.server.Close()
		releaseIdentity(b.lock)
		return nil, err
	}
	b.listener = ln
	b.ctx, b.cancel = context.WithCancel(context.Background())
	if options.StateDir != "" {
		if err := saveIdentity(options.StateDir, b.server); err != nil {
			b.Close()
			return nil, err
		}
	}
	if agentOnly {
		go b.acceptStream(ln, options.Service, false)
		return b, nil
	}
	for _, stream := range []struct {
		port  uint16
		serve func(context.Context, *Conn)
	}{{ServicePort, options.Service}, {TerminalPort, options.Terminal}} {
		if stream.serve == nil {
			continue
		}
		listener, err := b.server.Listen(ctx, "tcp", fmt.Sprintf(":%d", stream.port))
		if err != nil {
			b.Close()
			return nil, err
		}
		b.listeners = append(b.listeners, listener)
		go b.acceptStream(listener, stream.serve, false)
	}
	{
		files, err := b.server.Listen(ctx, "tcp", fmt.Sprintf(":%d", FilesPort))
		if err != nil {
			b.Close()
			return nil, err
		}
		b.filesTailcat = files
		b.filesMux = newMuxListener(files.Addr())
		go b.filesMux.forward(files)
		b.files = &http.Server{Handler: b.attachments.handler(options.Files), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 32 << 10}
		go b.files.Serve(b.filesMux)
	}
	b.startLAN()
	go b.attachments.reap(b.ctx)
	go b.acceptStream(b.listener, b.options.Serve, true)
	return b, nil
}

// serveEchoUDP reflects full-size UDP datagrams so Tailcat clients can detect
// lossy direct paths (such as transparent proxies that pass small disco pings
// but drop full WireGuard payloads) and switch to DERP relay.
func serveEchoUDP(c tailcat.ConnPacketConn) {
	defer c.Close()
	buf := make([]byte, tailcat.MaxUDPPayload)
	for {
		_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
		n, err := c.Read(buf)
		if err != nil {
			return
		}
		if _, err := c.Write(buf[:n]); err != nil {
			return
		}
	}
}

// Link is the miya:// link the QR code shows.
func (b *Bridge) Link() string {
	if b.agentOnly {
		return AgentLink(b.server.TailcatAddr())
	}
	return Link(b.server.TailcatAddr())
}

// RegionChanged reports whether this startup switched the saved DERP relay
// region while preserving the desktop's pairing keys.
func (b *Bridge) RegionChanged() bool { return b != nil && b.regionChanged }

// LANPort returns the local TCP port accepting authenticated LAN TLS
// connections, or 0 when the LAN listener is unavailable.
func (b *Bridge) LANPort() int {
	if b.lanListener == nil {
		return 0
	}
	if addr, ok := b.lanListener.Addr().(*net.TCPAddr); ok {
		return addr.Port
	}
	return 0
}

// LANAddrs returns the desktop's current private IPv4 LAN host:port addresses.
func (b *Bridge) LANAddrs() []string {
	return localLANAddrs(b.LANPort())
}

func (b *Bridge) startLAN() {
	serverPub, psk, err := lanCredentials(b.server.TailcatAddr())
	if err != nil {
		return
	}
	cert, err := generateLANCertificate()
	if err != nil {
		return
	}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", DefaultLANPort))
	if err != nil {
		ln, err = net.Listen("tcp", ":0")
	}
	if err != nil {
		return
	}
	b.lanListener = ln
	if b.options.DesktopUDP != nil {
		b.lanUDP = startLANUDPHub(b.LANPort(), b.options.DesktopUDP)
	}
	tlsCfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		MaxVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
	}
	go b.acceptLANLoop(ln, tlsCfg, serverPub, psk)
}

const maxConcurrentLANHandshakes = 64

func (b *Bridge) acceptLANLoop(ln net.Listener, tlsCfg *tls.Config, serverPub, psk []byte) {
	sem := make(chan struct{}, maxConcurrentLANHandshakes)
	for {
		raw, err := ln.Accept()
		if err != nil {
			return
		}
		select {
		case sem <- struct{}{}:
		default:
			raw.Close()
			continue
		}
		go func(c net.Conn) {
			nc, stream, extraEKM, err := func() (net.Conn, byte, []byte, error) {
				defer func() { <-sem }()
				if tc, ok := c.(*net.TCPConn); ok {
					_ = tc.SetNoDelay(true)
				}
				return acceptLANWithEKM(c, tlsCfg, serverPub, psk, lanUDPAuthLabel, 64)
			}()
			if err != nil {
				return
			}
			switch stream {
			case lanStreamPhone:
				b.handleConn(nc, b.options.Serve, true, "lan")
			case lanStreamFiles:
				if b.filesMux == nil || !b.filesMux.push(nc) {
					nc.Close()
				}
			case lanStreamService:
				if b.options.Service != nil {
					b.handleConn(nc, b.options.Service, false, "lan")
				} else {
					nc.Close()
				}
			case lanStreamTerminal:
				if b.options.Terminal != nil {
					b.handleConn(nc, b.options.Terminal, false, "lan")
				} else {
					nc.Close()
				}
			case lanStreamUDP:
				serveLANUDPBootstrap(nc, extraEKM, b.lanUDP)
			case lanStreamProbe:
				nc.Close()
			default:
				nc.Close()
			}
		}(raw)
	}
}

func (b *Bridge) acceptStream(listener net.Listener, serve func(context.Context, *Conn), attachments bool) {
	for {
		nc, err := listener.Accept()
		if err != nil {
			return
		}
		b.handleConn(nc, serve, attachments, "tailcat")
	}
}

func (b *Bridge) handleConn(nc net.Conn, serve func(context.Context, *Conn), attachments bool, transport string) {
	conn := newConn(nc, nil)
	conn.transport = transport
	conn.lanAddrs = b.LANAddrs
	conn.hasDesktopUDP = b.options.DesktopUDP != nil && (transport != "lan" || b.lanUDP != nil)
	if b.regionChanged {
		conn.updatedLink = b.Link()
	}
	if attachments {
		session, err := b.attachments.newSession()
		if err != nil {
			conn.Close()
			return
		}
		conn.localAttachments = session
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		conn.Close()
		return
	}
	b.conns[conn] = true
	n := len(b.conns)
	b.mu.Unlock()
	b.peers(n)
	go func() {
		defer func() {
			conn.Close()
			b.mu.Lock()
			delete(b.conns, conn)
			n := len(b.conns)
			closed := b.closed
			b.mu.Unlock()
			if !closed {
				b.peers(n)
			}
		}()
		if serve != nil {
			serve(b.ctx, conn)
		}
	}()
}

func (b *Bridge) peers(n int) {
	if b.options.OnPeers != nil {
		b.options.OnPeers(n)
	}
}

// Close disconnects every phone and stops serving. The saved identity stays.
func (b *Bridge) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	for c := range b.conns {
		c.Close()
	}
	b.mu.Unlock()
	if b.cancel != nil {
		b.cancel()
	}
	if b.lanListener != nil {
		b.lanListener.Close()
	}
	if b.lanUDP != nil {
		b.lanUDP.close()
	}
	if b.filesTailcat != nil {
		b.filesTailcat.Close()
	}
	if b.filesMux != nil {
		b.filesMux.Close()
	}
	if b.files != nil {
		b.files.Close()
	}
	if b.listener != nil {
		b.listener.Close()
	}
	for _, listener := range b.listeners {
		listener.Close()
	}
	// Keep the overlay alive long enough to deliver TCP FINs.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	b.server.DrainTCP(ctx)
	b.server.Close()
	releaseIdentity(b.lock)
}
