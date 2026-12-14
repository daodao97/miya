//go:build !windows

package integration

import (
	"testing"
	"time"

	"miya/internal/bot"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
)

func TestGroupDiscussionRoundTrip(t *testing.T) {
	f := newServiceFixture(t)
	root := t.TempDir()
	var room bot.View
	var caller int
	var err error
	f.serv.Do(func() {
		c := f.C
		c.InitBots(root)
		room, err = c.CreateBot(bot.CreateInput{Name: "Studio", Agent: model.AgentClaude, Starters: []bot.Starter{{Name: "Writer"}, {Name: "Editor"}}})
		if err != nil {
			return
		}
		caller = c.NextID()
		c.AddThread(room.HomePath, model.Thread{ID: caller, Agent: model.AgentClaude, ServerID: "discussion", HistoryLoaded: true, Loaded: true, Resumed: true})
		if c.Submit(model.SendRequest{ThreadID: caller, Agent: model.AgentClaude, Text: "@Editor review the outline"}) == 0 {
			caller = 0
		}
	})
	if err != nil || caller == 0 {
		t.Fatal("group turn failed", err)
	}
	args := map[string]any{"role_id": room.Members[0], "task": "Review the outline", "request_id": "wrong"}
	if _, err := collaborationMCPCall(t, f, caller, "start_task", args); err == nil {
		t.Fatal("unmentioned recipient was accepted")
	}
	args["request_id"], args["role_id"] = "right", room.Members[1]
	res, err := collaborationMCPCall(t, f, caller, "start_task", args)
	if err != nil {
		t.Fatal(err)
	}
	task := waitCollaborationTask(t, f, res["task_id"].(string))
	if task.State != dg.Completed || task.Config.Policy != "read" || task.RoleName != "Editor" || task.Result.Text != "partial done" {
		t.Fatalf("unexpected discussion: %+v", task)
	}
	retry, err := collaborationMCPCall(t, f, caller, "start_task", args)
	if err != nil || retry["task_id"] != task.ID {
		t.Fatal("retry", retry, err)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		found := false
		f.serv.Do(func() {
			for _, m := range f.C.ConversationThread(caller).Messages {
				for _, card := range m.Delegations {
					if m.Role == "user" && card.TaskID == task.ID && card.RoleReply && card.Agent == "Editor" && card.Quote == task.Result.Text {
						found = true
					}
				}
			}
		})
		if found {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no attributed reply in original group")
}
