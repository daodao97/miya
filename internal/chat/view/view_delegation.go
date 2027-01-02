package view

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/richtext"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/chat/subagent"
	dg "miya/internal/delegation"
	"miya/internal/widgets"
)

// receiptShown is how many settled tasks a batch receipt lists before it
// folds the rest. Tasks that need a look are always listed.
const receiptShown = 3

// delegationCall is the task's one home in the timeline: it follows the task
// from submission to its result. A receipt quotes it rather than repeating it.
func (app *View) delegationCall(id int, task model.DelegationCard, rows *ListHandle) {
	title := delegationTitle(task)
	label := tr("Delegated task")
	if task.Agent != "" {
		label = fmt.Sprintf(tr("Delegated to %s"), task.Agent)
	}
	expandable := task.Request != "" || task.Quote != "" || task.Detail != "" || task.Blocked != "" || task.Expired || task.MissingReport
	isExpanded := func() bool { return expandable && app.isOpen(id) }
	delegationFrame().Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(2), s.Padding(4)).Children(func() {
			var header ui.Element
			if expandable {
				header = widgets.Quiet().Key("summary").Role(ui.RoleDisclosure).Expanded(isExpanded).Style(widgets.HoverColors)
			} else {
				header = ui.Row().Key("summary")
			}
			header.Style(s.Grow(1), s.MinWidth(0), s.Height(s.Auto), s.MinHeight(48), s.Padding(6, 8), s.Gap(10), s.Align(s.Center), s.Radius(8)).Label(label + " · " + title)
			header.Children(func() {
				delegationBadge()
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Text(title).Style(s.Width(s.Fill), s.FontSize(13), s.FontWeight(600), s.TextColor(widgets.Ink), s.MaxLines(2), s.Ellipsis("…"))
					review := ""
					if task.Waiting {
						review = tr("Waiting for you")
					} else if task.Accepted {
						review = tr("Accepted manually")
					}
					delegationMeta(task, label, review)
					// Collapsed, the card still says how the task is going.
					ui.Show(func() bool { return !isExpanded() }, func() {
						// A completed member reply follows in its own bubble.
						if task.RoleReply && task.State == string(dg.Completed) && ui.Untrack(app.imName) != "" {
							return
						}
						if summary := delegationSummary(task); summary != "" {
							ui.Text(summary).Style(s.Width(s.Fill), s.MinWidth(0), s.FontSize(12), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
						}
					})
				})
				if expandable {
					app.Chevron(isExpanded)
				}
			})
			if expandable {
				header.OnClick(func() {
					holdList(rows)
					app.toggleOpen(id)
				})
			}
			app.delegationThreadLink(task.Thread)
		})
		ui.Show(isExpanded, func() {
			ui.Column().Key("detail").Style(s.Width(s.Fill), s.MinWidth(0), widgets.FoldReveal).Children(func() {
				delegationDivider()
				ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(14), s.Padding(12, 16, 14, 16)).Children(func() {
					if strings.TrimSpace(task.Request) != "" {
						delegationSection(tr("Task brief"), func() { app.delegationMarkdown(task.Request) })
					}
					app.delegationResult(task, 0)
				})
			})
		})
	})
}

