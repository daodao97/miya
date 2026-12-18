package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tailscale/tailcat"
)

const (
	// DefaultLANPort is the preferred TCP port for the desktop's authenticated
	// LAN TLS listener. Keeping a stable port lets paired phones reconnect over
	// LAN immediately across desktop restarts; if occupied (e.g. by an isolated
	// dev instance), the bridge falls back to an ephemeral port.
	DefaultLANPort  = 42430
	lanProtoVersion = byte(1)
	lanAuthLabel    = "miya-lan-auth-v1"
	lanAuthTimeout  = 2 * time.Second
	lanDialTimeout  = 1500 * time.Millisecond
	lanMaxAddrs     = 8
)

const (
	lanStreamPhone    byte = 1
	lanStreamFiles    byte = 2
	lanStreamService  byte = 3
	lanStreamTerminal byte = 4
	lanStreamProbe    byte = 5
	lanStreamUDP      byte = 6
)

func lanStreamForPort(port uint16) (byte, bool) {
	switch port {
	case Port:
		return lanStreamPhone, true
	case FilesPort:
		return lanStreamFiles, true
	case ServicePort:
		return lanStreamService, true
	case TerminalPort:
		return lanStreamTerminal, true
	default:
		return 0, false
	}
}

func generateLANCertificate() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "miya-lan"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

func lanHMAC(psk []byte, role string, ekm []byte, stream byte) []byte {
	mac := hmac.New(sha256.New, psk)
	mac.Write([]byte(role))
	mac.Write([]byte{0})
	mac.Write(ekm)
	mac.Write([]byte{stream})
	return mac.Sum(nil)
}

func lanCredentials(addr tailcat.Addr) (serverPub []byte, psk []byte, err error) {
	ci, err := tailcat.ParseAddr(addr)
	if err != nil || ci.PresharedKey.IsZero() {
		return nil, nil, errors.New("invalid Tailcat address")
	}
	pub := ci.ServerPublic.NodePublic.AppendTo(nil)
	keyCopy := make([]byte, len(ci.PresharedKey))
	copy(keyCopy, ci.PresharedKey[:])
	return pub, keyCopy, nil
}

// acceptLAN completes the TLS 1.3 handshake and channel-bound PSK mutual
// authentication for one inbound LAN connection.
func acceptLAN(raw net.Conn, cfg *tls.Config, serverPub, psk []byte) (net.Conn, byte, error) {
	conn, stream, _, err := acceptLANWithEKM(raw, cfg, serverPub, psk, "", 0)
	return conn, stream, err
}

func acceptLANWithEKM(raw net.Conn, cfg *tls.Config, serverPub, psk []byte, extraLabel string, extraLen int) (net.Conn, byte, []byte, error) {
	tc := tls.Server(raw, cfg)
	if err := tc.SetDeadline(time.Now().Add(lanAuthTimeout)); err != nil {
		tc.Close()
		return nil, 0, nil, err
	}
	if err := tc.Handshake(); err != nil {
		tc.Close()
		return nil, 0, nil, err
	}
	state := tc.ConnectionState()
	ekm, err := state.ExportKeyingMaterial(lanAuthLabel, serverPub, 32)
	if err != nil {
		tc.Close()
		return nil, 0, nil, err
	}
	var hdr [2 + sha256.Size]byte
	if _, err := io.ReadFull(tc, hdr[:]); err != nil {
		tc.Close()
		return nil, 0, nil, err
	}
	if hdr[0] != lanProtoVersion {
		tc.Close()
		return nil, 0, nil, errors.New("remote: unsupported LAN protocol version")
	}
	stream := hdr[1]
	expected := lanHMAC(psk, "client", ekm, stream)
	if !hmac.Equal(hdr[2:], expected) {
		tc.Close()
		return nil, 0, nil, errors.New("remote: LAN authentication failed")
	}
	reply := lanHMAC(psk, "server", ekm, stream)
	if _, err := tc.Write(reply); err != nil {
		tc.Close()
		return nil, 0, nil, err
	}
	var extraEKM []byte
	if extraLabel != "" && extraLen > 0 {
		extraEKM, err = state.ExportKeyingMaterial(extraLabel, serverPub, extraLen)
		if err != nil {
			tc.Close()
			return nil, 0, nil, err
		}
	}
	if err := tc.SetDeadline(time.Time{}); err != nil {
		tc.Close()
		return nil, 0, nil, err
	}
	return tc, stream, extraEKM, nil
}

