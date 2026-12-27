package controller

import (
	"miya/internal/chat/model"
)

// AllThreads returns conversations across projects, with the open project first.
func (c *Controller) AllThreads() []model.Thread {
	var out []model.Thread
	if c.Threads != nil {
		out = append(out, c.Threads()...)
	}
	for path, threads := range c.ProjectCache {
		if path != c.Cwd {
			out = append(out, threads...)
		}
	}
	return out
}

// projectThreads are the conversations of one project.
func (c *Controller) projectThreads(project string) []model.Thread {
	if project == "" || project == c.Cwd {
		return c.Threads()
	}
	return c.ProjectCache[project]
}
