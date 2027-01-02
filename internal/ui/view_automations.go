package desktopui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/automation"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// automationsUI is the Automations page's state; the automations live in
// the service, which the page asks through automationCall.
type automationsUI struct {
	Page          string // "", "detail" or "form"
	Detail        string // the automation the detail page shows
	list          []automation.View
	loaded        bool
	loading       bool
	loadedAt      time.Time
	lastRaw       []byte
	revSeen       uint64
	err           string
	note          string
	actionBusy    bool
	followKey     string
	followDraft   string
	followReqID   string
	recheckKey    string
	recheckPreset string
	recheckNote   string
	recheckReqID  string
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
	ProfileID   string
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

var (
	autoOK     = widgets.Success
	autoBad    = widgets.Danger
	autoRun    = widgets.LinkInk
	autoWarn   = widgets.WarnInk
	autoOKBg   = autoOK.Alpha(0.10)
	autoBadBg  = autoBad.Alpha(0.10)
	autoRunBg  = widgets.Accent.Alpha(0.10)
	autoWarnBg = widgets.WarnBg
	autoGrayBg = widgets.Faint.Alpha(0.10)
)

// autoCall runs an automation operation and then done on the main thread,
// never making the window wait.
func (app *App) autoCall(op string, r automation.Request, done func(json.RawMessage, error)) {
	c := app.C
	complete := func(raw json.RawMessage, err error) {
		done(raw, err)
		app.Bump()
	}
	if remote := c.State().Remote; remote != nil {
		go func() {
			var out json.RawMessage
			err := remote.Call(op, r, &out)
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
	if app.Section == "Automations" && app.Autos.Page == "" {
		// Repeated clicks on the active Automations nav item are a no-op unless
		// the list has not been loaded yet or the service automation revision moved.
		if app.Autos.loading || (app.Autos.loaded && app.C.State().AutomationRevision == app.Autos.revSeen) {
			return
		}
	}
	defer app.Bump()
	app.Section = "Automations"
	app.Autos.Page = ""
	app.Autos.loadedAt = time.Time{}
}

func formatAutomationError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if msg == "Automations require the Miya background service" {
		return tr("Automations require the Miya background service")
	}
	return msg
}

func (app *App) loadAutomations() {
	a := &app.Autos
	if a.loading {
		return
	}
	a.loading = true
	a.revSeen = app.C.State().AutomationRevision
	c := app.C
	handle := func(raw json.RawMessage, err error) {
		a.loading, a.loadedAt = false, time.Now()
		if err != nil {
			a.err = formatAutomationError(err)
			app.Bump()
			return
		}
		if a.loaded && a.err == "" && bytes.Equal(a.lastRaw, raw) {
			return
		}
		var list []automation.View
		_ = json.Unmarshal(raw, &list)
		a.list, a.loaded, a.err = list, true, ""
		a.lastRaw = append(a.lastRaw[:0], raw...)
		app.Bump()
	}
	if remote := c.State().Remote; remote != nil {
		go func() {
			var out json.RawMessage
			err := remote.Call("automationList", automation.Request{}, &out)
			c.Dispatch(func() { handle(out, err) })
		}()
	} else {
		finish := func(res any, err error) {
			var raw json.RawMessage
			if err == nil && res != nil {
				raw, _ = json.Marshal(res)
			}
			handle(raw, err)
		}
		res, err := c.AutomationOp("automationList", automation.Request{})
		if d, ok := res.(async.Reply); ok && err == nil {
			go func() {
				v, err := d()
				c.Dispatch(func() { finish(v, err) })
			}()
		} else {
			finish(res, err)
		}
	}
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
			a.err = formatAutomationError(err)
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
	revChanged := app.C.State().AutomationRevision != a.revSeen
	if !a.loading && (time.Since(a.loadedAt) > 5*time.Second || revChanged) {
		app.loadAutomations()
	}
	// The list, an automation and the form cross to one another, keyed by
	// the page and the automation it shows.
	ui.Column().Key("automations-page:"+a.Page+":"+a.Detail).Style(style.Width(style.Fill), style.MaxWidth(880), style.AlignSelf(style.Center), style.Gap(18)).Children(func() {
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
	ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(size*0.28), style.Background(widgets.Subtle), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		widgets.AgentIcon(agent, size*0.58)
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
			widgets.RunningDot(12, widgets.Accent)
		}
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(fg), widgets.TabularNums, style.SingleLine(true))
	})
}

func (app *App) automationSubline(v automation.View) string {
	agentLabel := model.AgentName(v.Agent)
	if v.ProfileID != "" && v.ProfileID != profile.LegacyID(v.Agent) {
		agentLabel += " (" + app.profileDisplayName(v.ProfileID) + ")"
	}
	parts := []string{filepath.Base(v.Project), agentLabel}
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
			ui.Text(tr("Automations")).Style(widgets.DisplayTitle(28))
			ui.Text(tr("Start a new conversation in the project on schedule, then send the result to your phone.")).Style(style.TextColor(widgets.Muted), widgets.ProseBody(1.55))
		})
		ui.Row().Style(style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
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
	if a.err != "" {
		ui.Text(a.err).Key("error").Style(style.FontSize(12), style.TextColor(widgets.Failed)).Style(widgets.Reveal)
	}
	switch {
	case !a.loaded && a.err != "":
		// Keep the error message visible without spinning forever when loading fails.
	case !a.loaded:
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Spinner().Style(style.FontSize(12))
			ui.Text(tr("Loading…")).Style(style.TextColor(widgets.Muted))
		})
	case len(a.list) == 0:
		ui.Column().Style(style.Width(style.Fill), style.Padding(48, 28), style.Gap(10), style.Align(style.Center)).Children(func() {
			widgets.Icon("clock", 32, widgets.Muted)
			ui.Text(tr("No automations yet")).Style(widgets.SectionTitle(15), style.Margin(4, 0, 0, 0))
			ui.Text(tr("Click New to describe a task, or ask an agent to create one in any conversation.")).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.TextAlign(style.Center), widgets.ProseBody(1.5))
		})
	default:
		app.automationAttention(a.list)
		automationOverview(a.list)
		app.briefingSetting()
		ui.Column().Style(style.Width(style.Fill), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(14), style.Overflow(style.Clip)).Children(func() {
			// Each automation, with the line above it, is a row keyed by
			// its id: those added grow in, those deleted collapse, and the
			// rest slide.
			for i, v := range a.list {
				ui.Column().Key("automation:" + v.ID).Style(style.Width(style.Fill)).Children(func() {
					if i > 0 {
						ui.Box().Key("sep").Style(style.Width(style.Fill), style.Padding(0, 0, 0, 68)).Children(func() {
							ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(widgets.Line))
						})
					}
					app.automationRow(v)
				})
			}
		})
	}
	if len(a.list) > 0 {
		ui.Text(tr("Describe a recurring task in any conversation. It appears here after confirmation. Enabled automations keep running when the window is closed.")).
			Style(style.PaddingX(4), style.FontSize(12), widgets.ProseBody(1.5), style.TextColor(widgets.Muted))
	}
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
	runningColor := widgets.Muted
	if running > 0 {
		runningColor = autoRun
	}
	automationStats(
		automationStat{tr("Enabled"), fmt.Sprintf("%d / %d", enabled, len(list)), widgets.Ink},
		automationStat{tr("Running"), strconv.Itoa(running), runningColor},
		automationStat{tr("Next run"), nextText, widgets.Ink},
	)
}

