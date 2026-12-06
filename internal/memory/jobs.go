package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const MaxExtractionInput = 16000

// ExtractionEvidenceBudget is what a turn adapter may spend when choosing
// evidence. The remainder covers queue identity, related stamps, claim
// metadata and retry status, so adapter choices survive the later checks.
const ExtractionEvidenceBudget = MaxExtractionInput - 2048

func (j ExtractionJob) FitsEvidenceBudget() bool {
	b, err := json.Marshal(j)
	return err == nil && utf8.RuneCount(b) <= ExtractionEvidenceBudget
}

type Evidence struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	Source Source `json:"source"`
}

type ExtractionJob struct {
	ExtractorAgent string     `json:"extractorAgent,omitempty"`
	Key            string     `json:"key"`
	Session        string     `json:"session"`
	TurnID         string     `json:"turnId"`
	TaskKey        string     `json:"taskKey"`
	Evidence       []Evidence `json:"evidence,omitempty"`
	Related        []Stamp    `json:"related,omitempty"`
	Candidates     []Entry    `json:"candidates,omitempty"`
	Fingerprint    string     `json:"fingerprint,omitempty"`
	State          JobState   `json:"state"`
	Attempts       int        `json:"attempts"`
	CreatedAt      time.Time  `json:"createdAt"`
	CompletedAt    time.Time  `json:"completedAt,omitzero"`
	DurationMs     int64      `json:"durationMs,omitempty"`
	Error          string     `json:"error,omitempty"`
	Detail         string     `json:"detail,omitempty"`
	Accepted       int        `json:"accepted,omitempty"`
	Rejected       int        `json:"rejected,omitempty"`
}

type Candidate struct {
	Action     string `json:"action"`
	ID         string `json:"id"`
	Version    uint64 `json:"version"`
	Kind       string `json:"kind"`
	Retention  string `json:"retention"`
	Content    string `json:"content"`
	TaskKey    string `json:"task_key"`
	EvidenceID string `json:"evidence_id"`
	Quote      string `json:"quote"`
	ValidUntil string `json:"valid_until"`
}

func knowledgeFingerprint(d document) string {
	b, _ := json.Marshal(struct {
		Entries    []Entry
		Settings   Settings
		Tombstones []tombstone
	}{latest(d), d.Settings, d.Tombstones})
	v := sha256.Sum256(b)
	return hex.EncodeToString(v[:])
}

func (s *Store) scopesOnDisk() []Scope {
	seen := make(map[Scope]bool, len(s.scopes))
	cachedPaths := make(map[string]bool, len(s.scopes))
	for scope := range s.scopes {
		seen[scope] = true
		cachedPaths[s.path(scope)] = true
	}
	files, _ := filepath.Glob(filepath.Join(s.root, "projects", "*.json"))
	for _, file := range files {
		if cachedPaths[file] {
			continue
		}
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var header struct {
			Scope Scope `json:"scope"`
		}
		if json.Unmarshal(b, &header) == nil && header.Scope.valid() && s.path(header.Scope) == file {
			seen[header.Scope] = true
		}
	}
	out := make([]Scope, 0, len(seen))
	for scope := range seen {
		if scope.Kind == "project" {
			out = append(out, scope)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProjectKey < out[j].ProjectKey })
	return out
}

func jobRelated(s *Store, scope Scope, job ExtractionJob) []Entry {
	var text strings.Builder
	for _, e := range job.Evidence {
		if e.Kind == "user_statement" {
			text.WriteString(e.Text)
			text.WriteByte('\n')
		}
	}
	entries, _ := s.search(scope, []string{text.String()}, job.TaskKey, 5, Scope{})
	var out []Entry
	for _, e := range entries {
		if e.Scope == scope {
			out = append(out, e)
		}
	}
	return out
}

