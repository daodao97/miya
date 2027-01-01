//go:build windows

package runtime

import (
	"os"
	"testing"
)

func TestWindowsSystemProcessesIncludesSelf(t *testing.T) {
	procs, err := SystemProcesses()
	if err != nil {
		t.Fatalf("SystemProcesses: %v", err)
	}
	pid := os.Getpid()
	var found *Process
	for i := range procs {
		if procs[i].Identity.PID == pid {
			found = &procs[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("current pid %d not found in %d processes", pid, len(procs))
	}
	if found.Identity.Host == "" || found.Identity.Boot == "" || found.Identity.Start == "" || found.Name == "" {
		t.Fatalf("incomplete process identity: %+v", *found)
	}
	again, err := SystemProcesses()
	if err != nil {
		t.Fatalf("second SystemProcesses: %v", err)
	}
	for _, p := range again {
		if p.Identity.PID == pid {
			if p.Identity != found.Identity {
				t.Fatalf("process identity drifted across calls: %+v vs %+v", found.Identity, p.Identity)
			}
			return
		}
	}
	t.Fatalf("current pid %d missing on second call", pid)
}
