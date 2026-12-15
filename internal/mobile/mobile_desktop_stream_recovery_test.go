package mobile

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/desktopvideo"
	"miya/internal/uiruntime"
)

func TestDesktopStreamRetryBudgetAndCodecFallback(t *testing.T) {
	m := NewMobileApp()
	p := &MobileDesktopPage{
		Active: true, Polling: true, frameStream: true,
		Image:       ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 16, 16))),
		Queue:       []desktop.Input{{Kind: "text", Text: "private"}},
		pointer:     desktopPointer{active: true, liveDragging: true},
		gesture:     desktopGesture{active: true},
		cursorShape: "ibeam",
	}
	if p.canStartDesktopStream() {
		t.Fatal("switching transports during a gesture")
	}
	for i, codec := range []string{desktopvideo.HEVC, desktopvideo.H264, "", ""} {
		start := time.Now()
		// An in-flight poll suppresses network work in this state-machine test.
		m.desktopStreamLost(p, context.DeadlineExceeded, codec, false)
		if p.Image != nil || len(p.Queue) != 0 || p.pointer.active || p.gesture.active || p.cursorShape != "" {
			t.Fatal("disconnect retained stale input or image")
		}
		if !p.frameStream || p.streamState.failures != i+1 {
			t.Fatalf("unexpected state after failure %d: %+v", i+1, p.streamState)
		}
		if i < desktopStreamRetries {
			if !p.canStartDesktopStream() || p.streamRetryAt.Before(start.Add(time.Second<<i)) {
				t.Fatalf("bad retry %d at %v", i+1, p.streamRetryAt)
			}
		} else if p.canStartDesktopStream() {
			t.Fatal("retry budget exhausted, but streaming still eligible")
		}
	}
	if !p.streamState.noHEVC || !p.streamState.noH264 || p.streamState.codec() != "" {
		t.Fatal("failed video decoders were not disabled")
	}
	p.InvalidateTarget()
	if p.streamState != (desktopStreamState{}) || !p.streamRetryAt.IsZero() {
		t.Fatal("retry state crossed a target change")
	}
}

func TestDesktopStreamFirstFrameRecovery(t *testing.T) {
	for _, tc := range []string{"temporary rejection", "heartbeat without picture", "video decode failure"} {
		t.Run(tc, func(t *testing.T) {
			if testing.Short() && tc == "heartbeat without picture" {
				t.Skip("waits for the first-frame timeout")
			}
			preferred := (desktopStreamState{}).codec()
			if tc == "video decode failure" && preferred == "" {
				t.Skip("requires a video decoder")
			}
			var frame bytes.Buffer
			if err := jpeg.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 24, 16)), nil); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), desktopFirstFrameTimeout+5*time.Second)
			defer cancel()
			var dials, polls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Ignore unrelated loopback probes. Every request from the
				// desktop client carries the lease on the desktop origin.
				if r.Host != "desktop" || r.Header.Get("Authorization") != "Bearer test" {
					http.NotFound(w, r)
					return
				}
				switch r.URL.Path {
				case control.Prefix + "/frame":
					polls.Add(1)
					_, _ = w.Write(frame.Bytes())
				case control.Prefix + "/stream":
					first := dials.Add(1) == 1
					if first && tc == "temporary rejection" {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					conn, err := websocket.Accept(w, r, nil)
					if err != nil {
						t.Error(err)
						return
					}
					defer conn.CloseNow()
					if tc == "video decode failure" {
						if offer := r.URL.Query().Get("codec"); (offer == preferred) != first {
							t.Errorf("incorrect codec on first=%t: %q, preferred %q", first, offer, preferred)
						}
						if first {
							// A predicted frame without a preceding keyframe cannot decode.
							tag := "avc1"
							if preferred == desktopvideo.HEVC {
								tag = "hvc1"
							}
							_ = conn.Write(ctx, websocket.MessageBinary, []byte(tag+"\x00\x00\x00\x00\x02\x01\x01"))
							_, _, _ = conn.Read(ctx)
							return
						}
					}
					if first {
						for {
							if err := conn.Write(ctx, websocket.MessageText, []byte(`{"heartbeat":true}`)); err != nil {
								return
							}
							if _, _, err := conn.Read(ctx); err != nil {
								return
							}
							if !control.Wait(ctx, 200*time.Millisecond) {
								return
							}
						}
					}
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"cursor":"ibeam"}`))
					_ = conn.Write(ctx, websocket.MessageBinary, frame.Bytes())
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{"Status":423}`))
					_ = conn.Write(ctx, websocket.MessageBinary, frame.Bytes())
					<-ctx.Done()
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client := control.NewClient(func(ctx context.Context) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
			}, "test")
			defer client.CloseIdleConnections()
			posts := make(chan func(), 16)
			old := uiruntime.RunOnMain
			uiruntime.RunOnMain = func(f func()) { posts <- f }
			defer func() { cancel(); uiruntime.RunOnMain = old }()
			m := NewMobileApp()
			p := &MobileDesktopPage{Client: client, Ctx: ctx, Cancel: cancel, Active: true, frameStream: true, Trackpad: true}
			m.DesktopPage = p
			m.DesktopPoll(p)
			sawPollFrame, sawLock := false, false
			for p.stream == nil || !sawLock || p.Unlock.Locked {
				select {
				case f := <-posts:
					f()
					if p.Unlock.Locked {
						if p.Image != nil || p.stream == nil {
							t.Fatal("lock did not hide the image or closed the stream")
						}
						sawLock = true
					}
					if p.Image != nil && p.streamCtx == nil {
						sawPollFrame = true
					}
				case <-ctx.Done():
					t.Fatalf("stream did not recover, dials=%d polls=%d", dials.Load(), polls.Load())
				}
			}
			if !sawPollFrame || dials.Load() != 2 || polls.Load() == 0 || p.Image == nil || p.cursorShape != "ibeam" {
				t.Fatalf("failed to recover through polling, dials=%d polls=%d cursor=%q", dials.Load(), polls.Load(), p.cursorShape)
			}
		})
	}
}
