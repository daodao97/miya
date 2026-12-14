package controller

import (
	"miya/internal/appmodel"
	"miya/internal/automation"
	dg "miya/internal/delegation"
	"miya/internal/textutil"
)

func (c *Controller) workInbox() appmodel.WorkInbox {
	var out appmodel.WorkInbox
	if c.Auto != nil {
		now := c.Auto.Now()
		var views []automation.View
		for _, a := range c.Auto.Store.Automations {
			views = append(views, c.Auto.View(a, now))
		}
		for _, a := range automation.NeedsAttentionAt(views, now) {
			out.Items = append(out.Items, appmodel.WorkItem{Automation: a.ID, Title: a.Name, Kind: a.Kind, Detail: delegationExcerpt(a.Detail, 280, 3), Waiting: true})
		}
	}
	owners := map[string]string{}
	for _, b := range c.BotViews() {
		for _, t := range c.projectThreads(b.HomePath) {
			if ref := c.ThreadRef(t).URL(); ref != "" {
				owners[ref] = b.Name
			}
		}
	}
	tasks, rev, more := c.Collaboration.Manager.InboxTasks(100)
	out.Revision, out.More = rev, more
	for _, t := range tasks {
		detail := t.Progress
		if dg.Terminal(t.State) {
			detail = textutil.FirstNonEmpty(t.Result.Error, t.Result.Text)
		}
		out.Items = append(out.Items, appmodel.WorkItem{
			ID: t.ID, Revision: t.Revision, Title: t.Title, Owner: textutil.FirstNonEmpty(t.RoleName, owners[t.From]), From: t.From, Target: t.Target,
			Kind: string(t.State), Detail: delegationExcerpt(detail, 280, 3),
			Waiting:    t.State == dg.NeedsAttention || t.WaitCause == "approval_or_input",
			Reviewable: t.State == dg.Completed && t.Result.Availability == dg.ResultAvailable, AcceptedAt: t.AcceptedAt,
		})
	}
	return out
}
