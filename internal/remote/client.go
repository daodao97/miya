package remote

import (
	"context"
	"errors"
	"net"
	"runtime"
	"time"

	"github.com/tailscale/tailcat"
)

// PrepareNetwork, when set, brings up the app's network access through the
// system's own stack before the tunnel opens raw sockets: on iOS one request
// through Foundation raises the cellular-data and local-network prompts and
// the VPN and DNS64 routes. Desktops and servers leave it nil. The phone
// sets it; failures that have a kind come back as *PrepareError.
var PrepareNetwork func(ctx context.Context, rawURL string) error

// PrepareError reports why PrepareNetwork failed: Kind is "offline",
// "timeout", "canceled" or "failed".
type PrepareError struct {
	Kind string
	Err  error
}

func (e *PrepareError) Error() string { return e.Err.Error() }
func (e *PrepareError) Unwrap() error { return e.Err }

// ConnectOptions configures route selection for ConnectWithOptions.
type ConnectOptions struct {
	// LANAddrs are private host:port addresses previously advertised by the
	// desktop. When non-empty and PreferTailcat is false, ConnectWithOptions
	// gives LAN direct a brief head-start before racing Tailcat in parallel.
	LANAddrs []string
	// PreferTailcat starts Tailcat immediately without giving LAN a head-start
	// (e.g. when the phone is on cellular or away from home).
	PreferTailcat bool
}

// lanHeadStart gives same-Wi-Fi LAN direct a short head-start (LAN TLS 1.3
// typically completes in <20ms) before starting Tailcat in parallel.
var lanHeadStart = 350 * time.Millisecond

// tailcatDialFn is overridden only by unit tests in package remote.
var tailcatDialFn = dialTailcatPort

// Connect opens a tunnel to the desktop in raw, a miya:// link or bare
// Tailcat address.
func Connect(ctx context.Context, raw string) (*Conn, error) {
	return ConnectWithOptions(ctx, raw, ConnectOptions{})
}

// ConnectWithOptions connects to the desktop in raw using LAN direct when
// available and reachable, falling back to or racing with Tailcat.
func ConnectWithOptions(ctx context.Context, raw string, opts ConnectOptions) (*Conn, error) {
	return connectPort(ctx, raw, Port, opts)
}

// ConnectService opens the full desktop protocol on a server installation.
func ConnectService(ctx context.Context, raw string) (*Conn, error) {
	return connectPort(ctx, raw, ServicePort, ConnectOptions{})
}

func connectPort(ctx context.Context, raw string, port uint16, opts ConnectOptions) (*Conn, error) {
	addr, err := ParseLink(raw)
	if err != nil {
		return nil, err
	}
	lanAddrs := NormalizeLANAddrs(opts.LANAddrs)
	if len(lanAddrs) == 0 || opts.PreferTailcat {
		return tailcatDialFn(ctx, raw, addr, port)
	}
	return raceLANAndTailcat(ctx, raw, addr, lanAddrs, port)
}

