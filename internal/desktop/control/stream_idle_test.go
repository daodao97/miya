package control

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"miya/internal/desktop"
)

type idleSource struct {
	ready                  chan struct{}
	calls, encodes, closed atomic.Int32
	scene                  atomic.Int32
	last                   int32
}

func (s *idleSource) Changes() <-chan struct{} { return s.ready }
func (s *idleSource) Close()                   { s.closed.Add(1); s.last = 0 }
func (s *idleSource) Next(ctx context.Context, opts desktop.FrameOptions) ([]byte, error) {
	s.calls.Add(1)
	next := s.scene.Load()
	if s.last == next {
		return nil, nil
	}
	s.last = next
	s.encodes.Add(1)
	return fmt.Appendf(nil, "scene %d", next), nil
}

func TestStreamIdleHeartbeatAndChange(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprintf("legacy-%v", legacy), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			d, token, _ := mockDesktop(t)
			d.AllowPick(token)
			s := &idleSource{ready: make(chan struct{}, 1)}
			s.scene.Store(1)
			d.NewFrameSource = func(*desktop.Display, *desktop.Window) desktop.FrameSource { return s }
			d.CaptureFrame = func(context.Context, *desktop.Display, *desktop.Window, desktop.FrameOptions) ([]byte, error) {
				panic("unexpected snapshot")
			}
			c := testDesktopClient(t, d, token)
			if err := c.Start(ctx); err != nil {
				t.Fatal(err)
			}
			var stream *FrameStream
			if legacy {
				ws, _, err := websocket.Dial(ctx, "ws://desktop"+Prefix+"/stream", &websocket.DialOptions{HTTPClient: c.http, HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
				if err != nil {
					t.Fatal(err)
				}
				stream = &FrameStream{conn: ws}
			} else {
				var err error
				stream, err = c.OpenFrameStream(ctx)
				if err != nil {
					t.Fatal(err)
				}
			}
			defer stream.Close()
			data, notice, err := stream.Receive(ctx)
			if err != nil || notice != nil || string(data) != "scene 1" {
				t.Fatal(string(data), notice, err)
			}
			data, notice, err = stream.Receive(ctx)
			if err != nil || legacy && (notice != nil || string(data) != "scene 1") || !legacy && (notice == nil || !notice.Heartbeat || len(data) > 0) {
				t.Fatal(string(data), notice, err)
			}
			if s.encodes.Load() != 1 || s.calls.Load() > 5 {
				t.Fatalf("idle calls %d encodes %d", s.calls.Load(), s.encodes.Load())
			}
			s.scene.Store(2)
			s.ready <- struct{}{}
			changeCtx, stop := context.WithTimeout(ctx, 400*time.Millisecond)
			defer stop()
			data, notice, err = stream.Receive(changeCtx)
			if err != nil || notice != nil || string(data) != "scene 2" {
				t.Fatal(string(data), notice, err)
			}
			t.Logf("captures %d, encodes %d with two different scenes", s.calls.Load(), s.encodes.Load())
			d.Revoke(token)
			for s.closed.Load() == 0 && Wait(ctx, 5*time.Millisecond) {
			}
			if s.closed.Load() == 0 {
				t.Fatal("source outlived lease")
			}
		})
	}
}

func TestStreamLockClearsRetainedPixels(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	d, token, _ := mockDesktop(t)
	d.AllowPick(token)
	s := &idleSource{ready: make(chan struct{}, 1)}
	s.scene.Store(1)
	d.NewFrameSource = func(*desktop.Display, *desktop.Window) desktop.FrameSource { return s }
	d.CaptureFrame = func(context.Context, *desktop.Display, *desktop.Window, desktop.FrameOptions) ([]byte, error) {
		panic("unexpected snapshot")
	}
	var locked atomic.Bool
	d.Locked = func() (bool, error) { return locked.Load(), nil }
	c := testDesktopClient(t, d, token)
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	stream, err := c.OpenFrameStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if data, _, err := stream.Receive(ctx); err != nil || string(data) != "scene 1" {
		t.Fatal(err)
	}
	locked.Store(true)
	s.ready <- struct{}{}
	if data, n, err := stream.Receive(ctx); err != nil || data != nil || n == nil || n.Status != 423 || s.closed.Load() == 0 {
		t.Fatal(data, n, err)
	}
	if err := c.InputForDisplay(ctx, desktop.Input{Kind: "click", X: .5, Y: .5}, desktop.Display{}); Status(err) != 409 {
		t.Fatal("stale input", err)
	}
	locked.Store(false)
	if data, n, err := stream.Receive(ctx); err != nil || n != nil || string(data) != "scene 1" || s.encodes.Load() != 2 {
		t.Fatal(data, n, err)
	}
}

