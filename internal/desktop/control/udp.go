package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"miya/internal/desktop"
	"miya/internal/desktopudp"
)

const (
	udpProtocol      = "miya.frames.udp.v1"
	udpSetupTimeout  = 4 * time.Second
	udpHealthTimeout = 6 * time.Second
)

type udpHandshake struct {
	Token string `json:"udpToken,omitempty"`
	Ready bool   `json:"udpReady,omitempty"`
}

func (d *Server) ServeUDP(conn net.Conn) {
	if d == nil || d.UDPHub == nil {
		if conn != nil {
			_ = conn.Close()
		}
		return
	}
	d.UDPHub.Accept(conn)
}

func (d *Server) streamProtocols(r *http.Request, display bool) ([]string, rtcAddresses) {
	protocols, sockets := hostProtocols(r, display)
	if display && d.UDPHub != nil {
		protocols = append([]string{udpProtocol}, protocols...)
	}
	return protocols, sockets
}

// udpInputCoalescer dispatches split UDP move, scroll, and reliable events into
// Server.performInput while coalescing >100 Hz 5G jitter bursts across the 10 ms
// host input rate limit so resting pointer coordinates, cumulative scroll
// deltas, and causal cursor-before-click ordering are never lost to HTTP 429.
type udpInputCoalescer struct {
	d            *Server
	ctx          context.Context
	ws           *websocket.Conn
	lease        *desktopLease
	display      *desktop.Display
	window       *desktop.Window
	wake         chan struct{}
	cancelStream context.CancelFunc

	dispatchMu  sync.Mutex
	mu          sync.Mutex
	closed      bool
	pendingMove *desktopInputRequest
	moveTimer   *time.Timer

	scrollDX, scrollDY int
	scrollX, scrollY   float64
	scrollDisplayID    uint32
	scrollDisplayUUID  string
	hasPendingScroll   bool
	scrollTimer        *time.Timer
}

func newUDPInputCoalescer(ctx context.Context, d *Server, ws *websocket.Conn, l *desktopLease, display *desktop.Display, window *desktop.Window, wake chan struct{}, cancelStream context.CancelFunc) *udpInputCoalescer {
	return &udpInputCoalescer{
		d:            d,
		ctx:          ctx,
		ws:           ws,
		lease:        l,
		display:      display,
		window:       window,
		wake:         wake,
		cancelStream: cancelStream,
	}
}

func (u *udpInputCoalescer) close() {
	u.mu.Lock()
	u.closed = true
	if u.moveTimer != nil {
		u.moveTimer.Stop()
		u.moveTimer = nil
	}
	if u.scrollTimer != nil {
		u.scrollTimer.Stop()
		u.scrollTimer = nil
	}
	u.pendingMove = nil
	u.hasPendingScroll = false
	u.mu.Unlock()
}

func (u *udpInputCoalescer) reportOutcome(failure *HTTPError) {
	if failure == nil || failure.Status == http.StatusLocked {
		notifyStreamWake(u.wake)
	}
	if failure != nil && failure.Status != http.StatusTooManyRequests {
		if !writeStreamNotice(u.ctx, u.ws, *failure, true) || failure.Status == http.StatusGone {
			u.cancelStream()
		}
	}
}

func decodeUDPInputJSON(raw []byte) (desktopInputRequest, bool) {
	var req desktopInputRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		return desktopInputRequest{}, false
	}
	return req, true
}

func (u *udpInputCoalescer) handleMove(raw []byte) {
	req, ok := decodeUDPInputJSON(raw)
	if !ok {
		return
	}
	u.dispatchMu.Lock()
	failure := u.d.performInput(u.ctx, u.lease, u.display, u.window, req)
	u.dispatchMu.Unlock()
	if failure != nil && failure.Status == http.StatusTooManyRequests {
		u.mu.Lock()
		if !u.closed {
			copyReq := req
			u.pendingMove = &copyReq
			if u.moveTimer == nil {
				u.moveTimer = time.AfterFunc(11*time.Millisecond, u.flushMove)
			}
		}
		u.mu.Unlock()
		return
	}
	u.mu.Lock()
	u.pendingMove = nil
	u.mu.Unlock()
	u.reportOutcome(failure)
}

