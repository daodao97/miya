package view

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/widgets"
)

// sourceMessage shows a message the person did not write as one quiet line
// on the left saying who sent it, which opens to the message: it is not
// drawn as the person's own bubble. A message from another conversation
// has a way there.
func (app *View) sourceMessage(g msgfmt.MessageGroup, src *model.MessageSource) {
	m := g.Messages[0]
	isOpen := func() bool { return app.isOpen(m.ID) }
	height := float32(28)
	if app.Mobile {
		height = 44
	}
	label := app.sourceLabel(src)
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		if g.ShowTimestamp {
			ui.Text(msgfmt.FormatMessageTimestamp(g.Timestamp)).Style(s.AlignSelf(s.Start), s.TextColor(widgets.Muted), s.FontSize(11))
		}
		ui.Row().Style(s.MinWidth(0), s.Gap(2), s.Align(s.Center)).Children(func() {
			row := widgets.Quiet().Key("from").Style(s.Height(height), s.Padding(0, 0), s.Gap(6), s.MinWidth(0), s.Shrink(1), widgets.HoverColors).
				Role(ui.RoleDisclosure).Expanded(isOpen).Label(label)
			row.Children(func() {
				widgets.MutedText(label).Style(s.MinWidth(0), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"))
				app.Chevron(isOpen)
			})
			rows := app.rows
			row.OnClick(func() {
				holdList(rows)
				app.toggleOpen(m.ID)
			})
			if src.Kind == model.SourceThread && src.Ref != "" && app.Md.OnLink != nil {
				to := widgets.Quiet().Key("go").Style(s.Width(height), s.Height(height), s.Padding(0, 4), s.Justify(s.Center), widgets.HoverColors).
					Label(tr("Go to the conversation")).Tooltip(tr("Go to the conversation"))
				to.Children(func() { widgets.Icon("arrow-up-right", 14, widgets.Muted) })
				to.OnClick(func() {
					app.Md.OnLink(src.Ref)
				})
			}
		})
		ui.Show(isOpen, func() {
			ui.Column().Key("body").Style(s.Width(s.Fill), s.MinWidth(0), s.Background(widgets.Subtle), s.Radius(8), s.Padding(10, 12), widgets.FoldReveal).Children(func() {
				app.threadMessage(m)
			})
		})
	})
}

// sourceLabel says who sent a message: the conversation by its title, the
// automation by its name.
func (app *View) sourceLabel(src *model.MessageSource) string {
	switch src.Kind {
	case model.SourceThread:
		// The conversation's title as it is now, else as it was sent.
		title := src.Title
		if ref, ok := model.ParseThreadURL(src.Ref); ok {
			if t := app.ReferenceTitle(ref); t != tr("Session unavailable") {
				title = t
			}
		}
		if title == "" {
			return tr("From another conversation")
		}
		return fmt.Sprintf(tr("From %s"), title)
	case model.SourceAutomation:
		if src.Title == "" {
			return tr("From an automation")
		}
		return fmt.Sprintf(tr("From automation %s"), src.Title)
	case model.SourceRetry:
		return tr("Continued after an error")
	}
	return tr("Not sent by you")
}
