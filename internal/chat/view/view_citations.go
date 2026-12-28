package view

import (
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	msgfmt "miya/internal/chat/presentation"
	"miya/internal/widgets"
)

// citationBlock renders top-level paragraphs made exclusively of Codex file
// citation directives (`:codex-file-citation{...}`) as native clickable file
// cards on both desktop and mobile.
func (app *View) citationBlock(doc *parser.Document, index int) bool {
	b := doc.Block(index)
	if b.Kind != parser.Paragraph || b.Parent != 0 {
		return false
	}
	citations, ok := msgfmt.ParseStandaloneCitations(doc.Lines(index))
	if !ok || len(citations) == 0 {
		return false
	}
	gap := float32(6)
	if app.Mobile {
		gap = 8
	}
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(gap), s.Margin(4, 0, 2, 0)).Children(func() {
		for i, cit := range citations {
			app.fileCitationCard(i, cit)
		}
	})
	return true
}

func (app *View) fileCitationCard(idx int, cit msgfmt.FileCitation) {
	c := ui.Current()
	dest := cit.LinkDest()
	name := cit.DisplayName()
	meta := cit.MetaSummary()
	icon := cit.IconName()

	bg := widgets.Subtle
	hoverBg := widgets.Hover
	pressedBg := widgets.Pressed
	radius := float32(10)
	borderW := float32(1)
	padV, padH := float32(10), float32(12)
	minH := float32(46)
	iconBox := float32(34)
	iconSize := float32(17)
	titleSize := float32(13)
	metaSize := float32(11)
	gap := float32(10)
	if app.Mobile {
		bg = widgets.Bubble
		hoverBg = widgets.Bubble
		pressedBg = widgets.Line
		radius = 14
		borderW = 0.5
		padV, padH = 12, 14
		minH = 56
		iconBox = 38
		iconSize = 19
		titleSize = 15
		metaSize = 12
		gap = 12
	}

	card := ui.ButtonBase().Key(idx).Style(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Width(s.Fill),
		s.MinWidth(0),
		s.MinHeight(minH),
		s.Padding(padV, padH),
		s.Gap(gap),
		s.Radius(radius),
		s.Background(bg),
		s.BorderWidth(borderW),
		s.BorderColor(widgets.Line),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(hoverBg)),
		s.Pressed(s.Background(pressedBg)),
	).Role(ui.RoleButton).Label(name).Tooltip(cit.Path)
	if !app.Mobile {
		card.Style(s.MaxWidth(460))
	}
	card.Children(func() {
		ui.Box().Style(
			s.Width(iconBox), s.Height(iconBox), s.NoShrink(true),
			s.Radius(9), s.Background(widgets.Accent.Alpha(0.12)),
			s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			widgets.Icon(icon, iconSize, widgets.LinkInk)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			title := ui.Text(name).Style(
				s.FontSize(titleSize),
				s.FontWeight(500),
				s.TextColor(widgets.Ink),
				s.LineHeight(1.3),
			)
			if app.Mobile {
				title.Style(s.MaxLines(2), s.Ellipsis("…"))
			} else {
				title.Style(s.SingleLine(true), s.Ellipsis("…"))
			}
			if meta != "" {
				ui.Text(meta).Style(
					s.FontSize(metaSize),
					s.TextColor(widgets.Muted),
					s.SingleLine(true),
					s.Ellipsis("…"),
					widgets.TabularNums,
				)
			}
		})
		widgets.Icon("chevron-right", 15, widgets.Muted).Style(s.NoShrink(true))
	})
	card.OnClick(func() {
		if app.Md.OnLink != nil && dest != "" {
			app.Md.OnLink(dest)
		}
	})
	card.ContextMenu(func(menu *ui.Menu) {
		if app.Md.OnLink != nil && dest != "" {
			menu.Item(tr("Open")).OnClick(func() {
				app.Md.OnLink(dest)
			})
		}
		if !app.Mobile && app.RevealFile != nil && dest != "" {
			menu.Item(tr("Show in folder")).OnClick(func() {
				app.RevealFile(dest)
			})
		}
		menu.Item(tr("Copy path")).OnClick(func() {
			c.WriteClipboard(app.resolvedCitationPath(cit, dest))
		})
	})
}

func (app *View) resolvedCitationPath(cit msgfmt.FileCitation, dest string) string {
	cwd := ""
	if app.C != nil {
		cwd = app.C.ViewThread().Project
	}
	if cwd != "" && dest != "" {
		if rel, ok := msgfmt.LocalFileLink(cwd, dest); ok {
			return filepath.Clean(filepath.Join(cwd, rel))
		}
	}
	return cit.Path
}
