package controller

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tailscale/tailcat"

	"miya/internal/agent"
	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/history"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/interaction"
	"miya/internal/mcp/workspace"
	projectmodel "miya/internal/project/model"
	"miya/internal/remote"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/server"
	"miya/internal/service/workspaces"
	"miya/internal/uiruntime"
)

type pairedTestAgent struct {
	server.Host
	run func(context.Context, svcproto.AgentTurn, svcproto.AgentStream) error
}

func (h pairedTestAgent) ServiceStop() {}
func (h pairedTestAgent) ServiceRequest(req svcproto.Request) (any, error) {
	if req.Op != svcproto.AgentTurnOp || req.AgentStream == nil {
		return nil, errors.New("not a paired turn")
	}
	var turn svcproto.AgentTurn
	if err := json.Unmarshal(req.Args, &turn); err != nil {
		return nil, err
	}
	return async.Reply(func() (any, error) { return nil, h.run(req.Context, turn, req.AgentStream) }), nil
}

type pairedFixture struct {
	*Controller
	service  *server.Service
	device   model.AgentDevice
	host     chan *remote.Conn
	dispatch chan func()
}

func newPairedFixture(t *testing.T, run func(context.Context, svcproto.AgentTurn, svcproto.AgentStream) error) *pairedFixture {
	t.Helper()
	f := newPairedProject(t, pairedTestAgent{run: run})
	f.SelectPairedAgent(f.device, svcproto.AgentOption{Agent: model.AgentCodex, ProfileID: f.device.ProfileID, Model: "model-a", Effort: "high",
		Models: []agent.ModelOption{{Value: "model-a", Efforts: []string{"low", "high"}}, {Value: "model-b", Efforts: []string{"low"}, DefaultEffort: "low"}}})
	return f
}

func newPairedProject(t *testing.T, host server.Host) *pairedFixture {
	t.Helper()
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	store := workspaces.Defaults()
	id := tailcat.NewPrivateKey()
	id.Public.RegionID = 1
	item, err := store.Remember(remote.Link(id.Public.Addr()), "Build Mac")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(); err != nil {
		t.Fatal(err)
	}
	c := NewMirrorController()
	c.Active, c.SetActive = uiruntime.CreateSignal(0)
	c.Mirror = nil
	c.Cwd = t.TempDir()
	c.SetProjects([]projectmodel.Project{{Path: c.Cwd, Name: "demo"}})
	c.AgentAccounts = map[string]bool{}
	f := &pairedFixture{Controller: c, device: model.AgentDevice{ID: item.ID, Name: item.Name, ProfileID: "office"}, host: make(chan *remote.Conn, 8), dispatch: make(chan func(), 128)}
	c.Run = func(fn func()) { f.dispatch <- fn }
	ex := async.NewExecutor()
	s := server.New(host, ex)
	f.service = s
	done := make(chan struct{})
	go func() { ex.Loop(s.Quit); close(done) }()
	c.paired.connect = func(ctx context.Context, link string) (*svcclient.Client, error) {
		if link != item.Link {
			return nil, errors.New("wrong peer")
		}
		left, right := net.Pipe()
		peer := remote.NewPipeConn(left)
		f.host <- peer
		go s.HandleConn(&server.Peer{Wire: peer})
		cl := svcclient.NewWireClient(remote.NewPipeConn(right))
		if err := cl.Call(svcproto.AgentHelloOp, nil, nil); err != nil {
			cl.Close()
			return nil, err
		}
		return cl, nil
	}
	t.Cleanup(func() {
		c.Cancel()
		c.bgWg.Wait()
		s.Stop()
		<-done
		c.ServiceStop()
	})
	return f
}

func (f *pairedFixture) wait(t *testing.T, until func() bool) {
	t.Helper()
	deadline := time.After(6 * time.Second)
	for !until() {
		select {
		case fn := <-f.dispatch:
			fn()
		case <-deadline:
			t.Fatalf("timed out waiting for project, thread=%+v approvals=%d", f.Current(), len(f.Approvals()))
		}
	}
}

