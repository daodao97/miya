package integration

import (
	"encoding/json"
	"testing"

	"miya/internal/chat/history"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	phoneproto "miya/internal/phone/protocol"
)

// Reading a reply and switching away used to hide the conversation from
// both the project list and Recent. Neither sidebar receives message bodies.
func TestAutomationFollowUpStaysInSidebar(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := serverController(t.TempDir(), "")
	run := model.Thread{ID: 1, ServerID: "run", Agent: "antigravity", LastActivityAt: 10, Title: "Daily check"}
	c.SetThreads([]model.Thread{run, {ID: 2, ServerID: "other", LastActivityAt: 5}})
	c.SetActive(2)
	check := func(name string, threads []model.Thread, continued bool) {
		t.Helper()
		if len(threads) != 2 || threads[0].Automation != "daily" || len(threads[0].Messages) != 0 {
			t.Fatalf("%s: expected run metadata without message history", name)
		}
		visible, runs := msgfmt.SplitAutomationThreads(threads, func(th model.Thread) bool { return th.Busy || th.ID == c.Active() })
		recent := msgfmt.SidebarRecentThreads([]model.ProjectSnapshot{{Threads: threads}}, nil, nil)
		if continued {
			if len(visible) != 2 || len(runs) != 0 || len(recent) != 2 || recent[0].ID != run.ID {
				t.Errorf("%s: user follow-up missing, project=%d folded=%d recent=%d", name, len(visible), len(runs), len(recent))
			}
		} else if len(visible) != 1 || len(runs) != 1 || runs[0].ID != run.ID || len(recent) != 1 || recent[0].ID != 2 {
			t.Errorf("%s: automatic messages promoted an unattended run", name)
		}
	}
	checkClients := func(continued bool) {
		t.Helper()
		check("desktop", c.SnapshotState().Threads, continued)
		data, err := json.Marshal(c.PhoneSnapshot())
		if err != nil {
			t.Fatal(err)
		}
		var phone phoneproto.State
		if err := json.Unmarshal(data, &phone); err != nil {
			t.Fatal(err)
		}
		check("phone", phone.Projects[0].Threads, continued)
	}
	c.Update(1, func(th *model.Thread) { th.Automation = "daily" })
	check("unattended after restart", history.Load()[c.Cwd], false)
	// A native history can omit the original senders, including on retries.
	c.Update(1, func(th *model.Thread) {
		th.HistoryLoaded = true
		th.Messages = []model.Message{{Role: "user", Content: "Check the build"}, {Role: "assistant", Content: "Done"}}
	})
	c.Update(1, func(th *model.Thread) {
		th.Messages = append(th.Messages,
			model.Message{Role: "user", From: &model.MessageSource{Kind: model.SourceAutomation}},
			model.Message{Role: "user", From: &model.MessageSource{Kind: model.SourceRetry}},
			model.Message{Role: "user", From: &model.MessageSource{Kind: model.SourceThread}},
			model.Message{Role: "user", Content: msgfmt.RetryContinuePrompt},
			model.Message{Role: "user", Content: "Check failed (round 1/2)."},
			model.Message{Role: "user", HandoffTitle: "Review"},
			model.Message{Role: "user", MemoryControl: true},
			model.Message{Role: "user", ExecutionID: "task-1"})
	})
	checkClients(false)
	c.SetActive(1)
	c.Update(1, func(th *model.Thread) {
		th.Messages = append(th.Messages, model.Message{Role: "user", Content: "Can we use this?"})
	})
	c.Update(1, func(th *model.Thread) {
		th.Messages = append(th.Messages, model.Message{Role: "assistant", Content: "Yes"})
	})
	c.SetActive(2)
	checkClients(true)
	check("continued after restart", history.Load()[c.Cwd], true)
}

func TestAutomationFollowUpInSavedHistory(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := serverController(t.TempDir(), "")
	c.SetThreads([]model.Thread{
		{ID: 1, Automation: "daily", Loading: true},
		{ID: 2, Automation: "daily", Loading: true},
	})
	for _, id := range []int{1, 2} {
		c.Update(id, func(th *model.Thread) {
			th.Loading, th.HistoryLoaded = false, true
			th.Messages = []model.Message{
				{Role: "user", Content: "Check build"},
				{Role: "assistant", Content: "Done"},
				{Role: "user", Content: "What changed?"},
			}
			if id == 1 {
				th.Messages[0].From = &model.MessageSource{Kind: model.SourceAutomation}
			}
		})
	}
	if !c.ThreadWithID(1).AutomationUserReply || c.ThreadWithID(2).AutomationUserReply {
		t.Fatal("only Miya history with known senders should restore a follow-up")
	}
}
