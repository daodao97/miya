package controller

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"miya/internal/appmodel"
	"miya/internal/automation"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	projectgit "miya/internal/project/git"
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
	projectNames := map[string]string{}
	if c.Projects != nil {
		for _, p := range c.Projects() {
			projectNames[filepath.Clean(p.Path)] = p.Name
		}
	}
	tasks, rev, more := c.Collaboration.Manager.InboxTasks(100)
	out.Revision, out.More = rev, more

	// Collect lightweight live Git branch/dirty status once per unique task workspace.
	gitByPath := map[string]projectgit.RepoStatus{}
	var workspaces []string
	for _, t := range tasks {
		if t.Workspace == "" {
			continue
		}
		clean := filepath.Clean(t.Workspace)
		if _, seen := gitByPath[clean]; !seen {
			gitByPath[clean] = projectgit.RepoStatus{}
			workspaces = append(workspaces, clean)
		}
	}
	if len(workspaces) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
		defer cancel()
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, ws := range workspaces {
			wg.Add(1)
			go func(path string) {
				defer wg.Done()
				st, err := projectgit.CollectRepoStatus(ctx, path)
				if err != nil || !st.IsRepo {
					return
				}
				mu.Lock()
				gitByPath[path] = st
				mu.Unlock()
			}(ws)
		}
		wg.Wait()
	}

	for _, t := range tasks {
		detail := t.Progress
		if dg.Terminal(t.State) {
			detail = textutil.FirstNonEmpty(t.Result.Error, t.Result.Text)
		}
		wsClean := ""
		wsLabel := ""
		var gs projectgit.RepoStatus
		if t.Workspace != "" {
			wsClean = filepath.Clean(t.Workspace)
			wsLabel = projectNames[wsClean]
			if wsLabel == "" {
				wsLabel = filepath.Base(strings.TrimRight(wsClean, string(filepath.Separator)))
			}
			gs = gitByPath[wsClean]
		}
		agentLabel := ""
		if t.Agent != "" {
			agentLabel = model.AgentName(t.Agent)
		}
		out.Items = append(out.Items, appmodel.WorkItem{
			ID: t.ID, Revision: t.Revision, Title: t.Title, Owner: textutil.FirstNonEmpty(t.RoleName, owners[t.From]), From: t.From, Target: t.Target,
			Workspace: wsLabel, Agent: agentLabel, GitBranch: gs.HeadLabel(), GitChanges: gs.TotalChanges(),
			Refused: slices.Clone(t.Refused), Artifacts: slices.Clone(t.Result.Artifacts),
			Kind: string(t.State), Detail: delegationExcerpt(detail, 360, 4),
			Waiting:    t.State == dg.NeedsAttention || t.WaitCause == "approval_or_input",
			Reviewable: t.State == dg.Completed && t.Result.Availability == dg.ResultAvailable,
			CreatedAt:  t.CreatedAt, FinishedAt: t.FinishedAt, AcceptedAt: t.AcceptedAt,
		})
	}
	return out
}
