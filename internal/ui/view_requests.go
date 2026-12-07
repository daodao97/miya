package desktopui

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/interaction"
	mcpaccess "miya/internal/mcp/access"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// Pending requests sit above the composer as cards of one shape: a tinted
// icon and a title saying what is asked, who asks, the details, then the
// buttons at the bottom right with the default action last, as macOS
// dialogs place them.

func (app *App) approvalView(a interaction.Request) {
	switch a.Kind() {
	case interaction.Questions:
		app.questionView(a)
		return
	case interaction.Form:
		app.elicitationView(a)
		return
	}
	v := app.C.DescribeApproval(a)
	subtitle := widgets.RequestAgent(a)
	if v.Thread != "" {
		subtitle += " · " + v.Thread
	}
	requestCard(v.Icon, widgets.WarnInk, v.Title, subtitle, func() {
		approvalBody(v)
	}, func() {
		allow, deny := tr("Allow once"), tr("Deny")
		if a.Kind() == interaction.DesktopControl {
			allow, deny = tr("Done, continue"), tr("Cancel takeover")
		}
		ui.Box().Style(s.Grow(1))
		ui.Button(deny).Key("decline").Tooltip(deny + " · Esc").OnClick(func() {
			defer app.Bump()
			app.C.Answer(a, interaction.Response{Action: interaction.Decline})
		})
		ui.PrimaryButton(allow).Key("allow").Tooltip(allow + " · " + ShortcutKeys(ui.Cmd, "↵")).OnClick(func() {
			defer app.Bump()
			app.C.Answer(a, interaction.Response{Action: interaction.Allow})
		})
	})
}

// approvalBody puts the agent's reason first, as prose, then exactly what
// would run or change, in monospace so it reads and copies verbatim.
func approvalBody(v appmodel.ApprovalView) {
	if v.Summary != "" {
		ui.Text(v.Summary).Style(s.Width(s.Fill), s.FontSize(13), s.LineHeight(1.45)).Selectable()
	}
	if v.Code != "" {
		// TODO(mygo 1.0): codeBlock no longer takes a context: give the key to the element it makes with .Key
		codeBlock(v.Code, 160)
	}
	if v.Changes != "" {
		// TODO(mygo 1.0): codeBlock no longer takes a context: give the key to the element it makes with .Key
		codeBlock(v.Changes, 220)
	}
	if len(v.Facts) > 0 {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			for i, f := range v.Facts {
				ui.Row().Key(i).Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Start)).Children(func() {
					ui.Text(f.Label).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.MinWidth(96), s.NoShrink(true))
					ui.Text(f.Value).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0)).Selectable()
				})
			}
		})
	}
}

func requestCard(icon string, tint s.Color, title, subtitle string, body, footer func()) {
	// Callers key each card by its request: one arriving rises in, and one
	// answered fades where it stood.
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(12), s.Background(widgets.Panel), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Radius(16), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: s.RGBA(0, 0, 0, 0.06)})).Style(widgets.Reveal).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .Background(tint.Mix(widgets.Panel, 0.86)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(7), s.Background(tint.Mix(widgets.Panel, 0.86)), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
				widgets.Icon(icon, 16, tint)
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(title).Style(s.FontSize(13), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"))
				if subtitle != "" {
					ui.Text(subtitle).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
				}
			})
		})
		body()
		ui.Row().Key("actions").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(footer)
	})
}

func codeBlock(text string, maxHeight float32) {
	ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(maxHeight), s.Background(widgets.CodeBg), s.BorderWidth(1), s.BorderColor(widgets.CodeBorder), s.Radius(8)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(9, 11)).Children(func() {
			ui.Text(text).Style(s.Width(s.Fill), s.Font(widgets.MonoFont), s.FontSize(12), s.LineHeight(1.5), s.TextColor(widgets.CodeInk)).Selectable()
		})
	})
}

// choiceRow is one answer of a question or form: a radio mark, the label
// and its description, the whole row the target.
func choiceRow(label, detail string, chosen bool) ui.Element {
	return numberedChoiceRow(0, label, detail, chosen)
}

func numberedChoiceRow(index int, label, detail string, chosen bool) ui.Element {
	b := ui.ButtonBase().Style(s.Direction(s.Horizontal), s.Width(s.Fill), s.Align(s.Start), s.Gap(10), s.Padding(8, 10), s.Radius(8), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Cursor(s.CursorPointer)).Label(label)
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if chosen {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		b.Style(s.BorderWidth(1), s.BorderColor(widgets.LinkInk)).Style(s.Background(widgets.LinkInk.Mix(widgets.Panel, 0.92)))
	} else {
		b.Style(s.Hover(s.Background(widgets.Hover)), s.Pressed(s.Background(widgets.Pressed)))
	}
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	b.Style(widgets.HoverColors)
	b.Children(func() {
		mark := widgets.Faint
		if chosen {
			mark = widgets.LinkInk
		}
		ui.Row().Style(s.Width(16), s.Height(16), s.NoShrink(true), s.Margin(1, 0, 0, 0), s.Radius(8), s.BorderWidth(1), s.BorderColor(mark), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			if chosen {
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(widgets.LinkInk))
			}
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(label).Style(s.FontSize(13), s.FontWeight(500), s.Width(s.Fill))
			if detail != "" {
				ui.Text(detail).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.LineHeight(1.4), s.Width(s.Fill))
			}
		})
		if index > 0 && index <= 9 {
			ui.Row().Style(s.Width(18), s.Height(18), s.NoShrink(true), s.Radius(4), s.Background(widgets.Subtle), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(fmt.Sprint(index)).Style(s.FontSize(10), s.FontWeight(600), s.TextColor(widgets.Faint), s.FontFeatures("tnum"))
			})
		}
	})
	return b
}

