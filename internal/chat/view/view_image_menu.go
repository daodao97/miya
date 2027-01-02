package view

import (
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func (app *View) imageContextMenu(el ui.Element, src string, img ui.ImageSource) {
	if app.CopyImage == nil || src == "" {
		return
	}
	c := ui.Current()
	el.ContextMenu(func(menu *ui.Menu) {
		menu.Item(tr("Copy image")).OnClick(func() { app.CopyImage(c, src, img) })
	})
}

// MarkdownImageBlock adds an image menu to the paragraphs that the Markdown
// renderer displays as pictures, while leaving the surrounding text selectable.
func (app *View) MarkdownImageBlock(doc *parser.Document, index int) bool {
	if app.CopyImage == nil || app.Md.LoadImage == nil || doc.Block(index).Kind != parser.Paragraph {
		return false
	}
	inlines := doc.Inlines(index)
	var images []parser.Inline
	for i := 0; i < len(inlines); i = inlines[i].Next {
		node := inlines[i]
		switch node.Kind {
		case parser.Image:
			if node.Pending || node.Dest == "" {
				return false
			}
			node.Text = parser.PlainText(inlines[i+1 : node.Next])
			images = append(images, node)
		case parser.SoftBreak, parser.LineBreak:
		case parser.Text:
			if strings.TrimSpace(node.Text) != "" {
				return false
			}
		default:
			return false
		}
	}
	if len(images) == 0 {
		return false
	}
	size := ui.Untrack(ui.Current().Theme).FontSize
	if app.Md.Theme != nil && app.Md.Theme.FontSize > 0 {
		size = app.Md.Theme.FontSize
	}
	ui.Column().Style(s.Gap(size*0.5), s.Align(s.Start)).Children(func() {
		for _, ref := range images {
			app.markdownPicture(ref, size)
		}
	})
	return true
}

func (app *View) markdownPicture(ref parser.Inline, size float32) {
	load := app.Md.LoadImage
	image := ui.NewAsync(nil, func(ctx context.Context, _ string) (ui.ImageSource, error) {
		img, _ := load(ctx, ref.Dest)
		return img, nil
	})
	placeholder := func() {
		label := ref.Text
		if label == "" {
			label = tr("Image")
		}
		ui.Row().Style(s.Padding(size*0.5, size*0.75), s.Radius(size*0.3), s.Background(s.Palette.Surface)).
			Role(ui.RoleImage).Label(label).Children(func() {
			ui.Text(label).Style(s.FontSize(size*0.875), s.TextColor(s.Palette.TextMuted))
		})
	}
	ui.Loading(placeholder, func() {
		ui.DynamicOn(image.Get, func(img ui.ImageSource) {
			if img == nil {
				placeholder()
				return
			}
			picture := ui.Image(func() ui.ImageSource { return img }).Fit(ui.Contain)
			picture.Style(s.MaxWidth(s.Percent(100)), s.Radius(size*0.3)).Label(ref.Text)
			if w, h := ui.ImageSize(img); w > 0 && h > 0 {
				picture.Style(s.Height(s.Auto), s.AspectRatio(w/h))
			}
			if ref.Title != "" {
				picture.Tooltip(ref.Title)
			}
			app.imageContextMenu(picture.Element, ref.Dest, img)
		})
	})
}
