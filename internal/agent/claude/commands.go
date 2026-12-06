package claude

import "miya/internal/agent"

func (b Adapter) Commands(project string, load bool) agent.CommandCatalog {
	choices, known := b.host.Commands(project, load)
	return agent.NativeCommands(choices, known, tr("Loading Claude Code commands…"))
}
