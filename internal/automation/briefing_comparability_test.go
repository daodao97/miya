package automation

import (
	"strings"
	"testing"
	"time"
)

func TestReportOutcomeInvariants(t *testing.T) {
	// Claiming recovered without user_outcome="succeeded" must downgrade to unknown.
	missingUser := (Report{
		Summary: "Upstream 403 on provider A",
		Outcome: OutcomeRecovered,
	}).Cleaned()
	if missingUser.EffectiveOutcome() != OutcomeUnknown || missingUser.Outcome != OutcomeUnknown {
		t.Fatalf("recovered without user_outcome = %q/%q, want unknown", missingUser.Outcome, missingUser.EffectiveOutcome())
	}
	if missingUser.IsIsolatedRecovered() {
		t.Fatal("missing user_outcome must not be treated as isolated recovered")
	}

	// Zero included sources when expected > 0 must force unknown even if caller said normal.
	noData := (Report{
		Summary:     "Reconciliation run",
		Outcome:     OutcomeNormal,
		UserOutcome: UserOutcomeSucceeded,
		Coverage:    &Coverage{Expected: 5, Included: 0, Missing: []string{"provider-a", "provider-b"}},
	}).Cleaned()
	if noData.EffectiveOutcome() != OutcomeUnknown || !noData.IsUnknownData() {
		t.Fatalf("zero-coverage report outcome = %q, want unknown", noData.EffectiveOutcome())
	}

	// Isolated recovered with verified user_outcome="succeeded" is valid.
	recovered := (Report{
		Summary:     "Provider A returned 403; fallback channel succeeded for user",
		Outcome:     OutcomeRecovered,
		UserOutcome: UserOutcomeSucceeded,
		IncidentKey: "subapi:provider-a-403",
		Severity:    SeverityInfo,
	}).Cleaned()
	if recovered.EffectiveOutcome() != OutcomeRecovered || !recovered.IsIsolatedRecovered() {
		t.Fatalf("valid isolated recovered report failed: %+v", recovered)
	}
}

func TestCompareRunMetricsWindowAndUnknownData(t *testing.T) {
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	t1 := t0.Add(24 * time.Hour)
	sample := 50
	runs := []Run{
		{
			Started:  t0,
			Finished: t0.Add(time.Minute),
			Result:   Passed,
			Report: &Report{
				Summary:  "Yesterday",
				Window:   "24h",
				Coverage: &Coverage{Expected: 4, Included: 4},
				Metrics:  []Metric{{Name: "Success rate", Value: "99.0", Unit: "%", Sample: &sample}},
			},
		},
		{
			Started:  t1,
			Finished: t1.Add(time.Minute),
			Result:   Passed,
			Report: &Report{
				Summary:  "Today partial window",
				Window:   "6h",
				Coverage: &Coverage{Expected: 4, Included: 4},
				Metrics:  []Metric{{Name: "Success rate", Value: "97.5", Unit: "%", Sample: &sample}},
			},
		},
	}
	comps := CompareRunMetrics(runs, 1)
	if len(comps) != 1 || comps[0].Comparable || comps[0].Reason != "window_mismatch" {
		t.Fatalf("window mismatch comparison = %+v, want Comparable=false reason=window_mismatch", comps)
	}
	if MetricIncomparableLabel("window_mismatch") == "" {
		t.Fatal("missing localized label for window_mismatch")
	}

	// Same window becomes comparable and reports percentage points.
	runs[1].Report.Window = "24h"
	comps = CompareRunMetrics(runs, 1)
	if len(comps) != 1 || !comps[0].Comparable || comps[0].DeltaText != "-1.5 pp" {
		t.Fatalf("same-window comparison = %+v, want Comparable=true delta=-1.5 pp", comps)
	}

	// Unknown outcome suppresses delta fabrication.
	runs[1].Report.Outcome = OutcomeUnknown
	comps = CompareRunMetrics(runs, 1)
	if len(comps) != 1 || comps[0].Comparable {
		t.Fatalf("unknown outcome should not fabricate delta: %+v", comps)
	}
}

