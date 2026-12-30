package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/mobile"
	"miya/internal/widgets"
	"miya/locales"
)

func TestCollaborationPanelRetriesExactRequestAfterAmbiguousResponse(t *testing.T) {
	p := (&widgets.CollaborationUI{}).Pane("source")
	var requests []appmodel.CollaborationRequest
	var complete func(json.RawMessage, error)
	call := func(r appmodel.CollaborationRequest, done func(json.RawMessage, error)) {
		if r.Operation == "read_task" {
			done(widgets.CollaborationArgsJSON(widgets.CollaborationTaskView{ID: "accepted", State: dg.Running}), nil)
			return
		}
		requests = append(requests, r)
		complete = done
	}
	p.Submit("cancel_task", map[string]any{"task_id": "accepted"}, call)
	original := append([]byte(nil), p.Pending.Arguments...)
	complete(nil, errors.New("connection closed before acknowledgement"))
	if p.Pending == nil || p.Busy {
		t.Fatal("ambiguous request discarded")
	}
	p.Retry(call)
	if len(requests) != 2 || !bytes.Equal(requests[1].Arguments, original) {
		t.Fatal("retry created another request ID")
	}
	complete(json.RawMessage(`{}`), nil)
	if p.Pending == nil || !strings.Contains(p.Err, "incomplete") {
		t.Fatal("malformed response acknowledged work")
	}
	p.Retry(call)
	complete(json.RawMessage(`{"accepted":true}`), nil)
	if p.Pending != nil || p.Err != "" {
		t.Fatal("accepted request stayed pending")
	}
}

func TestCollaborationPanelLateResponsesCannotReplaceAnotherTaskOrSource(t *testing.T) {
	var cache widgets.CollaborationUI
	a, b := cache.Pane("source-a"), cache.Pane("source-b")
	callbacks := map[string]func(json.RawMessage, error){}
	call := func(r appmodel.CollaborationRequest, done func(json.RawMessage, error)) {
		var args struct {
			ID string `json:"task_id"`
		}
		_ = json.Unmarshal(r.Arguments, &args)
		callbacks[r.From+args.ID] = done
	}
	a.Read("old", call)
	a.Read("new", call)
	b.Read("other", call)
	callbacks["source-anew"](widgets.CollaborationArgsJSON(widgets.CollaborationTaskView{ID: "new", Result: dg.Result{Text: "new fixed result"}}), nil)
	callbacks["source-aold"](widgets.CollaborationArgsJSON(widgets.CollaborationTaskView{ID: "old", Result: dg.Result{Text: "late old result"}}), nil)
	callbacks["source-bother"](widgets.CollaborationArgsJSON(widgets.CollaborationTaskView{ID: "other", Result: dg.Result{Text: "other source"}}), nil)
	if a.Selected != "new" || a.Details["new"].Result.Text != "new fixed result" || b.Details["other"].Result.Text != "other source" {
		t.Fatal("late response crossed task/source identity")
	}
}

func TestCollaborationPanelRefreshesSelectedNotificationWithoutTaskRevisionChange(t *testing.T) {
	for _, offPage := range []bool{false, true} {
		t.Run(fmt.Sprint(offPage), func(t *testing.T) {
			p := (&widgets.CollaborationUI{}).Pane("source")
			p.Selected, p.Revision = "task-selected", 7
			p.Details[p.Selected] = widgets.CollaborationTaskView{ID: p.Selected, Revision: 3, Notification: "pending"}
			reads := 0
			call := func(r appmodel.CollaborationRequest, done func(json.RawMessage, error)) {
				switch r.Operation {
				case "list_tasks":
					row := p.Details[p.Selected]
					row.Notification = "delivered"
					if offPage {
						row.ID = "newer-task"
					}
					done(widgets.CollaborationArgsJSON(widgets.CollaborationListView{Tasks: []widgets.CollaborationTaskView{row}, Revision: 8}), nil)
				case "read_task":
					reads++
					task := p.Details[p.Selected]
					task.Notification = "delivered"
					done(widgets.CollaborationArgsJSON(task), nil)
				}
			}
			p.Refresh(&model.CollaborationStatus{Version: 1, Revision: 8}, call, false)
			if reads != 1 || p.Details[p.Selected].Notification != "delivered" {
				t.Fatal("selected delivery state stayed stale", p.Details[p.Selected])
			}
		})
	}
}

