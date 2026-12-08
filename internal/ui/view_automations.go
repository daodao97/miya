package desktopui

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/async"
	"miya/internal/automation"
	"miya/internal/chat/model"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// automationsUI is the Automations page's state; the automations live in
// the service, which the page asks through automationCall.
type automationsUI struct {
	Page     string // "", "detail" or "form"
	Detail   string // the automation the detail page shows
	list     []automation.View
	loaded   bool
	loading  bool
	loadedAt time.Time
	err      string
	// confirmDelete is the automation whose delete button was pressed once.
	confirmDelete string
	// briefing is the daily briefing's setting and briefingTime the time
	// being typed.
	briefing     *automation.BriefingView
	briefingTime string
	// openReports flips a run\'s result open or shut, by its start.
	openReports map[int64]bool

	// The form: what the person wrote, where it runs, and what the agent
	// made of it.
	editID      string
	Request     string
	project     string
	Agent       string
	projectOpen bool
	enable      bool
	Draft       *automation.View
	Drafting    bool
	DraftErr    string
	gen         int
	Saving      bool
	editing     string
	editText    string
	editErr     string

	// recipes are the ready-made triggers a request can ask for, and
	// recipeProblems the recipe files that cannot be used; read when the
	// form opens.
	recipes        []automation.Recipe
	recipeProblems []string
}

var autoOK = style.Hex("#15803d")

var autoBad = style.Hex("#dc2626")

var autoRun = style.Hex("#2563eb")

var autoWarn = style.Hex("#b45309")

var autoOKBg = style.RGBA(21, 128, 61, 0.1)

var autoBadBg = style.RGBA(220, 38, 38, 0.1)

var autoRunBg = style.RGBA(37, 99, 235, 0.1)

var autoWarnBg = style.RGBA(217, 119, 6, 0.12)

var autoGrayBg = style.RGBA(120, 120, 128, 0.12)

// agentTint is the color an agent's adapter gives its icon.
func agentTint(agent string) style.Color {
	if spec := widgets.AgentSpec(agent); spec.Color != "" {
		return style.Hex(spec.Color)
	}
	return style.Hex("#7c6cf6")
}

// autoCall runs an automation operation and then done on the main thread,
// never making the window wait.
func (app *App) autoCall(op string, r automation.Request, done func(json.RawMessage, error)) {
	c := app.C
	complete := func(raw json.RawMessage, err error) {
		done(raw, err)
		app.Bump()
	}
	if c.State().Remote != nil {
		go func() {
			var out json.RawMessage
			err := c.State().Remote.Call(op, r, &out)
			c.Dispatch(func() { complete(out, err) })
		}()
		return
	}
	finish := func(res any, err error) {
		var raw json.RawMessage
		if err == nil && res != nil {
			raw, _ = json.Marshal(res)
		}
		complete(raw, err)
	}
	res, err := c.AutomationOp(op, r)
	if d, ok := res.(async.Reply); ok && err == nil {
		go func() {
			v, err := d()
			c.Dispatch(func() { finish(v, err) })
		}()
		return
	}
	finish(res, err)
}

func (app *App) ShowAutomations() {
	defer app.Bump()
	app.Section = "Automations"
	app.Autos.Page = ""
	app.Autos.loadedAt = time.Time{}
}

func (app *App) loadAutomations() {
	a := &app.Autos
	if a.loading {
		return
	}
	a.loading = true
	app.autoCall("automationList", automation.Request{}, func(raw json.RawMessage, err error) {
		a.loading, a.loadedAt = false, time.Now()
		if err != nil {
			a.err = err.Error()
			return
		}
		var list []automation.View
		_ = json.Unmarshal(raw, &list)
		a.list, a.loaded, a.err = list, true, ""
	})
	if a.briefing == nil {
		app.briefingCall("", "")
	}
}

// briefingCall reads the daily briefing's setting, or with action set
// changes it to at.
func (app *App) briefingCall(action, at string) {
	a := &app.Autos
	app.autoCall("automationBriefing", automation.Request{Action: action, Data: at}, func(raw json.RawMessage, err error) {
		if err != nil {
			a.err = err.Error()
			return
		}
		var v automation.BriefingView
		if json.Unmarshal(raw, &v) == nil {
			a.briefing, a.briefingTime = &v, v.Time
		}
	})
}

func (app *App) automationsView() {
	a := &app.Autos
	if !a.loading && time.Since(a.loadedAt) > 5*time.Second {
		app.loadAutomations()
	}
	// The list, an automation and the form cross to one another, keyed by
	// the page and the automation it shows.
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Key("automations-page:"+a.Page+":"+a.Detail).Style(style.Width(style.Fill), style.MaxWidth(880), style.AlignSelf(style.Center), style.Gap(18)).Style(widgets.CrossFade).Children(func() {
		switch a.Page {
		case "form":
			app.automationForm()
		case "detail":
			app.automationDetail()
		default:
			app.automationList()
		}
	})
}

func autoTile(agent string, size float32) {
	// TODO(mygo 1.0): .Background(agentTint(agent)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(size*0.28), style.Background(agentTint(agent)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		widgets.Icon("clock", size*0.46, style.Hex("#ffffff"))
	})
}

// runBadge says how a run went, or that it runs.
func runBadge(run automation.Run, has, running bool) {
	label, fg, bg := tr("Not run yet"), widgets.Muted, autoGrayBg
	switch {
	case running:
		label, fg, bg = fmt.Sprintf(tr("Running · Turn %d/%d"), max(run.Round, 1), max(run.Rounds, 1)), autoRun, autoRunBg
	case !has:
	case run.Result == automation.Passed:
		label, fg, bg = tr("Passed"), autoOK, autoOKBg
		if run.Rounds > 1 {
			label += fmt.Sprintf(tr(" · Turn %d"), run.Round)
		}
	case run.Result == automation.Failed:
		label, fg, bg = tr("Failed"), autoBad, autoBadBg
		if run.Rounds > 1 {
			label += fmt.Sprintf(tr(" · %d/%d turns"), run.Round, run.Rounds)
		}
	default:
		label = automation.ResultLabel(run.Result)
	}
	ui.Row().Style(style.Height(22), style.Padding(0, 9, 0, 9), style.Gap(5), style.Radius(11), style.Align(style.Center), style.AlignSelf(style.Start), style.Background(bg)).Children(func() {
		if running {
			ui.Spinner().Style(style.FontSize(10))
		}
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true))
	})
}

func automationSubline(v automation.View) string {
	parts := []string{filepath.Base(v.Project), model.AgentName(v.Agent)}
	if v.Check != "" {
		parts = append(parts, tr("Completion criteria ")+v.Check)
	} else {
		parts = append(parts, tr("Single turn"))
	}
	return strings.Join(parts, " · ")
}

