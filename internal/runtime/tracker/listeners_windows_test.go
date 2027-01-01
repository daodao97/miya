//go:build windows

package tracker

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	rt "miya/internal/runtime"
)

func TestWindowsListenersDiscoversLocalTCPPort(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	procs, err := rt.SystemProcesses()
	if err != nil {
		t.Fatalf("SystemProcesses: %v", err)
	}
	pid := os.Getpid()
	var self rt.Process
	found := false
	for _, p := range procs {
		if p.Identity.PID == pid {
			self = p
			self.Status = "running"
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("self process %d not found", pid)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	endpoints, err := Listeners(ctx, []rt.Process{self})
	if err != nil {
		t.Fatalf("Listeners: %v", err)
	}
	for _, ep := range endpoints {
		if ep.Port == port && ep.Host == "127.0.0.1" && ep.Process == self.Identity {
			return
		}
	}
	t.Fatalf("listening port %d not discovered in %+v", port, endpoints)
}