func TestCollaborationRefreshDoesNotOpenPopover(t *testing.T) {
	pane := (&widgets.CollaborationUI{}).Pane("source")
	pane.Refresh(&model.CollaborationStatus{Version: 1}, func(_ appmodel.CollaborationRequest, done func(json.RawMessage, error)) {
		done(widgets.CollaborationArgsJSON(widgets.CollaborationListView{Tasks: []widgets.CollaborationTaskView{{ID: "review", Title: "Review", State: dg.Running}}}), nil)
	}, false)
	if pane.Hidden() || pane.Open {
		t.Fatal("refresh should reveal the task entry without opening its popover")
	}
}

func TestCollaborationEntryHidesOnceTasksFinish(t *testing.T) {
	pane := (&widgets.CollaborationUI{}).Pane("source")
	done := widgets.CollaborationTaskView{ID: "done", Title: "Review", State: dg.Completed, Notification: "delivered"}
	pane.Rows = []widgets.CollaborationTaskView{done, {ID: "run", Title: "Fix", State: dg.Running}}
	if pane.Hidden() {
		t.Fatal("running task hidden")
	}
	pane.Rows = []widgets.CollaborationTaskView{done, {ID: "failed", Title: "Fix", State: dg.Failed}}
	if !pane.Hidden() {
		t.Fatal("finished tasks still shown above the composer")
	}
	for _, row := range []widgets.CollaborationTaskView{
		{ID: "attention", State: dg.NeedsAttention},
		{ID: "returning", State: dg.Completed, Notification: "submitting"},
		{ID: "undelivered", State: dg.Completed, Notification: "needsAttention"},
	} {
		pane.Rows = []widgets.CollaborationTaskView{done, row}
		if pane.Hidden() {
			t.Fatalf("%s hidden before the person can resolve it", row.ID)
		}
	}
	pane.Rows = []widgets.CollaborationTaskView{done}
	pane.Open = true
	if pane.Hidden() {
		t.Fatal("open popover vanished")
	}
	pane.Open = false
	if !pane.Hidden() {
		t.Fatal("closing the popover kept the finished entry")
	}
}

func TestCollaborationStaleEmptyPauseHiddenInNormalChat(t *testing.T) {
	t.Cleanup(func() { locales.SetCurrent("en") })
	locales.SetCurrent("en")
	pane := (&widgets.CollaborationUI{}).Pane("source")
	capability := &model.CollaborationStatus{Version: 1, Operations: []string{"pause", "resume"}}
	page := widgets.CollaborationListView{Paused: true}
	view := widgets.CollaborationPanelView{
		Palette:    widgets.TaskPalette{Surface: widgets.Panel, Border: widgets.Line, Ink: widgets.Ink, Muted: widgets.Muted},
		Capability: capability,
		From:       pane.From,
		Connected:  true,
		BotChat:    false,
		Call: func(r appmodel.CollaborationRequest, done func(json.RawMessage, error)) {
			if r.Operation == "list_tasks" {
				done(widgets.CollaborationArgsJSON(page), nil)
			}
		},
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() { pane.Draw(view) })
	}, 420, 320)
	defer tt.Close()
	tt.Advance(time.Second)
	if pane.Visible(view) || tt.HasText("Auto-receive paused") || tt.HasText("Agent tasks") {
		t.Fatalf("empty non-bot chat showed stale pause controls: visible=%v texts=%v", pane.Visible(view), tt.Texts())
	}
	page.Revision++
	page.Tasks = []widgets.CollaborationTaskView{{ID: "t1", From: pane.From, Title: "Review", State: dg.Completed, Notification: string(dg.NotifyPending)}}
	capability.Revision = page.Revision
	pane.Refresh(capability, view.Call, false)
	tt.Advance(time.Second)
	if !pane.Visible(view) || !tt.HasText("Auto-receive paused") {
		t.Fatalf("non-bot chat with tasks hid pause controls: visible=%v texts=%v", pane.Visible(view), tt.Texts())
	}
}

