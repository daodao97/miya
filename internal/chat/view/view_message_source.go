package view

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/widgets"
)

// sourceMessage shows a message the person did not write as one quiet line
// on the left saying who sent it, which opens to the message: it is not
// drawn as the person's own bubble. A message from another conversation
// has a way there.
func (app *View) sourceMessage(c *ui.Context, g msgfmt.MessageGroup, src *model.MessageSource) {
	m := g.Messages[0]
	open := app.Open[m.ID]
	height := float32(28)
	if app.Mobile {
		height = 44
	}
	label := app.sourceLabel(src)
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		if g.ShowTimestamp {
			ui.Text(c, msgfmt.FormatMessageTimestamp(g.Timestamp)).AlignSelf(ui.Start).TextColor(widgets.Muted).FontSize(11)
		}
		ui.Row(c).MinWidth(0).Gap(2).AlignItems(ui.Center).Children(func() {
			row := widgets.Quiet(c.Key("from")).Height(height).PaddingX(0).Gap(6).MinWidth(0).Shrink(1).
				Role(ui.RoleDisclosure).Expanded(open).Label(label).Transition(widgets.HoverColors)
			row.Children(func() {
				widgets.MutedText(c, label).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…")
				app.Chevron(c, open)
			})
			if row.Clicked() {
				app.Open[m.ID] = !open
				app.holdPlace()
			}
			if src.Kind == model.SourceThread && src.Ref != "" && app.Md.OnLink != nil {
				to := widgets.Quiet(c.Key("go")).Size(height, height).PaddingX(4).Justify(ui.Center).
					Label(tr("Go to the conversation")).Tooltip(tr("Go to the conversation")).Transition(widgets.HoverColors)
				to.Children(func() { widgets.Icon(c, "arrow-up-right", 14, widgets.Muted) })
				if to.Clicked() {
					app.Md.OnLink(src.Ref)
				}
			}
		})
		if open {
			ui.Column(c.Key("body")).FillWidth().MinWidth(0).Transition(widgets.FoldReveal).Background(widgets.Subtle).Radius(8).Padding(10, 12).Children(func() {
				app.threadMessage(c, m)
			})
		}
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
