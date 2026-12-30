package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"miya/internal/async"
	"miya/internal/remote"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
)

type draftTestHost struct {
	Host
	started chan struct{}
	release chan struct{}
	err     error
	cwd     string
}

func (h *draftTestHost) ServiceRequest(req svcproto.Request) (any, error) {
	switch req.Op {
	case "automationDraft":
		return async.Reply(func() (any, error) {
			close(h.started)
			<-h.release
			return "generated settings", h.err
		}), nil
	case "workspace":
		return nil, json.Unmarshal(req.Args, &h.cwd)
	}
	return nil, errors.New("unexpected operation: " + req.Op)
}

func (h *draftTestHost) SnapshotState() svcproto.State { return svcproto.State{Cwd: h.cwd} }
func (h *draftTestHost) ServiceStop()                  {}

func TestLocalRequestsContinueWhileDrafting(t *testing.T) {
	for _, draftErr := range []error{nil, errors.New("generation failed")} {
		name := "success"
		if draftErr != nil {
			name = "error"
		}
		t.Run(name, func(t *testing.T) {
			h := &draftTestHost{started: make(chan struct{}), release: make(chan struct{}), err: draftErr, cwd: "/original"}
			ex := async.NewExecutor()
			s := New(h, ex)
			loopDone := make(chan struct{})
			go func() { ex.Loop(s.Quit); close(loopDone) }()
			t.Cleanup(func() { s.Stop(); <-loopDone })
			conn, peer := net.Pipe()
			cl := svcclient.NewClient(conn)
			peerDone := make(chan struct{})
			go func() { s.HandleConn(&Peer{conn: peer}); close(peerDone) }()
			t.Cleanup(func() { cl.Close(); <-peerDone })
			release := sync.OnceFunc(func() { close(h.release) })
			t.Cleanup(release)

			draftDone := make(chan error, 1)
			go func() {
				var result string
				err := cl.Call("automationDraft", nil, &result)
				if err == nil && result != "generated settings" {
					err = errors.New("draft reply reached the wrong request")
				}
				draftDone <- err
			}()
			select {
			case <-h.started:
			case <-time.After(2 * time.Second):
				t.Fatal("draft did not start")
			}

			pageDone := make(chan error, 1)
			go func() {
				// A page change is a notification followed by a request on the
				// same connection. Both must run before generation completes,
				// and the state must reflect the notification sent first.
				cl.Notify("workspace", "/other")
				var state svcproto.State
				err := cl.Call("state", nil, &state)
				if err == nil && state.Cwd != "/other" {
					err = errors.New("page state did not reflect the preceding notification")
				}
				pageDone <- err
			}()
			select {
			case err := <-pageDone:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("page change blocked behind automation generation")
			}
			select {
			case <-draftDone:
				t.Fatal("draft completed before it was released")
			default:
			}
			release()
			select {
			case err := <-draftDone:
				if draftErr == nil && err != nil || draftErr != nil && (err == nil || err.Error() != draftErr.Error()) {
					t.Fatalf("draft reply error = %v, want %v", err, draftErr)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("draft reply was lost after switching pages")
			}
		})
	}
}

func TestStalledLocalPeerDoesNotBlockExecutor(t *testing.T) {
	h := &draftTestHost{started: make(chan struct{}), release: make(chan struct{}), cwd: "/ok"}
	ex := async.NewExecutor()
	s := New(h, ex)
	loopDone := make(chan struct{})
	go func() { ex.Loop(s.Quit); close(loopDone) }()
	t.Cleanup(func() { s.Stop(); <-loopDone })

	// Connect a stalled local peer that NEVER reads from its socket.
	stalledClient, stalledServer := net.Pipe()
	stalledDone := make(chan struct{})
	go func() { s.HandleConn(&Peer{conn: stalledServer}); close(stalledDone) }()
	t.Cleanup(func() { stalledClient.Close(); <-stalledDone })

	healthyConn, healthyServer := net.Pipe()
	healthyDone := make(chan struct{})
	go func() { s.HandleConn(&Peer{conn: healthyServer}); close(healthyDone) }()
	healthyClient := svcclient.NewClient(healthyConn)
	t.Cleanup(func() { healthyClient.Close(); <-healthyDone })

	// The read loop delivers events and RPC responses in wire order.
	var drafts int
	healthyClient.SetEvents(func(event svcproto.Envelope) {
		if event.Event == "draft" {
			drafts++
		}
	})

	deadline := time.Now().Add(time.Second)
	for len(s.peerList()) < 2 {
		if time.Now().After(deadline) {
			t.Fatal("local peers did not register")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// One uninterrupted burst larger than the queue can overflow both
	// peers before either writer runs. A state reply after each batch proves
	// the healthy peer drained it while the stalled peer accumulates drafts.
	const batchSize = peerOutCapacity / 2
	done := make(chan error, 1)
	go func() {
		for range 3 {
			ex.Do(func() {
				for range batchSize {
					s.DraftReturned(1, "hello", nil)
				}
			})
			var st svcproto.State
			if err := healthyClient.Call("state", nil, &st); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("healthy peer state call failed: %v", err)
		}
		if drafts != 3*batchSize {
			t.Fatalf("healthy peer received %d drafts, want %d", drafts, 3*batchSize)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stalled peer blocked the executor or healthy peer")
	}

	// Stalled peer should have been disconnected by backpressure.
	select {
	case <-stalledDone:
	case <-time.After(2 * time.Second):
		t.Fatal("stalled local peer was not closed on write queue overflow")
	}
}

func TestReadLocalLineRejectsOverlongInput(t *testing.T) {
	r := bufio.NewReaderSize(strings.NewReader(strings.Repeat("a", 200)+"\n"), 32)
	if _, err := readLocalLine(r, 100); !errors.Is(err, remote.ErrLineTooLong) {
		t.Fatalf("readLocalLine over limit = %v, want ErrLineTooLong", err)
	}
	okReader := bufio.NewReaderSize(strings.NewReader(strings.Repeat("b", 80)+"\n"), 32)
	line, err := readLocalLine(okReader, 100)
	if err != nil || len(line) != 81 {
		t.Fatalf("readLocalLine within limit = (%d, %v), want (81, nil)", len(line), err)
	}
}
