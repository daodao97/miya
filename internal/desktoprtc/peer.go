// Package desktoprtc carries compressed desktop frames over a single ordered
// WebRTC data channel. Signalling must use the authenticated desktop lease.
// The caller owns the Peer and must Close it when that lease or target ends.
package desktoprtc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"regexp"
	"sync/atomic"
	"time"

	"github.com/pion/datachannel"
	"github.com/pion/ice/v4"
	"github.com/pion/logging"
	"github.com/pion/transport/v5/stdnet"
	"github.com/pion/webrtc/v4"
)

// The ORTC API lets us avoid accepting SDP, candidate addresses, URLs or
// network choices from a remote signal. Both addresses come from the already
// authenticated TCP socket. Only the ephemeral port is negotiated.
type signal struct {
	Port        uint16 `json:"port"`
	User        string `json:"ufrag"`
	Password    string `json:"password"`
	Fingerprint string `json:"sha256"`
}

var (
	errSignal   = errors.New("desktoprtc: invalid signal")
	credential  = regexp.MustCompile(`^[A-Za-z0-9+/]{4,128}$`)
	fingerprint = regexp.MustCompile(`^([0-9a-fA-F]{2}:){31}[0-9a-fA-F]{2}$`)
)

func parseSignal(raw []byte) (signal, error) {
	var s signal
	if len(raw) > 512 {
		return s, errSignal
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF || s.Port < 1024 ||
		!credential.MatchString(s.User) || len(s.Password) < 22 || !credential.MatchString(s.Password) ||
		!fingerprint.MatchString(s.Fingerprint) {
		return signal{}, errSignal
	}
	return s, nil
}

// Also pin the underlying socket so a new peer-reflexive candidate cannot
// redirect traffic. Until the authenticated signal arrives all packets drop.
type pinnedSocket struct {
	net.PacketConn
	remote netip.Addr
	port   atomic.Uint32
}

func (s *pinnedSocket) allowed(a net.Addr) bool {
	addr, ok := a.(*net.UDPAddr)
	return ok && addr.Port > 0 && uint32(addr.Port) == s.port.Load() && addr.AddrPort().Addr().Unmap() == s.remote
}

func (s *pinnedSocket) ReadFrom(buf []byte) (int, net.Addr, error) {
	for {
		n, a, err := s.PacketConn.ReadFrom(buf)
		if err != nil || s.allowed(a) {
			return n, a, err
		}
	}
}

func (s *pinnedSocket) WriteTo(buf []byte, a net.Addr) (int, error) {
	if !s.allowed(a) {
		return 0, errSignal
	}
	return s.PacketConn.WriteTo(buf, a)
}

type Peer struct {
	api    *webrtc.API
	socket *pinnedSocket
	mux    ice.UDPMux
	conn   *webrtc.ICETransport
	dtls   *webrtc.DTLSTransport
	sctp   *webrtc.SCTPTransport
	dc     datachannel.ReadWriteCloserDeadliner

	viewer  bool
	busy    atomic.Bool
	ctx     context.Context
	cancel  context.CancelCauseFunc
	remote  chan signal
	ready   chan struct{}
	stopped chan struct{}
}

// Offer starts a viewer. Accept the host's answer before calling Wait.
func Offer(ctx context.Context, local, remote netip.Addr) (*Peer, []byte, error) {
	return open(ctx, local, remote, true)
}

// Answer starts the host handshake in the background so the returned answer
// can travel over the existing reliable channel before Wait.
func Answer(ctx context.Context, local, remote netip.Addr, offer []byte) (*Peer, []byte, error) {
	s, err := parseSignal(offer)
	if err != nil {
		return nil, nil, err
	}
	p, answer, err := open(ctx, local, remote, false)
	if err != nil {
		return nil, nil, err
	}
	p.start(s)
	return p, answer, nil
}

func (p *Peer) Accept(ctx context.Context, answer []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s, err := parseSignal(answer)
	if err != nil {
		return err
	}
	if !p.viewer || !p.start(s) {
		return errSignal
	}
	return nil
}

func (p *Peer) start(s signal) bool {
	if p.ctx.Err() != nil || !p.socket.port.CompareAndSwap(0, uint32(s.Port)) {
		return false
	}
	p.remote <- s
	return true
}

// Empty interface inventory. The mux is the sole candidate source.
type boundNetwork struct{ stdnet.Net }

func open(ctx context.Context, local, remote netip.Addr, viewer bool) (*Peer, []byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !local.Is4() || !remote.Is4() || !(local.IsPrivate() && remote.IsPrivate() || local.IsLoopback() && remote.IsLoopback()) {
		return nil, nil, errors.New("desktoprtc: requires a private IPv4 connection")
	}
	udp, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(local, 0)))
	if err != nil {
		return nil, nil, err
	}
	p := &Peer{
		viewer: viewer, socket: &pinnedSocket{PacketConn: udp, remote: remote},
		remote: make(chan signal, 1), ready: make(chan struct{}), stopped: make(chan struct{}),
	}
	p.ctx, p.cancel = context.WithCancelCause(context.Background())
	// Keep peer identities and ICE diagnostics out of application logs.
	loggers := &logging.DefaultLoggerFactory{Writer: io.Discard}
	p.mux = ice.NewUDPMuxDefault(ice.UDPMuxParams{UDPConn: p.socket, Logger: loggers.NewLogger("mux")})
	var se webrtc.SettingEngine
	se.LoggerFactory = loggers
	se.SetNet(&boundNetwork{})
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	se.SetIncludeLoopbackCandidate(local.IsLoopback())
	se.SetICEUDPMux(p.mux)
	se.SetSCTPMaxMessageSize(chunkSize)
	se.SetSCTPMaxReceiveBufferSize(512 << 10)
	se.DetachDataChannels()
	se.EnableDataChannelBlockWrite(true)
	// This connection has no RTP tracks, codecs or RTP interceptors.
	p.api = webrtc.NewAPI(webrtc.WithSettingEngine(se), webrtc.WithMediaEngine(nil), webrtc.WithInterceptorRegistry(nil))
	raw, err := p.gather(ctx)
	if err != nil {
		p.shutdown()
		return nil, nil, err
	}
	go p.run()
	return p, raw, nil
}

