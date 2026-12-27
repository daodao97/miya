package memory

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkStoreSearch(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) {
			scope, err := ProjectScope(b.TempDir())
			if err != nil {
				b.Fatalf("ProjectScope: %v", err)
			}
			store := New(filepath.Join(b.TempDir(), "memory"))
			base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			store.now = func() time.Time { return base }

			d := document{Format: FormatVersion, Scope: scope, Entries: make([]Entry, 0, n)}
			for i := 0; i < n; i++ {
				content := fmt.Sprintf("Project fact number %d about module-%d and handler-%d with configuration details", i, i%37, i%53)
				if i == n/2 {
					content = "Use PostgreSQL connection pooling with pgxpool max_conns=20 for billing service"
				}
				d.Entries = append(d.Entries, Entry{
					ID:         fmt.Sprintf("m-%04d", i),
					Version:    1,
					Scope:      scope,
					Kind:       "fact",
					State:      EntryActive,
					Content:    content,
					ObservedAt: base.Add(time.Duration(i) * time.Second),
					Sources:    []Source{{EvidenceKind: "manual", Thread: "t-1", ObservedAt: base}},
				})
			}
			if err := store.commit(d); err != nil {
				b.Fatalf("commit: %v", err)
			}
			// Warm initial load & index
			if got, err := store.Search(scope, "pgxpool billing", "", 5); err != nil || len(got) == 0 {
				b.Fatalf("warm Search failed: got=%d err=%v", len(got), err)
			}

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				got, err := store.Search(scope, "pgxpool billing", "", 5, "postgres pool")
				if err != nil || len(got) == 0 {
					b.Fatalf("Search: got=%d err=%v", len(got), err)
				}
			}
		})
	}
}
