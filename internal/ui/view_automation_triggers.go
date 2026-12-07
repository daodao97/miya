package desktopui

import (
	"encoding/json"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/automation"
	"miya/internal/widgets"
)

// wakeLogShown is how many of an automation's wakes the detail page lists.
const wakeLogShown = 10

// nextRunText says when an automation next runs: its next scheduled time,
// or that its triggers wake it.
func nextRunText(v automation.View) string {
	switch {
	case !v.Enabled:
		return tr("Paused")
	case v.Schedule == "":
		return tr("Waiting for a trigger")
	}
	return automation.FormatTime(v.Next)
}

func triggerIcon(t automation.Trigger) string {
	switch t.Kind {
	case automation.TriggerCondition:
		if t.Condition != nil && t.Condition.Recipe != "" {
			return "bulb"
		}
		return "terminal-2"
	case automation.TriggerIngress:
		return "globe"
	case automation.TriggerFile:
		return "file"
	case automation.TriggerAfter:
		return "arrow-right"
	case automation.TriggerSystem:
		return "device-desktop"
	}
	return "bulb"
}

// triggerState says what a trigger last saw.
func triggerState(t automation.Trigger, st automation.TriggerState, ok bool) string {
	switch {
	case t.Disabled:
		return tr("Off")
	case !ok:
		return tr("Not checked yet")
	case st.Error != "":
		text := tr("Check failed: ") + st.Error
		if st.Errors > 1 {
			text += " · " + fmt.Sprintf(tr("%d in a row"), st.Errors)
		}
		if st.LastSuccess.IsZero() {
			return text + " · " + tr("Never succeeded")
		}
		return text + " · " + tr("Last succeeded ") + automation.FormatTime(st.LastSuccess)
	case t.Kind != automation.TriggerCondition:
		return tr("Watching")
	}
	text := st.Value
	if text == "" && t.Condition != nil && t.Condition.When == automation.WhenLine {
		// A command that keeps running and has printed nothing yet.
		text = tr("Listening")
	}
	if !st.LastProbe.IsZero() {
		text += " · " + automation.FormatTime(st.LastProbe)
	}
	if st.Fired {
		text += " · " + tr("Woke it; waits to recover")
	}
	return text
}

// triggersView lists how an automation wakes besides its schedule, with
// what each trigger saw, a switch for each, and the latest wakes.
func (app *App) triggersView(v automation.View) {
	app.automationReviews(v)
	if !v.Stalled.IsZero() {
		ui.Row().Key("stalled").Style(s.Width(s.Fill), s.Gap(8), s.Padding(10, 12, 10, 12), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(10), s.Align(s.Center)).Children(func() {
			widgets.Icon("player-pause", 14, widgets.Muted)
			ui.Text(tr("Stalled since ")+automation.FormatTime(v.Stalled)+" · "+tr("Triggered runs wait until you edit it or run it now.")).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0))
		})
	}
	if len(v.Triggers) > 0 || v.Policy.Gate != nil {
		ui.Column().Key("triggers").Style(s.Width(s.Fill), s.Gap(10), s.Padding(16), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(12)).Children(func() {
			ui.Text(tr("Triggers")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
			for i, _ := range v.Triggers {
				// TODO(mygo 1.0): triggerRow no longer takes a context: give the key to the element it makes with .Key
				app.triggerRow(v, i)
			}
			if g := v.Policy.Gate; g != nil {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					widgets.Icon("shield-check", 14, widgets.Muted)
					ui.Text(tr("Runs only ") + automation.DescribeTrigger(automation.Trigger{Kind: automation.TriggerCondition, Condition: g}, nil)).Style(s.FontSize(13))
				})
			}
			ui.Text(automation.PolicyText(v.Policy)).Style(s.FontSize(12), s.TextColor(widgets.Muted))
		})
	}
	if len(v.Wakes) == 0 {
		return
	}
	ui.Text(tr("Recent wakes")).Key("wakes-title").Style(s.FontWeight(600), s.Margin(8, 0, 0, 0))
	ui.Column().Key("wakes").Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		shown := 0
		for i := len(v.Wakes) - 1; i >= 0 && shown < wakeLogShown; i-- {
			w := v.Wakes[i]
			shown++
			ui.Row().Key(i).Style(s.Width(s.Fill), s.Gap(10), s.Padding(6, 4, 6, 4), s.Align(s.Center)).Children(func() {
				ui.Text(automation.FormatTime(w.At)).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.Width(120), s.NoShrink(true), s.SingleLine(true))
				ui.Text(automation.SourceLabel(w.Source)).Style(s.FontSize(12), s.Width(110), s.NoShrink(true), s.SingleLine(true), s.Ellipsis("…"))
				ui.Text(w.Reason).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				outcome := automation.OutcomeLabel(w.Outcome)
				if w.Detail != "" {
					outcome += " · " + w.Detail
				}
				color := widgets.Muted
				if w.Outcome == automation.WakeStarted {
					color = widgets.Ink
				}
				ui.Text(outcome).Style(s.FontSize(12), s.TextColor(color), s.Width(220), s.NoShrink(true), s.SingleLine(true), s.Ellipsis("…"))
			})
		}
	})
}