func pairedReadCommand(path string) json.RawMessage {
	argv := []string{"cat", path}
	if runtime.GOOS == "windows" {
		argv = []string{"cmd.exe", "/d", "/c", "type", filepath.FromSlash(path)}
	}
	data, _ := json.Marshal(map[string][]string{"argv": argv})
	return data
}

func TestPairedCatalogOmitsLaunchSettings(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	c := NewMirrorController()
	defer c.Cancel()
	c.Mirror = nil
	c.AgentAccounts = map[string]bool{model.AgentCodex: true}
	c.agents = agentSwitches{model.AgentCodex: true}
	config := t.TempDir()
	c.Profiles.Profiles = []profile.Profile{
		{ID: "work", Agent: model.AgentCodex, Name: "Studio", AuthMode: profile.AuthNative, Enabled: true, ConfigDir: config,
			Env: map[string]string{"CUSTOM_VARIABLE": "private-setting"}},
		{ID: "disabled", Agent: model.AgentCodex, Name: "Disabled", AuthMode: profile.AuthNative},
		{ID: "archived", Agent: model.AgentCodex, Name: "Archived", AuthMode: profile.AuthNative, Enabled: true, Archived: true},
	}
	options := c.pairedCatalog()
	if len(options) != 1 || options[0].ProfileID != "work" || options[0].ProfileName != "Studio" {
		t.Fatalf("unexpected accounts: %+v", options)
	}
	data, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{filepath.Base(config), "CUSTOM_VARIABLE", "private-setting", "configDir", "envKeys"} {
		if strings.Contains(string(data), value) {
			t.Fatalf("exposed a private setting: %s", value)
		}
	}
	c.Profiles.Profiles[0].Enabled = false
	if options := c.pairedCatalog(); len(options) != 0 {
		t.Fatal("disabled profile still available")
	}
}

