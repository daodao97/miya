package mobile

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
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func (m *App) FieldsFor(a interaction.Request) map[string]string {
	if a.Kind() == interaction.Questions {
		return m.questionDraft(a).Text
	}
	if m.ApprovalFields == nil {
		m.ApprovalFields = map[string]map[string]string{}
	}
	id := string(a.ID)
	if m.ApprovalFields[id] == nil {
		m.ApprovalFields[id] = map[string]string{}
	}
	return m.ApprovalFields[id]
}

func (m *App) submitApproval(a interaction.Request, reply interaction.Response, remember bool) {
	id := string(a.ID)
	if m.ApprovalPending[id] {
		return
	}
	defer m.Refresh()
	if m.Conn == nil {
		m.FormErrors[id] = tr("Not connected to desktop")
		return
	}
	raw, err := json.Marshal(phoneproto.LegacyResponse(a, reply))
	if err != nil {
		m.FormErrors[id] = err.Error()
		return
	}
	if m.ApprovalPending == nil {
		m.ApprovalPending = map[string]bool{}
	}
	m.ApprovalPending[id] = true
	delete(m.FormErrors, id)
	conn, gen := m.Conn, m.Generation
	prevWrite := m.lastApprovalWrite
	written := make(chan struct{})
	m.lastApprovalWrite = written
	r := remote.Request{Response: &reply, ApprovalVersion: phoneproto.ApprovalFingerprint(a), Op: "respond", Approval: a.ID, Result: raw, Allow: reply.Action == interaction.Allow, Remember: remember}
	go func() {
		defer close(written)
		if prevWrite != nil {
			<-prevWrite
		}
		if err := conn.Send(r); err != nil {
			m.onMain(gen, func() {
				delete(m.ApprovalPending, id)
				m.FormErrors[id] = tr("Failed to submit: ") + err.Error()
			})
		}
	}()
}

func (m *App) ApprovalAnswered(id json.RawMessage, message string) {
	key := string(id)
	delete(m.ApprovalPending, key)
	if message != "" {
		m.FormErrors[key] = message
		return
	}
	delete(m.ApprovalFields, key)
	delete(m.questionDrafts, key)
	delete(m.DesktopPreviews, key)
	delete(m.FormErrors, key)
	out := make([]interaction.Request, 0, len(m.State.Approvals))
	for _, a := range m.State.Approvals {
		if !textutil.SameJSON(a.ID, id) {
			out = append(out, a)
		}
	}
	m.State.Approvals = out
	m.Viewer.setApprovals(out)
	m.CloseResolvedDesktopControl(out)
	if m.Router().Path() == "/approval" && textutil.SameJSON(m.approvalID, id) {
		m.Router().Back()
	}
}

// requestLook is how a request introduces itself: an icon tinted by what
// it asks for, a title saying it, and who asks.
type requestLook struct {
	icon            string
	tint            s.Color
	title, subtitle string
	view            appmodel.ApprovalView
}

func (m *App) lookOf(a interaction.Request) requestLook {
	p := m.Pal
	v := appmodel.DescribeApproval(m.Viewer.threads(), a)
	agent := widgets.RequestAgent(a)
	l := requestLook{icon: v.Icon, tint: p.warn, title: v.Title, subtitle: agent, view: v}
	if v.Thread != "" {
		l.subtitle += " · " + v.Thread
	}
	switch a.Kind() {
	case interaction.Questions:
		// The title already names the agent.
		l.icon, l.tint, l.title, l.subtitle = "message-circle", p.link, fmt.Sprintf(tr("%s has a question"), agent), v.Thread
		if len(a.Questions) > 1 {
			l.title = fmt.Sprintf(tr("%s has some questions"), agent)
		}
	case interaction.Form:
		l.icon, l.tint, l.title = "shield-check", p.link, tr("Confirm request")
		if a.Mode == "url" {
			l.icon, l.title = "arrow-right", tr("Continue in your browser")
		}
		if a.ServerName != "" {
			l.subtitle = a.ServerName
		}
	}
	return l
}

func (m *App) requestHeader(l requestLook, behind s.Color) {
	p := m.Pal
	ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
		ui.Row().Style(s.Width(34), s.Height(34), s.NoShrink(true), s.Radius(10), s.Background(l.tint.Mix(behind, 0.84)), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			widgets.Icon(l.icon, 19, l.tint)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(l.title).Style(s.Width(s.Fill), s.MaxLines(2), s.FontSize(m.Font(16)), s.FontWeight(600))
			if l.subtitle != "" {
				ui.Text(l.subtitle).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.SingleLine(true), s.Ellipsis("…"))
			}
		})
	})
}

