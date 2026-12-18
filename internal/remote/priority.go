package remote

import "sync"

// WriteLane classifies control-channel messages so urgent liveness probes,
// delivery receipts, stops, and approval answers always jump ahead of large
// background state or Git snapshots when a weak network socket exerts
// backpressure.
type WriteLane int

const (
	LaneUrgent WriteLane = iota
	LaneInteractive
	LaneBulk
	numWriteLanes
)

func frameWriteLane(f Frame) WriteLane {
	switch f.Type {
	case "hello", "ping", "sent", "send-receipt", "responded", "resumed":
		return LaneUrgent
	case "thread", "desktop-open", "desktop-action", "action", "read", "notice", "push":
		return LaneInteractive
	default:
		return LaneBulk
	}
}

func requestWriteLane(r Request) WriteLane {
	switch r.Op {
	case "ping", "send-receipt", "stop", "stop-run", "respond", "resume":
		return LaneUrgent
	case "send", "subscribe", "desktop-open", "desktop-close", "desktop-action", "read", "read-all", "dismiss-waiting":
		return LaneInteractive
	default:
		return LaneBulk
	}
}

// priorityMutex serializes socket writes while waking contended writers in
// strict LaneUrgent > LaneInteractive > LaneBulk FIFO order. Uncontended writes
// acquire in O(1) without allocating.
type priorityMutex struct {
	mu      sync.Mutex
	locked  bool
	waiters [numWriteLanes][]chan struct{}
}

func (m *priorityMutex) Lock(lane WriteLane) {
	if lane < 0 || lane >= numWriteLanes {
		lane = LaneInteractive
	}
	m.mu.Lock()
	if !m.locked {
		m.locked = true
		m.mu.Unlock()
		return
	}
	ch := make(chan struct{})
	m.waiters[lane] = append(m.waiters[lane], ch)
	m.mu.Unlock()
	<-ch
}

func (m *priorityMutex) Unlock() {
	m.mu.Lock()
	for lane := WriteLane(0); lane < numWriteLanes; lane++ {
		if len(m.waiters[lane]) > 0 {
			next := m.waiters[lane][0]
			m.waiters[lane][0] = nil
			m.waiters[lane] = m.waiters[lane][1:]
			m.mu.Unlock()
			close(next)
			return
		}
	}
	m.locked = false
	m.mu.Unlock()
}