func TestPairedAgentProjectLifecycle(t *testing.T) {
	calls := make(chan svcproto.AgentTurn, 3)
	f := newPairedFixture(t, func(ctx context.Context, turn svcproto.AgentTurn, stream svcproto.AgentStream) error {
		calls <- turn
		if strings.Contains(turn.Input, "<conversation-history>") {
			return stream.Text("second reply")
		}
		if err := stream.Text("checking"); err != nil {
			return err
		}
		read, err := stream.Tool(ctx, workspace.Read, json.RawMessage(`{"path":"main.txt"}`))
		if err != nil || !strings.Contains(read, "private-file-content") {
			return errors.New("wrong project")
		}
		_, err = stream.Tool(ctx, workspace.Write, json.RawMessage(`{"path":"src/result","text":"private-tool-argument"}`))
		if err != nil {
			return err
		}
		out, err := stream.Tool(ctx, workspace.Run, pairedReadCommand("src/result"))
		if err != nil || !strings.Contains(out, "private-tool-argument") {
			return errors.New("command ran in wrong project")
		}
		if _, err := stream.Tool(ctx, workspace.Edit, json.RawMessage(`{"path":"main.txt","old":"private","new":"bad"}`)); err == nil {
			return errors.New("user denial ignored")
		}
		if err := stream.Text("first "); err != nil {
			return err
		}
		return stream.Text("reply")
	})
	if f.CurrentAgent() != model.AgentCodex || !f.BackendReady() {
		t.Fatal("paired account must work without a local login")
	}
	f.CurrentAgentControls().SetModel("model-b")
	if f.CurrentAgentControls().Effort() != "low" || f.Model() != "" {
		t.Fatal("model settings not isolated")
	}
	dir := f.Cwd
	if err := os.WriteFile(filepath.Join(dir, "main.txt"), []byte("private-file-content"), 0600); err != nil {
		t.Fatal(err)
	}
	f.SetDraft("inspect project")
	id := f.SendDraft(false)
	if id == 0 {
		t.Fatalf("could not submit: %s", f.LastSubmitError)
	}
	f.SetDraft("follow up")
	if f.SendDraft(true) != id || len(f.Current().Queue) != 1 {
		t.Fatal("message was not queued")
	}
	f.wait(t, func() bool { return len(f.Approvals()) != 0 || !f.Current().Busy })
	if len(f.Approvals()) != 1 {
		t.Fatalf("expected approval; %+v", f.Current())
	}
	if _, err := os.Stat(filepath.Join(dir, "src/result")); !os.IsNotExist(err) {
		t.Fatal("write before review")
	}
	// Move the visible window while the first card is waiting.
	f.Cwd = t.TempDir()
	f.SetThreads(nil)
	f.SetActive(0)
	for i, decision := range []interaction.Action{interaction.Allow, interaction.Allow, interaction.Decline} {
		f.wait(t, func() bool { return len(f.Approvals()) != 0 || !f.ThreadWithID(id).Busy })
		if len(f.Approvals()) != 1 {
			t.Fatalf("review %d missing: %+v", i, f.ThreadWithID(id))
		}
		card := f.Approvals()[0]
		if !strings.Contains(card.Command, dir) || card.ThreadID != f.ThreadWithID(id).ServerID {
			t.Fatalf("wrong review %d", i)
		}
		if i == 1 {
			saved, running, err := history.LoadPaired(f.ThreadWithID(id))
			if err != nil || !running || len(saved) == 0 {
				t.Fatalf("missing in-flight checkpoint: %v", err)
			}
			if m := saved[len(saved)-1]; m.Item == nil || m.Item.Tool != workspace.Write || m.Status != "completed" {
				t.Fatalf("write was not checkpointed: %+v", m)
			}
		}
		f.Answer(card, interaction.Response{Action: decision})
	}
	f.wait(t, func() bool { u := f.ThreadWithID(id); return !u.Busy && (len(u.Queue) == 0 || u.QueueHeld) })
	th := f.ThreadWithID(id)
	if th.Status != "" || len(calls) != 2 || th.Messages[len(th.Messages)-1].Content != "second reply" {
		t.Fatalf("failed two turns: %+v", th)
	}
	one, two := <-calls, <-calls
	if one.ProfileID != "office" || one.Model != "model-b" || one.Effort != "low" || !strings.Contains(two.Input, "first reply") ||
		strings.Contains(two.Input, "private-") || strings.Contains(two.Input, dir) {
		t.Fatalf("unexpected turn %#v %#v", one, two)
	}
	if content, _ := os.ReadFile(filepath.Join(dir, "main.txt")); string(content) != "private-file-content" {
		t.Fatal("declined edit ran")
	}
	if _, err := os.Stat(filepath.Join(f.Cwd, "src/result")); !os.IsNotExist(err) {
		t.Fatal("write followed UI selection")
	}
	encoded, _ := json.Marshal(th)
	if strings.Contains(string(encoded), "miya://") || strings.Contains(string(encoded), "private-") {
		t.Fatal("leaked connection or raw tool payload")
	}
	cache := history.Load()
	if len(cache[dir]) != 1 || cache[dir][0].AgentDevice != f.device || len(cache[dir][0].Messages) != 0 {
		t.Fatal("sidebar persisted wrong fields")
	}
	f.Cwd, f.ProjectCache = dir, cache
	f.SetThreads(cache[dir])
	f.SelectThread(cache[dir][0])
	if len(f.Current().Messages) != len(th.Messages) || f.Current().AgentDevice.ID != f.device.ID {
		t.Fatal("paired history did not reopen")
	}
	f.SelectThreadAgent(model.AgentClaude)
	if f.CurrentAgent() != model.AgentCodex {
		t.Fatal("native profile switch changed paired conversation")
	}
	if err := workspaces.Defaults().Save(); err != nil {
		t.Fatal(err)
	}
	f.SetDraft("do not send locally")
	if f.SendDraft(false) != 0 || f.LastSubmitError == "" || f.Draft() == "" {
		t.Fatal("missing device must preserve draft without fallback")
	}
	f.DeleteThread(f.Current())
	if _, _, err := history.LoadPaired(th); !os.IsNotExist(err) {
		t.Fatal("deleted transcript still present")
	}
}