// approvalBody shows the agent's reason as prose, then exactly what would
// run or change in monospace, on a well a step lighter or darker than the
// surface it sits on.
func (m *App) approvalBody(v appmodel.ApprovalView, well s.Color, compact bool) {
	p := m.Pal
	if v.Summary != "" {
		t := ui.Text(v.Summary).Style(s.Width(s.Fill), s.FontSize(m.Font(15)), s.LineHeight(1.4)).Selectable()
		if compact {
			t.Style(s.MaxLines(4))
		}
	}
	code, changes := float32(140), float32(180)
	if !compact {
		code, changes = 320, 420
	}
	if v.Code != "" {
		m.codeBlock(v.Code, code, well)
	}
	if v.Changes != "" {
		m.codeBlock(v.Changes, changes, well)
	}
	for i, f := range v.Facts {
		ui.Column().Key(fmt.Sprintf("fact-%d", i)).Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			ui.Text(f.Label).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted))
			ui.Text(f.Value).Style(s.Width(s.Fill), s.FontSize(m.Font(14))).Selectable()
		})
	}
}

func (m *App) codeBlock(text string, maxHeight float32, well s.Color) {
	ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(maxHeight), s.Background(well), s.Radius(12)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12)).Children(func() {
			ui.Text(text).Style(s.Width(s.Fill), s.Font(widgets.MonoFont), s.FontSize(m.Font(13)), s.LineHeight(1.45)).Selectable()
		})
	})
}

func (m *App) approvalCard(a interaction.Request) {
	p := m.Pal
	id := string(a.ID)
	l := m.lookOf(a)
	ui.Column().Style(s.Margin(0, 12, 8, 12), s.Padding(16), s.Gap(12), s.Background(p.surface), s.BorderWidth(0.5), s.BorderColor(p.sep), s.Radius(mobileRadiusCard)).Children(func() {
		m.requestHeader(l, p.surface)
		m.desktopControlAction(a)
		switch a.Kind() {
		case interaction.DesktopControl:
			if !m.State.DesktopWindows {
				m.approvalBody(l.view, p.Bg, true)
			}
			m.takeoverRequestActions(a)
		case interaction.Form:
			if inlineMCPConfirmation(a) {
				ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(120)).Children(func() {
					ui.Text(a.Message).Style(s.Width(s.Fill), s.FontSize(m.Font(15)), s.LineHeight(1.4)).Selectable()
				})
				m.elicitationActions(a)
				break
			}
			fallthrough
		case interaction.Questions:
			label := tr("Enter your answer")
			summary := a.Message
			if len(a.Questions) > 0 {
				summary = a.Questions[0].Question
			}
			if summary != "" {
				ui.Text(summary).Style(s.Width(s.Fill), s.FontSize(m.Font(15)), s.LineHeight(1.4), s.MaxLines(3))
			}
			if a.Kind() == interaction.Form {
				label = tr("Review and confirm")
			}
			m.ApprovalButton("open", label, true, false).Style(s.Width(s.Fill)).OnClick(func() {
				defer m.Refresh()
				m.approvalID = a.ID
				m.Router().Push("/approval")
			})
		default:
			m.approvalBody(l.view, p.Bg, true)
			pending := m.ApprovalPending[id]
			fields := m.FieldsFor(a)
			denyNote := fields["deny_note"]
			if !a.AllowSession {
				m.mobileInput("deny-note", &denyNote, tr("Reason if denying (optional)"), tr("Reason if denying (optional)"), false).OnChange(func() {
					fields["deny_note"] = denyNote
				})
			}
			// The default action sits on the right, as in iOS alerts.
			ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				m.ApprovalButton("deny", tr("Deny"), false, pending).Style(s.Grow(1)).OnClick(func() {
					defer m.Refresh()
					m.submitApproval(a, interaction.Response{Action: interaction.Decline, Note: strings.TrimSpace(fields["deny_note"])}, false)
				})
				m.ApprovalButton("allow", tr("Allow once"), true, pending).Style(s.Grow(1)).OnClick(func() {
					defer m.Refresh()
					m.submitApproval(a, interaction.Response{Action: interaction.Allow}, false)
				})
			})
			if a.AllowSession {
				m.ApprovalButton("remember", tr("Always allow in this conversation"), false, pending).Style(s.Width(s.Fill)).OnClick(func() {
					defer m.Refresh()
					m.submitApproval(a, interaction.Response{Action: interaction.Allow, Remember: true}, true)
				})
			}
		}
		m.requestError(id)
	})
}

