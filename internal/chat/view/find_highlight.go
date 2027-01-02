package view

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"miya/internal/widgets"
)

// Keep the renderer mounted when navigating. In particular a streaming reply
// must not replay from the start when a different paragraph is selected.
func (app *View) findMarkdown(key any, base *markdown.Options) *markdown.Options {
	f := app.find
	if f == nil {
		return base
	}
	if (base == &app.Md || base == &app.assistantMd) && app.Translate != nil {
		app.hookTranslateLinks()
		if base == &app.assistantMd {
			app.assistantMarkdown()
		}
	}
	// Options owns a sync.Map and must not be copied after first use.
	o := &markdown.Options{
		Theme: base.Theme, Menu: base.Menu, OnLink: base.OnLink, LinkMenu: base.LinkMenu,
		LinkIcon: base.LinkIcon, LinkColor: base.LinkColor, CodeLink: base.CodeLink, LoadImage: base.LoadImage,
		Reveal: base.Reveal, Code: base.Code,
	}
	selected := ui.NewMemo(func() int {
		if hit := f.active.Get(); hit.key == key {
			return hit.block
		}
		return 0
	})
	o.Block = func(doc *parser.Document, i int) bool {
		switch doc.Block(i).Kind {
		case parser.Paragraph, parser.Heading, parser.HTMLBlock, parser.MathBlock:
			ui.Show(func() bool { return selected.Get() == i }, func() { f.markBlock(doc, i) })
		case parser.Table:
			// Cells are not separate block hooks in the Markdown renderer.
			end := doc.Block(i).Next
			ui.Dynamic(func() {
				if block := selected.Get(); i < block && block < end {
					f.markRect(ui.Rect{}, true)
				}
			})
		}
		return base.Block != nil && base.Block(doc, i)
	}
	o.CodeBlock = func(b *markdown.CodeBlockView) {
		ui.Show(func() bool {
			hit := f.active.Get()
			return hit.key == key && hit.codeLine != 0 && hit.codeLine == b.SourceLine()
		}, func() { f.markCode(b) }, func() { markdown.DefaultCodeBlock(b) })
	}
	return o
}

// The highlight must be inside the code's horizontal scroll container.
func (f *conversationFind) markCode(b *markdown.CodeBlockView) {
	c := ui.Current()
	th := markdown.DefaultTheme(ui.Untrack(c.Theme))
	em := th.FontSize
	pad := em * th.CodeBlockPadding
	ui.Column().Style(s.Background(th.CodeBlockBackground), s.BorderWidth(1), s.BorderColor(th.CodeBlockBorder), s.Radius(th.CodeBlockRadius), s.Overflow(s.Clip)).Role(ui.RoleGroup).Label(b.Language).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Padding(.35*em, .4*em, 0, pad)).Children(func() {
			ui.Text(b.Language).Style(s.FontSize(.8*em), s.TextColor(th.Muted)).Unselectable()
			ui.Spacer()
			b.CopyButton()
		})
		b.Body().Children(func() {
			ui.Dynamic(func() {
				hit := f.active.Get()
				text := strings.TrimSuffix(b.Code(), "\n")
				st := s.Of(s.Font(th.CodeFont), s.FontSize(em*th.CodeSize), s.LineHeight(th.CodeLineHeight), s.TabSize(4))
				layout := c.ShapeText(text, st, 0)
				for _, r := range layout.Selection(hit.start, hit.end) {
					f.markRect(ui.Rect{X: pad + r.X, Y: pad + layout.Height - r.Y - r.H, W: r.W, H: r.H}, false)
				}
			})
		})
	})
}

// Measure only the matching block. Inserting markup in the source would
// alter copied text, break links and show literal tags in fenced code.
func (f *conversationFind) markBlock(doc *parser.Document, i int) {
	c := ui.Current()
	th := markdown.DefaultTheme(ui.Untrack(c.Theme))
	block := doc.Block(i)
	fontSize := th.FontSize
	textStyle := s.Of(s.Font(th.Font), s.FontSize(fontSize), s.LineHeight(th.LineHeight))
	var spans []ui.Span

	switch block.Kind {
	case parser.Paragraph, parser.Heading:
		if block.Kind == parser.Heading {
			h := th.Headings[block.Level-1]
			fontSize *= h.Size
			textStyle = s.Of(textStyle, s.FontSize(fontSize), s.FontWeight(h.Weight))
		}
		spans = findInlineSpans(doc.Inlines(i), fontSize, th)
	case parser.MathBlock, parser.HTMLBlock:
		textStyle = s.Of(textStyle, s.Font(th.CodeFont), s.FontSize(fontSize*th.CodeSize))
		spans = []ui.Span{{Text: strings.TrimRight(doc.Lines(i), "\n")}}
	default:
		return
	}
	layer := ui.Box().IgnoreInput(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0))
	size := layer.Size()
	layer.Children(func() {
		ui.Dynamic(func() {
			width := size.Get().Width
			if width <= 0 {
				return
			}
			hit := f.active.Get()
			layout := c.ShapeRichText(spans, textStyle, width)
			for _, r := range layout.Selection(hit.start, hit.end) {
				f.markRect(ui.Rect{X: r.X, Y: layout.Height - r.Y - r.H, W: r.W, H: r.H}, false)
			}
		})
	})
}

func (f *conversationFind) markRect(r ui.Rect, whole bool) {
	mark := ui.Box().IgnoreInput(true).Style(s.Position(s.Absolute), s.Left(r.X), s.Bottom(r.Y), s.Radius(3))
	if whole {
		mark.Style(s.Right(0), s.Top(0), s.Background(widgets.FocusShadow))
	} else {
		mark.Style(s.Width(r.W), s.Height(r.H), s.Background(widgets.Accent.Alpha(.32)))
	}
	if f.reveal {
		f.reveal = false
		mark.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Center})
	}
}

func findInlineSpans(in []parser.Inline, size float32, th *markdown.Theme) []ui.Span {
	var spans []ui.Span
	var strong, em int
	for i, n := range in {
		switch n.Kind {
		case parser.Strong:
			strong = n.Next
			continue
		case parser.Emphasis:
			em = n.Next
			continue
		}
		st := s.Attr{}
		if i < strong {
			st = s.FontWeight(th.StrongWeight)
		}
		if i < em {
			st = s.Of(st, s.Italic(true))
		}
		if n.Kind == parser.Code {
			st = s.Of(st, s.Font(th.CodeFont), s.FontSize(size*th.CodeSize))
		}
		if text := parser.PlainText(in[i : i+1]); text != "" {
			spans = append(spans, ui.Span{Text: text, Style: st})
		}
	}
	return spans
}
