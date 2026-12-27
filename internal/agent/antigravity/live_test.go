package antigravity

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"miya/internal/agent/antigravity/native"
	"miya/internal/chat/model"
)

// MIYA_AGY_LIVE_BINARY=$(which agy) go test -run TestLiveACP ./internal/agent/antigravity
func TestLiveACP(t *testing.T) {
	binary := os.Getenv("MIYA_AGY_LIVE_BINARY")
	if binary == "" {
		t.Skip("set MIYA_AGY_LIVE_BINARY to an authenticated Antigravity CLI")
	}
	cwd := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	o := sessionObserver{}
	client, err := native.Start(ctx, binary, cwd, o.handle)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Stop()
	caps, err := client.Initialize(ctx)
	if err != nil {
		t.Fatal(err)
	}
	params, err := sessionParams(caps, binary, cwd, "", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	s, err := openSession(ctx, client, caps, params, false)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSession(client, caps, s.ID)
	reason, err := client.Prompt(ctx, s.ID, []native.Content{{Type: "text", Text: "Reply with only: ACP OK"}}, nil)
	if err != nil || reason != "end_turn" {
		t.Fatalf("prompt: stopReason=%q, error=%v", reason, err)
	}
	var messages []model.Message
	p := projection{prefix: "live"}
	for _, e := range o.events() {
		if e.SessionID == s.ID {
			p.apply(&messages, e.Update, 1, func() int { return len(messages) + 1 })
		}
	}
	var answer strings.Builder
	for _, m := range messages {
		if m.Role == "assistant" {
			answer.WriteString(m.Content)
		}
	}
	if !strings.Contains(answer.String(), "ACP OK") {
		t.Fatalf("streamed answer = %q", answer.String())
	}
	if caps.Session["list"] != nil {
		sessions, err := client.List(ctx, cwd)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, listed := range sessions {
			found = found || listed.ID == s.ID
		}
		if !found {
			t.Error("session/list did not return the prompted session")
		}
	}
	t.Logf("ACP session %s, streamed answer %q", s.ID, answer.String())
}