// delegationReceipt quotes the calls whose tasks finished, one row each.
// Each row points back to its call card, which holds the full result.
func (app *View) delegationReceipt(g msgfmt.MessageGroup, tasks []model.DelegationCard, rows *ListHandle) {
	// A role's own words belong in the chat, not behind the task disclosure.
	if ui.Untrack(app.imName) != "" {
		var ordinary []model.DelegationCard
		for i, task := range tasks {
			if !task.RoleReply || task.Agent == "" {
				ordinary = append(ordinary, task)
				continue
			}
			ui.Column().Key(i).Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(6, 0)).Children(func() {
				app.incoming(task.Agent, task.Thread, func() {
					if task.Quote != "" && !task.Expired {
						app.markdown(model.Message{Content: msgfmt.NativeText(task.Quote)}, false)
					}
					if task.Detail != "" || task.Blocked != "" || task.Expired || task.Quote == "" || delegationNeedsLook(task) {
						delegationMeta(task, task.Title)
						detail := task
						detail.Quote = ""
						app.delegationResult(detail, 0)
					}
				})
			})
		}
		tasks = ordinary
		if len(tasks) == 0 {
			return
		}
	}
	folded := func(i int) bool { return i >= receiptShown && !delegationNeedsLook(tasks[i]) }
	foldable := 0
	for i := range tasks {
		if folded(i) {
			foldable++
		}
	}
	allOpen := func() bool { return app.isOpen(g.ID) }
	delegationFrame().Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(10, 14)).Children(func() {
			widgets.Icon("stack-2", 14, widgets.Muted)
			heading := tr("Delegation results")
			if len(tasks) > 1 {
				heading += " · " + fmt.Sprintf(tr("%d tasks"), len(tasks))
			}
			ui.Text(heading).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.FontWeight(600), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
			if g.ShowTimestamp {
				ui.Text(msgfmt.FormatMessageTimestamp(g.Timestamp)).Style(s.NoShrink(true), s.TextColor(widgets.Muted), s.FontSize(11))
			}
		})
		for i, task := range tasks {
			i, task := i, task
			isFolded := folded(i)
			render := func() {
				item := ui.Column().Key(i).Style(s.Width(s.Fill), s.MinWidth(0))
				if isFolded {
					// The tasks "more" shows come in as a fold's content does.
					item.Style(widgets.FoldReveal)
				}
				item.Children(func() {
					delegationDivider()
					app.delegationReceiptItem(task)
				})
			}
			if isFolded {
				ui.Show(allOpen, render)
			} else {
				render()
			}
		}
		if foldable > 0 {
			labelFn := func() string {
				if !allOpen() {
					return fmt.Sprintf(tr("%d more tasks"), foldable)
				}
				return tr("Show fewer tasks")
			}
			delegationDivider()
			more := widgets.Quiet().Key("more").Style(s.Width(s.Fill), s.Height(36), s.Justify(s.Center), s.Radius(0), widgets.HoverColors).Label(labelFn)
			more.Children(func() { ui.Text(labelFn).Style(s.FontSize(12), s.TextColor(widgets.Muted)) })
			more.OnClick(func() {
				holdList(rows)
				app.toggleOpen(g.ID)
			})
		}
	})
}

func (app *View) delegationReceiptItem(task model.DelegationCard) {
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(12), s.Padding(10, 6, 12, 14)).Children(func() {
		ui.Box().Style(s.Width(3), s.NoShrink(true), s.AlignSelf(s.Stretch), s.Background(delegationAccent(task)), s.Radius(2))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			app.delegationReceiptTitle(task)
			read := ""
			if task.Read {
				read = tr("Read by the main agent")
			}
			delegationMeta(task, task.Agent, read)
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(2, 0, 0, 0)).Children(func() {
				app.delegationResult(task, 3)
			})
		})
		app.delegationThreadLink(task.Thread)
	})
}

// delegationReceiptTitle shows the call card the receipt quotes when there is one to find.
func (app *View) delegationReceiptTitle(task model.DelegationCard) {
	title := delegationTitle(task)
	text := func() {
		ui.Text(title).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.FontWeight(600), s.TextColor(widgets.Ink), s.MaxLines(2), s.Ellipsis("…"))
	}
	if task.TaskID == "" {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0)).Children(text)
		return
	}
	reveal := ui.ButtonBase().Key("reveal").Style(s.Direction(s.Horizontal), s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Cursor(s.CursorPointer)).
		Label(tr("Show delegated call") + " · " + title).Tooltip(tr("Show delegated call"))
	if app.Mobile {
		reveal.Style(s.MinHeight(32))
	}
	reveal.Children(text)
	reveal.OnClick(func() {
		app.sigJumpTask().Set(task.TaskID)
	})
}

func delegationFrame() ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(12), s.Background(widgets.Canvas))
}

func delegationDivider() {
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(widgets.Line))
}

func delegationBadge() {
	ui.Row().Style(s.Width(30), s.Height(30), s.NoShrink(true), s.Radius(8), s.Background(widgets.Bubble), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		widgets.Icon("stack-2", 15, widgets.Muted)
	})
}

