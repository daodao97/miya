package view

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
)

// TestGroupCacheIncrementalEquivalenceProperty verifies the formal invariant
// that incremental tail regrouping in GroupCache.ofThread produces results
// identical to full ThreadMessageGroups(t, GroupMessages(t.Messages)) across
// randomized histories, timestamps, turn boundaries, and streaming mutations.
func TestGroupCacheIncrementalEquivalenceProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261208))

	makeMsg := func(id int, baseTs int64) model.Message {
		roles := []string{"user", "assistant", "assistant", "activity", "memory"}
		role := roles[rng.Intn(len(roles))]
		m := model.Message{
			ID:       id,
			Role:     role,
			ItemID:   fmt.Sprintf("item-%d", id),
			Content:  fmt.Sprintf("msg-%d-%d", id, rng.Intn(100)),
			SentAtMs: baseTs,
		}
		if rng.Intn(4) == 0 {
			m.SentAtMs = 0
		}
		if role == "assistant" || role == "activity" {
			m.TurnID = fmt.Sprintf("turn-%d", rng.Intn(4))
			if rng.Intn(5) == 0 {
				m.TurnID = ""
			}
		}
		if role == "activity" && rng.Intn(3) == 0 {
			m.Kind = "reasoning"
			m.Status = "completed"
			if rng.Intn(2) == 0 {
				m.Content = "   " // EmptyThought
			}
		}
		if role == "memory" {
			if rng.Intn(2) == 0 {
				m.Memory = &model.MemoryNotice{Explicit: true}
			}
		}
		if rng.Intn(4) == 0 {
			m.DiffStats = &model.DiffLineStats{Added: rng.Intn(10), Deleted: rng.Intn(5)}
		}
		return m
	}

	for trial := 0; trial < 300; trial++ {
		n := 1 + rng.Intn(40)
		ts := int64(1_700_000_000_000)
		msgs := make([]model.Message, n)
		for i := range msgs {
			ts += int64(rng.Intn(15)) * 60 * 1000 // 0..14 min jumps across 10-min boundary
			msgs[i] = makeMsg(i+1, ts)
		}
		th := model.Thread{
			ID:            1 + rng.Intn(3),
			Busy:          rng.Intn(2) == 0,
			TurnID:        []string{"", "turn-0", "turn-1", "turn-2"}[rng.Intn(4)],
			StartedAtMs:   1_700_000_000_000,
			CompletedAtMs: 1_700_000_010_000,
			Messages:      msgs,
		}
		if rng.Intn(3) == 0 {
			th.StartedAtMs, th.CompletedAtMs = 0, 0
		}

		var cache GroupCache
		rev := 1
		got := cache.ofThread(th, rev, -1, 0)
		want := msgfmt.ThreadMessageGroups(th, msgfmt.GroupMessages(th.Messages))
		if want == nil {
			want = []msgfmt.MessageGroup{}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("trial %d init mismatch:\ngot:  %#v\nwant: %#v", trial, got, want)
		}

		// Perform a sequence of random tail mutations and appends.
		nextID := n + 1
		for step := 0; step < 12; step++ {
			rev++
			dirtyFrom := len(th.Messages)
			switch rng.Intn(4) {
			case 0: // In-place edit of a random message
				idx := rng.Intn(len(th.Messages))
				th.Messages[idx] = makeMsg(th.Messages[idx].ID, th.Messages[idx].SentAtMs)
				dirtyFrom = idx
			case 1: // Append 1..3 new messages
				add := 1 + rng.Intn(3)
				dirtyFrom = len(th.Messages)
				for k := 0; k < add; k++ {
					ts += int64(rng.Intn(15)) * 60 * 1000
					th.Messages = append(th.Messages, makeMsg(nextID, ts))
					nextID++
				}
			case 2: // Edit tail + append
				idx := len(th.Messages) - 1
				th.Messages[idx].Content += " streamed"
				th.Messages[idx].Status = "completed"
				ts += int64(rng.Intn(15)) * 60 * 1000
				th.Messages = append(th.Messages, makeMsg(nextID, ts))
				nextID++
				dirtyFrom = idx
			case 3: // Toggle Busy / TurnID while also mutating tail
				th.Busy = !th.Busy
				idx := len(th.Messages) - 1
				th.Messages[idx].Content += "!"
				dirtyFrom = idx
			}

			got = cache.ofThread(th, rev, rev, dirtyFrom)
			want = msgfmt.ThreadMessageGroups(th, msgfmt.GroupMessages(th.Messages))
			if want == nil {
				want = []msgfmt.MessageGroup{}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("trial %d step %d (dirtyFrom=%d, busy=%v, turn=%q) mismatch:\ngot len=%d want len=%d\ngot:  %#v\nwant: %#v",
					trial, step, dirtyFrom, th.Busy, th.TurnID, len(got), len(want), got, want)
			}
		}
	}
}