func (m *App) requestError(id string) {
	message := m.FormErrors[id]
	if message == "" {
		return
	}
	ui.Row().Key("error").Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Start)).Style(widgets.Reveal).Children(func() {
		widgets.Icon("alert-circle", 16, widgets.Danger)
		ui.Text(message).Style(s.Grow(1), s.MinWidth(0), s.MaxLines(3), s.FontSize(m.Font(13)), s.TextColor(widgets.Danger))
	})
}

// Native window buttons act on the Mac. Completing or cancelling Miya's
// waiting request is separate and must remain possible even when the preview
// has no native actions, is still loading, or has become stale.
func (m *App) takeoverRequestActions(a interaction.Request) {
	pending := m.ApprovalPending[string(a.ID)]
	ui.Row().Key("takeover-request-actions").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
		m.ApprovalButton("cancel", tr("Cancel takeover"), false, pending).Style(s.Grow(1)).OnClick(func() {
			defer m.Refresh()
			m.submitApproval(a, interaction.Response{Action: interaction.Cancel}, false)
		})
		m.ApprovalButton("done", tr("Done, continue"), true, pending).Style(s.Grow(1)).OnClick(func() {
			defer m.Refresh()
			m.submitApproval(a, interaction.Response{Action: interaction.Allow}, false)
		})
	})
}

// Confirmations with no input fields can be answered on the conversation card.
// URL requests and forms retain their full page and existing validation.
func inlineMCPConfirmation(a interaction.Request) bool {
	if a.Kind() != interaction.Form || a.Mode != "" && a.Mode != "form" {
		return false
	}
	var schema phoneproto.FormSchema
	if json.Unmarshal(a.RequestedSchema, &schema) != nil || schema.Type != "object" || len(schema.Properties) != 0 {
		return false
	}
	_, err := phoneproto.ValidateMobileForm(a, nil)
	return err == nil
}

func (m *App) approvalPage() {
	p := m.Pal
	var approval *interaction.Request
	for _, a := range m.State.Approvals {
		if textutil.SameJSON(a.ID, m.approvalID) {
			copy := a
			approval = &copy
			break
		}
	}
	title := tr("Confirm request")
	if approval != nil && approval.Kind() == interaction.Questions {
		title = tr("Enter your answer")
	}
	m.navBar(navBarOptions{
		Path:  "/approval",
		Title: title,
	})
	if approval == nil {
		ui.Text(tr("Request already handled or expired")).Style(s.Margin(s.AutoMargin), s.TextColor(p.muted))
		return
	}
	a := *approval
	l := m.lookOf(a)
	ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16, 24, 16), s.Gap(20)).Children(func() {
			m.requestHeader(l, m.settingsBackground())
			m.desktopControlAction(a)
			switch {
			case a.Kind() == interaction.Questions:
				m.questionFields(a)
			case a.Kind() == interaction.Form:
				m.elicitationFields(a)
			case !m.State.DesktopWindows:
				m.approvalBody(l.view, m.groupedSurface(), false)
			}
		})
	})
	m.bottomActionBar(m.settingsBackground(), func() {
		ui.Dynamic(func() {
			m.revision().Get()
			m.requestError(string(a.ID))
			if m.ApprovalPending[string(a.ID)] {
				ui.Row().Key("submitting").Style(s.Gap(8), s.Align(s.Center)).Style(widgets.Reveal).Children(func() {
					ui.Spinner()
					ui.Text(tr("Submitting…")).Style(s.TextColor(p.muted), s.FontSize(m.Font(13)))
				})
			}
			switch a.Kind() {
			case interaction.DesktopControl:
				m.takeoverRequestActions(a)
			case interaction.Questions:
				m.questionActions(a)
			default:
				m.elicitationActions(a)
			}
		})
	})
}

type mobileChoice struct {
	label, detail string
	chosen        bool
}

