package remote

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DesktopUDPPort carries low-latency desktop media and input datagrams inside
	// the desktop's Tailcat WireGuard overlay.
	DesktopUDPPort uint16 = 4248

	// MaxDatagramPayload bounds one encrypted application UDP payload so it fits
	// inside both Tailcat's WireGuard MTU (1232 bytes) and LAN AES-256-GCM UDP
	// over IPv6 minimum MTU (1280 bytes) without IP fragmentation.
	MaxDatagramPayload = 1180

	lanUDPAuthLabel   = "miya-lan-udp-v1"
	lanUDPHeaderSize  = 16 // 8-byte flowID + 8-byte sequence
	lanUDPTagSize     = 16 // AES-256-GCM tag
	lanUDPMaxWireSize = lanUDPHeaderSize + MaxDatagramPayload + lanUDPTagSize + 64
	lanUDPIdleTimeout = 2 * time.Minute
	lanUDPQueueDepth  = 256
	lanUDPMaxFlows    = 16
)

var (
	errUDPUnavailable  = errors.New("remote: UDP datagram transport unavailable")
	errTooManyUDPFlows = errors.New("remote: too many active LAN UDP flows")
)

// replayWindow implements a 1024-packet sliding anti-replay bitmap, matching
// Roamtty's 1024-packet UDP replay protection. Sequence 0 is invalid.
type replayWindow struct {
	highest uint64
	bitmap  [16]uint64 // 16 * 64 = 1024 bits
}

func (w *replayWindow) accept(seq uint64) bool {
	if seq == 0 {
		return false
	}
	if seq > w.highest {
		shift := seq - w.highest
		w.shiftLeft(shift)
		w.highest = seq
		w.bitmap[0] |= 1
		return true
	}
	diff := w.highest - seq
	if diff >= 1024 {
		return false
	}
	word, bit := diff/64, diff%64
	mask := uint64(1) << bit
	if w.bitmap[word]&mask != 0 {
		return false
	}
	w.bitmap[word] |= mask
	return true
}

func (w *replayWindow) shiftLeft(shift uint64) {
	if shift >= 1024 {
		w.bitmap = [16]uint64{}
		return
	}
	wordShift := int(shift / 64)
	bitShift := shift % 64
	if wordShift > 0 {
		for i := 15; i >= wordShift; i-- {
			w.bitmap[i] = w.bitmap[i-wordShift]
		}
		for i := 0; i < wordShift; i++ {
			w.bitmap[i] = 0
		}
	}
	if bitShift > 0 {
		for i := 15; i > 0; i-- {
			w.bitmap[i] = (w.bitmap[i] << bitShift) | (w.bitmap[i-1] >> (64 - bitShift))
		}
		w.bitmap[0] <<= bitShift
	}
}

func newAEADPair(ekm []byte, serverSide bool) (sendAEAD, recvAEAD cipher.AEAD, err error) {
	if len(ekm) < 64 {
		return nil, nil, errors.New("remote: insufficient UDP keying material")
	}
	c2sBlock, err := aes.NewCipher(ekm[:32])
	if err != nil {
		return nil, nil, err
	}
	s2cBlock, err := aes.NewCipher(ekm[32:64])
	if err != nil {
		return nil, nil, err
	}
	c2s, err := cipher.NewGCM(c2sBlock)
	if err != nil {
		return nil, nil, err
	}
	s2c, err := cipher.NewGCM(s2cBlock)
	if err != nil {
		return nil, nil, err
	}
	if serverSide {
		return s2c, c2s, nil
	}
	return c2s, s2c, nil
}

func sealUDPDatagram(dst []byte, aead cipher.AEAD, flowID, seq uint64, payload []byte) []byte {
	need := lanUDPHeaderSize + len(payload) + lanUDPTagSize
	if cap(dst) < need {
		dst = make([]byte, lanUDPHeaderSize, need)
	} else {
		dst = dst[:lanUDPHeaderSize]
	}
	binary.BigEndian.PutUint64(dst[0:8], flowID)
	binary.BigEndian.PutUint64(dst[8:16], seq)
	var nonce [12]byte
	binary.BigEndian.PutUint64(nonce[4:12], seq)
	return aead.Seal(dst, nonce[:], payload, dst[:lanUDPHeaderSize])
}

