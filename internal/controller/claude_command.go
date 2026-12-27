package controller

import (
	"strings"
	"time"

	"miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	claudesettings "miya/internal/agent/claude/settings"
	"miya/internal/agent/profile"
	"miya/internal/uiruntime"
)

// applyClaudeCommand resolves a command for the runs that start after it.
func (c *Controller) applyClaudeCommand(line string) {
	c.agentUpdatesAt = time.Time{}
	c.ClaudeCommand = strings.TrimSpace(line)
	cmd, err := claude.ParseCommand(c.ClaudeCommand)
	c.ClaudeBinary, c.ClaudeArgs, c.ClaudeEnv, c.ClaudeError = cmd.Path, cmd.Args, cmd.Env, ""
	if err != nil {
		c.ClaudeBinary, c.ClaudeError = "", err.Error()
	}
	c.invalidateProfileRuntimes()
	if c.Memories().Engine != nil {
		c.Memories().Engine.Configure(c.claudeCLIForProfile(c.MemoryProfileID()))
	}
	uiruntime.Invalidate()
}

func (c *Controller) SetClaudeCommand(line string) {
	if c.Remote != nil {
		c.forward("claudeCommand", line)
		return
	}
	c.applyClaudeCommand(line)
	c.updateProfileField(profile.LegacyID(catalog.Claude), func(p *profile.Profile) {
		p.Command = c.ClaudeCommand
		p.ConfigDir = envValue(c.ClaudeEnv, "CLAUDE_CONFIG_DIR")
		p.Env = envSliceToMap(c.ClaudeEnv)
	})
	claudesettings.SaveCommand(c.ClaudeCommand)
	c.refreshAgentAccounts()
	if c.Threads != nil {
		c.loadClaudeSessions()
	}
}
