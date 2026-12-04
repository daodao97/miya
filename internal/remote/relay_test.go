package remote

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func resetRelayTestState(t *testing.T) {
	t.Helper()
	relayState.mu.Lock()
	prevApply := relayState.applyFn
	var applied []bool
	relayState.userRelay = false
	relayState.autoRelayed = false
	relayState.applied = false
	relayState.appliedVal = false
	relayState.applyFn = func(on bool) {
		applied = append(applied, on)
	}
	relayState.mu.Unlock()
	t.Cleanup(func() {
		relayState.mu.Lock()
		relayState.userRelay = false
		relayState.autoRelayed = false
		relayState.applied = false
		relayState.appliedVal = false
		relayState.applyFn = prevApply
		relayState.mu.Unlock()
	})
	_ = applied
}

func TestRelayOnlyAndNetworkChangedReset(t *testing.T) {
	var mu sync.Mutex
	var envHistory []bool
	relayState.mu.Lock()
	prevApply := relayState.applyFn
	relayState.userRelay = false
	relayState.autoRelayed = false
	relayState.applied = false
	relayState.appliedVal = false
	relayState.applyFn = func(on bool) {
		mu.Lock()
		envHistory = append(envHistory, on)
		mu.Unlock()
	}
	relayState.mu.Unlock()
	t.Cleanup(func() {
		relayState.mu.Lock()
		relayState.userRelay = false
		relayState.autoRelayed = false
		relayState.applied = false
		relayState.appliedVal = false
		relayState.applyFn = prevApply
		relayState.mu.Unlock()
	})

	// Auto-relay triggers DERP and clears on NetworkChanged.
	if !setAutoRelayed(true) {
		t.Fatal("setAutoRelayed(true) = false, want true")
	}
	if !AutoRelayed() || !EffectiveRelayOnly() || RelayOnly() {
		t.Fatalf("state after auto-relay: auto=%v effective=%v user=%v", AutoRelayed(), EffectiveRelayOnly(), RelayOnly())
	}
	NetworkChanged()
	if AutoRelayed() || EffectiveRelayOnly() {
		t.Fatalf("NetworkChanged did not clear auto-relay: auto=%v effective=%v", AutoRelayed(), EffectiveRelayOnly())
	}

	// User-enabled relay-only persists across NetworkChanged.
	if !SetRelayOnly(true) {
		t.Fatal("SetRelayOnly(true) = false, want true")
	}
	if !RelayOnly() || !EffectiveRelayOnly() {
		t.Fatalf("state after SetRelayOnly(true): user=%v effective=%v", RelayOnly(), EffectiveRelayOnly())
	}
	NetworkChanged()
	if !RelayOnly() || !EffectiveRelayOnly() {
		t.Fatalf("NetworkChanged cleared user RelayOnly: user=%v effective=%v", RelayOnly(), EffectiveRelayOnly())
	}
	if !SetRelayOnly(false) {
		t.Fatal("SetRelayOnly(false) = false, want true")
	}
	if RelayOnly() || EffectiveRelayOnly() {
		t.Fatalf("state after SetRelayOnly(false): user=%v effective=%v", RelayOnly(), EffectiveRelayOnly())
	}

	mu.Lock()
	defer mu.Unlock()
	want := []bool{true, false, true, false}
	if len(envHistory) != len(want) {
		t.Fatalf("envHistory = %v, want %v", envHistory, want)
	}
	for i := range want {
		if envHistory[i] != want[i] {
			t.Fatalf("envHistory = %v, want %v", envHistory, want)
		}
	}
}