type automationStat struct {
	label, value string
	color        style.Color
}

func automationStats(stats ...automationStat) {
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(12, 0), style.Background(widgets.Side), style.Radius(10)).Children(func() {
		for i, metric := range stats {
			if i > 0 {
				ui.Box().Style(style.Width(1), style.Height(30), style.Background(widgets.Line))
			}
			ui.Column().Style(style.Grow(1), style.Basis(style.Auto), style.MinWidth(0), style.Gap(4), style.Padding(0, 14)).Children(func() {
				ui.Text(metric.label).Style(style.FontSize(widgets.TypeMeta), style.TextColor(widgets.Muted))
				ui.Text(metric.value).Style(style.FontSize(16), style.FontWeight(600), style.TextColor(metric.color), widgets.TabularNums)
			})
		}
	})
}

func (app *App) automationRow(v automation.View) {
	a := &app.Autos
	last, has := widgets.LastAutomationRun(v)
	if v.Running && len(v.Runs) > 0 {
		last, has = v.Runs[len(v.Runs)-1], true
	}
	row := ui.Row().Style(style.Width(style.Fill), style.Gap(14), style.Padding(14, 16), style.Align(style.Center))
	// The sidebar and the workspace panel can both resize the list, even
	// when the window stays the same size. Stack actions before titles shrink.
	size := row.Size()
	compact := ui.NewMemo(func() bool {
		w := size.Get().Width
		return w > 0 && w < 700
	})
	row.Style(style.When(compact.Get, style.Direction(style.Vertical), style.Align(style.Stretch), style.Gap(10)))
	row.Children(func() {
		open := widgets.Quiet().Key("open").Label(v.Name).Style(style.Grow(1), style.MinWidth(0), style.Height(style.Auto), style.MinHeight(40), style.Padding(0), style.Gap(14), style.Align(style.Center), style.Justify(style.Start))
		open.Children(func() {
			tile := ui.Box().Key("tile").Style(style.NoShrink(true))
			color := widgets.Ink
			if !v.Enabled {
				tile.Style(ui.LiveOpacity(0.6))
				color = widgets.Muted
			}
			tile.Children(func() { autoTile(v.Agent, 38) })
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Text(v.Name).Style(style.FontSize(14), style.FontWeight(600), style.TextColor(color), style.MaxLines(2), style.Ellipsis("…")).TooltipTruncated()
				ui.Text(app.automationSubline(v)).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
			})
		})
		open.OnClick(func() {
			defer app.Bump()
			a.Page, a.Detail, a.confirmDelete, a.err = "detail", v.ID, "", ""
		})
		ui.Row().Style(style.Width(440), style.NoShrink(true), style.Align(style.Center), style.Gap(10), style.Wrap(true),
			style.When(compact.Get, style.Width(style.Fill))).Children(func() {
			ui.Column().Style(style.Grow(1), style.Basis(130), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Row().Style(style.MinWidth(0), style.Gap(5), style.Align(style.Center)).Children(func() {
					widgets.Icon("clock", 12, widgets.Muted)
					ui.Text(v.ScheduleText).Style(style.FontSize(12), style.FontWeight(500), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
				})
				next := nextRunText(v)
				if v.Enabled && v.Schedule != "" {
					next = tr("Next ") + next
				}
				ui.Text(next).Style(style.FontSize(11), style.TextColor(widgets.Muted), widgets.TabularNums)
			})
			ui.Column().Style(style.MinWidth(120), style.NoShrink(true)).Children(func() {
				runBadge(last, has, v.Running)
			})
			on := ui.NewSignal(v.Enabled)
			ui.Switch(on, "").Key("on").Label(tr("Enabled") + " · " + v.Name).Style(style.NoShrink(true)).OnChange(func() {
				app.toggleAutomation(v.ID, on.Peek())
			})
			ui.Row().Style(style.NoShrink(true), style.Gap(2)).Children(func() {
				widgets.ToolButton("player-play", tr("Run now")).Key("run").Disabled(v.Running).OnClick(func() {
					defer app.Bump()
					app.runAutomationNow(v.ID)
				})
				widgets.ToolButton("message-circle", tr("Open last conversation")).Key("last").Disabled(!has || last.Thread == 0).OnClick(func() {
					defer app.Bump()
					app.openAutomationThread(v.Project, last.Thread)
				})
			})
		})
	})
}

func (app *App) toggleAutomation(id string, on bool) {
	a := &app.Autos
	prev := on
	hasPrev := false
	for i := range a.list {
		if a.list[i].ID == id {
			prev = a.list[i].Enabled
			hasPrev = true
			a.list[i].Enabled = on
		}
	}
	a.err = ""
	app.autoCall("automationToggle", automation.Request{ID: id, Enabled: on}, func(_ json.RawMessage, err error) {
		if err != nil {
			if hasPrev {
				for i := range a.list {
					if a.list[i].ID == id {
						a.list[i].Enabled = prev
					}
				}
			}
			a.err = err.Error()
			app.loadAutomations()
			return
		}
		a.loadedAt = time.Now()
	})
}