func (app *App) triggerRow(v automation.View, i int) {
	t := v.Triggers[i]
	st, ok := v.TriggerStates[t.ID]
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			widgets.Icon(triggerIcon(t), 14, widgets.Muted)
			text := v.TriggerTexts[t.ID]
			if text == "" {
				text = automation.DescribeTrigger(t, nil)
			}
			ui.Text(text).Style(s.FontSize(13), s.FontWeight(500), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
			on := !t.Disabled
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			ui.Switch(widgets.ValueSignal(&on), "").Key("on").Style(s.NoShrink(true)).OnChange(func() {
				next := v.Automation
				next.Triggers = append([]automation.Trigger(nil), v.Triggers...)
				next.Triggers[i].Disabled = !on
				app.autoCall("automationSave", automation.Request{Automation: &next}, func(_ json.RawMessage, err error) {
					if err != nil {
						app.Autos.err = err.Error()
					}
					app.loadAutomations()
				})
			})
		})
		state := triggerState(t, st, ok)
		if t.Kind == automation.TriggerIngress && !t.Disabled {
			state = tr("Uses the shared Miya webhook")
		}
		ui.Text(state).Style(s.FontSize(12), s.TextColor(widgets.Muted))
		if t.Kind != automation.TriggerIngress || t.Disabled {
			return
		}

		if v.WakeCommand != "" {
			ui.Text(v.WakeCommand+" [-data text|@file|-]").Style(s.FontSize(12), s.Font(widgets.MonoFont)).Selectable()
		}
		if url := v.WakeURLs[t.ID]; url != "" {
			ui.Textf("curl -X POST -H 'Authorization: Bearer %s' --data @payload.json %s", t.Token, url).Style(s.FontSize(12), s.Font(widgets.MonoFont)).Selectable()
		}
	})
}

// draftScheduleRow is a draft's schedule, with its next times.
func (app *App) draftScheduleRow(d *automation.View) {
	app.draftRow("schedule", "clock", tr("Schedule"), d.Schedule, d.TimeMissing, func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if d.TimeMissing {
					ui.Text(tr("No time specified. Using ") + automation.DescribeCron(d.Schedule)).Style(s.TextColor(autoWarn))
				} else {
					ui.Text(automation.DescribeCron(d.Schedule)).Style(s.FontWeight(500))
				}
				codeChip(d.Schedule)
			})
			ui.Row().Style(s.Gap(6)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for i, t := range d.Upcoming {
					chip := ui.Textf(tr("%d/%d %s %s"), t.Month(), t.Day(), tr(automation.WeekdayNames[t.Weekday()]), t.Format("15:04")).Key(i).
						Style(s.FontSize(12), s.Padding(1, 8, 1, 8), s.Radius(6), s.Background(widgets.Subtle), s.TextColor(widgets.Muted))
					if i == 0 {
						// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
						chip.Style(s.TextColor(widgets.Ink))
					}
				}
			})
		})
	})
}

