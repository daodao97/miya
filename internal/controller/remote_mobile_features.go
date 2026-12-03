package controller

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"miya/internal/agent/account"
	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/quota"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
)

func (c *Controller) phoneAgentOptions() []phoneproto.AgentOptions {
	var out []phoneproto.AgentOptions
	for _, b := range c.Adapters() {
		if !c.AgentEnabled(b.ID()) {
			continue
		}
		a := phoneproto.AgentOptions{Agent: b.ID(), Current: remote.SendOptions{Model: b.Model(), Effort: b.Effort(), Policy: c.SelectedPermissionPolicy()}}
		a.Descriptor = agentmeta.For(b.ID())
		if !a.Descriptor.NativeCommands {
			a.Commands = b.Commands(c.Cwd, false).PhoneChoices
		}
		for _, option := range b.ModelOptions() {
			a.Models = append(a.Models, phoneproto.ModelOption{Value: option.Value, Label: option.Label, Efforts: option.Efforts, DefaultEffort: option.DefaultEffort})
		}
		out = append(out, a)
	}
	return out
}

func (c *Controller) PhoneSendRequest(r remote.Request, paths []string, agent string) (model.SendRequest, error) {
	if agent == "" {
		agent = appmodel.AgentCodex
	}
	if !model.RegisteredBackend(agent) {
		return model.SendRequest{}, errors.New("Unsupported agent")
	}
	req := model.SendRequest{Agent: agent, Text: r.Text, Attachments: paths, Steer: r.Steer}
	if r.Options == nil {
		return req, nil
	}
	for _, a := range c.phoneAgentOptions() {
		if a.Agent != agent {
			continue
		}
		var model *phoneproto.ModelOption
		for i := range a.Models {
			if a.Models[i].Value == r.Options.Model {
				model = &a.Models[i]
				break
			}
		}
		if model == nil {
			return req, fmt.Errorf("Model %s is unavailable. Select another model.", r.Options.Model)
		}
		effort := r.Options.Effort
		if effort != "" && !slices.Contains(model.Efforts, effort) {
			if agent != agentmeta.Antigravity {
				return req, errors.New("This model does not support the selected reasoning effort. Select another level.")
			}
			// Phones can have saved a level from an older Antigravity catalog.
			effort = ""
		}
		switch r.Options.Policy {
		case "", "on-request", "on-failure", "never":
		default:
			return req, errors.New("Invalid permission mode")
		}
		req.Model, req.Effort, req.Policy = r.Options.Model, effort, r.Options.Policy
		req.ExplicitSettings = true
		return req, nil
	}
	return req, errors.New("Agent settings are not ready")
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