func (p *Peer) gather(ctx context.Context) ([]byte, error) {
	g, err := p.api.NewICEGatherer(webrtc.ICEGatherOptions{})
	if err != nil {
		return nil, err
	}
	p.conn = p.api.NewICETransport(g)
	p.conn.OnConnectionStateChange(func(state webrtc.ICETransportState) {
		switch state {
		case webrtc.ICETransportStateDisconnected, webrtc.ICETransportStateFailed, webrtc.ICETransportStateClosed:
			p.cancel(net.ErrClosed)
		}
	})
	p.dtls, err = p.api.NewDTLSTransport(p.conn, nil)
	if err != nil {
		return nil, err
	}
	p.sctp = p.api.NewSCTPTransport(p.dtls)
	gathered := make(chan struct{})
	g.OnLocalCandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			close(gathered)
		}
	})
	if err = g.Gather(); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-gathered:
	}
	candidates, err := g.GetLocalCandidates()
	if err != nil {
		return nil, err
	}
	addr := p.socket.LocalAddr().(*net.UDPAddr).AddrPort()
	if len(candidates) != 1 || candidates[0].Port != addr.Port() || candidates[0].Address != addr.Addr().Unmap().String() {
		return nil, errSignal
	}
	params, err := g.GetLocalParameters()
	if err != nil {
		return nil, err
	}
	tls, err := p.dtls.GetLocalParameters()
	if err != nil {
		return nil, err
	}
	for _, fp := range tls.Fingerprints {
		if fp.Algorithm == "sha-256" {
			return json.Marshal(signal{addr.Port(), params.UsernameFragment, params.Password, fp.Value})
		}
	}
	return nil, errSignal
}

const label = "miya.frames.v1"

func (p *Peer) connect(ctx context.Context, s signal) error {
	candidate := webrtc.ICECandidate{Foundation: "1", Priority: 2130706431, Address: p.socket.remote.String(), Port: s.Port,
		Protocol: webrtc.ICEProtocolUDP, Typ: webrtc.ICECandidateTypeHost, Component: 1}
	if err := p.conn.SetRemoteCandidates([]webrtc.ICECandidate{candidate}); err != nil {
		return err
	}
	role := webrtc.ICERoleControlled
	if p.viewer {
		role = webrtc.ICERoleControlling
	}
	params := webrtc.ICEParameters{UsernameFragment: s.User, Password: s.Password}
	if err := p.conn.StartContext(ctx, nil, params, &role); err != nil {
		return err
	}
	tls := webrtc.DTLSParameters{Role: webrtc.DTLSRoleAuto, Fingerprints: []webrtc.DTLSFingerprint{{Algorithm: "sha-256", Value: s.Fingerprint}}}
	if err := p.dtls.StartContext(ctx, tls); err != nil {
		return err
	}
	incoming := make(chan *webrtc.DataChannel, 1)
	var accepted atomic.Bool
	p.sctp.OnClose(func(error) { p.cancel(net.ErrClosed) })
	p.sctp.OnDataChannelOpened(func(dc *webrtc.DataChannel) {
		if p.viewer || accepted.Swap(true) || dc.Label() != label || !dc.Ordered() || dc.MaxPacketLifeTime() != nil || dc.MaxRetransmits() != nil {
			p.cancel(errSignal)
			return
		}
		incoming <- dc
	})
	if err := p.sctp.StartContext(ctx, webrtc.SCTPCapabilities{MaxMessageSize: chunkSize}); err != nil {
		return err
	}
	var dc *webrtc.DataChannel
	var err error
	if p.viewer {
		dc, err = p.api.NewDataChannel(p.sctp, &webrtc.DataChannelParameters{Label: label, Ordered: true})
		if err != nil {
			return err
		}
	} else {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case dc = <-incoming:
		}
	}
	p.dc, err = dc.DetachWithDeadline()
	return err
}

func (p *Peer) run() {
	defer p.shutdown()
	timeout := time.AfterFunc(10*time.Second, func() { p.cancel(context.DeadlineExceeded) })
	defer timeout.Stop()
	select {
	case <-p.ctx.Done():
		return
	case s := <-p.remote:
		if err := p.connect(p.ctx, s); err != nil {
			p.cancel(err)
			return
		}
	}
	timeout.Stop()
	close(p.ready)
	<-p.ctx.Done()
}

func (p *Peer) shutdown() {
	p.cancel(net.ErrClosed)
	if p.sctp != nil {
		_ = p.sctp.Stop()
	}
	if p.dtls != nil {
		_ = p.dtls.Stop()
	}
	if p.conn != nil {
		_ = p.conn.Stop()
	}
	_ = p.mux.Close()
	close(p.stopped)
}

func (p *Peer) Close() {
	p.cancel(net.ErrClosed)
	<-p.stopped
}

func (p *Peer) Wait(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.ctx.Done():
		return context.Cause(p.ctx)
	case <-p.ready:
		return context.Cause(p.ctx)
	}
}
