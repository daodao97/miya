package remote

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/types/key"

	"miya/internal/fsutil"
)

// A Tailcat server keeps every node key that ever reached it as a WireGuard
// peer. A fresh key per tunnel would grow that list with every connection, so
// each phone derives one stable key per desktop from a private secret, as
// Retty does.
var clientSecret atomic.Pointer[[]byte]

// SetClientSecret sets the private seed of this device's tunnel keys. Without
// one every tunnel uses an ephemeral key.
func SetClientSecret(secret []byte) {
	if len(secret) == 0 {
		clientSecret.Store(nil)
		return
	}
	secret = append([]byte(nil), secret...)
	clientSecret.Store(&secret)
}

func clientKey(addr tailcat.Addr, slot byte) key.NodePrivate {
	secret := clientSecret.Load()
	ci, err := tailcat.ParseAddr(addr)
	if secret == nil || err != nil {
		return key.NodePrivate{}
	}
	mac := hmac.New(sha256.New, *secret)
	mac.Write([]byte("miya tailcat client v1\x00"))
	mac.Write(ci.ServerPublic.NodePublic.AppendTo(nil))
	mac.Write([]byte{slot})
	raw := mac.Sum(nil)
	raw[0] &= 248
	raw[31] = raw[31]&127 | 64
	var k key.NodePrivate
	if k.UnmarshalText([]byte("privkey:"+hex.EncodeToString(raw))) != nil {
		return key.NodePrivate{}
	}
	return k
}

// The desktop trusts a key's last direct path for a few seconds after its
// last pong; a new tunnel under a key closed moments ago would wait out
// WireGuard's retry. Each desktop therefore gets a few key slots, and a
// tunnel takes the first one neither live nor closed within keyRest.
const keySlots = 4
const keyRest = 10 * time.Second

var keyed struct {
	sync.Mutex
	live   map[key.NodePublic]bool
	closed map[key.NodePublic]time.Time
	first  byte
	path   string
	saved  int
}

// SetKeySlotFile keeps the last claimed slot in path, so a process that iOS
// ended without closing its tunnels does not reuse a slot the desktop still
// routes to a dead socket.
func SetKeySlotFile(path string) {
	keyed.Lock()
	defer keyed.Unlock()
	keyed.path, keyed.first, keyed.saved = path, 0, -1
	if data, err := os.ReadFile(path); err == nil && len(data) == 1 && data[0] < keySlots {
		keyed.first, keyed.saved = (data[0]+1)%keySlots, int(data[0])
	}
}

func claimKey(addr tailcat.Addr) key.NodePrivate {
	keyed.Lock()
	defer keyed.Unlock()
	for i := range byte(keySlots) {
		slot := (keyed.first + i) % keySlots
		k := clientKey(addr, slot)
		if k.IsZero() {
			return k
		}
		pub := k.Public()
		if keyed.live[pub] || time.Since(keyed.closed[pub]) < keyRest {
			continue
		}
		if keyed.live == nil {
			keyed.live = make(map[key.NodePublic]bool)
		}
		keyed.live[pub] = true
		if keyed.path != "" && int(slot) != keyed.saved && fsutil.WritePrivateFile(keyed.path, []byte{slot}) == nil {
			keyed.saved = int(slot)
		}
		return k
	}
	return key.NodePrivate{}
}

type tunnel struct {
	client *tailcat.Client
	pub    key.NodePublic // zero for an ephemeral key
	used   atomic.Bool
	once   sync.Once
}

func openTunnel(addr, server tailcat.Addr) *tunnel {
	t := &tunnel{client: &tailcat.Client{Server: server, Logf: quiet}}
	if k := claimKey(addr); !k.IsZero() {
		t.client.Key, t.pub = k, k.Public()
	}
	return t
}

// close releases the tunnel's key at once, then drains and shuts it down in
// the background: the final FIN must leave before the userspace TCP stack
// stops.
func (t *tunnel) close() {
	t.once.Do(func() {
		if !t.pub.IsZero() {
			keyed.Lock()
			delete(keyed.live, t.pub)
			if keyed.closed == nil {
				keyed.closed = make(map[key.NodePublic]time.Time)
			}
			keyed.closed[t.pub] = time.Now()
			keyed.Unlock()
		}
		go func() {
			if t.used.Load() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				t.client.DrainTCP(ctx)
				cancel()
			}
			t.client.Close()
		}()
	})
}

const (
	// warmDialTimeout bounds dialing through a previously established Tailcat
	// tunnel so a dead userspace stack (e.g. after iOS suspension) fails fast
	// and is replaced by a fresh tunnel while tolerating 1s-RTT weak networks.
	warmDialTimeout = 6 * time.Second
	// tunnelIdleTTL closes unreferenced warm tunnels after prolonged disuse.
	tunnelIdleTTL = 10 * time.Minute
)

type pooledTunnel struct {
	t         *tunnel
	addr      tailcat.Addr
	server    tailcat.Addr
	refs      int
	warm      bool
	evicted   bool
	idleTimer *time.Timer
}

var tunnelPool struct {
	mu      sync.Mutex
	entries map[tailcat.Addr]*pooledTunnel
	idleTTL time.Duration
	open    func(addr, server tailcat.Addr) *tunnel
	closeFn func(*tunnel)
}

func tunnelPoolIdleTTL() time.Duration {
	if tunnelPool.idleTTL > 0 {
		return tunnelPool.idleTTL
	}
	return tunnelIdleTTL
}

func tunnelPoolOpen(addr, server tailcat.Addr) *tunnel {
	if tunnelPool.open != nil {
		return tunnelPool.open(addr, server)
	}
	return openTunnel(addr, server)
}

