package controller

import (
	"context"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"miya/internal/agent/policy"
	"miya/internal/appmodel"
	"miya/internal/automation"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	projectgit "miya/internal/project/git"
	"miya/internal/textutil"
)

const (
	coordinatorStallGrace  = 3 * time.Minute
	coordinatorStallMaxAge = 24 * time.Hour
)

func (c *Controller) workInbox() appmodel.WorkInbox {
	out := appmodel.WorkInbox{AutomationRevision: c.AutomationRevision}
	allowedRoots := c.allowedArtifactRoots()

	var cut dg.InboxCut
	if c.Collaboration != nil && c.Collaboration.Manager != nil {
		cut = c.Collaboration.Manager.InboxSnapshot()
		out.Revision = cut.Revision
	}

	taskFollowUps := map[string][]appmodel.WorkFollowUp{}
	trackFollowUps := map[string][]appmodel.WorkFollowUp{}
	autoFollowUps := map[string][]appmodel.WorkFollowUp{}
	threadFollowUps := map[string][]appmodel.WorkFollowUp{}
	for _, d := range cut.Deliveries {
		if !d.IsFollowUp() || !d.State.Live() || d.Resolution != "" {
			continue
		}
		fu := appmodel.WorkFollowUp{
			ID:     d.ID,
			Notify: d.Notify,
			At:     d.FollowUpAt,
			Note:   d.FollowUpNote,
			State:  string(d.State),
			Reason: d.Reason,
		}
		if d.FollowUpTaskID != "" {
			taskFollowUps[d.FollowUpTaskID] = append(taskFollowUps[d.FollowUpTaskID], fu)
		}
		if d.FollowUpTrackID != "" {
			trackFollowUps[d.FollowUpTrackID] = append(trackFollowUps[d.FollowUpTrackID], fu)
		}
		if d.FollowUpAutomationID != "" {
			key := autoFollowUpKey(d.FollowUpAutomationID, d.FollowUpRunStarted)
			autoFollowUps[key] = append(autoFollowUps[key], fu)
		}
		threadFollowUps[d.Notify] = append(threadFollowUps[d.Notify], fu)
	}
	sortFollowUps := func(list []appmodel.WorkFollowUp) []appmodel.WorkFollowUp {
		if len(list) <= 1 {
			return list
		}
		slices.SortFunc(list, func(a, b appmodel.WorkFollowUp) int {
			if cmp := a.At.Compare(b.At); cmp != 0 {
				return cmp
			}
			return strings.Compare(a.ID, b.ID)
		})
		return list
	}

	projectNames := map[string]string{}
	if c.Projects != nil {
		for _, p := range c.Projects() {
			projectNames[filepath.Clean(p.Path)] = p.Name
		}
	}
	workspaceLabel := func(ws string) string {
		if ws == "" {
			return ""
		}
		clean := filepath.Clean(ws)
		if name := projectNames[clean]; name != "" {
			return name
		}
		return filepath.Base(strings.TrimRight(clean, string(filepath.Separator)))
	}

	// Collect all unique Git workspaces (from both automations and delegated tasks) once.
	gitByPath := map[string]projectgit.RepoStatus{}
	var workspaces []string
	noteWorkspace := func(ws string) {
		if ws == "" {
			return
		}
		clean := filepath.Clean(ws)
		if _, seen := gitByPath[clean]; !seen {
			gitByPath[clean] = projectgit.RepoStatus{}
			workspaces = append(workspaces, clean)
		}
	}

	var autoViews []automation.View
	var autoAttentions []automation.Attention
	autoViewByID := map[string]automation.View{}
	if c.Auto != nil {
		now := c.Auto.Now()
		for _, a := range c.Auto.Store.Automations {
			v := c.Auto.View(a, now)
			autoViews = append(autoViews, v)
			autoViewByID[v.ID] = v
		}
		autoAttentions = automation.NeedsAttentionAt(autoViews, now)
		for _, att := range autoAttentions {
			if v, ok := autoViewByID[att.ID]; ok {
				run, _ := findAutomationRun(v, att.Run)
				noteWorkspace(automation.Workspace(v.Project, run))
			}
		}
	}

	// Deduplicate delegated tasks strictly along PreviousTaskID chains, keeping
	// attempt history and never swallowing different matters or unresolved errors.
	visibleTasks, chains := selectVisibleInboxTasks(cut)
	more := len(visibleTasks) > 100
	if more {
		visibleTasks = visibleTasks[:100]
	}
	out.More = more
	for _, t := range visibleTasks {
		noteWorkspace(t.Workspace)
	}
	var trackedList []dg.TrackedThread
	for _, tr := range cut.Tracked {
		if tr.State == dg.TrackCancelled {
			continue
		}
		trackedList = append(trackedList, tr)
		noteWorkspace(tr.Workspace)
	}
	sort.Slice(trackedList, func(i, j int) bool {
		a, b := trackedList[i], trackedList[j]
		if dg.TrackedTerminal(a.State) != dg.TrackedTerminal(b.State) {
			return !dg.TrackedTerminal(a.State)
		}
		if a.UpdatedAt.Equal(b.UpdatedAt) {
			return a.ID > b.ID
		}
		return a.UpdatedAt.After(b.UpdatedAt)
	})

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

	for _, att := range autoAttentions {
		v, ok := autoViewByID[att.ID]
		if !ok {
			out.Items = append(out.Items, appmodel.WorkItem{Automation: att.ID, Title: att.Name, Kind: att.Kind, Detail: delegationExcerpt(att.Detail, 280, 3), Waiting: true})
			continue
		}
		run, runIdx := findAutomationRun(v, att.Run)
		wsPath := automation.Workspace(v.Project, run)
		wsClean := ""
		var gs projectgit.RepoStatus
		if wsPath != "" {
			wsClean = filepath.Clean(wsPath)
			gs = gitByPath[wsClean]
		}
		liveOnly := run.Worktree == nil || run.WorktreeState != automation.WorktreeKept
		item := appmodel.WorkItem{
			Automation:        att.ID,
			Title:             att.Name,
			Kind:              att.Kind,
			Detail:            delegationExcerpt(att.Detail, 360, 4),
			Waiting:           true,
			Workspace:         workspaceLabel(wsClean),
			WorkspacePath:     wsClean,
			WorkspaceLiveOnly: liveOnly,
			Agent:             model.AgentName(v.Agent),
			GitBranch:         gs.HeadLabel(),
			GitChanges:        gs.TotalChanges(),
			CanOpenGit:        gs.IsRepo && c.canOpenProjectGit(wsClean),
			CurrentGitCommit:  gs.Commit,
			CheckCommand:      v.Check,
		}
		if runIdx >= 0 {
			item.RunStarted = run.Started
			item.CreatedAt = run.Started
			item.FinishedAt = run.Finished
			item.AcceptedAt = run.AcceptedAt
			item.RunGitCommit = run.GitCommit
			item.Refused = slices.Clone(run.Refused)
			item.Recheck = run.Recheck
			item.VerificationBasis = automationVerificationBasis(run)
			item.ReportVersion = run.ReportVersion()
			item.Reviewable = run.Result == automation.Passed && !run.Finished.IsZero() && run.Report != nil
			if th, found := c.automationRunThread(v.Automation, run); found {
				item.Target = c.ThreadRef(th).URL()
			}
			if run.Report != nil {
				item.Detail = delegationExcerpt(textutil.FirstNonEmpty(run.Report.Summary, att.Detail, run.Summary), 360, 4)
				item.UserAction = run.Report.UserAction
				item.ReportWindow = run.Report.Window
				item.ReportOutcome = run.Report.EffectiveOutcome()
				item.UserOutcome = run.Report.UserOutcome
				item.IncidentKey = run.Report.IncidentKey
				if item.IncidentKey != "" && c.Auto != nil {
					item.IncidentCount, item.IncidentSince, _ = c.Auto.Store.IncidentStats(v.ID, item.IncidentKey, run.Started)
				}
				item.NeedsAcceptance = att.Kind == automation.AttentionAcceptance || v.RequireAcceptance || run.Report.NeedsAcceptance
				item.Findings = slices.Clone(run.Report.Findings)
				item.Artifacts = slices.Clone(run.Report.Artifacts)
				item.Deliverables = ResolveWorkArtifactsWithDigests(allowedRoots, wsClean, run.Report.Artifacts, run.ArtifactDigests, liveOnly)
				item.WorkspaceDrifted = HasWorkspaceDrift(item.RunGitCommit, item.CurrentGitCommit, item.Deliverables)
				item.ResultAvailability = dg.ResultAvailable
				if cov := run.Report.Coverage; cov != nil {
					item.Coverage = &appmodel.WorkCoverage{
						Expected: cov.Expected,
						Included: cov.Included,
						Partial:  cov.Partial(),
						Missing:  slices.Clone(cov.Missing),
					}
				}
				comps := automation.CompareRunMetrics(v.Runs, runIdx)
				for _, mc := range comps {
					item.Metrics = append(item.Metrics, appmodel.WorkMetric{
						Name:          mc.Metric.Name,
						Value:         string(mc.Metric.Value),
						Unit:          mc.Metric.Unit,
						Scope:         mc.Metric.Scope,
						Comparable:    mc.Comparable,
						DeltaText:     mc.DeltaText,
						PreviousValue: mc.PreviousValue,
						Reason:        mc.Reason,
					})
				}
			} else if run.Result == automation.Passed {
				item.ResultAvailability = dg.ResultUnavailable
			}
			item.FollowUps = sortFollowUps(slices.Clone(autoFollowUps[autoFollowUpKey(v.ID, run.Started)]))
		}
		out.Items = append(out.Items, item)
	}

	owners := map[string]string{}
	for _, b := range c.BotViews() {
		for _, t := range c.projectThreads(b.HomePath) {
			if ref := c.ThreadRef(t).URL(); ref != "" {
				owners[ref] = b.Name
			}
		}
	}

	for _, t := range visibleTasks {
		chain := chains[t.ID]
		w, d, paused := notificationFromCut(cut, t.ID, t.From)
		notifState := string(w.State)
		deliveryReason := d.Reason
		if d.Resolution == dg.ResolutionAbandoned {
			notifState = dg.ResolutionAbandoned
			deliveryReason = d.ResolutionReason
		}

		detail := t.Progress
		resultAvail := t.Result.Availability
		resultFromAttempt := ""
		artifacts := t.Result.Artifacts
		if dg.Terminal(t.State) {
			detail = textutil.FirstNonEmpty(t.Result.Error, t.Result.Text)
		}
		// A prior result may give context while work is starting, with its
		// own attribution. It must never replace this attempt's final status.
		if detail == "" && resultAvail != dg.ResultAvailable && !dg.Terminal(t.State) && len(chain) > 1 {
			for i := len(chain) - 2; i >= 0; i-- {
				prev := chain[i]
				if prev.State == dg.Completed && prev.Result.Availability == dg.ResultAvailable {
					detail = prev.Result.Text
					if len(artifacts) == 0 {
						artifacts = prev.Result.Artifacts
					}
					resultFromAttempt = prev.ID
					break
				}
			}
		}

		wsClean := ""
		var gs projectgit.RepoStatus
		if t.Workspace != "" {
			wsClean = filepath.Clean(t.Workspace)
			gs = gitByPath[wsClean]
		}
		agentLabel := ""
		if t.Agent != "" {
			agentLabel = model.AgentName(t.Agent)
		}

		var attempts []appmodel.WorkAttempt
		var followUps []appmodel.WorkFollowUp
		seenFollowUp := map[string]bool{}
		if len(chain) > 1 {
			attempts = make([]appmodel.WorkAttempt, 0, len(chain))
		}
		for _, a := range chain {
			if len(chain) > 1 {
				aw, ad, _ := notificationFromCut(cut, a.ID, a.From)
				aNotif := string(aw.State)
				if ad.Resolution == dg.ResolutionAbandoned {
					aNotif = dg.ResolutionAbandoned
				}
				summary := a.Progress
				if dg.Terminal(a.State) {
					summary = textutil.FirstNonEmpty(a.Result.Error, a.Result.Text)
				}
				attempts = append(attempts, appmodel.WorkAttempt{
					ID:                 a.ID,
					Revision:           a.Revision,
					State:              string(a.State),
					ResultAvailability: a.Result.Availability,
					Notification:       aNotif,
					Summary:            delegationExcerpt(summary, 180, 2),
					CreatedAt:          a.CreatedAt,
					FinishedAt:         a.FinishedAt,
					AcceptedAt:         a.AcceptedAt,
				})
			}
			for _, fu := range taskFollowUps[a.ID] {
				if !seenFollowUp[fu.ID] {
					seenFollowUp[fu.ID] = true
					followUps = append(followUps, fu)
				}
			}
		}
		followUps = sortFollowUps(followUps)

		missingReport := t.State == dg.Completed && t.Result.Availability == dg.ResultUnavailable
		waiting := t.State == dg.NeedsAttention ||
			t.WaitCause == "approval_or_input" ||
			(d.State == dg.NotifyNeedsAttention && d.Resolution != dg.ResolutionAbandoned) ||
			(missingReport && !paused)

		deliverables := ResolveWorkArtifactsWithDigests(allowedRoots, wsClean, artifacts, t.Result.ArtifactDigests, true)
		runCommit := t.Result.GitCommit
		curCommit := gs.Commit
		drifted := HasWorkspaceDrift(runCommit, curCommit, deliverables)

		out.Items = append(out.Items, appmodel.WorkItem{
			ID:                 t.ID,
			Revision:           t.Revision,
			Title:              t.Title,
			Owner:              textutil.FirstNonEmpty(t.RoleName, owners[t.From]),
			From:               t.From,
			Target:             t.Target,
			Workspace:          workspaceLabel(wsClean),
			WorkspacePath:      wsClean,
			WorkspaceLiveOnly:  true,
			Agent:              agentLabel,
			GitBranch:          gs.HeadLabel(),
			GitChanges:         gs.TotalChanges(),
			CanOpenGit:         gs.IsRepo && c.canOpenProjectGit(wsClean),
			RunGitCommit:       runCommit,
			CurrentGitCommit:   curCommit,
			WorkspaceDrifted:   drifted,
			Refused:            slices.Clone(t.Refused),
			Artifacts:          slices.Clone(artifacts),
			Deliverables:       deliverables,
			Kind:               string(t.State),
			Detail:             delegationExcerpt(detail, 360, 4),
			ResultAvailability: resultAvail,
			ResultFromAttempt:  resultFromAttempt,
			Notification:       notifState,
			DeliveryID:         d.ID,
			DeliveryState:      string(d.State),
			DeliveryReason:     deliveryReason,
			ReceivingPaused:    paused,
			VerificationBasis:  "agent_only",
			Attempts:           attempts,
			FollowUps:          followUps,
			Waiting:            waiting,
			Reviewable:         t.State == dg.Completed && t.Result.Availability == dg.ResultAvailable,
			CreatedAt:          t.CreatedAt,
			FinishedAt:         t.FinishedAt,
			AcceptedAt:         t.AcceptedAt,
		})
	}

	for _, tr := range trackedList {
		wsClean := ""
		var gs projectgit.RepoStatus
		if tr.Workspace != "" {
			wsClean = filepath.Clean(tr.Workspace)
			gs = gitByPath[wsClean]
		}
		agentLabel := ""
		if tr.Agent != "" {
			agentLabel = model.AgentName(tr.Agent)
		}
		criteria := make([]appmodel.WorkCriterion, 0, len(tr.Criteria))
		for _, cr := range tr.Criteria {
			criteria = append(criteria, appmodel.WorkCriterion{
				ID:        cr.ID,
				Label:     cr.Label,
				Met:       cr.Met,
				UpdatedAt: cr.UpdatedAt,
			})
		}
		kind := string(dg.Running)
		waiting := false
		resultAvail := dg.ResultPending
		switch tr.State {
		case dg.TrackBlocked:
			kind = string(dg.NeedsAttention)
			waiting = !tr.Paused
			if tr.MissingReport {
				resultAvail = dg.ResultUnavailable
			}
		case dg.TrackExpired:
			kind = string(dg.NeedsAttention)
			waiting = !tr.Paused
		case dg.TrackAccepted:
			kind = string(dg.Completed)
			if tr.LastSummary != "" {
				resultAvail = dg.ResultAvailable
			}
		case dg.TrackActive:
			kind = string(dg.Running)
			if tr.LastSummary != "" {
				resultAvail = dg.ResultAvailable
			}
		}
		detail := tr.LastSummary
		if detail == "" {
			detail = tr.AnchorExcerpt
		}
		out.Items = append(out.Items, appmodel.WorkItem{
			ID:                 tr.ID,
			TrackedID:          tr.ID,
			Revision:           tr.Revision,
			Title:              textutil.FirstNonEmpty(tr.Goal, tr.Title),
			Goal:               tr.Goal,
			Criteria:           criteria,
			AnchorExcerpt:      tr.AnchorExcerpt,
			BaselineAt:         tr.BaselineAt,
			ExpiresAt:          tr.ExpiresAt,
			LastCheckedAt:      tr.LastCheckedAt,
			CheckCount:         tr.CheckCount,
			MaxChecks:          tr.MaxChecks,
			ResultVersion:      tr.ResultVersion,
			TrackPaused:        tr.Paused,
			BlockReason:        tr.BlockReason,
			StaleIgnored:       tr.StaleIgnored,
			Owner:              "Miya",
			Target:             tr.ThreadRef,
			Workspace:          workspaceLabel(wsClean),
			WorkspacePath:      wsClean,
			WorkspaceLiveOnly:  true,
			Agent:              agentLabel,
			GitBranch:          gs.HeadLabel(),
			GitChanges:         gs.TotalChanges(),
			CanOpenGit:         gs.IsRepo && c.canOpenProjectGit(wsClean),
			Kind:               kind,
			Detail:             delegationExcerpt(detail, 360, 4),
			ResultAvailability: resultAvail,
			ReceivingPaused:    tr.Paused,
			VerificationBasis:  "agent_only",
			FollowUps:          sortFollowUps(slices.Clone(trackFollowUps[tr.ID])),
			Waiting:            waiting,
			Reviewable:         true,
			CreatedAt:          tr.CreatedAt,
			FinishedAt:         tr.LastOutputAt,
			AcceptedAt:         tr.AcceptedAt,
		})
	}
	out.Conflicts = c.detectWorkspaceConflicts(visibleTasks, gitByPath, workspaceLabel)
	out.StalledCoordinators = c.detectStalledCoordinators(cut, owners, time.Now())
	return out
}

