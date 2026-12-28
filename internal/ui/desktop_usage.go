package desktopui

import (
	"context"
	"fmt"
	"log"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	agentusage "miya/internal/agent/quota"
	"miya/internal/prefs"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/textutil"
)

type UsagePreferences struct {
	Hidden, AgentIcon bool
	Agent             string
}

func LoadUsagePreferences() UsagePreferences {
	p := UsagePreferences{Hidden: prefs.Load("usageTray") == "off", AgentIcon: prefs.Load("usageTrayIcon") == "agent", Agent: prefs.Load("usageTrayAgent")}
	if !supportedUsageAgent(p.Agent) {
		p.Agent = ""
	}
	return p
}

type DesktopUsage struct {
	Readings                         []agentusage.Reading
	Prefs                            UsagePreferences
	Busy, closed                     bool
	cancel                           context.CancelFunc
	timer                            *time.Timer
	themeOff                         func()
	tray                             *mygo.Tray
	trayKey                          string
	rotationAgent                    string
	rotationAt                       time.Time
	rotationTimer                    *time.Timer
	panel                            *mygo.Window
	PanelAgent                       string
	panelHeight                      int
	targetsKey                       string
	ResetOpen, Resetting, resetRetry bool
	ResetAttempt                     *agentusage.ResetAttempt
	resetMessage                     string
	resetReading                     agentusage.Reading
}

func (app *App) EnsureUsage() *DesktopUsage {
	if app.Usage == nil {
		app.Usage = &DesktopUsage{Prefs: LoadUsagePreferences()}
	}
	return app.Usage
}

func (app *App) startUsage() {
	d := app.EnsureUsage()
	d.themeOff = mygo.Theme.OnUpdated(app.invalidateUsageViews)
	app.syncUsageTray()
	app.refreshUsage()
	app.preloadUsageStats()
}

func (app *App) stopUsage() {
	app.account.stopLogins()
	d := app.Usage
	if d == nil || d.closed {
		return
	}
	d.closed = true
	app.closeUsagePanel()
	if d.cancel != nil {
		d.cancel()
	}
	if d.timer != nil {
		d.timer.Stop()
	}
	if d.rotationTimer != nil {
		d.rotationTimer.Stop()
	}
	if d.themeOff != nil {
		d.themeOff()
	}
	if d.tray != nil {
		d.tray.Destroy()
		d.tray = nil
	}
}

func (app *App) refreshUsage() {
	d := app.EnsureUsage()
	if d.Busy || d.closed {
		return
	}
	if d.timer != nil {
		d.timer.Stop()
	}
	d.Busy = true
	app.invalidateUsageViews()
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	var cl *svcclient.Client
	var enabledAgents []string
	var targets []agentusage.Target
	if app.C != nil && app.C.RemoteHost() {
		cl = app.C.State().Remote
	} else if app.C != nil {
		enabledAgents = app.C.EnabledAgents()
		targets = usageTargetsFromProfiles(app.C.ProfileViews())
	}
	d.targetsKey = usageTargetsKey(targets)
	go func() {
		defer cancel()
		var readings []agentusage.Reading
		if cl != nil {
			if err := cl.Call("host", svcproto.HostRequest{Action: "usage", IncludeUsageAccount: true}, &readings); err != nil {
				readings = nil
				for _, p := range agentmeta.Usage() {
					readings = append(readings, agentusage.Reading{Agent: p.UsageID, Error: err.Error()})
				}
			}
		} else {
			readings = quotaService().ReadTargets(ctx, targets, true, enabledAgents)
		}
		// The tray also runs while the main window is hidden or closed.
		mygo.RunOnMain(func() {
			if d.closed {
				return
			}
			d.Busy, d.cancel, d.Readings = false, nil, readings
			app.syncUsageTray()
			app.invalidateUsageViews()
			d.timer = time.AfterFunc(3*time.Minute, func() { mygo.RunOnMain(app.refreshUsage) })
		})
	}()
}

func usageTargetsFromProfiles(views []profile.View) []agentusage.Target {
	if len(views) == 0 {
		return nil
	}
	ordered := slices.Clone(views)
	sortProfileViews(ordered)
	var targets []agentusage.Target
	for _, v := range ordered {
		if v.Archived || !v.Enabled || v.AuthMode != profile.AuthNative {
			continue
		}
		if agentmeta.For(v.Agent).UsageID == "" {
			continue
		}
		home := strings.TrimSpace(v.EffectiveConfigDir)
		t := agentusage.Target{
			Agent:       v.Agent,
			ProfileID:   v.ID,
			ProfileName: textutil.FirstNonEmpty(v.Name, v.ID),
			Home:        home,
			Legacy:      v.Legacy,
		}
		targets = append(targets, t)
	}
	return targets
}

