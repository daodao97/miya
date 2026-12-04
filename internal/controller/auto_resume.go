package controller

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/integrations"
	"miya/internal/agent/quota"
	"miya/internal/appdir"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/prefs"
)

const (
	autoResumeLimitTaskID    = "auto-resume:limit"
	autoResumeRestartTaskID  = "auto-resume:restart"
	autoResumeAfterReset     = 30 * time.Second
	autoResumeAfterRestart   = 10 * time.Second
	autoResumeMaxWait        = 24 * time.Hour
	autoResumeRestartMaxAge  = 2 * time.Hour
	autoResumeMaxRestartLoop = 3
)

type activeTurnEntry struct {
	ServerID  string `json:"serverId"`
	Agent     string `json:"agent"`
	Project   string `json:"project"`
	Title     string `json:"title,omitempty"`
	Chain     int    `json:"chain,omitempty"`
	UpdatedAt int64  `json:"updatedAt"`
}

type scheduledAutoResume struct {
	taskID string
	reason string // "usage_limit" or "host_restart"
	dueAt  time.Time
	chain  int
	timer  *time.Timer
}

type autoResumeState struct {
	timers       map[int]*scheduledAutoResume
	activeChains map[int]int // threadID -> restart continuation chain count
	// Test overrides.
	nowFn           func() time.Time
	afterResetDelay time.Duration
	afterRestart    time.Duration
	journalPath     string
	resumeFn        func(threadID int, reason string) bool
}

func (s *autoResumeState) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *autoResumeState) resetDelay() time.Duration {
	if s.afterResetDelay > 0 {
		return s.afterResetDelay
	}
	return autoResumeAfterReset
}

func (s *autoResumeState) restartDelay() time.Duration {
	if s.afterRestart > 0 {
		return s.afterRestart
	}
	return autoResumeAfterRestart
}

func (s *autoResumeState) activeTurnsFile() string {
	if s.journalPath != "" {
		return s.journalPath
	}
	return filepath.Join(appdir.Dir(), "active-turns.json")
}

func (c *Controller) autoResumeOnThreadUpdate(old, next model.Thread, cwd string) {
	if c.Remote != nil || next.ID == 0 {
		return
	}
	// Starting a turn cancels any pending auto-resume and records the active turn
	// so a service restart can recover it if interrupted mid-flight.
	if !old.Busy && next.Busy {
		c.cancelAutoResume(next.ID)
		if next.ServerID != "" && !next.ReadOnly && next.Automation == "" {
			chain := c.autoResume.activeChains[next.ID]
			c.recordActiveTurn(activeTurnEntry{
				ServerID:  next.ServerID,
				Agent:     model.ThreadAgent(next),
				Project:   cwd,
				Title:     next.Title,
				Chain:     chain,
				UpdatedAt: c.autoResume.now().UnixMilli(),
			})
		}
		return
	}
	// If a brand-new thread obtained its ServerID while already busy, persist it.
	if old.ServerID == "" && next.ServerID != "" && next.Busy && !next.ReadOnly && next.Automation == "" {
		c.recordActiveTurn(activeTurnEntry{
			ServerID:  next.ServerID,
			Agent:     model.ThreadAgent(next),
			Project:   cwd,
			Title:     next.Title,
			Chain:     c.autoResume.activeChains[next.ID],
			UpdatedAt: c.autoResume.now().UnixMilli(),
		})
	}
	if !(old.Busy && !next.Busy) {
		return
	}
	// Clean turn end: clear active-turn journal entry (unless shutting down).
	if !c.Closed && next.ServerID != "" {
		c.clearActiveTurn(next.ServerID)
	}
	// A completed non-error turn resets any consecutive restart chain.
	if !next.StoppedByUser() && next.Status == "" && c.autoResume.activeChains != nil {
		delete(c.autoResume.activeChains, next.ID)
	}
	if next.StoppedByUser() || next.ReadOnly || next.ServerID == "" || next.Automation != "" {
		return
	}
	if prefs.Load("autoResumeOnLimit") == "off" {
		return
	}
	if !isQuotaLimitError(next) {
		return
	}
	c.scheduleQuotaAutoResume(next)
}

