package server

import (
	"net"
	"path/filepath"
	"testing"
	"time"

	"miya/internal/remote"
)

func TestConnectionTrackerLifecyclePersistenceAndDisconnect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connections.json")
	changes := 0
	tr := NewConnectionTracker(path, func() { changes++ })

	// 1. Track a paired agent connection, update identity & agent activity, then close.
	a1, b1 := net.Pipe()
	defer b1.Close()
	c1 := remote.NewPipeConn(a1)
	id1, done1 := tr.Track(c1, "agent", "agent")
	c1.ReportMeta(remote.PeerMeta{
		ClientID: "mac-air-1",
		Name:     "MacBook-Air.local",
		Kind:     "desktop",
		OS:       "darwin",
	})
	c1.ReportMeta(remote.PeerMeta{
		Activity: "claude",
		Agent:    "claude",
	})

	active, hist := tr.Snapshot()
	if len(active) != 1 {
		t.Fatalf("got %d active connections, want 1", len(active))
	}
	if active[0].ID != id1 || active[0].Name != "MacBook-Air" || active[0].Scope != "agent" || active[0].Activity != "claude" {
		t.Fatalf("unexpected active connection: %+v", active[0])
	}
	if len(hist) != 1 || hist[0].Connections != 1 || len(hist[0].Agents) != 1 || hist[0].Agents[0] != "claude" {
		t.Fatalf("unexpected history while active: %+v", hist)
	}

	// Disconnect closes the underlying remote.Conn cleanly.
	if !tr.Disconnect(id1) {
		t.Fatal("expected Disconnect to find active connection")
	}
	select {
	case <-c1.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("expected Disconnect to cancel remote.Conn context")
	}
	done1()

	// 2. Reconnect same client and run codex -> should aggregate count=2 and agents=[claude, codex].
	a2, b2 := net.Pipe()
	defer b2.Close()
	c2 := remote.NewPipeConn(a2)
	_, done2 := tr.Track(c2, "agent", "agent")
	c2.ReportMeta(remote.PeerMeta{ClientID: "mac-air-1", Name: "MacBook-Air", Kind: "desktop", OS: "darwin"})
	c2.ReportMeta(remote.PeerMeta{Activity: "codex", Agent: "codex"})
	done2()

	// 3. Probe connection (e.g. CheckComputer) should not pollute active list or history.
	a3, b3 := net.Pipe()
	defer b3.Close()
	c3 := remote.NewPipeConn(a3)
	_, done3 := tr.Track(c3, "workspace", "desktop")
	c3.ReportMeta(remote.PeerMeta{ClientID: "probe-1", Name: "ProbeMac", Probe: true})
	if activeProbe, _ := tr.Snapshot(); len(activeProbe) != 0 {
		t.Fatalf("probe connection should be hidden from active list, got %+v", activeProbe)
	}
	done3()

	// 4. Reload from disk and verify persisted history survived restart.
	reloaded := NewConnectionTracker(path, nil)
	active, hist = reloaded.Snapshot()
	if len(active) != 0 {
		t.Fatalf("reloaded tracker should have 0 active connections, got %d", len(active))
	}
	if len(hist) != 1 {
		t.Fatalf("expected 1 aggregated history entry, got %+v", hist)
	}
	if hist[0].Name != "MacBook-Air" || hist[0].Connections != 2 || len(hist[0].Agents) != 2 || hist[0].Agents[0] != "claude" || hist[0].Agents[1] != "codex" {
		t.Fatalf("unexpected persisted history entry: %+v", hist[0])
	}

	// 5. ClearHistory wipes both memory and disk.
	reloaded.ClearHistory()
	afterClear := NewConnectionTracker(path, nil)
	_, hist = afterClear.Snapshot()
	if len(hist) != 0 {
		t.Fatalf("expected empty history after clear, got %+v", hist)
	}
	if changes == 0 {
		t.Fatal("expected onChange notifications to fire")
	}
}
