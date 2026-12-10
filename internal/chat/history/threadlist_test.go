package history

import (
	"testing"

	"miya/internal/chat/model"
)

func TestWriteAndLoadPreserveProfileID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())

	in := map[string][]model.Thread{
		"/tmp/project": {
			{
				ID:        1,
				ServerID:  "1a90fc50-dcd7-4a1e-a6e2-aeb446dbea78",
				Title:     "agy1 chat",
				Agent:     "antigravity",
				ProfileID: "antigravity-agy1",
				Project:   "project",
				Resumed:   true,
			},
		},
	}
	Write(in)

	got := Load()
	threads := got["/tmp/project"]
	if len(threads) != 1 {
		t.Fatalf("expected 1 loaded thread, got %d", len(threads))
	}
	if threads[0].ProfileID != "antigravity-agy1" {
		t.Fatalf("expected ProfileID=antigravity-agy1 after Write/Load, got %q", threads[0].ProfileID)
	}
	before := MetaOf(model.Thread{ID: 1, Agent: "antigravity"})
	after := MetaOf(threads[0])
	if before == after || after.ProfileID != "antigravity-agy1" {
		t.Fatalf("expected MetaOf to track ProfileID, got %+v", after)
	}
}