// delegationMeta is the line under a title: who, anything else, then the state.
func delegationMeta(task model.DelegationCard, parts ...string) {
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
		dot := func() { ui.Text("·").Style(s.NoShrink(true), s.FontSize(11), s.TextColor(widgets.Muted)) }
		first := true
		for _, p := range parts {
			if p == "" {
				continue
			}
			if !first {
				dot()
			}
			first = false
			ui.Text(p).Style(s.MinWidth(0), s.FontSize(11), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
		}
		label := delegationStatusLabel(task.State)
		if task.MissingReport {
			label = tr("No report received")
		} else if task.ResultReady {
			label = tr("Result ready")
		}
		if label != "" {
			if !first {
				dot()
			}
			state := task.State
			if task.MissingReport {
				state = string(dg.NeedsAttention)
			}
			delegationStatus(state, label)
		}
	})
}

func delegationSection(label string, body func()) {
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.Muted))
		body()
	})
}

func delegationAccent(task model.DelegationCard) s.Color {
	if delegationNeedsLook(task) {
		return widgets.WarnInk.Alpha(.8)
	}
	if dg.State(task.State) == dg.Completed {
		return widgets.Success.Alpha(.7)
	}
	return widgets.Muted.Alpha(.4)
}

// revealDelegation scrolls to and opens the call card a receipt pointed at.
func (app *View) revealDelegation(state *ListHandle, groups []msgfmt.MessageGroup, id string) {
	if id == "" {
		return
	}
	for i, g := range groups {
		for _, m := range g.Messages {
			if len(m.Delegations) > 0 && m.Delegations[0].TaskID == id && msgfmt.IsDelegationCall(m) {
				if app.imName() != "" {
					app.setIMActivityOpen(g.ID, true)
				}
				app.setOpen(m.ID, true)
				state.ScrollTo(i, s.Start)
				return
			}
		}
	}
}

func delegationNeedsLook(task model.DelegationCard) bool {
	switch dg.State(task.State) {
	case dg.Failed, dg.Interrupted, dg.NeedsAttention:
		return true
	}
	return task.MissingReport || task.Blocked != ""
}

func delegationTitle(task model.DelegationCard) string {
	if title := strings.Join(strings.Fields(task.Title), " "); title != "" {
		return title
	}
	return tr("Delegated task")
}

// delegationSummary is the one line a collapsed call shows: live progress
// while the task runs, then the opening of its result or failure.
func delegationSummary(task model.DelegationCard) string {
	if task.MissingReport {
		return tr("Execution finished without a report")
	}
	if task.Expired {
		return tr("The saved result has expired")
	}
	for _, text := range []string{task.Quote, task.Detail} {
		for _, line := range strings.Split(plainMarkdown(text), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				return line
			}
		}
	}
	return ""
}

// delegationStatusLabel is empty for a state the timeline does not show.
func delegationStatusLabel(state string) string {
	switch dg.State(state) {
	case dg.Queued:
		return tr("Queued")
	case dg.Starting:
		return tr("Starting")
	case dg.NeedsAttention:
		return subagent.StatusLabel(subagent.Unconfirmed)
	case dg.Running, dg.Completed, dg.Failed, dg.Interrupted:
		return subagent.StatusLabel(state)
	}
	return ""
}

func delegationStatus(state, label string) {
	marker, color := subAgentMarker(state)
	// Fade between status markers as the task progresses.
	ui.Row().Style(s.NoShrink(true), s.Gap(4), s.Align(s.Center)).Children(func() {
		if dg.State(state) == dg.Running {
			widgets.RunningDot(12, widgets.Accent).Key("running").Style(widgets.CrossFade)
		} else {
			ui.Text(marker).Key("marker").Style(s.FontSize(11), s.TextColor(color), widgets.CrossFade).ContentTransition(ui.ContentTransition{Animation: widgets.SpringQuick})
		}
		ui.Text(label).Key("label").Style(s.FontSize(11), s.TextColor(widgets.Muted), s.SingleLine(true)).ContentTransition(ui.ContentTransition{Animation: widgets.SpringQuick})
	})
}