func (app *App) automationList() {

	a := &app.Autos
	ui.Row().Style(style.Width(style.Fill), style.Align(style.End), style.Gap(16)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
			ui.Text(tr("Automations")).Style(style.FontSize(28), style.FontWeight(600))
			ui.Text(tr("Start a new conversation in the project on schedule, then send the result to your phone.")).Style(style.TextColor(widgets.Muted), style.LineHeight(1.5))
		})
		ui.Row().Style(style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			webhook := widgets.Quiet().Key("webhook").Style(style.Height(32)).Style(style.PaddingX(12)).Style(style.Gap(6)).Style(style.BorderWidth(1), style.BorderColor(widgets.Line)).Label(tr("Webhook")).Tooltip(widgets.WebhookHelp())
			webhook.Children(func() {
				widgets.Icon("webhook", 15, widgets.Muted)
				ui.Text(tr("Webhook")).Style(style.FontSize(12))
			})
			webhook.OnClick(func() {
				defer app.Bump()
				app.ShowWebhookSettings()
			})
			ui.PrimaryButton(tr("New")).Key("new").OnClick(func() {
				defer app.Bump()
				app.OpenAutomationForm(nil)
			})
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.err != "" {
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		ui.Text(a.err).Key("error").Style(style.FontSize(12), style.TextColor(widgets.Failed)).Style(widgets.Reveal)
	}
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case !a.loaded:
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Spinner().Style(style.FontSize(12))
			ui.Text(tr("Loading…")).Style(style.TextColor(widgets.Muted))
		})
	case len(a.list) == 0:
		ui.Column().Style(style.Width(style.Fill), style.Padding(48, 28), style.Gap(10), style.Align(style.Center), style.Background(widgets.Side), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(16)).Children(func() {
			ui.Box().Style(style.Width(48), style.Height(48), style.Radius(14), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				widgets.Icon("clock", 22, widgets.Muted)
			})
			ui.Text(tr("No automations yet")).Style(style.FontSize(15), style.FontWeight(600), style.Margin(4, 0, 0, 0))
			ui.Text(tr("Click New to describe a task, or ask an agent to create one in any conversation.")).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.TextAlign(style.Center))
		})
	default:
		// TODO(mygo 1.0): automationAttention no longer takes a context: give the key to the element it makes with .Key
		app.automationAttention(a.list)
		// TODO(mygo 1.0): automationOverview no longer takes a context: give the key to the element it makes with .Key
		automationOverview(a.list)
		// TODO(mygo 1.0): briefingSetting no longer takes a context: give the key to the element it makes with .Key
		app.briefingSetting()
		ui.Column().Style(style.Width(style.Fill), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(14), style.Overflow(style.Clip)).Children(func() {
			// Each automation, with the line above it, is a row keyed by
			// its id: those added grow in, those deleted collapse, and the
			// rest slide.
			for i, v := range a.list {
				ui.Column().Key("automation:" + v.ID).Style(style.Width(style.Fill)).Style(widgets.RowMotion).Children(func() {
					if i > 0 {
						ui.Box().Key("sep").Style(style.Width(style.Fill), style.Padding(0, 0, 0, 68)).Children(func() {
							ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(widgets.Line))
						})
					}
					// TODO(mygo 1.0): automationRow no longer takes a context: give the key to the element it makes with .Key
					app.automationRow(v)
				})
			}
		})
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Padding(12, 14), style.Background(widgets.Bubble), style.Radius(12), style.Align(style.Start)).Children(func() {
		widgets.Icon("message-circle", 15, widgets.Muted).Style(style.Margin(1, 0, 0, 0))
		ui.Text(tr("Describe a recurring task in any conversation. It appears here after confirmation. Enabled automations keep running when the window is closed.")).
			Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.LineHeight(1.6), style.TextColor(widgets.Muted))
	})
}

// automationOverview sums the list up: how many are on, how many run now,
// and when the next one starts.
func automationOverview(list []automation.View) {
	enabled, running := 0, 0
	var next time.Time
	for _, v := range list {
		if v.Running {
			running++
		}
		if !v.Enabled {
			continue
		}
		enabled++
		if !v.Next.IsZero() && (next.IsZero() || v.Next.Before(next)) {
			next = v.Next
		}
	}
	nextText := "—"
	if !next.IsZero() {
		nextText = automation.FormatTime(next)
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
		// TODO(mygo 1.0): overviewTile no longer takes a context: give the key to the element it makes with .Key
		overviewTile(tr("Enabled"), fmt.Sprintf("%d / %d", enabled, len(list)), widgets.Ink, 0)
		runningColor := widgets.Muted
		if running > 0 {
			runningColor = autoRun
		}
		// TODO(mygo 1.0): overviewTile no longer takes a context: give the key to the element it makes with .Key
		overviewTile(tr("Running"), strconv.Itoa(running), runningColor, 0)
		// TODO(mygo 1.0): overviewTile no longer takes a context: give the key to the element it makes with .Key
		overviewTile(tr("Next run"), nextText, widgets.Ink, 1.6)
	})
}

func overviewTile(label, value string, color style.Color, grow float32) {
	tile := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4), style.Padding(12, 14), style.Background(widgets.Side), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(12))
	if grow > 0 {
		// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
		tile.Style(style.Grow(grow))
	}
	tile.Children(func() {
		ui.Text(label).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true))
		ui.Text(value).Style(style.FontSize(18), style.FontWeight(600), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"))
	})
}

