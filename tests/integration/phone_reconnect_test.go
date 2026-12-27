//go:build !windows

package integration

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"testing"
	"time"

	codex "miya/internal/agent/codex/native"
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/statecard"
)

// Drive the real phone-serving loop without a relay or native sockets.
type testPhoneConnection struct {
	ctx      context.Context
	requests chan remote.Request
	frames   chan remote.Frame
}

func (c *testPhoneConnection) CompressSends() error { return nil }

func (c *testPhoneConnection) Send(v any) error {
	select {
	case c.frames <- v.(remote.Frame):
		return nil
	case <-c.ctx.Done():
		return io.EOF
	}
}

func (c *testPhoneConnection) Receive(v any) error {
	select {
	case r := <-c.requests:
		*v.(*remote.Request) = r
		return nil
	case <-c.ctx.Done():
		return io.EOF
	}
}

func serveTestPhone(t *testing.T, c *controller.Controller) (*testPhoneConnection, *async.Executor) {
	t.Helper()
	ex := async.NewExecutor()
	quit, exited := make(chan struct{}), make(chan struct{})
	c.Run = ex.Push
	go func() { defer close(exited); ex.Loop(quit) }()
	t.Cleanup(func() {
		close(quit)
		<-exited
	})
	return connectTestPhone(t, c), ex
}

