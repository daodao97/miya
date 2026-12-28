package usagestats

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestCachedReportSurvivesRestartAndCancelledRefresh(t *testing.T) {
	root := t.TempDir()
	src := Sources{CodexDirs: []string{root}, CachePath: filepath.Join(root, "cache.json")}
	log := filepath.Join(root, "sessions", "private-session.jsonl")
	writeTestFile(t, log, `{"type":"token_usage_record","payload":{"response_id":"private-id","model":"gpt-5.4","usage":{"input_tokens":1200,"output_tokens":60}}}`)
	want := Scan(t.Context(), src)
	if len(want.Buckets) != 1 {
		t.Fatalf("unexpected initial report: %+v", want)
	}
	data, err := os.ReadFile(src.reportPath())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("private-id")) || bytes.Contains(data, []byte(root)) {
		t.Fatal("the report cache contains individual response IDs or source paths")
	}

	// The compact report must stand alone, even without the logs or event cache.
	memCacheMu.Lock()
	delete(memCaches, src.CachePath)
	memCacheMu.Unlock()
	for _, path := range []string{log, src.CachePath} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	check := func() {
		t.Helper()
		got, ok := src.CachedReport()
		if !ok || !got.GeneratedAt.Equal(want.GeneratedAt) || !slices.Equal(got.Buckets, want.Buckets) ||
			got.FilesScanned != want.FilesScanned || got.PricingLoaded != want.PricingLoaded {
			t.Fatalf("restored %+v, want %+v", got, want)
		}
	}
	check()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	Scan(ctx, src)
	check()

	// Deleting the last log is a valid change; a complete empty scan replaces
	// the old snapshot, including when the event cache was empty already.
	want = Scan(t.Context(), src)
	if len(want.Buckets) != 0 {
		t.Fatal("stale log counted after removal")
	}
	check()
}

func TestCachedReportRejectsOtherSourcesAndInvalidSnapshots(t *testing.T) {
	root := t.TempDir()
	src := Sources{CodexDirs: []string{root}, CachePath: filepath.Join(root, "cache.json")}
	if _, ok := src.CachedReport(); ok {
		t.Fatal("missing snapshot treated as a report")
	}
	r := Report{GeneratedAt: time.Now().Add(-24 * time.Hour)}
	src.saveReport(r)
	if got, ok := src.CachedReport(); !ok || !got.GeneratedAt.Equal(r.GeneratedAt) {
		t.Fatal("stale report should be available during refresh")
	}
	other := src
	other.ClaudeDirs = []string{"other-profile"}
	if _, ok := other.CachedReport(); ok {
		t.Fatal("reused report across profile changes")
	}
	src.saveReport(Report{})
	if _, ok := src.CachedReport(); ok {
		t.Fatal("accepted uninitialized report")
	}
	writeTestFile(t, src.reportPath(), "{")
	if _, ok := src.CachedReport(); ok {
		t.Fatal("accepted corrupt JSON")
	}
}
