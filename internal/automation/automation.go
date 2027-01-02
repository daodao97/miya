// Package automation holds scheduled automations: their settings, cron
// schedules, run history and structured results, and drafting one from a
// request with an agent.
package automation

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"miya/internal/appdir"
	"miya/internal/chat/model"
	"miya/internal/fsutil"
	"miya/internal/project/worktree"
	"miya/internal/textutil"
	"miya/locales"
)

// An automation starts a conversation in a project on a schedule, with the
// same instructions each time. With a check command, a round that does not
// pass it is followed by another in the same conversation, up to Rounds.
// The background service runs them (internal/automation/runner.go).
type Automation struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Project string `json:"project"`
	// BotID links an automation to the personal agent (Bot) that owns it.
	BotID     string `json:"botId,omitempty"`
	Agent     string `json:"agent"`
	ProfileID string `json:"profileId,omitempty"`
	// Request is what the person wrote; the agent made the rest of it.
	Request      string `json:"request,omitempty"`
	Instructions string `json:"instructions"`
	// Schedule is a cron for when it runs; empty when only its Triggers
	// wake it.
	Schedule string `json:"schedule"`
	// Triggers are the other ways it wakes (trigger.go), and Policy what
	// holds their wakes back.
	Triggers []Trigger  `json:"triggers,omitempty"`
	Policy   WakePolicy `json:"policy,omitzero"`
	// Check runs in the project after each round; exit status 0 passes.
	Check   string    `json:"check,omitempty"`
	Rounds  int       `json:"rounds"`
	Enabled bool      `json:"enabled"`
	Created time.Time `json:"created"`
	// Due is the last scheduled time a run was started or skipped for.
	Due time.Time `json:"due,omitzero"`
	// NoCarryOver leaves the previous result out of the next run.
	NoCarryOver bool `json:"noCarryOver,omitempty"`
	// Worktree runs each run in a new Git worktree on its own branch, so
	// that it cannot collide with edits in the project (worktree.go).
	Worktree bool `json:"worktree,omitempty"`
	// StallAfter, when set, stops the runs triggers start once that many
	// runs in a row found nothing new, until a person edits the automation
	// or runs it now (progress.go).
	StallAfter int `json:"stallAfter,omitempty"`
	// NotifyEveryRun notifies each run that ends; without it a run that
	// passes with nothing new is kept in the history quietly (progress.go).
	NotifyEveryRun bool `json:"notifyEveryRun,omitempty"`
	// Recheck runs Check again, for a Worktree run that passed and left
	// changes, in a clean checkout of what a merge would bring (worktree.go).
	Recheck bool `json:"recheck,omitempty"`
	// Access is what its runs may do: read, edit, external, or full.
	// Empty follows the permission picked in the window, as before.
	Access Access `json:"access,omitempty"`
	// NotifyNever keeps every run off the phone. A run that fails or needs
	// the person still waits in what needs them.
	NotifyNever bool `json:"notifyNever,omitempty"`
	// RequireAcceptance puts successful reports from this automation into Work
	// items until manually accepted, without altering check verdicts or approvals.
	RequireAcceptance bool `json:"requireAcceptance,omitempty"`
}

