package controller

import (
	"miya/internal/async"
	"miya/internal/prefs"
	"miya/internal/remote"
)

func (c *Controller) loadProjectIconPreference() {
	shown := prefs.ProjectIconsShown()
	c.ProjectIconsShown = &shown
}

func (c *Controller) projectIconsVisible() bool {
	return c.ProjectIconsShown != nil && *c.ProjectIconsShown
}

// SetProjectIconsShown updates the host preference and publishes it to paired clients.
func (c *Controller) SetProjectIconsShown(shown bool) {
	if c.ProjectIconsShown != nil && *c.ProjectIconsShown == shown {
		return
	}
	c.ProjectIconsShown = &shown
	if c.Remote != nil {
		c.forward("projectIconsShown", shown)
	} else {
		prefs.SaveProjectIconsShown(shown)
	}
	c.stateChanged()
}

func (ps *phoneSession) onProjectIcons(r remote.Request) bool {
	if r.ProjectIconsShown == nil {
		return true
	}
	_, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() bool {
		ps.c.SetProjectIconsShown(*r.ProjectIconsShown)
		return true
	})
	return ok
}
