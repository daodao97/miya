package server

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"miya/internal/icloudsync"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
)

// Host is what Pairing needs from the controller that answers phones.
type Host interface {
	// Serve answers one phone connection until it ends.
	Serve(ctx context.Context, conn *remote.Conn)
	// Files serves the project files phones browse.
	Files() http.Handler
	// Dispatch runs f on the controller's thread.
	Dispatch(f func())
	// RunOnMain runs f on the UI thread; Invalidate draws a new frame.
	RunOnMain(f func())
	Invalidate()
}

// Pairing owns the desktop's bridge to phones: its link, QR code and the
// phones connected. Its fields belong to the main thread.
type Pairing struct {
	host Host
	// Service and Terminal are set by desktop and persistent background
	// services to serve windows and terminals over the paired bridge and retry
	// a failed start. Persistent deployments also set SaveLink, which returns
	// where it saved their pairing link.
	Service      func(ctx context.Context, conn *remote.Conn)
	Terminal     func(ctx context.Context, conn *remote.Conn)
	SaveLink     func(link string) (path string, err error)
	AgentService func(context.Context, *remote.Conn)

	full, agents pairingEndpoint
	tracker      *ConnectionTracker
}

// Each grant has a separate listener, lifetime, preference and identity.
// All changes to these fields are serialized on the host's main thread.
type pairingEndpoint struct {
	bridge        *remote.Bridge
	link, message string
	peers         int
	busy, enabled bool
	generation    int
	cancel        context.CancelFunc
}

func NewPairing(host Host) *Pairing {
	p := &Pairing{host: host}
	p.tracker = NewConnectionTracker(connectionHistoryPath(), func() {
		if host != nil {
			host.RunOnMain(host.Invalidate)
		}
	})
	return p
}

func (p *Pairing) trackHandler(scope, defaultKind string, fn func(context.Context, *remote.Conn)) func(context.Context, *remote.Conn) {
	if fn == nil {
		return nil
	}
	return func(ctx context.Context, conn *remote.Conn) {
		_, done := p.tracker.Track(conn, scope, defaultKind)
		defer done()
		fn(ctx, conn)
	}
}

func (e *pairingEndpoint) detach() *remote.Bridge {
	e.generation++
	if e.cancel != nil {
		e.cancel()
	}
	b := e.bridge
	*e = pairingEndpoint{generation: e.generation}
	return b
}

// Close leaves the two saved preferences intact.
func (p *Pairing) Close() {
	for _, e := range []*pairingEndpoint{&p.full, &p.agents} {
		if b := e.detach(); b != nil {
			b.Close()
		}
	}
}

func (p *Pairing) Start() { p.start(&p.full) }
func (p *Pairing) Stop()  { p.stop(&p.full) }
func (p *Pairing) Reset() { p.reset(&p.full) }

func (p *Pairing) start(e *pairingEndpoint) {
	agentOnly := e == &p.agents
	if e.bridge != nil || e.busy || (agentOnly && p.AgentService == nil) {
		return
	}
	dir := Dir()
	if dir == "" {
		e.message = "Unable to determine data directory"
		return
	}
	if err := persistEnabled(agentOnly, true); err != nil {
		e.message = "Unable to save connection settings"
		return
	}
	e.enabled, e.busy, e.message = true, true, ""
	e.generation++
	gen, host := e.generation, p.host
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	e.cancel = cancel
	go func() {
		defer cancel()
		var b *remote.Bridge
		var err error
		if agentOnly {
			b, err = remote.StartAgentBridge(ctx, dir, p.trackHandler("agent", "agent", p.AgentService))
		} else {
			b, err = p.startFull(ctx, dir, gen)
		}
		host.RunOnMain(func() {
			if e.generation != gen {
				if b != nil {
					go b.Close()
				}
				return
			}
			e.busy, e.cancel = false, nil
			if err != nil {
				e.message = "Unable to enable mobile connections: " + err.Error()
				if agentOnly {
					e.message = "Unable to start agent sharing"
				}
				if agentOnly || p.Service != nil {
					log.Printf("miya: Tailcat startup failed: %v; retrying", err)
					time.AfterFunc(5*time.Second, func() {
						host.Dispatch(func() {
							if e.enabled && e.generation == gen {
								p.start(e)
							}
						})
					})
				}
			} else {
				e.bridge, e.link = b, b.Link()
				if !agentOnly {
					p.publishFull(b)
				}
			}
			host.Invalidate()
		})
	}()
}