// dialLANAddr dials one LAN host:port with TLS 1.3 and verifies the desktop's
// channel-bound PSK identity before returning the encrypted connection.
func dialLANAddr(ctx context.Context, hostPort string, serverPub, psk []byte, stream byte) (net.Conn, error) {
	conn, _, err := dialLANAddrWithEKM(ctx, hostPort, serverPub, psk, stream, "", 0)
	return conn, err
}

func dialLANAddrWithEKM(ctx context.Context, hostPort string, serverPub, psk []byte, stream byte, extraLabel string, extraLen int) (net.Conn, []byte, error) {
	d := net.Dialer{Timeout: lanDialTimeout}
	raw, err := d.DialContext(ctx, "tcp", hostPort)
	if err != nil {
		return nil, nil, err
	}
	if tc, ok := raw.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	// Self-signed cert; authenticity is proven by channel-bound HMAC over TLS 1.3 EKM.
	cfg := &tls.Config{
		MinVersion:         tls.VersionTLS13,
		MaxVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
	}
	tc := tls.Client(raw, cfg)
	deadline := time.Now().Add(lanAuthTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := tc.SetDeadline(deadline); err != nil {
		tc.Close()
		return nil, nil, err
	}
	if err := tc.HandshakeContext(ctx); err != nil {
		tc.Close()
		return nil, nil, err
	}
	state := tc.ConnectionState()
	ekm, err := state.ExportKeyingMaterial(lanAuthLabel, serverPub, 32)
	if err != nil {
		tc.Close()
		return nil, nil, err
	}
	var hdr [2 + sha256.Size]byte
	hdr[0] = lanProtoVersion
	hdr[1] = stream
	copy(hdr[2:], lanHMAC(psk, "client", ekm, stream))
	if _, err := tc.Write(hdr[:]); err != nil {
		tc.Close()
		return nil, nil, err
	}
	var reply [sha256.Size]byte
	if _, err := io.ReadFull(tc, reply[:]); err != nil {
		tc.Close()
		return nil, nil, err
	}
	expected := lanHMAC(psk, "server", ekm, stream)
	if !hmac.Equal(reply[:], expected) {
		tc.Close()
		return nil, nil, errors.New("remote: LAN peer identity mismatch")
	}
	var extraEKM []byte
	if extraLabel != "" && extraLen > 0 {
		extraEKM, err = state.ExportKeyingMaterial(extraLabel, serverPub, extraLen)
		if err != nil {
			tc.Close()
			return nil, nil, err
		}
	}
	if err := tc.SetDeadline(time.Time{}); err != nil {
		tc.Close()
		return nil, nil, err
	}
	return tc, extraEKM, nil
}

// dialLAN tries every candidate LAN address in parallel and returns the first
// authenticated connection along with the winning address.
func dialLAN(ctx context.Context, addr tailcat.Addr, addrs []string, port uint16) (net.Conn, string, error) {
	stream, ok := lanStreamForPort(port)
	if !ok {
		return nil, "", fmt.Errorf("remote: unsupported LAN port %d", port)
	}
	return dialLANStream(ctx, addr, addrs, stream)
}

// A probe closes the winning connection immediately. Other streams transfer
// ownership to the caller. Late connections are always closed.
func dialLANStream(ctx context.Context, addr tailcat.Addr, addrs []string, stream byte) (net.Conn, string, error) {
	clean := NormalizeLANAddrs(addrs)
	if len(clean) == 0 {
		return nil, "", errors.New("remote: no LAN addresses")
	}
	serverPub, psk, err := lanCredentials(addr)
	if err != nil {
		return nil, "", err
	}
	dctx, cancel := context.WithTimeout(ctx, lanDialTimeout+lanAuthTimeout)
	defer cancel()
	type result struct {
		conn net.Conn
		addr string
		err  error
	}
	results := make(chan result, len(clean))
	for _, hp := range clean {
		go func(target string) {
			nc, err := dialLANAddr(dctx, target, serverPub, psk, stream)
			results <- result{conn: nc, addr: target, err: err}
		}(hp)
	}
	var lastErr error
	for i := range clean {
		r := <-results
		if r.err == nil {
			if stream == lanStreamProbe {
				r.conn.Close()
				r.conn = nil
			}
			cancel()
			if remaining := len(clean) - 1 - i; remaining > 0 {
				go func(n int) {
					for range n {
						if extra := <-results; extra.conn != nil {
							extra.conn.Close()
						}
					}
				}(remaining)
			}
			return r.conn, r.addr, nil
		}
		lastErr = r.err
	}
	if lastErr == nil {
		lastErr = errors.New("remote: LAN unreachable")
	}
	return nil, "", lastErr
}

func dialLANConn(ctx context.Context, addr tailcat.Addr, addrs []string, port uint16) (*Conn, error) {
	nc, winner, err := dialLAN(ctx, addr, addrs, port)
	if err != nil {
		return nil, err
	}
	serverPub, psk, err := lanCredentials(addr)
	if err != nil {
		nc.Close()
		return nil, err
	}
	conn := newConn(nc, nil)
	conn.transport = "lan"
	conn.lanAddr = winner
	conn.dialPort = func(dctx context.Context, targetPort uint16) (net.Conn, error) {
		stream, ok := lanStreamForPort(targetPort)
		if !ok {
			return nil, fmt.Errorf("remote: unsupported LAN port %d", targetPort)
		}
		return dialLANAddr(dctx, winner, serverPub, psk, stream)
	}
	conn.dialUDP = func(dctx context.Context) (net.Conn, error) {
		return dialLANUDP(dctx, winner, serverPub, psk)
	}
	return conn, nil
}

func serveLANUDPBootstrap(nc net.Conn, ekm []byte, hub *lanUDPHub) {
	defer nc.Close()
	if hub == nil || len(ekm) < 64 {
		return
	}
	flowID, flow, err := hub.registerFlow(ekm)
	if err != nil {
		return
	}
	var boot [10]byte
	binary.BigEndian.PutUint16(boot[0:2], hub.port)
	binary.BigEndian.PutUint64(boot[2:10], flowID)
	_ = nc.SetWriteDeadline(time.Now().Add(lanAuthTimeout))
	if _, err := nc.Write(boot[:]); err != nil {
		_ = flow.Close()
		return
	}
	go hub.handler(flow)
}

// ProbeLAN checks whether the paired desktop is currently reachable on any of
// addrs using TLS 1.3 and mutual PSK authentication without starting a session.
func ProbeLAN(ctx context.Context, raw string, addrs []string) (string, bool) {
	addr, err := ParseLink(raw)
	if err != nil {
		return "", false
	}
	_, winner, err := dialLANStream(ctx, addr, addrs, lanStreamProbe)
	return winner, err == nil
}

// NormalizeLANAddrs validates and deduplicates host:port candidates for LAN direct
// dialing, keeping only valid private/loopback IPv4 literals or .local mDNS
// hostnames with a valid TCP port.
func NormalizeLANAddrs(addrs []string) []string {
	if len(addrs) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(addrs))
	out := make([]string, 0, min(len(addrs), lanMaxAddrs))
	for _, raw := range addrs {
		raw = strings.TrimSpace(raw)
		host, portStr, err := net.SplitHostPort(raw)
		if err != nil {
			continue
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 || port > 65535 {
			continue
		}
		var normalizedHost string
		if ip := net.ParseIP(host); ip != nil {
			if v4 := ip.To4(); v4 != nil {
				if !v4.IsPrivate() && !v4.IsLoopback() {
					continue
				}
				normalizedHost = v4.String()
			} else if ip.IsPrivate() || ip.IsLoopback() {
				// Accept IPv6 ULA (fc00::/7) and ::1 loopback while rejecting
				// public IPv6 and zone-bound fe80:: link-local literals.
				normalizedHost = ip.String()
			} else {
				continue
			}
		} else if mdns, ok := normalizeMDNSHost(host); ok {
			normalizedHost = mdns
		} else {
			continue
		}
		normalized := net.JoinHostPort(normalizedHost, strconv.Itoa(port))
		key := strings.ToLower(normalized)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, normalized)
		if len(out) >= lanMaxAddrs {
			break
		}
	}
	return out
}

