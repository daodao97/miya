package desktopui

import (
	"encoding/json"
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/notification"
	"miya/internal/widgets"
)

// notificationPolicyUI is the phone notification rules group in settings.
// view is nil until the background service answered; without one the group
// is not shown. start and end are the quiet hours being typed.
type notificationPolicyUI struct {
	view       *notification.PolicyView
	start, end string
	busy       bool
	err        string
	loadedAt   time.Time
}

func (app *App) notificationPolicyCall(op string, r notification.PolicyRequest) {
	p := &app.NotifPolicy
	if p.busy {
		return
	}
	p.busy = true
	c := app.C
	finish := func(raw json.RawMessage, err error) {
		p.busy, p.loadedAt = false, time.Now()
		if err != nil {
			p.err = err.Error()
			return
		}
		var v notification.PolicyView
		if json.Unmarshal(raw, &v) != nil {
			return
		}
		// A refresh keeps times being typed; a change shows what was saved.
		if p.view == nil || op != "notificationPolicy" || p.start == p.view.Quiet.Start && p.end == p.view.Quiet.End {
			p.start, p.end = v.Quiet.Start, v.Quiet.End
		}
		p.view, p.err = &v, ""
	}
	// Only the background service keeps phone notification rules.
	remote := c.State().Remote
	if remote == nil {
		p.busy = false
		p.loadedAt = time.Now()
		return
	}
	go func() {
		var out json.RawMessage
		err := remote.Call(op, r, &out)
		c.Dispatch(func() { finish(out, err) })
	}()
}

func notificationRuleLabel(r notification.Rule) string {
	switch r.Kind {
	case "completion":
		if r.Name == "" {
			return tr("Finished conversations")
		}
		return fmt.Sprintf(tr("Finished conversations in %s"), r.Name)
	case "automation":
		return fmt.Sprintf(tr("Results of automation %s"), r.Name)
	case "probe":
		return fmt.Sprintf(tr("Failing condition checks of %s"), r.Name)
	case "webhook":
		return tr("Webhooks no automation took")
	case "briefing":
		return tr("Daily briefing")
	}
	return r.Category
}

func (app *App) notificationPolicySettings() {

	p := &app.NotifPolicy
	if !p.busy && time.Since(p.loadedAt) > 10*time.Second {
		app.notificationPolicyCall("notificationPolicy", notification.PolicyRequest{})
	}
	if p.view == nil {
		return
	}
	v := *p.view
	setQuiet := func(enabled bool) {
		q := notification.QuietHours{Enabled: enabled, Start: p.start, End: p.end}
		app.notificationPolicyCall("notificationQuietHours", notification.PolicyRequest{Quiet: &q})
	}
	rows := []func(){func() {
		widgets.SettingRow(tr("Quiet hours"), tr("Phone notifications arrive as a badge only, without sound or banner."), func() {
			on := v.Quiet.Enabled
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			ui.Switch(widgets.ValueSignal(&on), "").Key("quiet").Label(tr("Quiet hours"))
			if on != v.Quiet.Enabled {
				setQuiet(on)
			}
		})
	}}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v.Quiet.Enabled {
		rows = append(rows, func() {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep p.start in a *ui.Signal and pass it
				ui.TextInput(widgets.ValueSignal(&p.start)).Placeholder("22:00").Key("quiet-start").Label(tr("Quiet hours start")).Style(s.Width(90), s.FontSize(12))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep p.end in a *ui.Signal and pass it
				ui.TextInput(widgets.ValueSignal(&p.end)).Placeholder("08:00").Key("quiet-end").Label(tr("Quiet hours end")).Style(s.Width(90), s.FontSize(12))
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				ui.Button(tr("Save")).Key("quiet-save").Disabled(p.busy).OnClick(func() {
					defer app.Bump()
					if p.start != v.Quiet.Start || p.end != v.Quiet.End {
						setQuiet(true)
					}
				})
			})
		})
	}
	for _, r := range v.Rules {
		rows = append(rows, func() {
			widgets.SettingRow(notificationRuleLabel(r), fmt.Sprintf(tr("Arrives as a badge only since %s, after you cleared it twice without opening it."), r.LearnedAt.Local().Format("01-02 15:04")), func() {
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				widgets.SmallButton(tr("Alert again"), p.busy).Key("forget-" + r.Category).OnClick(func() {
					defer app.Bump()
					app.notificationPolicyCall("notificationRuleForget", notification.PolicyRequest{Forget: r.Category})
				})
			})
		})
	}
	footnote := tr("Approvals, reviews, failures and results that need you always alert. Clear a kind of notice twice without opening it, and it arrives as a badge only; open its conversation twice, and it alerts again.")
	if p.err != "" {
		footnote += "\n" + tr(p.err)
	}
	widgets.SettingsGroup(tr("Phone notification rules"), footnote, rows...)
}
