package integrations

import (
	"miya/internal/agent/claude/native/transcript"
	"miya/internal/agent/codex/projects"
)

// Projects composes trusted-project sources without starting agent processes.
func Projects() []string { return projects.Trusted() }

// DiscoverProjects finds existing project directories from local agent data
// (such as recent Claude Code projects) for first-launch suggestions.
func DiscoverProjects(limit int) []string { return transcript.DiscoverProjects(limit) }

func RememberProject(path string) { projects.Trust(path) }
func ForgetProject(path string)   { projects.Forget(path) }