// TestSameRenderedGroupInvariants verifies reflexivity, symmetry, invariance
// under runtime ID renumbering for stable ItemIDs, and sensitivity to every
// visually relevant mutation.
func TestSameRenderedGroupInvariants(t *testing.T) {
	base := msgfmt.MessageGroup{
		ID:            10,
		User:          false,
		TurnID:        "turn-1",
		Streaming:     false,
		Timestamp:     1_700_000_000_000,
		ShowTimestamp: true,
		DiffStats:     model.DiffLineStats{Added: 3, Deleted: 1},
		Files:         []msgfmt.FileChange{{Path: "a.go", Stats: model.DiffLineStats{Added: 3, Deleted: 1}}},
		Messages: []model.Message{
			{
				ID:       10,
				Role:     "assistant",
				TurnID:   "turn-1",
				ItemID:   "item-1",
				Content:  "hello **world**",
				Status:   "completed",
				Images:   []string{"file:///a.png"},
				SentAtMs: 1_700_000_000_000,
			},
		},
	}

	if !sameRenderedGroup(base, base) {
		t.Fatal("sameRenderedGroup is not reflexive")
	}

	// Renumbering runtime IDs while keeping ItemID must remain visually equal.
	renumbered := base
	renumbered.ID = 999
	renumbered.Messages = append([]model.Message(nil), base.Messages...)
	renumbered.Messages[0].ID = 999
	if !sameRenderedGroup(base, renumbered) || !sameRenderedGroup(renumbered, base) {
		t.Fatal("sameRenderedGroup failed invariance under stable-ItemID renumbering")
	}

	// Without a stable ItemID, ID changes MUST be treated as different.
	noItemA := base
	noItemA.Messages = append([]model.Message(nil), base.Messages...)
	noItemA.Messages[0].ItemID = ""
	noItemB := noItemA
	noItemB.Messages = append([]model.Message(nil), noItemA.Messages...)
	noItemB.Messages[0].ID = 777
	if sameRenderedGroup(noItemA, noItemB) {
		t.Fatal("sameRenderedGroup ignored ID change when ItemID was empty")
	}

	// Visually significant mutations must invalidate equality.
	mutations := []struct {
		name string
		edit func(g *msgfmt.MessageGroup)
	}{
		{"content", func(g *msgfmt.MessageGroup) { g.Messages[0].Content += "!" }},
		{"streaming", func(g *msgfmt.MessageGroup) { g.Streaming = true }},
		{"showTimestamp", func(g *msgfmt.MessageGroup) { g.ShowTimestamp = false }},
		{"diffStats", func(g *msgfmt.MessageGroup) { g.DiffStats.Added++ }},
		{"files", func(g *msgfmt.MessageGroup) { g.Files = append([]msgfmt.FileChange(nil), g.Files...); g.Files[0].Stats.Added++ }},
		{"images", func(g *msgfmt.MessageGroup) { g.Messages[0].Images = []string{"file:///b.png"} }},
		{"status", func(g *msgfmt.MessageGroup) { g.Messages[0].Status = "in_progress" }},
	}
	for _, tc := range mutations {
		cp := base
		cp.Messages = append([]model.Message(nil), base.Messages...)
		tc.edit(&cp)
		if sameRenderedGroup(base, cp) || sameRenderedGroup(cp, base) {
			t.Fatalf("sameRenderedGroup failed to detect mutation %q", tc.name)
		}
	}
}

// TestGroupCacheRenumberVersionInvariance proves that renumbering runtime
// message IDs while preserving stable ItemIDs does not bump GroupCache.version
// (preventing downstream reactive cascades), whereas any visual mutation bumps
// version immediately.
func TestGroupCacheRenumberVersionInvariance(t *testing.T) {
	var cache GroupCache
	thread := model.Thread{
		ID: 42,
		Messages: []model.Message{
			{ID: 1, Role: "user", TurnID: "t1", ItemID: "u1", Content: "hi", SentAtMs: 1_700_000_000_000},
			{ID: 2, Role: "assistant", TurnID: "t1", ItemID: "a1", Content: "hello", SentAtMs: 1_700_000_001_000},
		},
	}
	s1 := cache.snapshotOf(thread, 1, -1, 0)
	if s1.version == 0 || len(s1.groups) != 2 {
		t.Fatalf("unexpected initial snapshot: version=%d groups=%d", s1.version, len(s1.groups))
	}

	// Renumber all runtime IDs across multiple revisions: version must stay constant.
	for rev := 2; rev <= 5; rev++ {
		renumbered := thread
		renumbered.Messages = append([]model.Message(nil), thread.Messages...)
		for i := range renumbered.Messages {
			renumbered.Messages[i].ID += rev * 10
		}
		s := cache.snapshotOf(renumbered, rev, -1, 0)
		if s.version != s1.version {
			t.Fatalf("rev %d: renumber bumped version %d -> %d", rev, s1.version, s.version)
		}
	}

	// Mutating visible content must bump version.
	edited := thread
	edited.Messages = append([]model.Message(nil), thread.Messages...)
	edited.Messages[1].Content = "hello updated"
	s2 := cache.snapshotOf(edited, 6, -1, 0)
	if s2.version == s1.version {
		t.Fatalf("content mutation did not bump version (%d)", s2.version)
	}
}

