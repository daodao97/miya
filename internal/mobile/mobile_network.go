package mobile

import (
	"context"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"miya/internal/remote"
)

// pathProbeTimeout bounds the wait for an older desktop's next ping frame
// after a network path change or foreground return. The desktop pings every
// 15 seconds, so a live tunnel answers in time.
const pathProbeTimeout = 20 * time.Second

// foregroundProbeTimeout bounds an active Op:"ping" round-trip against
// desktops that advertise PingReply in hello. A live connection replies in
// milliseconds (or ~1-3s on 1000ms-RTT weak links); a dead socket triggers a
// silent reconnect within 4.5 seconds instead of waiting 45 seconds.
var foregroundProbeTimeout = 4500 * time.Millisecond

// lanUpgradeInterval is how often a phone connected over Tailcat quietly
// probes whether the desktop's LAN direct route has become reachable again.
var lanUpgradeInterval = 60 * time.Second

// mobileNetworkPath is the last network path the phone saw.
type mobileNetworkPath struct {
	known  bool
	online bool
	iface  string
}

// mobileRouteState tracks learned LAN addresses and route preference safely
// between the UI thread and the background connection loop.
type mobileRouteState struct {
	mu            sync.Mutex
	lanAddrs      []string
	preferTailcat bool
	cellular      bool
}

func (r *mobileRouteState) reset(lanAddrs []string, preferTailcat bool) {
	r.mu.Lock()
	r.lanAddrs = append([]string(nil), lanAddrs...)
	r.preferTailcat = preferTailcat
	r.mu.Unlock()
}

func (r *mobileRouteState) setLANAddrs(lanAddrs []string) {
	r.mu.Lock()
	r.lanAddrs = append([]string(nil), lanAddrs...)
	r.mu.Unlock()
}

func (r *mobileRouteState) recordConnected(transport string, lanAddrs []string) {
	r.mu.Lock()
	if len(lanAddrs) > 0 {
		r.lanAddrs = append([]string(nil), lanAddrs...)
	}
	switch transport {
	case "lan":
		r.preferTailcat = false
	case "tailcat":
		r.preferTailcat = true
	}
	r.mu.Unlock()
}

func (r *mobileRouteState) setPreferTailcat(prefer bool) {
	r.mu.Lock()
	r.preferTailcat = prefer
	r.mu.Unlock()
}

func (r *mobileRouteState) setCellular(cellular bool) {
	r.mu.Lock()
	r.cellular = cellular
	r.mu.Unlock()
}

func (r *mobileRouteState) options() remote.ConnectOptions {
	r.mu.Lock()
	defer r.mu.Unlock()
	return remote.ConnectOptions{
		LANAddrs:      append([]string(nil), r.lanAddrs...),
		PreferTailcat: r.preferTailcat || r.cellular,
	}
}

func (r *mobileRouteState) lanCandidates() ([]string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lanAddrs...), r.cellular
}

// watchNetwork follows the system network path, falling back to the plain
// online state where detailed paths are unsupported. Call on the main thread
// after the app is ready.
func (m *App) watchNetwork() {
	if _, err := mygo.Network.OnPathChanged(func(s mygo.NetworkPathStatus) {
		if s.Known {
			m.NetworkPathChanged(s.Online, s.Interface)
		}
	}); err == nil {
		return
	}
	s := mygo.Network.Status()
	m.NetworkPathChanged(s.Online, "")
	mygo.Network.OnChanged(func(s mygo.NetworkStatus) { m.NetworkPathChanged(s.Online, "") })
}