func (c *Controller) detectWorkspaceConflicts(tasks []dg.Task, gitByPath map[string]projectgit.RepoStatus, workspaceLabel func(string) string) []appmodel.WorkWorkspaceConflict {
	byWS := map[string][]dg.Task{}
	for _, t := range tasks {
		if dg.Terminal(t.State) || t.Workspace == "" {
			continue
		}
		if t.Config.Policy == policy.Read {
			continue
		}
		clean := filepath.Clean(t.Workspace)
		byWS[clean] = append(byWS[clean], t)
	}
	var out []appmodel.WorkWorkspaceConflict
	for ws, list := range byWS {
		if len(list) < 2 {
			continue
		}
		titles := make([]string, 0, len(list))
		pathCount := map[string]int{}
		for _, t := range list {
			if title := strings.TrimSpace(t.Title); title != "" {
				titles = append(titles, title)
			}
			seen := map[string]bool{}
			for _, wp := range t.WritePaths {
				norm := filepath.ToSlash(filepath.Clean(strings.TrimSpace(wp)))
				if norm != "" && norm != "." && !seen[norm] {
					seen[norm] = true
					pathCount[norm]++
				}
			}
		}
		var overlap []string
		for p, n := range pathCount {
			if n >= 2 {
				overlap = append(overlap, p)
			}
		}
		sort.Strings(overlap)
		gs := gitByPath[ws]
		out = append(out, appmodel.WorkWorkspaceConflict{
			Workspace:        workspaceLabel(ws),
			WorkspacePath:    ws,
			Count:            len(list),
			Titles:           titles,
			OverlappingPaths: overlap,
			CanOpenGit:       gs.IsRepo && c.canOpenProjectGit(ws),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].WorkspacePath < out[j].WorkspacePath })
	return out
}

