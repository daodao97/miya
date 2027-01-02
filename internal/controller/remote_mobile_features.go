package controller

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"miya/internal/agent"
	"miya/internal/agent/account"
	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/quota"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
)

func (c *Controller) phoneAgentOptions() []phoneproto.AgentOptions {
	out := []phoneproto.AgentOptions{}
	for _, id := range c.AvailableAgents() {
		out = append(out, c.phoneOptionsForAgent(id))
	}
	return out
}

func (c *Controller) phoneOptionsForAgent(id string) phoneproto.AgentOptions {
	b := c.BackendFor(id)
	a := phoneproto.AgentOptions{Agent: id, Current: remote.SendOptions{Model: b.Model(), Effort: b.Effort(), Policy: c.SelectedPermissionPolicy()}, Descriptor: agentmeta.For(id)}
	if !a.Descriptor.NativeCommands {
		a.Commands = b.Commands(c.Cwd, false).PhoneChoices
	}
	for _, option := range b.ModelOptions() {
		a.Models = append(a.Models, phoneproto.ModelOption{Value: option.Value, Label: option.Label, Efforts: option.Efforts, DefaultEffort: option.DefaultEffort})
	}
	return a
}

func hasExplicitModelOptions(options []agent.ModelOption) bool {
	return slices.ContainsFunc(options, func(option agent.ModelOption) bool {
		return option.Value != ""
	})
}

func (c *Controller) PhoneSendRequest(r remote.Request, paths []string, agentID string) (model.SendRequest, error) {
	if agentID == "" {
		agentID = appmodel.AgentCodex
	}
	if !model.RegisteredBackend(agentID) {
		return model.SendRequest{}, errors.New("Unsupported agent")
	}
	req := model.SendRequest{Agent: agentID, Text: r.Text, Attachments: paths, Steer: r.Steer, ClientSendID: strings.TrimSpace(r.RequestID)}
	if r.Options == nil {
		return req, nil
	}
	backend := c.BackendFor(agentID)
	pid := strings.TrimSpace(r.ProfileID)
	if pid != "" {
		if pb, err := c.BackendForProfile(pid); err == nil {
			backend = pb
		}
	}
	if backend.Caps().Models {
		options := backend.ModelOptions()
		modelVal := r.Options.Model
		selected := slices.IndexFunc(options, func(option agent.ModelOption) bool {
			return option.Value == modelVal
		})
		// Antigravity discovers its model catalog asynchronously per workspace.
		// Before any models have been discovered (cold start or in-flight probe),
		// avoid rejecting a phone's cached model; the live ACP session validates
		// it directly and populates the catalog.
		catalogPending := agentID == agentmeta.Antigravity && !hasExplicitModelOptions(options)
		if selected < 0 {
			nonDefaultProfile := pid != "" && pid != c.DefaultProfileID(agentID)
			if nonDefaultProfile {
				// Mobile caches options per agent (default profile) rather than per
				// profile; fall back to the target profile's default model instead
				// of blocking send when switching or targeting a custom profile.
				modelVal = ""
				selected = slices.IndexFunc(options, func(option agent.ModelOption) bool {
					return option.Value == ""
				})
			} else if !catalogPending {
				return req, fmt.Errorf("Model %s is unavailable. Select another model.", r.Options.Model)
			}
		}
		effort := r.Options.Effort
		if !catalogPending {
			var allowedEfforts []string
			if selected >= 0 {
				allowedEfforts = options[selected].Efforts
			}
			if len(allowedEfforts) == 0 {
				allowedEfforts = backend.EffortChoices()
			}
			if effort != "" && !slices.Contains(allowedEfforts, effort) {
				if agentID != agentmeta.Antigravity {
					return req, errors.New("This model does not support the selected reasoning effort. Select another level.")
				}
				// Phones can have saved a level from an older Antigravity catalog.
				effort = ""
			}
		}
		req.Model, req.Effort = modelVal, effort
	}
	switch r.Options.Policy {
	case "", "on-request", "on-failure", "never":
	default:
		return req, errors.New("Invalid permission mode")
	}
	req.Policy = r.Options.Policy
	req.ExplicitSettings = true
	return req, nil
}

func (c *Controller) PhoneQueueAction(r remote.Request) error {
	target := c.PhoneThreadFor(r)
	if !target.Found {
		return errors.New("Conversation is no longer on the desktop")
	}
	if target.cwd != c.Cwd {
		return errors.New("Send a message in this project before managing the queue")
	}
	switch r.Op {
	case "dequeue":
		c.RemoveQueued(target.Thread.ID, r.QueuedID)
	case "split-queue", "combine-queue":
		c.SetQueueSeparate(target.Thread.ID, r.QueuedID, r.Op == "split-queue")
	case "steer-queued":
		c.SteerQueued(target.Thread.ID, r.QueuedID)
	case "drain-queue":
		c.ResumeQueue(target.Thread.ID)
	default:
		return errors.New("Unknown queue action")
	}
	return nil
}

