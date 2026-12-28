package desktopui

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	mcpaccess "miya/internal/mcp/access"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

type approvalSource struct {
	Thread    model.Thread
	HasThread bool
	Project   string
	Title     string
	FromOther bool
}

func (src approvalSource) summary(a interaction.Request) string {
	switch {
	case src.Project != "" && src.Title != "" && src.Project != src.Title:
		return src.Project + " · " + src.Title
	case src.Title != "":
		return src.Title
	case src.Project != "":
		return src.Project
	default:
		return strings.TrimSpace(a.ThreadID)
	}
}

func (app *App) approvalSource(a interaction.Request) approvalSource {
	t, ok := appmodel.MatchApprovalThread(app.C.AllThreads(), a)
	var src approvalSource
	workspace := strings.TrimSpace(a.Cwd)
	if ok {
		src.Thread = t
		src.HasThread = true
		if ws := strings.TrimSpace(app.C.ThreadWorkspace(t.ID)); ws != "" {
			workspace = ws
		} else if ws := strings.TrimSpace(t.Project); ws != "" {
			workspace = ws
		}
		src.Title = strings.Join(strings.Fields(appmodel.ThreadRefTitle(t)), " ")
	}
	if workspace != "" {
		src.Project = app.approvalProjectName(workspace)
	}
	cur := app.C.Current()
	if ok {
		src.FromOther = cur.ID == 0 || cur.ID != t.ID
	} else if a.ThreadID != "" && (cur.ID == 0 || (cur.ServerID != "" && a.ThreadID != cur.ServerID)) {
		src.FromOther = true
	}
	return src
}

func (app *App) approvalProjectName(workspace string) string {
	clean := filepath.Clean(workspace)
	if b, ok := app.C.BotForPath(workspace); ok && strings.TrimSpace(b.Name) != "" {
		return strings.TrimSpace(b.Name)
	}
	if clean != workspace {
		if b, ok := app.C.BotForPath(clean); ok && strings.TrimSpace(b.Name) != "" {
			return strings.TrimSpace(b.Name)
		}
	}
	for _, p := range app.C.State().Projects() {
		if (p.Path == workspace || filepath.Clean(p.Path) == clean) && strings.TrimSpace(p.Name) != "" {
			return strings.TrimSpace(p.Name)
		}
	}
	base := filepath.Base(clean)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return ""
	}
	return base
}

// Pending requests sit above the composer as cards of one shape: a tinted
// icon and a title saying what is asked, who asks, the details, then the
// buttons at the bottom right with the default action last, as macOS
// dialogs place them.

func (app *App) approvalView(a interaction.Request) {
	switch a.Kind() {
	case interaction.Form:
		app.elicitationView(a)
		return
	}
	v := app.C.DescribeApproval(a)
	source := func() approvalSource {
		app.track()
		return app.approvalSource(a)
	}
	subtitle := func() string {
		src := source()
		sub := widgets.RequestAgent(a)
		if !src.FromOther {
			if thread := strings.TrimSpace(app.C.DescribeApproval(a).Thread); thread != "" {
				sub += " · " + thread
			}
		}
		return sub
	}
	app.requestCard(a, v.Icon, widgets.WarnInk, v.Title, subtitle, source, func() {
		app.approvalBody(a, v)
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
		if a.AllowSession && a.Kind() != interaction.DesktopControl {
			ui.Button(tr("Always allow in this conversation")).Key("always-allow").OnClick(func() {
				defer app.Bump()
				app.C.Answer(a, interaction.Response{Action: interaction.Allow, Remember: true})
			})
		}
		ui.PrimaryButton(allow).Key("allow").Tooltip(allow + " · " + ShortcutKeys(ui.Cmd, "↵")).OnClick(func() {
			defer app.Bump()
			app.C.Answer(a, interaction.Response{Action: interaction.Allow})
		})
	})
}