func TestPairedAgentCancellation(t *testing.T) {
	for _, mode := range []string{"stop", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			ended := make(chan struct{})
			f := newPairedFixture(t, func(ctx context.Context, turn svcproto.AgentTurn, stream svcproto.AgentStream) error {
				defer close(ended)
				_, err := stream.Tool(ctx, workspace.Write, json.RawMessage(`{"path":"late","text":"never"}`))
				return err
			})
			f.SetDraft("cancel")
			if f.SendDraft(false) == 0 {
				t.Fatal(f.LastSubmitError)
			}
			f.wait(t, func() bool { return len(f.Approvals()) == 1 })
			card := f.Approvals()[0]
			if mode == "stop" {
				f.Stop()
			} else {
				(<-f.host).Close()
			}
			f.wait(t, func() bool { return !f.Current().Busy && len(f.Approvals()) == 0 })
			f.Answer(card, interaction.Response{Action: interaction.Allow})
			if _, err := os.Stat(filepath.Join(f.Cwd, "late")); !os.IsNotExist(err) {
				t.Fatal("late approval executed")
			}
			if f.Current().StoppedByUser() != (mode == "stop") || f.Current().Status == "" {
				t.Fatalf("wrong status %q", f.Current().Status)
			}
			select {
			case <-ended:
			case <-time.After(2 * time.Second):
				t.Fatal("agent did not stop")
			}
		})
	}
}

func TestPairedAttachmentsAndBinding(t *testing.T) {
	turns := make(chan svcproto.AgentTurn, 2)
	f := newPairedFixture(t, func(ctx context.Context, turn svcproto.AgentTurn, stream svcproto.AgentStream) error {
		turns <- turn
		return stream.Text("ok")
	})
	text := filepath.Join(f.Cwd, "notes.txt")
	binary := filepath.Join(f.Cwd, "image.png")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	for file, data := range map[string]string{text: "attachment-body", binary: "a\x00b", outside: "outside"} {
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.SetDraft("read this")
	for _, file := range []string{outside, binary, f.Cwd, filepath.Join(f.Cwd, "missing")} {
		f.SetAttachments([]string{file})
		if f.SendDraft(false) != 0 || f.LastSubmitError == "" || f.Draft() == "" || len(f.Attachments()) != 1 {
			t.Fatalf("invalid attachment should keep the draft and file: %s", file)
		}
	}
	f.SetAttachments([]string{text})
	id := f.SendDraft(false)
	if id == 0 {
		t.Fatal(f.LastSubmitError)
	}
	f.wait(t, func() bool { return !f.Current().Busy })
	if len(turns) != 1 {
		t.Fatalf("sent %d turns", len(turns))
	}
	input := (<-turns).Input
	if !strings.Contains(input, "notes.txt") || strings.Contains(input, f.Cwd) || strings.Contains(input, "attachment-body") {
		t.Fatalf("unexpected attachment data %s", input)
	}
	ref := model.ThreadRef{Source: strings.Repeat("a", 32), Backend: model.AgentCodex, SessionID: "other"}
	f.SetDraft(model.ReferenceText(ref, "another conversation"))
	if f.SendDraft(false) != 0 || f.Draft() == "" || f.LastSubmitError != tr("Paired agents can reference project files only. Remove agent and conversation mentions.") {
		t.Fatal("cross-conversation reference was expanded or sent")
	}
	wrong := f.device
	wrong.ProfileID = "other"
	for _, req := range []model.SendRequest{
		{AgentDevice: wrong},
		{AgentDevice: f.device, Agent: model.AgentClaude},
		{AgentDevice: f.device, Policy: "edit"},
		{AgentDevice: f.device, ExecutionID: "background"},
		{},
	} {
		req.Text, req.ThreadID = "must not run", id
		if f.Submit(req) != 0 || f.LastSubmitError == "" || f.Current().Busy {
			t.Fatalf("accepted a change to the bound conversation: %+v", req)
		}
	}
}

func TestPairedRecoveryKeepsApprovedProgress(t *testing.T) {
	requests := make(chan string, 1)
	f := newPairedFixture(t, func(ctx context.Context, turn svcproto.AgentTurn, stream svcproto.AgentStream) error {
		requests <- turn.Input
		return stream.Text("recovered")
	})
	// Model an unclean service shutdown between approval and the command's
	// completion. Whether it ran is unknown, so never replay it automatically.
	thread := model.Thread{
		ID: 42, ServerID: "paired-recovery", Agent: model.AgentCodex,
		AgentDevice: f.device, ProfileID: pairedProfile(f.device), Busy: true, HistoryLoaded: true,
		AgentConfig: model.AgentConfig{Set: true, Model: "model-a", Effort: "high"},
		Messages: []model.Message{
			{ID: 7, Role: "user", Content: "update the project"},
			{ID: 8, Role: "tool", Kind: "mcpToolCall", Status: "inProgress",
				Item: &model.Activity{Server: "workspace", Tool: workspace.Run}},
		},
	}
	if err := history.SavePaired(thread); err != nil {
		t.Fatal(err)
	}
	history.Write(map[string][]model.Thread{f.Cwd: {thread}})
	f.ProjectCache = history.Load()
	f.SetThreads(f.ProjectCache[f.Cwd])
	f.SelectThread(f.Threads()[0])
	reopened := f.Current()
	if reopened.Busy || len(requests) > 0 || len(reopened.Messages) != 3 ||
		reopened.Messages[1].Status != "interrupted" || reopened.Messages[2].Role != "error" {
		t.Fatalf("unexpected recovery: %+v", reopened)
	}
	if err := f.RetryResponse(appmodel.RetryRequest{ThreadID: thread.ID, MessageID: reopened.Messages[2].ID}); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return !f.Current().Busy })
	input := <-requests
	for _, fragment := range []string{"<conversation-history>", "update the project", "workspace_run (interrupted)", msgfmt.RetryContinuePrompt} {
		if !strings.Contains(input, fragment) {
			t.Fatalf("recovery missing %q in %q", fragment, input)
		}
	}
}