// choiceList is an inset grouped list, as iOS settings draw choices: one
// row per answer, a checkmark on the chosen one. It returns the index of
// the row tapped, or -1.
func (m *App) choiceList(choices []mobileChoice, choose func(int)) {
	p := m.Pal
	ui.Column().Style(s.Width(s.Fill), s.Radius(mobileRadiusGroup), s.Overflow(s.Clip), s.Background(m.groupedSurface())).Children(func() {
		for i, choice := range choices {
			if i > 0 {
				m.insetSeparator()
			}
			b := m.phoneButtonBase().Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(11, 16), s.Radius(0), s.Gap(12)).Label(choice.label).Style(widgets.HoverColors)
			b.Style(s.Pressed(s.Background(p.line)))
			b.Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Text(choice.label).Style(s.Width(s.Fill), s.FontSize(m.Font(16)))
					if choice.detail != "" {
						ui.Text(choice.detail).Style(s.Width(s.Fill), s.FontSize(m.Font(13)), s.LineHeight(1.35), s.TextColor(p.muted))
					}
				})
				if choice.chosen {
					widgets.Icon("check", 19, p.link)
				} else {
					ui.Box().Style(s.Width(19), s.Height(19), s.NoShrink(true))
				}
			})
			b.OnClick(func() {
				defer m.Refresh()
				choose(i)
			})
		}
	})
}

func (m *App) questionDraft(a interaction.Request) *interaction.QuestionDraft {
	if m.questionDrafts == nil {
		m.questionDrafts = map[string]*interaction.QuestionDraft{}
	}
	id := string(a.ID)
	if m.questionDrafts[id] == nil {
		m.questionDrafts[id] = interaction.NewQuestionDraft(a.Questions)
	}
	return m.questionDrafts[id]
}

func (m *App) questionFields(a interaction.Request) {
	p := m.Pal
	draft := m.questionDraft(a)
	for i, q := range a.Questions {
		ui.Column().Key(q.ID).Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			var eyebrow []string
			if len(a.Questions) > 1 {
				eyebrow = append(eyebrow, fmt.Sprintf(tr("Question %d of %d"), i+1, len(a.Questions)))
			}
			if q.Header != "" && q.Header != q.Question {
				eyebrow = append(eyebrow, q.Header)
			}
			if q.Optional {
				eyebrow = append(eyebrow, tr("Optional"))
			}
			if q.MultiSelect {
				eyebrow = append(eyebrow, tr("Select all that apply"))
			}
			if len(eyebrow) > 0 {
				ui.Text(strings.Join(eyebrow, " · ")).Style(s.Width(s.Fill), s.FontSize(m.Font(13)), s.FontWeight(500), s.TextColor(p.muted))
			}
			ui.Text(q.Question).Style(s.Width(s.Fill), s.FontSize(m.Font(17)), s.FontWeight(600), s.LineHeight(1.35)).Selectable()
			answer := ui.NewSignal(draft.WriteIn(q))
			if len(q.Options) > 0 {
				ui.Dynamic(func() {
					m.revision().Get()
					choices := make([]mobileChoice, len(q.Options))
					for j, option := range q.Options {
						choices[j] = mobileChoice{option.Label, option.Description, draft.Selected(q, option.Label)}
					}
					m.choiceList(choices, func(j int) {
						draft.Choose(q, q.Options[j].Label)
						answer.Set(draft.WriteIn(q))
					})
				})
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
			if q.Multiline && !q.IsSecret {
				input := m.mobileTextAreaSignal("answer", answer, label, placeholder, 3, 8, false)
				revealApprovalField(input.Element)
				input.OnChange(func() { draft.Text[q.ID] = answer.Peek(); m.Refresh() })
				return
			}
			input := m.mobileInputSignal("answer", answer, label, placeholder, false)
			input.Style(s.MinHeight(48))
			revealApprovalField(input.Element)
			if q.IsSecret {
				input.Password(true)
			}
			input.OnChange(func() {
				draft.Text[q.ID] = answer.Peek()
				m.Refresh()
			})
		})
	}
}

// MyGo reveals the caret when the keyboard rises. Keep the entire input
// visible in this form because the fixed action bar takes additional room.
func revealApprovalField(input ui.Element) {
	ctx := ui.Current()
	safe := ctx.SafeArea()
	ui.Watch(func() float32 { return safe.Get().Bottom }, func(bottom, previous float32) {
		if bottom <= previous || !input.Focused() {
			return
		}
		ctx.After(0, func() {
			if input.Focused() {
				input.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
		})
	})
}

func (m *App) questionActions(a interaction.Request) {
	draft := m.questionDraft(a)
	complete := draft.Progress(a.Questions).Complete
	pending := m.ApprovalPending[string(a.ID)]
	submit, skip := tr("Submit answer"), tr("Skip question")
	if len(a.Questions) > 1 {
		skip = tr("Skip questions")
	}
	m.ApprovalButton("submit", submit, true, !complete || pending).Style(s.Width(s.Fill)).OnClick(func() {
		defer m.Refresh()
		m.submitApproval(a, draft.Response(a.Questions), false)
	})
	m.textButton("skip", skip, pending).OnClick(func() {
		defer m.Refresh()
		m.submitApproval(a, interaction.Response{Action: interaction.Skip}, false)
	})
}

// textButton is a full-width borderless action, the quieter choice under a
// primary button.
func (m *App) textButton(key, label string, disabled bool) ui.Element {
	color := widgets.LinkInk
	if disabled {
		color = m.Pal.muted
	}
	b := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(44), s.Justify(s.Center)).Disabled(disabled).Label(label)
	b.Children(func() {
		ui.Text(label).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.TextColor(color))
	})
	return b
}

