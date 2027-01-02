package remote

import (
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tailscale/tailcat"
)

// MaxLine bounds one message once decompressed; anything larger is refused
// rather than buffered without end.
const MaxLine = 32 << 20

var ErrLineTooLong = errors.New("remote: message too long")

// PeerMeta carries incremental identity and activity updates reported by the
// protocol layer (phone or desktop service) for a live remote connection.
type PeerMeta struct {
	ClientID string
	Name     string
	Kind     string // "phone", "desktop", or "agent"
	OS       string
	Activity string // live status such as an active agent name or "remote-desktop"
	ClearAct bool   // clears Activity when true
	Agent    string // agent ID invoked over this connection (recorded in history)
	Probe    bool   // short connectivity/catalog check that shouldn't pollute history
}

// Conn carries JSON values, one per line, over a tunnel connection. After
// CompressSends the lines it sends are a flate stream, flushed after each
// one; the peer reads them after DecompressReceives. Send is safe for
// concurrent use; Receive is not.
type Conn struct {
	ctx              context.Context
	cancel           context.CancelFunc
	localAttachments *attachmentSession
	attachmentClient *attachmentClient
	dialPort         func(context.Context, uint16) (net.Conn, error)
	dialUDP          func(context.Context) (net.Conn, error)
	lanAddrs         func() []string
	updatedLink      string
	hasDesktopUDP    bool
	tailcatClient    *tailcat.Client
	transport        string
	lanAddr          string
	c                net.Conn
	r                *bufio.Reader
	wmu              priorityMutex
	fw               *flate.Writer
	written          atomic.Int64
	lastActive       atomic.Int64
	lastInbound      atomic.Int64
	lastWriteNs      atomic.Int64
	metaMu           sync.RWMutex
	onMeta           func(PeerMeta)
	once             sync.Once
	onClose          func()
}

// RemoteAddr returns the peer's host address (without port when possible).
func (c *Conn) RemoteAddr() string {
	if c == nil || c.c == nil {
		return ""
	}
	addr := c.c.RemoteAddr()
	if addr == nil {
		return ""
	}
	raw := addr.String()
	if host, _, err := net.SplitHostPort(raw); err == nil {
		return host
	}
	return raw
}

// SetMetaHandler registers a callback receiving identity and activity updates
// reported for this connection.
func (c *Conn) SetMetaHandler(fn func(PeerMeta)) {
	if c == nil {
		return
	}
	c.metaMu.Lock()
	c.onMeta = fn
	c.metaMu.Unlock()
}

// ReportMeta delivers peer identity or live activity updates to the host tracker.
func (c *Conn) ReportMeta(meta PeerMeta) {
	if c == nil {
		return
	}
	c.metaMu.RLock()
	fn := c.onMeta
	c.metaMu.RUnlock()
	if fn != nil {
		fn(meta)
	}
}

// Transport reports how the connection reached the desktop ("lan" or "tailcat").
func (c *Conn) Transport() string { return c.transport }

// LANAddr returns the winning LAN host:port when Transport() == "lan".
func (c *Conn) LANAddr() string { return c.lanAddr }

// LANAddrs returns the server's current private LAN host:port addresses when
// this Conn was accepted by a Bridge with LAN direct enabled.
func (c *Conn) LANAddrs() []string {
	if c == nil || c.lanAddrs == nil {
		return nil
	}
	return c.lanAddrs()
}

// UpdatedLink returns the desktop's new miya:// link when its DERP relay
// changed while keeping the same pairing keys.
func (c *Conn) UpdatedLink() string {
	if c == nil {
		return ""
	}
	return c.updatedLink
}

// HasDesktopUDP reports whether this connection's bridge serves encrypted UDP
// datagrams for remote desktop media and input.
func (c *Conn) HasDesktopUDP() bool {
	return c != nil && (c.hasDesktopUDP || c.dialUDP != nil)
}

func newConn(c net.Conn, onClose func()) *Conn {
	ctx, cancel := context.WithCancel(context.Background())
	conn := &Conn{ctx: ctx, cancel: cancel, c: c, r: bufio.NewReaderSize(c, 64<<10), onClose: onClose}
	now := time.Now().UnixNano()
	conn.lastActive.Store(now)
	conn.lastInbound.Store(now)
	return conn
}

// NewPipeConn wraps an existing net.Conn (such as net.Pipe) as a remote.Conn.
func NewPipeConn(c net.Conn) *Conn { return newConn(c, nil) }

// countWriter counts the bytes that reach the tunnel.
type countWriter struct {
	w io.Writer
	n *atomic.Int64
}

func (cw countWriter) Write(p []byte) (int, error) {
	n, err := cw.w.Write(p)
	cw.n.Add(int64(n))
	return n, err
}

func (c *Conn) Send(v any) error {
	switch m := v.(type) {
	case Request:
		return c.sendRequest(m)
	case *Request:
		if m != nil {
			return c.sendRequest(*m)
		}
	case Frame:
		return c.sendJSONLane(m, frameWriteLane(m))
	case *Frame:
		if m != nil {
			return c.sendJSONLane(*m, frameWriteLane(*m))
		}
	}
	return c.sendJSONLane(v, LaneInteractive)
}

func (c *Conn) sendJSON(v any) error {
	switch m := v.(type) {
	case Request:
		return c.sendJSONLane(m, requestWriteLane(m))
	case *Request:
		if m != nil {
			return c.sendJSONLane(*m, requestWriteLane(*m))
		}
	case Frame:
		return c.sendJSONLane(m, frameWriteLane(m))
	case *Frame:
		if m != nil {
			return c.sendJSONLane(*m, frameWriteLane(*m))
		}
	}
	return c.sendJSONLane(v, LaneInteractive)
}

