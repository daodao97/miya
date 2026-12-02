package controller

import (
	"context"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/integrations"
	"miya/internal/agent/quota"
)

const phoneQuotaInterval = 5 * time.Minute

// The controller's dispatch thread owns the cache and coordinates reads for
// all phones connected to this host.
type phoneQuotaState struct {
	service     *quota.Service
	connections int
	next        time.Time
	cancel      context.CancelFunc
	windows     map[string][]quota.Window
}

func (c *Controller) watchPhoneQuotas(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	c.phoneQuota.connections++
	context.AfterFunc(ctx, func() {
		c.Dispatch(func() {
			c.phoneQuota.connections--
			if c.phoneQuota.connections == 0 {
				c.phoneQuota.resetRefresh()
			}
		})
	})
	c.refreshPhoneQuotas(time.Now())
}

func (s *phoneQuotaState) resetRefresh() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.next = time.Time{}
}

func (c *Controller) phoneQuotaAgentChanged(d catalog.Descriptor, enabled bool) {
	if d.UsageID == "" || d.ID == catalog.Codex {
		return
	}
	if !enabled {
		delete(c.phoneQuota.windows, d.UsageID)
	}
	c.phoneQuota.resetRefresh()
}

func (c *Controller) refreshPhoneQuotas(now time.Time) {
	s := &c.phoneQuota
	if s.connections == 0 || s.cancel != nil || now.Before(s.next) {
		return
	}
	excluded := []string{catalog.Codex} // Codex uses its live app-server limits.
	var enabled []string
	for _, d := range catalog.Usage() {
		if d.ID == catalog.Codex {
			continue
		}
		if c.AgentEnabled(d.ID) {
			enabled = append(enabled, d.ID)
		} else {
			excluded = append(excluded, d.ID)
		}
	}
	s.next = now.Add(phoneQuotaInterval)
	if len(enabled) == 0 {
		return
	}
	if s.service == nil {
		s.service = integrations.Quotas()
	}
	service := s.service
	ctx, cancel := context.WithCancel(c.parentContext())
	s.cancel = cancel
	go func() {
		readings := service.ReadAll(ctx, enabled, excluded...)
		c.Dispatch(func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			s.cancel = nil
			if s.windows == nil {
				s.windows = make(map[string][]quota.Window)
			}
			for _, r := range readings {
				if !r.At.IsZero() && r.Error == "" {
					s.windows[r.Agent] = r.Windows
				}
			}
			// The next phone poll sends a state frame if the quotas changed.
		})
	}()
}