func (m *App) elicitationFields(a interaction.Request) {
	p := m.Pal
	fields := m.FieldsFor(a)
	if a.Message != "" {
		ui.Text(a.Message).Style(s.Width(s.Fill), s.FontSize(m.Font(15)), s.LineHeight(1.45)).Selectable()
	}
	if a.Mode == "url" {
		ui.Text(tr("Complete the action in your browser, then return here to confirm.")).Style(s.Width(s.Fill), s.FontSize(m.Font(13)), s.TextColor(p.muted))
		ui.Link(a.URL, a.URL).Style(s.FontSize(m.Font(14)))
		return
	}
	var schema phoneproto.FormSchema
	_ = json.Unmarshal(a.RequestedSchema, &schema)
	keys := make([]string, 0, len(schema.Properties))
	for key := range schema.Properties {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		field := schema.Properties[key]
		name := textutil.FirstNonEmpty(field.Title, key)
		ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			heading := name
			if slices.Contains(schema.Required, key) {
				heading += tr(" · Required")
			}
			ui.Text(heading).Style(s.Width(s.Fill), s.FontSize(m.Font(15)), s.FontWeight(600))
			if field.Description != "" {
				ui.Text(field.Description).Style(s.Width(s.Fill), s.FontSize(m.Font(13)), s.TextColor(p.muted))
			}
			switch {
			case len(field.Enum) > 0:
				choices := make([]mobileChoice, len(field.Enum))
				for i, raw := range field.Enum {
					var value any
					_ = json.Unmarshal(raw, &value)
					choices[i] = mobileChoice{label: fmt.Sprint(value), chosen: fields[key] == string(raw)}
				}
				m.choiceList(choices, func(i int) {
					fields[key] = string(field.Enum[i])
				})
			case field.Type == "boolean":
				values := []string{"true", "false"}
				choices := []mobileChoice{{label: tr("Yes"), chosen: fields[key] == "true"}, {label: tr("No"), chosen: fields[key] == "false"}}
				m.choiceList(choices, func(i int) {
					fields[key] = values[i]
				})
			default:
				value := ui.NewSignal(fields[key])
				input := m.mobileInputSignal("value", value, name, "", false)
				input.Style(s.MinHeight(48)).OnChange(func() {
					fields[key] = value.Peek()
				})
				revealApprovalField(input.Element)
			}
		})
	}
}

func (m *App) elicitationActions(a interaction.Request) {
	id := string(a.ID)
	fields := m.FieldsFor(a)
	pending := m.ApprovalPending[id]
	label := tr("Confirm")
	if mcpaccess.Rememberable(a) {
		label = tr("Allow once")
	}
	// The default action sits on the right, as in iOS alerts.
	ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		m.ApprovalButton("decline", tr("Deny"), false, pending).Style(s.Grow(1)).OnClick(func() {
			defer m.Refresh()
			m.submitApproval(a, interaction.Response{Action: interaction.Decline}, false)
		})
		m.ApprovalButton("confirm", label, true, pending).Style(s.Grow(1)).OnClick(func() {
			defer m.Refresh()
			result := interaction.Response{Action: interaction.Allow}
			if a.Mode != "url" {
				content, err := phoneproto.ValidateMobileForm(a, fields)
				if err != nil {
					m.FormErrors[id] = err.Error()
					return
				}
				result.Content = content
			}
			m.submitApproval(a, result, false)
		})
	})
	if mcpaccess.Rememberable(a) {
		m.ApprovalButton("remember", tr("Always allow in this conversation"), false, pending).Style(s.Width(s.Fill)).OnClick(func() {
			defer m.Refresh()
			m.submitApproval(a, interaction.Response{Action: interaction.Allow}, true)
		})
	}
	m.textButton("cancel", tr("Cancel request"), pending).OnClick(func() {
		defer m.Refresh()
		m.submitApproval(a, interaction.Response{Action: interaction.Cancel}, false)
	})
}
