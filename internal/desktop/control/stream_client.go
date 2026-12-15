package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/coder/websocket"

	"miya/internal/desktop"
	"miya/internal/desktoprtc"
)

type FrameStream struct {
	conn *websocket.Conn
	peer *desktoprtc.Peer
}

func (c *Client) OpenFrameStream(ctx context.Context) (*FrameStream, error) {
	return c.OpenFrameStreamWithOptions(ctx, desktop.FrameOptions{})
}

func (c *Client) OpenFrameStreamWithOptions(ctx context.Context, options desktop.FrameOptions) (*FrameStream, error) {
	return c.openFrameStream(ctx, options, false)
}

func (c *Client) openFrameStream(ctx context.Context, options desktop.FrameOptions, lan bool) (*FrameStream, error) {
	var sockets rtcAddresses
	protocols := []string{streamProtocol}
	if lan {
		protocols = []string{rtcProtocol, streamProtocol}
		ctx = sockets.trace(ctx)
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
	if conn.Subprotocol() == rtcProtocol {
		stream.peer, err = connectMedia(ctx, conn, sockets, false)
		if err != nil {
			stream.Close()
			return nil, err
		}
	}
	return stream, nil
}

func (s *FrameStream) Close() {
	_ = s.conn.CloseNow()
	if s.peer != nil {
		s.peer.Close()
	}
}

func (s *FrameStream) Receive(ctx context.Context) ([]byte, *StreamNotice, error) {
	kind, data, err := s.conn.Read(ctx)
	if err != nil {
		return nil, nil, err
	}
	if kind == websocket.MessageBinary {
		if s.peer != nil {
			if len(data) != 0 {
				return nil, nil, fmt.Errorf("unexpected desktop payload")
			}
			readCtx, stop := context.WithTimeout(ctx, 2*time.Second)
			data, err = s.peer.Receive(readCtx)
			stop()
			if err != nil {
				return nil, nil, err
			}
		}
		if err := s.conn.Write(ctx, websocket.MessageText, []byte("ack")); err != nil {
			return nil, nil, err
		}
		return data, nil, nil
	}
	var notice StreamNotice
	if err := json.Unmarshal(data, &notice); err != nil {
		return nil, nil, err
	}
	if notice.Heartbeat {
		if err := s.conn.Write(ctx, websocket.MessageText, []byte("ack")); err != nil {
			return nil, nil, err
		}
	}
	return nil, &notice, nil
}

func (s *FrameStream) SendInput(ctx context.Context, in desktop.Input, display desktop.Display) error {
	if err := in.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(desktopInputRequest{Input: in, DisplayID: display.ID, DisplayUUID: display.UUID})
	if err != nil {
		return err
	}
	return s.conn.Write(ctx, websocket.MessageText, data)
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
	return s.conn.Write(ctx, websocket.MessageText, msg)
}

// ReportDecode is opt-in. Older servers interpret every unknown message as input.
func (s *FrameStream) ReportDecode(ctx context.Context, elapsed time.Duration) error {
	if s.conn.Subprotocol() == "" {
		return nil
	}
	return s.conn.Write(ctx, websocket.MessageText, fmt.Appendf(nil, "decode %d", elapsed.Microseconds()))
}