func (app *App) questionView(a interaction.Request) {
	id := string(a.ID)
	answers := app.answers[id]
	if answers == nil {
		answers = map[string]string{}
		app.answers[id] = answers
	}
	agent := widgets.RequestAgent(a)
	title := fmt.Sprintf(tr("%s has a question"), agent)
	submit, skip := tr("Submit answer"), tr("Skip question")
	if len(a.Questions) > 1 {
		title = fmt.Sprintf(tr("%s has some questions"), agent)
		submit, skip = tr("Submit answers"), tr("Skip questions")
	}
	answered := 0
	for _, q := range a.Questions {
		if strings.TrimSpace(answers[q.ID]) != "" {
			answered++
		}
	}
	complete := answered == len(a.Questions)
	requestCard("message-circle", widgets.LinkInk, title, app.C.DescribeApproval(a).Thread, func() {
		ui.ScrollView().Key("questions").Style(s.Width(s.Fill), s.MaxHeight(340)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(18)).Children(func() {
				for _, q := range a.Questions {
					// TODO(mygo 1.0): questionField no longer takes a context: give the key to the element it makes with .Key
					app.questionField(q, answers)
				}
			})
		})
	}, func() {
		if len(a.Questions) > 1 {
			ui.Textf(tr("%d of %d answered"), answered, len(a.Questions)).Style(s.FontSize(12), s.TextColor(widgets.Muted))
		}
		ui.Box().Style(s.Grow(1))
		ui.Button(skip).Key("skip").OnClick(func() {
			defer app.Bump()
			delete(app.answers, id)
			app.C.Answer(a, interaction.Response{Action: interaction.Skip})
		})
		ui.PrimaryButton(submit).Key("submit").Disabled(!complete).OnClick(func() {
			defer app.Bump()
			delete(app.answers, id)
			app.C.Answer(a, interaction.Response{Action: interaction.Submit, Answers: answers})
		})
	})
}

func (app *App) questionField(q interaction.Question, answers map[string]string) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		if q.Header != "" && q.Header != q.Question {
			ui.Text(q.Header).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.Muted))
		}
		ui.Text(q.Question).Style(s.Width(s.Fill), s.FontSize(13), s.FontWeight(500), s.LineHeight(1.45)).Selectable()
		if len(q.Options) > 0 {
			ui.Column().Key("options").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				for i, o := range q.Options {
					// TODO(mygo 1.0): this handler changes answers[q.ID], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					// TODO(mygo 1.0): numberedChoiceRow no longer takes a context: give the key to the element it makes with .Key
					numberedChoiceRow(i+1, o.Label, o.Description, answers[q.ID] == o.Label).OnClick(func() {
						defer app.Bump()
						answers[q.ID] = o.Label
					})
				}
			})
		}
		value := answers[q.ID]
		if q.HasOption(value) {
			// A chosen option is not also typed into the answer field.
			value = ""
		}
		placeholder := tr("Type your answer…")
		if len(q.Options) > 0 {
			placeholder = tr("You can also enter your own answer")
		}
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep value in a *ui.Signal and pass it
		in := ui.TextInput(widgets.ValueSignal(&value)).Placeholder(placeholder)
		in.Key("answer").Style(s.Width(s.Fill)).Label(textutil.FirstNonEmpty(q.Header, q.Question))
		if q.IsSecret {
			in.Password(true)
		}
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		in.OnChange(func() {
			answers[q.ID] = value
		})
	})
}