func (app *App) automationRow(v automation.View) {

	a := &app.Autos
	last, has := widgets.LastAutomationRun(v)
	ui.Row().Style(style.Width(style.Fill), style.Gap(14), style.Padding(14, 16), style.Align(style.Center)).Children(func() {
		tile := ui.Box().Key("tile").Style(style.NoShrink(true))
		if !v.Enabled {
			// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
			tile.Style(ui.LiveOpacity(0.45))
		}
		tile.Children(func() { autoTile(v.Agent, 38) })
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		open := widgets.Quiet().Key("open").Style(style.Grow(1)).Style(style.MinWidth(0)).Style(style.Height(0)).Style(style.MinHeight(40)).Style(style.Padding(0)).Style(style.Direction(style.Vertical)).Style(style.Align(style.Start)).Style(style.Justify(style.Center)).Style(style.Gap(3), style.Background(style.Transparent)).Label(v.Name)
		open.Children(func() {
			name := ui.Text(v.Name).Style(style.FontSize(14), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
			if !v.Enabled {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				name.Style(style.TextColor(widgets.Muted))
			}
			ui.Text(automationSubline(v)).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
		})
		open.OnClick(func() {
			defer app.Bump()
			a.Page, a.Detail, a.confirmDelete = "detail", v.ID, ""
		})
		ui.Column().Style(style.Width(170), style.NoShrink(true), style.Gap(3)).Children(func() {
			ui.Row().Style(style.MinWidth(0), style.Gap(5), style.Align(style.Center)).Children(func() {
				widgets.Icon("clock", 12, widgets.Muted)
				ui.Text(v.ScheduleText).Style(style.FontSize(12), style.FontWeight(500), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			})
			next := nextRunText(v)
			if v.Enabled && v.Schedule != "" {
				next = tr("Next ") + next
			}
			ui.Text(next).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true))
		})
		ui.Column().Style(style.Width(132), style.NoShrink(true)).Children(func() {
			if v.Running {
				last, has = v.Runs[len(v.Runs)-1], true
			}
			runBadge(last, has, v.Running)
		})
		on := v.Enabled
		// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
		// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		ui.Switch(widgets.ValueSignal(&on), "").Key("on").Style(style.NoShrink(true)).OnChange(func() {
			app.toggleAutomation(v.ID, on)
		})
		ui.Row().Style(style.Width(64), style.NoShrink(true), style.Justify(style.End), style.Gap(2)).Children(func() {
			widgets.ToolButton("player-play", tr("Run now")).Key("run").OnClick(func() {
				defer app.Bump()
				if !v.Running {
					app.runAutomationNow(v.ID)
				}
			})
			widgets.ToolButton("message-circle", tr("Open last conversation")).Key("last").OnClick(func() {
				defer app.Bump()
				if has && last.Thread != 0 {
					app.openAutomationThread(v.Project, last.Thread)
				}
			})
		})
	})
}

func (app *App) toggleAutomation(id string, on bool) {
	a := &app.Autos
	for i := range a.list {
		if a.list[i].ID == id {
			a.list[i].Enabled = on
		}
	}
	app.autoCall("automationToggle", automation.Request{ID: id, Enabled: on}, func(_ json.RawMessage, err error) {
		if err != nil {
			a.err = err.Error()
		}
		app.loadAutomations()
	})
}

func (app *App) runAutomationNow(id string) {
	a := &app.Autos
	app.autoCall("automationRunNow", automation.Request{ID: id}, func(_ json.RawMessage, err error) {
		if err != nil {
			a.err = err.Error()
		}
		app.loadAutomations()
	})
}

// openAutomationThread opens a run's conversation, in its project.
func (app *App) openAutomationThread(project string, id int) {
	c := app.C
	if project != "" && project != c.State().Cwd {
		if err := c.ChangeWorkspace(project); err != nil {
			app.Autos.err = err.Error()
			return
		}
	}
	if t := c.ThreadWithID(id); t.ID != 0 {
		c.SelectThread(t)
	} else {
		c.State().SetActive(id)
	}
	app.Section = ""
}

func backLink(label string, action func()) {

	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
	b := widgets.Quiet().Key("back").Style(style.AlignSelf(style.Start)).Style(style.PaddingX(6)).Style(style.Gap(4)).Label(label)
	b.Children(func() {
		widgets.Icon("arrow-left", 14, widgets.Muted)
		ui.Text(label).Style(style.TextColor(widgets.Muted))
	})
	b.OnClick(action)
}

