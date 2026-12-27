package client

import (
	"context"
	"sync"
	"time"

	"miya/internal/remote"
)

const pathProbeTimeout = 20 * time.Second

var foregroundProbeTimeout = 4500 * time.Millisecond
var lanUpgradeInterval = 60 * time.Second

type mobileNetworkPath struct {
	known  bool
	online bool
	iface  string
}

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

func (m *Client) NetworkPathChanged(online bool, iface string) {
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

func (m *Client) probeConnection() {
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

func (m *Client) maybeProbeLAN() {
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

func (m *Client) cancelLANProbe() {
	if m.lanProbeCancel != nil {
		m.lanProbeCancel()
		m.lanProbeCancel = nil
	}
}

func (m *Client) startLANUpgradeWatch(gen int, conn *remote.Conn) {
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

func (m *Client) retryNow() bool {
	if m.Cancel == nil || m.Connected || m.Wake == nil {
		return false
	}
	select {
	case m.Wake <- struct{}{}:
	default: // A wake is already pending.
	}
	return true
}

func (m *Client) disconnectedSendError() string {
	if m.retryNow() {
		return tr("Not connected to desktop. Reconnecting…")
	}
	return tr("Not connected to desktop")
}

func (m *Client) clearDisconnectedSendError() {
	switch m.SendErr {
	case tr("Not connected to desktop"), tr("Not connected to desktop. Reconnecting…"):
		m.SendErr = ""
	}
}