func (c *Controller) scheduleQuotaAutoResume(t model.Thread) {
	agent := model.ThreadAgent(t)
	now := c.autoResume.now()
	if resetAt, ok := c.nextQuotaResetTime(agent, now); ok {
		c.armAutoResume(t.ID, autoResumeLimitTaskID, "usage_limit", tr("Continue after quota resets"), resetAt.Add(c.autoResume.resetDelay()), 0)
		return
	}
	// Quota windows may not have been fetched yet (e.g. no phone connected);
	// do a single background refresh for non-Codex agents to obtain ResetsAt.
	if agent == agentmeta.Codex {
		return
	}
	d := agentmeta.For(agent)
	if d.UsageID == "" {
		return
	}
	svc := c.phoneQuota.service
	if svc == nil {
		svc = integrations.Quotas()
	}
	threadID := t.ID
	serverID := t.ServerID
	usageID := d.UsageID
	parentCtx := c.parentContext()
	go func() {
		ctx, cancel := context.WithTimeout(parentCtx, 20*time.Second)
		defer cancel()
		reading := svc.Read(ctx, usageID)
		if reading.Error != "" || len(reading.Windows) == 0 {
			return
		}
		c.Dispatch(func() {
			if c.Closed {
				return
			}
			if c.phoneQuota.windows == nil {
				c.phoneQuota.windows = map[string][]quota.Window{}
			}
			c.phoneQuota.windows[usageID] = reading.Windows
			cur := c.ThreadWithID(threadID)
			if cur.ID == 0 || cur.ServerID != serverID || cur.Busy || cur.ReadOnly || !isQuotaLimitError(cur) {
				return
			}
			now := c.autoResume.now()
			if resetAt, ok := c.nextQuotaResetTime(agent, now); ok {
				c.armAutoResume(cur.ID, autoResumeLimitTaskID, "usage_limit", tr("Continue after quota resets"), resetAt.Add(c.autoResume.resetDelay()), 0)
			}
		})
	}()
}

func (c *Controller) nextQuotaResetTime(agent string, now time.Time) (time.Time, bool) {
	nowSec := now.Unix()
	maxSec := now.Add(autoResumeMaxWait).Unix()
	var (
		bestFull    int64
		bestAny     int64
		hasBestFull bool
		hasBestAny  bool
	)
	for _, q := range c.PhoneQuotas() {
		if q.Agent != agent {
			continue
		}
		for _, w := range q.Windows {
			if w.ResetsAt <= nowSec || w.ResetsAt > maxSec {
				continue
			}
			if w.UsedPercent >= 95 {
				if !hasBestFull || w.ResetsAt < bestFull {
					bestFull = w.ResetsAt
					hasBestFull = true
				}
			}
			if !hasBestAny || w.ResetsAt < bestAny {
				bestAny = w.ResetsAt
				hasBestAny = true
			}
		}
	}
	if hasBestFull {
		return time.Unix(bestFull, 0), true
	}
	if hasBestAny {
		return time.Unix(bestAny, 0), true
	}
	return time.Time{}, false
}

func (c *Controller) armAutoResume(threadID int, taskID, reason, title string, dueAt time.Time, chain int) {
	if c.Remote != nil || c.Closed || threadID == 0 {
		return
	}
	c.cancelAutoResume(threadID)
	now := c.autoResume.now()
	wait := max(0, dueAt.Sub(now))
	entry := &scheduledAutoResume{
		taskID: taskID,
		reason: reason,
		dueAt:  dueAt,
		chain:  chain,
	}
	entry.timer = time.AfterFunc(wait, func() {
		c.Dispatch(func() {
			c.fireAutoResume(threadID, entry)
		})
	})
	if c.autoResume.timers == nil {
		c.autoResume.timers = map[int]*scheduledAutoResume{}
	}
	c.autoResume.timers[threadID] = entry
	c.Update(threadID, func(t *model.Thread) {
		model.SetThreadTask(t, model.ThreadTask{
			ID:          taskID,
			Kind:        "auto_resume",
			Title:       title,
			Status:      "waiting",
			NextRunAtMs: dueAt.UnixMilli(),
		})
	})
}

func (c *Controller) fireAutoResume(threadID int, entry *scheduledAutoResume) {
	if c.Closed || c.Remote != nil {
		return
	}
	if c.autoResume.timers[threadID] != entry {
		return
	}
	delete(c.autoResume.timers, threadID)
	t := c.ThreadWithID(threadID)
	if t.ID == 0 {
		return
	}
	c.Update(threadID, func(th *model.Thread) {
		model.RemoveThreadTask(th, entry.taskID)
	})
	if t.Busy || t.Loading || t.ReadOnly || t.TaskPending || c.hasPendingApproval(t.ServerID) {
		return
	}
	if entry.reason == "host_restart" {
		if c.autoResume.activeChains == nil {
			c.autoResume.activeChains = map[int]int{}
		}
		c.autoResume.activeChains[threadID] = entry.chain
	}
	if c.autoResume.resumeFn != nil {
		c.autoResume.resumeFn(threadID, entry.reason)
		return
	}
	if !c.BackendOf(t).Ready() {
		return
	}
	sourceTitle := tr("Auto-resume")
	if entry.reason == "usage_limit" {
		sourceTitle = tr("Quota reset")
	} else if entry.reason == "host_restart" {
		sourceTitle = tr("Restart recovery")
	}
	c.Submit(model.SendRequest{
		ThreadID:            threadID,
		Text:                msgfmt.RetryContinuePrompt,
		KeepSessionSettings: true,
		MemoryControl:       true,
		From:                &model.MessageSource{Kind: model.SourceRetry, Title: sourceTitle},
	})
}