func openUDPDatagram(dst []byte, aead cipher.AEAD, packet []byte) (flowID, seq uint64, payload []byte, ok bool) {
	if len(packet) < lanUDPHeaderSize+lanUDPTagSize {
		return 0, 0, nil, false
	}
	flowID = binary.BigEndian.Uint64(packet[0:8])
	seq = binary.BigEndian.Uint64(packet[8:16])
	if seq == 0 {
		return 0, 0, nil, false
	}
	var nonce [12]byte
	binary.BigEndian.PutUint64(nonce[4:12], seq)
	plain, err := aead.Open(dst[:0], nonce[:], packet[lanUDPHeaderSize:], packet[:lanUDPHeaderSize])
	if err != nil {
		return 0, 0, nil, false
	}
	return flowID, seq, plain, true
}

// lanUDPHub multiplexes mutually-authenticated AES-256-GCM datagram flows over
// a single local UDP socket on the desktop. Flows can only be registered via an
// authenticated TLS 1.3 + PSK LAN handshake; unknown flowIDs or invalid GCM
// tags are dropped immediately without allocation.
type lanUDPHub struct {
	conn    *net.UDPConn
	port    uint16
	handler func(net.Conn)

	mu     sync.RWMutex
	flows  map[uint64]*lanServerUDPFlow
	closed bool
	done   chan struct{}
}

func startLANUDPHub(preferredPort int, handler func(net.Conn)) *lanUDPHub {
	if handler == nil {
		return nil
	}
	var conn *net.UDPConn
	var err error
	if preferredPort > 0 {
		conn, err = net.ListenUDP("udp", &net.UDPAddr{Port: preferredPort})
	}
	if conn == nil || err != nil {
		conn, err = net.ListenUDP("udp", &net.UDPAddr{Port: 0})
	}
	if err != nil || conn == nil {
		return nil
	}
	_ = conn.SetReadBuffer(2 << 20)
	_ = conn.SetWriteBuffer(2 << 20)
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr.Port <= 0 {
		conn.Close()
		return nil
	}
	h := &lanUDPHub{
		conn:    conn,
		port:    uint16(addr.Port),
		handler: handler,
		flows:   make(map[uint64]*lanServerUDPFlow),
		done:    make(chan struct{}),
	}
	go h.readLoop()
	go h.reapLoop()
	return h
}

func (h *lanUDPHub) close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	flows := make([]*lanServerUDPFlow, 0, len(h.flows))
	for _, f := range h.flows {
		flows = append(flows, f)
	}
	clear(h.flows)
	h.mu.Unlock()
	close(h.done)
	_ = h.conn.Close()
	for _, f := range flows {
		_ = f.Close()
	}
}

func (h *lanUDPHub) registerFlow(ekm []byte) (uint64, *lanServerUDPFlow, error) {
	sendAEAD, recvAEAD, err := newAEADPair(ekm, true)
	if err != nil {
		return 0, nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return 0, nil, net.ErrClosed
	}
	if len(h.flows) >= lanUDPMaxFlows {
		return 0, nil, errTooManyUDPFlows
	}
	var flowID uint64
	for range 8 {
		var raw [8]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return 0, nil, err
		}
		candidate := binary.BigEndian.Uint64(raw[:])
		if candidate != 0 && h.flows[candidate] == nil {
			flowID = candidate
			break
		}
	}
	if flowID == 0 {
		return 0, nil, errors.New("remote: unable to allocate UDP flow ID")
	}
	flow := &lanServerUDPFlow{
		hub:        h,
		flowID:     flowID,
		sendAEAD:   sendAEAD,
		recvAEAD:   recvAEAD,
		inbox:      make(chan []byte, lanUDPQueueDepth),
		deadlineCh: make(chan struct{}, 1),
		peerReady:  make(chan struct{}),
		closedCh:   make(chan struct{}),
	}
	flow.lastSeen.Store(time.Now().UnixNano())
	h.flows[flowID] = flow
	return flowID, flow, nil
}

func (h *lanUDPHub) unregister(flowID uint64, f *lanServerUDPFlow) {
	h.mu.Lock()
	if h.flows[flowID] == f {
		delete(h.flows, flowID)
	}
	h.mu.Unlock()
}

func (h *lanUDPHub) readLoop() {
	buf := make([]byte, lanUDPMaxWireSize)
	plainScratch := make([]byte, 0, MaxDatagramPayload+64)
	for {
		n, addr, err := h.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if n < lanUDPHeaderSize+lanUDPTagSize {
			continue
		}
		flowID := binary.BigEndian.Uint64(buf[0:8])
		h.mu.RLock()
		flow := h.flows[flowID]
		h.mu.RUnlock()
		if flow == nil {
			continue
		}
		flow.deliver(buf[:n], addr, plainScratch)
	}
}

func (h *lanUDPHub) reapLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-h.done:
			return
		case now := <-ticker.C:
			h.mu.RLock()
			var stale []*lanServerUDPFlow
			for _, f := range h.flows {
				if now.Sub(time.Unix(0, f.lastSeen.Load())) > lanUDPIdleTimeout {
					stale = append(stale, f)
				}
			}
			h.mu.RUnlock()
			for _, f := range stale {
				_ = f.Close()
			}
		}
	}
}

