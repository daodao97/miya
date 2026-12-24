package usagestats

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"miya/internal/agent/catalog"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanAllAgentsAndDeduplication(t *testing.T) {
	root := t.TempDir()
	claudeDir := filepath.Join(root, "claude")
	codexDir := filepath.Join(root, "codex")
	piDir := filepath.Join(root, "pi")
	agyDir := filepath.Join(root, "gemini")

	// 1. Claude: duplicate message.id across streaming blocks + synthetic skipped.
	writeTestFile(t, filepath.Join(claudeDir, "projects", "p1", "s1.jsonl"), ""+
		`{"type":"assistant","timestamp":"2026-12-23T10:00:00Z","requestId":"req1","message":{"id":"msg1","model":"<synthetic>","usage":{"input_tokens":0,"output_tokens":0}}}`+"\n"+
		`{"type":"assistant","timestamp":"2026-12-23T10:00:01Z","requestId":"req2","message":{"id":"msg2","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":21322,"cache_read_input_tokens":0,"output_tokens":100,"cache_creation":{"ephemeral_5m_input_tokens":21322,"ephemeral_1h_input_tokens":0}}}}`+"\n"+
		`{"type":"assistant","timestamp":"2026-12-23T10:00:02Z","requestId":"req2","message":{"id":"msg2","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_creation_input_tokens":21322,"cache_read_input_tokens":0,"output_tokens":286,"cache_creation":{"ephemeral_5m_input_tokens":21322,"ephemeral_1h_input_tokens":0}}}}`+"\n"+
		`{"type":"assistant","timestamp":"2026-12-24T10:00:00Z","requestId":"req3","message":{"id":"msg3","model":"claude-opus-5-5","usage":{"input_tokens":100,"cache_creation_input_tokens":0,"cache_read_input_tokens":19900,"output_tokens":500}}}`+"\n",
	)

	// 2. Codex modern format: input_tokens includes cached_input_tokens, duplicate response_id deduped.
	writeTestFile(t, filepath.Join(codexDir, "sessions", "2026", "12", "24", "r1.jsonl"), ""+
		`{"timestamp":"2026-12-24T07:49:39Z","type":"token_usage_record","payload":{"response_id":"resp1","model":"gpt-6.3-astra","usage":{"input_tokens":16579,"cached_input_tokens":11520,"cache_write_input_tokens":0,"output_tokens":176,"reasoning_output_tokens":0,"total_tokens":16755}}}`+"\n"+
		`{"timestamp":"2026-12-24T07:49:40Z","type":"token_usage_record","payload":{"response_id":"resp1","model":"gpt-6.3-astra","usage":{"input_tokens":16579,"cached_input_tokens":11520,"cache_write_input_tokens":0,"output_tokens":176,"reasoning_output_tokens":0,"total_tokens":16755}}}`+"\n",
	)

	// 3. Codex legacy fallback format: only turn_context + token_count events.
	writeTestFile(t, filepath.Join(codexDir, "archived_sessions", "old.jsonl"), ""+
		`{"timestamp":"2026-12-22T08:00:00Z","type":"turn_context","payload":{"model":"gpt-5.4"}}`+"\n"+
		`{"timestamp":"2026-12-22T08:00:01Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1000,"cached_input_tokens":600,"output_tokens":200,"total_tokens":1200},"last_token_usage":{"input_tokens":1000,"cached_input_tokens":600,"output_tokens":200,"total_tokens":1200}}}}`+"\n"+
		`{"timestamp":"2026-12-22T08:00:02Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1000,"cached_input_tokens":600,"output_tokens":200,"total_tokens":1200},"last_token_usage":{"input_tokens":1000,"cached_input_tokens":600,"output_tokens":200,"total_tokens":1200}}}}`+"\n"+
		`{"timestamp":"2026-12-22T08:00:05Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":3000,"cached_input_tokens":2200,"output_tokens":500,"total_tokens":3500},"last_token_usage":{"input_tokens":2000,"cached_input_tokens":1600,"output_tokens":300,"total_tokens":2300}}}}`+"\n",
	)

	// 4. Pi: forked files containing duplicate message IDs should be deduped.
	piLine := `{"type":"message","id":"m42","timestamp":"2026-12-24T04:11:35Z","message":{"role":"assistant","model":"deepseek-v4-pro","usage":{"input":1000,"output":200,"cacheRead":9000,"cacheWrite":0,"totalTokens":10200}}}` + "\n"
	writeTestFile(t, filepath.Join(piDir, "sessions", "proj", "a.jsonl"), piLine)
	writeTestFile(t, filepath.Join(piDir, "sessions", "proj", "b.jsonl"), piLine)

	// 5. Antigravity: input_tokens is uncached, cache_read_tokens is separate.
	writeTestFile(t, filepath.Join(agyDir, "antigravity-cli", "brain", "conv-1", ".system_generated", "logs", "transcript.jsonl"), ""+
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-24T07:34:00Z","model":"gemini-4-neon-high","input_tokens":5000,"cache_read_tokens":15000,"output_tokens":400}`+"\n",
	)

	src := Sources{
		ClaudeDirs:      []string{claudeDir},
		CodexDirs:       []string{codexDir},
		PiDirs:          []string{piDir},
		AntigravityDirs: []string{agyDir},
		CachePath:       filepath.Join(root, "cache.json"),
	}

	report := Scan(context.Background(), src)
	if report.FilesScanned != 6 {
		t.Fatalf("expected 6 files scanned, got %d", report.FilesScanned)
	}

	now := time.Date(2026, 12, 24, 16, 0, 0, 0, time.Local)
	sum := report.Filter(RangeAll, "", now)

	// Verify total requests: Claude(2) + Codex modern(1) + Codex legacy(2) + Pi(1) + Agy(1) = 7.
	if sum.Total.Requests != 7 {
		t.Fatalf("expected 7 deduped requests, got %d", sum.Total.Requests)
	}

	// Verify exact Claude opus-5-5 cost on msg2:
	// 2 * 4/1e6 + 21322 * 5/1e6 + 286 * 20/1e6 = 0.112338
	// Plus msg3: 100 * 4/1e6 + 19900 * 0.2/1e6 + 500 * 20/1e6 = 0.0004 + 0.00398 + 0.01 = 0.01438
	// Total claude-opus-5-5 = 0.126718
	var claudeModel *ModelSummary
	var agyModel *ModelSummary
	var codexModern *ModelSummary
	for i := range sum.Models {
		switch sum.Models[i].Model {
		case "claude-opus-5-5":
			claudeModel = &sum.Models[i]
		case "gemini-4-neon-high":
			agyModel = &sum.Models[i]
		case "gpt-6.3-astra":
			codexModern = &sum.Models[i]
		}
	}
	if claudeModel == nil {
		t.Fatal("missing claude-opus-5-5 model summary")
	}
	if math.Abs(claudeModel.Counts.CostUSD-0.126718) > 1e-6 {
		t.Fatalf("claude-opus-5-5 cost = %.6f, want 0.126718", claudeModel.Counts.CostUSD)
	}
	if codexModern == nil {
		t.Fatal("missing gpt-6.3-astra model summary")
	}
	if codexModern.Counts.InputTokens != 5059 || codexModern.Counts.CacheReadTokens != 11520 {
		t.Fatalf("codex split wrong: input=%d cacheRead=%d", codexModern.Counts.InputTokens, codexModern.Counts.CacheReadTokens)
	}
	if agyModel == nil {
		t.Fatal("missing gemini-4-neon-high model summary")
	}
	// gemini-4-neon-high should match gemini-4-neon: in=3, out=15, cacheRead=0.15
	// 5000*3/1e6 + 15000*0.15/1e6 + 400*15/1e6 = 0.015 + 0.00225 + 0.006 = 0.02325
	if math.Abs(agyModel.Counts.CostUSD-0.02325) > 1e-6 {
		t.Fatalf("gemini-4-neon-high cost = %.6f, want 0.02325", agyModel.Counts.CostUSD)
	}
	if math.Abs(agyModel.Counts.CacheHitRate()-0.75) > 1e-6 {
		t.Fatalf("gemini-4-neon-high cache hit rate = %.4f, want 0.75", agyModel.Counts.CacheHitRate())
	}

	// Verify agent filter.
	piOnly := report.Filter(RangeAll, catalog.Pi, now)
	if piOnly.Total.Requests != 1 || piOnly.Total.CacheReadTokens != 9000 || math.Abs(piOnly.Total.CacheHitRate()-0.9) > 1e-6 {
		t.Fatalf("unexpected pi-only summary: %+v", piOnly.Total)
	}

	// Verify streaks (Dec 22, 23, 24 = 3 consecutive days).
	if sum.CurrentStreak != 3 || sum.LongestStreak != 3 {
		t.Fatalf("streaks = (%d, %d), want (3, 3)", sum.CurrentStreak, sum.LongestStreak)
	}

	// Verify cache reuse on second scan.
	report2 := Scan(context.Background(), src)
	if len(report2.Buckets) != len(report.Buckets) {
		t.Fatalf("cached scan buckets = %d, want %d", len(report2.Buckets), len(report.Buckets))
	}
}

