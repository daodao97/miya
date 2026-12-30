package registry

import (
	"testing"

	"miya/internal/chat/model"
	projectmodel "miya/internal/project/model"
)

func TestPinnedProjectsOrderAndPersistence(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	initial := []projectmodel.Project{
		{Name: "alpha", Path: "/tmp/alpha"},
		{Name: "miya", Path: "/tmp/miya"},
		{Name: "ruslink", Path: "/tmp/ruslink"},
		{Name: "subapi", Path: "/tmp/subapi"},
	}

	// Empty pin list preserves exact original order.
	unchanged := ApplyPinned(initial, nil)
	for i := range initial {
		if unchanged[i].Path != initial[i].Path || unchanged[i].Pinned {
			t.Fatalf("empty pin changed item %d: %+v", i, unchanged[i])
		}
	}

	// Pinning ruslink then miya places them first in that exact order.
	next, ok := TogglePinned(initial, "/tmp/ruslink")
	if !ok {
		t.Fatal("expected toggle pin ruslink to succeed")
	}
	next, ok = TogglePinned(next, "/tmp/miya")
	if !ok {
		t.Fatal("expected toggle pin miya to succeed")
	}
	SavePinnedProjects(PinnedPaths(next))

	loaded := LoadPinnedProjects()
	reapplied := ApplyPinned(initial, loaded)
	wantOrder := []string{"/tmp/ruslink", "/tmp/miya", "/tmp/alpha", "/tmp/subapi"}
	for i, want := range wantOrder {
		if reapplied[i].Path != want {
			t.Fatalf("index %d path = %q, want %q", i, reapplied[i].Path, want)
		}
		if (i < 2) != reapplied[i].Pinned {
			t.Fatalf("index %d pinned = %v, want %v", i, reapplied[i].Pinned, i < 2)
		}
	}

	// Sorting by activity preserves pinned order at the front.
	activity := map[string]int64{
		"/tmp/subapi":  100,
		"/tmp/alpha":   50,
		"/tmp/miya":    999,
		"/tmp/ruslink": 1,
	}
	sorted := SortPreservingPinned(reapplied, func(a, b projectmodel.Project) bool {
		return activity[a.Path] > activity[b.Path]
	})
	wantSorted := []string{"/tmp/ruslink", "/tmp/miya", "/tmp/subapi", "/tmp/alpha"}
	for i, want := range wantSorted {
		if sorted[i].Path != want {
			t.Fatalf("sorted index %d = %q, want %q", i, sorted[i].Path, want)
		}
	}

	// Remember keeps newly added project after pinned projects.
	withNew, added := Remember(sorted, "/tmp/gpt-pay")
	if !added {
		t.Fatal("expected new project to be added")
	}
	if !withNew[0].Pinned || withNew[0].Path != "/tmp/ruslink" || !withNew[1].Pinned || withNew[1].Path != "/tmp/miya" {
		t.Fatalf("Remember disturbed pinned front: %+v", withNew)
	}
	if withNew[2].Path != "/tmp/gpt-pay" {
		t.Fatalf("new project inserted at wrong slot: %+v", withNew)
	}
}

func TestMatchingProjectsIncludesZeroThreadProjects(t *testing.T) {
	projects := []model.ProjectSnapshot{
		{Name: "Miya", Path: "/work/miya", Pinned: true, Threads: []model.Thread{{ID: 1, Title: "Fix bug"}}},
		{Name: "SubAPI", Path: "/work/subapi", Threads: nil},
		{Name: "RusLink", Path: "/work/ruslink", Threads: []model.Thread{}},
	}
	matches := MatchingProjects(projects, "sub")
	if len(matches) != 1 || matches[0].Path != "/work/subapi" {
		t.Fatalf("MatchingProjects(sub) = %+v, want SubAPI", matches)
	}
	if len(MatchingProjects(projects, "   ")) != 0 {
		t.Fatal("blank query should return no project matches")
	}
}