func usageTargetsKey(targets []agentusage.Target) string {
	var b strings.Builder
	for _, t := range targets {
		b.WriteString(t.Agent)
		b.WriteByte('\x00')
		b.WriteString(t.ProfileID)
		b.WriteByte('\x00')
		b.WriteString(t.Home)
		b.WriteByte('\n')
	}
	return b.String()
}

func usageTrayTip(r *agentusage.Reading) string {
	if r == nil {
		return tr("Miya · No usage data\nClick to view")
	}
	header := "Miya · " + agentusage.AgentName(r.Agent)
	if name := strings.TrimSpace(r.ProfileName); name != "" && !strings.EqualFold(name, agentusage.AgentName(r.Agent)) {
		header += " · " + name
	}
	lines := []string{header}
	for _, w := range r.Windows {
		text := fmt.Sprintf(tr("%s · %d%% remaining"), agentusage.WindowLabel(w.Name), agentusage.RemainingUsage(w.Used))
		if w.Reset != "" {
			text += " · " + w.Reset + tr(" reset")
		}
		lines = append(lines, text)
	}
	if r.Resets != nil && r.Resets.AvailableCount > 0 {
		lines = append(lines, fmt.Sprintf(tr("%d reset cards"), r.Resets.AvailableCount))
	}
	if !r.At.IsZero() {
		lines = append(lines, r.At.Local().Format("15:04")+tr(" updated"))
	}
	return strings.Join(lines, "\n")
}

func (app *App) syncUsageTray() {
	d := app.Usage
	if d == nil || d.closed || !mygo.App.IsReady() {
		return
	}
	previousRotation := d.rotationAt
	r := d.updateTrayReading(time.Now())
	if d.rotationAt != previousRotation {
		app.scheduleUsageRotation(d)
	}
	if d.Prefs.Hidden {
		app.closeUsagePanel()
		if d.tray != nil {
			d.tray.Destroy()
			d.tray = nil
		}
		d.trayKey = ""
		return
	}
	agent := ""
	if d.Prefs.AgentIcon {
		agent = d.Prefs.Agent
		if agent == "" && r != nil {
			agent = r.Agent
		}
	}
	tip, title := usageTrayTip(r), agentusage.TrayTitle(r)
	key := agent + "\x00" + title + "\x00" + tip + "\x00" + tr("Usage")
	if d.tray != nil && d.trayKey == key {
		return
	}
	png := UsageTrayIconFor(agent)
	if d.tray == nil {
		tray, err := mygo.NewTray(mygo.TrayOptions{ID: "miya.usage", Icon: png, IconIsTemplate: true, Title: title, ToolTip: tip})
		if err != nil {
			log.Printf("miya: tray: %v", err)
			return
		}
		d.tray = tray

		if runtime.GOOS == "linux" {
			tray.SetMenu(app.usageTrayMenu())
		} else {
			tray.OnClick(app.toggleUsagePanel)
			tray.OnRightClick(func() {
				menu := app.usageTrayMenu()
				app.closeUsagePanel()
				tray.SetMenu(menu)
				defer tray.SetMenu(nil)
				tray.PopUpMenu()
			})
		}
	} else {
		_ = d.tray.SetIcon(png, true)
		d.tray.SetTitle(title)
		d.tray.SetToolTip(tip)
		if runtime.GOOS == "linux" {
			d.tray.SetMenu(app.usageTrayMenu())
		}
	}
	d.trayKey = key
}

func (app *App) showMainWindow() {
	if app.openWindow != nil {
		app.openWindow()
	}
	if w := mainWindow(); w != nil && !w.IsDestroyed() {
		w.Show()
		w.Focus()
		w.Invalidate()
		mygo.App.Focus()
	}
}

func (app *App) openAccountSettingsFromPanel() {
	app.closeUsagePanel()
	if !app.openSettings(AccountSettingsTab) {
		app.showMainWindow()
	}
}

func (app *App) usageTrayMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: tr("Usage"), Click: func(*mygo.MenuItem, *mygo.Window) { app.toggleUsagePanel() }},
		{Label: tr("Open Miya"), Click: func(*mygo.MenuItem, *mygo.Window) { app.closeUsagePanel(); app.showMainWindow() }},
		{Label: tr("Account"), Click: func(*mygo.MenuItem, *mygo.Window) { app.openAccountSettingsFromPanel() }},
		mygo.Separator(),
		{Label: tr("Quit Miya"), Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	})
}

func usageAgents() []string {
	var out []string
	for _, d := range agentmeta.Usage() {
		out = append(out, d.UsageID)
	}
	return out
}
func supportedUsageAgent(id string) bool {
	for _, candidate := range usageAgents() {
		if candidate == id {
			return true
		}
	}
	return false
}
