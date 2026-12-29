package view

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/widgets"
)

func (app *View) questionAnswerCard(m model.Message) {
	c := ui.Current()
	card := m.QuestionAnswer
	if card == nil || len(card.Items) == 0 {
		if text := strings.TrimSpace(m.Content); text != "" {
			ui.Text(msgfmt.NativeText(text)).Style(s.Width(s.Fill), s.FontSize(app.bodyFontSize(c)), s.TextColor(widgets.Muted)).Selectable()
		}
		return
	}

	bg := widgets.Panel
	borderW := float32(1)
	radius := float32(12)
	padV, padH := float32(10), float32(14)
	headerSize := float32(12)
	questionSize := float32(12)
	answerSize := app.bodyFontSize(c)
	iconSize := float32(14)
	checkSize := float32(13)
	checkTop := float32(3)
	if app.Mobile {
		bg = widgets.Bubble
		borderW = 0.5
		radius = 14
		padV, padH = 12, 14
		headerSize = 13
		questionSize = 13
		answerSize = 15
		iconSize = 15
		checkSize = 15
		checkTop = 3
	}

	title := tr("Your answer")
	if len(card.Items) > 1 {
		title = tr("Your answers")
	}
	tint := widgets.LinkInk
	if card.Skipped {
		tint = widgets.Muted
	}

	ui.Column().Style(
		s.Width(s.Fill), s.MinWidth(0),
		s.Background(bg),
		s.BorderWidth(borderW), s.BorderColor(widgets.Line),
		s.Radius(radius),
		s.Padding(padV, padH),
		s.Gap(10),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(0, 0, 2, 0)).Children(func() {
			widgets.Icon("message-circle", iconSize, tint)
			ui.Text(title).Style(s.Grow(1), s.MinWidth(0), s.FontSize(headerSize), s.FontWeight(600), s.TextColor(widgets.Ink))
			if card.Skipped {
				ui.Text(tr("Skipped")).Style(s.NoShrink(true), s.FontSize(headerSize), s.FontWeight(500), s.TextColor(widgets.Muted))
			}
		})

		for i, item := range card.Items {
			if i > 0 {
				ui.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(widgets.Line))
			}
			ui.Column().Key(i).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
				if item.Header != "" && item.Header != item.Question {
					ui.Text(msgfmt.NativeText(item.Header)).Style(s.Width(s.Fill), s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.Muted))
				}
				if item.Question != "" {
					ui.Text(msgfmt.NativeText(item.Question)).Style(s.Width(s.Fill), s.FontSize(questionSize), s.LineHeight(1.45), s.TextColor(widgets.Muted)).Selectable()
				}
				if card.Skipped || len(item.Answers) == 0 {
					if !card.Skipped {
						ui.Text(tr("Skipped")).Style(s.FontSize(questionSize), s.TextColor(widgets.Muted))
					}
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4), s.Padding(2, 0, 0, 0)).Children(func() {
					for j, ans := range item.Answers {
						ui.Row().Key(j).Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(6)).Children(func() {
							ui.Box().Style(s.Padding(checkTop, 0, 0, 0), s.NoShrink(true)).Children(func() {
								widgets.Icon("check", checkSize, widgets.LinkInk)
							})
							ui.Text(msgfmt.NativeText(ans)).Style(s.Grow(1), s.MinWidth(0), s.FontSize(answerSize), s.FontWeight(500), s.LineHeight(1.45), s.TextColor(widgets.Ink)).Selectable()
						})
					}
				})
			})
		}
	})
}