// delegationResult shows the result, failure and blocked actions; maxLines
// clamps each of them in a receipt and 0 shows them whole, in sections, the
// result as Markdown.
func (app *View) delegationResult(task model.DelegationCard, maxLines int) {
	detail := task.Detail
	if task.MissingReport && detail == "" {
		detail = tr("No report received. Execution ended without a result body.")
	}
	if task.Expired {
		detail = tr("The saved result has expired")
	}
	if maxLines > 0 {
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
			delegationText(plainMarkdown(task.Quote), widgets.Ink, maxLines)
			delegationText(detail, widgets.Muted, maxLines)
			if task.Blocked != "" {
				ui.Text(tr("Blocked actions")).Style(s.FontSize(11), s.TextColor(widgets.WarnInk))
				delegationText(task.Blocked, widgets.Muted, maxLines)
			}
		})
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(14)).Children(func() {
		if strings.TrimSpace(task.Quote) != "" {
			delegationSection(tr("Result"), func() { app.delegationMarkdown(task.Quote) })
		}
		delegationText(detail, widgets.Muted, 0)
		if task.Blocked != "" {
			ui.Column().Key("blocked").Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(func() {
				ui.Text(tr("Blocked actions")).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.WarnInk))
				delegationText(task.Blocked, widgets.Muted, 0)
			})
		}
	})
}

// delegationMarkdown renders the agents' Markdown a size smaller than the
// conversation, to sit inside a card.
func (app *View) delegationMarkdown(text string) {
	c := ui.Current()
	if strings.TrimSpace(text) == "" {
		return
	}
	base := app.Md.Theme
	if base == nil {
		base = markdown.DefaultTheme(ui.Untrack(c.Theme))
	}
	theme := *base
	theme.FontSize = 13
	// Headings inside a card stay under the card's own title.
	for i := range theme.Headings {
		h := &theme.Headings[i]
		h.Size, h.Weight, h.Rule = 1, 600, false
		h.Top, h.Bottom = 0.9, 0.3
	}
	baseBlock := app.Md.Block
	opts := markdown.Options{
		Theme:     &theme,
		OnLink:    app.Md.OnLink,
		LinkMenu:  app.Md.LinkMenu,
		LoadImage: app.Md.LoadImage,
		LinkIcon:  app.Md.LinkIcon,
		Block: func(doc *parser.Document, index int) bool {
			if app.citationBlock(doc, index) {
				return true
			}
			return baseBlock != nil && baseBlock(doc, index)
		},
	}
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() {
		markdown.View(msgfmt.FormatCitations(msgfmt.NativeText(text), false), &opts)
	})
}

// plainMarkdown is the text of Markdown without its marks, for the clamped
// lines of a receipt. Headings name the parts rather than say what
// happened, so a preview starts with the text under them.
func plainMarkdown(text string) string {
	text = msgfmt.NativeText(strings.TrimSpace(text))
	var body []string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			body = append(body, line)
		}
	}
	if strings.TrimSpace(strings.Join(body, "")) != "" {
		text = strings.Join(body, "\n")
	}
	return strings.TrimSpace(richtext.ParseMarkdown(text).String())
}

func delegationText(text string, color s.Color, maxLines int) {
	if strings.TrimSpace(text) == "" {
		return
	}
	t := ui.Text(msgfmt.NativeText(text)).Style(s.Width(s.Fill), s.MinWidth(0), s.FontSize(12), s.LineHeight(1.5), s.TextColor(color)).Selectable()
	if maxLines > 0 {
		t.Style(s.MaxLines(maxLines), s.Ellipsis("…"))
	}
}

func (app *View) delegationThreadLink(raw string) {
	ref, ok := model.ParseThreadURL(raw)
	if !ok || app.Md.OnLink == nil {
		return
	}
	size := float32(32)
	if app.Mobile {
		size = 44
	}
	label := tr("Open target conversation")
	link := widgets.ToolButton("arrow-right", label).Key("thread").Style(s.Width(size), s.Height(size), s.NoShrink(true))
	app.bindDelegationLink(link, ref)
}

func (app *View) bindDelegationLink(link ui.Element, ref model.ThreadRef) {
	label := tr("Open target conversation")
	link.Label(label).Tooltip(label)
	if app.Md.LinkMenu != nil {
		link.ContextMenu(func(m *ui.Menu) { app.Md.LinkMenu(m, ref.URL()) })
	}
	link.OnClick(func() {
		app.Md.OnLink(ref.URL())
	})
}