type lanServerUDPFlow struct {
	hub      *lanUDPHub
	flowID   uint64
	sendAEAD cipher.AEAD
	recvAEAD cipher.AEAD

	recvMu sync.Mutex
	replay replayWindow

	peerAddr  atomic.Pointer[net.UDPAddr]
	peerOnce  sync.Once
	peerReady chan struct{}

	sendSeq  atomic.Uint64
	lastSeen atomic.Int64

	inbox        chan []byte
	deadlineCh   chan struct{}
	readDeadline atomic.Int64
	writeDeadNs  atomic.Int64

	closeOnce sync.Once
	closedCh  chan struct{}
}

func (f *lanServerUDPFlow) deliver(packet []byte, addr *net.UDPAddr, scratch []byte) {
	f.recvMu.Lock()
	_, seq, plain, ok := openUDPDatagram(scratch, f.recvAEAD, packet)
	if !ok || !f.replay.accept(seq) {
		f.recvMu.Unlock()
		return
	}
	highest := seq == f.replay.highest
	var copied []byte
	if len(plain) > 0 {
		copied = append([]byte(nil), plain...)
	}
	f.recvMu.Unlock()

	f.lastSeen.Store(time.Now().UnixNano())
	// Authenticated highest-sequence datagrams update the peer endpoint (0-RTT roam).
	if addr != nil && (highest || f.peerAddr.Load() == nil) {
		addrCopy := *addr
		addrCopy.IP = append(net.IP(nil), addr.IP...)
		f.peerAddr.Store(&addrCopy)
		f.peerOnce.Do(func() { close(f.peerReady) })
	}
	// Empty payload is a punch/keepalive frame.
	if len(copied) == 0 {
		return
	}
	select {
	case f.inbox <- copied:
	default:
		// Drop oldest buffered datagram under extreme burst so newest media wins.
		select {
		case <-f.inbox:
		default:
		}
		select {
		case f.inbox <- copied:
		default:
		}
	}
}

func (f *lanServerUDPFlow) Read(p []byte) (int, error) {
	for {
		dl := f.readDeadline.Load()
		var timer *time.Timer
		var timeoutCh <-chan time.Time
		if dl > 0 {
			rem := time.Until(time.Unix(0, dl))
			if rem <= 0 {
				return 0, os.ErrDeadlineExceeded
			}
			timer = time.NewTimer(rem)
			timeoutCh = timer.C
		}
		select {
		case <-f.closedCh:
			if timer != nil {
				timer.Stop()
			}
			return 0, net.ErrClosed
		case <-f.deadlineCh:
			if timer != nil {
				timer.Stop()
			}
			continue
		case <-timeoutCh:
			return 0, os.ErrDeadlineExceeded
		case msg := <-f.inbox:
			if timer != nil {
				timer.Stop()
			}
			return copy(p, msg), nil
		}
	}
}

func (f *lanServerUDPFlow) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(p) > MaxDatagramPayload+64 {
		return 0, io.ErrShortBuffer
	}
	peer := f.peerAddr.Load()
	if peer == nil {
		wait := 2 * time.Second
		if dl := f.writeDeadNs.Load(); dl > 0 {
			rem := time.Until(time.Unix(0, dl))
			if rem <= 0 {
				return 0, os.ErrDeadlineExceeded
			}
			if rem < wait {
				wait = rem
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-f.closedCh:
			timer.Stop()
			return 0, net.ErrClosed
		case <-timer.C:
			return 0, os.ErrDeadlineExceeded
		case <-f.peerReady:
			timer.Stop()
			peer = f.peerAddr.Load()
		}
	}
	select {
	case <-f.closedCh:
		return 0, net.ErrClosed
	default:
	}
	seq := f.sendSeq.Add(1)
	wire := sealUDPDatagram(nil, f.sendAEAD, f.flowID, seq, p)
	if _, err := f.hub.conn.WriteToUDP(wire, peer); err != nil {
		return 0, err
	}
	f.lastSeen.Store(time.Now().UnixNano())
	return len(p), nil
}

func (f *lanServerUDPFlow) Close() error {
	f.closeOnce.Do(func() {
		close(f.closedCh)
		f.hub.unregister(f.flowID, f)
	})
	return nil
}

func (f *lanServerUDPFlow) LocalAddr() net.Addr { return f.hub.conn.LocalAddr() }
func (f *lanServerUDPFlow) RemoteAddr() net.Addr {
	if p := f.peerAddr.Load(); p != nil {
		return p
	}
	return &net.UDPAddr{}
}

