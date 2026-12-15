package control

import (
	"log"
	"os"
	"slices"
	"time"
)

// Local diagnostics only. Never log addresses, lease IDs, input or pixels.
// A successful socket write is not evidence that the phone displayed a frame.
type streamMetrics struct {
	route          string
	start          time.Time
	bytes          int
	produce, write []time.Duration
}

func newStreamMetrics(rtc bool) *streamMetrics {
	if os.Getenv("MIYA_DESKTOP_STREAM_METRICS") != "1" {
		return nil
	}
	route := "websocket"
	if rtc {
		route = "webrtc"
	}
	return &streamMetrics{route: route, start: time.Now()}
}

func (m *streamMetrics) record(size int, produce, write time.Duration, target *streamTarget) {
	if m == nil {
		return
	}
	m.bytes += size
	m.produce = append(m.produce, produce)
	m.write = append(m.write, write)
	elapsed := time.Since(m.start)
	if elapsed < 5*time.Second {
		return
	}
	target.mu.Lock()
	decoder, reported := target.decode, target.reported
	target.mu.Unlock()
	client := "n/a"
	if time.Since(reported) < 2500*time.Millisecond {
		client = decoder.Round(time.Microsecond).String()
	}
	p95 := func(samples []time.Duration) time.Duration {
		slices.Sort(samples)
		return samples[(len(samples)*95+99)/100-1].Round(time.Microsecond)
	}
	log.Printf("miya: desktop route=%s sent=%.1f fps payload=%.2f Mbps capture_encode_p95=%v write_p95=%v client_decode_apply_mean=%s", m.route, float64(len(m.write))/elapsed.Seconds(), float64(m.bytes)*8/elapsed.Seconds()/1e6, p95(m.produce), p95(m.write), client)
	m.start, m.bytes = time.Now(), 0
	m.produce, m.write = m.produce[:0], m.write[:0]
}
