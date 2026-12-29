package controller

import (
	"strings"
	"time"

	agentmeta "miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	"miya/internal/chat/model"
)

const (
	// Below 200k tokens, rebuilding the prompt cache on the next turn is cheaper
	// than running an extra compaction turn (matches Claude Code's threshold).
	idleCompactMinTokens = 200_000
	// If a timer fires more than a minute late, the host likely slept and the
	// prompt cache has already lapsed, so compacting would not save cache cost.
	idleCompactLateWindow = time.Minute
	// Skip opportunistic compaction when any usage window is already >= 90%.
	idleCompactNearLimit = 90

	idleCompactClaudeAfter = 54 * time.Minute  // 90% of Claude's 1h prompt cache TTL
	idleCompactCodexAfter  = 150 * time.Minute // 2h30m before Codex prompt cache lapses
)

type idleCompactAttempt struct {
	since   time.Time
	retried bool
}

type idleCompactionState struct {
	timers   map[int]*time.Timer
	attempts map[int]idleCompactAttempt
	// Overrides for unit tests.
	nowFn       func() time.Time
	claudeAfter time.Duration
	codexAfter  time.Duration
	compactFn   func(threadID int) bool
}

func (s *idleCompactionState) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *idleCompactionState) afterForAgent(agent string) time.Duration {
	switch agent {
	case agentmeta.Claude:
		if s.claudeAfter > 0 {
			return s.claudeAfter
		}
		return idleCompactClaudeAfter
	case agentmeta.Codex:
		if s.codexAfter > 0 {
			return s.codexAfter
		}
		return idleCompactCodexAfter
	default:
		return 0
	}
}

func (c *Controller) cancelIdleCompaction(threadID int) {
	if c.idleCompaction.timers == nil {
		return
	}
	if timer, ok := c.idleCompaction.timers[threadID]; ok {
		timer.Stop()
		delete(c.idleCompaction.timers, threadID)
	}
}

func (c *Controller) stopIdleCompactions() {
	for id, timer := range c.idleCompaction.timers {
		timer.Stop()
		delete(c.idleCompaction.timers, id)
	}
	c.idleCompaction.attempts = nil
}

// idleCompactionOnThreadUpdate tracks turn transitions on the host controller
// and schedules opportunistic pre-expiry compaction for large idle threads.
func (c *Controller) idleCompactionOnThreadUpdate(old, next model.Thread) {
	if c.Remote != nil || next.ID == 0 || next.AgentDevice.ID != "" {
		return
	}
	if !old.Busy && next.Busy {
		c.cancelIdleCompaction(next.ID)
		return
	}
	if !(old.Busy && !next.Busy) {
		return
	}
	c.cancelIdleCompaction(next.ID)

	after := c.idleCompaction.afterForAgent(model.ThreadAgent(next))
	if after <= 0 || next.ServerID == "" || next.ReadOnly || next.Automation != "" {
		return
	}
	// If this turn was our own idle-compaction attempt, do not schedule another
	// normal timer; retry once before cache expiry if compaction failed.
	if attempt, ok := c.idleCompaction.attempts[next.ID]; ok {
		delete(c.idleCompaction.attempts, next.ID)
		now := c.idleCompaction.now()
		cacheLapses := attempt.since.Add(after * 10 / 9)
		if idleCompactTurnFailed(next) && !attempt.retried && now.Before(cacheLapses) {
			id := next.ID
			c.Dispatch(func() {
				c.fireIdleCompaction(id, now, after, attempt.since, true)
			})
		}
		return
	}
	// User-initiated /compact turns leave a small context; nothing to arm.
	if lastUserMessageIsCompact(next) {
		return
	}
	if next.Tokens < idleCompactMinTokens {
		return
	}
	completedAt := c.idleCompaction.now()
	if next.CompletedAtMs > 0 {
		completedAt = time.UnixMilli(next.CompletedAtMs)
	}
	due := completedAt.Add(after)
	now := c.idleCompaction.now()
	if now.Sub(due) > idleCompactLateWindow {
		return
	}
	wait := max(0, due.Sub(now))
	id := next.ID
	if c.idleCompaction.timers == nil {
		c.idleCompaction.timers = map[int]*time.Timer{}
	}
	var timer *time.Timer
	armed := make(chan struct{})
	timer = time.AfterFunc(wait, func() {
		<-armed
		c.Dispatch(func() {
			if c.idleCompaction.timers == nil || c.idleCompaction.timers[id] != timer {
				return
			}
			delete(c.idleCompaction.timers, id)
			c.fireIdleCompaction(id, due, after, completedAt, false)
		})
	})
	c.idleCompaction.timers[id] = timer
	close(armed)
}

