package coordinator

import (
	"miya/internal/async"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
)

// Native identity may still be pending. Persist cancellation first; startup
// acknowledgements also consult that intent before allowing execution to run.
func (s *Coordinator) CancelTask(caller, id string) (any, error) {
	task, err := s.Manager.Cancel(caller, id)
	if err != nil {
		return nil, err
	}
	err = s.InterruptTask(task)
	return TaskPublic(task), err
}

// The caller has already committed the cancellation intent (possibly together
// with an idempotent operation receipt).
func (s *Coordinator) InterruptTask(task dg.Task) error {
	if dg.Terminal(task.State) {
		return nil
	}
	id := task.ID
	_, err := s.OnMain(func() (any, error) {
		t, ok := s.host.ThreadByRef(task.Target)
		if !ok {
			if execution := s.Execution(id); execution != nil {
				t = s.host.Thread(execution.Thread)
				ok = t.ID != 0
			}
		}
		if !ok || t.ExecutionID != id {
			return nil, nil
		}
		s.host.Update(t.ID, func(t *model.Thread) { t.StopRequested = true })
		if t.Busy && (model.ThreadAgent(t) != model.AgentCodex || t.TurnID != "") {
			s.host.StopRun(t)
		}
		return nil, nil
	})
	return err
}

// SetReceivingPaused is called only from the controller executor. Enqueue
// the write now, in click order, even if the phone disconnects or the
// goroutines awaiting the replies run in reverse order. A pause takes
// effect before the write. A resume takes effect only after it commits.
func (s *Coordinator) SetReceivingPaused(ref string, paused bool) async.Reply {
	if s.pausedRefs == nil {
		s.pausedRefs = map[string]bool{}
	}
	if s.pauseGen == nil {
		s.pauseGen = map[string]uint64{}
	}
	if paused {
		s.pausedRefs[ref] = true
		s.pauseGen[ref]++
	}
	generation := s.pauseGeneration(ref)
	type reply struct {
		paused bool
		err    error
	}
	done := make(chan reply, 1)
	s.Post(func() {
		if s.LoadError != nil {
			done <- reply{err: s.LoadError}
			return
		}
		if err := s.Manager.Pause(ref, paused); err != nil {
			done <- reply{err: err}
			return
		}
		_, _ = s.OnMain(func() (any, error) {
			if !paused && generation == s.pauseGeneration(ref) {
				delete(s.pausedRefs, ref)
			}
			done <- reply{paused: s.IsPaused(ref)}
			return nil, nil
		})
	})
	return func() (any, error) {
		select {
		case result := <-done:
			if result.err != nil {
				return nil, result.err
			}
			return map[string]any{"paused": result.paused}, nil
		case <-s.ctx.Done():
			return nil, s.ctx.Err()
		}
	}
}

func (s *Coordinator) RecheckTask(caller, id string) {
	work, err := s.OnMain(func() (any, error) { return s.host.PrepareRecheck(caller, id) })
	if err == nil {
		if run, ok := work.(async.Reply); ok {
			_, err = run()
		}
	}
	failure := ""
	if err != nil {
		failure = err.Error()
	}
	_, _ = s.Call(func() (any, error) { return nil, s.Manager.RecheckOutcome(id, failure) })
}
