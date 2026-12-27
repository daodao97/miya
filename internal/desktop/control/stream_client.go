package control

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"miya/internal/desktop"
	"miya/internal/desktoprtc"
	"miya/internal/desktopudp"
)

type wsReadResult struct {
	kind websocket.MessageType
	data []byte
	err  error
}

type FrameStream struct {
	conn      *websocket.Conn
	writeMu   sync.Mutex
	peer      *desktoprtc.Peer
	udp       *desktopudp.ViewerSession
	udpActive atomic.Bool
	wsCh      chan wsReadResult
	wsStop    context.CancelFunc
}

func (c *Client) OpenFrameStream(ctx context.Context) (*FrameStream, error) {
	return c.OpenFrameStreamWithOptions(ctx, desktop.FrameOptions{})
}

func (c *Client) OpenFrameStreamWithOptions(ctx context.Context, options desktop.FrameOptions) (*FrameStream, error) {
	allowUDP := c.dialUDP != nil
	stream, err := c.openFrameStream(ctx, options, false, allowUDP)
	if err != nil && allowUDP && ctx.Err() == nil && Status(err) == 0 {
		return c.openFrameStream(ctx, options, false, false)
	}
	return stream, err
}

func (c *Client) openFrameStream(ctx context.Context, options desktop.FrameOptions, lan, allowUDP bool) (*FrameStream, error) {
	var sockets rtcAddresses
	protocols := []string{streamProtocol}
	if lan {
		protocols = []string{rtcProtocol, streamProtocol}
		ctx = sockets.trace(ctx)
	}
	if allowUDP && c.dialUDP != nil {
		protocols = append([]string{udpProtocol}, protocols...)
	}
	endpoint := "ws://desktop" + Prefix + "/stream"
	query := url.Values{}
	if options.MaxEdge >= MinFrameEdge && options.MaxEdge <= MaxFrameEdge && options.Quality >= 50 && options.Quality <= 90 {
		query.Set("maxEdge", strconv.Itoa(options.MaxEdge))
		query.Set("quality", strconv.Itoa(options.Quality))
	}
	if options.HideCursor {
		query.Set("hideCursor", "1")
	}
	if options.DataSaver {
		query.Set("saver", "1")
	}
	if options.Codec != "" {
		query.Set("codec", options.Codec)
	}
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	conn, resp, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{
		Subprotocols: protocols,
		HTTPClient:   c.http,
		HTTPHeader:   http.Header{"Authorization": {"Bearer " + c.token}},
	})
	if err != nil {
		if resp != nil {
			return nil, &HTTPError{Status: resp.StatusCode, Message: tr("Unable to connect to your Mac. Check that it is online and retry.")}
		}
		return nil, err
	}
	conn.SetReadLimit(desktopClientMaxBody)
	stream := &FrameStream{conn: conn}
	switch conn.Subprotocol() {
	case udpProtocol:
		if err := connectUDPClient(ctx, conn, c.dialUDP, stream); err != nil {
			stream.Close()
			return nil, err
		}
	case rtcProtocol:
		stream.peer, err = connectMedia(ctx, conn, sockets, false)
		if err != nil {
			stream.Close()
			return nil, err
		}
	}
	return stream, nil
}

func (s *FrameStream) writeText(ctx context.Context, data []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.conn.Write(ctx, websocket.MessageText, data)
}

func (s *FrameStream) HasUDP() bool {
	return s != nil && s.udpActive.Load()
}

func (s *FrameStream) HasFastUDPInput() bool {
	return s.HasUDP()
}

func (s *FrameStream) TakeVideoDiscontinuity() bool {
	return s != nil && s.udp != nil && s.udp.TakeVideoGap()
}

func (s *FrameStream) RequestKeyFrame() {
	if s != nil && s.udp != nil && s.udpActive.Load() {
		s.udp.RequestKeyFrame()
	}
}

func (s *FrameStream) Close() {
	s.udpActive.Store(false)
	if s.wsStop != nil {
		s.wsStop()
	}
	_ = s.conn.CloseNow()
	if s.udp != nil {
		_ = s.udp.Close()
	}
	if s.peer != nil {
		s.peer.Close()
	}
}

