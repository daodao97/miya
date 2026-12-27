package control

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"os"
	"time"

	"github.com/coder/websocket"

	"miya/internal/desktop"
	"miya/internal/desktoprtc"
)

const rtcProtocol = "miya.frames.rtc.v1"
const rtcSetupTimeout = 2 * time.Second

// Only the already paired LAN connection can negotiate a separate media path.
// The encrypted WebSocket stays authoritative for ordering, notices, input,
// credit and cancellation. Never accept addresses from signalling messages.
type rtcAddresses struct{ local, remote netip.Addr }

func (a *rtcAddresses) trace(ctx context.Context) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		a.local = socketIP(info.Conn.LocalAddr().String())
		a.remote = socketIP(info.Conn.RemoteAddr().String())
	}})
}

func socketIP(addr string) netip.Addr {
	a, err := netip.ParseAddrPort(addr)
	if err != nil {
		return netip.Addr{}
	}
	return a.Addr().Unmap()
}

func hostProtocols(r *http.Request, display bool) ([]string, rtcAddresses) {
	var a rtcAddresses
	if display && r.TLS != nil && os.Getenv("MIYA_DESKTOP_WEBRTC") == "1" {
		if addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
			a.local = socketIP(addr.String())
			a.remote = socketIP(r.RemoteAddr)
			if a.local.Is4() && a.remote.Is4() && (a.local.IsPrivate() && a.remote.IsPrivate() || a.local.IsLoopback() && a.remote.IsLoopback()) {
				return []string{rtcProtocol, streamProtocol}, a
			}
		}
	}
	return []string{streamProtocol}, a
}

func readSignal(ctx context.Context, c *websocket.Conn) ([]byte, error) {
	typ, data, err := c.Read(ctx)
	if err != nil {
		return nil, err
	}
	if typ != websocket.MessageText || len(data) > 512 || len(data) == 0 {
		return nil, errors.New("invalid desktop handshake")
	}
	return data, nil
}

func connectMedia(ctx context.Context, c *websocket.Conn, a rtcAddresses, host bool) (*desktoprtc.Peer, error) {
	ctx, cancel := context.WithTimeout(ctx, rtcSetupTimeout)
	defer cancel()
	var peer *desktoprtc.Peer
	var signal []byte
	var err error
	if host {
		if signal, err = readSignal(ctx, c); err == nil {
			peer, signal, err = desktoprtc.Answer(ctx, a.local, a.remote, signal)
		}
	} else {
		peer, signal, err = desktoprtc.Offer(ctx, a.local, a.remote)
	}
	if err == nil {
		err = c.Write(ctx, websocket.MessageText, signal)
	}
	if err == nil && !host {
		if signal, err = readSignal(ctx, c); err == nil {
			err = peer.Accept(ctx, signal)
		}
	}
	if err == nil {
		err = peer.Wait(ctx)
	}
	if err != nil {
		if peer != nil {
			peer.Close()
		}
		return nil, err
	}
	return peer, nil
}

// OpenLANFrameStream falls back on the same client and lease. A failed ICE
// or UDP negotiation cannot disable WebSocket streaming or grant another desktop.
func (c *Client) OpenLANFrameStream(ctx context.Context, opts desktop.FrameOptions) (*FrameStream, error) {
	if c.dialUDP != nil {
		stream, err := c.openFrameStream(ctx, opts, true, true)
		if err == nil || ctx.Err() != nil || Status(err) != 0 {
			return stream, err
		}
	}
	stream, err := c.openFrameStream(ctx, opts, true, false)
	if err != nil && ctx.Err() == nil && Status(err) == 0 {
		return c.openFrameStream(ctx, opts, false, false)
	}
	return stream, err
}

func writeFrame(ctx context.Context, c *websocket.Conn, peer *desktoprtc.Peer, data []byte) error {
	if peer == nil {
		return c.Write(ctx, websocket.MessageBinary, data)
	}
	// Reserve the frame's place among ordered lock/cursor notices BEFORE
	// sending. The SCTP receive window can be smaller than a single frame.
	if err := c.Write(ctx, websocket.MessageBinary, nil); err != nil {
		return err
	}
	return peer.Send(ctx, data)
}