func (s *Store) EnqueueExtraction(scope Scope, job ExtractionJob) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.load(scope)
	if err != nil {
		return false, err
	}
	if d.Settings.Disabled || !d.Settings.AutoExtract || d.DisabledSessions[job.Session] {
		return false, nil
	}
	if job.Session == "" || job.TurnID == "" || len(job.Evidence) == 0 {
		return false, errors.New("Memory extraction is missing its source turn")
	}
	sum := sha256.Sum256([]byte(job.Session + "\x00" + job.TurnID))
	job.Key = hex.EncodeToString(sum[:])
	for _, old := range d.Jobs {
		if old.Key == job.Key {
			return false, nil
		}
	}
	if _, paused := extractionPausedUntil(d, d.Settings.ExtractionAgent(), s.now()); paused {
		return false, nil
	}
	job.State, job.CreatedAt = JobPending, s.now()
	count := 0
	for _, sc := range s.scopesOnDisk() {
		doc, err := s.read(sc)
		if err != nil {
			continue
		}
		for _, j := range doc.Jobs {
			if j.State.Open() {
				count++
			}
		}
	}
	if count >= 100 {
		return s.skipExtraction(d, job, "Memory extraction queue is full. Skipped this turn.")
	}
	job.Candidates = jobRelated(s, scope, job)
	for _, e := range job.Candidates {
		job.Related = append(job.Related, stampOf(e))
	}
	job.Candidates = nil
	// The adapter budgets the evidence before the queue adds its identity and
	// timestamps. Keep user evidence and the final answer; optional tool results
	// must not make an otherwise valid completed round disappear at this boundary.
	for {
		b, _ := json.Marshal(job)
		if utf8.RuneCount(b) <= MaxExtractionInput-512 {
			break
		}
		tool := -1
		for i := len(job.Evidence) - 1; i >= 0; i-- {
			if job.Evidence[i].Kind == "tool_result" {
				tool = i
				break
			}
		}
		if tool < 0 {
			return s.skipExtraction(d, job, "Extraction input exceeds the limit. Skipped this turn.")
		}
		job.Evidence = append(append([]Evidence(nil), job.Evidence[:tool]...), job.Evidence[tool+1:]...)
	}
	return true, s.appendExtraction(d, job)
}

// Repeated failures of the same extractor usually share one cause, such as an
// invalid CLI configuration. After extractionFailureStreak consecutive run
// failures, stop queueing new rounds for extractionFailurePause; the first
// round after the pause probes whether the cause is gone. Skips recorded before
// any run (full queue, oversized input) have no attempts and do not count.
const (
	extractionFailureStreak = 3
	extractionFailurePause  = 30 * time.Minute
)

func extractionPausedUntil(d document, agent string, now time.Time) (time.Time, bool) {
	var recent []ExtractionJob
	for _, j := range d.Jobs {
		if j.State.Open() || j.Attempts == 0 || j.ExtractorAgent != agent {
			continue
		}
		recent = append(recent, j)
	}
	sort.SliceStable(recent, func(a, b int) bool { return recent[a].CompletedAt.After(recent[b].CompletedAt) })
	if len(recent) < extractionFailureStreak {
		return time.Time{}, false
	}
	for _, j := range recent[:extractionFailureStreak] {
		if j.State != JobFailed {
			return time.Time{}, false
		}
	}
	until := recent[0].CompletedAt.Add(extractionFailurePause)
	return until, now.Before(until)
}

// jobErrorDetail bounds an adapter error for local diagnostics. Adapter errors
// carry CLI startup or configuration messages, not the extraction input.
func jobErrorDetail(err error) string {
	detail := strings.Join(strings.Fields(err.Error()), " ")
	if runes := []rune(detail); len(runes) > 400 {
		detail = string(runes[:400]) + "…"
	}
	return detail
}

// Skipped rounds retain only bounded diagnostic metadata, never their input.
func (s *Store) skipExtraction(d document, job ExtractionJob, reason string) (bool, error) {
	finishJob(&job, JobFailed, reason, s.now())
	if err := s.appendExtraction(d, job); err != nil {
		return false, err
	}
	return false, errors.New(reason)
}

func (s *Store) appendExtraction(d document, job ExtractionJob) error {
	d.Jobs = append(d.Jobs, job)
	// Keep at most 100 terminal records per scope, without retaining evidence.
	terminal := 0
	kept := make([]ExtractionJob, 0, len(d.Jobs))
	for i := len(d.Jobs) - 1; i >= 0; i-- {
		j := d.Jobs[i]
		if !j.State.Open() {
			terminal++
			if terminal > 100 || s.now().Sub(j.CreatedAt) > 30*24*time.Hour {
				continue
			}
		}
		kept = append(kept, j)
	}
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	d.Jobs = kept
	return s.commit(d)
}