func (app *App) automationDetail() {

	a := &app.Autos
	var v automation.View
	found := false
	for _, x := range a.list {
		if x.ID == a.Detail {
			v, found = x, true
		}
	}
	backLink("Automations", func() { a.Page = ""; app.Bump() })
	if !found && a.loaded {
		a.Page = ""
		return
	}
	if !found {
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(14), style.Align(style.Center)).Children(func() {
		autoTile(v.Agent, 48)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(v.Name).Style(style.FontSize(24), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
			ui.Text(filepath.Base(v.Project)+" · "+model.AgentName(v.Agent)+" · "+v.ScheduleText).Style(style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
		})
		on := v.Enabled
		// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
		// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		ui.Switch(widgets.ValueSignal(&on), "").Key("on").Style(style.NoShrink(true)).OnChange(func() {
			app.toggleAutomation(v.ID, on)
		})
		ui.Button(tr("Edit")).Key("edit").OnClick(func() {
			defer app.Bump()
			app.OpenAutomationForm(&v)
		})
		ui.PrimaryButton(tr("Run now")).Key("run").Disabled(v.Running).OnClick(func() {
			defer app.Bump()
			app.runAutomationNow(v.ID)
		})
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.confirmDelete == v.ID {
			ui.Button(tr("Confirm deletion")).Key("delete-confirm").OnClick(func() {
				defer app.Bump()
				app.deleteAutomation(v.ID)
			})
		} else {
			widgets.ToolButton("trash-2", tr("Delete")).Key("delete").OnClick(func() { a.confirmDelete = v.ID; app.Bump() })
		}
	})
	passed, total, rounds := 0, 0, 0
	for _, r := range v.Runs {
		if r.Result == automation.Skipped || r.Result == automation.Running {
			continue
		}
		total++
		rounds += max(r.Round, 1)
		if r.Result == automation.Passed {
			passed++
		}
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
		stat(tr("Next run"), nextRunText(v))
		if total > 0 {
			stat(fmt.Sprintf(tr("Last %d runs"), total), fmt.Sprintf(tr("%d passed"), passed))
			stat(tr("Average"), fmt.Sprintf(tr("%.1f turns"), float64(rounds)/float64(total)))
		} else {
			stat(tr("Run history"), tr("No runs yet"))
		}
	})
	ui.Column().Style(style.Width(style.Fill), style.Gap(10), style.Padding(16), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(12)).Children(func() {
		ui.Text(tr("Instructions")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
		ui.Text(v.Instructions).Style(style.FontSize(14), style.LineHeight(1.7)).Selectable()
		ui.Row().Style(style.Gap(8)).Children(func() {
			if v.Schedule != "" {
				settingChip("clock", v.Schedule)
			}
			if v.Check != "" {
				settingChip("terminal-2", v.Check)
				settingChip("refresh", fmt.Sprintf(tr("Up to %d turns"), v.Rounds))
			} else {
				settingChip("refresh", tr("Single turn"))
			}
		})
		if v.Request != "" && v.Request != v.Instructions {
			ui.Text(tr("Original request: ")+v.Request).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.5))
		}
	})
	app.triggersView(v)
	save := func(mutate func(*automation.Automation)) {
		next := v.Automation
		mutate(&next)
		app.autoCall("automationSave", automation.Request{Automation: &next}, func(_ json.RawMessage, err error) {
			if err != nil {
				app.Autos.err = err.Error()
			}
			app.loadAutomations()
		})
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		carry := !v.NoCarryOver
		// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep carry in a *ui.Signal and pass it
		// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		ui.Switch(widgets.ValueSignal(&carry), "").Key("carry").Label(tr("Include previous result")).Style(style.NoShrink(true)).OnChange(func() {
			save(func(a *automation.Automation) { a.NoCarryOver = !carry })
		})
		ui.Text(tr("Include the previous structured result with each run so the agent can compare changes")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
	})
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		isolated := v.Worktree
		// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep isolated in a *ui.Signal and pass it
		// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		ui.Switch(widgets.ValueSignal(&isolated), "").Key("worktree").Label(tr("Run in a separate worktree")).Style(style.NoShrink(true)).OnChange(func() {
			save(func(a *automation.Automation) { a.Worktree = isolated })
		})
		ui.Text(tr("Each run works on its own Git branch, so it cannot collide with your edits; merge or discard its changes afterwards")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
	})
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		const (
			notifyAttention = iota
			notifyEvery
			notifyNever
		)
		cur := notifyAttention
		if v.NotifyEveryRun {
			cur = notifyEvery
		} else if v.NotifyNever {
			cur = notifyNever
		}
		opts := []widgets.Option[int]{
			{Value: notifyEvery, Label: tr("Every run")},
			{Value: notifyAttention, Label: tr("When it needs you")},
			{Value: notifyNever, Label: tr("Never")},
		}
		ui.Text(tr("Notify")).Style(style.NoShrink(true))
		widgets.SelectOption("notify", cur, opts, func(el ui.Element) { el.Label(tr("Notify")).Style(style.Shrink(0)) }, func(next int) {
			save(func(a *automation.Automation) {
				a.NotifyEveryRun, a.NotifyNever = next == notifyEvery, next == notifyNever
			})
		})
		ui.Text(tr("A run that passes with nothing new stays in the history quietly. With Never no run notifies; one that fails or needs you still waits for you here")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
	})
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		values := []automation.Access{"", automation.AccessRead, automation.AccessEdit, automation.AccessExternal, automation.AccessFull}
		opts := make([]widgets.Option[automation.Access], len(values))
		for i, a := range values {
			opts[i] = widgets.Option[automation.Access]{Value: a, Label: automationAccessLabel(a)}
		}
		widgets.SelectOption("access", v.Access, opts, func(el ui.Element) { el.Label(tr("Access")).Style(style.FontSize(12)).Style(style.Shrink(0)) }, func(next automation.Access) {
			save(func(a *automation.Automation) { a.Access = next })
		})
		ui.Text(tr("What runs may do without you. Outside actions include git push, opening pull requests, sending messages and network writes")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
	})
	if v.Worktree && v.Check != "" {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			recheck := v.Recheck
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep recheck in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			ui.Switch(widgets.ValueSignal(&recheck), "").Key("recheck").Label(tr("Recheck in a clean checkout")).Style(style.NoShrink(true)).OnChange(func() {
				save(func(a *automation.Automation) { a.Recheck = recheck })
			})
			ui.Text(tr("Before you merge, run the check again on only the changes; files git ignores, such as installed dependencies, are not there")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
		})
	}
	ui.Row().Style(style.Width(style.Fill), style.Align(style.End), style.Margin(8, 0, 0, 0)).Children(func() {
		ui.Text(tr("Run history")).Style(style.FontWeight(600), style.Grow(1))
		ui.Textf(tr("Last %d runs"), automation.RunHistory).Style(style.FontSize(12), style.TextColor(widgets.Muted))
	})
	if len(v.Runs) == 0 {
		ui.Text(tr("No runs yet.")).Style(style.TextColor(widgets.Muted))
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
		// Each run is a row keyed by when it started: a new run grows in at
		// the top, and the rest slide down, and as a result above them opens.
		for i := len(v.Runs) - 1; i >= 0; i-- {
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			ui.Column().Key(fmt.Sprint("run:", v.Runs[i].Started.UnixNano())).Style(style.Width(style.Fill)).Style(widgets.RowMotion).Children(func() {
				// TODO(mygo 1.0): runRow no longer takes a context: give the key to the element it makes with .Key
				app.runRow(v, v.Runs[i], v.Running && i == len(v.Runs)-1)
				if rep := v.Runs[i].Report; rep != nil {
					// TODO(mygo 1.0): reportView no longer takes a context: give the key to the element it makes with .Key
					app.reportView(v.Runs[i], i == latestReportIndex(v.Runs))
				}
			})
		}
	})
}

func stat(label, value string) {
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2), style.Padding(12, 14, 12, 14), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(12)).Children(func() {
		ui.Text(label).Style(style.FontSize(12), style.TextColor(widgets.Muted))
		ui.Text(value).Style(style.FontSize(17), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
	})
}

func settingChip(symbol, text string) {
	ui.Row().Style(style.Gap(5), style.Height(24), style.Padding(0, 9, 0, 9), style.Radius(7), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Align(style.Center)).Children(func() {
		widgets.Icon(symbol, 12, widgets.Muted)
		ui.Text(text).Style(style.FontSize(12), style.Font(widgets.MonoFont), style.SingleLine(true))
	})
}

func (app *App) runRow(v automation.View, r automation.Run, running bool) {
	color, title := style.Color(widgets.Muted), r.Summary
	switch {
	case running:
		color, title = autoRun, fmt.Sprintf(tr("Running · Turn %d/%d"), max(r.Round, 1), max(r.Rounds, 1))
	case r.Result == automation.Passed:
		color = autoOK
	case r.Result == automation.Failed:
		color = autoBad
	}
	title = textutil.FirstNonEmpty(title, automation.ResultLabel(r.Result))
	if r.Result == automation.Skipped {
		title = tr("Skipped, ") + r.Summary
	}
	meta := r.Started.Format("Jan 2 ") + tr(automation.WeekdayNames[r.Started.Weekday()]) + r.Started.Format(" 15:04")
	if r.CatchUp {
		meta += tr(" · Catch-up run")
	}
	if r.Result != automation.Skipped {
		meta += fmt.Sprintf(tr(" · %s · Turn %d/%d"), automation.ResultLabel(r.Result), max(r.Round, 1), max(r.Rounds, 1))
		if !r.Finished.IsZero() {
			meta += fmt.Sprintf(tr(" · %d minutes"), max(int(r.Finished.Sub(r.Started).Minutes()+0.5), 1))
		}
		meta += automation.VerdictLabel(r.Verdict) + automation.CoverageLabel(r) + automation.RefusedLabel(r)
		if r.Quiet {
			meta += tr(" · Nothing new, not notified")
		}
	}
	// The caller keys each row.
	row := widgets.Quiet().Style(style.Width(style.Fill)).Style(style.Height(0)).Style(style.MinHeight(52)).Style(style.Padding(8, 12, 8, 12)).Style(style.Gap(12)).Style(style.Align(style.Center)).Label(title)
	row.Children(func() {
		ui.Box().Style(style.Width(9), style.Height(9), style.Radius(4.5), style.NoShrink(true), style.Background(color))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
			t := ui.Text(title).Style(style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
			if r.Result == automation.Skipped {
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				t.Style(style.TextColor(widgets.Muted))
			}
			ui.Text(meta).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
		})
		if r.Thread != 0 {
			ui.Text(tr("Open conversation")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
			widgets.Icon("arrow-right", 12, widgets.Muted)
		}
	})
	row.OnClick(func() {
		defer app.Bump()
		if r.Thread != 0 {
			app.openAutomationThread(automation.Workspace(v.Project, r), r.Thread)
		}
	})
	// TODO(mygo 1.0): worktreeRow no longer takes a context: give the key to the element it makes with .Key
	app.worktreeRow(v, r)
}

