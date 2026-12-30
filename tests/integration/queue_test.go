//go:build !windows

package integration

import (
	"context"
	"encoding/json"
	"net"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/model"
	"miya/internal/controller"
	projectmodel "miya/internal/project/model"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
)

func queueController(t *testing.T) (*controller.Controller, *testDispatch) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	bin, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no true command")
	}
	d := &testDispatch{}
	c := testController()
	c.Run = d.push
	c.Ctx, c.ClaudeBinary, c.Cwd = context.Background(), bin, t.TempDir()
	c.SetThreads([]model.Thread{{ID: 1, Agent: appmodel.AgentClaude, ServerID: "s1", Busy: true, Resumed: true, HistoryLoaded: true}})
	return c, d
}

func userTexts(th model.Thread) []string {
	var out []string
	for _, m := range th.Messages {
		if m.Role == "user" {
			out = append(out, m.Content)
		}
	}
	return out
}

func TestQueuedMessagesSendTogetherAfterTheTurn(t *testing.T) {
	c, d := queueController(t)
	c.Submit(model.SendRequest{ThreadID: 1, Text: "first", Attachments: []string{"/tmp/a.txt"}})
	c.Submit(model.SendRequest{ThreadID: 1, Text: "second"})
	c.Submit(model.SendRequest{ThreadID: 1, Text: "third", Attachments: []string{"/tmp/b.txt"}})
	th := c.ThreadWithID(1)
	if len(th.Queue) != 3 || len(th.Messages) != 0 {
		t.Fatalf("queued %+v", th)
	}
	c.RemoveQueued(1, th.Queue[1].ID)
	c.Update(1, func(t *model.Thread) { t.Busy = false })
	d.drain()
	th = c.ThreadWithID(1)
	if got := userTexts(th); len(got) != 1 || got[0] != "first\n\nthird\n📎 a.txt\n📎 b.txt" || !th.Busy || len(th.Queue) != 0 {
		t.Fatalf("after the turn: %q busy %v queue %+v", got, th.Busy, th.Queue)
	}
}

func TestQueuedReferencesKeepEachSendTimeSnapshot(t *testing.T) {
	c, d := queueController(t)
	src := handoffSource()
	c.SetThreads(append(c.Threads(), src))
	raw := model.ReferenceText(testReference(src), src.Title)
	if c.Submit(model.SendRequest{ThreadID: 1, Text: "第一次 " + raw}) != 1 {
		t.Fatal(c.LastSubmitError)
	}
	c.Update(src.ID, func(t *model.Thread) {
		t.Messages = append(t.Messages, model.Message{Role: "user", Content: "第二次请求"}, model.Message{Role: "assistant", Content: "新的结论"})
	})
	if c.Submit(model.SendRequest{ThreadID: 1, Text: "第二次 " + raw}) != 1 {
		t.Fatal(c.LastSubmitError)
	}
	c.Update(1, func(t *model.Thread) { t.Busy = false })
	d.drain()
	texts := userTexts(c.ThreadWithID(1))
	if len(texts) != 1 {
		t.Fatal(texts)
	}
	body, snapshots := model.SplitReferenceContext(texts[0])
	if body != "第一次 "+raw+"\n\n第二次 "+raw || len(snapshots) != 2 {
		t.Fatalf("queue lost references: %q %+v", body, snapshots)
	}
	if strings.Contains(snapshots[0].Context, "新的结论") || !strings.Contains(snapshots[1].Context, "新的结论") {
		t.Fatal("queued references were refreshed instead of preserving snapshots")
	}
}

func TestStoppedTurnPausesTheQueue(t *testing.T) {
	c, d := queueController(t)
	c.Submit(model.SendRequest{ThreadID: 1, Text: "later"})
	c.Update(1, func(t *model.Thread) { t.Busy, t.StopRequested = false, true })
	d.drain()
	if th := c.ThreadWithID(1); len(th.Queue) != 1 || len(th.Messages) != 0 {
		t.Fatalf("a stopped turn sent the queue: %+v", th)
	}
	c.ResumeQueue(1)
	if th := c.ThreadWithID(1); len(th.Queue) != 0 || len(userTexts(th)) != 1 || !th.Busy {
		t.Fatalf("queue not resumed: %+v", th)
	}
}

func TestCodexStopCompletionKeepsQueuePaused(t *testing.T) {
	for _, status := range []string{"interrupted", "completed", "failed"} {
		t.Run(status, func(t *testing.T) {
			c := testController()
			d := &testDispatch{}
			c.Run = d.push
			c.SetThreads([]model.Thread{{ID: 1, ServerID: "t1", TurnID: "turn1", Busy: true, StopRequested: true,
				Queue: []model.QueuedMessage{{ID: 2, SendRequest: model.SendRequest{Text: "later"}}}}})
			c.Handle(event("turn/completed", `{"threadId":"t1","turn":{"id":"turn1","status":"`+status+`"}}`))
			d.drain()
			th := c.ThreadWithID(1)
			if th.Busy || !th.StopRequested || len(th.Queue) != 1 {
				t.Fatalf("completion resumed a user-stopped queue: busy=%v paused=%v queued=%d", th.Busy, th.StopRequested, len(th.Queue))
			}
		})
	}
}