func connectTestPhone(t *testing.T, c *controller.Controller) *testPhoneConnection {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	conn := &testPhoneConnection{ctx: ctx, requests: make(chan remote.Request, 8), frames: make(chan remote.Frame, 32)}
	done := make(chan struct{})
	go func() { defer close(done); c.ServePhoneConnection(ctx, conn) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return conn
}

func (c *testPhoneConnection) nextThread(t *testing.T) phoneproto.ThreadDelta {
	t.Helper()
	for {
		select {
		case f := <-c.frames:
			if f.Type != "thread" {
				continue
			}
			var d phoneproto.ThreadDelta
			if err := json.Unmarshal(f.Data, &d); err != nil {
				t.Fatal(err)
			}
			if f.Thread != d.Thread.ID {
				t.Fatalf("frame and thread IDs differ: %+v", f)
			}
			return d
		case <-c.ctx.Done():
			t.Fatal("phone-serving loop did not return a thread")
			return phoneproto.ThreadDelta{}
		}
	}
}

func TestPhoneDismissesWaitingCardWithoutSending(t *testing.T) {
	c := serverController(t.TempDir(), "")
	dir := t.TempDir()
	c.StartStateCards(dir)
	thread := model.Thread{ID: 32, ServerID: "waiting-card", Title: "Waiting conversation"}
	c.SetThreads([]model.Thread{thread})
	card, err := c.WriteStateCard(thread, model.Message{}, statecard.Card{Purpose: "Review changes", WaitingFor: "Send feedback"})
	if err != nil {
		t.Fatal(err)
	}
	key := appmodel.DesktopUnreadKey(thread)
	conn, ex := serveTestPhone(t, c)
	next := func(kind string) remote.Frame {
		t.Helper()
		for {
			select {
			case frame := <-conn.frames:
				if frame.Type == kind {
					return frame
				}
			case <-conn.ctx.Done():
				t.Fatalf("phone did not receive %q", kind)
				return remote.Frame{}
			}
		}
	}
	snapshot := func() phoneproto.State {
		t.Helper()
		var state phoneproto.State
		if err := json.Unmarshal(next("state").Data, &state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	dismiss := func(version int64) {
		t.Helper()
		conn.requests <- remote.Request{Op: "dismiss-waiting", Thread: 99, ServerID: thread.ServerID, Agent: card.Backend, WaitingVersion: version}
		if f := next("action"); f.Error != "" {
			t.Fatal(f.Error)
		}
	}
	if state := snapshot(); state.WaitingVersions[key] != card.WrittenAtMs || state.Waiting[key] != card.WaitingFor {
		t.Fatal("phone did not receive a dismissible waiting card")
	}
	dismiss(card.WrittenAtMs - 1)
	if saved, _ := storedStateCards(t, dir).Get(card.Key()); !saved.Waiting() {
		t.Fatal("a stale dismissal cleared the card")
	}
	ex.Do(func() { c.SetApprovals([]interaction.Request{{ID: json.RawMessage(`1`), ThreadID: thread.ServerID}}) })
	if state := snapshot(); state.WaitingVersions[key] != 0 || !appmodel.Waiting(state.Waiting).Has(thread) {
		t.Fatal("an open approval must keep the conversation waiting")
	}
	dismiss(card.WrittenAtMs)
	if saved, _ := storedStateCards(t, dir).Get(card.Key()); !saved.Waiting() {
		t.Fatal("dismissal bypassed an open approval")
	}
	ex.Do(func() { c.SetApprovals(nil) })
	snapshot()
	dismiss(card.WrittenAtMs)
	if state := snapshot(); len(state.Waiting) != 0 || len(state.WaitingVersions) != 0 {
		t.Fatal("dismissal did not clear the shared waiting state")
	}
	saved, ok := storedStateCards(t, dir).Get(card.Key())
	if !ok || saved.Waiting() || saved.Stale || saved.Purpose != card.Purpose {
		t.Fatalf("dismissal did not preserve the rest of the card: %+v", saved)
	}
	ex.Do(func() {
		if th := c.ThreadWithID(thread.ID); th.Busy || len(th.Messages) != 0 {
			t.Error("dismissal changed the conversation")
		}
	})
}

func TestPhoneSubscriptionRecoversWhenStartupListArrives(t *testing.T) {
	c := serverController(t.TempDir(), "")
	c.Connecting = true
	conn, ex := serveTestPhone(t, c)
	conn.requests <- remote.Request{Op: "subscribe", Thread: 345, ServerID: "original", Agent: appmodel.AgentCodex}
	if d := conn.nextThread(t); !d.Thread.Loading || d.Thread.ServerID != "original" {
		t.Fatalf("startup incorrectly reported a deleted conversation: %+v", d)
	}
	ex.Do(func() {
		c.Connecting = false
		c.SetReady(true)
		c.SetThreads([]model.Thread{
			{ID: 345, ServerID: "different", HistoryLoaded: true},
			{ID: 8, ServerID: "original", HistoryLoaded: true, Messages: []model.Message{{ID: 1, Content: "Original reply"}}},
		})
		// Startup publishes the list without incrementing stream revision.
	})
	conn.requests <- remote.Request{Op: "wake"}
	d := conn.nextThread(t)
	if d.Thread.ID != 8 || d.Thread.ServerID != "original" || len(d.Changed) != 1 || d.Changed[0].Content != "Original reply" {
		t.Fatalf("subscription did not recover by stable identity: %+v", d)
	}
	// The stable identity also works without any numeric ID from the phone.
	conn.requests <- remote.Request{Op: "subscribe", ServerID: "original"}
	if d := conn.nextThread(t); d.Thread.ID != 8 || d.Thread.ServerID != "original" || len(d.Changed) != 1 {
		t.Fatalf("subscription required a desktop-local number: %+v", d)
	}
}

func TestPhoneRetrySameSubscriptionReadsHistoryAgain(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("QUICKGUI_FIXTURE_RESUME", "1")
	bin, err := filepath.Abs("testdata/codex-server.py")
	if err != nil {
		t.Fatal(err)
	}
	c := serverController(t.TempDir(), "")
	c.SetReady(true)
	c.SetThreads([]model.Thread{{ID: 1, ServerID: "resume-thread"}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := codex.Start(ctx, bin, c.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	conn, ex := serveTestPhone(t, c)
	req := remote.Request{Op: "subscribe", Thread: 1, ServerID: "resume-thread"}
	conn.requests <- req
	if d := conn.nextThread(t); d.Thread.Status != "Desktop is connecting to Codex…" {
		t.Fatalf("expected a temporary history-read error, got %+v", d)
	}
	// Neither sidebar metadata nor its revision changes as the client returns.
	ex.Do(func() { c.Client = client })
	conn.requests <- req
	d := conn.nextThread(t)
	if d.Thread.Status != "" || !d.Thread.HistoryLoaded || len(d.Changed) != 2 {
		t.Fatalf("retry reused the cached history-read failure: %+v", d)
	}
}

func TestPhoneRetrySwitchesProfileAndFollowsNewSession(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	bin, err := filepath.Abs("testdata/codex-server.py")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_BINARY", bin)
	c := serverController(t.TempDir(), "")
	c.Ctx, c.Cancel = context.WithCancel(context.Background())
	t.Cleanup(func() {
		c.Cancel()
		if c.Client != nil {
			c.Client.Close()
		}
	})
	conn, ex := serveTestPhone(t, c)
	ex.Do(c.Connect)
	for ready := false; !ready; {
		if conn.ctx.Err() != nil {
			t.Fatal("Codex fixture did not connect")
		}
		time.Sleep(5 * time.Millisecond)
		ex.Do(func() { ready = c.Ready() && c.HistoryStatus() == "" && len(c.Models()) > 0 })
	}
	th := failedPiThread()
	ex.Do(func() {
		c.Serial = 100
		c.SetThreads([]model.Thread{th})
	})
	r := remote.Request{Op: "subscribe", Thread: th.ID, ServerID: th.ServerID, Agent: th.Agent, ProfileID: model.ThreadProfileID(th)}
	conn.requests <- r
	if d := conn.nextThread(t); d.Thread.ServerID != th.ServerID {
		t.Fatalf("unexpected initial subscription: %+v", d)
	}
	retry := func(r remote.Request) remote.Frame {
		t.Helper()
		conn.requests <- r
		for {
			select {
			case f := <-conn.frames:
				if f.Type == "action" && f.RequestID == r.RequestID {
					return f
				}
			case <-conn.ctx.Done():
				t.Fatal("no phone retry acknowledgement")
			}
		}
	}
	r.Op, r.RequestID, r.MessageID = "retry-with-profile", "retry-1", 13
	r.TargetAgent, r.TargetProfileID = appmodel.AgentCodex, model.LegacyProfileID(appmodel.AgentCodex)
	r.Options = &remote.SendOptions{Model: "fixture", Effort: "high", Policy: "invalid"}
	if f := retry(r); f.Error == "" {
		t.Fatal("accepted an invalid permission policy")
	}
	r.RequestID, r.Options.Policy = "retry-2", "on-request"
	if f := retry(r); f.Error != "" || f.Thread != th.ID {
		t.Fatalf("phone retry failed: %+v", f)
	}
	d := conn.nextThread(t)
	if !d.Reset || d.Thread.ID != th.ID || d.Thread.Agent != r.TargetAgent || d.Thread.ProfileID != r.TargetProfileID ||
		d.Thread.LaunchModel != "fixture" || d.Thread.LaunchEffort != "high" {
		t.Fatalf("phone did not follow the switched profile: %+v", d)
	}
	for d.Thread.Busy {
		d = conn.nextThread(t)
	}
	if d.Thread.ServerID == "" || d.Thread.ServerID == th.ServerID || d.Thread.Agent != appmodel.AgentCodex {
		t.Fatalf("phone did not receive the Codex session: %+v", d)
	}
}