func finishJob(j *ExtractionJob, state JobState, message string, now time.Time) {
	j.State, j.Error, j.CompletedAt = state, message, now
	j.Evidence, j.Candidates = nil, nil
}

func (s *Store) RecoverExtractions() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, scope := range s.scopesOnDisk() {
		view, err := s.read(scope)
		if err != nil {
			continue
		}
		needsRecover := view.Consolidation.State == JobRunning
		if !needsRecover {
			for i := range view.Jobs {
				if view.Jobs[i].State == JobRunning {
					needsRecover = true
					break
				}
			}
		}
		if !needsRecover {
			continue
		}
		d, err := s.load(scope)
		if err != nil {
			continue
		}
		changed := false
		for i := range d.Jobs {
			j := &d.Jobs[i]
			if j.State == JobRunning {
				changed = true
				if j.Attempts >= 2 {
					finishJob(j, JobFailed, "Extraction interrupted; no retries remaining", s.now())
				} else {
					j.State = JobPending
				}
			}
		}
		// An interrupted consolidation keeps its attempt and becomes due again.
		if c := &d.Consolidation; c.State == JobRunning {
			changed = true
			c.State, c.Key, c.Offered = "", "", nil
		}
		if changed {
			if err = s.commit(d); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) ClaimExtraction() (Scope, ExtractionJob, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, scope := range s.scopesOnDisk() {
		view, err := s.read(scope)
		if err != nil {
			continue
		}
		hasPending := false
		for i := range view.Jobs {
			if view.Jobs[i].State == JobPending {
				hasPending = true
				break
			}
		}
		if !hasPending {
			continue
		}
		d, err := s.load(scope)
		if err != nil {
			continue
		}
		for i := range d.Jobs {
			j := &d.Jobs[i]
			if j.State != JobPending {
				continue
			}
			if d.Settings.Disabled || !d.Settings.AutoExtract || d.DisabledSessions[j.Session] {
				finishJob(j, JobCanceled, "Automatic extraction is disabled for this project", s.now())
				if err = s.commit(d); err != nil {
					return Scope{}, ExtractionJob{}, false, err
				}
				continue
			}
			j.ExtractorAgent = d.Settings.ExtractionAgent()
			j.Candidates = jobRelated(s, scope, *j)
			j.Fingerprint = knowledgeFingerprint(d)
			j.State = JobRunning
			j.Attempts++
			// Candidate context is optional; never trim user evidence to fit it.
			fits := false
			for {
				b, _ := json.Marshal(j)
				if fits = utf8.RuneCount(b) <= MaxExtractionInput; fits || len(j.Candidates) == 0 {
					break
				}
				j.Candidates = j.Candidates[:len(j.Candidates)-1]
			}
			// Retrying cannot shrink the input; report the real reason instead of
			// spending attempts on a call that is rejected before it starts.
			if !fits {
				finishJob(j, JobFailed, "Extraction input exceeds the limit. Skipped this turn.", s.now())
				if err = s.commit(d); err != nil {
					return Scope{}, ExtractionJob{}, false, err
				}
				continue
			}
			if err = s.commit(d); err != nil {
				return Scope{}, ExtractionJob{}, false, err
			}
			return scope, *j, true, nil
		}
	}
	return Scope{}, ExtractionJob{}, false, nil
}

func sameSource(a, b Source) bool {
	if a.Thread == "" || a.Thread != b.Thread {
		return false
	}
	if a.LocalTurnID != "" && a.LocalTurnID == b.LocalTurnID {
		return true
	}
	return a.MessageID != "" && a.MessageID == b.MessageID || a.TurnID != "" && a.TurnID == b.TurnID
}

func scrubForgottenJobs(d *document, id string, sources []Source, now time.Time) {
	for i := range d.Jobs {
		j := &d.Jobs[i]
		hit := false
		for _, v := range j.Related {
			if v.ID == id {
				hit = true
			}
		}
		for _, e := range j.Candidates {
			if e.ID == id {
				hit = true
			}
		}
		for _, e := range j.Evidence {
			for _, src := range sources {
				if sameSource(e.Source, src) {
					hit = true
				}
			}
		}
		if hit {
			finishJob(j, JobCanceled, "The referenced memory was forgotten", now)
		}
	}
}

func deletionRequest(text string) bool {
	lower := strings.ToLower(text)
	lower = strings.TrimSpace(lower)
	for _, word := range []string{"忘记", "请忘记", "帮我忘记", "不要再记", "删除这条记忆", "forget", "please forget", "remove this memory", "delete this memory"} {
		if strings.HasPrefix(lower, word) {
			return true
		}
	}
	return false
}

func validateCandidate(d document, job ExtractionJob, c Candidate) (Mutation, string, error) {
	var ev Evidence
	for _, e := range job.Evidence {
		if e.ID == c.EvidenceID {
			ev = e
			break
		}
	}
	if ev.ID == "" || strings.TrimSpace(c.Quote) == "" || !strings.Contains(ev.Text, c.Quote) {
		return Mutation{}, "", errors.New("Extraction evidence does not belong to this turn")
	}
	if ev.Kind != "user_statement" && ev.Kind != "tool_result" && ev.Kind != "assistant_report" {
		return Mutation{}, "", errors.New("Invalid evidence category")
	}
	if c.Action != "forget" {
		if ev.Kind == "assistant_report" || c.Kind == "progress" {
			return Mutation{}, "", errors.New("Automatic memory does not retain assistant reports or task logs. Save them explicitly if needed.")
		}
		if c.Kind == "preference" && c.Retention != "preference" || c.Kind == "fact" && c.Retention != "decision" && c.Retention != "lesson" {
			return Mutation{}, "", errors.New("Automatic memory requires an explicit long-term retention category")
		}
		if c.Retention == "decision" && ev.Kind != "user_statement" {
			return Mutation{}, "", errors.New("Project decisions require explicit user confirmation")
		}
	}
	if c.Kind == "preference" && ev.Kind != "user_statement" {
		return Mutation{}, "", errors.New("Preferences must come from a user statement")
	}
	if c.Action != "add" {
		offered := false
		for _, e := range job.Candidates {
			if e.ID == c.ID && e.Version == c.Version {
				offered = true
			}
		}
		if !offered {
			return Mutation{}, "", errors.New("The modification target is not in the candidate list")
		}
		i, err := target(d, c.ID, c.Version)
		if err != nil {
			return Mutation{}, "", err
		}
		_ = i
	} else if c.ID != "" || c.Version != 0 {
		return Mutation{}, "", errors.New("New entries cannot specify a target")
	}
	if c.Action == "forget" && (ev.Kind != "user_statement" || !deletionRequest(c.Quote)) {
		return Mutation{}, "", errors.New("Forgetting requires an explicit user request")
	}
	source := ev.Source
	source.Quote, source.EvidenceKind = c.Quote, ev.Kind
	for _, mark := range d.Tombstones {
		for _, old := range mark.Sources {
			if sameSource(source, old) {
				return Mutation{}, "", errors.New("Forgotten sources cannot be restored automatically")
			}
		}
		sum := sha256.Sum256([]byte(c.Content))
		digest := hex.EncodeToString(sum[:])
		for _, v := range mark.Digests {
			if v == digest {
				return Mutation{}, "", errors.New("Forgotten content cannot be restored automatically")
			}
		}
	}
	m := Mutation{ID: c.ID, Version: c.Version, Kind: c.Kind, Content: strings.TrimSpace(c.Content), TaskKey: c.TaskKey, Sources: []Source{source}, ObservedAt: source.ObservedAt}
	if c.ValidUntil != "" {
		until, err := time.Parse(time.RFC3339, c.ValidUntil)
		if err != nil {
			return Mutation{}, "", err
		}
		m.ValidUntil = until
	}
	if c.Kind == "progress" && (job.TaskKey == "" || c.TaskKey != job.TaskKey) {
		return Mutation{}, "", errors.New("Project progress task identity mismatch")
	}
	if c.Action != "forget" {
		if err := validate(m, d.Scope); err != nil {
			return Mutation{}, "", err
		}
	}
	return m, ev.Kind, nil
}

// CompleteExtraction commits all accepted candidates and terminal job state
// atomically. Any intervening explicit mutation invalidates the whole result.
func (s *Store) CompleteExtraction(scope Scope, key string, candidates []Candidate, duration time.Duration, runError error, requeue bool) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.load(scope)
	if err != nil {
		return nil, err
	}
	index := -1
	for i := range d.Jobs {
		if d.Jobs[i].Key == key {
			index = i
			break
		}
	}
	if index < 0 || d.Jobs[index].State != JobRunning {
		return nil, nil
	}
	j := d.Jobs[index]
	j.DurationMs = duration.Milliseconds()
	if runError != nil {
		if requeue {
			j.State = JobPending
			j.Attempts--
		} else if j.Attempts < 2 {
			j.State = JobPending
			j.Error = "Extraction failed. Waiting to retry."
			j.Detail = jobErrorDetail(runError)
		} else {
			finishJob(&j, JobFailed, "Extraction failed. No further retries.", s.now())
			j.Detail = jobErrorDetail(runError)
		}
		d.Jobs[index] = j
		return nil, s.commit(d)
	}
	j.Detail = ""
	if d.Settings.Disabled || !d.Settings.AutoExtract || d.DisabledSessions[j.Session] || j.Fingerprint != knowledgeFingerprint(d) {
		finishJob(&j, JobStale, "Memory or settings changed. Discarded the old result.", s.now())
		d.Jobs[index] = j
		return nil, s.commit(d)
	}
	var accepted []Entry
	added := false
	if len(candidates) > 3 {
		finishJob(&j, JobFailed, "Extraction returned more than three items", s.now())
		d.Jobs[index] = j
		return nil, s.commit(d)
	}
	for _, candidate := range candidates {
		if candidate.Action == "add" && added {
			j.Rejected++
			continue
		}
		m, _, err := validateCandidate(d, j, candidate)
		if err != nil {
			j.Rejected++
			continue
		}
		if candidate.Action == "forget" {
			s.searchIndex = nil
			i, _ := target(d, m.ID, m.Version)
			accepted = append(accepted, s.forgetIn(&d, scope, i))
			continue
		}
		if candidate.Action != "add" && candidate.Action != "supersede" && candidate.Action != "conflict" {
			j.Rejected++
			continue
		}
		duplicate := false
		for _, e := range latest(d) {
			if e.State == EntryActive && normalized(e.Content) == normalized(m.Content) {
				duplicate = true
			}
		}
		if duplicate {
			continue
		}
		e := Entry{Scope: scope, Kind: m.Kind, Content: m.Content, TaskKey: m.TaskKey, Sources: m.Sources, ObservedAt: m.ObservedAt, ValidUntil: m.ValidUntil, State: EntryActive, Version: 1, CreatedAt: s.now(), UpdatedAt: s.now()}
		if e.Kind == "progress" && e.ValidUntil.IsZero() {
			e.ValidUntil = e.ObservedAt.Add(7 * 24 * time.Hour)
		}
		if m.ID != "" {
			i, err := target(d, m.ID, m.Version)
			if err != nil {
				j.Rejected++
				continue
			}
			old := d.Entries[i]
			if candidate.Action == "conflict" {
				d.Entries[i].State = EntrySuperseded
				conflict := old
				conflict.Version++
				conflict.Supersedes = old.Version
				conflict.State = EntryConflicted
				conflict.UpdatedAt = s.now()
				d.Entries = append(d.Entries, conflict)
				e.State = EntryConflicted
			} else {
				d.Entries[i].State = EntrySuperseded
				e.ID, e.Version, e.Supersedes, e.CreatedAt = old.ID, old.Version+1, old.Version, old.CreatedAt
				e.Sources = append(append([]Source(nil), old.Sources...), m.Sources...)
				if len(e.Sources) > 8 {
					e.Sources = e.Sources[len(e.Sources)-8:]
				}
			}
		}
		if e.ID == "" {
			e.ID, err = newID()
			if err != nil {
				return nil, err
			}
		}
		d.Entries = append(d.Entries, e)
		accepted = append(accepted, e)
		if candidate.Action == "add" {
			added = true
		}
	}
	j.Accepted = len(accepted)
	finishJob(&j, JobCompleted, "", s.now())
	d.Jobs[index] = j
	if err = s.commit(d); err != nil {
		return nil, err
	}
	return accepted, nil
}