func (c *Controller) detectStalledCoordinators(cut dg.InboxCut, owners map[string]string, now time.Time) []appmodel.WorkCoordinatorAlert {
	if len(cut.Tasks) == 0 {
		return nil
	}
	type group struct {
		active      int
		completed   []dg.Task
		latestAt    time.Time
		hasBlocking bool
	}
	byParent := map[string]*group{}
	for _, t := range cut.Tasks {
		if t.From == "" {
			continue
		}
		g := byParent[t.From]
		if g == nil {
			g = &group{}
			byParent[t.From] = g
		}
		if !dg.Terminal(t.State) {
			g.active++
			continue
		}
		if t.State == dg.Completed && t.Result.Availability == dg.ResultAvailable && t.AcceptedAt.IsZero() && !t.FinishedAt.IsZero() {
			if now.Sub(t.FinishedAt) > coordinatorStallMaxAge {
				continue
			}
			w, d, _ := notificationFromCut(cut, t.ID, t.From)
			if w.State == dg.NotifyDelivered || d.State == dg.NotifyDelivered || d.Resolution == dg.ResolutionAbandoned {
				continue
			}
			g.completed = append(g.completed, t)
			if t.FinishedAt.After(g.latestAt) {
				g.latestAt = t.FinishedAt
			}
		}
	}
	wait := c.WaitingThreads()
	var alerts []appmodel.WorkCoordinatorAlert
	for parentRef, g := range byParent {
		if g.active > 0 || len(g.completed) == 0 || cut.Paused[parentRef] {
			continue
		}
		if now.Sub(g.latestAt) < coordinatorStallGrace {
			continue
		}
		// Skip if parent thread is currently busy or waiting on user approval.
		if th, ok := c.ThreadByReference(parentRef); ok {
			if th.Busy || wait.Has(th) {
				continue
			}
			// If parent already had activity after the latest child finished,
			// it has already followed up.
			if th.LastActivityAt > 0 && time.Unix(th.LastActivityAt, 0).After(g.latestAt.Add(5*time.Second)) {
				continue
			}
		}
		titles := make([]string, 0, len(g.completed))
		for _, t := range g.completed {
			if title := strings.TrimSpace(t.Title); title != "" {
				titles = append(titles, title)
			}
		}
		alerts = append(alerts, appmodel.WorkCoordinatorAlert{
			ParentRef:        parentRef,
			Owner:            owners[parentRef],
			CompletedCount:   len(g.completed),
			LatestFinishedAt: g.latestAt,
			TaskTitles:       titles,
		})
	}
	sort.Slice(alerts, func(i, j int) bool { return alerts[i].LatestFinishedAt.After(alerts[j].LatestFinishedAt) })
	return alerts
}

