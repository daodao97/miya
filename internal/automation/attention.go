package automation

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"miya/internal/textutil"
)

// What across all automations waits for the person: the pages list it
// above the automations so that it is seen without opening each one.

// Attention is one thing an automation waits for a person about.
type Attention struct {
	ID, Name, Project string
	// Kind is one of the Attention kinds; Detail says what in a line.
	Kind   string
	Detail string
	At     time.Time
	// Review is the review a review item is about.
	Review string
	// Run is when the run an item is about started; such an item can be
	// marked handled.
	Run time.Time
}

const (
	AttentionStalled    = "stalled"
	AttentionNeedsUser  = "needs_user"
	AttentionMerge      = "merge"
	AttentionFailed     = "failed"
	AttentionTrigger    = "trigger"
	AttentionPartial    = "partial"
	AttentionSilent     = "silent"
	AttentionRecheck    = "recheck"
	AttentionReview     = "review"
	AttentionAcceptance = "acceptance"
	AttentionUnknown    = "unknown"
)

// attentionRank orders kinds by how soon they need the person.
var attentionRank = map[string]int{AttentionStalled: 0, AttentionNeedsUser: 0, AttentionRecheck: 0, AttentionReview: 0, AttentionMerge: 1, AttentionFailed: 1, AttentionPartial: 1, AttentionUnknown: 1, AttentionAcceptance: 1, AttentionTrigger: 2, AttentionSilent: 2}

// AttentionLabel says a kind in a few words.
func AttentionLabel(kind string) string {
	switch kind {
	case AttentionStalled:
		return tr("Stalled")
	case AttentionNeedsUser:
		return tr("Needs your attention")
	case AttentionMerge:
		return tr("Changes waiting to merge")
	case AttentionFailed:
		return tr("Last run failed")
	case AttentionTrigger:
		return tr("Trigger check failing")
	case AttentionRecheck:
		return tr("Recheck failed")
	case AttentionReview:
		return tr("Waiting for your review")
	case AttentionPartial:
		return tr("Covered only part")
	case AttentionSilent:
		return tr("Trigger has gone quiet")
	case AttentionAcceptance:
		return tr("Awaiting acceptance")
	case AttentionUnknown:
		return tr("Data missing or unknown")
	}
	return kind
}

// latestFinished is the latest run of v that ended and was not skipped.
func latestFinished(v View) (Run, bool) {
	for i := len(v.Runs) - 1; i >= 0; i-- {
		if r := v.Runs[i]; r.Result != Running && r.Result != Skipped {
			return r, true
		}
	}
	return Run{}, false
}

// NeedsAttention lists what the automations wait for a person about, most
// pressing first and, among those alike, newest first: a stall, a latest
// run that needs the person, failed or left changes to merge, and an
// enabled trigger whose check keeps failing.
func NeedsAttention(views []View) []Attention { return NeedsAttentionAt(views, time.Now()) }