type ExtractionStatus struct {
	Pending        int    `json:"pending"`
	Completed      int    `json:"completed"`
	Failed         int    `json:"failed"`
	Rejected       int    `json:"rejected"`
	Accepted       int    `json:"accepted"`
	LastDurationMs int64  `json:"lastDurationMs"`
	LastError      string `json:"lastError,omitempty"`
	// LastDetail is the untranslated adapter diagnosis for LastError.
	LastDetail string `json:"lastDetail,omitempty"`
	// PausedUntil is set while repeated failures stop new rounds from queueing.
	PausedUntil time.Time `json:"pausedUntil,omitzero"`
	// ConsolidatedAt is the last consolidation that finished without error,
	// with what it merged and marked as conflicts.
	ConsolidatedAt      time.Time `json:"consolidatedAt,omitzero"`
	Merged              int       `json:"merged,omitempty"`
	Conflicts           int       `json:"conflicts,omitempty"`
	ConsolidationError  string    `json:"consolidationError,omitempty"`
	ConsolidationDetail string    `json:"consolidationDetail,omitempty"`
}

func (s *Store) ExtractionStatus(scope Scope) (ExtractionStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.read(scope)
	if err != nil {
		return ExtractionStatus{}, err
	}
	var out ExtractionStatus
	// Only a current problem is reported: a job waiting to retry, or a most
	// recent terminal job that failed. Later successes clear older failures, and
	// user cancellation or stale results are normal outcomes, not problems.
	var retryError, retryDetail string
	var last *ExtractionJob
	for i := range d.Jobs {
		j := &d.Jobs[i]
		switch j.State {
		case JobPending, JobRunning:
			out.Pending++
			if j.Error != "" {
				retryError, retryDetail = j.Error, j.Detail
			}
		case JobCompleted:
			out.Completed++
		default:
			out.Failed++
		}
		if !j.State.Open() && (last == nil || !j.CompletedAt.Before(last.CompletedAt)) {
			last = j
		}
		out.Accepted += j.Accepted
		out.Rejected += j.Rejected
		if j.DurationMs > 0 {
			out.LastDurationMs = j.DurationMs
		}
	}
	if retryError != "" {
		out.LastError, out.LastDetail = retryError, retryDetail
	} else if last != nil && last.State == JobFailed {
		out.LastError, out.LastDetail = last.Error, last.Detail
	}
	if until, paused := extractionPausedUntil(d, d.Settings.ExtractionAgent(), s.now()); paused {
		out.PausedUntil = until
	}
	if c := d.Consolidation; c.Error != "" {
		out.ConsolidationError, out.ConsolidationDetail = c.Error, c.Detail
	} else if !c.CompletedAt.IsZero() {
		out.ConsolidatedAt, out.Merged, out.Conflicts = c.CompletedAt, c.Merged, c.Conflicts
	}
	return out, nil
}

func (j ExtractionJob) InputJSON() ([]byte, error) {
	b, err := json.Marshal(j)
	if err == nil && utf8.RuneCount(b) > MaxExtractionInput {
		return nil, fmt.Errorf("Extraction input exceeds %d characters", MaxExtractionInput)
	}
	return b, err
}

func (s *Store) ConfigureSession(scope Scope, session string, disabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.load(scope)
	if err != nil {
		return err
	}
	if d.DisabledSessions == nil {
		d.DisabledSessions = map[string]bool{}
	}
	if disabled {
		d.DisabledSessions[session] = true
		delete(d.Sessions, session)
		for i := range d.Jobs {
			if d.Jobs[i].Session == session && d.Jobs[i].State.Open() {
				finishJob(&d.Jobs[i], JobCanceled, "Automatic memory is disabled for this session", s.now())
			}
		}
	} else {
		delete(d.DisabledSessions, session)
	}
	return s.commit(d)
}