// NetworkPathChanged runs on the main thread. The first report only records
// the path. Afterwards, coming online or moving to another interface either
// retries a waiting connection at once, or probes the live one instead of
// tearing it down.
func (m *App) NetworkPathChanged(online bool, iface string) {
	prev := m.net
	m.net = mobileNetworkPath{known: true, online: online, iface: iface}
	m.route.setCellular(iface == "cellular")
	if !prev.known || !online || prev.online == online && prev.iface == iface {
		return
	}
	remote.NetworkChanged()
	if iface != "" && iface != "cellular" {
		m.route.setPreferTailcat(false)
	}
	if m.Cancel == nil {
		return // Not connecting: backgrounded, or no desktop paired.
	}
	if !m.Connected {
		m.retryNow()
		return
	}
	if m.Conn != nil {
		m.probeConnection()
		if iface != "cellular" {
			m.maybeProbeLAN()
		}
	}
}

// probeConnection checks a kept connection immediately after returning to the
// foreground or switching networks. Desktops that support PingReply answer an
// Op:"ping" within milliseconds, letting a dead socket fail over in ~2.5s.
func (m *App) probeConnection() {
	conn := m.Conn
	if conn == nil {
		return
	}
	timeout := pathProbeTimeout
	if m.pingReply {
		timeout = foregroundProbeTimeout
	}
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	if !m.pingReply {
		return
	}
	ackSeq := m.lastRecvSeq
	go func() {
		if err := conn.Send(remote.Request{Op: "ping", AckSeq: ackSeq}); err != nil {
			conn.Close()
		}
	}()
}

// maybeProbeLAN quietly checks whether the desktop is now reachable on LAN
// while connected over Tailcat (for example after returning home to Wi-Fi).
// When reachable, it closes the Tailcat stream so the immediate silent
// reconnect upgrades seamlessly to LAN direct.
func (m *App) maybeProbeLAN() {
	conn := m.Conn
	if conn == nil || conn.Transport() != "tailcat" || m.Link == "" || m.lanProbeCancel != nil {
		return
	}
	lanAddrs, cellular := m.route.lanCandidates()
	if cellular || len(lanAddrs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	m.lanProbeCancel = cancel
	gen, link := m.Generation, m.Link
	go func() {
		defer cancel()
		_, ok := remote.ProbeLAN(ctx, link, lanAddrs)
		m.onMain(gen, func() {
			m.lanProbeCancel = nil
			if !ok || m.Conn != conn || !m.Connected {
				return
			}
			m.route.setPreferTailcat(false)
			go conn.Close()
		})
	}()
}

func (m *App) cancelLANProbe() {
	if m.lanProbeCancel != nil {
		m.lanProbeCancel()
		m.lanProbeCancel = nil
	}
}

// startLANUpgradeWatch periodically checks for LAN reachability while a
// Tailcat connection stays open in the foreground, mirroring OrZen's
// tryEarlierRoutes cadence. It stops as soon as conn closes.
func (m *App) startLANUpgradeWatch(gen int, conn *remote.Conn) {
	if conn == nil || conn.Transport() != "tailcat" {
		return
	}
	interval := lanUpgradeInterval
	if interval <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-conn.Context().Done():
				return
			case <-ticker.C:
				m.onMain(gen, func() {
					if !m.background && m.Connected && m.Conn == conn {
						m.maybeProbeLAN()
					}
				})
			}
		}
	}()
}

// retryNow ends the running connection's reconnect wait, reporting whether
// a reconnect is under way.
func (m *App) retryNow() bool {
	if m.Cancel == nil || m.Connected || m.Wake == nil {
		return false
	}
	select {
	case m.Wake <- struct{}{}:
	default: // A wake is already pending.
	}
	return true
}

// disconnectedSendError explains a send without a connection, retrying at
// once when a desktop is paired: the user wants it now, not after backoff.
func (m *App) disconnectedSendError() string {
	if m.retryNow() {
		return tr("Not connected to desktop. Reconnecting…")
	}
	return tr("Not connected to desktop")
}

func (m *App) clearDisconnectedSendError() {
	switch m.SendErr {
	case tr("Not connected to desktop"), tr("Not connected to desktop. Reconnecting…"):
		m.SendErr = ""
	}
}