func (c *Controller) fireIdleCompaction(threadID int, due time.Time, after time.Duration, since time.Time, retried bool) {
	if c.Remote != nil || c.Closed {
		return
	}
	t := c.ThreadWithID(threadID)
	if !c.idleCompactionEligible(t, due, after) {
		return
	}
	if c.idleCompaction.attempts == nil {
		c.idleCompaction.attempts = map[int]idleCompactAttempt{}
	}
	c.idleCompaction.attempts[threadID] = idleCompactAttempt{since: since, retried: retried}
	started := c.triggerIdleCompaction(t)
	if !started {
		delete(c.idleCompaction.attempts, threadID)
	}
}

func (c *Controller) idleCompactionEligible(t model.Thread, due time.Time, after time.Duration) bool {
	if t.ID == 0 || t.ServerID == "" || t.ReadOnly || t.Busy || t.Loading || t.TaskPending {
		return false
	}
	if t.Automation != "" || len(t.Queue) > 0 || len(t.BackgroundTasks) > 0 {
		return false
	}
	if hasActiveThreadTasks(t) {
		return false
	}
	if c.Collaboration != nil && c.Collaboration.Reservation(t.ID) != "" {
		return false
	}
	if c.idleCompaction.afterForAgent(model.ThreadAgent(t)) != after {
		return false
	}
	if t.Tokens < idleCompactMinTokens {
		return false
	}
	now := c.idleCompaction.now()
	if now.Sub(due) > idleCompactLateWindow {
		return false
	}
	if c.hasPendingApproval(t.ServerID) {
		return false
	}
	if c.agentQuotaNearLimit(model.ThreadAgent(t)) {
		return false
	}
	return true
}

func (c *Controller) triggerIdleCompaction(t model.Thread) bool {
	if c.idleCompaction.compactFn != nil {
		return c.idleCompaction.compactFn(t.ID)
	}
	agent := model.ThreadAgent(t)
	b := c.BackendOf(t)
	if !b.Ready() {
		return false
	}
	switch agent {
	case agentmeta.Claude:
		id := c.Submit(model.SendRequest{
			ThreadID:            t.ID,
			Text:                "/compact",
			KeepSessionSettings: true,
			MemoryControl:       true,
		})
		return id != 0
	case agentmeta.Codex:
		id, msg := b.RunCommand(t.ID, "compact", c.permissionForThread(t))
		return id != 0 && msg == ""
	default:
		return false
	}
}

func (c *Controller) hasPendingApproval(serverID string) bool {
	if serverID == "" || c.Approvals == nil {
		return false
	}
	for _, a := range c.Approvals() {
		if a.ThreadID == serverID {
			return true
		}
	}
	return false
}

func (c *Controller) agentQuotaNearLimit(agent string) bool {
	for _, q := range c.PhoneQuotas() {
		if q.Agent != agent {
			continue
		}
		for _, w := range q.Windows {
			if w.UsedPercent >= idleCompactNearLimit {
				return true
			}
		}
	}
	return false
}

func hasActiveThreadTasks(t model.Thread) bool {
	for _, task := range t.Tasks {
		switch strings.ToLower(strings.TrimSpace(task.Status)) {
		case "running", "active", "starting", "scheduled", "pending", "in_progress":
			return true
		}
	}
	return false
}

func lastUserMessageIsCompact(t model.Thread) bool {
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if t.Messages[i].Role == "user" {
			return claude.IsCompactCommand(t.Messages[i].Content)
		}
	}
	return false
}

func idleCompactTurnFailed(t model.Thread) bool {
	if t.StoppedByUser() {
		return false
	}
	if t.Status != "" {
		return true
	}
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if t.Messages[i].Role == "user" {
			break
		}
		if t.Messages[i].Role == "error" {
			return true
		}
	}
	return false
}