func (u *udpInputCoalescer) flushMove() {
	u.mu.Lock()
	u.moveTimer = nil
	if u.closed || u.pendingMove == nil {
		u.mu.Unlock()
		return
	}
	req := *u.pendingMove
	u.pendingMove = nil
	u.mu.Unlock()

	u.dispatchMu.Lock()
	failure := u.d.performInput(u.ctx, u.lease, u.display, u.window, req)
	u.dispatchMu.Unlock()
	if failure != nil && failure.Status == http.StatusTooManyRequests {
		u.mu.Lock()
		if !u.closed && u.pendingMove == nil {
			u.pendingMove = &req
			if u.moveTimer == nil {
				u.moveTimer = time.AfterFunc(11*time.Millisecond, u.flushMove)
			}
		}
		u.mu.Unlock()
		return
	}
	u.reportOutcome(failure)
}

func (u *udpInputCoalescer) handleScroll(dx, dy int, x, y float64, displayID uint32, displayUUID string) {
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		return
	}
	u.scrollDX += dx
	u.scrollDY += dy
	u.scrollX, u.scrollY = x, y
	u.scrollDisplayID, u.scrollDisplayUUID = displayID, displayUUID
	u.hasPendingScroll = u.scrollDX != 0 || u.scrollDY != 0
	u.mu.Unlock()
	u.flushScroll()
}

func (u *udpInputCoalescer) flushScroll() {
	u.mu.Lock()
	u.scrollTimer = nil
	if u.closed || !u.hasPendingScroll || (u.scrollDX == 0 && u.scrollDY == 0) {
		u.hasPendingScroll = false
		u.mu.Unlock()
		return
	}
	stepX := max(-1000, min(1000, u.scrollDX))
	stepY := max(-1000, min(1000, u.scrollDY))
	req := desktopInputRequest{
		Input: desktop.Input{
			Kind:   "scroll",
			X:      u.scrollX,
			Y:      u.scrollY,
			DeltaX: stepX,
			DeltaY: stepY,
		},
		DisplayID:   u.scrollDisplayID,
		DisplayUUID: u.scrollDisplayUUID,
	}
	u.scrollDX -= stepX
	u.scrollDY -= stepY
	u.hasPendingScroll = u.scrollDX != 0 || u.scrollDY != 0
	u.mu.Unlock()

	u.dispatchMu.Lock()
	failure := u.d.performInput(u.ctx, u.lease, u.display, u.window, req)
	u.dispatchMu.Unlock()
	if failure != nil && failure.Status == http.StatusTooManyRequests {
		u.mu.Lock()
		if !u.closed {
			u.scrollDX += stepX
			u.scrollDY += stepY
			u.hasPendingScroll = u.scrollDX != 0 || u.scrollDY != 0
			if u.hasPendingScroll && u.scrollTimer == nil {
				u.scrollTimer = time.AfterFunc(11*time.Millisecond, u.flushScroll)
			}
		}
		u.mu.Unlock()
		return
	}
	u.reportOutcome(failure)
	u.mu.Lock()
	if !u.closed && u.hasPendingScroll && u.scrollTimer == nil {
		u.scrollTimer = time.AfterFunc(11*time.Millisecond, u.flushScroll)
	}
	u.mu.Unlock()
}

func (u *udpInputCoalescer) handleReliable(raw []byte) {
	// Ensure any coalesced pointer move lands before a click or dragEnd.
	u.mu.Lock()
	var moveFirst *desktopInputRequest
	if u.pendingMove != nil {
		cp := *u.pendingMove
		moveFirst = &cp
		u.pendingMove = nil
		if u.moveTimer != nil {
			u.moveTimer.Stop()
			u.moveTimer = nil
		}
	}
	u.mu.Unlock()
	req, ok := decodeUDPInputJSON(raw)
	if !ok {
		return
	}
	u.dispatchMu.Lock()
	if moveFirst != nil {
		for tries := 0; tries < 3; tries++ {
			fail := u.d.performInput(u.ctx, u.lease, u.display, u.window, *moveFirst)
			if fail == nil || fail.Status != http.StatusTooManyRequests || !Wait(u.ctx, 11*time.Millisecond) {
				break
			}
		}
	}
	var failure *HTTPError
	for tries := 0; tries < 5; tries++ {
		failure = u.d.performInput(u.ctx, u.lease, u.display, u.window, req)
		if failure == nil || failure.Status != http.StatusTooManyRequests || !Wait(u.ctx, 21*time.Millisecond) {
			break
		}
	}
	u.dispatchMu.Unlock()
	u.reportOutcome(failure)
}

