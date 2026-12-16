package antigravity

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"miya/internal/agent/antigravity/native"
	"miya/internal/chat/model"
)

type branchClient struct {
	calls   []string
	params  []native.SessionParams
	forkErr error
	id      string
}

func (c *branchClient) Call(_ context.Context, method string, params, result any) error {
	c.calls = append(c.calls, method)
	c.params = append(c.params, params.(native.SessionParams))
	if method == "session/fork" && c.forkErr != nil {
		return c.forkErr
	}
	result.(*native.Session).ID = c.id
	return nil
}

func TestEditBranchSession(t *testing.T) {
	p := projection{prefix: "turn1", sessionID: "source"}
	history := []model.Message{{Role: "user", TurnID: "turn1"}}
	for _, kind := range []string{"agent_thought_chunk", "agent_message_chunk"} {
		p.apply(&history, native.Update{Type: kind, MessageID: "step:3", Content: native.Content{Text: "reply"}}, 1, func() int { return len(history) + 1 })
		history[len(history)-1].TurnID = "turn1"
	}
	finishMessages(history, "completed", 2)
	if history[1].ItemID == history[2].ItemID {
		t.Fatal("thought and answer sharing a native step must have distinct item keys")
	}
	for _, tc := range []struct {
		name, version, source, turn string
		forkErr                     error
		want                        []string
	}{
		{"exact", "1.5.28", "source", "turn2", nil, []string{"session/fork"}},
		{"old-cli", "1.5.27", "source", "turn2", nil, []string{"session/new"}},
		{"unknown-version", "", "source", "turn2", nil, []string{"session/new"}},
		{"copied-history", "1.5.31", "other", "turn2", nil, []string{"session/new"}},
		{"steer", "1.5.31", "source", "turn1", nil, []string{"session/new"}},
		{"stale-step", "1.5.31", "source", "turn2", &native.RPCError{Code: -32602}, []string{"session/fork", "session/new"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caps := native.Capabilities{AgentVersion: tc.version, Session: map[string]json.RawMessage{"fork": json.RawMessage(`{}`)}}
			req := model.SendRequest{Text: "edited", TurnNote: "existing", EditBranch: &model.EditBranch{
				SessionID: tc.source, Message: model.Message{Role: "user", TurnID: tc.turn}, PromptIndex: 1, HistoryNote: "history",
			}}
			client := &branchClient{id: "branch", forkErr: tc.forkErr}
			params := native.SessionParams{Meta: map[string]any{"antigravity": true}}
			s, err := openPromptSession(t.Context(), client, caps, params, history, &req)
			if err != nil || s.ID != "branch" || !slices.Equal(client.calls, tc.want) {
				t.Fatalf("opened %q via %v: %v", s.ID, client.calls, err)
			}
			if client.calls[0] == "session/fork" {
				got, _ := json.Marshal(client.params[0].Meta)
				if client.params[0].SessionID != tc.source || string(got) != `{"antigravity":true,"jetbrains":{"air":{"fork":{"messageId":"step:3","version":1}}}}` {
					t.Fatalf("fork params: %+v", client.params[0])
				}
			}
			note := "existing"
			if client.calls[len(client.calls)-1] == "session/new" {
				note = "history\n\nexisting"
				if fresh := client.params[len(client.params)-1]; fresh.SessionID != "" || fresh.Meta["jetbrains"] != nil {
					t.Fatalf("fresh session included a fork point: %+v", fresh)
				}
			}
			if req.TurnNote != note || req.Text != "edited" {
				t.Fatalf("input = %q, note = %q", req.Text, req.TurnNote)
			}
		})
	}
}

func TestEditBranchRejectsSourceSession(t *testing.T) {
	c := &branchClient{id: "source"}
	req := model.SendRequest{EditBranch: &model.EditBranch{SessionID: "source"}}
	params := native.SessionParams{SessionID: "source"}
	if _, err := openPromptSession(t.Context(), c, native.Capabilities{}, params, nil, &req); err == nil || !slices.Equal(c.calls, []string{"session/new"}) {
		t.Fatalf("must not prompt or resume the source: %v, %v", c.calls, err)
	}
}
