package controller

import (
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"miya/internal/async"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
)

func TestReconnectServiceWakesWatchServiceImmediately(t *testing.T) {
	ex := async.NewExecutor()
	quit := make(chan struct{})
	loopDone := make(chan struct{})
	go func() { ex.Loop(quit); close(loopDone) }()
	t.Cleanup(func() { close(quit); <-loopDone })

	var c *Controller
	ex.Do(func() {
		c = NewMirrorController()
		c.Run = ex.Push
	})
	t.Cleanup(func() { ex.Do(func() { c.Cancel() }) })

	clientConn, serverConn := net.Pipe()
	go func() { _, _ = io.Copy(io.Discard, serverConn) }()
	initial := svcclient.NewClient(clientConn)
	t.Cleanup(func() { initial.Close(); serverConn.Close() })

	var forced atomic.Int32
	var attempts atomic.Int32
	firstAttempt := make(chan struct{}, 1)
	reconnected := make(chan struct{}, 1)

	ex.Do(func() {
		c.Mirror.RemoteHost = true
		c.Mirror.ForceReconnect = func() { forced.Add(1) }
		c.Mirror.Reconnect = func() (*svcclient.Client, svcproto.State, error) {
			n := attempts.Add(1)
			if n == 1 {
				select {
				case firstAttempt <- struct{}{}:
				default:
				}
				return nil, svcproto.State{}, svcproto.ErrClosed
			}
			nextClientConn, nextServerConn := net.Pipe()
			go func() { _, _ = io.Copy(io.Discard, nextServerConn) }()
			t.Cleanup(func() { nextClientConn.Close(); nextServerConn.Close() })
			next := svcclient.NewClient(nextClientConn)
			select {
			case reconnected <- struct{}{}:
			default:
			}
			return next, svcproto.State{Ready: true, Cwd: "/remote"}, nil
		}
		c.AttachService(initial, svcproto.State{Ready: true, Cwd: "/remote"})
	})

	// Drop the initial connection so watchService enters backoff after attempt 1 fails.
	serverConn.Close()
	select {
	case <-firstAttempt:
	case <-time.After(2 * time.Second):
		t.Fatal("watchService did not attempt initial reconnect")
	}

	// Clicking Reconnect wakes watchService immediately and invokes ForceReconnect.
	ex.Do(func() { c.ReconnectService() })
	select {
	case <-reconnected:
	case <-time.After(2 * time.Second):
		t.Fatal("ReconnectService did not wake watchService")
	}
	if forced.Load() == 0 {
		t.Fatal("ReconnectService did not invoke ForceReconnect")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		var attached bool
		ex.Do(func() { attached = c.Ready() && c.Remote != initial })
		if attached {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	var ready, same bool
	ex.Do(func() { ready, same = c.Ready(), c.Remote == initial })
	t.Fatalf("controller did not reattach after ReconnectService: ready=%v sameClient=%v", ready, same)
}
