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

func (c *Controller) PhoneSendRequest(r remote.Request, paths []string, agentID string) (model.SendRequest, error) {
	if agentID == "" {
		agentID = appmodel.AgentCodex
	}
	if !model.RegisteredBackend(agentID) {
		return model.SendRequest{}, errors.New("Unsupported agent")
	}
	req := model.SendRequest{Agent: agentID, Text: r.Text, Attachments: paths, Steer: r.Steer}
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
			} else {
				return req, fmt.Errorf("Model %s is unavailable. Select another model.", r.Options.Model)
			}
		}
		effort := r.Options.Effort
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
		q := phoneproto.AgentQuota{Agent: d.ID}
		for _, w := range c.phoneQuota.windows[d.UsageID] {
			if math.IsNaN(w.Used) || math.IsInf(w.Used, 0) {
				continue
			}
			q.Windows = append(q.Windows, phoneproto.QuotaWindow{
				Label: quota.WindowLabel(w.Name), UsedPercent: quota.Percent(w.Used), ResetsAt: max(0, w.ResetsAt),
			})
		}
		if len(q.Windows) != 0 {
			quotas = append(quotas, q)
		}
	}
	return quotas
}

func (c *Controller) phoneCodexQuota() phoneproto.AgentQuota {
	q := c.QuotaLimits.RateLimits
	if v, ok := c.QuotaLimits.ByID[appmodel.CodexAccountLimitID]; ok {
		q = &v
	}
	if q == nil {
		return phoneproto.AgentQuota{}
	}
	windows := appmodel.ComposerQuotaWindows(c.QuotaLimits)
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
	result := phoneproto.AgentQuota{Agent: appmodel.AgentCodex}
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
		result.Windows = append(result.Windows, v)
	}
	return result
}
