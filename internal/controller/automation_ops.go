package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/integrations"
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/automation"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/notification"
	projectregistry "miya/internal/project/registry"
	"miya/internal/textutil"
)

var automationOps = map[string]bool{"automationList": true, "automationDraft": true, "automationSave": true,
	"automationToggle": true, "automationDelete": true, "automationRunNow": true, "automationWorktree": true, "automationWake": true, "automationWebhook": true, "automationBriefing": true, "automationReview": true}

// automationCall runs an operation where the automations are, decoding its
// reply into out. A window's call waits for the service: make it off the
// main thread.
func (c *Controller) AutomationCall(op string, r automation.Request, out any) error {
	if c.Remote != nil {
		return c.Remote.Call(op, r, out)
	}
	res, err := c.AutomationOp(op, r)
	if err != nil {
		return err
	}
	if d, ok := res.(async.Reply); ok {
		if res, err = d(); err != nil {
			return err
		}
	}
	if out == nil || res == nil {
		return nil
	}
	data, err := json.Marshal(res)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

// automationOp runs an operation on the main thread of the controller that
// owns the automations.
func (c *Controller) AutomationOp(op string, r automation.Request) (any, error) {
	s := c.Auto
	if s == nil {
		return nil, errors.New("Automations require the Miya background service")
	}
	now := s.Now()
	switch op {
	case "automationList":
		views := []automation.View{}
		allowedRoots := c.allowedArtifactRoots()
		var followUpsByRun map[string][]automation.RunFollowUp
		if c.Collaboration != nil && c.Collaboration.Manager != nil {
			for _, d := range c.Collaboration.Manager.FollowUps() {
				if d.FollowUpAutomationID == "" {
					continue
				}
				if followUpsByRun == nil {
					followUpsByRun = map[string][]automation.RunFollowUp{}
				}
				key := autoFollowUpKey(d.FollowUpAutomationID, d.FollowUpRunStarted)
				followUpsByRun[key] = append(followUpsByRun[key], automation.RunFollowUp{
					ID:     d.ID,
					Notify: d.Notify,
					At:     d.FollowUpAt,
					Note:   d.FollowUpNote,
					State:  string(d.State),
					Reason: d.Reason,
				})
			}
		}
		for _, a := range s.Store.Automations {
			v := s.View(a, now)
			for _, run := range v.Runs {
				runKey := run.Started.UnixNano()
				if run.Report != nil && len(run.Report.Artifacts) > 0 {
					ws := automation.Workspace(v.Project, run)
					liveOnly := run.Worktree == nil || run.WorktreeState != automation.WorktreeKept
					resolved := toAutomationArtifacts(ResolveWorkArtifacts(allowedRoots, ws, run.Report.Artifacts, liveOnly))
					if len(resolved) > 0 {
						if v.RunArtifacts == nil {
							v.RunArtifacts = map[int64][]automation.ReportArtifact{}
						}
						v.RunArtifacts[runKey] = resolved
					}
				}
				if fus := followUpsByRun[autoFollowUpKey(v.ID, run.Started)]; len(fus) > 0 {
					if v.RunFollowUps == nil {
						v.RunFollowUps = map[int64][]automation.RunFollowUp{}
					}
					v.RunFollowUps[runKey] = fus
				}
			}
			views = append(views, v)
		}
		return views, nil
	case "automationWebhook":
		switch r.Action {
		case "":
		case "enable", "disable":
			s.Store.WebhookDisabled = r.Action == "disable"
			s.Changed()
		default:
			return nil, errors.New("Unknown webhook action")
		}
		return s.WebhookView(), nil
	case "automationBriefing":
		if r.Action == "set" {
			return s.SetBriefing(r.Data)
		}
		return s.BriefingView(), nil
	case "automationDraft":
		return c.prepareAutomationDraft(c.Ctx, r)
	case "automationSave":
		if r.Automation == nil {
			return nil, errors.New("No automation to save")
		}
		var old automation.Automation
		idx, exists := s.Store.Find(r.Automation.ID)
		if exists {
			old = s.Store.Automations[idx]
		}
		next, err := c.resolveAutomationProfile(*r.Automation, exists, old)
		if err != nil {
			return nil, err
		}
		if r.Action == "validate" {
			validated := next
			if err := validated.Normalize(); err != nil {
				return nil, err
			}
			if !exists {
				validated.ID = ""
			}
			return validated, nil
		}
		a, err := c.Auto.Save(next)
		if err != nil {
			return nil, err
		}
		if a.Enabled {
			c.warmAutomationProfile(a)
		}
		return s.View(a, now), nil
	case "automationToggle":
		i, ok := s.Store.Find(r.ID)
		if !ok {
			return nil, errors.New("Automation not found")
		}
		a := &s.Store.Automations[i]
		if r.Enabled && !a.Enabled {
			// Turning one on does not run the times it was off for.
			a.Due = now
		}
		a.Enabled = r.Enabled
		if a.Enabled {
			c.warmAutomationProfile(*a)
		}
		c.Auto.Changed()
		return nil, nil
	case "automationDelete":
		s.Delete(r.ID)
		return nil, nil
	case "automationRunNow":
		return c.prepareAutomationRunNow(r.ID)
	case "automationWake":
		return c.Auto.Ingress(r.ID, r.Trigger, "", false, r.Data, r.Dedupe)
	case "automationWorktree":
		return nil, c.Auto.WorktreeAction(r.ID, r.Started, r.Action)
	case "automationReview":
		switch r.Action {
		case "approve", "deny":
			return nil, c.Auto.DecideReview(r.Review, r.Action == "approve", r.Scope, r.Note)
		case "accept-report", "undo-accept-report":
			return nil, s.AcceptReportVersion(r.ID, r.Started, r.Version, r.Action == "accept-report")
		case "handled":
			return nil, c.Auto.MarkHandled(r.ID, r.Started)
		case "revoke":
			c.Auto.RevokeGrant(r.Review)
			return nil, nil
		}
		return nil, errors.New("Unknown review action")
	}
	return nil, errors.New("Unknown automation operation: " + op)
}

// Capture configuration on the main thread; run the returned work elsewhere.
func (c *Controller) prepareAutomationDraft(ctx context.Context, r automation.Request) (async.Reply, error) {
	if c.Auto == nil {
		return nil, errors.New("Automations require the Miya background service")
	}
	request := strings.TrimSpace(r.Request)
	if request == "" {
		return nil, errors.New("Describe what you want to do first")
	}
	project, agent := textutil.FirstNonEmpty(r.Project, c.Cwd), model.NormalizeAgentID(textutil.FirstNonEmpty(r.Agent, appmodel.AgentCodex))
	if agent == "" {
		return nil, errors.New("Agent must be codex or claude-code")
	}
	draftProfileID := strings.TrimSpace(r.ProfileID)
	if len(c.Profiles.Profiles) > 0 {
		if draftProfileID != "" {
			p, ok := c.Profiles.Find(draftProfileID)
			if !ok {
				return nil, fmt.Errorf("profile %q not found", draftProfileID)
			}
			if _, err := c.BackendForProfile(draftProfileID); err != nil {
				return nil, err
			}
			if strings.TrimSpace(r.Agent) != "" && agent != p.Agent {
				return nil, fmt.Errorf("profile %q does not belong to agent %s", draftProfileID, agent)
			}
			agent = p.Agent
		} else {
			draftProfileID = c.DefaultProfileID(agent)
		}
	}
	agents := integrations.DraftAgents{Claude: c.claudeCLI()}
	if agent == catalog.Claude && draftProfileID != "" {
		agents.Claude = c.claudeCLIForProfile(draftProfileID)
	}
	codexPID := c.DefaultProfileID(catalog.Codex)
	if agent == catalog.Codex && draftProfileID != "" {
		codexPID = draftProfileID
	}
	if bin, launch, _, err := c.codexLaunchForProfile(codexPID); err == nil {
		agents.CodexBinary, agents.CodexArgs, agents.CodexEnv = bin, launch.Args, launch.Env
	}
	now := c.Auto.Now()
	return async.Reply(func() (any, error) {
		d, err := integrations.DraftAutomationWithAgents(ctx, agents, agent, project, request, now)
		if err != nil {
			return nil, err
		}
		a, timeMissing, err := automation.FromDraft(d, agent, project, request)
		if err != nil {
			return nil, err
		}
		a.ProfileID = draftProfileID
		// A command nobody ran is not offered: the draft shows what its
		// test run found, and one that cannot run is not a draft.
		trials, err := automation.TryConditions(a)
		if err != nil {
			return nil, err
		}
		v := automation.ViewOf(a, nil, false, now)
		v.TimeMissing, v.Trials = timeMissing, trials
		return v, nil
	}), nil
}

// automationHost is the controller as the automation runner sees it.
type automationHost struct{ c *Controller }

func (h automationHost) Dispatch(f func()) { h.c.Dispatch(f) }

func (h automationHost) Submit(r model.SendRequest) int { return h.c.Submit(r) }

func (h automationHost) Thread(id int) model.Thread { return h.c.ThreadWithID(id) }

func (h automationHost) UpdateThread(id int, f func(*model.Thread)) { h.c.Update(id, f) }

func (h automationHost) AwaitsUser(t model.Thread) bool { return h.c.ThreadAwaitsUser(t) }

func (h automationHost) Outcome(id int) (string, string) { return h.c.HandoffState(id) }

func (h automationHost) AutoReport(t model.Thread) *automation.Report { return autoRunReport(t) }

func (h automationHost) Deliver(n notification.Notice) { h.c.deliverNotice(n, "completion") }

func (h automationHost) SyncLoginItem(enabled bool) { syncAutomationLaunchAgent(enabled) }

// AddWorkspace lists a run's worktree as a project, without trusting it in
// an agent's configuration, so that its conversation shows on both ends.
func (h automationHost) AddWorkspace(path string) {
	if items, added := projectregistry.Remember(h.c.Projects(), path); added {
		h.c.SetProjects(items)
	}
}

// RemoveWorkspace takes a removed worktree and its conversations off the
// project list; its agent configuration was never changed.
func (h automationHost) RemoveWorkspace(path string) { h.c.removeProject(path, false) }

func (h automationHost) Changed() {
	h.c.AutomationRevision++
	h.c.syncReviewApprovals()
	if h.c.Revision != nil {
		h.c.SetRevision(h.c.Revision() + 1)
	}
}

// startAutomations loads the automations and, with schedule, checks them
// every automation.TickInterval from now on.
func (c *Controller) StartAutomations(path string, schedule bool) {
	c.Auto = automation.NewRunner(automationHost{c}, path)
	c.Auto.Hold = c.Pressure.Agent
	// Reviews still waiting from before wait among the approvals again.
	c.syncReviewApprovals()
	done := make(<-chan struct{})
	if c.Ctx != nil {
		done = c.Ctx.Done()
	}
	c.Auto.Start(done, schedule)
	if schedule {
		for _, a := range c.Auto.Store.Automations {
			if a.Enabled {
				c.warmAutomationProfile(a)
			}
		}
	}
}

func (c *Controller) warmAutomationProfile(a automation.Automation) {
	if c.Remote != nil || c.Ctx == nil || c.Ctx.Err() != nil || len(c.Profiles.Profiles) == 0 {
		return
	}
	if a.Agent != catalog.Codex {
		return
	}
	pid := a.EffectiveProfileID()
	if _, err := c.BackendForProfile(pid); err == nil && !c.codexReadyForProfile(pid) {
		c.ConnectProfile(pid)
	}
}

func (c *Controller) prepareAutomationRunNow(id string) (any, error) {
	if c.Auto == nil {
		return nil, errors.New("Automations require the Miya background service")
	}
	i, ok := c.Auto.Store.Find(id)
	if !ok {
		return nil, errors.New("Automation not found")
	}
	a := c.Auto.Store.Automations[i]
	if a.Agent == catalog.Codex && c.Remote == nil && c.Ctx != nil && c.Ctx.Err() == nil && len(c.Profiles.Profiles) > 0 {
		pid := a.EffectiveProfileID()
		if _, err := c.BackendForProfile(pid); err == nil && !c.codexReadyForProfile(pid) {
			c.ConnectProfile(pid)
			if waitCh := c.codexRuntimes().ConnectWaitChannel(pid); waitCh != nil {
				ctx := c.Ctx
				return async.Reply(func() (any, error) {
					timer := time.NewTimer(15 * time.Second)
					defer timer.Stop()
					select {
					case <-waitCh:
					case <-timer.C:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
					runErr, ok := async.OnMain(ctx, c.Dispatch, func() error {
						if c.Auto == nil {
							return errors.New("Automations require the Miya background service")
						}
						_, err := c.Auto.Wake(automation.WakeEvent{Automation: id, Source: automation.SourceManual})
						return err
					})
					if !ok {
						return nil, ctx.Err()
					}
					return nil, runErr
				}), nil
			}
		}
	}
	_, err := c.Auto.Wake(automation.WakeEvent{Automation: id, Source: automation.SourceManual})
	return nil, err
}

// autoRunReport is the result of a run whose agent reported none: its last
// reply and the files it changed.
func autoRunReport(t model.Thread) *automation.Report {
	reply := msgfmt.LastReply(t.Messages)
	files := msgfmt.ChangedFiles(t.Messages)
	if reply == "" && len(files) == 0 {
		return nil
	}
	r := automation.Report{Summary: reply, Artifacts: files, Auto: true}.Cleaned()
	return &r
}

func (c *Controller) resolveAutomationProfile(a automation.Automation, exists bool, old automation.Automation) (automation.Automation, error) {
	a.ProfileID = strings.TrimSpace(a.ProfileID)
	normAgent := model.NormalizeAgentID(textutil.FirstNonEmpty(a.Agent, model.AgentCodex))
	if len(c.Profiles.Profiles) == 0 {
		return a, nil
	}
	if a.ProfileID != "" {
		p, ok := c.Profiles.Find(a.ProfileID)
		if !ok {
			return automation.Automation{}, fmt.Errorf("profile %q not found", a.ProfileID)
		}
		if !exists || a.ProfileID != old.ProfileID {
			if _, err := c.BackendForProfile(a.ProfileID); err != nil {
				return automation.Automation{}, err
			}
		}
		if strings.TrimSpace(a.Agent) != "" && normAgent != p.Agent {
			return automation.Automation{}, fmt.Errorf("profile %q does not belong to agent %s", a.ProfileID, normAgent)
		}
		a.Agent = p.Agent
		return a, nil
	}
	if exists {
		if normAgent == old.Agent {
			a.ProfileID = old.ProfileID
			return a, nil
		}
	}
	if normAgent != "" {
		a.ProfileID = c.DefaultProfileID(normAgent)
	}
	return a, nil
}
