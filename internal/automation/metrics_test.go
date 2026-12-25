package automation

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"miya/internal/chat/model"
	"miya/internal/notification"
	"miya/internal/project/worktree"
	"miya/locales"
)

type metricsStubHost struct{}

func (metricsStubHost) Dispatch(f func())                     { f() }
func (metricsStubHost) Submit(model.SendRequest) int          { return 0 }
func (metricsStubHost) Thread(int) model.Thread               { return model.Thread{} }
func (metricsStubHost) UpdateThread(int, func(*model.Thread)) {}
func (metricsStubHost) AwaitsUser(model.Thread) bool          { return false }
func (metricsStubHost) Outcome(int) (string, string)          { return "", "" }
func (metricsStubHost) AutoReport(model.Thread) *Report       { return nil }
func (metricsStubHost) Deliver(notification.Notice)           {}
func (metricsStubHost) SyncLoginItem(bool)                    {}
func (metricsStubHost) Changed()                              {}
func (metricsStubHost) AddWorkspace(string)                   {}
func (metricsStubHost) RemoveWorkspace(string)                {}

func intPtr(v int) *int { return &v }

func TestCompareRunMetricsComparableAndPercentagePoints(t *testing.T) {
	t.Cleanup(func() { locales.SetCurrent("en") })
	base := atLocal("2026-11-15 09:00")
	runs := []Run{
		{
			Started:  base,
			Finished: base.Add(2 * time.Minute),
			Result:   Passed,
			Report: &Report{
				Summary:  "Baseline run",
				Coverage: &Coverage{Expected: 48, Included: 48},
				Metrics: []Metric{
					{Name: "Error rate", Value: "2.5", Unit: "%", Scope: "24h", Sample: intPtr(120)},
					{Name: "Open items", Value: "12", Unit: "items", Scope: "24h"},
					{Name: "Latency", Value: "1.2", Unit: "s"},
					{Name: "Tiny sample rate", Value: "5.0", Unit: "%", Sample: intPtr(4)},
				},
			},
		},
		{
			Started:  base.Add(time.Hour),
			Finished: base.Add(time.Hour + 2*time.Minute),
			Result:   Passed,
			Report: &Report{
				Summary:  "Partial run",
				Coverage: &Coverage{Expected: 48, Included: 12, Missing: []string{"shard-b"}},
				Metrics: []Metric{
					{Name: "Error rate", Value: "9.9", Unit: "%", Scope: "24h", Sample: intPtr(30)},
				},
			},
		},
		{
			Started:  base.Add(2 * time.Hour),
			Finished: base.Add(2*time.Hour + 2*time.Minute),
			Result:   Passed,
			Report: &Report{
				Summary:  "Current run",
				Coverage: &Coverage{Expected: 48, Included: 48},
				Metrics: []Metric{
					{Name: "Error rate", Value: "1.8", Unit: "%", Scope: "24h", Sample: intPtr(140)},
					{Name: "Open items", Value: "15", Unit: "items", Scope: "24h"},
					{Name: "Latency", Value: "800", Unit: "ms"},
					{Name: "Tiny sample rate", Value: "2.0", Unit: "%", Sample: intPtr(3)},
					{Name: "Fresh metric", Value: "42"},
				},
			},
		},
	}

	// Partial coverage run must never produce fabricated deltas.
	partialComps := CompareRunMetrics(runs, 1)
	if len(partialComps) != 1 || partialComps[0].Comparable || partialComps[0].DeltaText != "" || partialComps[0].Reason != "coverage_incomplete" {
		t.Fatalf("partial coverage fabricated delta: %+v", partialComps)
	}

	// Current full-coverage run compares against Run 0 (skipping partial Run 1).
	locales.SetCurrent("en")
	comps := CompareRunMetrics(runs, 2)
	if len(comps) != 5 {
		t.Fatalf("got %d comparisons, want 5", len(comps))
	}
	if !comps[0].Comparable || !comps[0].IsRatio || comps[0].DeltaText != "-0.7 pp" {
		t.Fatalf("ratio delta should use percentage points: %+v", comps[0])
	}
	if !comps[1].Comparable || comps[1].IsRatio || comps[1].DeltaText != "+3 items" {
		t.Fatalf("count delta mismatch: %+v", comps[1])
	}
	if comps[2].Comparable || comps[2].DeltaText != "" || comps[2].Reason != "unit_mismatch" {
		t.Fatalf("unit mismatch fabricated delta: %+v", comps[2])
	}
	if comps[3].Comparable || comps[3].DeltaText != "" || comps[3].Reason != "insufficient_sample" {
		t.Fatalf("small sample fabricated delta: %+v", comps[3])
	}
	if comps[4].Comparable || comps[4].DeltaText != "" || comps[4].Reason != "no_baseline" {
		t.Fatalf("missing baseline fabricated delta: %+v", comps[4])
	}

	// Chinese locale uses 个百分点 for ratio deltas.
	locales.SetCurrent("zh-Hans")
	zhComps := CompareRunMetrics(runs, 2)
	if !zhComps[0].Comparable || !strings.Contains(zhComps[0].DeltaText, "个百分点") {
		t.Fatalf("expected Chinese percentage points, got %+v", zhComps[0])
	}
}

