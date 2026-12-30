package automation

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// MinComparableSample is the minimum sample count required before showing a
// numeric delta for metrics that declare an explicit sample size.
const MinComparableSample = 10

// MetricComparison holds one metric from a run alongside its delta against the
// latest comparable earlier run of the same automation, if a valid baseline
// exists. When Comparable is false, no delta is fabricated.
type MetricComparison struct {
	Metric        Metric    `json:"metric"`
	Comparable    bool      `json:"comparable,omitempty"`
	Delta         float64   `json:"delta,omitempty"`
	IsRatio       bool      `json:"is_ratio,omitempty"`
	Unit          string    `json:"unit,omitempty"`
	DeltaText     string    `json:"delta_text,omitempty"`
	PreviousValue string    `json:"previous_value,omitempty"`
	BaselineAt    time.Time `json:"baseline_at,omitzero"`
	Reason        string    `json:"reason,omitempty"`
}

// CompareRunMetrics compares the structured metrics of runs[idx] against
// earlier finished non-auto runs of the same automation. A delta is produced
// only when metric name, normalized unit, declared scope, coverage
// comparability, and sample sufficiency all hold.
func CompareRunMetrics(runs []Run, idx int) []MetricComparison {
	if idx < 0 || idx >= len(runs) {
		return nil
	}
	cur := runs[idx]
	if cur.Report == nil || len(cur.Report.Metrics) == 0 {
		return nil
	}
	out := make([]MetricComparison, 0, len(cur.Report.Metrics))
	for _, m := range cur.Report.Metrics {
		out = append(out, compareSingleMetric(runs, idx, cur, m))
	}
	return out
}

func compareSingleMetric(runs []Run, idx int, cur Run, m Metric) MetricComparison {
	comp := MetricComparison{Metric: m}
	if cur.Report.Auto {
		comp.Reason = "no_baseline"
		return comp
	}
	curVal, curUnit, ok := parseMetricValue(string(m.Value), m.Unit)
	if !ok {
		comp.Reason = "non_numeric"
		return comp
	}
	comp.Unit = curUnit
	comp.IsRatio = curUnit == "%"
	if cur.Report.IsUnknownData() {
		comp.Reason = "coverage_incomplete"
		return comp
	}
	if cur.Report.Coverage != nil {
		if cur.Report.Coverage.Partial() || cur.Report.Coverage.Included <= 0 {
			comp.Reason = "coverage_incomplete"
			return comp
		}
	}
	if m.Sample != nil && *m.Sample < MinComparableSample {
		comp.Reason = "insufficient_sample"
		return comp
	}

	curName := normalizeMetricKey(m.Name)
	curScope := normalizeMetricKey(m.Scope)
	curWindow := normalizeMetricKey(cur.Report.Window)
	fallbackReason := "no_baseline"

	for i := idx - 1; i >= 0; i-- {
		prev := runs[i]
		if !prev.Started.Before(cur.Started) || prev.Result == Running || prev.Result == Skipped || prev.Report == nil || prev.Report.Auto {
			continue
		}
		pm, found := findMetricByName(prev.Report.Metrics, curName)
		if !found {
			continue
		}
		if prev.Report.IsUnknownData() {
			if fallbackReason == "no_baseline" {
				fallbackReason = "coverage_incomplete"
			}
			continue
		}
		if reason := compareCoverage(cur.Report.Coverage, prev.Report.Coverage); reason != "" {
			if fallbackReason == "no_baseline" {
				fallbackReason = reason
			}
			continue
		}
		if curWindow != normalizeMetricKey(prev.Report.Window) {
			if fallbackReason == "no_baseline" {
				fallbackReason = "window_mismatch"
			}
			continue
		}
		prevVal, prevUnit, prevOK := parseMetricValue(string(pm.Value), pm.Unit)
		if !prevOK {
			if fallbackReason == "no_baseline" {
				fallbackReason = "non_numeric"
			}
			continue
		}
		if prevUnit != curUnit {
			if fallbackReason == "no_baseline" {
				fallbackReason = "unit_mismatch"
			}
			continue
		}
		if normalizeMetricKey(pm.Scope) != curScope {
			if fallbackReason == "no_baseline" {
				fallbackReason = "scope_mismatch"
			}
			continue
		}
		if pm.Sample != nil && *pm.Sample < MinComparableSample {
			if fallbackReason == "no_baseline" {
				fallbackReason = "insufficient_sample"
			}
			continue
		}

		delta := curVal - prevVal
		if math.Abs(delta) < 1e-9 {
			delta = 0
		}
		comp.Comparable = true
		comp.Delta = delta
		comp.PreviousValue = strings.TrimSpace(string(pm.Value)) + strings.TrimSpace(pm.Unit)
		comp.BaselineAt = prev.Started
		comp.DeltaText = FormatMetricDelta(delta, curUnit, comp.IsRatio)
		return comp
	}

	comp.Reason = fallbackReason
	return comp
}