func autoFollowUpKey(autoID string, started time.Time) string {
	if started.IsZero() {
		return autoID + ":0"
	}
	return autoID + ":" + started.UTC().Format(time.RFC3339Nano)
}

func automationVerificationBasis(r automation.Run) string {
	switch r.Verdict {
	case automation.VerdictVerified:
		return "check_passed"
	case automation.VerdictCheckFailed:
		return "check_failed"
	default:
		return "agent_only"
	}
}

func findAutomationRun(v automation.View, started time.Time) (automation.Run, int) {
	if !started.IsZero() {
		for i := len(v.Runs) - 1; i >= 0; i-- {
			if v.Runs[i].Started.Equal(started) {
				return v.Runs[i], i
			}
		}
	}
	for i := len(v.Runs) - 1; i >= 0; i-- {
		if r := v.Runs[i]; r.Result != automation.Running && r.Result != automation.Skipped {
			return r, i
		}
	}
	if len(v.Runs) > 0 {
		return v.Runs[len(v.Runs)-1], len(v.Runs) - 1
	}
	return automation.Run{}, -1
}

func notificationFromCut(cut dg.InboxCut, id, from string) (dg.Watch, dg.Delivery, bool) {
	w := cut.Watches[id+"\n"+from]
	for _, d := range cut.Deliveries {
		if d.Notify != from || d.IsFollowUp() {
			continue
		}
		for _, taskID := range d.TaskIDs {
			if taskID == id {
				return w, d, cut.Paused[from]
			}
		}
	}
	return w, dg.Delivery{}, cut.Paused[from]
}

