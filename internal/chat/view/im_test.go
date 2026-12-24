package view

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func TestIMRoleReplyAndProjectReceipt(t *testing.T) {
	const child = "miya://0123456789abcdef0123456789abcdef/thread/claude-code/child"
	name := ui.NewSignal("Release team")
	host := newSnapshotHost(model.Thread{ID: 12, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "user", Content: "Review the release notes"},
		{ID: 2, Role: "user", Content: model.DelegationNoticeHeading + " Read each fixed result with read_task.", Delegations: []model.DelegationCard{
			{RoleReply: true, Agent: "Scout", Title: "Check release notes", State: "failed", Quote: strings.Repeat("中文段落随窗口换行。", 9) + "End of reply.", Detail: "Missing notes", Thread: child},
			{RoleReply: true, Agent: "Editor", Title: "Edit release notes", State: "completed", Expired: true, Quote: "Stale text"},
			{Title: "Check the build", State: "completed", Quote: "Build succeeded."},
		}},
	}})
	v := NewConversationView(host)
	v.IMName, v.Mobile = name.Get, true
	var opened string
	v.Md.OnLink = func(ref string) bool {
		opened = ref
		return true
	}
	tt := ui.NewTester(func() { v.MessageList(host.ViewThread) }, 320, 900)
	defer tt.Close()
	tt.Advance(time.Second)
	for _, want := range []string{"Scout", "End of reply.", "Missing notes", "Editor", "The saved result has expired", "Build succeeded."} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q: %v", want, tt.Texts())
		}
	}
	if tt.HasText("Stale text") || tt.HasText("read_task") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("Scout"); err != nil || opened != child {
		t.Fatal("member name did not open the worker", err, opened)
	}
	name.Set("")
	tt.Advance(time.Second)
	if !tt.HasText("3 tasks") || !tt.HasText("Check release notes") {
		t.Fatal("project lost the ordinary receipt", tt.Texts())
	}
}

func TestIMKeepsLivePlanCollapsed(t *testing.T) {
	host := newSnapshotHost(model.Thread{ID: 1, TurnID: "t1", Busy: true, HistoryLoaded: true, StartedAtMs: time.Now().Add(-time.Minute).UnixMilli(), TurnOutputTokens: new(120), Messages: []model.Message{
		{ID: 1, Role: "user", Content: "Review"},
		{ID: 2, Role: "activity", Kind: "plan", Status: "inProgress", TurnID: "t1", Presentation: &model.MessagePresentation{Title: "Plan", Plan: []model.PresentedPlanStep{
			{Step: "Read the notes", Status: "completed"}, {Step: "Check links", Status: "inProgress"},
		}}},
	}})
	v := NewConversationView(host)
	v.IMName = func() string { return "Scout" }
	tt := ui.NewTester(func() { v.MessageList(host.ViewThread) }, 390, 700)
	defer tt.Close()
	tt.Frame()
	if tt.HasText("Read the notes") || tt.HasText("tokens/s") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("Plan · 1 / 2 completed"); err != nil || !tt.HasText("Read the notes") {
		t.Fatal("plan cannot be opened", err, tt.Texts())
	}
}