// Run is one run of an automation.
type Run struct {
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
	Thread   int       `json:"thread,omitempty"`
	// Refused are the actions Miya refused for the run's access level
	// (unattended.go).
	Refused  []string `json:"refused,omitempty"`
	ServerID string   `json:"serverId,omitempty"`
	Round    int      `json:"round,omitempty"`
	Rounds   int      `json:"rounds,omitempty"`
	Result   string   `json:"result"`
	// Summary is the first line of the agent's last reply, or why the run
	// ended.
	Summary string `json:"summary,omitempty"`
	// CatchUp marks a run started for a time missed while asleep.
	CatchUp bool `json:"catchUp,omitempty"`
	// WakeSource and WakeReason are what woke the run, and WakeAfter what
	// its condition probed once it ended.
	WakeSource  string `json:"wakeSource,omitempty"`
	WakeTrigger string `json:"wakeTrigger,omitempty"`
	WakeReason  string `json:"wakeReason,omitempty"`
	WakeAfter   string `json:"wakeAfter,omitempty"`
	// Report is the run's structured result.
	Report *Report `json:"report,omitempty"`
	// ArtifactDigests maps repo-relative deliverable paths to truncated SHA-256
	// digests captured when the run completed, and GitCommit holds the short
	// HEAD commit at completion so later drift can be reported honestly.
	ArtifactDigests map[string]string `json:"artifactDigests,omitempty"`
	GitCommit       string            `json:"gitCommit,omitempty"`
	// AcceptedAt records human acceptance of this report, not a check or release.
	AcceptedAt time.Time `json:"acceptedAt,omitzero"`
	// Handled is when the person said they dealt with what the run
	// asked of them; the run then no longer waits for them.
	Handled time.Time `json:"handled,omitzero"`
	// Unchanged marks a run whose result said the same as the run before
	// (progress.go).
	Unchanged bool `json:"unchanged,omitempty"`
	// Quiet marks a run that ended without a notification, as it passed
	// with nothing new.
	Quiet bool `json:"quiet,omitempty"`
	// Verdict is who says the run's work is done: VerdictVerified when the
	// check command passed, VerdictCheckFailed when it did not after the
	// last round, VerdictUnchecked when there is no check and only the
	// conversation ended. What the agent reports is no verdict.
	Verdict string `json:"verdict,omitempty"`
	// Recheck is what running the check again in a clean checkout found,
	// RecheckPassed or RecheckFailed, and RecheckOutput the end of what a
	// failed one printed.
	Recheck       string `json:"recheck,omitempty"`
	RecheckOutput string `json:"recheckOutput,omitempty"`
	// Worktree is where a run of a Worktree automation worked, and
	// WorktreeState what became of it.
	Worktree      *worktree.Worktree `json:"worktree,omitempty"`
	WorktreeState string             `json:"worktreeState,omitempty"`
	Changes       worktree.Changes   `json:"changes,omitzero"`
	// WorktreeError is why the last merge or discard failed.
	WorktreeError string `json:"worktreeError,omitempty"`
}

// A run's recheck is one of these.
const (
	RecheckPassed = "passed"
	RecheckFailed = "failed"
)

// A run's verdict is one of these.
const (
	VerdictVerified    = "verified"
	VerdictCheckFailed = "check_failed"
	VerdictUnchecked   = "unchecked"
)

// VerdictLabel says in a few words who says a run's work is done.
func VerdictLabel(v string) string {
	switch v {
	case VerdictVerified:
		return tr(" · Verified by the check")
	case VerdictCheckFailed:
		return tr(" · Configured check failed")
	case VerdictUnchecked:
		return tr(" · Agent statement only")
	}
	return ""
}

// VerificationText returns a standalone label for a run's verification basis,
// always distinct from human acceptance.
func VerificationText(r Run, checkCmd string) string {
	switch r.Verdict {
	case VerdictVerified:
		if strings.TrimSpace(checkCmd) != "" {
			return tr("Configured check passed") + " · " + strings.TrimSpace(checkCmd)
		}
		return tr("Configured check passed")
	case VerdictCheckFailed:
		if strings.TrimSpace(checkCmd) != "" {
			return tr("Configured check failed") + " · " + strings.TrimSpace(checkCmd)
		}
		return tr("Configured check failed")
	default:
		return tr("Agent statement only")
	}
}

// CoverageLabel says how much of what it should look at a run covered,
// when its result says.
func CoverageLabel(r Run) string {
	if r.Report == nil || r.Report.Coverage == nil {
		return ""
	}
	return fmt.Sprintf(tr(" · Covered %d of %d"), r.Report.Coverage.Included, r.Report.Coverage.Expected)
}

// RefusedLabel says how many actions Miya refused for the run's access level.
func RefusedLabel(r Run) string {
	if len(r.Refused) == 0 {
		return ""
	}
	return fmt.Sprintf(tr(" · Refused %d actions"), len(r.Refused))
}

// A run's result is one of these.
const (
	Running     = "running"
	Passed      = "passed"
	Failed      = "failed"
	Interrupted = "interrupted"
	Skipped     = "skipped"
)