func (p *Pairing) startFull(ctx context.Context, dir string, gen int) (*remote.Bridge, error) {
	host := p.host
	options := remote.Options{
		StateDir: dir,
		Serve:    p.trackHandler("workspace", "phone", host.Serve),
		Files:    host.Files(),
		OnPeers: func(n int) {
			host.RunOnMain(func() {
				if p.full.generation == gen {
					p.full.peers = n
					host.Invalidate()
				}
			})
		},
	}
	if p.Service != nil {
		options.Service = p.trackHandler("workspace", "desktop", p.Service)
		options.Terminal = p.Terminal
	}
	if udpHost, ok := host.(interface{ ServeUDP(net.Conn) }); ok {
		options.DesktopUDP = udpHost.ServeUDP
	}
	if fileHost, ok := host.(interface{ AllowRemoteFile(string) bool }); ok {
		options.AllowRemoteFile = fileHost.AllowRemoteFile
	}
	return remote.Start(ctx, options)
}

func (p *Pairing) publishFull(b *remote.Bridge) {
	link := b.Link()
	hostName, _ := os.Hostname()
	lanAddrs := b.LANAddrs()
	go func() {
		if err := icloudsync.PublishDesktop(link, strings.TrimSuffix(hostName, ".local"), lanAddrs); err != nil && !errors.Is(err, icloudsync.ErrUnavailable) {
			log.Printf("miya: iCloud Keychain publish: %v", err)
		}
	}()
	if p.Service != nil && p.SaveLink != nil {
		if path, err := p.SaveLink(link); err != nil {
			p.full.message = err.Error()
			log.Printf("miya: cannot save pairing link: %v", err)
		} else {
			log.Printf("miya: Tailcat ready; pairing link saved in %s", path)
		}
	}
}

// Stop keeps the identity. Only reset revokes a previously shared code.
func (p *Pairing) stop(e *pairingEndpoint) {
	if b := e.detach(); b != nil {
		go b.Close()
	}
	if err := persistEnabled(e == &p.agents, false); err != nil {
		e.message = "Unable to save connection settings"
	}
}

func (p *Pairing) reset(e *pairingEndpoint) {
	if e.busy || e.bridge == nil {
		return
	}
	dir, agentOnly := Dir(), e == &p.agents
	if dir == "" {
		return
	}
	if agentOnly {
		dir = remote.AgentStateDir(dir)
	}
	oldLink := e.link
	b := e.detach()
	e.busy, e.enabled = true, true
	gen, host := e.generation, p.host
	go func() {
		b.Close()
		if !agentOnly && oldLink != "" {
			if oldID, err := workspaces.IDFromLink(oldLink); err == nil {
				if err := icloudsync.RetireDesktop(oldID); err != nil && !errors.Is(err, icloudsync.ErrUnavailable) {
					log.Printf("miya: iCloud Keychain retire: %v", err)
				}
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		err := remote.ForgetIdentity(ctx, dir)
		host.RunOnMain(func() {
			if gen != e.generation {
				return
			}
			e.busy = false
			if err != nil {
				e.message = "Unable to reset connection: " + err.Error()
			} else {
				p.start(e)
			}
			host.Invalidate()
		})
	}()
}

func (p *Pairing) Status() svcproto.PhoneStatus {
	if p == nil {
		return svcproto.PhoneStatus{}
	}
	e, a := &p.full, &p.agents
	active, history := p.tracker.Snapshot()
	return svcproto.PhoneStatus{
		Enabled: e.enabled, Busy: e.busy, Link: e.link, Peers: e.peers, Message: e.message,
		AgentSharingSupported: p.AgentService != nil, AgentEnabled: a.enabled, AgentBusy: a.busy,
		AgentLink: a.link, AgentMessage: a.message,
		ActiveConnections: active, ConnectionHistory: history,
	}
}

func (p *Pairing) Connected() bool     { return p != nil && p.full.peers > 0 }
func (p *Pairing) SharingAgents() bool { return p != nil && p.agents.enabled }

func (p *Pairing) Do(action string) {
	if p == nil {
		return
	}
	if strings.HasPrefix(action, "disconnect:") {
		p.tracker.Disconnect(strings.TrimPrefix(action, "disconnect:"))
		return
	}
	if action == "clear-history" {
		p.tracker.ClearHistory()
		return
	}
	e := &p.full
	if strings.HasPrefix(action, "agent-") {
		if p.AgentService == nil {
			return
		}
		e, action = &p.agents, strings.TrimPrefix(action, "agent-")
	}
	switch action {
	case "start":
		p.start(e)
	case "stop":
		p.stop(e)
	case "reset":
		p.reset(e)
	}
}
