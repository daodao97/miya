//go:build !windows

package claude

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Fake CLI that enters compacting status, waits for a signal file before
// emitting compact_boundary, and checks that no user message arrived on stdin
// before compact_boundary was emitted.
const compactBufferFake = `#!/bin/sh
SIGNAL="$1"
read -r init
printf '%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"initialize"}}'
read -r first
printf '%s\n' '{"type":"system","subtype":"status","status":"compacting"}'
while [ ! -f "$SIGNAL" ]; do
	sleep 0.02
done
printf '%s\n' '{"type":"system","subtype":"compact_boundary","uuid":"b1"}'
read -r second
case "$second" in
*buffered-during-compact*) printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"ok"}' ;;
*) printf '%s\n' '{"type":"result","subtype":"error","is_error":true,"result":"unexpected"}' ;;
esac
`

func TestSteerBufferedDuringCompactionFlushesAfterBoundary(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte(compactBufferFake), 0o755); err != nil {
		t.Fatal(err)
	}
	signalFile := filepath.Join(dir, "finish-compact")
	compactingSeen := make(chan struct{}, 1)
	result := make(chan bool, 1)
	done := make(chan error, 1)

	c, err := Start(context.Background(), Options{
		Binary:         bin,
		Args:           []string{signalFile},
		Cwd:            dir,
		PermissionMode: "manual",
		Content:        []map[string]any{{"type": "text", "text": "hello"}},
	}, func(f Frame) {
		if f.Type == "system" && f.Subtype == "status" && FrameStatusString(f.Status) == "compacting" {
			select {
			case compactingSeen <- struct{}{}:
			default:
			}
		}
		if f.Type == "result" {
			result <- !f.IsError
		}
	}, func(e error) { done <- e })
	if err != nil {
		t.Fatal(err)
	}

	select {
	case <-compactingSeen:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for compacting frame")
	}

	// Send a steer while Claude Code is compacting: it must be buffered rather
	// than written to stdin immediately.
	if err := c.Steer("s", []map[string]any{{"type": "text", "text": "buffered-during-compact"}}); err != nil {
		t.Fatalf("Steer while compacting: %v", err)
	}
	c.mu.Lock()
	heldCount := len(c.held)
	c.mu.Unlock()
	if heldCount != 1 {
		t.Fatalf("held count while compacting = %d, want 1", heldCount)
	}

	// Release compact_boundary; the buffered message must now flush and finish the turn.
	if err := os.WriteFile(signalFile, []byte("go"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-result:
		if !ok {
			t.Fatal("buffered steer message did not reach Claude after compact_boundary")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for result after compact_boundary")
	}
	if err := <-done; err != nil {
		t.Fatalf("client exited with error: %v", err)
	}
}

func TestIsCompactCommand(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"/compact", true},
		{"  /compact  ", true},
		{"/compact keep the tests", true},
		{"/compaction", false},
		{"please /compact", false},
	} {
		if got := IsCompactCommand(tc.in); got != tc.want {
			t.Fatalf("IsCompactCommand(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestStopDiscardsHeldMessages(t *testing.T) {
	c := &Client{
		open:       true,
		compacting: true,
		held:       []heldSteer{{sessionID: "s", content: []map[string]any{{"type": "text", "text": "drop me"}}}},
		cancel:     func() {},
		done:       make(chan struct{}),
		in:         nopWriteCloser{},
	}
	close(c.done)
	c.Stop()
	c.mu.Lock()
	held, compacting, compactTurn := len(c.held), c.compacting, c.compactTurn
	c.mu.Unlock()
	if held != 0 || compacting || compactTurn {
		t.Fatalf("Stop did not clear compaction buffer: held=%d compacting=%v compactTurn=%v", held, compacting, compactTurn)
	}
	if err := c.Steer("s", nil); err == nil || !strings.Contains(err.Error(), "cannot accept") {
		t.Fatalf("Steer after Stop = %v, want ErrNotSteerable", err)
	}
}

type nopWriteCloser struct{}

func (nopWriteCloser) Write(p []byte) (int, error) { return len(p), nil }
func (nopWriteCloser) Close() error                { return nil }