// worktreeRow shows what a run left in its worktree and, while it waits,
// merges or discards it.
func (app *App) worktreeRow(v automation.View, r automation.Run) {

	label := automation.WorktreeLabel(r)
	if label == "" {
		return
	}
	if automation.WorktreePending(r) && (r.Changes.Commits > 0 || r.Changes.Files > 0) {
		label += fmt.Sprintf(tr(" · %d commits, %d uncommitted files"), r.Changes.Commits, r.Changes.Files)
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Padding(0, 12, 6, 33), style.Align(style.Center)).Children(func() {
		widgets.Icon("git-branch", 12, widgets.Muted)
		ui.Text(label).Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
		if !automation.WorktreePending(r) {
			return
		}
		act := func(action string) {
			app.autoCall("automationWorktree", automation.Request{ID: v.ID, Started: r.Started, Action: action}, func(_ json.RawMessage, err error) {
				if err != nil {
					app.Autos.err = err.Error()
				}
				app.loadAutomations()
			})
		}
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		widgets.Quiet().Key("discard").Style(style.PaddingX(8)).Label(tr("Discard")).Children(func() {
			ui.Text(tr("Discard")).Style(style.FontSize(12))
		}).OnClick(func() {
			defer app.Bump()
			act(automation.WorktreeDiscard)
		})
		ui.PrimaryButton(tr("Merge")).Key("merge").OnClick(func() {
			defer app.Bump()
			act(automation.WorktreeMerge)
		})
	})
	if r.WorktreeError != "" {
		ui.Text(r.WorktreeError).Style(style.Padding(0, 12, 6, 33), style.FontSize(12), style.TextColor(widgets.Danger))
	}
}

func (app *App) deleteAutomation(id string) {
	a := &app.Autos
	app.autoCall("automationDelete", automation.Request{ID: id}, func(_ json.RawMessage, err error) {
		if err != nil {
			a.err = err.Error()
		}
		a.Page, a.confirmDelete = "", ""
		app.loadAutomations()
	})
}

// openAutomationForm starts a new automation, or edits v.
func (app *App) OpenAutomationForm(v *automation.View) {
	a := &app.Autos
	c := app.C
	a.Page, a.editID, a.Request, a.Draft, a.DraftErr, a.Drafting, a.editing, a.editErr = "form", "", "", nil, "", false, "", ""
	a.enable, a.project, a.Agent, a.projectOpen = true, c.State().Cwd, textutil.FirstNonEmpty(c.AvailableAgents()...), false
	if c.State().Agent != nil {
		a.Agent = c.State().Agent()
	}
	a.gen++
	// The window reads the recipe files itself: they are on this computer,
	// and a background service of an earlier version could not list them.
	a.recipes, a.recipeProblems = automation.Recipes()
	if v != nil {
		draft := *v
		a.editID, a.Request, a.Draft = v.ID, textutil.FirstNonEmpty(v.Request, v.Instructions), &draft
		a.project, a.Agent, a.enable = v.Project, v.Agent, v.Enabled
	}
}

// invalidateDraft discards settings and in-flight results after an input changes.
// Only the explicit generate button starts another request.
func (app *App) invalidateDraft() {
	a := &app.Autos
	a.gen++
	a.Draft, a.Drafting, a.DraftErr, a.editing, a.editErr = nil, false, "", "", ""
}

func (app *App) startDraft() {
	a := &app.Autos
	if strings.TrimSpace(a.Request) == "" || a.Drafting || a.Saving {
		return
	}
	app.invalidateDraft()
	g := a.gen
	a.Drafting, a.DraftErr = true, ""
	req := automation.Request{Request: a.Request, Project: a.project, Agent: a.Agent}
	app.autoCall("automationDraft", req, func(raw json.RawMessage, err error) {
		if g != a.gen {
			return
		}
		a.Drafting = false
		if err != nil {
			a.DraftErr = err.Error()
			return
		}
		var v automation.View
		if json.Unmarshal(raw, &v) != nil {
			a.DraftErr = tr("Unable to read generated settings")
			return
		}
		a.Draft, a.editing = &v, ""
	})
}

func (app *App) automationForm() {
	a := &app.Autos
	ui.Column().Style(style.Width(style.Fill), style.MaxWidth(680), style.AlignSelf(style.Center), style.Gap(16)).Children(func() {
		backLink("Automations", func() {
			a.Page = ""
			if a.editID != "" {
				a.Page = "detail"
			}
			app.Bump()
		})
		title := tr("New automation")
		if a.editID != "" {
			title = tr("Edit automation")
		}
		ui.Column().Style(style.Gap(4)).Children(func() {
			ui.Text(title).Style(style.FontSize(24), style.FontWeight(600))
			ui.Text(tr("Describe what to do and when, then click Generate settings to organize the schedule, completion criteria, and turn limit.")).Style(style.TextColor(widgets.Muted))
		})
		app.automationComposer()
		app.draftStatus()
		// The ideas, the skeleton and the settings generated cross to one
		// another; the buttons below slide to where they end.
		draft := "recipes"
		switch {
		case a.Draft != nil:
			draft = "preview"
		case a.Drafting:
			draft = "skeleton"
		}
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		ui.Column().Key("draft:"+draft).Style(style.Width(style.Fill), style.Gap(16)).Style(widgets.CrossFade).Children(func() {
			switch draft {
			case "preview":
				app.draftPreview(a.Draft)
			case "skeleton":
				draftSkeleton()
			default:
				app.recipesView()
			}
		})
		ui.Row().Key("form-actions").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Margin(4, 0, 0, 0)).Style(widgets.Follow).Children(func() {
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.enable in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			ui.Switch(widgets.ValueSignal(&a.enable), "").Key("enable").Label(tr("Enable after saving")).Style(style.NoShrink(true))
			ui.Text(tr("Enable after saving")).Style(style.TextColor(widgets.Muted))
			ui.Spacer()
			// TODO(mygo 1.0): this handler changes a.Page, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(tr("Cancel")).Key("cancel").OnClick(func() {
				defer app.Bump()
				a.Page = ""
				if a.editID != "" {
					a.Page = "detail"
				}
			})
			blocked := a.Draft == nil || a.Drafting || a.Saving || a.editing != ""
			ui.Button(tr("Save and run once")).Key("save-run").Disabled(blocked).OnClick(func() {
				defer app.Bump()
				app.saveAutomationForm(true)
			})
			label := tr("Create")
			if a.editID != "" {
				label = tr("Save")
			}
			ui.PrimaryButton(label).Key("save").Disabled(blocked).OnClick(func() {
				defer app.Bump()
				app.saveAutomationForm(false)
			})
		})
	})
}