func TestRangeFilterExcludesOlderDates(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local)
	r := Report{
		Buckets: []Bucket{
			{Date: "2026-12-24", Agent: catalog.Codex, Model: "gpt-6.3-astra", Counts: TokenCounts{InputTokens: 100, OutputTokens: 50, Requests: 1, CostUSD: 1.0}, Priced: true},
			{Date: "2026-12-10", Agent: catalog.Codex, Model: "gpt-6.3-astra", Counts: TokenCounts{InputTokens: 200, OutputTokens: 50, Requests: 1, CostUSD: 2.0}, Priced: true},
			{Date: "2026-10-01", Agent: catalog.Claude, Model: "claude-opus-5-5", Counts: TokenCounts{InputTokens: 300, OutputTokens: 50, Requests: 1, CostUSD: 3.0}, Priced: true},
		},
	}

	s7 := r.Filter(Range7Days, "", now)
	if s7.Total.Requests != 1 || s7.Total.CostUSD != 1.0 {
		t.Fatalf("7d filter mismatch: %+v", s7.Total)
	}
	// Heatmap still preserves all days for the selected agent filter.
	if len(s7.HeatmapDays) != 3 {
		t.Fatalf("expected 3 heatmap days, got %d", len(s7.HeatmapDays))
	}

	s30 := r.Filter(Range30Days, "", now)
	if s30.Total.Requests != 2 || s30.Total.CostUSD != 3.0 {
		t.Fatalf("30d filter mismatch: %+v", s30.Total)
	}

	sAll := r.Filter(RangeAll, "", now)
	if sAll.Total.Requests != 3 || sAll.Total.CostUSD != 6.0 {
		t.Fatalf("all filter mismatch: %+v", sAll.Total)
	}
}
