package desktoprtc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"
)

var loop = netip.MustParseAddr("127.0.0.1")

func pair(t testing.TB) (context.Context, *Peer, *Peer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	viewer, offer, err := Offer(ctx, loop, loop)
	if err != nil {
		t.Fatal("offer", err)
	}
	t.Cleanup(viewer.Close)
	host, answer, err := Answer(ctx, loop, loop, offer)
	if err != nil {
		t.Fatal("answer", err)
	}
	t.Cleanup(host.Close)
	if err = viewer.Accept(ctx, answer); err != nil {
		t.Fatal("accept", err)
	}
	if err = host.Wait(ctx); err != nil {
		t.Fatal("host", err, context.Cause(viewer.ctx))
	}
	if err = viewer.Wait(ctx); err != nil {
		t.Fatal("viewer", err)
	}
	return ctx, host, viewer
}

func TestRoundTrip(t *testing.T) {
	start := time.Now()
	ctx, host, viewer := pair(t)
	t.Logf("ready in %v", time.Since(start))
	for _, size := range []int{1, chunkSize - 4, chunkSize, chunkSize * 2, 128 << 10, maxFrame} {
		data := make([]byte, size)
		for i := range data {
			data[i] = byte(i ^ i>>8)
		}
		sent := make(chan error, 1)
		began := time.Now()
		go func() { sent <- host.Send(ctx, data) }()
		got, err := viewer.Receive(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err = <-sent; err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, data) {
			t.Fatal("corrupt", size)
		}
		t.Logf("%d bytes in %v", size, time.Since(began))
	}
}

func TestAddressAndSignalRestrictions(t *testing.T) {
	ctx := t.Context()
	for _, invalid := range []string{"0.0.0.0", "203.0.113.1", "::1", "224.0.0.1", "10.1.1.1"} {
		if p, _, err := Offer(ctx, loop, netip.MustParseAddr(invalid)); err == nil {
			p.Close()
			t.Fatalf("accepted %s with loopback", invalid)
		}
	}
	viewer, offer, err := Offer(ctx, loop, loop)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	if bytes.Contains(offer, []byte(loop.String())) {
		t.Fatal("signal exposed address")
	}
	s, err := parseSignal(offer)
	if err != nil {
		t.Fatal(err)
	}
	for _, unsafe := range [][]byte{
		[]byte("v=0\r\na=candidate:1 1 udp 1 example.org 1234 typ host"),
		bytes.Replace(offer, []byte("{"), []byte(`{"address":"example.org",`), 1),
		bytes.Replace(offer, []byte(s.User), []byte("local.invalid"), 1),
		bytes.Repeat([]byte("a"), 513),
	} {
		if err := viewer.Accept(ctx, unsafe); err == nil {
			t.Fatal("accepted an unsafe signal")
		}
	}
	s.Port = 80
	badPort, _ := json.Marshal(s)
	if err := viewer.Accept(ctx, badPort); err == nil {
		t.Fatal("accepted non-ephemeral service port")
	}
	if _, err := viewer.socket.WriteTo([]byte("x"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9999}); err == nil {
		t.Fatal("sent before authenticated answer")
	}
	viewer.socket.port.Store(9999)
	for _, addr := range []string{"127.0.0.1:9998", "127.0.0.2:9999", "192.168.1.5:9999"} {
		if viewer.socket.allowed(net.UDPAddrFromAddrPort(netip.MustParseAddrPort(addr))) {
			t.Fatalf("allowed %s", addr)
		}
	}
}

func TestMalformedFrameAndDirection(t *testing.T) {
	ctx, host, viewer := pair(t)
	if viewer.Send(ctx, []byte("x")) == nil || host.Send(ctx, make([]byte, maxFrame+1)) == nil || host.Send(ctx, nil) == nil {
		t.Fatal("accepted invalid outgoing frame")
	}
	if _, err := host.Receive(ctx); err == nil {
		t.Fatal("host received viewer data")
	}
	if _, err := host.dc.Write([]byte{0, 32, 0, 1, 0}); err != nil {
		t.Fatal(err)
	}
	if _, err := viewer.Receive(ctx); !errors.Is(err, errFrame) {
		t.Fatalf("accepted oversized frame: %v", err)
	}
}

func TestCancellation(t *testing.T) {
	t.Run("handshake", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		viewer, offer, err := Offer(ctx, loop, loop)
		if err != nil {
			t.Fatal(err)
		}
		defer viewer.Close()
		host, _, err := Answer(ctx, loop, loop, offer)
		if err != nil {
			t.Fatal(err)
		}
		host.Close()
		host.Close()
		if err = host.Wait(ctx); !errors.Is(err, net.ErrClosed) {
			t.Fatal(err)
		}
	})
	t.Run("receive", func(t *testing.T) {
		ctx, _, viewer := pair(t)
		readCtx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
		defer cancel()
		if _, err := viewer.Receive(readCtx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
	t.Run("backpressure", func(t *testing.T) {
		ctx, host, _ := pair(t)
		sendCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		data := make([]byte, maxFrame)
		// A stalled receiver must bound writes, even when packets keep
		// reaching its SCTP association.
		if err := host.Send(sendCtx, data); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("unbounded send: %v", err)
		}
	})
	t.Run("remote close", func(t *testing.T) {
		ctx, host, viewer := pair(t)
		host.Close()
		readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if _, err := viewer.Receive(readCtx); err == nil || readCtx.Err() != nil {
			t.Fatalf("close did not release read: %v", err)
		}
	})
}

func TestLatency(t *testing.T) {
	if testing.Short() {
		t.Skip("loopback timings")
	}
	ctx, host, viewer := pair(t)
	data := make([]byte, 93279)
	var latencies []time.Duration
	for i := 0; i < 30; i++ {
		start := time.Now()
		if err := host.Send(ctx, data); err != nil {
			t.Fatal(err)
		}
		got, err := viewer.Receive(ctx)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("receive: %v", err)
		}
		latencies = append(latencies, time.Since(start))
	}
	slices.Sort(latencies)
	t.Logf("loopback %d-byte frame p50 %s p95 %s", len(data), latencies[15], latencies[28])
}

func TestWrongFingerprintCannotOpenChannel(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	viewer, offer, err := Offer(ctx, loop, loop)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	host, answer, err := Answer(ctx, loop, loop, offer)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	s, err := parseSignal(answer)
	if err != nil {
		t.Fatal(err)
	}
	if s.Fingerprint[0] == '0' {
		s.Fingerprint = "1" + s.Fingerprint[1:]
	} else {
		s.Fingerprint = "0" + s.Fingerprint[1:]
	}
	forged, _ := json.Marshal(s)
	if err = viewer.Accept(ctx, forged); err != nil {
		t.Fatal(err)
	}
	if err = viewer.Wait(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("DTLS did not reject mismatched host certificate: %v", err)
	}
}
