package desktopui

import (
	"time"

	"github.com/egoist/mygo"

	agentusage "miya/internal/agent/quota"
)

const usageRotationInterval = 5 * time.Minute

func (d *DesktopUsage) updateTrayReading(now time.Time) *agentusage.Reading {
	if d.Prefs.Hidden || !d.Prefs.AgentIcon || d.Prefs.Agent != "" {
		d.rotationAgent, d.rotationAt = "", time.Time{}
		return agentusage.SelectedUsage(d.Readings, d.Prefs.Agent)
	}

	var eligible []*agentusage.Reading
	current := -1
	for _, agent := range usageAgents() {
		if r := agentusage.SelectedUsage(d.Readings, agent); r != nil {
			if agent == d.rotationAgent {
				current = len(eligible)
			}
			eligible = append(eligible, r)
		}
	}
	if len(eligible) == 0 {
		d.rotationAgent, d.rotationAt = "", time.Time{}
		return nil
	}

	switch {
	case len(eligible) == 1:
		current = 0
		d.rotationAt = time.Time{}
	case current < 0:
		current = 0
		d.rotationAt = now.Add(usageRotationInterval)
	case d.rotationAt.IsZero():
		d.rotationAt = now.Add(usageRotationInterval)
	case !now.Before(d.rotationAt):
		current = (current + 1) % len(eligible)
		d.rotationAt = now.Add(usageRotationInterval)
	}
	d.rotationAgent = eligible[current].Agent
	return eligible[current]
}

func (app *App) scheduleUsageRotation(d *DesktopUsage) {
	if d.rotationTimer != nil {
		d.rotationTimer.Stop()
		d.rotationTimer = nil
	}
	at := d.rotationAt
	if !at.IsZero() {
		d.rotationTimer = time.AfterFunc(time.Until(at), func() {
			mygo.RunOnMain(func() {
				if app.Usage == d && !d.closed && d.rotationAt == at {
					app.syncUsageTray()
				}
			})
		})
	}
}