func (app *App) automationComposer() {

	a := &app.Autos
	ui.Column().Style(style.Width(style.Fill), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(16), style.Background(widgets.Canvas)).Children(func() {
		// TODO(mygo 1.0): ui.TextAreaBase takes a signal in 1.0, not a pointer: keep a.Request in a *ui.Signal and pass it
		in := ui.TextAreaBase(widgets.ValueSignal(&a.Request)).Placeholder(tr("For example: Check new issues every weekday at 9 AM, fix what you can and pass go test, then list anything unresolved")).Lines(3, 8)
		in.Key("request").Label(tr("What to do")).Style(style.Width(style.Fill), style.Padding(16, 18, 6, 18), style.FontSize(15), style.LineHeight(1.6))
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		in.OnChange(func() {
			app.invalidateDraft()
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Padding(4, 10, 10, 10), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			pb := widgets.Quiet().Key("project").Style(style.Height(28)).Style(style.Gap(6)).Style(style.PaddingX(9)).Label(tr("Projects"))
			pb.Children(func() {
				widgets.Icon("folder", 14, widgets.Muted)
				ui.Text(filepath.Base(a.project)).Style(style.FontWeight(500), style.SingleLine(true))
				widgets.Icon("chevron-down", 12, widgets.Muted)
			})
			open := app.boundBool(func() bool { return a.projectOpen }, func(v bool) { a.projectOpen = v })
			pb.OnClick(func() { open.Set(!open.Peek()) })
			// TODO(mygo 1.0): ui.PopoverBase takes a signal in 1.0, not a pointer: keep a.projectOpen in a *ui.Signal and pass it
			ui.PopoverBase(pb, open, func(panel ui.Element) {
				widgets.PopupPanel(panel, 300)
				panel.Style(widgets.PopoverMotion)
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, p := range app.C.State().Projects() {
					row := widgets.Quiet().Key("p:" + p.Path).Style(style.Width(style.Fill)).Style(style.Gap(8)).Label(p.Path)
					if p.Path == a.project {
						row.Style(style.Background(widgets.SelectedBg))
					}
					row.Children(func() {
						widgets.Icon("folder", 14, widgets.Muted)
						ui.Text(filepath.Base(p.Path)).Style(style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
					})
					row.OnClick(func() {
						defer app.Bump()
						changed := a.project != p.Path
						a.project = p.Path
						open.Set(false)
						if changed {
							app.invalidateDraft()
						}
					})
				}
			})
			for _, ag := range model.Backends {
				if (a.editID == "" || ag != a.Agent) && !slices.Contains(app.C.AvailableAgents(), ag) {
					continue
				}
				b := widgets.Quiet().Key("agent:" + ag).Style(style.Height(28)).Style(style.Gap(6)).Style(style.PaddingX(9)).Label(model.AgentName(ag))
				if a.Agent == ag {
					b.Style(style.Background(widgets.SelectedBg))
				}
				b.Children(func() {
					widgets.AgentIcon(ag, 14)
					ui.Text(model.AgentName(ag)).Style(style.FontWeight(500), style.SingleLine(true))
				})
				b.OnClick(func() {
					defer app.Bump()
					if a.Agent != ag {
						a.Agent = ag
						app.invalidateDraft()
					}
				})
			}
			ui.Spacer()
			ui.Text(tr("Type @ to select and reference other conversations")).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true))
		})
	})
}

func (app *App) draftStatus() {
	a := &app.Autos
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Margin(6, 2, 0, 2)).Children(func() {
		widgets.Icon("check", 14, widgets.Ink)
		ui.Text(tr("Generated settings")).Style(style.FontWeight(600), style.Grow(1))
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case a.Drafting:
			ui.Spinner().Style(style.FontSize(11))
			ui.Text(tr("Generating…")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
		case a.Draft != nil && a.Draft.TimeMissing:
			ui.Text(tr("Schedule needed")).Style(style.FontSize(12), style.TextColor(autoWarn))
		case a.Draft != nil:
			ui.Text(tr("Ready")).Style(style.FontSize(12), style.TextColor(autoOK))
		default:
			ui.Text(tr("Click Generate settings when you are ready")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
		}
		label := tr("Generate settings")
		if a.DraftErr != "" {
			label = tr("Retry")
		}
		ui.Button(label).Key("generate").Disabled(a.Agent == "" || strings.TrimSpace(a.Request) == "" || a.Drafting || a.Saving).OnClick(func() {
			defer app.Bump()
			app.startDraft()
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.DraftErr != "" {
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		ui.Text(a.DraftErr).Key("draft-error").Style(style.FontSize(12), style.TextColor(widgets.Failed), style.LineHeight(1.5)).Selectable().Style(widgets.Reveal)
	}
}

func draftSkeleton() {
	widths := [][]float32{{140}, {200, 320}, {160}, {90}, {420, 300}}
	ui.Column().Style(style.Width(style.Fill), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(14)).Children(func() {
		for i, ws := range widths {
			ui.Row().Key(i).Style(style.Width(style.Fill), style.Gap(12), style.Padding(14), style.Align(style.Start)).Children(func() {
				ui.Box().Style(style.Width(70), style.Height(10), style.Radius(5), style.Background(widgets.Subtle))
				ui.Column().Style(style.Gap(8)).Children(func() {
					for j, w := range ws {
						// TODO(mygo 1.0): .Size(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(…), s.Height(…), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Key(j).Style(style.Width(w), style.Height(10), style.Radius(5), style.Background(widgets.Subtle))
					}
				})
			})
		}
	})
}

func (app *App) draftPreview(d *automation.View) {
	ui.Column().Style(style.Width(style.Fill), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(14), style.Overflow(style.Clip)).Children(func() {
		app.draftRow("name", "edit", tr("Name"), d.Name, false, func() {
			ui.Text(d.Name).Style(style.Grow(1), style.MinWidth(0))
		})
		if len(d.Triggers) > 0 || d.Policy.Gate != nil {
			// TODO(mygo 1.0): draftTriggersRow no longer takes a context: give the key to the element it makes with .Key
			draftTriggersRow(d)
		}
		if d.Schedule != "" || len(d.Triggers) == 0 {
			app.draftScheduleRow(d)
		}
		app.draftRow("check", "terminal-2", tr("Completion check"), d.Check, false, func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.Check == "" {
				ui.Text(tr("No check; finish after one turn")).Style(style.TextColor(widgets.Muted), style.Grow(1))
				return
			}
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					codeChip(d.Check)
					ui.Text(tr("Passed"))
				})
				ui.Text(tr("If the check fails, send the output back to the same conversation to continue fixing")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
			})
		})
		app.draftRow("rounds", "refresh", tr("Turns"), strconv.Itoa(d.Rounds), false, func() {
			text := tr("1 turn")
			if d.Check != "" {
				text = fmt.Sprintf(tr("Up to %d turns"), d.Rounds)
			}
			ui.Text(text).Style(style.Grow(1))
		})
		app.draftRow("instructions", "file-text", tr("Instructions"), d.Instructions, false, func() {
			ui.Text(d.Instructions).Style(style.Grow(1), style.MinWidth(0), style.TextColor(widgets.Muted), style.LineHeight(1.6)).Selectable()
		})
	})
}

