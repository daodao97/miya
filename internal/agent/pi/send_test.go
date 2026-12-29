package pi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"miya/internal/agent"
	pinative "miya/internal/agent/pi/native"
	"miya/internal/async"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/interaction"
	"miya/internal/memory/manager"
)

func init() {
	if os.Getenv("MIYA_PI_SEND_TEST_HELPER") != "1" {
		return
	}
	// Emit an unsolicited event AND an extension dialog BEFORE responding to
	// get_state. Previously, when branching == false, onEvent blocked on
	// <-ready before get_state returned, deadlocking the stdout reader!
	fmt.Println(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"pre-ready"}}`)
	fmt.Println(`{"type":"extension_ui_request","id":"dlg-startup","method":"confirm","title":"startup"}`)
	dec := json.NewDecoder(os.Stdin)
	for {
		var cmd map[string]any
		if err := dec.Decode(&cmd); err != nil {
			os.Exit(0)
		}
		typ, _ := cmd["type"].(string)
		if typ == "extension_ui_response" {
			continue
		}
		id, _ := cmd["id"].(string)
		switch typ {
		case "get_state":
			fmt.Printf(`{"type":"response","id":%q,"command":"get_state","success":true,"data":{"sessionId":"pi-sess-1","sessionFile":"/tmp/pi-sess-1.jsonl","messageCount":0,"isStreaming":false}}`+"\n", id)
		case "prompt":
			fmt.Printf(`{"type":"response","id":%q,"command":"prompt","success":true}`+"\n", id)
			fmt.Println(`{"type":"agent_start"}`)
			fmt.Println(`{"type":"agent_end"}`)
			os.Exit(0)
		default:
			fmt.Printf(`{"type":"response","id":%q,"command":%q,"success":true}`+"\n", id, typ)
		}
	}
}

type fakePiSendHost struct {
	agent.Workspace
	t            *testing.T
	ctx          context.Context
	cwd          string
	snap         State
	exec         *async.Executor
	onMainFlag   atomic.Bool
	dropDispatch atomic.Bool

	mu              sync.Mutex
	threads         map[int]model.Thread
	runs            map[int]*pinative.Client
	serial          int
	mem             manager.Manager
	reservedEpochs  []string
	boundEpoch      string
	boundCh         chan string
	snapshotOffMain atomic.Bool
	reserveOffMain  atomic.Bool
}

func (h *fakePiSendHost) Context() context.Context { return h.ctx }
func (h *fakePiSendHost) Dispatch(fn func()) {
	if h.dropDispatch.Load() {
		return
	}
	h.exec.Push(func() {
		h.onMainFlag.Store(true)
		defer h.onMainFlag.Store(false)
		fn()
	})
}
func (h *fakePiSendHost) Cwd() string               { return h.cwd }
func (h *fakePiSendHost) NextID() int               { h.serial++; return h.serial }
func (h *fakePiSendHost) Threads() []model.Thread   { return nil }
func (h *fakePiSendHost) Active() int               { return 0 }
func (h *fakePiSendHost) ThreadWithID(id int) model.Thread {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.threads[id]
}
func (h *fakePiSendHost) ThreadWorkspace(int) string { return h.cwd }
func (h *fakePiSendHost) AddThread(_ string, t model.Thread) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.threads[t.ID] = t
}
func (h *fakePiSendHost) Update(id int, fn func(*model.Thread)) {
	h.mu.Lock()
	t := h.threads[id]
	fn(&t)
	h.threads[id] = t
	h.mu.Unlock()
}
func (h *fakePiSendHost) SetStatus(string)                   {}
func (h *fakePiSendHost) ReturnDraft(int, string, []string)  {}
func (h *fakePiSendHost) Enqueue(int, model.SendRequest) int { return 0 }
func (h *fakePiSendHost) Memories() *manager.Manager             { return &h.mem }
func (h *fakePiSendHost) Approvals() []interaction.Request       { return nil }
func (h *fakePiSendHost) SetApprovals([]interaction.Request)     {}
func (h *fakePiSendHost) RemoveRequest(json.RawMessage)          {}
func (h *fakePiSendHost) Upsert(*model.Thread, model.Message)    {}
func (h *fakePiSendHost) DrainQueue(int)                         {}
func (h *fakePiSendHost) Cancelled(err error) bool               { return err == context.Canceled }
func (h *fakePiSendHost) FinishRewind(int, int, string, error, func(*model.Thread)) {
}
func (h *fakePiSendHost) ThreadRef(t model.Thread) model.ThreadRef {
	return model.ThreadRef{Source: "test", Backend: t.Agent, ProfileID: t.ProfileID, SessionID: t.ServerID}
}
func (h *fakePiSendHost) BindExecution(_ context.Context, _, _, epoch string) error {
	h.mu.Lock()
	h.boundEpoch = epoch
	h.mu.Unlock()
	select {
	case h.boundCh <- epoch:
	default:
	}
	return nil
}
func (h *fakePiSendHost) ManagedEvent(string, dg.Event)       {}
func (h *fakePiSendHost) FinishPausedDelivery(string, error) bool { return false }
func (h *fakePiSendHost) Snapshot() State {
	if !h.onMainFlag.Load() {
		h.snapshotOffMain.Store(true)
	}
	return h.snap
}
func (h *fakePiSendHost) Run(id int) *pinative.Client {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.runs[id]
}
func (h *fakePiSendHost) SetRun(id int, r *pinative.Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.runs[id] = r
}
func (h *fakePiSendHost) SetCommand(string) {}
func (h *fakePiSendHost) SetModel(string)   {}
func (h *fakePiSendHost) SetEffort(string)  {}
func (h *fakePiSendHost) ReserveExecutionEpoch(id, epoch string) string {
	if !h.onMainFlag.Load() {
		h.reserveOffMain.Store(true)
	}
	h.mu.Lock()
	h.reservedEpochs = append(h.reservedEpochs, epoch)
	h.mu.Unlock()
	return epoch
}
func (h *fakePiSendHost) NoteRuntime(model.Thread)    {}
func (h *fakePiSendHost) ManagedStarted(int)          {}
func (h *fakePiSendHost) ManagedResult(int, dg.State, string) {}
func (h *fakePiSendHost) Discover()                   {}
func (h *fakePiSendHost) RemoveThread(int, string)    {}
func (h *fakePiSendHost) Commands(string, bool) ([]model.ComposerChoice, bool) {
	return nil, true
}

func TestPiSendStartupEventAndMainThreadInvariants(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_PI_SEND_TEST_HELPER", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ex := async.NewExecutor()
	quit := make(chan struct{})
	loopDone := make(chan struct{})
	go func() {
		ex.Loop(quit)
		close(loopDone)
	}()
	t.Cleanup(func() {
		close(quit)
		<-loopDone
	})

	host := &fakePiSendHost{
		t:       t,
		ctx:     ctx,
		cwd:     t.TempDir(),
		snap:    State{ProfileID: "pi-default", Binary: exe, Env: []string{"MIYA_PI_SEND_TEST_HELPER=1"}},
		exec:    ex,
		threads: map[int]model.Thread{},
		runs:    map[int]*pinative.Client{},
		boundCh: make(chan string, 1),
	}
	adapter := New(host)

	var id int
	ex.Do(func() {
		host.onMainFlag.Store(true)
		defer host.onMainFlag.Store(false)
		id = adapter.Send(model.SendRequest{
			Text:        "hello pi",
			ExecutionID: "exec-1",
		})
	})
	if id == 0 {
		t.Fatal("Send returned 0")
	}

	select {
	case epoch := <-host.boundCh:
		if epoch == "" || epoch == "pi:new" {
			t.Fatalf("BindExecution received unreserved epoch %q", epoch)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Pi Send deadlocked during startup when events arrived before get_state reply")
	}

	if host.snapshotOffMain.Load() {
		t.Fatal("Snapshot() was called off the main thread")
	}
	if host.reserveOffMain.Load() {
		t.Fatal("ReserveExecutionEpoch() was called off the main thread")
	}
}

func TestPiStartReturnsOnShutdownWithoutDeadlock(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_PI_SEND_TEST_HELPER", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	ex := async.NewExecutor()
	host := &fakePiSendHost{
		t:       t,
		ctx:     context.Background(),
		cwd:     t.TempDir(),
		snap:    State{ProfileID: "pi-default", Binary: exe, Env: []string{"MIYA_PI_SEND_TEST_HELPER=1"}},
		exec:    ex,
		threads: map[int]model.Thread{},
		runs:    map[int]*pinative.Client{},
		boundCh: make(chan string, 1),
	}
	// Simulate controller shutdown where Dispatch drops callbacks.
	host.dropDispatch.Store(true)
	adapter := New(host)

	done := make(chan error, 1)
	go func() {
		_, _, _, err := adapter.startWithSnapshot(ctx, host.snap, host.cwd, model.Thread{ID: 1, ProfileID: "pi-default"}, "", "", &model.SendRequest{Text: "hi"}, "pi:new")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error when Dispatch drops callbacks on shutdown")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("startWithSnapshot deadlocked waiting for Dispatch during shutdown")
	}
}