func TestCollaborationTaskCardsUseSameLayoutOnBothClients(t *testing.T) {
	for _, width := range []int{1120, 320, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			old := widgets.CollaborationTaskView{ID: "task-old", From: "source", Thread: "target", Title: "Review compatibility", Agent: appmodel.AgentClaude, Workspace: "/workspace/project", State: dg.Completed, Revision: 7, ResultSummary: "Two compatibility issues", Result: dg.Result{Availability: "available", Text: "Fixed review result: two compatibility issues."}, Notification: "delivered"}
			pane := (&widgets.CollaborationUI{}).Pane("source")
			pane.Open = true
			pane.Loaded = true
			pane.Revision = 7
			pane.LoadedAt = time.Now()
			pane.Rows = []widgets.CollaborationTaskView{old}
			call := func(r appmodel.CollaborationRequest, done func(json.RawMessage, error)) {
				switch r.Operation {
				case "read_task":
					var args struct {
						ID string `json:"task_id"`
					}
					_ = json.Unmarshal(r.Arguments, &args)
					if args.ID == old.ID {
						done(widgets.CollaborationArgsJSON(old), nil)
					} else {
						done(widgets.CollaborationArgsJSON(widgets.CollaborationTaskView{ID: args.ID, State: dg.Running}), nil)
					}
				case "list_tasks":
					done(widgets.CollaborationArgsJSON(widgets.CollaborationListView{Tasks: []widgets.CollaborationTaskView{old}, Revision: 7}), nil)
				default:
					t.Errorf("unexpected action %s", r.Operation)
				}
			}
			view := widgets.CollaborationPanelView{Palette: widgets.TaskPalette{Surface: widgets.Panel, Border: widgets.Line, Ink: widgets.Ink, Muted: widgets.Muted}, Capability: &model.CollaborationStatus{Version: 1, Revision: 7}, Connected: true, Call: call, OpenThread: func(string) {}}
			tt := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Justify(s.End)).Children(func() { pane.Draw(view) })
			}, float32(width), 750)
			tt.Frame()
			if !tt.HasText("Two compatibility issues") || !tt.HasText("Results returned") {
				t.Fatal("card omitted fixed summary or delivery state", tt.Texts())
			}
			if err := tt.Click(old.Title); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText(old.Result.Text) {
				t.Fatal("fixed result missing", tt.Texts())
			}
			saveCommandSnapshot(t, tt, fmt.Sprintf("task-result-%d.png", width))
		})
	}
}

