//go:build darwin && !ios

package control

import (
	"context"
	"errors"
	"image"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"miya/internal/desktop"
	"miya/internal/desktopvideo"
	"miya/internal/desktopvideo/videotest"
)

// Pace synthetic motion independently of the encoder. Missed ticks coalesce
// into a single pending frame just like the live display source.
type pacedVideo struct {
	frames     [8]uintptr
	encoder    *desktopvideo.Encoder
	next       int
	pending    atomic.Bool
	wake, done chan struct{}
	sent       chan time.Time
	close      sync.Once
}

func (p *pacedVideo) run() {
	tick := time.NewTicker(time.Second / 60)
	defer tick.Stop()
	for {
		select {
		case <-p.done:
			return
		case <-tick.C:
			p.pending.Store(true)
			select {
			case p.wake <- struct{}{}:
			default:
			}
		}
	}
}

func (p *pacedVideo) Changes() <-chan struct{} { return p.wake }
func (p *pacedVideo) Close() {
	p.close.Do(func() { p.encoder.Close(); close(p.done) })
}
func (p *pacedVideo) Next(ctx context.Context, opts desktop.FrameOptions) ([]byte, error) {
	if opts.Codec != desktopvideo.HEVC || opts.FPS() != 60 {
		return nil, errors.New("unexpected negotiated profile")
	}
	if !p.pending.Swap(false) {
		return nil, nil
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case p.sent <- time.Now():
	}
	frame := p.frames[p.next%len(p.frames)]
	p.next++
	return p.encoder.Encode(frame, false)
}

// TestFixedStreamMetrics measures encoding, local transport and decoding.
// Screen recording, Wi-Fi and painting to a display are outside this test.
func TestFixedStreamMetrics(t *testing.T) {
	if os.Getenv("MIYA_DESKTOP_STREAM_METRICS") != "1" {
		t.Skip("opt-in 1080p hardware measurement")
	}
	frames := videotest.Scroll1080(t)
	t.Setenv("MIYA_DESKTOP_WEBRTC", "1")
	for _, route := range []string{"websocket", "webrtc"} {
		t.Run(route, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			d, token, _ := mockDesktop(t)
			d.AllowPick(token)
			encoder, err := desktopvideo.NewEncoder(desktopvideo.HEVC, 1920, 1080, 60, 10_000_000)
			if err != nil {
				t.Fatal(err)
			}
			p := &pacedVideo{frames: frames, encoder: encoder, wake: make(chan struct{}, 1), done: make(chan struct{}), sent: make(chan time.Time, videoFrameCredits+1)}
			defer p.Close()
			d.NewFrameSource = func(*desktop.Display, *desktop.Window) desktop.FrameSource {
				p.pending.Store(true)
				go p.run()
				return p
			}
			d.CaptureFrame = func(context.Context, *desktop.Display, *desktop.Window, desktop.FrameOptions) ([]byte, error) {
				return nil, errors.New("synthetic source unavailable")
			}
			c := pairedTLS(t, d, token)
			defer c.CloseIdleConnections()
			if err := c.Start(ctx); err != nil {
				t.Fatal(err)
			}
			open := c.OpenFrameStreamWithOptions
			if route == "webrtc" {
				open = c.OpenLANFrameStream
			}
			stream, err := open(ctx, desktop.FrameOptions{MaxEdge: 1920, Quality: 90, Codec: desktopvideo.HEVC})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				stream.Close()
				select {
				case <-p.done:
				case <-time.After(3 * time.Second):
					t.Error("source did not close")
				}
			}()
			if (stream.peer != nil) != (route == "webrtc") {
				t.Fatal("unexpected media route")
			}
			var dec desktopvideo.PictureDecoder
			defer dec.Close()
			const warmup, samples = 30, 300
			var start time.Time
			var sizes int
			var latency []time.Duration
			for i := 1; i <= warmup+samples; i++ {
				data, notice, err := stream.Receive(ctx)
				if err != nil || notice != nil {
					t.Fatalf("frame %d: %v %v", i, err, notice)
				}
				img, _, err := dec.Decode(data, true)
				if err != nil || img == nil || img.Bounds() != image.Rect(0, 0, 1920, 1080) {
					t.Fatalf("invalid frame %d: %v", i, err)
				}
				sent := <-p.sent
				if i == warmup {
					start = time.Now()
				}
				if i > warmup {
					latency = append(latency, time.Since(sent))
					sizes += len(data)
				}
			}
			seconds := time.Since(start).Seconds()
			slices.Sort(latency)
			t.Logf("1080p HEVC, %d frames, %.2f fps, encode to decode p50 %v, p95 %v, %.2f Mbps", samples, samples/seconds, latency[samples/2-1], latency[samples*95/100-1], float64(sizes*8)/seconds/1e6)
		})
	}
}