func TestComposerQueuesWhileBusy(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.ClaudeBinary = "/bin/true"
	c.SetThreads([]model.Thread{{ID: 1, Agent: appmodel.AgentClaude, ServerID: "s1", Title: "Busy", Busy: true, HistoryLoaded: true, Resumed: true}})
	c.SetActive(1)
	tt.Frame()
	if _, ok := tt.Find("Stop response"); !ok {
		t.Fatal("no stop button with an empty composer")
	}
	c.RememberDraft("follow up")
	tt.Frame()
	if err := tt.Click("Add to queue"); err != nil {
		t.Fatalf("no queue button: %v", err)
	}
	if c.Draft() != "" || len(c.Current().Queue) != 1 || !tt.HasText("1 queued · Sent together when the current turn ends") || !tt.HasText("follow up") {
		t.Fatalf("not queued: draft %q queue %+v texts %q", c.Draft(), c.Current().Queue, tt.Texts())
	}
	if err := tt.Focus("Edit queued message"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		c.Update(1, func(th *model.Thread) {
			th.Tokens++
			th.Queue = slices.Clone(th.Queue)
		})
		tt.Frame()
		if !tt.Focused("Edit queued message") {
			t.Fatal("streaming updates replaced the focused queue action")
		}
	}
	if err := tt.Click("Edit queued message"); err != nil {
		t.Fatal(err)
	}
	if c.Draft() != "follow up" || len(c.Current().Queue) != 0 {
		t.Fatalf("edit did not return the message: %q %+v", c.Draft(), c.Current().Queue)
	}
	c.Send()
	tt.Frame()
	if err := tt.Click("Delete queued message"); err != nil {
		t.Fatal(err)
	}
	if len(c.Current().Queue) != 0 || tt.HasText("待发送") {
		t.Fatal("queued message not removed")
	}
}