func TestBriefingRecoveredAnomalyAndIncidentDedupe(t *testing.T) {
	w := newWakeHarness(t)
	now := w.now
	a := Automation{ID: "subapi-recon", Name: "SubAPI Reconciliation", Enabled: true}
	r1 := Run{
		Started:  now.Add(-4 * time.Hour),
		Finished: now.Add(-4*time.Hour + time.Minute),
		Result:   Passed,
		Summary:  "Provider A 403, fallback succeeded",
		Report: &Report{
			Summary:     "Provider A 403, fallback succeeded",
			Outcome:     OutcomeRecovered,
			UserOutcome: UserOutcomeSucceeded,
			IncidentKey: "subapi:provider-a-403",
		},
	}
	r2 := Run{
		Started:  now.Add(-2 * time.Hour),
		Finished: now.Add(-2*time.Hour + time.Minute),
		Result:   Passed,
		Summary:  "Provider A 403, fallback succeeded",
		Report: &Report{
			Summary:     "Provider A 403, fallback succeeded",
			Outcome:     OutcomeRecovered,
			UserOutcome: UserOutcomeSucceeded,
			IncidentKey: "subapi:provider-a-403",
		},
	}
	if !quietRun(a, r1) {
		t.Fatal("isolated recovered anomaly with user_outcome=succeeded should be quiet (briefing only)")
	}

	w.rn.Store.Automations = append(w.rn.Store.Automations, a)
	w.rn.Store.Runs[a.ID] = []Run{r1, r2}
	if att := NeedsAttentionAt([]View{w.rn.View(a, now)}, now); len(att) != 0 {
		t.Fatalf("isolated recovered anomaly should not clutter NeedsAttention: %+v", att)
	}
	body, ok := w.rn.BriefingText(now.Add(-24*time.Hour), now)
	if !ok {
		t.Fatal("expected briefing text")
	}
	if !strings.Contains(body, "Recovered without user impact (1)") {
		t.Fatalf("expected deduplicated recovered anomaly count=1 in briefing, got:\n%s", body)
	}

	// Ongoing degraded incident suppresses duplicate notification until escalated.
	inc1 := Run{
		Started:  now.Add(-3 * time.Hour),
		Finished: now.Add(-3*time.Hour + time.Minute),
		Result:   Passed,
		Report: &Report{
			Summary:     "Upstream latency elevated",
			Outcome:     OutcomeDegraded,
			IncidentKey: "subapi:latency",
			Severity:    SeverityWarning,
		},
	}
	inc2 := Run{
		Started:  now.Add(-2 * time.Hour),
		Finished: now.Add(-2*time.Hour + time.Minute),
		Result:   Passed,
		Report: &Report{
			Summary:     "Upstream latency still elevated",
			Outcome:     OutcomeDegraded,
			IncidentKey: "subapi:latency",
			Severity:    SeverityWarning,
		},
	}
	inc3 := Run{
		Started:  now.Add(-1 * time.Hour),
		Finished: now.Add(-1*time.Hour + time.Minute),
		Result:   Passed,
		Report: &Report{
			Summary:     "Upstream failures affecting users",
			Outcome:     OutcomeDegraded,
			UserOutcome: UserOutcomeFailed,
			IncidentKey: "subapi:latency",
			Severity:    SeverityUrgent,
		},
	}
	w.rn.Store.Runs[a.ID] = []Run{inc1, inc2, inc3}
	count, firstAt, prev := w.rn.Store.IncidentStats(a.ID, "subapi:latency", inc2.Started)
	if count != 2 || !firstAt.Equal(inc1.Started) || prev == nil {
		t.Fatalf("IncidentStats(inc2) = (%d, %v, %v), want (2, %v, non-nil)", count, firstAt, prev, inc1.Started)
	}
	if incidentEscalated(inc2, *prev) {
		t.Fatal("same-severity ongoing incident should not escalate")
	}
	if !incidentEscalated(inc3, *prev) {
		t.Fatal("urgent / user-impacting incident must escalate")
	}

	// Verify live notice deduplication and escalation on Runner.notice.
	w.h.notices = nil
	w.rn.notice(a, inc2)
	if len(w.h.notices) != 0 {
		t.Fatalf("duplicate ongoing incident should suppress push alert, got %d notices", len(w.h.notices))
	}
	w.rn.notice(a, inc3)
	if len(w.h.notices) != 1 || !w.h.notices[0].Urgent {
		t.Fatalf("escalated incident should deliver urgent notice, got %+v", w.h.notices)
	}
}