// recipeSummary says when a recipe wakes an automation and what it takes.
func recipeSummary(r automation.Recipe) string {
	text := r.Description
	if r.Text != "" {
		text = tr(r.Text)
	}
	var names []string
	for _, p := range r.Params {
		names = append(names, p.Name)
	}
	if len(names) == 0 {
		return text
	}
	if text != "" {
		text += " · "
	}
	return text + strings.Join(names, ", ")
}

// recipesView lists the ready-made triggers a request can ask for, where to
// put more of them, and the recipe files that cannot be used.
func (app *App) recipesView() {
	a := &app.Autos
	ui.Column().Key("recipes").Style(s.Width(s.Fill), s.Gap(8), s.Padding(14, 16, 14, 16), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(12)).Children(func() {
		ui.Text(tr("Triggers you can ask for")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, r := range a.recipes {
			ui.Row().Key("recipe:"+r.Name).Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
				widgets.Icon("bulb", 14, widgets.Muted)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(r.Name).Style(s.FontSize(13), s.FontWeight(500), s.Font(widgets.MonoFont))
						if !r.Bundled {
							ui.Text(tr("Added by you")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
						}
					})
					if text := recipeSummary(r); text != "" {
						ui.Text(text).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.LineHeight(1.5))
					}
				})
			})
		}
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, p := range a.recipeProblems {
			ui.Text(tr("Cannot be used: ")+p).Key(i).Style(s.FontSize(12), s.TextColor(autoWarn), s.LineHeight(1.5)).Selectable()
		}
		ui.Text(tr("Mention one in your request. To add a kind of trigger, put a .json file in ")+automation.RecipeDir()).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.LineHeight(1.5)).Selectable()
	})
}

// trialText says what the test run of a drafted condition found.
func trialText(t automation.Trial) string {
	text := tr("Test run: not met right now")
	switch {
	case t.When == automation.WhenLine:
		text = tr("Test run: the command stays running")
	case t.When == automation.WhenChanged:
		text = tr("Test run: the command runs")
	case t.Met:
		text = tr("Test run: met right now")
	}
	if t.Value != "" {
		text += " · " + t.Value
	}
	return text
}

// draftTriggersRow shows what else wakes a drafted automation. Changing it
// means rewording the request and drafting again.
func draftTriggersRow(d *automation.View) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Padding(12, 16, 12, 16), s.Align(s.Start)).Children(func() {
		widgets.Icon("bulb", 14, widgets.Muted)
		ui.Text(tr("Wakes")).Style(s.FontSize(13), s.TextColor(widgets.Muted), s.Width(110), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, t := range d.Triggers {
				ui.Row().Key(i).Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					widgets.Icon(triggerIcon(t), 12, widgets.Muted)
					ui.Text(automation.DescribeTrigger(t, nil)).Style(s.FontWeight(500))
				})
				if trial, ok := d.Trials[t.ID]; ok {
					ui.Text(trialText(trial)).Key("trial:"+t.ID).Style(s.FontSize(12), s.TextColor(widgets.Muted))
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if g := d.Policy.Gate; g != nil {
				ui.Text(tr("Runs only ") + automation.DescribeTrigger(automation.Trigger{Kind: automation.TriggerCondition, Condition: g}, nil)).Style(s.FontWeight(500))
				if trial, ok := d.Trials[automation.GateTrial]; ok {
					ui.Text(trialText(trial)).Key("trial:gate").Style(s.FontSize(12), s.TextColor(widgets.Muted))
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.HasTrigger(automation.TriggerIngress) || d.HasTrigger(automation.TriggerFile) {
				ui.Text(tr("Can be woken from outside Miya; what comes with a wake reaches the agent as data. Consider running it in a separate worktree.")).Style(s.FontSize(12), s.TextColor(autoWarn))
			}
		})
	})
}