// selectVisibleInboxTasks deduplicates delegated tasks strictly along explicit
// PreviousTaskID links while preserving attempt history. It never folds
// unrelated tasks or unresolved exceptions (NeedsAttention tasks, uncertain
// NotifyNeedsAttention deliveries, or Failed tasks without a newer Completed
// successor that has an available result).
func selectVisibleInboxTasks(cut dg.InboxCut) ([]dg.Task, map[string][]dg.Task) {
	if len(cut.Tasks) == 0 {
		return nil, nil
	}
	children := map[string][]string{}
	for id, t := range cut.Tasks {
		if t.PreviousTaskID != "" {
			if _, exists := cut.Tasks[t.PreviousTaskID]; exists {
				children[t.PreviousTaskID] = append(children[t.PreviousTaskID], id)
			}
		}
	}

	hasUnresolvedDelivery := func(t dg.Task) bool {
		_, d, _ := notificationFromCut(cut, t.ID, t.From)
		return d.State == dg.NotifyNeedsAttention && d.Resolution != dg.ResolutionAbandoned
	}

	var hasCompletedSuccessor func(id string, seen map[string]bool) bool
	hasCompletedSuccessor = func(id string, seen map[string]bool) bool {
		for _, childID := range children[id] {
			if seen[childID] {
				continue
			}
			seen[childID] = true
			child := cut.Tasks[childID]
			if child.State == dg.Completed && child.Result.Availability == dg.ResultAvailable {
				return true
			}
			if hasCompletedSuccessor(childID, seen) {
				return true
			}
		}
		return false
	}

	folded := map[string]bool{}
	for id, t := range cut.Tasks {
		if len(children[id]) == 0 {
			continue
		}
		if t.State == dg.NeedsAttention && t.Resolution != dg.ResolutionAbandoned {
			continue
		}
		if hasUnresolvedDelivery(t) {
			continue
		}
		if t.State == dg.Failed && !hasCompletedSuccessor(id, map[string]bool{id: true}) {
			continue
		}
		folded[id] = true
	}

	var visible []dg.Task
	chains := map[string][]dg.Task{}
	for id, t := range cut.Tasks {
		if folded[id] {
			continue
		}
		visible = append(visible, t)
		// Build chronological attempt chain back through PreviousTaskID.
		var rev []dg.Task
		seen := map[string]bool{}
		for cur := t; ; {
			if seen[cur.ID] {
				break
			}
			seen[cur.ID] = true
			rev = append(rev, cur)
			if cur.PreviousTaskID == "" {
				break
			}
			prev, ok := cut.Tasks[cur.PreviousTaskID]
			if !ok {
				break
			}
			cur = prev
		}
		slices.Reverse(rev)
		chains[id] = rev
	}

	sort.Slice(visible, func(i, j int) bool {
		a, b := visible[i], visible[j]
		if dg.Terminal(a.State) != dg.Terminal(b.State) {
			return !dg.Terminal(a.State)
		}
		x, y := a.CreatedAt, b.CreatedAt
		if dg.Terminal(a.State) {
			x, y = a.FinishedAt, b.FinishedAt
		}
		if x.Equal(y) {
			return a.ID > b.ID
		}
		return x.After(y)
	})
	return visible, chains
}
