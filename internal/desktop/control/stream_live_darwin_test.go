//go:build darwin && !ios

package control

import (
	"bytes"
	"context"
	"image/jpeg"
	"os"
	"slices"
	"testing"
	"time"

	"miya/internal/desktop"
	"miya/internal/desktopvideo"
)

// Opt-in read-only measurement from the real display through a local TLS
// connection into the decoder. No input is sent and no pixels are persisted.
// A static desktop naturally yields fewer (or no) frames after startup.
func TestLiveStreamMetrics(t *testing.T) {
	if os.Getenv("MIYA_DESKTOP_CAPTURE_PROBE") != "1" {
		t.Skip("opt-in live stream measurement")
	}
	for _, route := range []string{"websocket", "webrtc"} {
		t.Run(route, func(t *testing.T) {
			t.Setenv("MIYA_DESKTOP_WEBRTC", "1")
			d, token, _ := mockDesktop(t)
			d.AllowPick(token)
			d.NewFrameSource = desktop.NewFrameSource
			d.CaptureFrame = desktop.CaptureFrame
			d.CursorShape = desktop.CursorShape
			d.Locked = desktop.ScreenLocked
			c := pairedTLS(t, d, token)
			defer c.CloseIdleConnections()
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if err := c.Start(ctx); err != nil {
				t.Fatal(err)
			}
			open := c.OpenFrameStreamWithOptions
			if route == "webrtc" {
				open = c.OpenLANFrameStream
			}
			start := time.Now()
			stream, err := open(ctx, desktop.FrameOptions{Codec: desktopvideo.HEVC, MaxEdge: 1920, Quality: 90, HideCursor: true})
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			if (stream.peer != nil) != (route == "webrtc") {
				t.Fatal("unexpected media route")
			}
			decoder := desktopvideo.NewDecoder()
			defer decoder.Close()
			var first time.Time
			var gaps []time.Duration
			var total int
			var prev time.Time
			for {
				data, notice, err := stream.Receive(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if notice != nil {
					if !notice.Heartbeat && notice.Cursor == "" {
						t.Fatal(notice)
					}
				} else {
					if desktopvideo.IsVideo(data) {
						if _, err := decoder.Decode(data); err != nil {
							t.Fatal(err)
						}
					} else {
						if first.IsZero() {
							t.Fatal("hardware stream fell back")
						}
						if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
							t.Fatal(err)
						}
					}
					now := time.Now()
					if first.IsZero() {
						first = now
					} else {
						gaps = append(gaps, now.Sub(prev))
					}
					prev = now
					total += len(data)
				}
				if !first.IsZero() && time.Since(first) > 3*time.Second {
					break
				}
			}
			elapsed := time.Since(first)
			slices.Sort(gaps)
			var p95 time.Duration
			if len(gaps) > 0 {
				p95 = gaps[len(gaps)*95/100]
			}
			t.Logf("first decoded %s; %.1f frames/s; p95 gap %v; %.2f Mbps", first.Sub(start), float64(len(gaps))/elapsed.Seconds(), p95, float64(total*8)/elapsed.Seconds()/1e6)
		})
	}
}
