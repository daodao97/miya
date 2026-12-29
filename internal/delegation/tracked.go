package delegation

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type TrackState string

const (
	TrackActive    TrackState = "tracking"
	TrackBlocked   TrackState = "blocked"
	TrackExpired   TrackState = "expired"
	TrackAccepted  TrackState = "accepted"
	TrackCancelled TrackState = "cancelled"

	DefaultTrackTTL     = 72 * time.Hour
	MaxTrackTTL         = 30 * 24 * time.Hour
	MaxTrackCriteria    = 4
	DefaultMaxChecks    = 3
	MaxTrackGoalRunes   = 280
	MaxTrackLabelRunes  = 140
	MaxTrackSummarySize = 4096
)

var trackIDPattern = regexp.MustCompile(`^track-[0-9a-f]{32}$`)

func TrackedTerminal(s TrackState) bool {
	return s == TrackAccepted || s == TrackCancelled
}

func validTrackState(s TrackState) bool {
	switch s {
	case TrackActive, TrackBlocked, TrackExpired, TrackAccepted, TrackCancelled:
		return true
	default:
		return false
	}
}

type TrackCriterion struct {
	ID        string    `json:"id"`
	Label     string    `json:"label"`
	Met       bool      `json:"met,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
}

// TrackedThread binds one ordinary project conversation to a read-only
// follow-through item in Work items. It never sends messages to the target
// conversation automatically.
type TrackedThread struct {
	ID            string           `json:"track_id"`
	RequestID     string           `json:"request_id,omitempty"`
	ThreadRef     string           `json:"thread"`
	Workspace     string           `json:"workspace,omitempty"`
	Agent         string           `json:"agent,omitempty"`
	Title         string           `json:"title,omitempty"`
	Goal          string           `json:"goal"`
	Criteria      []TrackCriterion `json:"criteria,omitempty"`
	AnchorExcerpt string           `json:"anchor_excerpt,omitempty"`
	BaselineAt    time.Time        `json:"baseline_at"`
	BaselineMsgID int              `json:"baseline_msg_id,omitempty"`
	BaselineCount int              `json:"baseline_count,omitempty"`
	State         TrackState       `json:"state"`
	BlockReason   string           `json:"block_reason,omitempty"`
	Paused        bool             `json:"paused,omitempty"`
	CheckCount    int              `json:"check_count,omitempty"`
	MaxChecks     int              `json:"max_checks,omitempty"`
	ResultVersion int              `json:"result_version,omitempty"`
	LastSummary   string           `json:"last_summary,omitempty"`
	LastOutputAt  time.Time        `json:"last_output_at,omitzero"`
	LastCheckedAt time.Time        `json:"last_checked_at,omitzero"`
	MissingReport bool             `json:"missing_report,omitempty"`
	StaleIgnored  bool             `json:"stale_ignored,omitempty"`
	ExpiresAt     time.Time        `json:"expires_at"`
	AcceptedAt    time.Time        `json:"accepted_at,omitzero"`
	CancelledAt   time.Time        `json:"cancelled_at,omitzero"`
	Revision      uint64           `json:"revision"`
	CreatedAt     time.Time        `json:"created_at"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

// WorkSummary holds lightweight aggregate counts published in CollaborationStatus
// so desktop and mobile Bot chat headers can render a single-line summary bar
// without polling the full inbox.
type WorkSummary struct {
	Attention int
	Tracking  int
	Ready     int
}

type TrackInput struct {
	RequestID     string
	ThreadRef     string
	Workspace     string
	Agent         string
	Title         string
	Goal          string
	Criteria      []string
	AnchorExcerpt string
	BaselineAt    time.Time
	BaselineMsgID int
	BaselineCount int
	TTL           time.Duration
	MaxChecks     int
}

type TrackUpdateInput struct {
	ID            string
	Goal          *string
	Criteria      []TrackCriterion
	ReplaceItems  bool
	ToggleItemID  string
	ExtendTTL     time.Duration
	ResetChecks   bool
}

type TrackCheckInput struct {
	ID            string
	Manual        bool
	HasNewOutput  bool
	OutputText    string
	OutputAt      time.Time
	StaleOnly     bool
	MissingReport bool
	WaitingUser   bool
}

func cloneTracked(t TrackedThread) TrackedThread {
	t.Criteria = slices.Clone(t.Criteria)
	return t
}

func trackedEqual(a, b TrackedThread) bool {
	return a.ID == b.ID &&
		a.RequestID == b.RequestID &&
		a.ThreadRef == b.ThreadRef &&
		a.Workspace == b.Workspace &&
		a.Agent == b.Agent &&
		a.Title == b.Title &&
		a.Goal == b.Goal &&
		a.AnchorExcerpt == b.AnchorExcerpt &&
		a.BaselineAt.Equal(b.BaselineAt) &&
		a.BaselineMsgID == b.BaselineMsgID &&
		a.BaselineCount == b.BaselineCount &&
		a.State == b.State &&
		a.BlockReason == b.BlockReason &&
		a.Paused == b.Paused &&
		a.CheckCount == b.CheckCount &&
		a.MaxChecks == b.MaxChecks &&
		a.ResultVersion == b.ResultVersion &&
		a.LastSummary == b.LastSummary &&
		a.LastOutputAt.Equal(b.LastOutputAt) &&
		a.LastCheckedAt.Equal(b.LastCheckedAt) &&
		a.MissingReport == b.MissingReport &&
		a.StaleIgnored == b.StaleIgnored &&
		a.ExpiresAt.Equal(b.ExpiresAt) &&
		a.AcceptedAt.Equal(b.AcceptedAt) &&
		a.CancelledAt.Equal(b.CancelledAt) &&
		a.Revision == b.Revision &&
		a.CreatedAt.Equal(b.CreatedAt) &&
		a.UpdatedAt.Equal(b.UpdatedAt) &&
		slices.EqualFunc(a.Criteria, b.Criteria, func(x, y TrackCriterion) bool {
			return x.ID == y.ID && x.Label == y.Label && x.Met == y.Met && x.UpdatedAt.Equal(y.UpdatedAt)
		})
}

func validateTracked(id string, t TrackedThread) error {
	if !trackIDPattern.MatchString(id) || t.ID != id || !validTrackState(t.State) {
		return fmt.Errorf("invalid tracked thread %q", id)
	}
	if _, ok := referenceSource(t.ThreadRef); !ok {
		return fmt.Errorf("invalid tracked thread reference")
	}
	if t.Workspace != "" && !filepath.IsAbs(t.Workspace) {
		return fmt.Errorf("invalid tracked thread workspace")
	}
	if strings.TrimSpace(t.Goal) == "" || utf8.RuneCountInString(t.Goal) > MaxTrackGoalRunes {
		return fmt.Errorf("invalid tracked thread goal")
	}
	if len(t.Criteria) > MaxTrackCriteria {
		return fmt.Errorf("too many tracked thread criteria")
	}
	seen := map[string]bool{}
	for _, c := range t.Criteria {
		if c.ID == "" || seen[c.ID] || strings.TrimSpace(c.Label) == "" || utf8.RuneCountInString(c.Label) > MaxTrackLabelRunes {
			return fmt.Errorf("invalid tracked thread criterion")
		}
		seen[c.ID] = true
	}
	if t.BaselineAt.IsZero() || t.CreatedAt.IsZero() || t.UpdatedAt.IsZero() || t.ExpiresAt.IsZero() {
		return fmt.Errorf("invalid tracked thread timestamps")
	}
	if t.MaxChecks < 1 || t.CheckCount < 0 || t.ResultVersion < 0 {
		return fmt.Errorf("invalid tracked thread counters")
	}
	return nil
}

func normalizeGoal(raw string) (string, error) {
	goal := strings.Join(strings.Fields(raw), " ")
	if goal == "" {
		return "", errCode("INVALID_ARGUMENT", "Supply a short follow-through goal")
	}
	if utf8.RuneCountInString(goal) > MaxTrackGoalRunes {
		return "", errCode("INVALID_ARGUMENT", "Goal must be 280 characters or fewer")
	}
	return goal, nil
}

func normalizeCriteriaLabels(labels []string, existing []TrackCriterion, now time.Time) ([]TrackCriterion, error) {
	byLabel := make(map[string]TrackCriterion, len(existing))
	for _, c := range existing {
		byLabel[strings.ToLower(strings.TrimSpace(c.Label))] = c
	}
	var out []TrackCriterion
	seen := map[string]bool{}
	for _, raw := range labels {
		label := strings.Join(strings.Fields(raw), " ")
		if label == "" {
			continue
		}
		if utf8.RuneCountInString(label) > MaxTrackLabelRunes {
			return nil, errCode("INVALID_ARGUMENT", "Each checklist item must be 140 characters or fewer")
		}
		key := strings.ToLower(label)
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(out) >= MaxTrackCriteria {
			return nil, errCode("INVALID_ARGUMENT", "Keep at most 4 checklist items")
		}
		if prev, ok := byLabel[key]; ok {
			prev.Label = label
			out = append(out, prev)
			continue
		}
		out = append(out, TrackCriterion{
			ID:        "crit-" + digest([]byte(fmt.Sprintf("%s\n%d\n%d", key, len(out), now.UnixNano())))[:12],
			Label:     label,
			UpdatedAt: now,
		})
	}
	return out, nil
}

// UpsertTrackedThread binds an ordinary conversation to a single active
// follow-through item. Repeated clicks or duplicate requests on the same
// conversation update the existing active item instead of creating duplicates.
func (m *Manager) UpsertTrackedThread(in TrackInput) (TrackedThread, bool, error) {
	if _, ok := referenceSource(in.ThreadRef); !ok {
		return TrackedThread{}, false, errCode("INVALID_ARGUMENT", "A verified conversation reference is required")
	}
	goal, err := normalizeGoal(in.Goal)
	if err != nil {
		return TrackedThread{}, false, err
	}
	ttl := in.TTL
	if ttl <= 0 {
		ttl = DefaultTrackTTL
	}
	if ttl > MaxTrackTTL {
		ttl = MaxTrackTTL
	}
	maxChecks := in.MaxChecks
	if maxChecks <= 0 {
		maxChecks = DefaultMaxChecks
	}
	var result TrackedThread
	var created bool
	err = m.change(func(s *Snapshot) error {
		now := m.now().UTC()
		if s.Tracked == nil {
			s.Tracked = map[string]TrackedThread{}
		}
		// Idempotent replay by request_id.
		if in.RequestID != "" {
			for _, t := range s.Tracked {
				if t.RequestID == in.RequestID && t.ThreadRef == in.ThreadRef {
					result = cloneTracked(t)
					created = false
					return nil
				}
			}
		}
		// Single active follow-through per conversation (idempotent bind).
		for id, t := range s.Tracked {
			if t.ThreadRef == in.ThreadRef && !TrackedTerminal(t.State) {
				criteria, err := normalizeCriteriaLabels(in.Criteria, t.Criteria, now)
				if err != nil {
					return err
				}
				t.Goal = goal
				if len(in.Criteria) > 0 || len(t.Criteria) > 0 {
					t.Criteria = criteria
				}
				if in.Title != "" {
					t.Title = strings.TrimSpace(in.Title)
				}
				if in.AnchorExcerpt != "" {
					excerpt, _ := bounded(strings.TrimSpace(in.AnchorExcerpt), 400)
					t.AnchorExcerpt = excerpt
				}
				if t.State == TrackExpired {
					t.State = TrackActive
					t.BlockReason = ""
					t.ExpiresAt = now.Add(ttl)
					t.CheckCount = 0
				}
				t.UpdatedAt = now
				t.Revision++
				s.Tracked[id] = t
				result = cloneTracked(t)
				created = false
				return nil
			}
		}
		criteria, err := normalizeCriteriaLabels(in.Criteria, nil, now)
		if err != nil {
			return err
		}
		baseline := in.BaselineAt.UTC()
		if baseline.IsZero() {
			baseline = now
		}
		excerpt, _ := bounded(strings.TrimSpace(in.AnchorExcerpt), 400)
		title := strings.TrimSpace(in.Title)
		if title == "" {
			title = goal
		}
		if runes := []rune(title); len(runes) > 120 {
			title = string(runes[:120])
		}
		agent := strings.TrimSpace(in.Agent)
		if agent == "" {
			agent = referenceAgent(in.ThreadRef)
		}
		id := newID("track-")
		t := TrackedThread{
			ID:            id,
			RequestID:     strings.TrimSpace(in.RequestID),
			ThreadRef:     in.ThreadRef,
			Workspace:     strings.TrimSpace(in.Workspace),
			Agent:         agent,
			Title:         title,
			Goal:          goal,
			Criteria:      criteria,
			AnchorExcerpt: excerpt,
			BaselineAt:    baseline,
			BaselineMsgID: in.BaselineMsgID,
			BaselineCount: in.BaselineCount,
			State:         TrackActive,
			MaxChecks:     maxChecks,
			ExpiresAt:     now.Add(ttl),
			Revision:      1,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		s.Tracked[id] = t
		result = cloneTracked(t)
		created = true
		return nil
	})
	return result, created, err
}

func (m *Manager) Tracked(id string) (TrackedThread, bool) {
	t, ok := m.view.Load().Tracked[id]
	if !ok {
		return TrackedThread{}, false
	}
	return cloneTracked(t), true
}

func (m *Manager) ActiveTrackedForThread(threadRef string) (TrackedThread, bool) {
	if threadRef == "" {
		return TrackedThread{}, false
	}
	for _, t := range m.view.Load().Tracked {
		if t.ThreadRef == threadRef && !TrackedTerminal(t.State) {
			return cloneTracked(t), true
		}
	}
	return TrackedThread{}, false
}

func (m *Manager) AllTracked() []TrackedThread {
	view := m.view.Load()
	out := make([]TrackedThread, 0, len(view.Tracked))
	for _, t := range view.Tracked {
		out = append(out, cloneTracked(t))
	}
	sort.Slice(out, func(i, j int) bool {
		if TrackedTerminal(out[i].State) != TrackedTerminal(out[j].State) {
			return !TrackedTerminal(out[i].State)
		}
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

func (m *Manager) UpdateTrackedThread(in TrackUpdateInput) (TrackedThread, error) {
	var out TrackedThread
	err := m.change(func(s *Snapshot) error {
		t, ok := s.Tracked[in.ID]
		if !ok {
			return errCode("TRACK_NOT_FOUND", "Tracked item no longer exists")
		}
		now := m.now().UTC()
		if in.Goal != nil {
			goal, err := normalizeGoal(*in.Goal)
			if err != nil {
				return err
			}
			t.Goal = goal
		}
		if in.ReplaceItems {
			labels := make([]string, 0, len(in.Criteria))
			metByLabel := make(map[string]bool, len(in.Criteria))
			for _, c := range in.Criteria {
				lbl := strings.Join(strings.Fields(c.Label), " ")
				if lbl == "" {
					continue
				}
				labels = append(labels, lbl)
				metByLabel[strings.ToLower(lbl)] = c.Met
			}
			nextCriteria, err := normalizeCriteriaLabels(labels, t.Criteria, now)
			if err != nil {
				return err
			}
			for i := range nextCriteria {
				if met, ok := metByLabel[strings.ToLower(nextCriteria[i].Label)]; ok {
					if nextCriteria[i].Met != met {
						nextCriteria[i].Met = met
						nextCriteria[i].UpdatedAt = now
					}
				}
			}
			t.Criteria = nextCriteria
		}
		if in.ToggleItemID != "" {
			found := false
			for i := range t.Criteria {
				if t.Criteria[i].ID == in.ToggleItemID {
					t.Criteria[i].Met = !t.Criteria[i].Met
					t.Criteria[i].UpdatedAt = now
					found = true
					break
				}
			}
			if !found {
				return errCode("INVALID_ARGUMENT", "Checklist item not found")
			}
		}
		if in.ExtendTTL > 0 {
			ttl := in.ExtendTTL
			if ttl > MaxTrackTTL {
				ttl = MaxTrackTTL
			}
			t.ExpiresAt = now.Add(ttl)
			if t.State == TrackExpired {
				t.State = TrackActive
				t.BlockReason = ""
			}
		}
		if in.ResetChecks {
			t.CheckCount = 0
			if t.State == TrackBlocked && t.BlockReason == "check_limit_reached" {
				t.State = TrackActive
				t.BlockReason = ""
			}
		}
		t.UpdatedAt = now
		t.Revision++
		s.Tracked[t.ID] = t
		out = cloneTracked(t)
		return nil
	})
	return out, err
}

func (m *Manager) SetTrackedPaused(id string, paused bool) (TrackedThread, error) {
	var out TrackedThread
	err := m.change(func(s *Snapshot) error {
		t, ok := s.Tracked[id]
		if !ok {
			return errCode("TRACK_NOT_FOUND", "Tracked item no longer exists")
		}
		if TrackedTerminal(t.State) {
			return errCode("INVALID_STATE", "Cannot pause or resume a closed follow-through item")
		}
		if t.Paused == paused {
			out = cloneTracked(t)
			return nil
		}
		t.Paused = paused
		t.UpdatedAt = m.now().UTC()
		t.Revision++
		s.Tracked[t.ID] = t
		out = cloneTracked(t)
		return nil
	})
	return out, err
}

// RecordTrackedCheck records the result of a read-only observation of the bound
// conversation. Automatic checks respect Paused, ExpiresAt, and MaxChecks; they
// never automatically mark an item accepted.
func (m *Manager) RecordTrackedCheck(in TrackCheckInput) (TrackedThread, error) {
	var out TrackedThread
	err := m.change(func(s *Snapshot) error {
		t, ok := s.Tracked[in.ID]
		if !ok {
			return errCode("TRACK_NOT_FOUND", "Tracked item no longer exists")
		}
		if TrackedTerminal(t.State) {
			out = cloneTracked(t)
			return nil
		}
		now := m.now().UTC()
		if !in.Manual && t.Paused {
			out = cloneTracked(t)
			return nil
		}
		if !in.Manual && !now.Before(t.ExpiresAt) {
			t.State = TrackExpired
			t.BlockReason = "expired"
			t.UpdatedAt = now
			t.Revision++
			s.Tracked[t.ID] = t
			out = cloneTracked(t)
			return nil
		}
		if !in.Manual && t.CheckCount >= t.MaxChecks {
			t.State = TrackBlocked
			t.BlockReason = "check_limit_reached"
			t.UpdatedAt = now
			t.Revision++
			s.Tracked[t.ID] = t
			out = cloneTracked(t)
			return nil
		}
		if !in.Manual {
			t.CheckCount++
		} else if t.State == TrackBlocked && t.BlockReason == "check_limit_reached" {
			t.State = TrackActive
			t.BlockReason = ""
		}
		t.LastCheckedAt = now
		t.StaleIgnored = false
		t.MissingReport = false

		// Strictly ignore outputs older than baseline_at so stale evidence can
		// never satisfy a newer follow-through item.
		if in.HasNewOutput && !in.OutputAt.IsZero() && in.OutputAt.UTC().Before(t.BaselineAt) {
			in.HasNewOutput = false
			in.StaleOnly = true
		}

		switch {
		case in.WaitingUser:
			t.State = TrackBlocked
			t.BlockReason = "waiting_user"
		case in.HasNewOutput && strings.TrimSpace(in.OutputText) != "":
			summary, _ := bounded(strings.TrimSpace(in.OutputText), MaxTrackSummarySize)
			changed := summary != t.LastSummary || (!in.OutputAt.IsZero() && !in.OutputAt.UTC().Equal(t.LastOutputAt))
			t.LastSummary = summary
			if !in.OutputAt.IsZero() {
				t.LastOutputAt = in.OutputAt.UTC()
			} else {
				t.LastOutputAt = now
			}
			if changed || t.ResultVersion == 0 {
				t.ResultVersion++
			}
			t.State = TrackActive
			t.BlockReason = ""
		case in.MissingReport:
			t.MissingReport = true
			t.State = TrackBlocked
			t.BlockReason = "no_report"
		case in.StaleOnly:
			t.StaleIgnored = true
			if t.State == TrackBlocked && t.BlockReason == "no_report" {
				t.State = TrackActive
				t.BlockReason = ""
			}
		}

		if !in.Manual && t.State == TrackActive && t.CheckCount >= t.MaxChecks {
			t.State = TrackBlocked
			t.BlockReason = "check_limit_reached"
		}
		t.UpdatedAt = now
		t.Revision++
		s.Tracked[t.ID] = t
		out = cloneTracked(t)
		return nil
	})
	return out, err
}

// AcceptTrackedThread records explicit human acceptance (separate from any
// automated check) or undoes it back to active tracking.
func (m *Manager) AcceptTrackedThread(id string, accept bool) (TrackedThread, error) {
	var out TrackedThread
	err := m.change(func(s *Snapshot) error {
		t, ok := s.Tracked[id]
		if !ok {
			return errCode("TRACK_NOT_FOUND", "Tracked item no longer exists")
		}
		if t.State == TrackCancelled {
			return errCode("INVALID_STATE", "Cancelled follow-through cannot be accepted")
		}
		now := m.now().UTC()
		if accept {
			t.State = TrackAccepted
			t.BlockReason = ""
			if t.AcceptedAt.IsZero() {
				t.AcceptedAt = now
			}
		} else {
			t.State = TrackActive
			t.AcceptedAt = time.Time{}
			if !now.Before(t.ExpiresAt) {
				t.ExpiresAt = now.Add(DefaultTrackTTL)
			}
		}
		t.UpdatedAt = now
		t.Revision++
		s.Tracked[t.ID] = t
		out = cloneTracked(t)
		return nil
	})
	return out, err
}

// CancelTrackedThread stops tracking without stopping or modifying the bound
// conversation. It also cancels pending follow-up timers linked to this item.
func (m *Manager) CancelTrackedThread(id string) (TrackedThread, error) {
	var out TrackedThread
	err := m.change(func(s *Snapshot) error {
		t, ok := s.Tracked[id]
		if !ok {
			return errCode("TRACK_NOT_FOUND", "Tracked item no longer exists")
		}
		if t.State == TrackCancelled {
			out = cloneTracked(t)
			return nil
		}
		now := m.now().UTC()
		t.State = TrackCancelled
		t.CancelledAt = now
		t.UpdatedAt = now
		t.Revision++
		s.Tracked[t.ID] = t
		for key, d := range s.Deliveries {
			if d.IsFollowUp() && d.FollowUpTrackID == id && d.State.Live() {
				if d.State.InFlight() {
					d.Resolution = ResolutionAbandoned
					d.ResolutionReason = "The user cancelled follow-through"
				} else {
					d.State = NotifyCancelled
					d.NextAttempt = time.Time{}
				}
				s.Deliveries[key] = d
			}
		}
		out = cloneTracked(t)
		return nil
	})
	return out, err
}

// ExpireTrackedThreads transitions active non-paused tracked threads whose TTL
// has elapsed to TrackExpired (never automatically accepted).
func (m *Manager) ExpireTrackedThreads() error {
	view := m.view.Load()
	now := m.now().UTC()
	needsExpire := false
	for _, t := range view.Tracked {
		if t.State == TrackActive && !t.Paused && !now.Before(t.ExpiresAt) {
			needsExpire = true
			break
		}
	}
	if !needsExpire {
		return nil
	}
	return m.change(func(s *Snapshot) error {
		now := m.now().UTC()
		for id, t := range s.Tracked {
			if t.State == TrackActive && !t.Paused && !now.Before(t.ExpiresAt) {
				t.State = TrackExpired
				t.BlockReason = "expired"
				t.UpdatedAt = now
				t.Revision++
				s.Tracked[id] = t
			}
		}
		return nil
	})
}

func (m *Manager) WorkSummary() (uint64, WorkSummary) {
	v := m.view.Load()
	return v.Revision, v.summary
}

func (m *Manager) ActiveTrackedMap() map[string]string {
	v := m.view.Load()
	if len(v.Tracked) == 0 {
		return nil
	}
	var out map[string]string
	for id, tr := range v.Tracked {
		if TrackedTerminal(tr.State) {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[tr.ThreadRef] = id
	}
	return out
}

func computeWorkSummary(v Snapshot) WorkSummary {
	var sum WorkSummary
	// Count delegated tasks (latest per chain).
	hasChild := map[string]bool{}
	for _, t := range v.Tasks {
		if t.PreviousTaskID != "" {
			if _, ok := v.Tasks[t.PreviousTaskID]; ok {
				hasChild[t.PreviousTaskID] = true
			}
		}
	}
	for _, t := range v.Tasks {
		if t.Result.Availability == ResultExpired {
			continue
		}
		if hasChild[t.ID] && t.State != NeedsAttention && t.State != Failed {
			continue
		}
		paused := v.Paused[t.From]
		missingReport := t.State == Completed && t.Result.Availability == ResultUnavailable
		switch {
		case t.State == NeedsAttention || t.WaitCause == "approval_or_input" || (missingReport && !paused):
			sum.Attention++
		case !Terminal(t.State):
			sum.Tracking++
		case t.State == Completed && t.Result.Availability == ResultAvailable && t.AcceptedAt.IsZero():
			w := v.Watches[watchKey(t.ID, t.From)]
			if w.State.ResultReady(t.State, t.Result.Availability, false) {
				sum.Ready++
			}
		}
	}
	for _, t := range v.Tracked {
		if TrackedTerminal(t.State) {
			continue
		}
		switch {
		case (t.State == TrackBlocked || t.State == TrackExpired) && !t.Paused:
			sum.Attention++
		case !t.Paused && t.State == TrackActive:
			sum.Tracking++
			if t.ResultVersion > 0 && t.AcceptedAt.IsZero() {
				sum.Ready++
			}
		case t.Paused && t.ResultVersion > 0 && t.AcceptedAt.IsZero():
			sum.Ready++
		}
	}
	return sum
}