func (app *App) elicitationView(a interaction.Request) {

	id := string(a.ID)
	rememberable := mcpaccess.Rememberable(a)
	fields := app.forms[id]
	if fields == nil {
		fields = map[string]string{}
		app.forms[id] = fields
	}
	finish := func(result interaction.Response) {
		delete(app.forms, id)
		delete(app.formErrors, id)
		app.C.Answer(a, result)
	}
	var schema phoneproto.FormSchema
	_ = json.Unmarshal(a.RequestedSchema, &schema)
	icon, title := "shield-check", tr("Confirm request")
	switch {
	case a.Mode == "url":
		icon, title = "arrow-right", tr("Continue in your browser")
	case len(schema.Properties) > 0:
		title = fmt.Sprintf(tr("%s needs some information"), textutil.FirstNonEmpty(a.ServerName, widgets.RequestAgent(a)))
	}
	subtitle := a.ServerName
	if subtitle == "" {
		subtitle = widgets.RequestAgent(a)
	}
	// MCP forms are submitted as structured content; never infer consent from defaults.
	requestCard(icon, widgets.LinkInk, title, subtitle, func() {
		if a.Message != "" {
			ui.Text(a.Message).Style(s.Width(s.Fill), s.FontSize(13), s.LineHeight(1.45)).Selectable()
		}
		if a.Mode == "url" {
			widgets.MutedText(tr("Complete this request in your browser, then confirm:")).Style(s.Width(s.Fill)).Style(s.Wrap(true))
			ui.Link(a.URL, a.URL).Style(s.FontSize(12))
		} else {
			// TODO(mygo 1.0): formFields no longer takes a context: give the key to the element it makes with .Key
			formFields(schema, fields)
		}
		if rememberable {
			widgets.MutedText(tr("Allowed only in the current conversation. Permission must be granted again after the background service exits.")).Style(s.Width(s.Fill)).Style(s.Wrap(true))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if msg := app.formErrors[id]; msg != "" {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Start)).Children(func() {
				widgets.Icon("alert-circle", 14, widgets.Danger)
				ui.Text(msg).Style(s.TextColor(widgets.Danger), s.FontSize(12), s.Grow(1), s.MinWidth(0))
			})
		}
	}, func() {
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		widgets.Quiet().Key("cancel").Label(tr("Cancel request")).Children(func() {
			ui.Text(tr("Cancel request")).Style(s.TextColor(widgets.Muted))
		}).OnClick(func() {
			defer app.Bump()
			finish(interaction.Response{Action: interaction.Cancel})
		})
		ui.Box().Style(s.Grow(1))
		ui.Button(tr("Deny")).Key("decline").OnClick(func() {
			defer app.Bump()
			finish(interaction.Response{Action: interaction.Decline})
		})
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		ui.Button(tr("Always allow in this conversation")).Key("always-allow").OnClick(func() {
			defer app.Bump()
			if rememberable {
				if err := app.C.RespondMCPAlways(a); err != nil {
					app.formErrors[id] = err.Error()
				} else {
					delete(app.forms, id)
					delete(app.formErrors, id)
				}
				return
			}
		})
		label := tr("Confirm")
		if rememberable {
			label = tr("Allow once")
		}
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		ui.PrimaryButton(label).Key("confirm").OnClick(func() {
			defer app.Bump()
			if a.Mode == "url" {
				finish(interaction.Response{Action: interaction.Allow})
				return
			}
			content, err := phoneproto.ValidateMobileForm(a, fields)
			if err != nil {
				app.formErrors[id] = err.Error()
				return
			}
			finish(interaction.Response{Action: interaction.Submit, Content: content})
		})
	})
}

// formFields draws an MCP form's fields from its schema: choices for enums
// and booleans, text for the rest. Values stay as typed; validation against
// the schema happens on confirm, as on the phone.
func formFields(schema phoneproto.FormSchema, fields map[string]string) {
	if len(schema.Properties) == 0 {
		return
	}
	keys := make([]string, 0, len(schema.Properties))
	for key := range schema.Properties {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, key := range keys {
			field := schema.Properties[key]
			name := textutil.FirstNonEmpty(field.Title, key)
			ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				heading := name
				if slices.Contains(schema.Required, key) {
					heading += tr(" · Required")
				}
				ui.Text(heading).Style(s.Width(s.Fill), s.FontSize(12), s.FontWeight(600))
				if field.Description != "" {
					widgets.MutedText(field.Description).Style(s.Width(s.Fill)).Style(s.Wrap(true))
				}
				switch {
				case len(field.Enum) > 0:
					for _, raw := range field.Enum {
						var value any
						_ = json.Unmarshal(raw, &value)
						// TODO(mygo 1.0): this handler changes fields[key], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						// TODO(mygo 1.0): choiceRow no longer takes a context: give the key to the element it makes with .Key
						choiceRow(fmt.Sprint(value), "", fields[key] == string(raw)).OnClick(func() {
							fields[key] = string(raw)
						})
					}
				case field.Type == "boolean":
					for _, option := range []struct{ value, label string }{{"true", tr("Yes")}, {"false", tr("No")}} {
						// TODO(mygo 1.0): choiceRow no longer takes a context: give the key to the element it makes with .Key
						choiceRow(option.label, "", fields[key] == option.value).OnClick(func() {
							fields[key] = option.value
						})
					}
				default:
					value := fields[key]
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep value in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					ui.TextInput(widgets.ValueSignal(&value)).Key("value").Style(s.Width(s.Fill)).Label(name).OnChange(func() {
						fields[key] = value
					})
				}
			})
		}
	})
}