// NeedsAttentionAt is NeedsAttention as of now; a command that keeps
// running and has printed nothing for longer than its SilentHours is
// listed too.
func NeedsAttentionAt(views []View, now time.Time) []Attention {
	var out []Attention
	for _, v := range views {
		add := func(kind, detail string, at time.Time) {
			out = append(out, Attention{ID: v.ID, Name: v.Name, Project: v.Project, Kind: kind, Detail: detail, At: at})
		}
		if !v.Stalled.IsZero() {
			add(AttentionStalled, FormatTime(v.Stalled), v.Stalled)
		}
		for _, r := range v.Reviews {
			out = append(out, Attention{ID: v.ID, Name: v.Name, Project: v.Project, Kind: AttentionReview, Detail: r.Action, At: r.Requested, Review: r.ID})
		}
		if r, ok := latestFinished(v); ok && !v.Running {
			at, handled := r.Finished, !r.Handled.IsZero()
			// What a run asked of the person can be marked handled.
			addRun := func(kind, detail string) {
				out = append(out, Attention{ID: v.ID, Name: v.Name, Project: v.Project, Kind: kind, Detail: detail, At: at, Run: r.Started})
			}
			switch {
			case r.Report != nil && r.Report.NeedsUser && !handled:
				addRun(AttentionNeedsUser, textutil.FirstNonEmpty(r.Report.UserAction, r.Summary))
			case WorktreePending(r) && r.Recheck == RecheckFailed:
				add(AttentionRecheck, textutil.FirstNonEmpty(lastLine(r.RecheckOutput), WorktreeLabel(r)), at)
			case WorktreePending(r) && !r.Changes.Empty():
				add(AttentionMerge, WorktreeLabel(r), at)
			case r.Result == Failed && !handled:
				addRun(AttentionFailed, r.Summary)
			case r.Report != nil && r.Report.Coverage.Partial() && !handled:
				addRun(AttentionPartial, r.Report.Coverage.Text())
			case r.Report != nil && r.Report.IsUnknownData() && !handled:
				addRun(AttentionUnknown, textutil.FirstNonEmpty(r.Report.Summary, r.Summary))
			case r.Report != nil && (r.Report.EffectiveOutcome() == OutcomeDegraded || r.Report.IsUrgent()) && !handled:
				addRun(AttentionNeedsUser, textutil.FirstNonEmpty(r.Report.UserAction, r.Report.Summary, r.Summary))
			case r.Result == Passed && r.Report != nil && (v.RequireAcceptance || r.Report.NeedsAcceptance) && r.AcceptedAt.IsZero() && !handled:
				addRun(AttentionAcceptance, textutil.FirstNonEmpty(r.Report.Summary, r.Summary))
			}
		}
		if v.Enabled {
			for _, t := range v.Triggers {
				st := v.TriggerStates[t.ID]
				if t.Disabled {
					continue
				}
				text := textutil.FirstNonEmpty(v.TriggerTexts[t.ID], DescribeTrigger(t, nil))
				if st.Errors >= probeErrorNotice {
					add(AttentionTrigger, text+": "+st.Error, st.LastProbe)
					continue
				}
				// Silence counts from the last line, or from when the command
				// started when it never printed one.
				if c := t.Condition; c != nil && c.When == WhenLine && c.SilentHours > 0 {
					since := st.LastSuccess
					if since.IsZero() {
						since = st.LastProbe
					}
					if !since.IsZero() && now.Sub(since) > time.Duration(c.SilentHours)*time.Hour {
						add(AttentionSilent, text+": "+fmt.Sprintf(tr("nothing printed since %s"), FormatTime(since)), since)
					}
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Attention) int {
		if d := cmp.Compare(attentionRank[a.Kind], attentionRank[b.Kind]); d != 0 {
			return d
		}
		return b.At.Compare(a.At)
	})
	return out
}

// lastLine is the last non-empty line of s.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// MarkHandled records that the person dealt with what a finished run
// asked of them, so that it no longer waits for them.
func (rn *Runner) MarkHandled(id string, started time.Time) error {
	if r := rn.Active[id]; r != nil && r.started.Equal(started) {
		return errors.New("The run has not finished")
	}
	now := rn.Now()
	if !rn.Store.UpdateRun(id, started, func(run *Run) { run.Handled = now }) {
		return errors.New("Run not found")
	}
	rn.Persist()
	rn.host.Changed()
	return nil
}

// AcceptReport never changes the check verdict, attention or publication state.
func (rn *Runner) AcceptReport(id string, started time.Time, accept bool) error {
	return rn.AcceptReportVersion(id, started, "", accept)
}

// AcceptReportVersion records or undoes human acceptance for one exact report
// snapshot. When version is supplied, a mismatch rejects stale cards so they
// cannot accidentally accept a newer or modified report. Acceptance only
// updates AcceptedAt and never implies merge, discard, publish or execution
// authorization.
func (rn *Runner) AcceptReportVersion(id string, started time.Time, version string, accept bool) error {
	if started.IsZero() {
		return errors.New("Run not found")
	}
	for i := range rn.Store.Runs[id] {
		r := &rn.Store.Runs[id][i]
		if !r.Started.Equal(started) {
			continue
		}
		if r.Finished.IsZero() || r.Result != Passed || r.Report == nil {
			return errors.New("No completed report to accept")
		}
		if version != "" && r.ReportVersion() != version {
			return errors.New("STALE_REVISION: The report changed; refresh before accepting")
		}
		if accept == !r.AcceptedAt.IsZero() {
			return nil
		}
		r.AcceptedAt = time.Time{}
		if accept {
			r.AcceptedAt = rn.Now()
		}
		rn.Persist()
		rn.host.Changed()
		return nil
	}
	return errors.New("Run not found")
}
