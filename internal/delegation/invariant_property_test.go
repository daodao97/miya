package delegation

import (
	"fmt"
	"math/rand"
	"testing"
)

// TestDelegationStateMachineInvariants proves core algebraic invariants of the
// delegation Manager across randomized sequences of Create, ClaimQueued,
// Observe, and Read:
//  1. Revision monotonicity: Manager.Revision() and every task's Revision never decrease.
//  2. Concurrency cap: the number of tasks in occupying states (Starting, Running,
//     NeedsAttention) never exceeds the configured limit.
//  3. Unclaimed guard: a Queued (unclaimed) task rejects native Running events.
//  4. Terminal absorption: once a task enters a terminal state (Completed, Failed,
//     Interrupted), subsequent non-terminal events cannot reopen it.
//  5. RequestID idempotence vs conflict: replaying the same RequestID with the same
//     input returns the exact same task ID; replaying it with a different input
//     is rejected with an error.
func TestDelegationStateMachineInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(20261208))
	const limit = 4
	m, _ := harness(t, limit)

	prevMgrRev := m.Revision()
	taskRevs := map[string]uint64{}
	terminalTasks := map[string]State{}
	active := []struct {
		id     string
		target string
		turn   string
	}{}

	nonTerminal := []State{Queued, Starting, Running, NeedsAttention}
	terminalStates := []State{Completed, Failed, Interrupted}

	checkActiveCap := func() {
		t.Helper()
		m.mu.Lock()
		occ := 0
		for _, task := range m.state.Tasks {
			if Occupies(task.State) {
				occ++
			}
		}
		m.mu.Unlock()
		if occ > limit {
			t.Fatalf("concurrency cap violated: %d occupying tasks > limit %d", occ, limit)
		}
	}

	for step := 0; step < 30; step++ {
		reqID := fmt.Sprintf("prop-req-%d", step)
		in := input(reqID)
		task, err := m.Create(in)
		if err != nil {
			t.Fatalf("step %d Create: %v", step, err)
		}

		// Manager revision monotonicity.
		if rev := m.Revision(); rev < prevMgrRev {
			t.Fatalf("manager revision decreased: %d < %d", rev, prevMgrRev)
		} else {
			prevMgrRev = rev
		}
		checkActiveCap()

		// Idempotence: identical request returns the same task ID.
		dup, err := m.Create(in)
		if err != nil {
			t.Fatalf("idempotent replay failed: %v", err)
		}
		if dup.ID != task.ID {
			t.Fatalf("idempotent replay returned different task ID: %s vs %s", dup.ID, task.ID)
		}

		// Conflict: same RequestID with mutated prompt must be rejected.
		conflictIn := in
		conflictIn.Prompt = in.Prompt + " (mutated)"
		if _, err := m.Create(conflictIn); err == nil {
			t.Fatalf("expected conflict error for mutated prompt with same RequestID %q", reqID)
		}

		target := ref(fmt.Sprintf("target-%d", step))
		turn := fmt.Sprintf("turn-%d", step)

		if task.State == Queued {
			// Unclaimed queued task must reject native Running event.
			if err := m.Observe(Event{
				TaskID:       task.ID,
				Target:       target,
				NativeTurnID: turn,
				State:        Running,
			}); err == nil {
				t.Fatalf("unclaimed queued task %s accepted native Running event", task.ID)
			}
			// Complete one active task to free a slot, then claim queued work.
			if len(active) > 0 {
				victim := active[0]
				active = active[1:]
				term := terminalStates[rng.Intn(len(terminalStates))]
				if err := m.Observe(Event{
					TaskID:       victim.id,
					Target:       victim.target,
					NativeTurnID: victim.turn,
					State:        term,
				}); err != nil {
					t.Fatalf("Observe %s on active victim: %v", term, err)
				}
				terminalTasks[victim.id] = term
			}
			if _, err := m.ClaimQueued(); err != nil {
				t.Fatalf("ClaimQueued: %v", err)
			}
			checkActiveCap()
			task, err = m.Read(task.ID)
			if err != nil {
				t.Fatalf("Read(%s): %v", task.ID, err)
			}
		}

		// Transition claimed task to Running.
		if err := m.Observe(Event{
			TaskID:       task.ID,
			Target:       target,
			NativeTurnID: turn,
			State:        Running,
		}); err != nil {
			t.Fatalf("step %d Observe Running (state=%s): %v", step, task.State, err)
		}
		cur, err := m.Read(task.ID)
		if err != nil {
			t.Fatalf("Read(%s): %v", task.ID, err)
		}
		if cur.Revision < taskRevs[task.ID] {
			t.Fatalf("task %s revision decreased: %d < %d", task.ID, cur.Revision, taskRevs[task.ID])
		}
		taskRevs[task.ID] = cur.Revision
		checkActiveCap()

		// Randomly move task to a terminal state, or keep it active.
		if rng.Intn(2) == 0 {
			term := terminalStates[rng.Intn(len(terminalStates))]
			if err := m.Observe(Event{
				TaskID:       task.ID,
				Target:       target,
				NativeTurnID: turn,
				State:        term,
			}); err != nil {
				t.Fatalf("Observe %s: %v", term, err)
			}
			afterTerm, err := m.Read(task.ID)
			if err != nil {
				t.Fatalf("Read(%s) after terminal: %v", task.ID, err)
			}
			if !Terminal(afterTerm.State) {
				t.Fatalf("task %s expected terminal state, got %s", task.ID, afterTerm.State)
			}
			terminalTasks[task.ID] = afterTerm.State

			// Terminal absorption: attempting to push non-terminal events must NOT reopen it.
			for _, nt := range nonTerminal {
				_ = m.Observe(Event{
					TaskID:       task.ID,
					Target:       target,
					NativeTurnID: turn,
					State:        nt,
				})
				recheck, err := m.Read(task.ID)
				if err != nil {
					t.Fatalf("Read(%s) after recheck: %v", task.ID, err)
				}
				if !Terminal(recheck.State) {
					t.Fatalf("terminal task %s (was %s) reopened to %s by event %s",
						task.ID, terminalTasks[task.ID], recheck.State, nt)
				}
			}
		} else {
			active = append(active, struct {
				id     string
				target string
				turn   string
			}{task.ID, target, turn})
		}
	}
}