func TestCompareRunMetricsRejectsScopeAndCoverageDenominatorMismatch(t *testing.T) {
	base := atLocal("2026-11-15 09:00")
	runs := []Run{
		{
			Started:  base,
			Finished: base.Add(time.Minute),
			Result:   Passed,
			Report: &Report{
				Summary:  "Prev",
				Coverage: &Coverage{Expected: 10, Included: 10},
				Metrics:  []Metric{{Name: "Pass rate", Value: "90", Unit: "%", Scope: "7d"}},
			},
		},
		{
			Started:  base.Add(time.Hour),
			Finished: base.Add(time.Hour + time.Minute),
			Result:   Passed,
			Report: &Report{
				Summary:  "Scope changed",
				Coverage: &Coverage{Expected: 10, Included: 10},
				Metrics:  []Metric{{Name: "Pass rate", Value: "95", Unit: "%", Scope: "24h"}},
			},
		},
		{
			Started:  base.Add(2 * time.Hour),
			Finished: base.Add(2*time.Hour + time.Minute),
			Result:   Passed,
			Report: &Report{
				Summary:  "Coverage expected changed",
				Coverage: &Coverage{Expected: 20, Included: 20},
				Metrics:  []Metric{{Name: "Pass rate", Value: "95", Unit: "%", Scope: "7d"}},
			},
		},
	}
	scopeComp := CompareRunMetrics(runs, 1)
	if scopeComp[0].Comparable || scopeComp[0].Reason != "scope_mismatch" {
		t.Fatalf("expected scope_mismatch, got %+v", scopeComp[0])
	}
	covComp := CompareRunMetrics(runs, 2)
	if covComp[0].Comparable || covComp[0].Reason != "coverage_mismatch" {
		t.Fatalf("expected coverage_mismatch, got %+v", covComp[0])
	}
}

func TestNeedsAttentionIncludesExplicitAcceptanceAndExcludesRoutineSuccess(t *testing.T) {
	now := atLocal("2026-11-15 10:00")
	routine := Run{
		Started:  now.Add(-2 * time.Hour),
		Finished: now.Add(-time.Hour),
		Result:   Passed,
		Verdict:  VerdictVerified,
		Summary:  "All green",
		Report:   &Report{Summary: "All green"},
	}
	explicit := Run{
		Started:  now.Add(-2 * time.Hour),
		Finished: now.Add(-time.Hour),
		Result:   Passed,
		Verdict:  VerdictUnchecked,
		Summary:  "Release audit ready",
		Report:   &Report{Summary: "Release audit ready", NeedsAcceptance: true},
	}
	views := []View{
		{Automation: Automation{ID: "routine", Name: "Routine", Enabled: true}, Runs: []Run{routine}},
		{Automation: Automation{ID: "explicit", Name: "Release Audit", Enabled: true}, Runs: []Run{explicit}},
	}
	got := NeedsAttentionAt(views, now)
	if len(got) != 1 || got[0].ID != "explicit" || got[0].Kind != AttentionAcceptance {
		t.Fatalf("unexpected attention items: %+v", got)
	}
	// Once accepted, it leaves NeedsAttention; undoing returns it.
	views[1].Runs[0].AcceptedAt = now
	if got := NeedsAttentionAt(views, now); len(got) != 0 {
		t.Fatalf("accepted report still in attention: %+v", got)
	}
}