func TestStreamCursorAndCodecOptions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	d, token, _ := mockDesktop(t)
	d.AllowPick(token)
	d.CursorShape = func() string { return "text" }
	d.CaptureFrame = func(_ context.Context, _ *desktop.Display, _ *desktop.Window, o desktop.FrameOptions) ([]byte, error) {
		return fmt.Appendf(nil, "%s %t %t", o.Codec, o.HideCursor, o.DataSaver), nil
	}
	c := testDesktopClient(t, d, token)
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	opts := desktop.FrameOptions{MaxEdge: 1280, Quality: 72, HideCursor: true, DataSaver: true, Codec: "h264"}
	stream, err := c.OpenFrameStreamWithOptions(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if data, n, err := stream.Receive(ctx); err != nil || n != nil || string(data) != "h264 true true" {
		t.Fatal(string(data), n, err)
	}
	if data, n, err := stream.Receive(ctx); err != nil || n == nil || n.Cursor != "text" || data != nil {
		t.Fatal(data, n, err)
	}
	if err := stream.ReportDecode(ctx, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	opts.HideCursor, opts.DataSaver = false, false
	if err := stream.SetOptions(ctx, opts); err != nil {
		t.Fatal(err)
	}
	if data, n, err := stream.Receive(ctx); err != nil || n != nil || string(data) != "h264 false false" {
		t.Fatal(string(data), n, err)
	}
}

func TestStreamDecoderFeedbackAndSaver(t *testing.T) {
	target := streamTarget{options: desktop.FrameOptions{Codec: "hevc"}}
	opts, ok := parseStreamOptions([]byte("2560 90 true true"))
	if !ok || !target.set(opts) {
		t.Fatal("no option change")
	}
	req, changed := target.take()
	var q streamQuality
	saver := q.sharpOptions(req)
	if !changed || saver.MaxEdge != 1280 || saver.Quality != 72 || saver.FPS() != 20 || !saver.HideCursor || saver.Codec != "hevc" {
		t.Fatal(saver)
	}
	if _, ok := parseStreamOptions([]byte("2560 90 typo true")); ok {
		t.Fatal("bad options accepted")
	}
	target.report(30 * time.Millisecond)
	if target.congestion(saver.FPS()) != 0 {
		t.Fatal("saver decoder should keep up")
	}
	for range 4 {
		q.observe(target.congestion(60))
	}
	if q.level != 1 {
		t.Fatal("decoder lag did not reduce resolution")
	}
	target.reported = time.Now().Add(-3 * time.Second)
	for range 10 {
		q.observe(target.congestion(60))
	}
	if q.level != 0 {
		t.Fatal("stale feedback limited stream")
	}
}

func TestStreamDisconnectReleasesDrag(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	d, token, _ := mockDesktop(t)
	d.AllowPick(token)
	inputs := make(chan string, 3)
	d.Input = func(in desktop.Input) error { inputs <- in.Kind; return nil }
	d.CaptureFrame = func(context.Context, *desktop.Display, *desktop.Window, desktop.FrameOptions) ([]byte, error) {
		return []byte("frame"), nil
	}
	client := testDesktopClient(t, d, token)
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	stream, err := client.OpenFrameStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := stream.Receive(ctx); err != nil {
		t.Fatal(err)
	}
	if err := stream.SendInput(ctx, desktop.Input{Kind: "dragStart", X: .4, Y: .5}, desktop.Display{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"dragStart", "dragEnd"} {
		select {
		case got := <-inputs:
			if got != want {
				t.Fatal(got)
			}
		case <-ctx.Done():
			t.Fatal("missing", want)
		}
		if want == "dragStart" {
			stream.Close()
		}
	}
}

func TestDesktopLockBeforeNextHeartbeat(t *testing.T) {
	d, token, calls := mockDesktop(t)
	var locked atomic.Bool
	d.Locked = func() (bool, error) { return locked.Load(), nil }
	c := testDesktopClient(t, d, token)
	ctx := context.Background()
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Frame(ctx); err != nil {
		t.Fatal(err)
	}
	locked.Store(true)
	input := desktop.Input{Kind: "click", X: .5, Y: .5}
	if err := c.InputForDisplay(ctx, input, desktop.Display{}); Status(err) != 423 {
		t.Fatal(err)
	}
	locked.Store(false)
	if err := c.InputForDisplay(ctx, input, desktop.Display{}); Status(err) != 409 {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("stale gesture reached the host")
	}
}

type countingSource struct{ count atomic.Int32 }

func (s *countingSource) Changes() <-chan struct{} { return nil }
func (s *countingSource) Close()                   {}
func (s *countingSource) Next(context.Context, desktop.FrameOptions) ([]byte, error) {
	return fmt.Appendf(nil, "frame %d", s.count.Add(1)), nil
}

func TestStreamVideoCreditBound(t *testing.T) {
	for _, tc := range []struct {
		name  string
		saver bool
		limit int
	}{{"normal", false, videoFrameCredits}, {"saver", true, streamFrameCredits}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			d, token, _ := mockDesktop(t)
			d.AllowPick(token)
			s := new(countingSource)
			d.NewFrameSource = func(*desktop.Display, *desktop.Window) desktop.FrameSource { return s }
			d.CaptureFrame = func(context.Context, *desktop.Display, *desktop.Window, desktop.FrameOptions) ([]byte, error) {
				panic("unexpected snapshot")
			}
			c := testDesktopClient(t, d, token)
			if err := c.Start(ctx); err != nil {
				t.Fatal(err)
			}
			opts := desktop.FrameOptions{MaxEdge: 1280, Quality: 72, Codec: "hevc", DataSaver: tc.saver}
			stream, err := c.OpenFrameStreamWithOptions(ctx, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			for range tc.limit {
				if _, _, err := stream.conn.Read(ctx); err != nil {
					t.Fatal(err)
				}
			}
			Wait(ctx, 2*time.Second/time.Duration(opts.FPS()))
			if n := int(s.count.Load()); n != tc.limit {
				t.Fatalf("produced %d frames without ACK, want %d", n, tc.limit)
			}
			if err := stream.conn.Write(ctx, websocket.MessageText, []byte("ack")); err != nil {
				t.Fatal(err)
			}
			if _, frame, err := stream.conn.Read(ctx); err != nil || string(frame) != fmt.Sprintf("frame %d", tc.limit+1) {
				t.Fatalf("resume: %s %v", frame, err)
			}
		})
	}
}
