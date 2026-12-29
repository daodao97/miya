package controller

import (
	"testing"

	"miya/internal/chat/model"
	projectmodel "miya/internal/project/model"
	svcproto "miya/internal/service/protocol"
)

func TestMirrorPreservesInactivePaneMessagesAcrossSwitchAndStatePush(t *testing.T) {
	c := NewMirrorController()
	cwd := "/tmp/project-a"
	c.Cwd = cwd
	t1 := model.Thread{ID: 1, Title: "First", HistoryLoaded: true}
	t2 := model.Thread{ID: 2, Title: "Second", HistoryLoaded: true}

	statePush := svcproto.State{
		Cwd:            cwd,
		Projects:       []projectmodel.Project{{Name: "project-a", Path: cwd}},
		Threads:        []model.Thread{t1, t2},
		ProjectThreads: map[string][]model.Thread{cwd: {t1, t2}},
	}
	c.ApplyState(statePush)

	// Open thread 2 first and receive its mirrored messages.
	c.SetActive(2)
	c.applyMessages(svcproto.ThreadMessages{
		Thread:  2,
		Reset:   true,
		Order:   []int{20},
		Changed: []model.Message{{ID: 20, Role: "assistant", Content: "Second pane reply"}},
	})
	if len(c.ThreadWithID(2).Messages) != 1 {
		t.Fatalf("expected thread 2 messages cached, got %d", len(c.ThreadWithID(2).Messages))
	}

	// Switch active pane to thread 1; thread 1 arrives with Reset: true.
	c.SetVisibleThreads([]int{2})
	c.SetActive(1)
	c.applyMessages(svcproto.ThreadMessages{
		Thread:  1,
		Reset:   true,
		Order:   []int{10},
		Changed: []model.Message{{ID: 10, Role: "assistant", Content: "First pane reply"}},
	})

	// Subsequent service state push (which omits Messages) must NOT blank thread 2.
	c.ApplyState(statePush)
	got1 := c.ThreadWithID(1)
	got2 := c.ThreadWithID(2)
	if len(got1.Messages) != 1 || got1.Messages[0].Content != "First pane reply" {
		t.Fatalf("thread 1 messages lost: %+v", got1.Messages)
	}
	if len(got2.Messages) != 1 || got2.Messages[0].Content != "Second pane reply" {
		t.Fatalf("inactive pane thread 2 blanked after switch/state push: %+v", got2.Messages)
	}

	// Live streaming update for inactive subscribed pane 2 must be applied while 1 is active.
	c.applyMessages(svcproto.ThreadMessages{
		Thread:  2,
		Order:   []int{20, 21},
		Changed: []model.Message{{ID: 21, Role: "assistant", Content: "Streamed while inactive"}},
	})
	got2 = c.ThreadWithID(2)
	if len(got2.Messages) != 2 || got2.Messages[1].Content != "Streamed while inactive" {
		t.Fatalf("inactive pane did not receive live streamed message: %+v", got2.Messages)
	}
}