// approvalBody puts the agent's reason first, as prose, then exactly what
// would run or change, in monospace so it reads and copies verbatim.
func (app *App) approvalBody(a interaction.Request, v appmodel.ApprovalView) {
	if v.Summary != "" {
		ui.Text(v.Summary).Style(s.Width(s.Fill), s.FontSize(13), s.LineHeight(1.45)).Selectable()
	}
	if v.Code != "" {
		codeBlock(v.Code, 160)
	}
	if v.LiveChanges {
		ui.DynamicOn(func() string {
			app.track()
			return app.C.DescribeApproval(a).Changes
		}, func(changes string) {
			if changes != "" {
				codeBlock(changes, 220)
			}
		})
	} else if v.Changes != "" {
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

func (app *App) requestCard(a interaction.Request, icon string, tint s.Color, title string, subtitle func() string, source func() approvalSource, body, footer func()) {
	// Callers key each card by its request and animate its arrival/exit on
	// the outer item wrapper so state updates never replay the reveal.
	card := ui.Column().Style(
		s.Width(s.Fill),
		s.Background(widgets.Panel),
		s.BorderWidth(1),
		s.BorderColor(func() s.Color {
			if source().FromOther {
				return widgets.WarnLine
			}
			return widgets.Border
		}),
		s.Radius(16),
		s.Overflow(s.Clip),
		s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: s.RGBA(0, 0, 0, 0.06)}),
	)
	card.Children(func() {
		type sourceBannerKey struct {
			fromOther bool
			hasThread bool
			threadID  int
			target    string
		}
		ui.DynamicOn(func() sourceBannerKey {
			src := source()
			if !src.FromOther {
				return sourceBannerKey{}
			}
			return sourceBannerKey{
				fromOther: true,
				hasThread: src.HasThread,
				threadID:  src.Thread.ID,
				target:    src.summary(a),
			}
		}, func(k sourceBannerKey) {
			if !k.fromOther {
				return
			}
			target := k.target
			ui.Column().Key("source-banner").Style(s.Width(s.Fill)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Background(widgets.WarnBg), s.Padding(7, 10, 7, 16), s.Gap(6), s.Align(s.Center)).Children(func() {
					widgets.Icon("alert-circle", 14, widgets.WarnInk)
					ui.Text(tr("From another conversation")).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.WarnInk), s.NoShrink(true))
					if target != "" {
						ui.Text("·").Style(s.FontSize(11), s.TextColor(widgets.WarnInk), s.NoShrink(true))
						ui.Text(target).Tooltip(target).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(widgets.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
					} else {
						ui.Spacer()
					}
					if k.hasThread {
						tip := tr("Open conversation")
						if target != "" {
							tip += " · " + target
						}
						jump := widgets.Quiet().Key("open-source-conversation").
							Style(s.Height(24), s.Padding(0, 8), s.Gap(4), s.Radius(6), s.NoShrink(true)).
							Style(s.Hover(s.Background(widgets.WarnLine.Mix(widgets.WarnBg, 0.45))), s.Pressed(s.Background(widgets.WarnLine)), widgets.HoverColors).
							Label(tr("Open conversation")).Tooltip(tip)
						jump.Children(func() {
							ui.Text(tr("Open conversation")).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.LinkInk))
							widgets.Icon("arrow-up-right", 13, widgets.LinkInk)
						})
						jump.OnClick(func() {
							if src := app.approvalSource(a); src.HasThread {
								app.SelectThread(src.Thread)
							}
						})
					}
				})
				ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(widgets.WarnLine))
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(12)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(7), s.Background(tint.Mix(widgets.Panel, 0.86)), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
					widgets.Icon(icon, 16, tint)
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(title).Style(s.FontSize(13), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"))
					ui.DynamicOn(subtitle, func(sub string) {
						if sub != "" {
							ui.Text(sub).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
						}
					})
				})
			})
			body()
			ui.Row().Key("actions").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(footer)
		})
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
	return numberedChoiceRow(0, label, detail, chosen, false)
}

