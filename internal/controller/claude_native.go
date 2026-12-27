package controller

import (
	"path/filepath"
	"sort"

	"miya/internal/agent/catalog"
	"miya/internal/agent/claude/native/transcript"
	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	threadlist "miya/internal/chat/history"
	"miya/internal/chat/model"
	"miya/internal/processenv"
)

type claudeDiscoveryTarget struct {
	profileID string
	configDir string
}

type discoveredClaudeSession struct {
	profileID string
	session   transcript.Session
}

func (c *Controller) claudeDiscoveryTargets() []claudeDiscoveryTarget {
	if len(c.Profiles.Profiles) == 0 {
		return []claudeDiscoveryTarget{{
			profileID: profile.LegacyID(catalog.Claude),
			configDir: c.claudeConfigDirForProfile(profile.LegacyID(catalog.Claude)),
		}}
	}
	var targets []claudeDiscoveryTarget
	for _, p := range c.Profiles.Profiles {
		if p.Agent != catalog.Claude || p.Archived || !p.Enabled {
			continue
		}
		targets = append(targets, claudeDiscoveryTarget{
			profileID: p.ID,
			configDir: c.claudeConfigDirForProfile(p.ID),
		})
	}
	return targets
}

// loadClaudeSessions merges the CLI's sessions of the workspace into its
// conversations, without the messages, which load as one is opened.
func (c *Controller) loadClaudeSessions() {
	cwd := c.Cwd
	targets := c.claudeDiscoveryTargets()
	c.goBg(func() {
		c.loadClaudeSessionsWithTargets(cwd, targets)
	})
}

// loadClaudeSessionsSync reads the sessions on the calling goroutine.
func (c *Controller) LoadClaudeSessionsSync() {
	c.loadClaudeSessionsWithTargets(c.Cwd, c.claudeDiscoveryTargets())
}

func (c *Controller) loadClaudeSessionsWithTargets(cwd string, targets []claudeDiscoveryTarget) {
	environment := processenv.AgentWSL()
	var discovered []discoveredClaudeSession
	for _, target := range targets {
		sessions := transcript.ListIn(target.configDir, cwd)
		for _, s := range sessions {
			discovered = append(discovered, discoveredClaudeSession{profileID: target.profileID, session: s})
		}
	}
	if len(discovered) == 0 {
		return
	}
	c.Dispatch(func() {
		if c.Cwd != cwd || environment != processenv.AgentWSL() {
			return
		}
		items := append([]model.Thread(nil), c.Threads()...)
		known := map[string]int{}
		for i, t := range items {
			if model.ThreadAgent(t) == appmodel.AgentClaude && t.ServerID != "" {
				known[model.ThreadProfileID(t)+"\x00"+t.ServerID] = i
			}
		}
		for _, d := range discovered {
			s := d.session
			at := s.UpdatedAt.UnixMilli()
			key := d.profileID + "\x00" + s.ID
			if i, ok := known[key]; ok {
				if !items[i].Busy {
					items[i].Title = s.Title
				}
				// The CLI may have continued it since: show it where it now sorts.
				if at > items[i].LastActivityAt && !items[i].Busy {
					items[i].LastActivityAt = max(items[i].LastActivityAt, at)
					items[i].Age = s.UpdatedAt.Format("Jan 2")
					items[i].HistoryLoaded = items[i].HistoryLoaded && items[i].ID == c.Active()
				}
				continue
			}
			known[key] = len(items)
			items = append(items, model.Thread{
				ID: c.NextID(), Agent: "claude-code", ProfileID: d.profileID, ServerID: s.ID, Title: s.Title,
				Project: filepath.Base(cwd), Age: s.UpdatedAt.Format("Jan 2"), LastActivityAt: at, Resumed: true,
			})
		}
		sort.SliceStable(items, func(i, j int) bool { return items[i].LastActivityAt > items[j].LastActivityAt })
		if len(items) > maxVisibleThreads {
			items = items[:maxVisibleThreads]
		}
		c.SetThreads(items)
		if c.ProjectCache == nil {
			c.ProjectCache = map[string][]model.Thread{}
		}
		c.ProjectCache[cwd] = append([]model.Thread(nil), items...)
		threadlist.Persist(c.ProjectCache)
		c.RefreshProjectOrder()
	})
}