func TestCollaborationPopoverStaysSteadyAcrossRefresh(t *testing.T) {
	task := widgets.CollaborationTaskView{
		ID:        "task-live",
		From:      "source",
		Thread:    "target",
		Title:     "Audit live tasks",
		Agent:     appmodel.AgentClaude,
		Workspace: "/workspace/project",
		State:     dg.Running,
		Revision:  1,
		Progress:  "Step 1",
	}
	pane := (&widgets.CollaborationUI{}).Pane("source")
	pane.Open = true
	pane.Loaded = true
	pane.Revision = 1
	pane.LoadedAt = time.Now().Add(-10 * time.Second)
	pane.Rows = []widgets.CollaborationTaskView{task}
	pane.Details[task.ID] = task

	var pendingList func(json.RawMessage, error)
	call := func(r appmodel.CollaborationRequest, done func(json.RawMessage, error)) {
		switch r.Operation {
		case "list_tasks":
			pendingList = done
		case "read_task":
			done(widgets.CollaborationArgsJSON(task), nil)
		}
	}
	view := widgets.CollaborationPanelView{
		Palette:    widgets.TaskPalette{Surface: widgets.Panel, Border: widgets.Line, Ink: widgets.Ink, Muted: widgets.Muted},
		Capability: &model.CollaborationStatus{Version: 1, Revision: 1},
		From:       "source",
		Connected:  true,
		Call:       call,
		OpenThread: func(string) {},
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Justify(s.End)).Children(func() { pane.Draw(view) })
	}, 390, 750)
	tt.Advance(time.Second)

	r, ok := tt.Find("Agent tasks")
	if !ok {
		t.Fatalf("popover missing: %v", tt.Texts())
	}
	sample := func() [2]uint32 {
		img := tt.Image()
		c1 := img.RGBAAt(int(r.X)+6, int(r.Y)+6)
		c2 := img.RGBAAt(int(r.X+r.W)-6, int(r.Y+r.H)-6)
		pack := func(a, b, c, d uint8) uint32 {
			return uint32(a)<<24 | uint32(b)<<16 | uint32(c)<<8 | uint32(d)
		}
		return [2]uint32{pack(c1.R, c1.G, c1.B, c1.A), pack(c2.R, c2.G, c2.B, c2.A)}
	}
	settled := sample()

	// Complete an unchanged background refresh (loading true -> false).
	pane.Refresh(view.Capability, call, false)
	for _, dt := range []time.Duration{0, 30 * time.Millisecond, 60 * time.Millisecond} {
		if dt == 0 {
			tt.Frame()
		} else {
			tt.Advance(dt)
		}
		if got := sample(); got != settled {
			t.Fatalf("popover flashed while refresh was loading (dt=%v): got %x, want %x", dt, got, settled)
		}
	}
	if pendingList == nil {
		t.Fatal("expected list_tasks refresh to start")
	}
	pendingList(widgets.CollaborationArgsJSON(widgets.CollaborationListView{Tasks: []widgets.CollaborationTaskView{task}, Revision: 1}), nil)
	pendingList = nil
	for _, dt := range []time.Duration{0, 30 * time.Millisecond, 60 * time.Millisecond} {
		if dt == 0 {
			tt.Frame()
		} else {
			tt.Advance(dt)
		}
		if got := sample(); got != settled {
			t.Fatalf("popover flashed after unchanged refresh (dt=%v): got %x, want %x", dt, got, settled)
		}
	}

	// Now push a progress update; the card updates without replaying PopoverMotion or CrossFade.
	task.Progress = "Step 2"
	task.Revision = 2
	view.Capability.Revision = 2
	pane.LoadedAt = time.Now().Add(-10 * time.Second)
	pane.Refresh(view.Capability, call, false)
	if pendingList == nil {
		t.Fatal("expected second list_tasks refresh")
	}
	pendingList(widgets.CollaborationArgsJSON(widgets.CollaborationListView{Tasks: []widgets.CollaborationTaskView{task}, Revision: 2}), nil)
	for _, dt := range []time.Duration{0, 30 * time.Millisecond, 60 * time.Millisecond} {
		if dt == 0 {
			tt.Frame()
		} else {
			tt.Advance(dt)
		}
		if got := sample(); got != settled {
			t.Fatalf("popover flashed on task progress update (dt=%v): got %x, want %x", dt, got, settled)
		}
	}
	if !tt.HasText("Step 2") {
		t.Fatalf("updated progress missing: %v", tt.Texts())
	}
}

func TestMobileCollaborationResponsesAreCorrelatedAndCancelledOnDisconnect(t *testing.T) {
	m := testMobileApp()
	var first, second int
	timerA := time.AfterFunc(time.Hour, func() {})
	timerB := time.AfterFunc(time.Hour, func() {})
	m.CollaborationCalls = map[string]*mobile.MobileCollaborationCall{
		"first":  {Timer: timerA, Done: func(json.RawMessage, error) { first++ }},
		"second": {Timer: timerB, Done: func(json.RawMessage, error) { second++ }},
	}
	m.ReceiveCollaboration(json.RawMessage(`{"request_id":"second","result":{"accepted":true}}`), "")
	if first != 0 || second != 1 || timerB.Stop() {
		t.Fatal("response matched wrong request or retained timeout")
	}
	m.InterruptCollaborationRequests()
	if first != 1 || second != 1 || len(m.CollaborationCalls) != 0 || timerA.Stop() {
		t.Fatal("disconnect retained pending callback/timeout")
	}
}
