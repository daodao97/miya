package controller

import (
	"context"
	"time"

	"miya/internal/agent/catalog"
	piagent "miya/internal/agent/pi"
	"miya/internal/chat/model"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
)

type piCommandCache struct {
	lists   map[string]ClaudeCommandList
	loading map[string]bool
}

// Legacy commands use the shared cache and the default launch snapshot.
func (c *Controller) piCommands(profileID string) (*piCommandCache, string) {
	if c.isLegacyProfile(catalog.Pi, profileID) {
		return &c.Pi.commands, ""
	}
	return &c.piRuntime(profileID).commands, profileID
}

// PiCommandsFor returns the cached commands and refreshes stale entries.
func (c *Controller) PiCommandsFor(cwd string) ([]model.ComposerChoice, bool) {
	return c.PiCommandsForProfile("", cwd)
}

// PiCommandsForProfile returns pi's slash commands in cwd scoped to profileID.
func (c *Controller) PiCommandsForProfile(profileID, cwd string) ([]model.ComposerChoice, bool) {
	return c.piHostCommands(profileID, cwd, true)
}

func (c *Controller) piHostCommands(profileID, cwd string, load bool) ([]model.ComposerChoice, bool) {
	cache, pid := c.piCommands(profileID)
	list, known := cache.lists[cwd]
	if load && (!known || time.Since(list.At) >= list.Keep) {
		c.loadPiCommands(cache, pid, cwd)
	}
	return list.Choice, known
}

func (c *Controller) loadPiCommands(cache *piCommandCache, profileID, cwd string) {
	if cwd == "" || cache.loading[cwd] || c.Ctx == nil {
		return
	}
	if cache.loading == nil {
		cache.loading = map[string]bool{}
	}
	cache.loading[cwd] = true
	finish := func(choices []model.ComposerChoice, err error) {
		c.Dispatch(func() {
			delete(cache.loading, cwd)
			keep := claudeCommandsKept
			if err != nil {
				keep = claudeCommandsFailed
				if old, ok := cache.lists[cwd]; ok && len(old.Choice) > 0 {
					choices = old.Choice
				}
			}
			c.setPiCommandsForProfile(profileID, cwd, choices, keep)
		})
	}
	if c.RemoteHost() {
		cl := c.Remote
		go func() {
			var list svcproto.HostCommands
			err := cl.Call("piCommands", cwd, &list)
			finish(list.Choices, err)
		}()
		return
	}
	s, ctx := c.piSnapshotForProfile(profileID), c.Ctx
	c.goBg(func() {
		if s.Binary == "" {
			finish(nil, context.Canceled)
			return
		}
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		choices, err := piagent.ReadCommands(ctx, s, cwd)
		finish(choices, err)
	})
}

func (c *Controller) setPiCommandsForProfile(profileID, cwd string, choices []model.ComposerChoice, keep time.Duration) {
	cache, _ := c.piCommands(profileID)
	if cache.lists == nil {
		cache.lists = map[string]ClaudeCommandList{}
	}
	cache.lists[cwd] = ClaudeCommandList{At: time.Now(), Keep: keep, Choice: choices}
	if c.CommandsChanged != nil {
		c.CommandsChanged()
	}
	uiruntime.Invalidate()
}