func (c *Controller) cancelAutoResume(threadID int) {
	if c.autoResume.timers != nil {
		if entry, ok := c.autoResume.timers[threadID]; ok {
			if entry.timer != nil {
				entry.timer.Stop()
			}
			delete(c.autoResume.timers, threadID)
			c.Update(threadID, func(t *model.Thread) {
				model.RemoveThreadTask(t, entry.taskID)
			})
			return
		}
	}
	// Also remove any lingering auto_resume task badge if no in-memory timer exists.
	if t := c.ThreadWithID(threadID); t.ID != 0 {
		for _, task := range t.Tasks {
			if task.Kind == "auto_resume" {
				taskID := task.ID
				c.Update(threadID, func(th *model.Thread) {
					model.RemoveThreadTask(th, taskID)
				})
				break
			}
		}
	}
}

func (c *Controller) stopAutoResumes() {
	for id, entry := range c.autoResume.timers {
		if entry.timer != nil {
			entry.timer.Stop()
		}
		delete(c.autoResume.timers, id)
	}
}

func (c *Controller) hasAutoResumeDueWithin(window time.Duration) bool {
	if len(c.autoResume.timers) == 0 {
		return false
	}
	horizon := c.autoResume.now().Add(window)
	for _, entry := range c.autoResume.timers {
		if !entry.dueAt.After(horizon) {
			return true
		}
	}
	return false
}

// RestoreInterruptedTurns checks the active-turns journal written before the
// previous host shutdown/crash and schedules restart recovery for any
// interrupted interactive conversations (up to autoResumeMaxRestartLoop times).
func (c *Controller) RestoreInterruptedTurns() {
	if c.Remote != nil || c.Closed || prefs.Load("autoResumeOnRestart") == "off" {
		return
	}
	entries := c.readActiveTurns()
	if len(entries) == 0 {
		return
	}
	// Clear the journal up front so a crash during startup won't re-trigger stale entries.
	_ = c.writeActiveTurns(nil)

	now := c.autoResume.now()
	delay := c.autoResume.restartDelay()
	for _, entry := range entries {
		if entry.ServerID == "" || entry.Chain >= autoResumeMaxRestartLoop {
			continue
		}
		if entry.UpdatedAt > 0 && now.Sub(time.UnixMilli(entry.UpdatedAt)) > autoResumeRestartMaxAge {
			continue
		}
		t := c.findThreadByServerID(entry.ServerID)
		if t.ID == 0 || t.Busy || t.ReadOnly || t.Automation != "" {
			continue
		}
		c.armAutoResume(
			t.ID,
			autoResumeRestartTaskID,
			"host_restart",
			tr("Continue interrupted turn after restart"),
			now.Add(delay),
			entry.Chain+1,
		)
	}
}

func (c *Controller) findThreadByServerID(serverID string) model.Thread {
	if serverID == "" {
		return model.Thread{}
	}
	if c.Threads != nil {
		for _, t := range c.Threads() {
			if t.ServerID == serverID {
				return t
			}
		}
	}
	for _, list := range c.ProjectCache {
		for _, t := range list {
			if t.ServerID == serverID {
				return t
			}
		}
	}
	return model.Thread{}
}

func (c *Controller) readActiveTurns() []activeTurnEntry {
	data, err := os.ReadFile(c.autoResume.activeTurnsFile())
	if err != nil {
		return nil
	}
	var entries []activeTurnEntry
	if json.Unmarshal(data, &entries) != nil {
		return nil
	}
	return entries
}

func (c *Controller) writeActiveTurns(entries []activeTurnEntry) error {
	path := c.autoResume.activeTurnsFile()
	if len(entries) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (c *Controller) recordActiveTurn(entry activeTurnEntry) {
	entries := c.readActiveTurns()
	updated := false
	for i := range entries {
		if entries[i].ServerID == entry.ServerID {
			entries[i] = entry
			updated = true
			break
		}
	}
	if !updated {
		entries = append(entries, entry)
	}
	_ = c.writeActiveTurns(entries)
}

func (c *Controller) clearActiveTurn(serverID string) {
	entries := c.readActiveTurns()
	if len(entries) == 0 {
		return
	}
	filtered := entries[:0]
	for _, e := range entries {
		if e.ServerID != serverID {
			filtered = append(filtered, e)
		}
	}
	if len(filtered) != len(entries) {
		_ = c.writeActiveTurns(filtered)
	}
}

func isQuotaLimitError(t model.Thread) bool {
	var texts []string
	if strings.TrimSpace(t.Status) != "" {
		texts = append(texts, t.Status)
	}
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if t.Messages[i].Role == "user" {
			break
		}
		if t.Messages[i].Role == "error" && strings.TrimSpace(t.Messages[i].Content) != "" {
			texts = append(texts, t.Messages[i].Content)
		}
	}
	for _, raw := range texts {
		lower := strings.ToLower(raw)
		for _, needle := range []string{
			"rate limit",
			"rate_limit",
			"usage limit",
			"hit your limit",
			"out of extra usage",
			"quota exceeded",
			"quota exhausted",
			"limit reached",
			"too many requests",
			"http 429",
			"status 429",
			"429 ",
			"额度已用尽",
			"额度不足",
			"达到限额",
			"触发限流",
		} {
			if strings.Contains(lower, needle) {
				return true
			}
		}
	}
	return false
}