func (c *Conn) sendJSONLane(v any, lane WriteLane) error {
	if c == nil || c.c == nil {
		return net.ErrClosed
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(data) >= MaxLine {
		return ErrLineTooLong
	}
	data = append(data, '\n')
	c.wmu.Lock(lane)
	defer c.wmu.Unlock()
	started := time.Now()
	c.c.SetWriteDeadline(started.Add(30 * time.Second))
	if c.fw != nil {
		if _, err := c.fw.Write(data); err != nil {
			return err
		}
		if err := c.fw.Flush(); err != nil {
			return err
		}
		now := time.Now()
		c.lastActive.Store(now.UnixNano())
		c.lastWriteNs.Store(now.Sub(started).Nanoseconds())
		return nil
	}
	_, err = io.Copy(countWriter{c.c, &c.written}, bytes.NewReader(data))
	if err == nil {
		now := time.Now()
		c.lastActive.Store(now.UnixNano())
		c.lastWriteNs.Store(now.Sub(started).Nanoseconds())
	}
	return err
}

// CompressSends compresses what Send sends from now on.
func (c *Conn) CompressSends() error {
	c.wmu.Lock(LaneUrgent)
	defer c.wmu.Unlock()
	if c.fw != nil {
		return nil
	}
	fw, err := flate.NewWriter(countWriter{c.c, &c.written}, flate.DefaultCompression)
	if err != nil {
		return err
	}
	c.fw = fw
	return nil
}

// DecompressReceives reads what the peer sends after its CompressSends.
// Call it from the goroutine that receives, after the last plain line.
func (c *Conn) DecompressReceives() {
	c.r = bufio.NewReaderSize(flate.NewReader(c.r), 64<<10)
}

// Written is how many bytes Send has put on the tunnel.
func (c *Conn) Written() int64 { return c.written.Load() }

func (c *Conn) Receive(v any) error {
	var line []byte
	for {
		chunk, err := c.r.ReadSlice('\n')
		if len(line)+len(chunk) > MaxLine {
			return ErrLineTooLong
		}
		if err == nil && len(line) == 0 {
			line = chunk
			break
		}
		line = append(line, chunk...)
		if err == nil {
			break
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return err
		}
	}
	if err := json.Unmarshal(line, v); err != nil {
		return err
	}
	now := time.Now().UnixNano()
	c.lastActive.Store(now)
	c.lastInbound.Store(now)
	if req, ok := v.(*Request); ok {
		return c.receiveImages(req)
	}
	return nil
}

// LastInbound reports when the last complete frame or request arrived from the
// peer, unaffected by local outbound writes.
func (c *Conn) LastInbound() time.Time {
	if c == nil {
		return time.Time{}
	}
	ns := c.lastInbound.Load()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

// LastWriteLatency reports the duration of the most recent socket write so
// senders can coalesce non-urgent snapshots when a weak network link backs up.
func (c *Conn) LastWriteLatency() time.Duration {
	if c == nil {
		return 0
	}
	return time.Duration(c.lastWriteNs.Load())
}

// SetReadDeadline bounds the next Receive, as a heartbeat check.
func (c *Conn) SetReadDeadline(t time.Time) error {
	if c == nil || c.c == nil {
		return nil
	}
	return c.c.SetReadDeadline(t)
}

// Context ends when the control connection closes, including a reconnect.
func (c *Conn) Context() context.Context { return c.ctx }

func (c *Conn) Close() error {
	var err error
	c.once.Do(func() {
		c.cancel()
		if c.attachmentClient != nil {
			c.attachmentClient.http.CloseIdleConnections()
		}
		if c.localAttachments != nil {
			c.localAttachments.close()
		}
		err = c.c.Close()
		if c.onClose != nil {
			c.onClose()
		}
	})
	return err
}

// FilesPort is an HTTP file server inside the desktop's Tailcat overlay.
const FilesPort = 4244

const ServicePort = 4245
const TerminalPort = 4246

// EchoPort is a UDP echo port inside the desktop's Tailcat overlay so clients
// can measure full-size direct-path packet loss and fall back to DERP relay.
const EchoPort uint16 = 4247

func (c *Conn) dialStream(ctx context.Context, port uint16, kind string) (net.Conn, error) {
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	if c.dialPort == nil {
		return nil, errors.New("remote: " + kind + " transport unavailable")
	}
	return c.dialPort(ctx, port)
}

// DialPhone opens a separate phone-protocol stream inside the paired tunnel.
// Closing it leaves the workspace connection and its tunnel open.
func (c *Conn) DialPhone(ctx context.Context) (*Conn, error) {
	nc, err := c.dialStream(ctx, Port, "phone")
	if err != nil {
		return nil, err
	}
	return newConn(nc, nil), nil
}

func (c *Conn) DialTerminal(ctx context.Context) (*Conn, error) {
	nc, err := c.dialStream(ctx, TerminalPort, "terminal")
	if err != nil {
		return nil, err
	}
	return newConn(nc, nil), nil
}

// DialFiles reuses this connection's tunnel and identity. It never binds a
// public listening socket or consumes another phone key slot.
func (c *Conn) DialFiles(ctx context.Context) (net.Conn, error) {
	return c.dialStream(ctx, FilesPort, "file")
}

// DialDesktopUDP opens a connected, end-to-end encrypted datagram socket for
// remote desktop media and input over either Tailcat WireGuard UDP or
// TLS-1.3-EKM-authenticated LAN AES-256-GCM UDP.
func (c *Conn) DialDesktopUDP(ctx context.Context) (net.Conn, error) {
	if c == nil {
		return nil, errUDPUnavailable
	}
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	if c.dialUDP == nil {
		return nil, errUDPUnavailable
	}
	return c.dialUDP(ctx)
}
