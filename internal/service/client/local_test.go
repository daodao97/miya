//go:build !windows

package client

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	svcproto "miya/internal/service/protocol"
)

type mockService struct {
	ln     net.Listener
	mu     sync.Mutex
	hello  svcproto.Hello
	state  svcproto.State
	ops    []string
	onQuit func()
}

func startMockService(t *testing.T, sock string, hello svcproto.Hello, state svcproto.State) *mockService {
	t.Helper()
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ms := &mockService{ln: ln, hello: hello, state: state}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go ms.serve(conn)
		}
	}()
	return ms
}

func (ms *mockService) serve(conn net.Conn) {
	defer conn.Close()
	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		var req svcproto.Request
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			return
		}
		ms.mu.Lock()
		ms.ops = append(ms.ops, req.Op)
		hello := ms.hello
		state := ms.state
		onQuit := ms.onQuit
		ms.mu.Unlock()
		if req.ID == 0 {
			continue
		}
		var result any
		switch req.Op {
		case "hello":
			result = hello
		case "state":
			result = state
		case "quit":
			result = map[string]bool{"ok": true}
		}
		raw, _ := json.Marshal(result)
		env, _ := json.Marshal(svcproto.Envelope{ID: req.ID, Result: raw})
		_, _ = conn.Write(append(env, '\n'))
		if req.Op == "quit" && onQuit != nil {
			onQuit()
		}
	}
}

func (ms *mockService) recordedOps() []string {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return append([]string(nil), ms.ops...)
}

func withLocalHooks(t *testing.T, sock, exe string, exeTime time.Time, spawn func(string) error) {
	t.Helper()
	origSock, origExe, origSpawn, origWait := socketPath, executableInfo, spawnService, waitProcessGone
	t.Cleanup(func() {
		socketPath, executableInfo, spawnService, waitProcessGone = origSock, origExe, origSpawn, origWait
	})
	socketPath = func() string { return sock }
	executableInfo = func() (string, time.Time) { return exe, exeTime }
	spawnService = spawn
	waitProcessGone = func(int, time.Duration) {}
}

func shortSock(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "miya-cl-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "s.sock")
}

func TestConnectIdleOutdatedServiceRestartsAndReconnects(t *testing.T) {
	sock := shortSock(t)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	oldSvc := startMockService(t, sock,
		svcproto.Hello{Version: svcproto.Version, Exe: "/Applications/Miya.app/Contents/MacOS/Miya", ExeTime: now.Add(-time.Hour), PID: 1001, Busy: false},
		svcproto.State{Cwd: "/old"},
	)
	oldSvc.onQuit = func() { _ = oldSvc.ln.Close() }

	spawned := 0
	var newSvc *mockService
	withLocalHooks(t, sock, "/Applications/Miya.app/Contents/MacOS/Miya", now, func(string) error {
		spawned++
		newSvc = startMockService(t, sock,
			svcproto.Hello{Version: svcproto.Version, Exe: "/Applications/Miya.app/Contents/MacOS/Miya", ExeTime: now, PID: 2002, Busy: false},
			svcproto.State{Cwd: "/new"},
		)
		return nil
	})

	cl, st, err := Connect("/proj")
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer cl.Close()
	if spawned != 1 || st.Cwd != "/new" || newSvc == nil {
		t.Fatalf("expected restart into new service: spawned=%d state=%+v", spawned, st)
	}
	if ops := strings.Join(oldSvc.recordedOps(), ","); ops != "hello,quit" {
		t.Fatalf("old service ops = %q, want hello,quit", ops)
	}
}

func TestConnectBusySameVersionRequestsQuitWhenIdleAndStaysConnected(t *testing.T) {
	sock := shortSock(t)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	busySvc := startMockService(t, sock,
		svcproto.Hello{Version: svcproto.Version, Exe: "/Applications/Miya.app/Contents/MacOS/Miya", ExeTime: now.Add(-time.Hour), PID: 1001, Busy: true},
		svcproto.State{Cwd: "/busy-project"},
	)
	spawned := 0
	withLocalHooks(t, sock, "/Applications/Miya.app/Contents/MacOS/Miya", now, func(string) error {
		spawned++
		return nil
	})

	cl, st, err := Connect("/proj")
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer cl.Close()
	if spawned != 0 {
		t.Fatalf("must never spawn a second writer while busy: spawned=%d", spawned)
	}
	if st.Cwd != "/busy-project" {
		t.Fatalf("unexpected state: %+v", st)
	}
	if ops := strings.Join(busySvc.recordedOps(), ","); !strings.Contains(ops, "quitWhenIdle") || strings.Contains(ops, "quit,") {
		t.Fatalf("expected quitWhenIdle without immediate quit, got ops=%q", ops)
	}
}

func TestConnectBusyIncompatibleVersionRequestsQuitWhenIdleWithoutSecondWriter(t *testing.T) {
	sock := shortSock(t)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	busySvc := startMockService(t, sock,
		svcproto.Hello{Version: svcproto.Version - 1, Exe: "/Applications/Miya.app/Contents/MacOS/Miya", ExeTime: now.Add(-time.Hour), PID: 1001, Busy: true},
		svcproto.State{Cwd: "/old"},
	)
	spawned := 0
	withLocalHooks(t, sock, "/Applications/Miya.app/Contents/MacOS/Miya", now, func(string) error {
		spawned++
		return nil
	})

	cl, _, err := Connect("/proj")
	if err == nil || !strings.Contains(err.Error(), "Incompatible background service version") {
		t.Fatalf("expected incompatible busy error, got cl=%v err=%v", cl, err)
	}
	if spawned != 0 {
		t.Fatalf("must never spawn a second writer: spawned=%d", spawned)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(strings.Join(busySvc.recordedOps(), ","), "quitWhenIdle") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected quitWhenIdle notify, got ops=%v", busySvc.recordedOps())
}

func TestConnectRemoteServiceNeverRestartsOnExeMismatchAndRejectsVersionMismatch(t *testing.T) {
	sock := shortSock(t)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	remoteSvc := startMockService(t, sock,
		svcproto.Hello{Remote: true, Version: svcproto.Version, Exe: "/home/me/.local/bin/miya", ExeTime: now.Add(-time.Hour), PID: 5000, Busy: false},
		svcproto.State{Cwd: "/srv/proj"},
	)
	spawned := 0
	withLocalHooks(t, sock, "/Applications/Miya.app/Contents/MacOS/Miya", now, func(string) error {
		spawned++
		return nil
	})

	cl, st, err := Connect("/proj")
	if err != nil {
		t.Fatalf("remote Connect failed: %v", err)
	}
	cl.Close()
	if spawned != 0 || st.Cwd != "/srv/proj" {
		t.Fatalf("remote service must not restart on exe mismatch: spawned=%d state=%+v", spawned, st)
	}
	if strings.Contains(strings.Join(remoteSvc.recordedOps(), ","), "quit") {
		t.Fatalf("remote service must never receive quit: %v", remoteSvc.recordedOps())
	}

	remoteSvc.mu.Lock()
	remoteSvc.hello.Version = svcproto.Version + 1
	remoteSvc.mu.Unlock()
	if _, _, err := Connect("/proj"); err == nil || !strings.Contains(err.Error(), "Incompatible server version") {
		t.Fatalf("expected incompatible remote server version error, got %v", err)
	}
}