func (f *lanServerUDPFlow) SetDeadline(t time.Time) error {
	_ = f.SetReadDeadline(t)
	return f.SetWriteDeadline(t)
}

func (f *lanServerUDPFlow) SetReadDeadline(t time.Time) error {
	if t.IsZero() {
		f.readDeadline.Store(0)
	} else {
		f.readDeadline.Store(t.UnixNano())
	}
	select {
	case f.deadlineCh <- struct{}{}:
	default:
	}
	return nil
}

func (f *lanServerUDPFlow) SetWriteDeadline(t time.Time) error {
	if t.IsZero() {
		f.writeDeadNs.Store(0)
	} else {
		f.writeDeadNs.Store(t.UnixNano())
	}
	return nil
}

type lanClientUDPConn struct {
	conn     *net.UDPConn
	flowID   uint64
	sendAEAD cipher.AEAD
	recvAEAD cipher.AEAD
	sendSeq  atomic.Uint64

	recvMu sync.Mutex
	replay replayWindow
	buf    [lanUDPMaxWireSize]byte
}

func dialLANUDP(ctx context.Context, hostPort string, serverPub, psk []byte) (net.Conn, error) {
	tc, ekm, err := dialLANAddrWithEKM(ctx, hostPort, serverPub, psk, lanStreamUDP, lanUDPAuthLabel, 64)
	if err != nil {
		return nil, err
	}
	var boot [10]byte
	_, err = io.ReadFull(tc, boot[:])
	_ = tc.Close()
	if err != nil {
		return nil, err
	}
	udpPort := binary.BigEndian.Uint16(boot[0:2])
	flowID := binary.BigEndian.Uint64(boot[2:10])
	if udpPort == 0 || flowID == 0 {
		return nil, errUDPUnavailable
	}
	sendAEAD, recvAEAD, err := newAEADPair(ekm, false)
	if err != nil {
		return nil, err
	}
	host, _, err := net.SplitHostPort(hostPort)
	if err != nil {
		return nil, err
	}
	raddr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, strconv.Itoa(int(udpPort))))
	if err != nil {
		return nil, err
	}
	udpConn, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		return nil, err
	}
	_ = udpConn.SetReadBuffer(2 << 20)
	_ = udpConn.SetWriteBuffer(2 << 20)
	c := &lanClientUDPConn{
		conn:     udpConn,
		flowID:   flowID,
		sendAEAD: sendAEAD,
		recvAEAD: recvAEAD,
	}
	// Send immediate 0-byte authenticated punch datagram so the desktop learns
	// our source UDP address before pushing the first video frame.
	seq := c.sendSeq.Add(1)
	punch := sealUDPDatagram(nil, c.sendAEAD, c.flowID, seq, nil)
	_, _ = c.conn.Write(punch)
	return c, nil
}

func (c *lanClientUDPConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(p) > MaxDatagramPayload+64 {
		return 0, io.ErrShortBuffer
	}
	seq := c.sendSeq.Add(1)
	wire := sealUDPDatagram(nil, c.sendAEAD, c.flowID, seq, p)
	if _, err := c.conn.Write(wire); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *lanClientUDPConn) Read(p []byte) (int, error) {
	c.recvMu.Lock()
	defer c.recvMu.Unlock()
	for {
		n, err := c.conn.Read(c.buf[:])
		if err != nil {
			return 0, err
		}
		var dst []byte
		if len(p) > 0 {
			dst = p[:0:len(p)]
		}
		fid, seq, plain, ok := openUDPDatagram(dst, c.recvAEAD, c.buf[:n])
		if !ok || fid != c.flowID || !c.replay.accept(seq) || len(plain) == 0 {
			continue
		}
		if len(plain) > len(p) {
			return copy(p, plain), io.ErrShortBuffer
		}
		if len(p) > 0 && &plain[0] != &p[0] {
			copy(p, plain)
		}
		return len(plain), nil
	}
}

func (c *lanClientUDPConn) Close() error                       { return c.conn.Close() }
func (c *lanClientUDPConn) LocalAddr() net.Addr                { return c.conn.LocalAddr() }
func (c *lanClientUDPConn) RemoteAddr() net.Addr               { return c.conn.RemoteAddr() }
func (c *lanClientUDPConn) SetDeadline(t time.Time) error      { return c.conn.SetDeadline(t) }
func (c *lanClientUDPConn) SetReadDeadline(t time.Time) error  { return c.conn.SetReadDeadline(t) }
func (c *lanClientUDPConn) SetWriteDeadline(t time.Time) error { return c.conn.SetWriteDeadline(t) }