// normalizeMDNSHost accepts a single-label .local mDNS hostname (e.g.
// "MacBook-Pro.local") and rejects public DNS names or malformed labels.
func normalizeMDNSHost(host string) (string, bool) {
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	lower := strings.ToLower(host)
	if !strings.HasSuffix(lower, ".local") {
		return "", false
	}
	label := host[:len(host)-len(".local")]
	if len(label) == 0 || len(label) > 63 || strings.Contains(label, ".") {
		return "", false
	}
	if !isAlphaNum(label[0]) || !isAlphaNum(label[len(label)-1]) {
		return "", false
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		if !isAlphaNum(c) && c != '-' {
			return "", false
		}
	}
	return label + ".local", true
}

func isAlphaNum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// localMDNSAddr returns "<hostname>.local:<port>" when the machine has a valid
// local hostname suitable for mDNS resolution on macOS/iOS/Linux.
func localMDNSAddr(hostnameFn func() (string, error), port int) string {
	if port <= 0 {
		return ""
	}
	name, err := hostnameFn()
	if err != nil {
		return ""
	}
	name = strings.TrimSuffix(strings.TrimSpace(name), ".")
	if name == "" || strings.EqualFold(name, "localhost") {
		return ""
	}
	if !strings.HasSuffix(strings.ToLower(name), ".local") {
		if strings.Contains(name, ".") {
			return ""
		}
		name += ".local"
	}
	mdns, ok := normalizeMDNSHost(name)
	if !ok {
		return ""
	}
	return net.JoinHostPort(mdns, strconv.Itoa(port))
}

