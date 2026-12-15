//go:build darwin && !ios

package desktop

import (
	"bytes"
	"context"
	"image/jpeg"
	"os"
	"testing"
	"time"

	"miya/internal/desktopvideo"
)

func TestWindowNeverOpensDisplayStream(t *testing.T) {
	if NewFrameSource(&Display{ID: 1}, &Window{}) != nil {
		t.Fatal("window lease acquired a display source")
	}
}

// Reads display buffers in memory only. No image, window title, ID or other
// desktop content is written to the log or disk. Does not send input.
func TestNativeDesktopStream(t *testing.T) {
	if os.Getenv("MIYA_DESKTOP_CAPTURE_PROBE") != "1" {
		t.Skip("opt-in live display probe")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, codec := range []string{"", desktopvideo.H264, desktopvideo.HEVC} {
		t.Run("capture-"+codec, func(t *testing.T) {
			s := NewFrameSource(nil, nil).(*liveDisplay)
			defer s.Close()
			decoder := desktopvideo.NewDecoder()
			defer decoder.Close()
			opts := FrameOptions{MaxEdge: 1920, Quality: 88, HideCursor: true, Codec: codec}
			start := time.Now()
			var total, count int
			for {
				b, err := s.Next(ctx, opts)
				if err != nil {
					t.Fatal(err)
				}
				if !s.retryAt.IsZero() || s.jpegOnly {
					t.Fatal("native path fell back")
				}
				if len(b) > 0 {
					if codec != "" && count == 0 && !desktopvideo.IsKeyFrame(b) {
						t.Fatal("missing first video key frame")
					}
					if !desktopvideo.IsVideo(b) {
						if _, err := jpeg.DecodeConfig(bytes.NewReader(b)); err != nil {
							t.Fatal(err)
						}
					} else {
						if _, err := decoder.Decode(b); err != nil {
							t.Fatal(err)
						}
					}
					count++
					total += len(b)
				}
				if time.Since(start) > 1200*time.Millisecond {
					break
				}
				select {
				case <-s.Changes():
				case <-time.After(100 * time.Millisecond):
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			if count == 0 {
				t.Fatal("no decoded frames")
			}
			t.Logf("%d frames, %d bytes in %v", count, total, time.Since(start))
			opts.MaxEdge = 1280
			if data, err := s.Next(ctx, opts); err != nil || len(data) == 0 || !s.retryAt.IsZero() {
				t.Fatalf("resize: %v", err)
			}
			if codec == desktopvideo.HEVC {
				// Force a transient capture failure, then expire the cooldown.
				if data, err := s.poll(ctx, opts, context.DeadlineExceeded); err != nil || len(data) == 0 || s.retryAt.IsZero() || s.native != nil {
					t.Fatalf("snapshot recovery: %v", err)
				}
				s.retryAt = time.Now().Add(-time.Second)
				if data, err := s.Next(ctx, opts); err != nil || !desktopvideo.IsKeyFrame(data) || !s.retryAt.IsZero() {
					t.Fatalf("restart after snapshot fallback: %v", err)
				}
			}
			if name := CursorShape(); name == "" {
				t.Fatal("no cursor shape")
			}
		})
	}
}
