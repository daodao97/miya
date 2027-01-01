package workspaces

import (
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"miya/internal/remote"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
)

func TestHeartbeatSurvivesSlowProbeWhileInboundTrafficFlows(t *testing.T) {
	prevInterval := remoteHeartbeatInterval
	prevFresh := remoteHeartbeatFreshWindow
	prevMax := remoteHeartbeatMaxMisses
	prevProbe := remoteHeartbeatProbe
	t.Cleanup(func() {
		remoteHeartbeatInterval = prevInterval
		remoteHeartbeatFreshWindow = prevFresh
		remoteHeartbeatMaxMisses = prevMax
		remoteHeartbeatProbe = prevProbe
	})

	remoteHeartbeatInterval = 15 * time.Millisecond
	remoteHeartbeatFreshWindow = 80 * time.Millisecond
	remoteHeartbeatMaxMisses = 2

	clientConn, serverConn := net.Pipe()
	clientWire, serverWire := remote.NewPipeConn(clientConn), remote.NewPipeConn(serverConn)
	cl := svcclient.NewWireClient(clientWire)
	t.Cleanup(func() { cl.Close(); serverWire.Close() })

	var probes atomic.Int32
	remoteHeartbeatProbe = func(*svcclient.Client, string) error {
		probes.Add(1)
		return errors.New("Background service is not responding")
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		runHeartbeat(cl, "hello", "")
	}()

	// Keep sending inbound state frames while probes fail; LastInbound must
	// keep the connection alive.
	for range 5 {
		if err := serverWire.Send(svcproto.Envelope{Event: "state", State: &svcproto.State{Cwd: "/remote"}}); err != nil {
			t.Fatalf("send state while heartbeat runs: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !cl.Connected() {
		t.Fatal("heartbeat closed live connection while inbound state frames were arriving")
	}
	if probes.Load() == 0 {
		t.Fatal("expected heartbeat probes to run")
	}

	// Once inbound traffic stops, consecutive probe failures must close cl.
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("heartbeat did not close silent broken connection")
	}
	if cl.Connected() {
		t.Fatal("connection stayed open after consecutive heartbeat failures")
	}
}