func (s *FrameStream) handleWebSocketMessage(ctx context.Context, kind websocket.MessageType, data []byte) ([]byte, *StreamNotice, bool, error) {
	if kind == websocket.MessageBinary {
		if s.peer != nil {
			if len(data) != 0 {
				return nil, nil, false, fmt.Errorf("unexpected desktop payload")
			}
			readCtx, stop := context.WithTimeout(ctx, 2*time.Second)
			var err error
			data, err = s.peer.Receive(readCtx)
			stop()
			if err != nil {
				return nil, nil, false, err
			}
		}
		if err := s.writeText(ctx, []byte("ack")); err != nil {
			return nil, nil, false, err
		}
		return data, nil, false, nil
	}
	var notice StreamNotice
	if err := json.Unmarshal(data, &notice); err != nil {
		return nil, nil, false, err
	}
	if notice.UDPFallback {
		if s.udpActive.Swap(false) && s.udp != nil {
			_ = s.udp.Close()
		}
		return nil, nil, true, nil
	}
	if notice.Heartbeat {
		if !s.udpActive.Load() {
			if err := s.writeText(ctx, []byte("ack")); err != nil {
				return nil, nil, false, err
			}
		}
	}
	return nil, &notice, false, nil
}

func (s *FrameStream) Receive(ctx context.Context) ([]byte, *StreamNotice, error) {
	if s.wsCh == nil {
		for {
			kind, data, err := s.conn.Read(ctx)
			if err != nil {
				return nil, nil, err
			}
			frame, notice, skip, err := s.handleWebSocketMessage(ctx, kind, data)
			if skip {
				continue
			}
			return frame, notice, err
		}
	}

	for {
		if s.udpActive.Load() && s.udp != nil {
			select {
			case frame := <-s.udp.Frames():
				return frame, nil, nil
			case ev, ok := <-s.wsCh:
				if !ok {
					return nil, nil, io.EOF
				}
				if ev.err != nil {
					return nil, nil, ev.err
				}
				frame, notice, skip, err := s.handleWebSocketMessage(ctx, ev.kind, ev.data)
				if skip {
					continue
				}
				return frame, notice, err
			case <-s.udp.Done():
				s.udpActive.Store(false)
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
			continue
		}

		select {
		case ev, ok := <-s.wsCh:
			if !ok {
				return nil, nil, io.EOF
			}
			if ev.err != nil {
				return nil, nil, ev.err
			}
			frame, notice, skip, err := s.handleWebSocketMessage(ctx, ev.kind, ev.data)
			if skip {
				continue
			}
			return frame, notice, err
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
}

func (s *FrameStream) SendInput(ctx context.Context, in desktop.Input, display desktop.Display) error {
	if err := in.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(desktopInputRequest{Input: in, DisplayID: display.ID, DisplayUUID: display.UUID})
	if err != nil {
		return err
	}
	if s.udpActive.Load() && s.udp != nil {
		switch in.Kind {
		case "move", "dragMove":
			return s.udp.SendMove(data)
		case "scroll":
			return s.udp.SendScroll(in.DeltaX, in.DeltaY, in.X, in.Y, display.ID, display.UUID)
		default:
			return s.udp.SendReliable(data)
		}
	}
	return s.writeText(ctx, data)
}

func (s *FrameStream) SetOptions(ctx context.Context, options desktop.FrameOptions) error {
	if options.MaxEdge <= 0 || options.Quality <= 0 {
		return nil
	}
	edge := max(MinFrameEdge, min(MaxFrameEdge, options.MaxEdge))
	quality := max(50, min(90, options.Quality))
	msg := fmt.Appendf(nil, "opts %d %d", edge, quality)
	if s.conn.Subprotocol() != "" {
		msg = fmt.Appendf(msg, " %t %t", options.HideCursor, options.DataSaver)
	}
	return s.writeText(ctx, msg)
}

// ReportDecode is opt-in. Older servers interpret every unknown message as input.
func (s *FrameStream) ReportDecode(ctx context.Context, elapsed time.Duration) error {
	if s.conn.Subprotocol() == "" {
		return nil
	}
	if s.udpActive.Load() && s.udp != nil {
		s.udp.ReportDecode(elapsed)
		return nil
	}
	return s.writeText(ctx, fmt.Appendf(nil, "decode %d", elapsed.Microseconds()))
}
