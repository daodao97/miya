package controller

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/integrations"
	"miya/internal/agent/profile"
	"miya/internal/agent/quota"
)

const phoneQuotaInterval = 5 * time.Minute

// The controller's dispatch thread owns the cache and coordinates reads for
// all phones connected to this host.
type phoneQuotaState struct {
	service        *quota.Service
	connections    int
	next           time.Time
	cancel         context.CancelFunc
	windows        map[string][]quota.Window
	profileWindows map[string][]quota.Window
	profilePlans   map[string]string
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
		for _, p := range c.Profiles.Profiles {
			if p.Agent == d.ID {
				delete(c.phoneQuota.profileWindows, p.ID)
				delete(c.phoneQuota.profilePlans, p.ID)
			}
		}
	}
	c.phoneQuota.resetRefresh()
}

func (c *Controller) sortedNativeUsageProfiles(agentID string) []profile.Profile {
	var out []profile.Profile
	defID := c.DefaultProfileID(agentID)
	for _, p := range c.Profiles.Profiles {
		if p.Agent != agentID || p.Archived || !p.Enabled || p.AuthMode != profile.AuthNative {
			continue
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b profile.Profile) int {
		aDef, bDef := a.ID == defID, b.ID == defID
		if aDef != bDef {
			if aDef {
				return -1
			}
			return 1
		}
		if a.Legacy != b.Legacy {
			if a.Legacy {
				return -1
			}
			return 1
		}
		if v := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); v != 0 {
			return v
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

func (c *Controller) quotaTargets() []quota.Target {
	if len(c.Profiles.Profiles) == 0 {
		return nil
	}
	var targets []quota.Target
	for _, d := range catalog.Usage() {
		if !c.AgentEnabled(d.ID) {
			continue
		}
		for _, p := range c.sortedNativeUsageProfiles(d.ID) {
			name := strings.TrimSpace(p.Name)
			if name == "" {
				name = p.ID
			}
			t := quota.Target{
				Agent:       d.ID,
				ProfileID:   p.ID,
				ProfileName: name,
				Legacy:      p.Legacy,
			}
			switch d.ID {
			case catalog.Codex:
				if bin, _, cfgDir, err := c.codexLaunchForProfile(p.ID); err == nil {
					t.Binary, t.Home = bin, cfgDir
				}
				if t.Home == "" {
					if dir, err := profile.EffectiveHomeDir(p); err == nil {
						t.Home = dir
					}
				}
			case catalog.Claude:
				st := c.claudeSnapshotForProfile(p.ID)
				t.Binary, t.Home, t.Env = st.Binary, st.ConfigDir, st.Env
				if t.Home == "" {
					if dir, err := profile.EffectiveHomeDir(p); err == nil {
						t.Home = dir
					}
				}
			case catalog.Antigravity:
				st := c.antigravityStateForProfile(p.ID)
				t.Binary, t.Home, t.Env = st.Binary, st.ConfigDir, st.Env
			}
			targets = append(targets, t)
		}
	}
	return targets
}

func (c *Controller) hasLiveCodexQuotaForProfile(profileID string) bool {
	if rt, ok := c.codexRuntimes().Get(profileID); ok && len(phoneCodexWindowsFromLimits(rt.QuotaLimits)) > 0 {
		return true
	}
	return c.isPrimaryCodexProfile(profileID) && len(phoneCodexWindowsFromLimits(c.QuotaLimits)) > 0
}

func (c *Controller) refreshPhoneQuotas(now time.Time) {
	s := &c.phoneQuota
	if s.connections == 0 || s.cancel != nil || now.Before(s.next) {
		return
	}
	if len(c.Profiles.Profiles) > 0 {
		allTargets := c.quotaTargets()
		var targets []quota.Target
		for _, t := range allTargets {
			if t.Agent == catalog.Codex && c.hasLiveCodexQuotaForProfile(t.ProfileID) {
				continue
			}
			targets = append(targets, t)
		}
		s.next = now.Add(phoneQuotaInterval)
		if len(targets) == 0 {
			return
		}
		if s.service == nil {
			s.service = integrations.Quotas()
		}
		service := s.service
		ctx, cancel := context.WithCancel(c.parentContext())
		s.cancel = cancel
		go func() {
			readings := make([]quota.Reading, len(targets))
			var wg sync.WaitGroup
			for i, target := range targets {
				wg.Go(func() {
					readings[i] = service.ReadProfile(ctx, target, false)
				})
			}
			wg.Wait()
			c.Dispatch(func() {
				if ctx.Err() != nil {
					return
				}
				cancel()
				s.cancel = nil
				if s.windows == nil {
					s.windows = make(map[string][]quota.Window)
				}
				if s.profileWindows == nil {
					s.profileWindows = make(map[string][]quota.Window)
				}
				if s.profilePlans == nil {
					s.profilePlans = make(map[string]string)
				}
				for i, r := range readings {
					if !r.At.IsZero() && r.Error == "" {
						pid := targets[i].ProfileID
						s.profileWindows[pid] = r.Windows
						s.profilePlans[pid] = r.Plan
						if targets[i].Legacy {
							s.windows[r.Agent] = r.Windows
						}
					}
				}
				// The next phone poll sends a state frame if the quotas changed.
			})
		}()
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