func tunnelPoolClose(t *tunnel) {
	if tunnelPool.closeFn != nil {
		tunnelPool.closeFn(t)
		return
	}
	t.close()
}

// acquireTunnel returns an existing warm tunnel for addr when one is available,
// or opens a new one and stores it in the pool. The caller holds one reference
// until releaseTunnelRef or evictAndReleaseTunnel is called.
func acquireTunnel(addr, server tailcat.Addr) (*pooledTunnel, bool) {
	tunnelPool.mu.Lock()
	defer tunnelPool.mu.Unlock()
	if p := tunnelPool.entries[addr]; p != nil && !p.evicted {
		if p.idleTimer != nil {
			p.idleTimer.Stop()
			p.idleTimer = nil
		}
		p.refs++
		return p, p.warm
	}
	if tunnelPool.entries == nil {
		tunnelPool.entries = map[tailcat.Addr]*pooledTunnel{}
	}
	p := &pooledTunnel{t: tunnelPoolOpen(addr, server), addr: addr, server: server, refs: 1}
	tunnelPool.entries[addr] = p
	return p, false
}

func markTunnelWarm(p *pooledTunnel) {
	tunnelPool.mu.Lock()
	p.warm = true
	tunnelPool.mu.Unlock()
}

func releaseTunnelRef(p *pooledTunnel) {
	if p == nil {
		return
	}
	tunnelPool.mu.Lock()
	if p.refs > 0 {
		p.refs--
	}
	if p.refs > 0 {
		tunnelPool.mu.Unlock()
		return
	}
	if p.evicted {
		tunnelPool.mu.Unlock()
		tunnelPoolClose(p.t)
		return
	}
	ttl := tunnelPoolIdleTTL()
	p.idleTimer = time.AfterFunc(ttl, func() {
		tunnelPool.mu.Lock()
		if p.refs > 0 || p.evicted {
			tunnelPool.mu.Unlock()
			return
		}
		if tunnelPool.entries[p.addr] == p {
			delete(tunnelPool.entries, p.addr)
		}
		p.evicted = true
		p.idleTimer = nil
		tunnelPool.mu.Unlock()
		tunnelPoolClose(p.t)
	})
	tunnelPool.mu.Unlock()
}

func evictAndReleaseTunnel(p *pooledTunnel) {
	if p == nil {
		return
	}
	tunnelPool.mu.Lock()
	if tunnelPool.entries[p.addr] == p {
		delete(tunnelPool.entries, p.addr)
	}
	p.evicted = true
	if p.idleTimer != nil {
		p.idleTimer.Stop()
		p.idleTimer = nil
	}
	if p.refs > 0 {
		p.refs--
	}
	closeNow := p.refs == 0
	tunnelPool.mu.Unlock()
	if closeNow {
		tunnelPoolClose(p.t)
	}
}

// ReleaseTunnel evicts and closes any cached Tailcat tunnel for raw. Use it on
// explicit disconnect, unpairing, or a user-requested forced reconnect.
func ReleaseTunnel(raw string) {
	addr, err := ParseLink(raw)
	if err != nil {
		return
	}
	tunnelPool.mu.Lock()
	p := tunnelPool.entries[addr]
	if p == nil {
		tunnelPool.mu.Unlock()
		return
	}
	delete(tunnelPool.entries, addr)
	p.evicted = true
	if p.idleTimer != nil {
		p.idleTimer.Stop()
		p.idleTimer = nil
	}
	closeNow := p.refs == 0
	tunnelPool.mu.Unlock()
	if closeNow {
		tunnelPoolClose(p.t)
	}
}

// CloseTunnels evicts and closes every cached Tailcat tunnel.
func CloseTunnels() {
	tunnelPool.mu.Lock()
	entries := tunnelPool.entries
	tunnelPool.entries = nil
	var toClose []*tunnel
	for _, p := range entries {
		p.evicted = true
		if p.idleTimer != nil {
			p.idleTimer.Stop()
			p.idleTimer = nil
		}
		if p.refs == 0 {
			toClose = append(toClose, p.t)
		}
	}
	tunnelPool.mu.Unlock()
	for _, t := range toClose {
		tunnelPoolClose(t)
	}
}

var netPrep struct {
	mu            sync.Mutex
	epoch         uint64
	preparedEpoch uint64
	preparedURL   string
}

// NetworkChanged informs the remote transport that the device moved to a
// different network path, so the next Tailcat connect re-warms iOS network
// routes and re-evaluates direct paths if a previous network forced relay.
func NetworkChanged() {
	netPrep.mu.Lock()
	netPrep.epoch++
	netPrep.mu.Unlock()
	clearAutoRelayedOnNetworkChange()
}

func invalidateNetworkPrep() {
	netPrep.mu.Lock()
	netPrep.preparedEpoch = 0
	netPrep.preparedURL = ""
	netPrep.mu.Unlock()
}

func prepareNetworkFor(ctx context.Context, rawURL string, force bool) error {
	if PrepareNetwork == nil {
		return nil
	}
	netPrep.mu.Lock()
	if netPrep.epoch == 0 {
		netPrep.epoch = 1
	}
	epoch := netPrep.epoch
	alreadyPrepared := !force && netPrep.preparedEpoch == epoch && netPrep.preparedURL == rawURL
	netPrep.mu.Unlock()
	if alreadyPrepared {
		return nil
	}
	if err := PrepareNetwork(ctx, rawURL); err != nil {
		return networkError(err)
	}
	netPrep.mu.Lock()
	if netPrep.epoch == epoch {
		netPrep.preparedEpoch = epoch
		netPrep.preparedURL = rawURL
	}
	netPrep.mu.Unlock()
	return nil
}
