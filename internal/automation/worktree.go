package automation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"miya/internal/appdir"
	"miya/internal/chat/model"
	"miya/internal/project/worktree"
	"miya/internal/textutil"
)

// A worktree run's WorktreeState is one of these.
const (
	// WorktreeActive: the run is working in it.
	WorktreeActive = "active"
	// WorktreeKept: the run changed something, waiting for merge or discard.
	WorktreeKept = "kept"
	// WorktreeCleaned: the run changed nothing, so it was removed.
	WorktreeCleaned = "cleaned"
	WorktreeMerged  = "merged"
	// WorktreeDiscarded: removed with its changes, or found gone.
	WorktreeDiscarded = "discarded"
	// WorktreeBusy: a merge or discard is in progress.
	WorktreeBusy = "busy"
)

// Worktree actions people take on a kept worktree.
const (
	WorktreeMerge   = "merge"
	WorktreeDiscard = "discard"
)

// WorktreeRoot is where runs' worktrees are made.
func WorktreeRoot() string { return filepath.Join(appdir.Dir(), "worktrees") }

func worktreeName(a Automation, started time.Time) string {
	label := worktree.Slug(a.Name)
	if label == "run" {
		label = "auto-" + a.ID
	}
	return label + "-" + started.Format("0102-1504")
}

// worktreeNote tells the agent where it works, so that it leaves the
// project's checkout alone and its changes where Miya can merge them.
func worktreeNote(w worktree.Worktree) string {
	return fmt.Sprintf("\n\nThis run works in a separate Git worktree (%s) on branch `%s`, started from the project's current commit; the project's own checkout is not affected. Make all changes here. You may commit them on this branch; do not merge, push or switch branches. When the run ends, Miya offers to merge the branch into the project or discard it.", w.Dir, w.Branch)
}

// startInWorktree starts run once its worktree exists. Making it runs
// off the host's thread; the run counts as in progress meanwhile.
func (rn *Runner) startInWorktree(a Automation, run Run, prev *Run, ev WakeEvent) {
	r := &ActiveRun{round: 1, started: run.Started, preparing: true, allowPaused: !a.Enabled, ev: ev}
	rn.Active[a.ID] = r
	rn.Store.AddRun(a.ID, run)
	rn.Persist()
	project, root, name := a.Project, rn.WorktreeRoot, worktreeName(a, run.Started)
	rn.Background(func() func() {
		w, err := worktree.Create(context.Background(), project, root, "auto", name)
		return func() { rn.worktreeReady(a.ID, r, w, err, prev) }
	})
}

func (rn *Runner) worktreeReady(id string, r *ActiveRun, w worktree.Worktree, err error, prev *Run) {
	i, found := rn.Store.Find(id)
	if rn.Active[id] != r || !found {
		// Deleted or ended while it was being made: nothing will use it.
		if err == nil {
			rn.Background(func() func() {
				_ = w.Remove(context.Background(), false)
				return func() {}
			})
		}
		return
	}
	if err != nil {
		rn.finish(id, Failed, "Unable to create a worktree: "+err.Error())
		return
	}
	r.preparing, r.dir = false, w.Dir
	rn.Store.UpdateRun(id, r.started, func(run *Run) { run.Worktree, run.WorktreeState = &w, WorktreeActive })
	rn.host.AddWorkspace(w.Dir)
	a := rn.Store.Automations[i]
	text, deliveredReviews := rn.runText(a, prev, r.ev)
	thread := rn.Submit(model.SendRequest{Agent: a.Agent, ProfileID: a.EffectiveProfileID(), Project: w.Dir, Text: text + worktreeNote(w), Policy: a.Access.Policy(), MemoryControl: true, From: automationSource(a)})
	if thread == 0 {
		rn.finish(id, Failed, model.AgentName(a.Agent)+" is not ready")
		return
	}
	rn.markReviewsDelivered(deliveredReviews)
	rn.attach(id, a, r, thread)
	rn.Persist()
}

// settle looks at what a finished run left in its worktree: one that
// changed nothing is removed, one that did is kept for merge or discard.
// With notice, the run's notification follows, saying which.
func (rn *Runner) settle(id string, started time.Time, notice bool) {
	var w *worktree.Worktree
	result := ""
	rn.Store.UpdateRun(id, started, func(run *Run) { w, result = run.Worktree, run.Result })
	if w == nil {
		return
	}
	wt := *w
	// A passing run's changes are checked again where only they are, when
	// the automation asks for it.
	command, check := "", rn.Check
	if i, ok := rn.Store.Find(id); ok && rn.Store.Automations[i].Recheck && result == Passed {
		command = rn.Store.Automations[i].Check
	}
	rn.Background(func() func() {
		ctx := context.Background()
		gone := !wt.Exists()
		var changes worktree.Changes
		var err error
		removed := false
		if !gone {
			if changes, err = wt.Changes(ctx); err == nil && changes.Empty() {
				removed = wt.Remove(ctx, false) == nil
			}
		}
		recheck, recheckOut := "", ""
		if !gone && !removed && err == nil && command != "" {
			recheck, recheckOut = recheckWorktree(ctx, wt, command, check)
			if c, e := wt.Changes(ctx); e == nil {
				changes = c
			}
		}
		return func() {
			var run Run
			rn.Store.UpdateRun(id, started, func(x *Run) {
				x.Changes = changes
				x.Recheck, x.RecheckOutput = recheck, recheckOut
				switch {
				case gone:
					x.WorktreeState = WorktreeDiscarded
				case removed:
					x.WorktreeState = WorktreeCleaned
				default:
					x.WorktreeState = WorktreeKept
					if err != nil {
						x.WorktreeError = err.Error()
					}
				}
				run = *x
			})
			if gone || removed {
				rn.host.RemoveWorkspace(wt.Dir)
			}
			rn.Persist()
			rn.host.Changed()
			if i, ok := rn.Store.Find(id); ok && notice {
				rn.notice(rn.Store.Automations[i], run)
			}
		}
	})
}

