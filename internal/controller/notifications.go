package controller

import (
	"crypto/sha256"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"time"

	codex "miya/internal/agent/codex/native"
	"miya/internal/chat/model"
	"miya/internal/notification"
	"miya/internal/prefs"
	svcclient "miya/internal/service/client"
	"miya/internal/uiruntime"
)

func (c *Controller) InstallNotifications() {
	set := c.SetThreads
	c.SetThreads = func(next []model.Thread) {
		previous := map[int]model.Thread{}
		for _, t := range c.Threads() {
			previous[t.ID] = t
		}
		set(next)
		c.updateForegroundPressure(next)
		for _, t := range next {
			if old, ok := previous[t.ID]; ok {
				c.RecordDesktopCompletion(old, t)
			}
			// An automation tells how its whole run ended instead; a bot-delegated
			// worker wakes its coordinator bot, which summarizes for the user.
			if old, ok := previous[t.ID]; ok && t.Automation == "" && !c.isBotDelegatedCompletion(old, t) {
				if n, yes := notification.Completion(old, t); yes {
					c.deliverNotice(n, "completion")
				} else if old.Busy && !t.Busy && t.StoppedByUser() {
					c.clearPhoneOriginatedThread(t.ID)
				}
			}
		}
	}
}

func (c *Controller) updateForegroundPressure(current []model.Thread) {
	if c.Pressure == nil {
		return
	}
	running := func(threads []model.Thread) bool {
		for _, t := range threads {
			if t.Busy && t.Automation == "" && c.DelegationParent[t.ID] == 0 {
				return true
			}
		}
		return false
	}
	foreground := running(current)
	for path, threads := range c.ProjectCache {
		if foreground {
			break
		}
		if path != c.Cwd {
			foreground = running(threads)
		}
	}
	c.Pressure.SetForeground(foreground)
}

func (c *Controller) installApprovalNotifications() {
	set := c.SetApprovals
	c.SetApprovals = func(next []codex.Approval) {
		previous := map[string]bool{}
		for _, a := range c.Approvals() {
			previous[string(a.ID)] = true
		}
		set(next)
		for _, a := range next {
			if previous[string(a.ID)] {
				continue
			}
			// A review sent its own notice when it was made.
			if _, review := reviewOfApproval(a); review {
				continue
			}
			// Claude Code's approvals and background projects' too.
			if t, ok := c.approvalThread(a); ok {
				sum := sha256.Sum256(append([]byte(a.ThreadID), a.ID...))
				n := notification.Approval(t, a)
				n.ID = fmt.Sprintf("miya-wait-%x", sum[:16])
				c.deliverNotice(n, "waiting")
			}
		}
	}
}

func (c *Controller) notePhoneOriginatedThread(id int) {
	if id == 0 {
		return
	}
	if c.phoneOriginatedThreads == nil {
		c.phoneOriginatedThreads = map[int]bool{}
	}
	c.phoneOriginatedThreads[id] = true
}

func (c *Controller) clearPhoneOriginatedThread(id int) {
	if id == 0 || c.phoneOriginatedThreads == nil {
		return
	}
	delete(c.phoneOriginatedThreads, id)
}

func (c *Controller) isPhoneOriginatedThread(id int) bool {
	return id != 0 && c.phoneOriginatedThreads[id]
}

func (c *Controller) deliverNotice(n notification.Notice, kind string) {
	if prefs.Load("notifications-"+kind) == "off" {
		return
	}
	if kind == "waiting" {
		n.Urgent = true
	}
	if id, err := strconv.Atoi(n.Thread); err == nil {
		if c.isPhoneOriginatedThread(id) {
			n.PhoneOriginated = true
			if kind == "completion" {
				c.clearPhoneOriginatedThread(id)
			}
		}
		if target := c.phoneThread(id); target.Found {
			n.ServerID, n.Agent, n.Project = target.Thread.ServerID, model.ThreadAgent(target.Thread), target.cwd
		}
	}
	// A conversation's completions learn per project; automations name their
	// own categories.
	if kind == "completion" && n.Category == "" && n.Thread != "" {
		n.Category = "completion:" + n.Project
		if n.Project != "" {
			n.Topic = filepath.Base(filepath.Clean(n.Project))
		}
	}
	n.InProject(n.Project)
	if c.Push != nil {
		c.Push.Publish(n)
		return
	}
	w := uiruntime.CurrentWindow()
	if c.HostWindow != nil {
		if host := c.HostWindow(); host != nil {
			w = host
		}
	}
	if w == nil {
		return
	}
	if c.Remote != nil && uiruntime.Idle() >= 5*time.Minute {
		return
	}
	id, _ := strconv.Atoi(n.Thread)
	if (c.WorkspaceVisible == nil || c.WorkspaceVisible()) && c.Active != nil && c.Active() == id && w.IsFocused() && !w.IsMinimized() {
		return
	}
	if uiruntime.ShowNotice == nil {
		return
	}
	err := uiruntime.ShowNotice(uiruntime.Notice{ID: n.ID, Title: tr(n.Title), Body: n.Body, Group: "miya-tasks", Data: map[string]string{"thread": n.Thread}, OnClick: func() {
		w.Restore()
		w.Show()
		w.Focus()
		w.Update(func() {
			if c.RevealWorkspace != nil {
				c.RevealWorkspace()
			}
			for _, t := range c.Threads() {
				if t.ID == id && c.SetActive != nil {
					c.SetActive(id)
					break
				}
			}
		})
	}})
	if err != nil {
		log.Printf("miya: notification: %v", err)
	}
}

func (c *Controller) StartNotificationPresence(cl *svcclient.Client) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		report := func() {
			c.Dispatch(func() {
				if c.Remote != cl {
					return
				}
				w := uiruntime.CurrentWindow()
				if w != nil && (c.WorkspaceVisible == nil || c.WorkspaceVisible()) {
					cl.Notify("notification-presence", uiruntime.Idle() < 5*time.Minute)
				}
			})
		}
		select {
		case <-c.Ctx.Done():
			return
		case <-cl.Done():
			return
		default:
		}
		report()
		for {
			select {
			case <-c.Ctx.Done():
				return
			case <-cl.Done():
				return
			case <-ticker.C:
				report()
			}
		}
	}()
	return done
}
