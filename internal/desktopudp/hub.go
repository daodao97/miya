package desktopudp

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"math"
	"net"
	"sync"
	"time"
)

func mathFloat64bits(f float64) uint64     { return math.Float64bits(f) }
func mathFloat64frombits(b uint64) float64 { return math.Float64frombits(b) }

// Hub matches inbound authenticated datagram flows (from remote.Bridge's
// Tailcat DesktopUDPPort or LAN AES-256-GCM UDP listener) to the exact desktop
// lease stream that issued the one-time 128-bit bind token.
type Hub struct {
	mu      sync.Mutex
	waiters map[[TokenSize]byte]chan net.Conn
}

func NewHub() *Hub {
	return &Hub{waiters: make(map[[TokenSize]byte]chan net.Conn)}
}

// Reserve creates a fresh one-time hex stream token and returns a function that
// waits for the viewer to bind its encrypted UDP datagram socket to this stream.
func (h *Hub) Reserve() (tokenHex string, wait func(context.Context) (net.Conn, error), cancel func(), err error) {
	if h == nil {
		return "", nil, nil, errors.New("desktopudp: hub unavailable")
	}
	var token [TokenSize]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", nil, nil, err
	}
	ch := make(chan net.Conn, 1)
	h.mu.Lock()
	if h.waiters == nil {
		h.waiters = make(map[[TokenSize]byte]chan net.Conn)
	}
	h.waiters[token] = ch
	h.mu.Unlock()

	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			h.mu.Lock()
			if h.waiters[token] == ch {
				delete(h.waiters, token)
			}
			h.mu.Unlock()
			select {
			case late := <-ch:
				if late != nil {
					_ = late.Close()
				}
			default:
			}
		})
	}
	waitFn := func(ctx context.Context) (net.Conn, error) {
		select {
		case c := <-ch:
			once.Do(func() {}) // ownership transferred to caller
			return c, nil
		case <-ctx.Done():
			cleanup()
			return nil, ctx.Err()
		}
	}
	return hex.EncodeToString(token[:]), waitFn, cleanup, nil
}

// Accept reads the initial pktBind handshake from an incoming datagram flow,
// replies with pktBindAck, and hands the connected datagram socket to the
// waiting stream session. Unknown or expired tokens are closed immediately.
func (h *Hub) Accept(conn net.Conn) {
	if h == nil || conn == nil {
		if conn != nil {
			_ = conn.Close()
		}
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 128)
	n, err := conn.Read(buf)
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil || n != 2+TokenSize || buf[0] != wireMagic || buf[1] != pktBind {
		_ = conn.Close()
		return
	}
	var got [TokenSize]byte
	copy(got[:], buf[2:2+TokenSize])

	h.mu.Lock()
	var matched chan net.Conn
	var matchedKey [TokenSize]byte
	for k, ch := range h.waiters {
		if subtle.ConstantTimeCompare(k[:], got[:]) == 1 {
			matched = ch
			matchedKey = k
			delete(h.waiters, matchedKey)
			break
		}
	}
	h.mu.Unlock()
	if matched == nil {
		_ = conn.Close()
		return
	}

	var ack [2 + TokenSize]byte
	ack[0] = wireMagic
	ack[1] = pktBindAck
	copy(ack[2:], got[:])
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, werr := conn.Write(ack[:])
	// Send a second immediate BindAck datagram so a single 25% downlink drop
	// during initial handshake does not cost an extra retry RTT.
	if werr == nil {
		_, _ = conn.Write(ack[:])
	}
	_ = conn.SetWriteDeadline(time.Time{})
	if werr != nil {
		_ = conn.Close()
		return
	}
	select {
	case matched <- conn:
	default:
		_ = conn.Close()
	}
}