func configureUDPHostBounds(host *desktopudp.HostSession, saver bool) {
	if host == nil {
		return
	}
	if saver {
		host.SetBitrateBounds(desktopudp.MinBitrate, 2_500_000)
	} else {
		host.SetBitrateBounds(500_000, 20_000_000)
	}
}

func (d *Server) connectUDPHost(ctx context.Context, ws *websocket.Conn, l *desktopLease, display *desktop.Display, window *desktop.Window, target *streamTarget, wake chan struct{}, cancelStream context.CancelFunc) (*desktopudp.HostSession, func(), error) {
	token, waitConn, cleanupToken, err := d.UDPHub.Reserve()
	if err != nil {
		return nil, nil, err
	}
	setupCtx, stopSetup := context.WithTimeout(ctx, udpSetupTimeout)
	defer stopSetup()

	offer, _ := json.Marshal(udpHandshake{Token: token})
	if err := ws.Write(setupCtx, websocket.MessageText, offer); err != nil {
		cleanupToken()
		return nil, nil, err
	}
	udpConn, err := waitConn(setupCtx)
	if err != nil {
		cleanupToken()
		return nil, nil, err
	}
	ready, _ := json.Marshal(udpHandshake{Ready: true})
	if err := ws.Write(setupCtx, websocket.MessageText, ready); err != nil {
		_ = udpConn.Close()
		return nil, nil, err
	}

	coalescer := newUDPInputCoalescer(ctx, d, ws, l, display, window, wake, cancelStream)
	opts, _ := target.peek()
	initialBitrate := 6_000_000
	if opts.DataSaver {
		initialBitrate = 2_000_000
	}
	target.setBitrate(initialBitrate)

	host := desktopudp.NewHostSession(ctx, udpConn, initialBitrate, desktopudp.HostHandlers{
		OnMoveInput:     coalescer.handleMove,
		OnScroll:        coalescer.handleScroll,
		OnReliableInput: coalescer.handleReliable,
		OnPLI: func() {
			target.requestKeyFrame()
			notifyStreamWake(wake)
		},
		OnBitrate: func(bps int, _ time.Duration, _ float64) {
			target.setBitrate(bps)
		},
		OnDecode: func(elapsed time.Duration) {
			target.report(elapsed)
		},
	})
	configureUDPHostBounds(host, opts.DataSaver)

	closeFn := func() {
		coalescer.close()
		_ = host.Close()
	}
	return host, closeFn, nil
}

func connectUDPClient(ctx context.Context, ws *websocket.Conn, dialUDP func(context.Context) (net.Conn, error), stream *FrameStream) error {
	if dialUDP == nil {
		return errors.New("desktop: UDP dialer unavailable")
	}
	setupCtx, cancel := context.WithTimeout(ctx, udpSetupTimeout)
	defer cancel()

	raw, err := readSignal(setupCtx, ws)
	if err != nil {
		return err
	}
	var offer udpHandshake
	if json.Unmarshal(raw, &offer) != nil || offer.Token == "" {
		return errors.New("invalid desktop UDP handshake")
	}
	udpConn, err := dialUDP(setupCtx)
	if err != nil {
		return err
	}
	viewer, err := desktopudp.ConnectViewer(setupCtx, udpConn, offer.Token, func(rawJSON []byte) {
		writeCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = stream.writeText(writeCtx, rawJSON)
	})
	if err != nil {
		_ = udpConn.Close()
		return err
	}
	rawReady, err := readSignal(setupCtx, ws)
	if err != nil {
		_ = viewer.Close()
		return err
	}
	var ack udpHandshake
	if json.Unmarshal(rawReady, &ack) != nil || !ack.Ready {
		_ = viewer.Close()
		return errors.New("desktop UDP bind rejected")
	}

	wsCtx, wsStop := context.WithCancel(context.Background())
	wsCh := make(chan wsReadResult, 8)
	stream.udp = viewer
	stream.udpActive.Store(true)
	stream.wsCh = wsCh
	stream.wsStop = wsStop
	go func() {
		defer close(wsCh)
		for {
			kind, data, rerr := ws.Read(wsCtx)
			select {
			case wsCh <- wsReadResult{kind: kind, data: data, err: rerr}:
			case <-wsCtx.Done():
				return
			}
			if rerr != nil {
				return
			}
		}
	}()
	return nil
}