func (app *App) runAutomationNow(id string) {
	a := &app.Autos
	a.err = ""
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
	backLink(tr("Automations"), func() { a.Page = ""; app.Bump() })
	if !found && a.loaded {
		a.Page = ""
		return
	}
	if !found {
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(14), style.Align(style.Center)).Children(func() {
		ui.Row().Style(style.Grow(1), style.Basis(320), style.MinWidth(0), style.Gap(14), style.Align(style.Center)).Children(func() {
			autoTile(v.Agent, 48)
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(v.Name).Style(widgets.DisplayTitle(24), style.Balance(false), style.MaxLines(2), style.Ellipsis("…"))
				agentLabel := model.AgentName(v.Agent)
				if v.ProfileID != "" && v.ProfileID != profile.LegacyID(v.Agent) {
					agentLabel += " (" + app.profileDisplayName(v.ProfileID) + ")"
				}
				ui.Text(filepath.Base(v.Project)+" · "+agentLabel+" · "+v.ScheduleText).Style(style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
			})
		})
		ui.Row().Style(style.Align(style.Center), style.Gap(10), style.Wrap(true)).Children(func() {
			on := ui.NewSignal(v.Enabled)
			ui.Switch(on, "").Key("on").Label(tr("Enabled") + " · " + v.Name).Style(style.NoShrink(true)).OnChange(func() {
				app.toggleAutomation(v.ID, on.Peek())
			})
			ui.Button(tr("Edit")).Key("edit").OnClick(func() {
				defer app.Bump()
				app.OpenAutomationForm(&v)
			})
			ui.PrimaryButton(tr("Run now")).Key("run").Disabled(v.Running).OnClick(func() {
				defer app.Bump()
				app.runAutomationNow(v.ID)
			})
			if a.confirmDelete == v.ID {
				ui.Button(tr("Confirm deletion")).Key("delete-confirm").OnClick(func() {
					defer app.Bump()
					app.deleteAutomation(v.ID)
				})
			} else {
				widgets.ToolButton("trash-2", tr("Delete")).Key("delete").OnClick(func() {
					if app.confirmPrompt != nil || app.hasNativeWindow() {
						app.confirmDestructive(
							tr("Delete automation"),
							fmt.Sprintf(tr("Delete “%s”? Its schedule and triggers will stop running."), v.Name),
							tr("Delete"),
							func() { app.deleteAutomation(v.ID) },
						)
						return
					}
					a.confirmDelete = v.ID
					app.Bump()
				})
			}
		})
	})
	if a.err != "" {
		ui.Text(a.err).Key("detail-error").Style(style.FontSize(12), style.TextColor(widgets.Failed)).Style(widgets.Reveal)
	}
	if a.note != "" {
		ui.Text(a.note).Key("detail-note").Style(style.FontSize(12), style.TextColor(widgets.Success)).Style(widgets.Reveal)
	}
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
	next := automationStat{tr("Next run"), nextRunText(v), widgets.Ink}
	if total > 0 {
		automationStats(next,
			automationStat{fmt.Sprintf(tr("Last %d runs"), total), fmt.Sprintf(tr("%d passed"), passed), widgets.Ink},
			automationStat{tr("Average"), fmt.Sprintf(tr("%.1f turns"), float64(rounds)/float64(total)), widgets.Ink},
		)
	} else {
		automationStats(next, automationStat{tr("Run history"), tr("No runs yet"), widgets.Muted})
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(10), style.Padding(16), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(12)).Children(func() {
		ui.Text(tr("Instructions")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
		ui.Text(v.Instructions).Style(style.FontSize(14), widgets.ProseBody(1.6)).Selectable()
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true)).Children(func() {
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
		a.err = ""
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
		carry := ui.NewSignal(!v.NoCarryOver)
		ui.Switch(carry, "").Key("carry").Label(tr("Include previous result")).Style(style.NoShrink(true)).OnChange(func() {
			nextCarry := carry.Peek()
			save(func(a *automation.Automation) { a.NoCarryOver = !nextCarry })
		})
		ui.Text(tr("Include the previous structured result with each run so the agent can compare changes")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
	})
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		isolated := ui.NewSignal(v.Worktree)
		ui.Switch(isolated, "").Key("worktree").Label(tr("Run in a separate worktree")).Style(style.NoShrink(true)).OnChange(func() {
			nextIsolated := isolated.Peek()
			save(func(a *automation.Automation) { a.Worktree = nextIsolated })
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
			recheck := ui.NewSignal(v.Recheck)
			ui.Switch(recheck, "").Key("recheck").Label(tr("Recheck in a clean checkout")).Style(style.NoShrink(true)).OnChange(func() {
				nextRecheck := recheck.Peek()
				save(func(a *automation.Automation) { a.Recheck = nextRecheck })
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
			ui.Column().Key(fmt.Sprint("run:", v.Runs[i].Started.UnixNano())).Style(style.Width(style.Fill)).Style(widgets.RowMotion).Children(func() {
				app.runRow(v, v.Runs[i], v.Running && i == len(v.Runs)-1)
				if rep := v.Runs[i].Report; rep != nil {
					app.reportView(v, v.Runs[i], i, i == latestReportIndex(v.Runs))
				}
			})
		}
	})
}

func settingChip(symbol, text string) {
	ui.Row().Style(style.MaxWidth(style.Percent(100)), style.Gap(5), style.MinHeight(24), style.Padding(0, 9, 0, 9), style.Radius(7), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Align(style.Center)).Children(func() {
		widgets.Icon(symbol, 12, widgets.Muted)
		ui.Text(text).Style(style.MinWidth(0), style.FontSize(12), style.Font(widgets.MonoFont), style.MaxLines(2), style.Ellipsis("…"))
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
	row := widgets.Quiet().Style(style.Width(style.Fill)).Style(style.Height(style.Auto)).Style(style.MinHeight(52)).Style(style.Padding(8, 12, 8, 12)).Style(style.Gap(12)).Style(style.Align(style.Center)).Label(title)
	row.Children(func() {
		ui.Box().Style(style.Width(9), style.Height(9), style.Radius(4.5), style.NoShrink(true), style.Background(color))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
			t := ui.Text(title).Style(style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
			if r.Result == automation.Skipped {
				t.Style(style.TextColor(widgets.Muted))
			}
			ui.Text(meta).Style(style.FontSize(12), style.TextColor(widgets.Muted), widgets.TabularNums, style.SingleLine(true), style.Ellipsis("…"))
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
	defer app.Bump()
	a := &app.Autos
	c := app.C
	a.Page, a.editID, a.Request, a.Draft, a.DraftErr, a.Drafting, a.editing, a.editErr = "form", "", "", nil, "", false, "", ""
	a.enable, a.project, a.Agent, a.ProfileID, a.projectOpen = true, c.State().Cwd, textutil.FirstNonEmpty(c.AvailableAgents()...), "", false
	if c.State().Agent != nil {
		a.Agent = c.State().Agent()
	}
	if a.Agent != "" && a.Agent == c.CurrentAgent() {
		a.ProfileID = c.CurrentProfileID()
	}
	if a.Agent != "" && a.ProfileID == "" && len(c.ProfileViews()) > 0 {
		a.ProfileID = app.defaultProfileForAgent(a.Agent)
	}
	a.gen++
	// The window reads the recipe files itself: they are on this computer,
	// and a background service of an earlier version could not list them.
	a.recipes, a.recipeProblems = automation.Recipes()
	if v != nil {
		draft := *v
		a.editID, a.Request, a.Draft = v.ID, textutil.FirstNonEmpty(v.Request, v.Instructions), &draft
		a.project, a.Agent, a.ProfileID, a.enable = v.Project, v.Agent, v.ProfileID, v.Enabled
		if a.ProfileID == "" && a.Agent != "" && len(c.ProfileViews()) > 0 {
			a.ProfileID = v.EffectiveProfileID()
		}
	}
}

// OpenAutomationDraftFromWorkItem pre-fills a new automation draft from an
// accepted work item without auto-enabling, auto-running, or inheriting
// execution permissions.
func (app *App) OpenAutomationDraftFromWorkItem(it appmodel.WorkItem) {
	app.ShowAutomations()
	app.OpenAutomationForm(nil)
	a := &app.Autos
	a.Request = widgets.AutomationDraftPromptFromWorkItem(it)
	a.enable = false
	if it.WorkspacePath != "" {
		clean := filepath.Clean(it.WorkspacePath)
		for _, proj := range app.C.State().Projects() {
			if filepath.Clean(proj.Path) == clean {
				a.project = proj.Path
				break
			}
		}
	}
	app.Bump()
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
	req := automation.Request{Request: a.Request, Project: a.project, Agent: a.Agent, ProfileID: a.ProfileID}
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
		backLink(tr("Automations"), func() {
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
		request := app.automationComposer()
		// Discarding a preview changes the generation. Update the preview and
		// buttons only, leaving the composing editor and caret in place.
		ui.DynamicOn(func() int { request.Get(); return a.gen }, func(int) {
			app.draftStatus(request)
			// The ideas, the skeleton and the settings generated cross to one
			// another; the buttons below slide to where they end.
			draft := "recipes"
			switch {
			case a.Draft != nil:
				draft = "preview"
			case a.Drafting:
				draft = "skeleton"
			}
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
			ui.Row().Key("form-actions").Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Align(style.Center), style.Margin(4, 0, 0, 0)).Style(widgets.Follow).Children(func() {
				ui.Switch(widgets.ValueSignal(&a.enable), "").Key("enable").Label(tr("Enable after saving")).Style(style.NoShrink(true))
				ui.Text(tr("Enable after saving")).Style(style.TextColor(widgets.Muted))
				ui.Spacer()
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
	})
}

func (app *App) automationComposer() *ui.Signal[string] {
	a := &app.Autos
	request := widgets.ValueSignal(&a.Request)
	ui.Column().Style(style.Width(style.Fill), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(16), style.Background(widgets.Canvas)).Children(func() {
		in := ui.TextAreaBase(request).Placeholder(tr("For example: Check new issues every weekday at 9 AM, fix what you can and pass go test, then list anything unresolved")).Lines(3, 8)
		in.Key("request").Label(tr("What to do")).Style(style.Width(style.Fill), style.Padding(16, 18, 6, 18), style.FontSize(15), style.LineHeight(1.6))
		in.OnChange(func() {
			if a.Draft != nil || a.Drafting || a.DraftErr != "" {
				app.invalidateDraft()
			}
		})
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(4), style.Padding(4, 10, 10, 10), style.Align(style.Center)).Children(func() {
			pb := widgets.Quiet().Key("project").Style(style.Height(28), style.MaxWidth(style.Percent(100)), style.Gap(6), style.PaddingX(9)).Label(tr("Projects"))
			pb.Children(func() {
				widgets.Icon("folder", 14, widgets.Muted)
				ui.Text(filepath.Base(a.project)).Style(style.MinWidth(0), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
				widgets.Icon("chevron-down", 12, widgets.Muted)
			})
			open := app.boundBool(func() bool { return a.projectOpen }, func(v bool) { a.projectOpen = v })
			pb.OnClick(func() { open.Set(!open.Peek()) })
			ui.PopoverBase(pb, open, func(panel ui.Element) {
				widgets.PopupPanel(panel, 300)
				panel.Style(widgets.PopoverMotion)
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
						a.ProfileID = ""
						if len(app.C.ProfileViews()) > 0 {
							a.ProfileID = app.defaultProfileForAgent(ag)
						}
						if a.Drafting {
							a.gen++
							a.Drafting = false
						}
						a.DraftErr = ""
						if a.Draft != nil {
							a.Draft.Agent = ag
							a.Draft.ProfileID = a.ProfileID
						}
					}
				})
			}
			usable := app.usableProfilesForAgent(a.Agent)
			effective := strings.TrimSpace(a.ProfileID)
			if effective == "" && len(app.C.ProfileViews()) > 0 && a.Agent != "" {
				effective = app.defaultProfileForAgent(a.Agent)
			}
			effectiveUsable := slices.ContainsFunc(usable, func(pv profile.View) bool { return pv.ID == effective })
			showProfiles := len(usable) > 1 ||
				(len(usable) == 1 && usable[0].ID != profile.LegacyID(a.Agent)) ||
				(effective != "" && !effectiveUsable && len(app.C.ProfileViews()) > 0)
			if showProfiles {
				ui.Box().Style(style.Width(1), style.Height(14), style.NoShrink(true), style.Background(widgets.Line), style.Margin(0, 4, 0, 4))
				for _, pv := range usable {
					label := textutil.FirstNonEmpty(pv.Name, pv.ID)
					pb := widgets.Quiet().Key("auto-profile:" + pv.ID).Style(style.Height(28)).Style(style.PaddingX(9)).Label(label)
					if effective == pv.ID {
						pb.Style(style.Background(widgets.SelectedBg))
					}
					pb.Children(func() {
						ui.Text(label).Style(style.FontSize(12), style.SingleLine(true))
					})
					pb.OnClick(func() {
						defer app.Bump()
						a.ProfileID = pv.ID
						a.DraftErr = ""
						if a.Draft != nil {
							a.Draft.ProfileID = pv.ID
						}
					})
				}
				if effective != "" && !effectiveUsable {
					label := app.profileDisplayName(effective)
					ui.Row().Key("auto-profile-unavailable:"+effective).Style(style.Height(28), style.Padding(0, 9), style.Radius(7), style.Background(widgets.SelectedBg), style.Align(style.Center)).Children(func() {
						ui.Text(label).Style(style.FontSize(12), style.TextColor(widgets.Danger), style.SingleLine(true))
					})
				}
			}
			ui.Spacer()
			ui.Text(tr("Type @ to select and reference other conversations")).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true))
		})
	})
	return request
}

func (app *App) draftStatus(request *ui.Signal[string]) {
	a := &app.Autos
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Margin(6, 2, 0, 2)).Children(func() {
		ui.Text(tr("Generated settings")).Style(style.FontWeight(600), style.Grow(1))
		switch {
		case a.Drafting:
			ui.Spinner().Style(style.FontSize(11))
			ui.Text(tr("Generating…")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
		case a.Draft != nil && a.Draft.TimeMissing:
			ui.Text(tr("Schedule needed")).Style(style.FontSize(12), style.TextColor(autoWarn))
		case a.Draft != nil:
			ui.Text(tr("Ready")).Style(style.FontSize(12), style.TextColor(autoOK))
		}
		label := tr("Generate settings")
		if a.DraftErr != "" {
			label = tr("Retry")
		}
		ui.Button(label).Key("generate").Disabled(func() bool {
			return a.Agent == "" || strings.TrimSpace(request.Get()) == "" || a.Drafting || a.Saving
		}).OnClick(func() {
			defer app.Bump()
			app.startDraft()
		})
	})
	if a.DraftErr != "" {
		ui.Text(a.DraftErr).Key("draft-error").Style(style.FontSize(12), style.TextColor(widgets.Failed), style.LineHeight(1.5)).Selectable().Style(widgets.Reveal)
	}
}

func draftSkeleton() {
	widths := [][]float32{{140}, {200, 320}, {160}, {90}, {420, 300}}
	ui.Column().Style(style.Width(style.Fill), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(14)).Children(func() {
		for i, ws := range widths {
			ui.Row().Key(i).Style(style.Width(style.Fill), style.Gap(12), style.Padding(14), style.Align(style.Start)).Children(func() {
				ui.Box().Style(style.Width(70), style.Height(10), style.Radius(5), style.Background(widgets.Subtle))
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(8)).Children(func() {
					for j, w := range ws {
						ui.Box().Key(j).Style(style.Width(w), style.MaxWidth(style.Percent(100)), style.Height(10), style.Radius(5), style.Background(widgets.Subtle))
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
			draftTriggersRow(d)
		}
		if d.Schedule != "" || len(d.Triggers) == 0 {
			app.draftScheduleRow(d)
		}
		app.draftRow("check", "terminal-2", tr("Completion check"), d.Check, false, func() {
			if d.Check == "" {
				ui.Text(tr("No check; finish after one turn")).Style(style.TextColor(widgets.Muted), style.Grow(1))
				return
			}
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				codeChip(d.Check)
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
	ui.Text(text).Style(style.MaxWidth(style.Percent(100)), style.AlignSelf(style.Start), style.Font(widgets.MonoFont), style.FontSize(12), style.Padding(1, 6), style.Radius(5), style.Background(widgets.Subtle)).Selectable()
}

// draftRow is one setting of the draft, which the person can change.
func (app *App) draftRow(key, symbol, label, raw string, warn bool, value func()) {

	a := &app.Autos
	row := ui.Row().Key(key).Style(style.Width(style.Fill), style.Gap(10), style.Padding(12, 14, 12, 14), style.Align(style.Start), style.BorderColor(widgets.Line), style.BorderWidth(1, 0, 0, 0))
	if key == "name" {
		row.Style(style.BorderWidth(0, 0, 0, 0))
	}
	if warn {
		row.Style(style.Background(autoWarnBg))
	}
	row.Children(func() {
		color := widgets.Muted
		if warn {
			color = autoWarn
		}
		widgets.Icon(symbol, 14, color)
		ui.Text(label).Style(style.Width(114), style.NoShrink(true), style.FontSize(widgets.TypeMeta), style.TextColor(color))
		if a.editing != key {
			value()
			widgets.ToolButton("edit", tr("Change")+label).Key("edit").OnClick(func() {
				defer app.Bump()
				a.editing, a.editText, a.editErr = key, raw, ""
			})
			return
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
			submit := func() { app.applyDraftEdit(key); app.Bump() }
			if key == "instructions" {
				ui.TextArea(widgets.ValueSignal(&a.editText)).Lines(2, 8).OnSubmit(submit).Key("input").Style(style.Width(style.Fill))
			} else {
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
			if a.editErr != "" {
				ui.Text(a.editErr).Style(style.FontSize(12), style.TextColor(widgets.Failed))
			}
			ui.Row().Style(style.Gap(8)).Children(func() {
				ui.PrimaryButton(tr("Done")).Key("done").OnClick(submit)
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
	profileID := strings.TrimSpace(a.ProfileID)
	if profileID == "" && len(app.C.ProfileViews()) > 0 && a.Agent != "" {
		profileID = app.defaultProfileForAgent(a.Agent)
	}
	d.ID, d.Enabled, d.Request, d.Project, d.Agent, d.ProfileID = a.editID, a.enable, strings.TrimSpace(a.Request), a.project, a.Agent, profileID
	a.Saving, a.DraftErr, a.err = true, "", ""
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
func (app *App) reportView(v automation.View, r automation.Run, runIdx int, latest bool) {
	id := v.ID
	a := &app.Autos
	if a.openReports == nil {
		a.openReports = map[int64]bool{}
	}
	key := r.Started.UnixNano()
	runStrKey := fmt.Sprintf("%s:%d", id, key)
	open := latest != a.openReports[key]
	rep := r.Report
	cap := app.C.CollaborationCapabilities()
	canFollowUp := cap != nil && slices.Contains(cap.Operations, "follow_up_task") && (r.Thread != 0 || r.ServerID != "")
	canSchedule := cap != nil && slices.Contains(cap.Operations, "schedule_follow_up") && (r.Thread != 0 || r.ServerID != "")
	canCancel := cap != nil && slices.Contains(cap.Operations, "cancel_follow_up")
	// Indented under the run row, within the page width.
	ui.Row().Style(style.Width(style.Fill), style.Padding(0, 0, 6, 33)).Children(func() {
		ui.Column().Key("body").Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Padding(10, 14, 12, 14), style.Background(widgets.Subtle), style.Radius(10)).Children(func() {
			head := widgets.Quiet().Key("head").Style(style.Width(style.Fill)).Style(style.Height(style.Auto)).Style(style.MinHeight(24)).Style(style.Padding(0)).Style(style.Gap(6)).Label(tr("Structured result"))
			head.Children(func() {
				label := tr("Agent report")
				if rep.Auto {
					label = tr("Automatic summary · Agent did not report a result")
				}
				ui.Text(label).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(widgets.Muted))
				if rep.NeedsUser {
					ui.Text(tr("Needs attention")).Style(style.FontSize(11), style.Padding(1, 8, 1, 8), style.Radius(8), style.Background(autoWarnBg), style.TextColor(autoWarn))
				}
				if !r.AcceptedAt.IsZero() {
					ui.Text(tr("Accepted manually")).Style(style.FontSize(11), style.Padding(1, 8, 1, 8), style.Radius(8), style.Background(autoOKBg), style.TextColor(autoOK))
				}
				ui.Spacer()
				widgets.Turn(widgets.Icon("chevron-down", 14, widgets.Muted).Key("chevron"), open, 180)
			})
			head.OnClick(func() {
				defer app.Bump()
				a.openReports[key] = !a.openReports[key]
			})
			// The first line folds open into the whole result, and back.
			if !open {
				ui.Text(textutil.FirstLine(rep.Summary)).Key("summary-line").Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…")).Style(widgets.Disclosure)
				return
			}
			ui.Column().Key("result").Style(style.Width(style.Fill), style.Gap(8)).Style(widgets.Disclosure).Children(func() {
				// Explicit verification evidence, separate from manual acceptance.
				verifyParts := []string{automation.VerificationText(r, v.Check)}
				if r.Recheck == automation.RecheckPassed {
					verifyParts = append(verifyParts, tr("Clean-checkout recheck passed"))
				} else if r.Recheck == automation.RecheckFailed {
					verifyParts = append(verifyParts, tr("Clean-checkout recheck failed"))
				}
				if rep.Coverage != nil {
					verifyParts = append(verifyParts, tr("Reported coverage: ")+rep.Coverage.Text())
				}
				ui.Text(strings.Join(verifyParts, " · ")).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.FontFeatures("tnum"))

				ui.Text(rep.Summary).Style(style.FontSize(13), style.LineHeight(1.6)).Selectable()
				if rep.UserAction != "" {
					ui.Text(rep.UserAction).Style(style.FontSize(13), style.TextColor(widgets.WarnInk)).Selectable()
				}
				if comps := automation.CompareRunMetrics(v.Runs, runIdx); len(comps) > 0 {
					ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6)).Children(func() {
						for i, mc := range comps {
							ui.Column().Key(i).Style(style.Gap(2), style.Padding(6, 10, 6, 10), style.Radius(8), style.Background(widgets.Canvas)).Children(func() {
								nameLine := mc.Metric.Name
								if mc.Metric.Scope != "" {
									nameLine += " · " + mc.Metric.Scope
								}
								ui.Text(nameLine).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true))
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									ui.Text(string(mc.Metric.Value)+mc.Metric.Unit).Style(style.FontSize(14), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))
									if mc.Comparable && mc.DeltaText != "" {
										ui.Text(mc.DeltaText).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(widgets.LinkInk), style.FontFeatures("tnum"), style.SingleLine(true))
									}
								})
								if !mc.Comparable {
									if reason := automation.MetricIncomparableLabel(mc.Reason); reason != "" {
										ui.Text(reason).Style(style.FontSize(10.5), style.TextColor(widgets.Muted), style.SingleLine(true))
									}
								}
							})
						}
					})
				}
				for i, f := range rep.Findings {
					ui.Text("· "+f).Key(fmt.Sprintf("f%d", i)).Style(style.FontSize(12), style.LineHeight(1.5)).Selectable()
				}

				// Clickable validated deliverables + Git diff shortcut.
				wsPath := automation.Workspace(v.Project, r)
				liveOnly := r.Worktree == nil || r.WorktreeState != automation.WorktreeKept
				runArts := v.RunArtifacts[key]
				canGit := app.isAuthorizedProjectRoot(wsPath)
				if canGit || len(runArts) > 0 || len(rep.Artifacts) > 0 {
					ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
						if liveOnly && (canGit || len(runArts) > 0) {
							ui.Text(tr("Current workspace · files may have changed since this run")).Style(style.FontSize(11), style.TextColor(widgets.Muted))
						}
						ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
							if canGit {
								widgets.Quiet().Key("git-diff").Style(style.Height(26), style.PaddingX(8), style.Gap(5), style.BorderWidth(1), style.BorderColor(widgets.Border), style.Background(widgets.Panel)).Label(tr("View Git diff")).Children(func() {
									widgets.Icon("file-diff", 12, widgets.Muted)
									ui.Text(tr("View Git diff")).Style(style.FontSize(12))
								}).OnClick(func() {
									app.openWorkGit(wsPath)
								})
							}
							if len(runArts) > 0 {
								for i, art := range runArts {
									art := art
									wArt := appmodel.WorkArtifact{
										Label: art.Label, Raw: art.Raw, RelPath: art.RelPath,
										Project: art.Project, Kind: art.Kind, Status: art.Status, LiveOnly: art.LiveOnly,
									}
									iconName := "file"
									if art.Kind == "image" {
										iconName = "photo"
									} else if art.Kind == "report" {
										iconName = "file-text"
									}
									if art.Status == "ready" {
										widgets.Quiet().Key(fmt.Sprintf("art:%d", i)).Style(style.Height(26), style.PaddingX(8), style.Gap(5), style.BorderWidth(1), style.BorderColor(widgets.Border), style.Background(widgets.Panel)).Label(art.Label).Children(func() {
											widgets.Icon(iconName, 12, widgets.Muted)
											ui.Text(art.Label).Style(style.FontSize(12), style.SingleLine(true))
										}).OnClick(func() {
											if err := app.openWorkArtifact(wArt); err != nil {
												a.err = err.Error()
												app.Bump()
											}
										})
									} else {
										statusText := tr("Access denied")
										if art.Status == "missing" {
											statusText = tr("File missing")
										} else if art.Status == "outside" {
											statusText = tr("Outside workspace")
										}
										ui.Text(art.Label+" · "+statusText).Style(style.FontSize(11.5), style.TextColor(widgets.Muted))
									}
								}
							} else if len(rep.Artifacts) > 0 {
								ui.Text(tr("Artifacts: ")+strings.Join(rep.Artifacts, ", ")).Style(style.FontSize(12), style.TextColor(widgets.Muted)).Selectable()
							}
						})
					})
				}

				// Active scheduled follow-ups ("Check back later") for this run.
				if fus := v.RunFollowUps[key]; len(fus) > 0 {
					ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
						for _, fu := range fus {
							fu := fu
							ui.Row().Key("fu:"+fu.ID).Style(style.Width(style.Fill), style.Gap(8), style.Padding(5, 8), style.Radius(8), style.Background(widgets.Canvas), style.Align(style.Center)).Children(func() {
								widgets.Icon("clock", 12, widgets.Muted)
								ui.Text(tr("Check back at")+" "+automation.FormatTime(fu.At)+" · "+fu.Note).Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(widgets.Muted), style.FontFeatures("tnum"), style.SingleLine(true), style.Ellipsis("…"))
								if canCancel {
									widgets.Quiet().Key("cancel-fu:" + fu.ID).Style(style.PaddingX(6)).Label(tr("Cancel check-in")).Disabled(a.actionBusy).Children(func() {
										ui.Text(tr("Cancel check-in")).Style(style.FontSize(11.5))
									}).OnClick(func() {
										app.cancelAutomationFollowUp(fu.ID)
									})
								}
							})
						}
					})
				}

				// Follow up / Check back later + independent manual acceptance controls.
				ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
					if canFollowUp {
						openFollow := a.followKey == runStrKey
						lbl := tr("Request changes")
						if openFollow {
							lbl = tr("Cancel")
						}
						widgets.Quiet().Key("follow-btn").Style(style.PaddingX(8)).Label(lbl).Disabled(a.actionBusy).Children(func() {
							ui.Text(lbl).Style(style.FontSize(12))
						}).OnClick(func() {
							defer app.Bump()
							if openFollow {
								a.followKey, a.followReqID = "", ""
							} else {
								a.followKey, a.followDraft, a.followReqID, a.recheckKey = runStrKey, "", textutil.NewID(), ""
							}
						})
					}
					if canSchedule {
						openRecheck := a.recheckKey == runStrKey
						lbl := tr("Check back later")
						if openRecheck {
							lbl = tr("Close")
						}
						widgets.Quiet().Key("recheck-btn").Style(style.PaddingX(8)).Label(lbl).Disabled(a.actionBusy).Children(func() {
							ui.Text(lbl).Style(style.FontSize(12))
						}).OnClick(func() {
							defer app.Bump()
							if openRecheck {
								a.recheckKey, a.recheckReqID = "", ""
							} else {
								a.recheckKey, a.recheckNote, a.recheckReqID, a.followKey = runStrKey, "", textutil.NewID(), ""
								if a.recheckPreset == "" {
									a.recheckPreset = dg.FollowUpPreset30Min
								}
							}
						})
					}
					ui.Spacer()
					if r.Result == automation.Passed && !r.Finished.IsZero() {
						status, label, action := tr("Awaiting acceptance"), tr("Accept report"), "accept-report"
						if !r.AcceptedAt.IsZero() {
							status, label, action = tr("Accepted manually")+" · "+r.AcceptedAt.Local().Format("2006-01-02 15:04"), tr("Undo acceptance"), "undo-accept-report"
						}
						ui.Text(status).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.FontFeatures("tnum"))
						widgets.Quiet().Key("accept").Label(label).Children(func() { ui.Text(label).Style(style.FontSize(12)) }).OnClick(func() {
							app.autoCall("automationReview", automation.Request{ID: id, Started: r.Started, Version: r.ReportVersion(), Action: action}, func(_ json.RawMessage, err error) {
								if err != nil {
									app.Autos.err = err.Error()
								}
								app.loadAutomations()
							})
						})
					}
				})
				if r.Result == automation.Passed && !r.Finished.IsZero() {
					ui.Text(tr("Acceptance records your review only; it does not merge, discard, publish, or authorize actions.")).Style(style.FontSize(11), style.TextColor(widgets.Muted))
				}

				if canFollowUp && a.followKey == runStrKey {
					draftSig := ui.NewSignal(a.followDraft)
					submit := func() {
						msg := strings.TrimSpace(draftSig.Peek())
						if msg != "" && !a.actionBusy {
							a.followDraft = msg
							app.sendAutomationFollowUp(id, r.Started, msg, a.followReqID)
						}
					}
					ui.Row().Key("auto-follow-row").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						in := ui.TextInput(draftSig).Placeholder(tr("Ask a follow-up or request changes in this run's chat…"))
						in.OnChange(func() { a.followDraft = draftSig.Peek(); a.followReqID = textutil.NewID() })
						in.OnSubmit(submit)
						in.Key("auto-follow-input").Label(tr("Request changes")).Style(style.Grow(1), style.MinWidth(0), style.MinHeight(30), style.FontSize(12.5)).AutoFocus()
						ui.PrimaryButton(tr("Send")).Key("auto-follow-send").Disabled(a.actionBusy).OnClick(submit)
					})
				}

				if canSchedule && a.recheckKey == runStrKey {
					noteSig := ui.NewSignal(a.recheckNote)
					presets := []struct{ key, label string }{
						{dg.FollowUpPreset30Min, tr("30 min")},
						{dg.FollowUpPreset2Hours, tr("2 hours")},
						{dg.FollowUpPresetTomorrowMorning, tr("Tomorrow morning")},
					}
					submitRecheck := func() {
						if !a.actionBusy {
							a.recheckNote = strings.TrimSpace(noteSig.Peek())
							preset := textutil.FirstNonEmpty(a.recheckPreset, dg.FollowUpPreset30Min)
							app.scheduleAutomationFollowUp(id, r.Started, preset, a.recheckNote, a.recheckReqID)
						}
					}
					ui.Column().Key("auto-recheck-box").Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6)).Children(func() {
							for _, pr := range presets {
								pr := pr
								btn := widgets.Quiet().Key("preset:" + pr.key).Style(style.PaddingX(8)).Label(pr.label).Disabled(a.actionBusy)
								if a.recheckPreset == pr.key {
									btn.Style(style.Background(widgets.SelectedBg))
								}
								btn.Children(func() { ui.Text(pr.label).Style(style.FontSize(12)) }).OnClick(func() {
									a.recheckPreset = pr.key
									a.recheckReqID = textutil.NewID()
									app.Bump()
								})
							}
						})
						ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
							in := ui.TextInput(noteSig).Placeholder(tr("Optional check-in note…"))
							in.OnChange(func() { a.recheckNote = noteSig.Peek(); a.recheckReqID = textutil.NewID() })
							in.OnSubmit(submitRecheck)
							in.Key("auto-recheck-input").Label(tr("Check-in note")).Style(style.Grow(1), style.MinWidth(0), style.MinHeight(30), style.FontSize(12.5))
							ui.PrimaryButton(tr("Schedule")).Key("auto-recheck-save").Disabled(a.actionBusy).OnClick(submitRecheck)
						})
					})
				}
			})
		})
	})
}

