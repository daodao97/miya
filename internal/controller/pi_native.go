package controller

import (
	"path/filepath"
	"sort"

	"miya/internal/agent/catalog"
	piagent "miya/internal/agent/pi"
	"miya/internal/agent/profile"
	threadlist "miya/internal/chat/history"
	"miya/internal/chat/model"
)

type piDiscoveryTarget struct {
	profileID string
	configDir string
}

type discoveredPiSession struct {
	profileID string
	session   piagent.Session
}

func (c *Controller) piDiscoveryTargets() []piDiscoveryTarget {
	if len(c.Profiles.Profiles) == 0 {
		return []piDiscoveryTarget{{
			profileID: profile.LegacyID(catalog.Pi),
			configDir: envValue(c.Pi.Env, "PI_CODING_AGENT_DIR"),
		}}
	}
	var targets []piDiscoveryTarget
	for _, p := range c.Profiles.Profiles {
		if p.Agent != catalog.Pi || p.Archived || !p.Enabled {
			continue
		}
		targets = append(targets, piDiscoveryTarget{
			profileID: p.ID,
			configDir: c.piSnapshotForProfile(p.ID).ConfigDir,
		})
	}
	return targets
}

func (c *Controller) piDiscoveryProjects() []string {
	seen := map[string]bool{}
	var out []string
	add := func(path string) {
		if path == "" {
			return
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			abs = filepath.Clean(path)
		}
		if seen[abs] {
			return
		}
		seen[abs] = true
		out = append(out, abs)
	}
	add(c.Cwd)
	if c.Projects != nil {
		for _, p := range c.Projects() {
			add(p.Path)
		}
	}
	for _, b := range c.BotViews() {
		add(b.HomePath)
	}
	return out
}

// loadPiSessions merges pi's on-disk sessions across registered projects into
// Miya's conversation lists without loading message bodies until opened.
func (c *Controller) loadPiSessions() {
	if c.Remote != nil {
		return
	}
	targets := c.piDiscoveryTargets()
	projects := c.piDiscoveryProjects()
	if len(targets) == 0 || len(projects) == 0 {
		return
	}
	c.goBg(func() {
		c.loadPiSessionsWithTargets(projects, targets)
	})
}

// LoadPiSessionsSync reads pi sessions on the calling goroutine.
func (c *Controller) LoadPiSessionsSync() {
	c.loadPiSessionsWithTargets(c.piDiscoveryProjects(), c.piDiscoveryTargets())
}

func (c *Controller) loadPiSessionsWithTargets(projects []string, targets []piDiscoveryTarget) {
	var discovered []discoveredPiSession
	for _, target := range targets {
		sessions := piagent.ListSessions(target.profileID, target.configDir, projects)
		for _, s := range sessions {
			discovered = append(discovered, discoveredPiSession{profileID: target.profileID, session: s})
		}
	}
	if len(discovered) == 0 {
		return
	}
	byProject := map[string][]discoveredPiSession{}
	for _, d := range discovered {
		projectPath := filepath.Clean(d.session.Cwd)
		byProject[projectPath] = append(byProject[projectPath], d)
	}
	c.Dispatch(func() {
		if c.ProjectCache == nil {
			c.ProjectCache = map[string][]model.Thread{}
		}
		changed := false
		for projectPath, list := range byProject {
			if !c.knownProject(projectPath) {
				continue
			}
			var items []model.Thread
			if projectPath == c.Cwd && c.Threads != nil {
				items = append([]model.Thread(nil), c.Threads()...)
			} else {
				items = append([]model.Thread(nil), c.ProjectCache[projectPath]...)
			}
			known := map[string]int{}
			for i, t := range items {
				if model.ThreadAgent(t) == catalog.Pi && t.ServerID != "" {
					known[model.ThreadProfileID(t)+"\x00"+t.ServerID] = i
				}
			}
			projectChanged := false
			for _, d := range list {
				s := d.session
				at := s.UpdatedAt.UnixMilli()
				age := ""
				if !s.UpdatedAt.IsZero() {
					age = s.UpdatedAt.Format("Jan 2")
				}
				key := d.profileID + "\x00" + s.ID
				if i, ok := known[key]; ok {
					if !items[i].Busy && s.Title != "" && items[i].Title != s.Title {
						items[i].Title = s.Title
						projectChanged = true
					}
					if at > items[i].LastActivityAt && !items[i].Busy {
						items[i].LastActivityAt = max(items[i].LastActivityAt, at)
						if age != "" {
							items[i].Age = age
						}
						items[i].HistoryLoaded = items[i].HistoryLoaded && items[i].ID == c.Active()
						projectChanged = true
					}
					continue
				}
				known[key] = len(items)
				items = append(items, model.Thread{
					ID:               c.NextID(),
					Agent:            catalog.Pi,
					ProfileID:        d.profileID,
					ServerID:         s.ID,
					Title:            s.Title,
					Project:          filepath.Base(projectPath),
					Age:              age,
					LastActivityAt:   at,
					Resumed:          true,
					LaunchModel:      s.LaunchModel,
					LaunchEffort:     s.LaunchEffort,
					PermissionPolicy: s.PermissionPolicy,

					Automation:          s.Automation,
					AutomationUserReply: s.AutomationUserReply,
				})
				projectChanged = true
			}
			if !projectChanged {
				continue
			}
			sort.SliceStable(items, func(i, j int) bool { return items[i].LastActivityAt > items[j].LastActivityAt })
			if len(items) > maxVisibleThreads {
				items = items[:maxVisibleThreads]
			}
			c.ProjectCache[projectPath] = append([]model.Thread(nil), items...)
			if projectPath == c.Cwd && c.SetThreads != nil {
				c.SetThreads(items)
			}
			changed = true
		}
		if changed {
			threadlist.Persist(c.ProjectCache)
			c.RefreshProjectOrder()
		}
	})
}