func codeChip(text string) {
	ui.Text(text).Style(style.Font(widgets.MonoFont), style.FontSize(12), style.Padding(1, 6, 1, 6), style.Radius(5), style.Background(widgets.Subtle), style.SingleLine(true))
}

// draftRow is one setting of the draft, which the person can change.
func (app *App) draftRow(key, symbol, label, raw string, warn bool, value func()) {

	a := &app.Autos
	row := ui.Row().Key(key).Style(style.Width(style.Fill), style.Gap(10), style.Padding(12, 14, 12, 14), style.Align(style.Start), style.BorderColor(widgets.Line), style.BorderWidth(1, 0, 0, 0))
	if key == "name" {
		// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
		row.Style(style.BorderWidth(0, 0, 0, 0))
	}
	if warn {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Style(style.Background(autoWarnBg))
	}
	row.Children(func() {
		color := widgets.Muted
		if warn {
			color = autoWarn
		}
		widgets.Icon(symbol, 14, color)
		ui.Text(label).Style(style.Width(64), style.NoShrink(true), style.TextColor(color))
		if a.editing != key {
			value()
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			widgets.ToolButton("edit", tr("Change")+label).Key("edit").OnClick(func() {
				defer app.Bump()
				a.editing, a.editText, a.editErr = key, raw, ""
			})
			return
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
			submit := func() { app.applyDraftEdit(key); app.Bump() }
			if key == "instructions" {
				// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep a.editText in a *ui.Signal and pass it
				ui.TextArea(widgets.ValueSignal(&a.editText)).Lines(2, 8).OnSubmit(submit).Key("input").Style(style.Width(style.Fill))
			} else {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.editText in a *ui.Signal and pass it
				in := ui.TextInput(widgets.ValueSignal(&a.editText)).OnSubmit(submit).Key("input").Style(style.Width(style.Fill)).AutoFocus()
				if key == "schedule" || key == "check" {
					in.Style(style.Font(widgets.MonoFont)).Style(style.FontSize(12))
				}
			}
			if key == "schedule" {
				hint := tr("5-field cron: minute hour day month weekday")
				if s := strings.TrimSpace(a.editText); s != "" {
					if _, err := automation.ParseCron(s); err == nil {
						hint = automation.DescribeCron(s)
					}
				}
				ui.Text(hint).Style(style.FontSize(12), style.TextColor(widgets.Muted))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.editErr != "" {
				ui.Text(a.editErr).Style(style.FontSize(12), style.TextColor(widgets.Failed))
			}
			ui.Row().Style(style.Gap(8)).Children(func() {
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				ui.PrimaryButton(tr("Done")).Key("done").OnClick(submit)
				// TODO(mygo 1.0): this handler changes a.editing, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(tr("Cancel")).Key("cancel").OnClick(func() {
					defer app.Bump()
					a.editing = ""
				})
			})
		})
	})
}

// applyDraftEdit applies the setting the person changed in the draft.
func (app *App) applyDraftEdit(key string) {
	a := &app.Autos
	d := a.Draft
	if d == nil {
		return
	}
	text := strings.TrimSpace(a.editText)
	next := d.Automation
	switch key {
	case "name":
		next.Name = text
	case "schedule":
		next.Schedule = text
	case "check":
		next.Check = text
		if text != "" && next.Rounds < 2 {
			next.Rounds = 3
		}
	case "rounds":
		n, err := strconv.Atoi(strings.TrimSuffix(text, tr("turns")))
		if err != nil {
			a.editErr = tr("Enter a number from 1 to 5")
			return
		}
		next.Rounds = n
	case "instructions":
		next.Instructions = text
	}
	if err := next.Normalize(); err != nil {
		a.editErr = err.Error()
		return
	}
	if d.ID == "" || d.ID != a.editID {
		// A new automation's id comes from the service as it is saved.
		next.ID = d.ID
	}
	v := automation.ViewOf(next, d.Runs, d.Running, time.Now())
	v.TimeMissing = d.TimeMissing && key != "schedule"
	v.Trials = d.Trials
	a.Draft, a.editing, a.editErr = &v, "", ""
}

func (app *App) saveAutomationForm(runNow bool) {
	a := &app.Autos
	if a.Draft == nil || a.Drafting || a.Saving || a.editing != "" {
		return
	}
	d := a.Draft.Automation
	d.ID, d.Enabled, d.Request, d.Project, d.Agent = a.editID, a.enable, strings.TrimSpace(a.Request), a.project, a.Agent
	a.Saving = true
	app.autoCall("automationSave", automation.Request{Automation: &d}, func(raw json.RawMessage, err error) {
		a.Saving = false
		if err != nil {
			a.DraftErr = err.Error()
			return
		}
		var v automation.View
		_ = json.Unmarshal(raw, &v)
		a.Page, a.Detail = "detail", v.ID
		replaced := false
		for i := range a.list {
			if a.list[i].ID == v.ID {
				a.list[i], replaced = v, true
			}
		}
		if !replaced {
			a.list = append(a.list, v)
		}
		if runNow {
			app.runAutomationNow(v.ID)
			return
		}
		app.loadAutomations()
	})
}

// latestReportIndex is the newest run with a result, shown open.
func latestReportIndex(runs []automation.Run) int {
	for i := len(runs) - 1; i >= 0; i-- {
		if runs[i].Report != nil {
			return i
		}
	}
	return -1
}

