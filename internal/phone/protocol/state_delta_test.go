package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"miya/internal/chat/model"
)

func TestStateDeltaRoundTripAndPayloadReduction(t *testing.T) {
	var projects []model.ProjectSnapshot
	for p := range 4 {
		proj := model.ProjectSnapshot{
			Name:    fmt.Sprintf("Project-%d", p),
			Path:    fmt.Sprintf("/work/proj-%d", p),
			Current: p == 0,
		}
		for th := range 25 {
			proj.Threads = append(proj.Threads, model.Thread{
				ID:       p*100 + th + 1,
				ServerID: fmt.Sprintf("srv-%d-%d", p, th),
				Title:    fmt.Sprintf("Long conversation title for thread %d in project %d", th, p),
				Agent:    "codex",
				Status:   "Idle",
			})
		}
		projects = append(projects, proj)
	}

	prev := State{
		TurnControls:     true,
		SendReceipts:     true,
		DesktopControl:   true,
		ReferenceSource:  "mac-host",
		Status:           "Ready",
		Agent:            "codex",
		Model:            "gpt-5",
		Effort:           "high",
		Projects:         projects,
		CompletionUnread: map[string]int64{"a": 1},
		Waiting:          map[string]string{"a": "approval"},
		Agents: []AgentOptions{
			{
				Agent:  "codex",
				Models: []ModelOption{{Value: "gpt-5", Label: "GPT-5", Efforts: []string{"low", "medium", "high"}}},
			},
		},
	}

	prevJSON, err := json.Marshal(prev)
	if err != nil {
		t.Fatal(err)
	}
	if _, changed, _ := ComputeStateDelta(prev, prev, prevJSON); changed {
		t.Fatal("identical states reported changed=true")
	}

	// Mutate 1 thread's busy status, CompletionUnread, and AutomationRevision.
	next := prev
	next.AutomationRevision = 3
	next.Projects = append([]model.ProjectSnapshot(nil), prev.Projects...)
	next.Projects[1].Threads = append([]model.Thread(nil), prev.Projects[1].Threads...)
	next.Projects[1].Threads[7].Busy = true
	next.Projects[1].Threads[7].Status = "Running tests…"
	next.CompletionUnread = map[string]int64{"a": 1, "b": 2}

	nextJSON, err := json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	deltaJSON, changed, useFull := ComputeStateDelta(prev, next, nextJSON)
	if !changed || useFull {
		t.Fatalf("ComputeStateDelta changed=%v useFull=%v", changed, useFull)
	}
	if len(deltaJSON)*10 > len(nextJSON) {
		t.Fatalf("expected >10x payload reduction: delta=%d bytes vs full=%d bytes", len(deltaJSON), len(nextJSON))
	}

	reconstructed, err := ApplyStateDelta(prev, deltaJSON)
	if err != nil {
		t.Fatalf("ApplyStateDelta: %v", err)
	}
	gotJSON, err := json.Marshal(reconstructed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotJSON, nextJSON) {
		t.Fatalf("reconstructed state mismatch:\ngot:  %s\nwant: %s", gotJSON, nextJSON)
	}
}