func numberedChoiceRow(index int, label, detail string, chosen, multi bool) ui.Element {
	b := ui.ButtonBase().Style(s.Direction(s.Horizontal), s.Width(s.Fill), s.Align(s.Start), s.Gap(10), s.Padding(8, 10), s.Radius(8), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Cursor(s.CursorPointer)).Label(label)
	if chosen {
		b.Style(s.BorderWidth(1), s.BorderColor(widgets.LinkInk)).Style(s.Background(widgets.LinkInk.Mix(widgets.Panel, 0.92)))
	} else {
		b.Style(s.Hover(s.Background(widgets.Hover)), s.Pressed(s.Background(widgets.Pressed)))
	}
	b.Style(widgets.HoverColors)
	b.Children(func() {
		mark := widgets.Faint
		if chosen {
			mark = widgets.LinkInk
		}
		radius := float32(8)
		if multi {
			radius = 4
		}
		ui.Row().Style(s.Width(16), s.Height(16), s.NoShrink(true), s.Margin(1, 0, 0, 0), s.Radius(radius), s.BorderWidth(1), s.BorderColor(mark), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			if chosen && multi {
				widgets.Icon("check", 14, mark)
			} else if chosen {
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
	id := phoneproto.ApprovalFingerprint(a)
	answers := app.answers[id]
	if answers == nil {
		answers = interaction.NewQuestionDraft(a.Questions)
		app.answers[id] = answers
	}
	agent := widgets.RequestAgent(a)
	title := fmt.Sprintf(tr("%s has a question"), agent)
	submit, skip := tr("Submit answer"), tr("Skip question")
	if len(a.Questions) > 1 {
		title = fmt.Sprintf(tr("%s has some questions"), agent)
		submit, skip = tr("Submit answers"), tr("Skip questions")
	}
	progress := ui.NewSignal(answers.Progress(a.Questions))
	changed := func() { progress.Set(answers.Progress(a.Questions)) }
	source := func() approvalSource {
		app.track()
		return app.approvalSource(a)
	}
	subtitle := func() string {
		if source().FromOther {
			return ""
		}
		return strings.Join(strings.Fields(app.C.DescribeApproval(a).Thread), " ")
	}
	app.requestCard(a, "message-circle", widgets.LinkInk, title, subtitle, source, func() {
		ui.ScrollView().Key("questions").Style(s.Width(s.Fill), s.MaxHeight(340)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(18)).Children(func() {
				for _, q := range a.Questions {
					app.questionField(q, answers, changed)
				}
			})
		})
	}, func() {
		if len(a.Questions) > 1 {
			ui.Text(func() string { return fmt.Sprintf(tr("%d of %d answered"), progress.Get().Answered, len(a.Questions)) }).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(widgets.Muted))
		}
		ui.Box().Style(s.Grow(1))
		ui.Button(skip).Key("skip").OnClick(func() {
			defer app.Bump()
			delete(app.answers, id)
			app.C.Answer(a, interaction.Response{Action: interaction.Skip})
		})
		ui.PrimaryButton(submit).Key("submit").Disabled(func() bool { return !progress.Get().Complete }).OnClick(func() {
			defer app.Bump()
			delete(app.answers, id)
			app.C.Answer(a, answers.Response(a.Questions))
		})
	})
}

func (app *App) questionField(q interaction.Question, answers *interaction.QuestionDraft, changed func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		if q.Header != "" && q.Header != q.Question {
			ui.Text(q.Header).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.Muted))
		}
		ui.Text(q.Question).Style(s.Width(s.Fill), s.FontSize(13), s.FontWeight(500), s.LineHeight(1.45)).Selectable()
		value := ui.NewSignal(answers.WriteIn(q))
		if q.Optional {
			widgets.MutedText(tr("Optional")).Style(s.FontSize(12))
		}
		if q.MultiSelect {
			widgets.MutedText(tr("Select all that apply")).Style(s.FontSize(12))
		}
		if len(q.Options) > 0 {
			rev := ui.NewSignal(0)
			ui.DynamicOn(rev.Get, func(int) {
				ui.Column().Key("options").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					for i, o := range q.Options {
						numberedChoiceRow(i+1, o.Label, o.Description, answers.Selected(q, o.Label), q.MultiSelect).OnClick(func() {
							answers.Choose(q, o.Label)
							value.Set(answers.WriteIn(q))
							changed()
							rev.Set(rev.Peek() + 1)
						})
					}
				})
			})
			ui.Watch(value.Get, func(_, _ string) { rev.Set(rev.Peek() + 1) })
		}
		if q.OptionsOnly {
			return
		}
		placeholder := tr("Type your answer…")
		if len(q.Options) > 0 {
			placeholder = tr("You can also enter your own answer")
		}
		placeholder = textutil.FirstNonEmpty(q.Placeholder, placeholder)
		label := textutil.FirstNonEmpty(q.Header, q.Question)
		change := func() { answers.Text[q.ID] = value.Peek(); changed() }
		if q.Multiline && !q.IsSecret {
			ui.TextArea(value).Lines(3, 8).Placeholder(placeholder).OnChange(change).Key("answer").Style(s.Width(s.Fill)).Label(label)
			return
		}
		in := ui.TextInput(value).Placeholder(placeholder)
		in.Key("answer").Style(s.Width(s.Fill)).Label(label)
		if q.IsSecret {
			in.Password(true)
		}
		in.OnChange(change)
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
	source := func() approvalSource {
		app.track()
		return app.approvalSource(a)
	}
	// MCP forms are submitted as structured content; never infer consent from defaults.
	app.requestCard(a, icon, widgets.LinkInk, title, func() string { return subtitle }, source, func() {
		if a.Message != "" {
			ui.Text(a.Message).Style(s.Width(s.Fill), s.FontSize(13), s.LineHeight(1.45)).Selectable()
		}
		if a.Mode == "url" {
			widgets.MutedText(tr("Complete this request in your browser, then confirm:")).Style(s.Width(s.Fill)).Style(s.Wrap(true))
			ui.Link(a.URL, a.URL).Style(s.FontSize(12))
		} else {
			formFields(schema, fields)
		}
		if rememberable {
			widgets.MutedText(tr("Allowed only in the current conversation. Permission must be granted again after the background service exits.")).Style(s.Width(s.Fill)).Style(s.Wrap(true))
		}
		ui.DynamicOn(func() string {
			app.track()
			return app.formErrors[id]
		}, func(msg string) {
			if msg != "" {
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Start)).Children(func() {
					widgets.Icon("alert-circle", 14, widgets.Danger)
					ui.Text(msg).Style(s.TextColor(widgets.Danger), s.FontSize(12), s.Grow(1), s.MinWidth(0))
				})
			}
		})
	}, func() {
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
		if rememberable {
			ui.Button(tr("Always allow in this conversation")).Key("always-allow").OnClick(func() {
				defer app.Bump()
				if err := app.C.RespondMCPAlways(a); err != nil {
					app.formErrors[id] = err.Error()
				} else {
					delete(app.forms, id)
					delete(app.formErrors, id)
				}
			})
		}
		label := tr("Confirm")
		if rememberable {
			label = tr("Allow once")
		}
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
					rev := ui.NewSignal(0)
					ui.DynamicOn(rev.Get, func(int) {
						ui.Column().Key("enum").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
							for _, raw := range field.Enum {
								var value any
								_ = json.Unmarshal(raw, &value)
								choiceRow(fmt.Sprint(value), "", fields[key] == string(raw)).OnClick(func() {
									fields[key] = string(raw)
									rev.Set(rev.Peek() + 1)
								})
							}
						})
					})
				case field.Type == "boolean":
					rev := ui.NewSignal(0)
					ui.DynamicOn(rev.Get, func(int) {
						ui.Column().Key("boolean").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
							for _, option := range []struct{ value, label string }{{"true", tr("Yes")}, {"false", tr("No")}} {
								choiceRow(option.label, "", fields[key] == option.value).OnClick(func() {
									fields[key] = option.value
									rev.Set(rev.Peek() + 1)
								})
							}
						})
					})
				default:
					value := ui.NewSignal(fields[key])
					ui.TextInput(value).Key("value").Style(s.Width(s.Fill)).Label(name).OnChange(func() {
						fields[key] = value.Peek()
					})
				}
			})
		}
	})
}