// reportView shows a run's structured result under its row; older ones
// open on a click.
func (app *App) reportView(r automation.Run, latest bool) {

	a := &app.Autos
	if a.openReports == nil {
		a.openReports = map[int64]bool{}
	}
	key := r.Started.UnixNano()
	open := latest != a.openReports[key]
	rep := r.Report
	// Indented under the run row, within the page width.
	ui.Row().Style(style.Width(style.Fill), style.Padding(0, 0, 6, 33)).Children(func() {
		ui.Column().Key("body").Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Padding(10, 14, 12, 14), style.Background(widgets.Subtle), style.Radius(10)).Children(func() {
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			head := widgets.Quiet().Key("head").Style(style.Width(style.Fill)).Style(style.Height(0)).Style(style.MinHeight(24)).Style(style.Padding(0)).Style(style.Gap(6)).Label(tr("Structured result"))
			head.Children(func() {
				label := tr("Structured result")
				if rep.Auto {
					label = tr("Automatic summary · Agent did not report a result")
				}
				ui.Text(label).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(widgets.Muted))
				if rep.NeedsUser {
					ui.Text(tr("Needs attention")).Style(style.FontSize(11), style.Padding(1, 8, 1, 8), style.Radius(8), style.Background(autoWarnBg), style.TextColor(autoWarn))
				}
				ui.Spacer()
				widgets.Turn(widgets.Icon("chevron-down", 14, widgets.Muted).Key("chevron"), open, 180)
			})
			head.OnClick(func() {
				defer app.Bump()
				a.openReports[key] = !a.openReports[key]
			})
			// The first line folds open into the whole result, and back.
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !open {
				// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
				ui.Text(textutil.FirstLine(rep.Summary)).Key("summary-line").Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…")).Style(widgets.Disclosure)
				return
			}
			ui.Column().Key("result").Style(style.Width(style.Fill), style.Gap(8)).Style(widgets.Disclosure).Children(func() {
				ui.Text(rep.Summary).Style(style.FontSize(13), style.LineHeight(1.6)).Selectable()
				if len(rep.Metrics) > 0 {
					ui.Row().Style(style.Gap(6)).Children(func() {
						for i, m := range rep.Metrics {
							ui.Column().Key(i).Style(style.Gap(1), style.Padding(6, 10, 6, 10), style.Radius(8), style.Background(widgets.Canvas)).Children(func() {
								ui.Text(m.Name).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true))
								ui.Text(string(m.Value)+m.Unit).Style(style.FontSize(14), style.FontWeight(600), style.SingleLine(true))
							})
						}
					})
				}
				for i, f := range rep.Findings {
					ui.Text("· "+f).Key(fmt.Sprintf("f%d", i)).Style(style.FontSize(12), style.LineHeight(1.5)).Selectable()
				}
				if len(rep.Artifacts) > 0 {
					ui.Text(tr("Artifacts: ")+strings.Join(rep.Artifacts, ", ")).Style(style.FontSize(12), style.TextColor(widgets.Muted)).Selectable()
				}
			})
		})
	})
}

// automationAttention lists, across all automations, what waits for the
// person, most pressing first; each opens its automation.
func (app *App) automationAttention(list []automation.View) {

	items := automation.NeedsAttention(list)
	if len(items) == 0 {
		return
	}
	a := &app.Autos
	ui.Column().Style(style.Width(style.Fill), style.Gap(2), style.Padding(12, 8, 8, 8), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(14)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Padding(0, 8, 6, 8), style.Align(style.Center)).Children(func() {
			widgets.Icon("alert-circle", 15, autoBad)
			ui.Text(tr("Needs you")).Style(style.FontSize(13), style.FontWeight(600))
			ui.Text(fmt.Sprint(len(items))).Style(style.FontSize(12), style.TextColor(widgets.Muted))
		})
		for i, it := range items {
			ui.Row().Key(fmt.Sprint("item", i, it.ID, it.Kind)).Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				row := widgets.Quiet().Key(fmt.Sprint(i, it.ID, it.Kind)).Style(style.Grow(1)).Style(style.MinWidth(0)).Style(style.Height(0)).Style(style.MinHeight(44)).Style(style.Padding(6, 8, 6, 8)).Style(style.Gap(10)).Style(style.Align(style.Center)).Label(it.Name)
				row.Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
						ui.Text(it.Name+" · "+automation.AttentionLabel(it.Kind)).Style(style.FontSize(13), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
						if it.Detail != "" {
							ui.Text(it.Detail).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
					ui.Text(filepath.Base(it.Project)).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.NoShrink(true))
					widgets.Icon("arrow-right", 12, widgets.Muted)
				})
				row.OnClick(func() {
					defer app.Bump()
					a.Page, a.Detail, a.confirmDelete = "detail", it.ID, ""
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				widgets.Quiet().Key(fmt.Sprint("handled", i, it.ID)).Style(style.PaddingX(8)).Label(tr("Mark handled")).Children(func() {
					ui.Text(tr("Mark handled")).Style(style.FontSize(12))
				}).OnClick(func() {
					defer app.Bump()
					if !it.Run.IsZero() {
						app.autoCall("automationReview", automation.Request{ID: it.ID, Started: it.Run, Action: "handled"}, func(_ json.RawMessage, err error) {
							if err != nil {
								app.Autos.err = err.Error()
							}
							app.loadAutomations()
						})
					}
				})
			})
		}
	})
}

// briefingSetting turns the daily briefing on or off and sets its time.
func (app *App) briefingSetting() {
	a := &app.Autos
	if a.briefing == nil {
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
		on := a.briefing.Time != ""
		// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
		// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		ui.Switch(widgets.ValueSignal(&on), "").Key("on").Label(tr("Daily briefing")).Style(style.NoShrink(true)).OnChange(func() {
			at := ""
			if on {
				at = textutil.FirstNonEmpty(a.briefingTime, "09:00")
			}
			app.briefingCall("set", at)
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if on {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.briefingTime in a *ui.Signal and pass it
			ui.TextInput(widgets.ValueSignal(&a.briefingTime)).Placeholder("09:00").Key("time").Label(tr("Briefing time")).Style(style.Width(90), style.FontSize(12))
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			ui.Button(tr("Save")).Key("save").OnClick(func() {
				defer app.Bump()
				if a.briefingTime != a.briefing.Time {
					app.briefingCall("set", a.briefingTime)
				}
			})
		}
		ui.Text(tr("One notice a day with the last 24 hours of runs and what needs you; nothing on a day with nothing to say")).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.Grow(1), style.MinWidth(0))
	})
}

// automationAccessLabel names an access level in the picker.
func automationAccessLabel(a automation.Access) string {
	switch a {
	case automation.AccessRead:
		return tr("Read only")
	case automation.AccessEdit:
		return tr("Edit; refuse outside actions")
	case automation.AccessExternal:
		return tr("Edit; review outside actions")
	case automation.AccessFull:
		return tr("Full access; never ask")
	}
	return tr("Follow the window's permission")
}