func TestPairedTurnReportsOldServiceAndRetries(t *testing.T) {
	f := newPairedFixture(t, func(_ context.Context, _ svcproto.AgentTurn, stream svcproto.AgentStream) error {
		return stream.Text("reconnected")
	})
	connect := f.paired.connect
	f.paired.connect = func(context.Context, string) (*svcclient.Client, error) {
		return nil, errors.New(`unknown operation "agentHello"`)
	}
	f.SetDraft("keep my message")
	id := f.SendDraft(false)
	f.wait(t, func() bool { return !f.Current().Busy })
	first := f.Current()
	if first.Status != tr("The remote Miya service needs an update to run paired agents. If Miya is already up to date, retry once background tasks finish.") || len(first.Messages) != 2 || first.Messages[1].Role != "error" || first.Messages[1].Content != first.Status {
		t.Fatalf("unexpected service error %q, messages=%d", first.Status, len(first.Messages))
	}
	f.paired.connect = connect
	if err := f.RetryResponse(appmodel.RetryRequest{ThreadID: id, MessageID: first.Messages[1].ID}); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return !f.Current().Busy })
	after := f.Current()
	if after.AgentDevice.ID != f.device.ID || len(after.Messages) != 2 || after.Messages[0].Content != "keep my message" || after.Messages[1].Content != "reconnected" {
		t.Fatal("retry lost the paired agent or replayed a duplicate message")
	}
}

func TestPairedRetryDoesNotUseNativeSession(t *testing.T) {
	attempts := make(chan string, 3)
	f := newPairedFixture(t, func(ctx context.Context, turn svcproto.AgentTurn, stream svcproto.AgentStream) error {
		attempts <- turn.Input
		if len(attempts) == 1 {
			return errors.New("test failure")
		}
		return stream.Text("ok")
	})
	f.SetDraft("retry me")
	id := f.SendDraft(false)
	f.wait(t, func() bool { return !f.Current().Busy })
	messages := f.Current().Messages
	if len(messages) != 2 || messages[1].Role != "error" {
		t.Fatalf("missing error %+v", messages)
	}
	if err := f.RetryResponse(appmodel.RetryRequest{ThreadID: id, MessageID: messages[1].ID}); err != nil {
		t.Fatal(err)
	}
	f.wait(t, func() bool { return !f.Current().Busy })
	if len(attempts) != 2 || <-attempts != <-attempts || len(f.Current().Messages) != 2 || f.Current().Messages[1].Content != "ok" {
		t.Fatalf("wrong replay %+v", f.Current())
	}
}