// WorktreeAction merges or discards what a finished run left in its
// worktree. The work happens off the host's thread; the run shows
// WorktreeBusy until it ends, then the outcome or WorktreeError.
func (rn *Runner) WorktreeAction(id string, started time.Time, action string) error {
	if action != WorktreeMerge && action != WorktreeDiscard {
		return errors.New("Unknown worktree action: " + action)
	}
	i, ok := rn.Store.Find(id)
	if !ok {
		return errors.New("Automation not found")
	}
	if r := rn.Active[id]; r != nil && r.started.Equal(started) {
		return errors.New("The run has not finished")
	}
	var w *worktree.Worktree
	var state string
	if !rn.Store.UpdateRun(id, started, func(run *Run) { w, state = run.Worktree, run.WorktreeState }) {
		return errors.New("Run not found")
	}
	if w == nil || state != WorktreeKept && state != WorktreeActive {
		return errors.New("This run has no worktree to merge or discard")
	}
	wt, message := *w, rn.Store.Automations[i].Name+" · "+started.Format("Jan 2, 15:04")
	rn.Store.UpdateRun(id, started, func(run *Run) { run.WorktreeState, run.WorktreeError = WorktreeBusy, "" })
	rn.Persist()
	rn.host.Changed()
	rn.Background(func() func() {
		ctx := context.Background()
		var err error
		if action == WorktreeMerge {
			err = wt.Merge(ctx, "Miya automation: "+message)
		}
		if err == nil {
			err = wt.Remove(ctx, false)
		}
		return func() {
			rn.Store.UpdateRun(id, started, func(run *Run) {
				switch {
				case err != nil:
					run.WorktreeState, run.WorktreeError = WorktreeKept, err.Error()
				case action == WorktreeMerge:
					run.WorktreeState = WorktreeMerged
				default:
					run.WorktreeState = WorktreeDiscarded
				}
			})
			if err == nil {
				rn.host.RemoveWorkspace(wt.Dir)
			}
			rn.Persist()
			rn.host.Changed()
		}
	})
	return nil
}

// WorktreeLabel says what became of a run's worktree.
func WorktreeLabel(run Run) string {
	if run.Worktree == nil {
		return ""
	}
	switch run.WorktreeState {
	case WorktreeActive:
		return fmt.Sprintf(tr("Working on branch %s"), run.Worktree.Branch)
	case WorktreeKept:
		label := fmt.Sprintf(tr("Changes on branch %s"), run.Worktree.Branch)
		switch run.Recheck {
		case RecheckPassed:
			label += tr(" · Rechecked in a clean checkout")
		case RecheckFailed:
			label += tr(" · Recheck in a clean checkout failed")
		}
		return label
	case WorktreeCleaned:
		return tr("No changes; worktree removed")
	case WorktreeMerged:
		return fmt.Sprintf(tr("Merged branch %s"), run.Worktree.Branch)
	case WorktreeDiscarded:
		return tr("Worktree discarded")
	case WorktreeBusy:
		return tr("Updating worktree…")
	}
	return ""
}

// Workspace is where run worked: its worktree while it exists, otherwise
// the automation's project.
func Workspace(project string, run Run) string {
	if run.Worktree != nil && (run.WorktreeState == WorktreeActive || run.WorktreeState == WorktreeKept || run.WorktreeState == WorktreeBusy) {
		return run.Worktree.Dir
	}
	return project
}

// WorktreePending reports whether a run's worktree waits for merge or
// discard.
func WorktreePending(run Run) bool {
	return run.Worktree != nil && run.WorktreeState == WorktreeKept
}

// recheckWorktree runs command in a clean checkout of what merging wt would
// bring, and says whether it passed, with the end of its output when not.
// Files git ignores, dependencies installed in the worktree among them,
// are not there.
func recheckWorktree(ctx context.Context, wt worktree.Worktree, command string, check func(dir, command string) (bool, string)) (string, string) {
	dir := filepath.Join(os.TempDir(), "miya-recheck-"+NewID())
	if err := wt.Snapshot(ctx, dir, "Miya automation: changes to recheck"); err != nil {
		return RecheckFailed, "Could not check out the changes: " + err.Error()
	}
	defer wt.RemoveCheckout(context.Background(), dir)
	if passed, out := check(dir, command); !passed {
		return RecheckFailed, textutil.ClipRunes(out, 2000)
	}
	return RecheckPassed, ""
}