// localLANAddrs returns "<hostname>.local:<port>" (for IP-change resilient
// mDNS discovery) followed by private IPv4 host:port addresses for active local
// interfaces (excluding loopback, VPN/tunnel, and virtual interfaces).
func localLANAddrs(port int) []string {
	if port <= 0 {
		return nil
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	type candidate struct {
		addr string
		rank int
	}
	seen := map[string]bool{}
	var list []candidate
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		if skipLANInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipNet.IP.To4()
			var ipStr string
			rankOffset := 0
			if v4 != nil && v4.IsPrivate() {
				ipStr = v4.String()
			} else if v4 == nil && ipNet.IP.IsPrivate() {
				ipStr = ipNet.IP.String()
				rankOffset = 1 // Prefer IPv4 after mDNS, then IPv6 ULA
			} else {
				continue
			}
			hp := net.JoinHostPort(ipStr, strconv.Itoa(port))
			if seen[hp] {
				continue
			}
			seen[hp] = true
			rank := lanInterfaceRank(iface.Name, ipNet.IP)*2 + rankOffset
			list = append(list, candidate{addr: hp, rank: rank})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].rank != list[j].rank {
			return list[i].rank < list[j].rank
		}
		return list[i].addr < list[j].addr
	})
	out := make([]string, 0, min(len(list)+1, lanMaxAddrs))
	if mdns := localMDNSAddr(osHostname, port); mdns != "" && len(list) > 0 {
		out = append(out, mdns)
	}
	for _, c := range list {
		if len(out) >= lanMaxAddrs {
			break
		}
		out = append(out, c.addr)
	}
	return out
}

var osHostname = os.Hostname

func skipLANInterface(name string) bool {
	lower := strings.ToLower(name)
	for _, prefix := range []string{"utun", "tun", "tap", "awdl", "llw", "anpi", "bridge", "docker", "br-", "veth", "vmnet", "vbox", "tailscale", "wg", "lo"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func lanInterfaceRank(name string, ip net.IP) int {
	lower := strings.ToLower(name)
	// Prefer primary macOS/Linux Wi-Fi and Ethernet interfaces.
	switch {
	case lower == "en0":
		return 0
	case strings.HasPrefix(lower, "en"), strings.HasPrefix(lower, "eth"), strings.HasPrefix(lower, "wl"):
		return 1
	default:
		return 2
	}
}

// muxListener feeds connections from multiple listeners (Tailcat + LAN) into a
// single net.Listener consumer such as http.Server.
type muxListener struct {
	addr   net.Addr
	conns  chan net.Conn
	done   chan struct{}
	once   sync.Once
	mu     sync.Mutex
	closed bool
}

func newMuxListener(addr net.Addr) *muxListener {
	return &muxListener{addr: addr, conns: make(chan net.Conn, 16), done: make(chan struct{})}
}

func (m *muxListener) push(c net.Conn) bool {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		c.Close()
		return false
	}
	m.mu.Unlock()
	select {
	case m.conns <- c:
		return true
	case <-m.done:
		c.Close()
		return false
	}
}

func (m *muxListener) forward(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		if !m.push(c) {
			return
		}
	}
}

func (m *muxListener) Accept() (net.Conn, error) {
	select {
	case c := <-m.conns:
		return c, nil
	case <-m.done:
		return nil, net.ErrClosed
	}
}

func (m *muxListener) Close() error {
	m.once.Do(func() {
		m.mu.Lock()
		m.closed = true
		m.mu.Unlock()
		close(m.done)
		for {
			select {
			case c := <-m.conns:
				c.Close()
			default:
				return
			}
		}
	})
	return nil
}

func (m *muxListener) Addr() net.Addr { return m.addr }
