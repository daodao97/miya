package controller

import (
	tracker "miya/internal/runtime/tracker"
)

func (c *Controller) Runtimes() *tracker.Manager {
	c.runtimeMu.Lock()
	defer c.runtimeMu.Unlock()
	if c.runtime == nil {
		c.runtime = tracker.NewManager(c.Ctx, c.runtimePath)
	}
	return c.runtime
}

func (c *Controller) closeRuntimes() {
	c.runtimeMu.Lock()
	manager := c.runtime
	c.runtimeMu.Unlock()
	if manager != nil {
		manager.Close()
	}
}

func (c *Controller) runtimeBusy() bool {
	c.runtimeMu.Lock()
	manager := c.runtime
	c.runtimeMu.Unlock()
	return manager != nil && manager.Busy()
}