const (
	maxAutomationRounds = 5
	RunHistory          = 20
)

func ResultLabel(result string) string {
	switch result {
	case Running:
		return "Running"
	case Passed:
		return "Passed"
	case Failed:
		return "Failed"
	case Interrupted:
		return "Interrupted"
	case Skipped:
		return "Skipped"
	}
	return result
}

// EffectiveProfileID returns the automation's persisted ProfileID, or the
// deterministic legacy profile ID for its Agent so legacy automations never
// drift when a newer default profile is selected.
func (a Automation) EffectiveProfileID() string {
	if pid := strings.TrimSpace(a.ProfileID); pid != "" {
		return pid
	}
	return model.LegacyProfileID(a.Agent)
}

// Normalize checks an automation and fills its defaults.
func (a *Automation) Normalize() error {
	a.Name = strings.TrimSpace(a.Name)
	a.Project = strings.TrimSpace(a.Project)
	a.ProfileID = strings.TrimSpace(a.ProfileID)
	a.Instructions = strings.TrimSpace(a.Instructions)
	a.Schedule = strings.Join(strings.Fields(a.Schedule), " ")
	a.Check = strings.TrimSpace(a.Check)
	if a.Agent = model.NormalizeAgentID(textutil.FirstNonEmpty(a.Agent, model.AgentCodex)); a.Agent == "" {
		return errors.New("Agent must be codex or claude-code")
	}
	switch {
	case a.Name == "":
		return errors.New("Name is required")
	case a.Project == "":
		return errors.New("Project is required")
	case a.Instructions == "":
		return errors.New("Instructions are required")
	}
	if a.Schedule != "" || len(a.Triggers) == 0 {
		if _, err := ParseCron(a.Schedule); err != nil {
			return fmt.Errorf("Invalid schedule %q: %v", a.Schedule, err)
		}
	}
	if a.ID == "" {
		a.ID = NewID()
	}
	if err := a.Access.valid(); err != nil {
		return err
	}
	if err := a.normalizeTriggers(); err != nil {
		return err
	}
	a.StallAfter = min(max(a.StallAfter, 0), maxStallAfter)
	if a.StallAfter == 1 {
		// One run alike is not yet a stall.
		a.StallAfter = 2
	}
	if a.Check == "" {
		a.Rounds = 1
	} else {
		a.Rounds = min(max(a.Rounds, 1), maxAutomationRounds)
	}
	if a.ID == "" {
		a.ID = NewID()
	}
	return nil
}

func NewID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Next is the automation's next scheduled time after after.
func (a Automation) Next(after time.Time) time.Time {
	s, err := ParseCron(a.Schedule)
	if err != nil {
		return time.Time{}
	}
	return s.Next(after)
}

// Store is everything automations keep: what people set up and
// what their runs did.
type Store struct {
	// WebhookDisabled controls Miya’s shared message receiver.
	WebhookDisabled bool             `json:"webhookDisabled,omitempty"`
	Inbox           []WebhookMessage `json:"inbox,omitempty"`
	Automations     []Automation     `json:"automations"`
	Runs            map[string][]Run `json:"runs,omitempty"`
	// Triggers is what each trigger has seen, by TriggerKey, so that a
	// restart neither wakes again for what it already woke for nor misses
	// what changed meanwhile.
	Triggers map[string]TriggerState `json:"triggers,omitempty"`
	// Wakes is what became of each automation's latest wakes.
	Wakes map[string][]Wake `json:"wakes,omitempty"`
	// Stalled is since when each stalled automation has stalled.
	Stalled map[string]time.Time `json:"stalled,omitempty"`
	// Briefing is when the daily briefing comes, as 15:04, and BriefedAt
	// when the latest one was due and looked at (briefing.go).
	Briefing  string    `json:"briefing,omitempty"`
	BriefedAt time.Time `json:"briefedAt,omitzero"`
	// Reviews are the actions automations sent to the person, Grants what
	// the person allowed (review.go).
	Reviews []Review `json:"reviews,omitempty"`
	Grants  []Grant  `json:"grants,omitempty"`
}