func (app *App) sendAutomationFollowUp(autoID string, started time.Time, message, reqID string) {
	a := &app.Autos
	if a.actionBusy {
		return
	}
	if reqID == "" {
		reqID = textutil.NewID()
	}
	a.actionBusy, a.err, a.note = true, "", ""
	app.CollaborationCall(appmodel.CollaborationRequest{
		Operation: "follow_up_task",
		Arguments: widgets.CollaborationArgsJSON(appmodel.TaskFollowUp{
			Source:     app.C.State().ReferenceSource,
			RequestID:  reqID,
			Automation: autoID,
			RunStarted: started,
			Message:    message,
		}),
	}, func(_ json.RawMessage, err error) {
		a.actionBusy = false
		if err != nil {
			a.err = err.Error()
		} else {
			a.followKey, a.followDraft, a.followReqID = "", "", ""
			a.note = tr("Sent follow-up")
		}
		app.Bump()
	})
}

func (app *App) scheduleAutomationFollowUp(autoID string, started time.Time, preset, note, reqID string) {
	a := &app.Autos
	if a.actionBusy {
		return
	}
	if reqID == "" {
		reqID = textutil.NewID()
	}
	a.actionBusy, a.err, a.note = true, "", ""
	app.CollaborationCall(appmodel.CollaborationRequest{
		Operation: "schedule_follow_up",
		Arguments: widgets.CollaborationArgsJSON(appmodel.WorkFollowUpSchedule{
			Source:     app.C.State().ReferenceSource,
			RequestID:  reqID,
			Automation: autoID,
			RunStarted: started,
			Preset:     preset,
			Note:       note,
		}),
	}, func(_ json.RawMessage, err error) {
		a.actionBusy = false
		if err != nil {
			a.err = err.Error()
		} else {
			a.recheckKey, a.recheckNote, a.recheckReqID = "", "", ""
			a.note = tr("Scheduled later check-in")
			app.loadAutomations()
		}
		app.Bump()
	})
}