// Let the service use its real local socket code without a listening port.
type pairedWindowPipe struct {
	net.Conn
	accepted bool
}

func (p *pairedWindowPipe) Addr() net.Addr { return p.LocalAddr() }
func (p *pairedWindowPipe) Accept() (net.Conn, error) {
	if p.accepted {
		return nil, net.ErrClosed
	}
	p.accepted = true
	return p.Conn, nil
}

// Normally the service and window have separate processes. Keep test service
// writes on its executor without sharing the window's global MyGo runtime.
func pairedServiceValue[T any](value T, dirty func()) (func() T, func(T)) {
	return func() T { return value }, func(next T) {
		value = next
		dirty()
	}
}

// Unlike the service-side tests, the user here operates a separate window
// with no local agent account, over regular state and message subscriptions.
func TestPairedWindowThroughLocalService(t *testing.T) {
	f := newPairedFixture(t, func(ctx context.Context, turn svcproto.AgentTurn, stream svcproto.AgentStream) error {
		if turn.ProfileID != "office" || turn.Model != "model-b" {
			return errors.New("lost remote settings")
		}
		_, err := stream.Tool(ctx, workspace.Write, json.RawMessage(`{"path":"result.txt","text":"from project"}`))
		if err != nil {
			return err
		}
		return stream.Text("done")
	})
	device := f.device
	option := f.paired.options[pairedProfile(device)]
	f.clearPairedDraft()
	ex := async.NewExecutor()
	local := server.New(f.Controller, ex)
	f.Run = ex.Push
	f.Threads, f.SetThreads = pairedServiceValue(f.Threads(), local.MarkDirty)
	f.Approvals, f.SetApprovals = pairedServiceValue(f.Approvals(), local.MarkDirty)
	f.Revision, f.SetRevision = pairedServiceValue(f.Revision(), local.MarkDirty)
	f.Status, f.SetStatus = pairedServiceValue(f.Status(), local.MarkDirty)
	loopDone := make(chan struct{})
	go func() { ex.Loop(local.Quit); close(loopDone) }()
	go local.PublishLoop()
	win, svc := net.Pipe()
	local.Serve(&pairedWindowPipe{Conn: svc})
	cl := svcclient.NewClient(win)
	window := NewMirrorController()
	t.Cleanup(func() {
		window.Cancel()
		cl.Close()
		ex.Do(local.Stop)
		<-loopDone
	})
	var state svcproto.State
	if err := cl.Call("state", nil, &state); err != nil {
		t.Fatal(err)
	}
	window.Remote = cl
	window.ApplyState(state)
	events := make(chan svcproto.Envelope, 32)
	cl.SetEvents(func(e svcproto.Envelope) { events <- e })
	await := func(until func() bool) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for !until() {
			select {
			case e := <-events:
				window.serviceEvent(cl, e)
			case <-deadline:
				t.Fatalf("window stalled: %+v", window.Current())
			}
		}
	}
	window.SelectPairedAgent(device, option)
	window.CurrentAgentControls().SetModel("model-b")
	window.SetDraft("use the local project")
	id := window.SendDraft(false)
	if id == 0 {
		t.Fatal(window.LastSubmitError)
	}
	await(func() bool { return len(window.Approvals()) == 1 && len(window.Current().Messages) >= 2 })
	if window.Current().ID != id || window.CurrentAgentDevice() != device || window.CurrentAgentControls().Model() != "model-b" {
		t.Fatalf("state lost the binding: %+v", window.Current())
	}
	window.Answer(window.Approvals()[0], interaction.Response{Action: interaction.Allow})
	await(func() bool { return !window.Current().Busy && len(window.Current().Messages) == 3 })
	if got, err := os.ReadFile(filepath.Join(state.Cwd, "result.txt")); err != nil || string(got) != "from project" ||
		window.Current().Messages[2].Content != "done" || window.Current().Messages[1].Status != "completed" {
		t.Fatalf("bad mirrored result %q %v: %+v", got, err, window.Current().Messages)
	}
}