// TriggerState is what a trigger has seen.
type TriggerState struct {
	// Fired marks a condition that woke the automation and has not
	// recovered since; LastFired is when it last woke it.
	Fired     bool      `json:"fired,omitempty"`
	LastFired time.Time `json:"lastFired,omitzero"`
	// LastProbe is when the condition was last probed, Met and Value what
	// it found, Error why it could not, and Errors how many probes in a
	// row could not.
	LastProbe time.Time `json:"lastProbe,omitzero"`
	// LastSuccess is when a probe last found something out, or a command
	// that keeps running last printed a line. A probe that keeps failing
	// moves LastProbe on but not LastSuccess, so the pages can say how old
	// what the trigger knows is.
	LastSuccess time.Time `json:"lastSuccess,omitzero"`
	Met         bool      `json:"met,omitempty"`
	Value       string    `json:"value,omitempty"`
	Error       string    `json:"error,omitempty"`
	Errors      int       `json:"errors,omitempty"`
	// Fingerprint identifies what a file trigger last saw.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// TriggerKey is where a trigger's state is kept.
func TriggerKey(automation, trigger string) string { return automation + "/" + trigger }

// AddWake records a wake, keeping the latest WakeHistory.
func (s *Store) AddWake(id string, w Wake) {
	if s.Wakes == nil {
		s.Wakes = map[string][]Wake{}
	}
	wakes := append(s.Wakes[id], w)
	if len(wakes) > WakeHistory {
		wakes = wakes[len(wakes)-WakeHistory:]
	}
	s.Wakes[id] = wakes
}

// Forget drops what an automation's triggers and wakes recorded.
func (s *Store) Forget(id string) {
	delete(s.Runs, id)
	delete(s.Wakes, id)
	delete(s.Stalled, id)
	for k := range s.Triggers {
		if strings.HasPrefix(k, id+"/") {
			delete(s.Triggers, k)
		}
	}
}

func Path() string { return filepath.Join(appdir.Dir(), "automations.json") }

// Load reads the store; a missing or damaged file is an empty
// store, with damaged entries left out rather than stopping the others.
func Load(path string) Store {
	var s Store
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	valid := s.Automations[:0]
	for _, a := range s.Automations {
		if a.Normalize() == nil {
			valid = append(valid, a)
		}
	}
	s.Automations = valid
	if s.Runs == nil {
		s.Runs = map[string][]Run{}
	}
	if s.Triggers == nil {
		s.Triggers = map[string]TriggerState{}
	}
	return s
}

func (s Store) Save(path string) error {
	return fsutil.WritePrivateJSONIndent(path, s)
}

func (s *Store) Find(id string) (int, bool) {
	for i, a := range s.Automations {
		if a.ID == id {
			return i, true
		}
	}
	return -1, false
}

// LastRun is an automation's latest run, if it has one.
func (s Store) LastRun(id string) (Run, bool) {
	runs := s.Runs[id]
	if len(runs) == 0 {
		return Run{}, false
	}
	return runs[len(runs)-1], true
}

// AddRun records a run, keeping the latest RunHistory.
func (s *Store) AddRun(id string, r Run) {
	if s.Runs == nil {
		s.Runs = map[string][]Run{}
	}
	runs := append(s.Runs[id], r)
	if len(runs) > RunHistory {
		runs = runs[len(runs)-RunHistory:]
	}
	s.Runs[id] = runs
}

// UpdateRun changes the run of an automation that started at started,
// reporting whether there is one.
func (s *Store) UpdateRun(id string, started time.Time, change func(*Run)) bool {
	runs := s.Runs[id]
	for i := range runs {
		if runs[i].Started.Equal(started) {
			change(&runs[i])
			return true
		}
	}
	return false
}

// UpdateLastRun changes an automation's latest run.
func (s *Store) UpdateLastRun(id string, change func(*Run)) {
	if runs := s.Runs[id]; len(runs) > 0 {
		change(&runs[len(runs)-1])
	}
}

// AnyEnabled reports whether some automation is on, which keeps the
// service up and starts it at login.
func (s Store) AnyEnabled() bool {
	for _, a := range s.Automations {
		if a.Enabled {
			return true
		}
	}
	return false
}

func tr(s string) string { return locales.T(s) }