// TestQueuedMessagesKeepOneSendersSource checks that messages queued from
// one sender alone keep who sent them, while the person's own text joined
// with them makes the turn the person's.
func TestQueuedMessagesKeepOneSendersSource(t *testing.T) {
	from := &model.MessageSource{Kind: model.SourceAutomation, Title: "Nightly"}
	for _, tc := range []struct {
		name  string
		sends []model.SendRequest
		want  *model.MessageSource
	}{
		{"one sender", []model.SendRequest{{ThreadID: 1, Text: "a", From: from}, {ThreadID: 1, Text: "b", From: &model.MessageSource{Kind: model.SourceAutomation, Title: "Nightly"}}}, from},
		{"with the person", []model.SendRequest{{ThreadID: 1, Text: "a", From: from}, {ThreadID: 1, Text: "mine"}}, nil},
		{"person first", []model.SendRequest{{ThreadID: 1, Text: "mine"}, {ThreadID: 1, Text: "a", From: from}}, nil},
	} {
		c, d := queueController(t)
		for _, req := range tc.sends {
			c.Submit(req)
		}
		c.Update(1, func(t *model.Thread) { t.Busy = false })
		d.drain()
		var got *model.MessageSource
		for _, m := range c.ThreadWithID(1).Messages {
			if m.Role == "user" {
				got = m.From
			}
		}
		if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%s: from %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestSeparateTurnsKeepRemainingRequestsOnFailure(t *testing.T) {
	c, d := queueController(t)
	for _, text := range []string{"first", "second", "third"} {
		c.Submit(model.SendRequest{ThreadID: 1, Text: text})
	}
	head := c.ThreadWithID(1).Queue[0].ID
	c.SetQueueSeparate(1, head, true)
	c.Update(1, func(th *model.Thread) { th.Busy = false; th.Status = "" })
	d.drain()
	th := c.ThreadWithID(1)
	if len(th.Queue) != 2 || !th.QueueSeparate || !slices.Equal(userTexts(th), []string{"first"}) {
		t.Fatalf("first batch: %+v", th)
	}
	c.SetQueueSeparate(1, head, false)
	c.Update(1, func(th *model.Thread) { th.Busy = false; th.Status = "failed" })
	d.drain()
	th = c.ThreadWithID(1)
	if !th.QueueHeld || len(th.Queue) != 2 || th.Busy {
		t.Fatalf("failure did not hold queue: %+v", th)
	}
	c.ResumeQueue(1)
	th = c.ThreadWithID(1)
	if len(th.Queue) != 1 || th.Queue[0].Text != "third" || !slices.Equal(userTexts(th), []string{"first", "second"}) {
		t.Fatalf("resume: %+v", th)
	}
	c.RemoveQueued(1, th.Queue[0].ID)
	if c.ThreadWithID(1).QueueSeparate {
		t.Fatal("mode leaked to next backlog")
	}
}

func TestStopOnlyTheObservedRun(t *testing.T) {
	c, _ := queueController(t)
	c.Update(1, func(th *model.Thread) { th.Busy = true })
	a := c.ThreadWithID(1).RunKey
	c.Update(1, func(th *model.Thread) { th.TurnID = "late-id" })
	if a == "" || c.ThreadWithID(1).RunKey != a {
		t.Fatal("late native ID invalidated current stop")
	}
	c.Update(1, func(th *model.Thread) { th.Busy = false; th.TurnID = "" })
	c.Update(1, func(th *model.Thread) { th.Busy = true })
	b := c.ThreadWithID(1).RunKey
	stop := func(key string) {
		args, _ := json.Marshal(svcproto.ThreadValue{Thread: 1, Value: key})
		if _, err := c.ServiceRequest(svcproto.Request{Op: "stopRun", Args: args}); err != nil {
			t.Fatal(err)
		}
	}
	stop(a)
	stop("")
	if b == "" || a == b || c.ThreadWithID(1).StopRequested {
		t.Fatal("stale stop reached next turn")
	}
	stop(b)
	if !c.ThreadWithID(1).StopRequested {
		t.Fatal("current stop ignored")
	}
}

func TestQueueSettingsBoundaries(t *testing.T) {
	c, d := queueController(t)
	for i, policy := range []string{"read-only", "read-only", "workspace-write", "read-only"} {
		c.Submit(model.SendRequest{ThreadID: 1, Text: string(rune('a' + i)), Policy: policy})
	}
	for i, want := range []string{"a\n\nb", "c", "d"} {
		c.Update(1, func(th *model.Thread) { th.Busy = false; th.Status = "" })
		d.drain()
		got := userTexts(c.ThreadWithID(1))
		if len(got) != i+1 || got[i] != want {
			t.Fatalf("batch %d: %q", i, got)
		}
	}
}

func TestServiceMirrorsQueueForBackgroundProjectAndFlushesOnSubmit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	projA, projB := t.TempDir(), t.TempDir()

	ex := async.NewExecutor()
	// The service fixture does not start account probes for installed CLIs.
	host := serverController(projB, "")
	host.SetProjects([]projectmodel.Project{
		{Name: "A", Path: projA},
		{Name: "B", Path: projB},
	})
	host.ProjectCache = map[string][]model.Thread{
		projA: {{ID: 1, Agent: appmodel.AgentCodex, ServerID: "s1", Title: "Generating images", Busy: true, Resumed: true, HistoryLoaded: true}},
		projB: {{ID: 2, Agent: appmodel.AgentCodex, ServerID: "s2", Title: "Other project", Resumed: true, HistoryLoaded: true}},
	}
	host.SetThreads(host.ProjectCache[projB])

	svc := controller.NewService(host, ex)
	loopDone := make(chan struct{})
	go func() { ex.Loop(svc.Quit); close(loopDone) }()
	t.Cleanup(func() { ex.Do(svc.Stop); <-loopDone })

	// Connect a window without starting PublishLoop: submit itself must flush
	// state immediately, and SnapshotState must retain Queue for projA even
	// while the service's own Cwd is projB.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveDone := make(chan struct{})
	go func() { svc.Serve(ln); close(serveDone) }()
	t.Cleanup(func() { ln.Close(); <-serveDone })
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	cl := svcclient.NewClient(conn)
	t.Cleanup(func() { cl.Close() })

	var st svcproto.State
	if err := cl.Call("state", nil, &st); err != nil {
		t.Fatal(err)
	}
	win := controller.NewMirrorController()
	t.Cleanup(win.Cancel)
	winDispatch := make(chan func(), 32)
	win.Run = func(fn func()) { winDispatch <- fn }
	win.Cwd = projA
	win.AttachService(cl, st)
	win.SetActive(1)
	win.RememberDraft("queued while generating images")
	if id := win.SendDraft(false); id != 1 {
		t.Fatalf("SendDraft = %d, err=%q", id, win.LastSubmitError)
	}

	deadline := time.After(2 * time.Second)
	for {
		if q := win.Current().Queue; len(q) == 1 && q[0].Text == "queued while generating images" {
			break
		}
		select {
		case fn := <-winDispatch:
			// The service and window normally live in separate processes.
			// In this test they share MyGo's single reactive runtime.
			ex.Do(fn)
		case <-deadline:
			t.Fatalf("queued message did not appear promptly in mirror window: cwd=%q active=%d queue=%+v", win.Cwd, win.Active(), win.Current().Queue)
		}
	}
}