func findMetricByName(metrics []Metric, normName string) (Metric, bool) {
	for _, m := range metrics {
		if normalizeMetricKey(m.Name) == normName {
			return m, true
		}
	}
	return Metric{}, false
}

func compareCoverage(cur, prev *Coverage) string {
	if cur == nil && prev == nil {
		return ""
	}
	if cur == nil || prev == nil {
		return "coverage_mismatch"
	}
	if cur.Partial() || prev.Partial() || cur.Included <= 0 || prev.Included <= 0 {
		return "coverage_incomplete"
	}
	if cur.Expected != prev.Expected || cur.Included != prev.Included {
		return "coverage_mismatch"
	}
	return ""
}

func normalizeMetricKey(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func normalizeMetricUnit(raw string) string {
	u := strings.TrimSpace(raw)
	switch strings.ToLower(u) {
	case "%", "％", "percent", "pct":
		return "%"
	default:
		return strings.ToLower(u)
	}
}

func parseMetricValue(rawVal, rawUnit string) (float64, string, bool) {
	v := strings.TrimSpace(rawVal)
	if v == "" {
		return 0, "", false
	}
	unit := strings.TrimSpace(rawUnit)
	if strings.HasSuffix(v, "%") || strings.HasSuffix(v, "％") {
		if unit == "" {
			unit = "%"
		}
		v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(v, "%"), "％"))
	}
	cleaned := strings.ReplaceAll(v, ",", "")
	f, err := strconv.ParseFloat(cleaned, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, "", false
	}
	return f, normalizeMetricUnit(unit), true
}

// FormatMetricDelta formats a comparable numeric delta. Ratio (%) metrics are
// always expressed in percentage points rather than relative percent change.
func FormatMetricDelta(delta float64, unit string, isRatio bool) string {
	if math.Abs(delta) < 1e-9 {
		if isRatio {
			return "0 " + tr("pp")
		}
		if unit != "" {
			return "0 " + unit
		}
		return "0"
	}
	sign := "+"
	if delta < 0 {
		sign = "-"
	}
	mag := formatDeltaMagnitude(math.Abs(delta))
	if isRatio {
		return sign + mag + " " + tr("pp")
	}
	if unit != "" {
		return sign + mag + " " + unit
	}
	return sign + mag
}

func formatDeltaMagnitude(v float64) string {
	s := strconv.FormatFloat(v, 'f', 2, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "" {
		return "0"
	}
	return s
}

// MetricIncomparableLabel returns a short localized explanation for why a
// metric delta was intentionally omitted.
func MetricIncomparableLabel(reason string) string {
	switch reason {
	case "coverage_incomplete":
		return tr("Coverage incomplete; delta omitted")
	case "coverage_mismatch":
		return tr("Coverage differs; delta omitted")
	case "unit_mismatch":
		return tr("Unit differs; delta omitted")
	case "scope_mismatch":
		return tr("Scope differs; delta omitted")
	case "window_mismatch":
		return tr("Time window differs; delta omitted")
	case "insufficient_sample":
		return tr("Sample too small; delta omitted")
	case "no_baseline":
		return tr("No comparable baseline")
	default:
		return ""
	}
}

// ReportMetricDeltaFormat ensures MetricComparison stays printable in plain text.
func (c MetricComparison) SummaryText() string {
	base := c.Metric.Text()
	if c.Comparable && c.DeltaText != "" {
		return fmt.Sprintf("%s (%s)", base, c.DeltaText)
	}
	return base
}