func TestPathHealthMonitorSwitchesOnConfirmedPacketLoss(t *testing.T) {
	resetRelayTestState(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var measures atomic.Int32
	switched := make(chan struct{}, 1)
	go runPathHealthMonitor(ctx, pathProbeConfig{
		initialDelay:  0,
		checkInterval: 5 * time.Millisecond,
		measureAgain:  time.Minute,
		lossyPercent:  8,
		cleanToTrust:  3,
		echoUDP:       true,
		ping: func(context.Context) (bool, error) {
			return true, nil
		},
		measureLoss: func(context.Context) (int, error) {
			n := measures.Add(1)
			if n == 1 {
				return 12, nil // First burst sees loss
			}
			return 15, nil // Confirmation burst confirms loss
		},
		onSwitchRelay: func() {
			switched <- struct{}{}
		},
	})

	select {
	case <-switched:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for auto-relay switch")
	}
	if !AutoRelayed() || !EffectiveRelayOnly() {
		t.Fatalf("expected AutoRelayed=true after confirmed loss, got auto=%v effective=%v", AutoRelayed(), EffectiveRelayOnly())
	}
	if got := measures.Load(); got != 2 {
		t.Fatalf("measureLoss called %d times, want 2", got)
	}
}

func TestPathHealthMonitorIgnoresTransientLossAndErrors(t *testing.T) {
	resetRelayTestState(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var measures atomic.Int32
	done := make(chan struct{})
	switched := atomic.Bool{}

	go func() {
		defer close(done)
		runPathHealthMonitor(ctx, pathProbeConfig{
			initialDelay:  0,
			checkInterval: 5 * time.Millisecond,
			measureAgain:  time.Hour,
			lossyPercent:  8,
			cleanToTrust:  3,
			echoUDP:       true,
			ping: func(context.Context) (bool, error) {
				return true, nil
			},
			measureLoss: func(context.Context) (int, error) {
				switch measures.Add(1) {
				case 1:
					return 20, nil // Transient spike
				case 2:
					return 0, nil // Re-measure is clean
				case 3:
					return 0, errors.New("udp unsupported")
				default:
					cancel()
					return 0, nil
				}
			},
			onSwitchRelay: func() {
				switched.Store(true)
			},
		})
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("monitor did not finish")
	}
	if switched.Load() || AutoRelayed() {
		t.Fatalf("transient loss or error falsely switched to relay: switched=%v auto=%v", switched.Load(), AutoRelayed())
	}
}

func TestPathHealthMonitorSwitchesOnTwoIdleDirectTimeouts(t *testing.T) {
	resetRelayTestState(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	now := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	lastActive := now.Add(-2 * time.Minute) // idle > busyWindow
	step := 0
	switched := make(chan struct{}, 1)

	go runPathHealthMonitor(ctx, pathProbeConfig{
		initialDelay:  0,
		checkInterval: 5 * time.Millisecond,
		outageWindow:  10 * time.Minute,
		busyWindow:    30 * time.Second,
		echoUDP:       false,
		now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
		lastActive: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return lastActive
		},
		ping: func(context.Context) (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			step++
			switch step {
			case 1:
				return true, nil // Establish direct path
			case 2:
				now = now.Add(time.Minute)
				return false, context.DeadlineExceeded // First outage
			default:
				now = now.Add(time.Minute)
				return false, context.DeadlineExceeded // Second outage within 10m
			}
		},
		onSwitchRelay: func() {
			switched <- struct{}{}
		},
	})

	select {
	case <-switched:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for timeout-based relay switch")
	}
	if !AutoRelayed() {
		t.Fatal("expected AutoRelayed=true after two idle direct timeouts")
	}
}

type mockPacketConn struct {
	net.Conn
}

func (m mockPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	n, err := m.Conn.Read(p)
	return n, m.Conn.RemoteAddr(), err
}

func (m mockPacketConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	return m.Conn.Write(p)
}

func TestServeEchoUDPReflectsPayload(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveEchoUDP(mockPacketConn{c2})
	}()

	msg := []byte("miya-udp-echo-probe-payload")
	if _, err := c1.Write(msg); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 64)
	n, err := c1.Read(buf)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf[:n]) != string(msg) {
		t.Fatalf("echoed %q, want %q", buf[:n], msg)
	}
	c1.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("serveEchoUDP did not exit after peer closed")
	}
}
