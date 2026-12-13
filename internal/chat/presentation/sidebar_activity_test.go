package presentation

import (
	"testing"

	"miya/internal/chat/model"
)

func TestLiveOperationDetail(t *testing.T) {
	th := model.Thread{Busy: true, TurnID: "new", Messages: []model.Message{{Role: "activity", Kind: "commandExecution", Status: "inProgress", Content: "private args", TurnID: "new"}}}
	th.LiveOperation = LiveOperation(th)
	if th.LiveOperation != "command" || ActivityDetail(th, false, "") != tr("Running a command") {
		t.Fatal(th)
	}
	if got := ActivityDetail(th, true, "Choose a file"); got != "Choose a file" {
		t.Fatal(got)
	}
	th.TurnID = "another"
	if LiveOperation(th) != "" {
		t.Fatal("stale activity escaped its turn")
	}
	th.Busy = false
	th.CompletionNoticeBody = "Report ready."
	if got := ActivityDetail(th, false, ""); got != "Report ready." {
		t.Fatal(got)
	}
}