func raceLANAndTailcat(ctx context.Context, raw string, addr tailcat.Addr, lanAddrs []string, port uint16) (*Conn, error) {
	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type outcome struct {
		conn *Conn
		err  error
	}
	lanCh := make(chan outcome, 1)
	go func() {
		conn, err := dialLANConn(raceCtx, addr, lanAddrs, port)
		lanCh <- outcome{conn: conn, err: err}
	}()

	timer := time.NewTimer(lanHeadStart)
	defer timer.Stop()

	select {
	case r := <-lanCh:
		if r.err == nil {
			return r.conn, nil
		}
		// LAN failed early (e.g. EHOSTUNREACH / refused); start Tailcat at once.
		return tailcatDialFn(ctx, raw, addr, port)
	case <-ctx.Done():
		cancel()
		go func() {
			if late := <-lanCh; late.conn != nil {
				late.conn.Close()
			}
		}()
		return nil, ctx.Err()
	case <-timer.C:
	}

	// Head-start elapsed while LAN is still dialing: start Tailcat in parallel
	// and take whichever transport completes first.
	tcCh := make(chan outcome, 1)
	go func() {
		conn, err := tailcatDialFn(raceCtx, raw, addr, port)
		tcCh <- outcome{conn: conn, err: err}
	}()

	var lanDone, tcDone bool
	var tcErr error
	for !lanDone || !tcDone {
		select {
		case r := <-lanCh:
			lanDone = true
			if r.err == nil {
				cancel()
				if !tcDone {
					go func() {
						if late := <-tcCh; late.conn != nil {
							late.conn.Close()
						}
					}()
				}
				return r.conn, nil
			}
		case r := <-tcCh:
			tcDone = true
			if r.err == nil {
				cancel()
				if !lanDone {
					go func() {
						if late := <-lanCh; late.conn != nil {
							late.conn.Close()
						}
					}()
				}
				return r.conn, nil
			}
			tcErr = r.err
		case <-ctx.Done():
			cancel()
			if !lanDone {
				go func() {
					if late := <-lanCh; late.conn != nil {
						late.conn.Close()
					}
				}()
			}
			if !tcDone {
				go func() {
					if late := <-tcCh; late.conn != nil {
						late.conn.Close()
					}
				}()
			}
			return nil, ctx.Err()
		}
	}
	if tcErr != nil {
		return nil, tcErr
	}
	return nil, errors.New("Unable to connect to Miya. Check that the target is online and remote connections are enabled.")
}

func dialTailcatPort(ctx context.Context, raw string, addr tailcat.Addr, port uint16) (*Conn, error) {
	clearExpiredAutoRelay(time.Now())
	// iOS establishes the app's network access through Foundation before Go
	// opens raw sockets; cached per network epoch to avoid repeating on every
	// reconnect.
	if err := prepareNetworkFor(ctx, RelayURL(raw), false); err != nil {
		return nil, err
	}
	server := addr
	if runtime.GOOS == "ios" {
		server = hostnameRelayAddr(addr)
	}
	p, reused := acquireTunnel(addr, server)
	var nc net.Conn
	var err error
	if reused {
		dctx, cancel := context.WithTimeout(ctx, warmDialTimeout)
		nc, err = p.t.client.DialTCPPort(dctx, port)
		cancel()
		if err != nil {
			evictAndReleaseTunnel(p)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// Re-warm iOS network access and retry on a fresh Tailcat client.
			invalidateNetworkPrep()
			if prepErr := prepareNetworkFor(ctx, RelayURL(raw), true); prepErr != nil {
				return nil, prepErr
			}
			p, _ = acquireTunnel(addr, server)
			dctx, cancel = context.WithTimeout(ctx, 20*time.Second)
			nc, err = p.t.client.DialTCPPort(dctx, port)
			cancel()
		}
	} else {
		dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		nc, err = p.t.client.DialTCPPort(dctx, port)
		cancel()
	}
	if err != nil {
		evictAndReleaseTunnel(p)
		invalidateNetworkPrep()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Unable to connect to Miya. Check that the target is online and remote connections are enabled.")
	}
	p.t.used.Store(true)
	markTunnelWarm(p)
	conn := newConn(nc, func() { releaseTunnelRef(p) })
	conn.transport = "tailcat"
	conn.tailcatClient = p.t.client
	conn.dialPort = p.t.client.DialTCPPort
	conn.dialUDP = func(dctx context.Context) (net.Conn, error) {
		return p.t.client.DialUDPPort(dctx, DesktopUDPPort)
	}
	return conn, nil
}

func networkError(err error) error {
	var failure *PrepareError
	if !errors.As(err, &failure) {
		return err
	}
	switch failure.Kind {
	case "offline":
		return errors.New("Network unavailable")
	case "timeout":
		return errors.New("Relay connection timed out")
	case "canceled":
		return context.Canceled
	}
	return errors.New("Unable to reach the relay server")
}