func (app *App) cancelAutomationFollowUp(deliveryID string) {
	a := &app.Autos
	if a.actionBusy || deliveryID == "" {
		return
	}
	a.actionBusy, a.err, a.note = true, "", ""
	app.CollaborationCall(appmodel.CollaborationRequest{
		Operation: "cancel_follow_up",
		Arguments: widgets.CollaborationArgsJSON(appmodel.WorkFollowUpCancel{
			Source:     app.C.State().ReferenceSource,
			DeliveryID: deliveryID,
		}),
	}, func(_ json.RawMessage, err error) {
		a.actionBusy = false
		if err != nil {
			a.err = err.Error()
		} else {
			a.note = tr("Cancelled check-in")
			app.loadAutomations()
		}
		app.Bump()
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
				row := widgets.Quiet().Key(fmt.Sprint(i, it.ID, it.Kind)).Style(style.Grow(1)).Style(style.MinWidth(0)).Style(style.Height(style.Auto)).Style(style.MinHeight(44)).Style(style.Padding(6, 8, 6, 8)).Style(style.Gap(10)).Style(style.Align(style.Center)).Label(it.Name)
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
		on := ui.NewSignal(a.briefing.Time != "")
		ui.Switch(on, "").Key("on").Label(tr("Daily briefing")).Style(style.NoShrink(true)).OnChange(func() {
			at := ""
			if on.Peek() {
				at = textutil.FirstNonEmpty(a.briefingTime, "09:00")
			}
			app.briefingCall("set", at)
		})
		if on.Peek() {
			ui.TextInput(widgets.ValueSignal(&a.briefingTime)).Placeholder("09:00").Key("time").Label(tr("Briefing time")).Style(style.Width(90), style.FontSize(12))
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
