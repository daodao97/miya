package controller

import (
	"context"
	"time"

	piagent "miya/internal/agent/pi"
	"miya/internal/chat/model"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
)

// Pi lists the slash commands of its extensions, prompt templates and
// skills on request. Miya asks a pi started for it once per project and
// keeps the list as long as Claude Code's.

// PiCommandsFor returns pi's commands in cwd and whether they are known,
// starting to read them when they are not fresh.
func (c *Controller) PiCommandsFor(cwd string) ([]model.ComposerChoice, bool) {
	l, ok := c.Pi.cmdCache[cwd]
	if !ok || time.Since(l.At) >= l.Keep {
		c.loadPiCommands(cwd)
	}
	return l.Choice, ok
}

func (c *Controller) loadPiCommands(cwd string) {
	if cwd == "" || c.Pi.cmdLoading[cwd] || c.Ctx == nil {
		return
	}
	if c.Pi.cmdLoading == nil {
		c.Pi.cmdLoading = map[string]bool{}
	}
	c.Pi.cmdLoading[cwd] = true
	finish := func(choices []model.ComposerChoice, err error) {
		c.Dispatch(func() {
			delete(c.Pi.cmdLoading, cwd)
			keep := claudeCommandsKept
			if err != nil {
				keep = claudeCommandsFailed
				if old, ok := c.Pi.cmdCache[cwd]; ok && len(old.Choice) > 0 {
					choices = old.Choice
				}
			}
			c.setPiCommands(cwd, choices, keep)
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
	s, ctx := c.piSnapshot(), c.Ctx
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

func (c *Controller) setPiCommands(cwd string, choices []model.ComposerChoice, keep time.Duration) {
	if c.Pi.cmdCache == nil {
		c.Pi.cmdCache = map[string]ClaudeCommandList{}
	}
	c.Pi.cmdCache[cwd] = ClaudeCommandList{At: time.Now(), Keep: keep, Choice: choices}
	if c.CommandsChanged != nil {
		c.CommandsChanged()
	}
	uiruntime.Invalidate()
}
