package control

import (
	"bytes"
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"miya/internal/desktop"
)

func pairedTLS(t *testing.T, d http.Handler, token string) *Client {
	t.Helper()
	server := httptest.NewTLSServer(d)
	t.Cleanup(server.Close)
	return NewClient(func(ctx context.Context) (net.Conn, error) {
		dial := tls.Dialer{Config: server.Client().Transport.(*http.Transport).TLSClientConfig}
		return dial.DialContext(ctx, "tcp", server.Listener.Addr().String())
	}, token)
}

func TestDesktopRTCNegotiatedMedia(t *testing.T) {
	t.Setenv("MIYA_DESKTOP_WEBRTC", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	d, token, _ := mockDesktop(t)
	d.AllowPick(token)
	frame := bytes.Repeat([]byte{0xa0}, 2<<20)
	d.CaptureFrame = func(context.Context, *desktop.Display, *desktop.Window, desktop.FrameOptions) ([]byte, error) {
		return frame, nil
	}
	client := pairedTLS(t, d, token)
	defer client.CloseIdleConnections()
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	stream, err := client.OpenLANFrameStream(ctx, desktop.FrameOptions{MaxEdge: 1920, Quality: 90})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if stream.peer == nil {
		t.Fatal("did not negotiate LAN media", stream.conn.Subprotocol())
	}
	t.Logf("loopback handshake %s", time.Since(start))
	data, notice, err := stream.Receive(ctx)
	if err != nil || notice != nil || !bytes.Equal(data, frame) {
		t.Fatalf("large ordered message: %d %v %v", len(data), notice, err)
	}
	if err := stream.SendInput(ctx, desktop.Input{Kind: "move", X: .2, Y: .3}, desktop.Display{}); err != nil {
		t.Fatal(err)
	}
	d.Revoke(token)
	// Revocation can race the input or capture loop. Either may report
	// "Remote control ended" before the WebSocket closes.
	for {
		data, notice, err := stream.Receive(ctx)
		if ctx.Err() != nil {
			t.Fatalf("RTC did not close after revocation: %v", ctx.Err())
		}
		if err != nil {
			break
		}
		if len(data) != 0 || notice == nil || notice.Status != http.StatusGone {
			t.Fatalf("unexpected message after revocation: %d bytes, notice %+v", len(data), notice)
		}
	}
}

func TestDesktopRTCDefaultsToWebSocket(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	d, token, _ := mockDesktop(t)
	d.AllowPick(token)
	d.CaptureFrame = func(context.Context, *desktop.Display, *desktop.Window, desktop.FrameOptions) ([]byte, error) {
		return []byte("frame"), nil
	}
	for _, enabled := range []bool{false, true} {
		c := testDesktopClient(t, d, token)
		if enabled {
			t.Setenv("MIYA_DESKTOP_WEBRTC", "1")
		} else {
			t.Setenv("MIYA_DESKTOP_WEBRTC", "")
			c = pairedTLS(t, d, token)
		}
		if err := c.Start(ctx); err != nil {
			t.Fatal(err)
		}
		stream, err := c.OpenLANFrameStream(ctx, desktop.FrameOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if stream.peer != nil || stream.conn.Subprotocol() != streamProtocol {
			t.Fatal("unexpected WebRTC")
		}
		data, _, err := stream.Receive(ctx)
		if err != nil || string(data) != "frame" {
			t.Fatal(err)
		}
		stream.Close()
		c.CloseIdleConnections()
	}
}

func TestDesktopRTCBadHandshakeKeepsWebSocketLease(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	d, token, _ := mockDesktop(t)
	d.AllowPick(token)
	d.CaptureFrame = func(context.Context, *desktop.Display, *desktop.Window, desktop.FrameOptions) ([]byte, error) {
		return []byte("frame"), nil
	}
	// Inject a malformed answer after a successful authenticated upgrade.
	c := pairedTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), rtcProtocol) {
			ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{rtcProtocol}})
			if err != nil {
				return
			}
			defer ws.CloseNow()
			if _, err := readSignal(ctx, ws); err == nil {
				_ = ws.Write(ctx, websocket.MessageText, []byte("{}"))
			}
			return
		}
		d.ServeHTTP(w, r)
	}), token)
	defer c.CloseIdleConnections()
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	stream, err := c.OpenLANFrameStream(ctx, desktop.FrameOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	data, notice, err := stream.Receive(ctx)
	if stream.peer != nil || err != nil || notice != nil || string(data) != "frame" {
		t.Fatal(err, notice)
	}
}