func TestAcceptReportVersionIdempotentStaleAndSeparatedFromApprovals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "automations.json")
	now := atLocal("2026-11-15 10:00")
	started := now.Add(-10 * time.Minute)
	rn := NewRunner(metricsStubHost{}, path)
	rn.Now = func() time.Time { return now }
	rn.Store.Automations = []Automation{{
		ID:           "auto-1",
		Name:         "Check",
		Project:      t.TempDir(),
		Agent:        "codex",
		Schedule:     "0 9 * * *",
		Instructions: "Check",
		Enabled:      true,
	}}
	rn.Store.Runs["auto-1"] = []Run{{
		Started:       started,
		Finished:      now.Add(-5 * time.Minute),
		Result:        Passed,
		Verdict:       VerdictUnchecked,
		Summary:       "Initial report",
		Worktree:      &worktree.Worktree{Dir: "/tmp/wt", Branch: "auto/1"},
		WorktreeState: WorktreeKept,
		Changes:       worktree.Changes{Commits: 1},
		Report:        &Report{Summary: "Initial report", NeedsAcceptance: true},
	}}
	rn.Store.Reviews = []Review{{ID: "rev-1", Automation: "auto-1", Action: "git push", Requested: now, State: ReviewPending}}
	rn.Persist()

	ver := rn.Store.Runs["auto-1"][0].ReportVersion()
	if ver == "" {
		t.Fatal("expected non-empty report version")
	}
	// Stale version must be rejected.
	if err := rn.AcceptReportVersion("auto-1", started, "stale-version", true); err == nil || !strings.Contains(err.Error(), "STALE_REVISION") {
		t.Fatalf("stale version not rejected: %v", err)
	}
	// Matching version accepts and stays idempotent on repeat.
	if err := rn.AcceptReportVersion("auto-1", started, ver, true); err != nil {
		t.Fatalf("accept failed: %v", err)
	}
	firstAccepted := rn.Store.Runs["auto-1"][0].AcceptedAt
	now = now.Add(time.Minute)
	if err := rn.AcceptReportVersion("auto-1", started, ver, true); err != nil {
		t.Fatalf("repeat accept failed: %v", err)
	}
	if !rn.Store.Runs["auto-1"][0].AcceptedAt.Equal(firstAccepted) {
		t.Fatal("repeat accept mutated AcceptedAt instead of being idempotent")
	}
	// Acceptance MUST NOT alter verdict, worktree merge state, or pending approvals.
	r := rn.Store.Runs["auto-1"][0]
	if r.Verdict != VerdictUnchecked || r.WorktreeState != WorktreeKept || len(rn.Store.PendingReviews("auto-1")) != 1 {
		t.Fatalf("acceptance altered verdict/worktree/reviews: %+v reviews=%+v", r, rn.Store.Reviews)
	}
	// Persistence across reload.
	reloaded := Load(path)
	if !reloaded.Runs["auto-1"][0].AcceptedAt.Equal(firstAccepted) {
		t.Fatal("acceptance did not persist across reload")
	}
	// Undo acceptance.
	if err := rn.AcceptReportVersion("auto-1", started, ver, false); err != nil {
		t.Fatalf("undo failed: %v", err)
	}
	if !rn.Store.Runs["auto-1"][0].AcceptedAt.IsZero() {
		t.Fatal("undo did not clear AcceptedAt")
	}
	// Repeat undo is idempotent.
	if err := rn.AcceptReportVersion("auto-1", started, ver, false); err != nil {
		t.Fatalf("repeat undo failed: %v", err)
	}
}