func (c *Controller) PhoneQuotas() []phoneproto.AgentQuota {
	if len(c.Profiles.Profiles) > 0 {
		return c.phoneProfileQuotas()
	}
	var quotas []phoneproto.AgentQuota
	for _, d := range agentmeta.Usage() {
		if d.ID == appmodel.AgentCodex {
			if q := c.phoneCodexQuota(); len(q.Windows) != 0 {
				quotas = append(quotas, q)
			}
			continue
		}
		if !c.AgentEnabled(d.ID) {
			continue
		}
		if windows := phoneQuotaWindows(c.phoneQuota.windows[d.UsageID]); len(windows) != 0 {
			quotas = append(quotas, phoneproto.AgentQuota{Agent: d.ID, Windows: windows})
		}
	}
	return quotas
}

func (c *Controller) phoneProfileQuotas() []phoneproto.AgentQuota {
	var quotas []phoneproto.AgentQuota
	for _, d := range agentmeta.Usage() {
		if !c.AgentEnabled(d.ID) {
			continue
		}
		profiles := c.sortedNativeUsageProfiles(d.ID)
		var active []phoneproto.AgentProfileQuota
		for _, p := range profiles {
			var windows []phoneproto.QuotaWindow
			var plan string
			if d.ID == appmodel.AgentCodex {
				if rt, ok := c.codexRuntimes().Get(p.ID); ok {
					windows = phoneCodexWindowsFromLimits(rt.QuotaLimits)
				}
				if len(windows) == 0 && c.isPrimaryCodexProfile(p.ID) {
					windows = phoneCodexWindowsFromLimits(c.QuotaLimits)
				}
				if len(windows) > 0 {
					plan = c.phoneQuota.profilePlans[p.ID]
					if plan == "" && c.isPrimaryCodexProfile(p.ID) && c.AccountState.Identity != nil {
						plan = strings.TrimSpace(c.AccountState.Identity.PlanType)
					}
				}
			}
			if len(windows) == 0 {
				windows = phoneQuotaWindows(c.phoneQuota.profileWindows[p.ID])
				plan = c.phoneQuota.profilePlans[p.ID]
			}
			if len(windows) == 0 && p.Legacy {
				windows = phoneQuotaWindows(c.phoneQuota.windows[d.UsageID])
			}
			if len(windows) == 0 {
				continue
			}
			name := strings.TrimSpace(p.Name)
			if name == "" {
				name = p.ID
			}
			active = append(active, phoneproto.AgentProfileQuota{
				ProfileID:   p.ID,
				ProfileName: name,
				Plan:        plan,
				Windows:     windows,
			})
		}
		if len(active) == 0 {
			if d.ID == appmodel.AgentCodex {
				if q := c.phoneCodexQuota(); len(q.Windows) != 0 {
					quotas = append(quotas, q)
				}
			}
			continue
		}
		q := phoneproto.AgentQuota{Agent: d.ID, Windows: active[0].Windows}
		if len(active) > 1 {
			q.Profiles = active
		}
		quotas = append(quotas, q)
	}
	return quotas
}

func phoneQuotaWindows(src []quota.Window) []phoneproto.QuotaWindow {
	var out []phoneproto.QuotaWindow
	for _, w := range src {
		if math.IsNaN(w.Used) || math.IsInf(w.Used, 0) {
			continue
		}
		out = append(out, phoneproto.QuotaWindow{
			Label: quota.WindowLabel(w.Name), UsedPercent: quota.Percent(w.Used), ResetsAt: max(0, w.ResetsAt),
		})
	}
	return out
}

func phoneCodexWindowsFromLimits(limits account.Limits) []phoneproto.QuotaWindow {
	q := limits.RateLimits
	if v, ok := limits.ByID[appmodel.CodexAccountLimitID]; ok {
		q = &v
	}
	if q == nil {
		return nil
	}
	windows := appmodel.ComposerQuotaWindows(limits)
	// Preserve additional account windows without using model-specific buckets.
	for _, w := range []*account.QuotaWindow{q.Primary, q.Secondary} {
		if w == nil {
			continue
		}
		found := false
		for _, existing := range windows {
			if existing == w {
				found = true
			}
		}
		if !found {
			windows = append(windows, w)
		}
	}
	var out []phoneproto.QuotaWindow
	for _, w := range windows {
		if math.IsNaN(w.UsedPercent) || math.IsInf(w.UsedPercent, 0) {
			continue
		}
		var minutes int64
		if w.WindowDurationMins != nil {
			minutes = int64(*w.WindowDurationMins)
		}
		fallback := "Short cycle"
		if w == q.Secondary {
			fallback = "Long cycle"
		}
		v := phoneproto.QuotaWindow{
			Label: quota.WindowLabel(quota.WindowDurationName(minutes, fallback)), UsedPercent: quota.Percent(w.UsedPercent),
		}
		if w.ResetsAt != nil && *w.ResetsAt > 0 {
			v.ResetsAt = *w.ResetsAt
		}
		out = append(out, v)
	}
	return out
}

func (c *Controller) phoneCodexQuota() phoneproto.AgentQuota {
	windows := phoneCodexWindowsFromLimits(c.QuotaLimits)
	if len(windows) == 0 {
		return phoneproto.AgentQuota{}
	}
	return phoneproto.AgentQuota{Agent: appmodel.AgentCodex, Windows: windows}
}