func TestIMContinuousReply(t *testing.T) {
	task := model.DelegationCard{TaskID: "task-1", State: "completed", Title: "Audit", Request: "Read the report", Quote: "Archived"}
	host := newSnapshotHost(model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "user", Content: "Check the report"},
		{ID: 2, Role: "assistant", TurnID: "one", Content: "Checking."},
		{ID: 3, Role: "tool", Kind: "claudeTool", Content: "mcp__miya__start_task\n{}", Status: "completed", Delegations: []model.DelegationCard{task}},
		{ID: 4, Role: "assistant", TurnID: "one", Content: "Assigned."},
		{ID: 5, Role: "user", Content: model.DelegationNoticeHeading + " Read with read_task.", Delegations: []model.DelegationCard{task}},
		{ID: 6, Role: "assistant", TurnID: "two", Content: "Checking details."},
		{ID: 7, Role: "tool", Kind: "commandExecution", Status: "completed", Item: &model.Activity{Command: "pwd"}},
		{ID: 8, Role: "assistant", TurnID: "two", Content: "Done."},
	}})
	v := NewConversationView(host)
	v.Mobile = true
	v.IMName = func() string { return "Scout" }
	tt := ui.NewTester(func() { v.MessageList(host.ViewThread) }, 390, 960)
	defer tt.Close()
	tt.Advance(time.Second)
	count := func(s string) int {
		n := 0
		for _, text := range tt.Texts() {
			if text == s {
				n++
			}
		}
		return n
	}
	if count("Scout") != 1 || count("Copy response") != 1 || !tt.HasText("3 activities") || tt.HasText("Audit") || tt.HasText("read_task") {
		t.Fatal("expected one folded reply", tt.Texts())
	}
	if err := tt.Click("Copy response"); err != nil || tt.Clipboard() != "Checking.\n\nAssigned.\n\nChecking details.\n\nDone." {
		t.Fatal("copy should include only the speaker's words", err, tt.Clipboard())
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
		tt.Advance(time.Second)
	}
	click("Agent activity")
	if !tt.HasText("Delegation results") || tt.HasText("read_task") || !tt.HasText("Ran pwd") || count("Scout") != 1 {
		t.Fatal("missing activity or duplicate speaker", tt.Texts())
	}
	click("Show delegated call · Audit")
	if !tt.HasText("Read the report") {
		t.Fatal("receipt did not reveal its call", tt.Texts())
	}
	click("Agent activity")
	if tt.HasText("Audit") || count("Scout") != 1 {
		t.Fatal(tt.Texts())
	}
	host.thread.Messages = append(host.thread.Messages,
		model.Message{ID: 9, Role: "user", Content: "Follow up"},
		model.Message{ID: 10, Role: "assistant", Content: "Another reply."},
		model.Message{ID: 11, Role: "user", Content: model.DelegationNoticeHeading + " Read with read_task.", Delegations: []model.DelegationCard{{Agent: "Editor", RoleReply: true, Quote: "Reviewed.", State: "completed"}}},
		model.Message{ID: 12, Role: "assistant", Content: "Thank you."})
	host.bump()
	tt.Advance(time.Second)
	if count("Scout") != 3 || count("Editor") != 1 || !tt.HasText("Follow up") {
		t.Fatal("mixed speakers", tt.Texts())
	}
}

func TestIMFoldedActivityPreservesAlerts(t *testing.T) {
	task := model.DelegationCard{TaskID: "task-1", Title: "Private task", Waiting: true, State: "running"}
	host := newSnapshotHost(model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "assistant", Content: "Working on it."},
		{ID: 2, Role: "tool", Kind: "claudeTool", Content: "mcp__miya__start_task\n{}", Delegations: []model.DelegationCard{task}},
	}})
	v := NewConversationView(host)
	v.IMName = func() string { return "Scout" }
	tt := ui.NewTester(func() { v.MessageList(host.ViewThread) }, 390, 550)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("Waiting for you") || tt.HasText(task.Title) {
		t.Fatal(tt.Texts())
	}
	task.Waiting, task.State = false, "failed"
	thread := host.thread
	thread.Messages = append([]model.Message(nil), thread.Messages...)
	thread.Messages[1].Delegations = []model.DelegationCard{task}
	thread.Messages = append(thread.Messages, model.Message{ID: 3, Role: "error", Content: "Connection error"})
	host.set(thread)
	tt.Frame()
	if !tt.HasText("Failed or stopped") || !tt.HasText("Connection error") || tt.HasText(task.Title) {
		t.Fatal(tt.Texts())
	}
	// A member may finish successfully while reporting a blocked step.
	task.State, task.Blocked = "completed", "Access was refused"
	label, warn := imActivityLabel([]model.Message{{Delegations: []model.DelegationCard{task}}})
	if !warn || !strings.Contains(label, "Blocked actions") || strings.Contains(label, "Failed") {
		t.Fatal("a blocked step was misreported as a failed task", label)
	}
}

func TestIMReceiptAttributionAfterHistoryLoad(t *testing.T) {
	notice := model.DelegationNoticeHeading + " Read with read_task.\n- Audit: completed (task_id: task-0123456789abcdef0123456789abcdef, session: )\n"
	host := newSnapshotHost(model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "user", Content: notice},
		{ID: 2, Role: "assistant", TurnID: "two", Content: "One."},
		{ID: 3, Role: "assistant", TurnID: "three", Content: "Two."},
	}})
	v := NewConversationView(host)
	v.IMName = func() string { return "Scout" }
	tt := ui.NewTester(func() { v.MessageList(host.ViewThread) }, 390, 600)
	defer tt.Close()
	tt.Frame()
	if len(v.Groups.Groups) != 1 || tt.HasText("read_task") || !tt.HasText("Two.") || len(host.thread.Messages[0].Delegations) != 0 {
		t.Fatal("native receipt broke up or modified the reply", tt.Texts())
	}
	host.thread.Messages[0].Delegations = []model.DelegationCard{{RoleReply: true, Agent: "Editor", State: "completed", Quote: "Reviewed."}}
	host.bump()
	tt.Advance(time.Second)
	if len(v.Groups.Groups) != 2 || !tt.HasText("Editor") || !tt.HasText("Reviewed.") || !tt.HasText("Scout") || tt.HasText("read_task") {
		t.Fatal("missed late attribution", tt.Texts())
	}
}
