package view

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"miya/internal/openui"
	openuirender "miya/internal/openui/render"
)

// assistantMarkdown returns the Markdown options for assistant and bot replies,
// rendering fenced ```openui / ```oui / ```openui-lang blocks as native MyGo
// interactive UI and standalone `:codex-file-citation` directives as file cards,
// while leaving user-authored fenced blocks as literal code.
func (app *View) assistantMarkdown() *markdown.Options {
	if !app.openUIHooked {
		app.openUIHooked = true
		hook := app.renderOpenUICodeBlock
		app.assistantMd.Code = map[string]func(*markdown.CodeBlockView){
			"openui":      hook,
			"oui":         hook,
			"openui-lang": hook,
		}
	}
	app.assistantMd.Theme = app.Md.Theme
	app.assistantMd.Extensions = app.Md.Extensions
	app.assistantMd.PreserveLineBreaks = app.Md.PreserveLineBreaks
	app.assistantMd.OnLink = app.Md.OnLink
	app.assistantMd.LinkMenu = app.Md.LinkMenu
	app.assistantMd.Menu = app.Md.Menu
	app.assistantMd.Preview = app.Md.Preview
	app.assistantMd.LinkIcon = app.Md.LinkIcon
	app.assistantMd.LinkColor = app.Md.LinkColor
	app.assistantMd.OnTask = app.Md.OnTask
	app.assistantMd.Resolve = app.Md.Resolve
	app.assistantMd.CodeLink = app.Md.CodeLink
	app.assistantMd.LoadImage = app.Md.LoadImage
	baseBlock := app.Md.Block
	app.assistantMd.Block = func(doc *parser.Document, index int) bool {
		if app.citationBlock(doc, index) {
			return true
		}
		return baseBlock != nil && baseBlock(doc, index)
	}
	app.assistantMd.Reveal = app.Md.Reveal
	return &app.assistantMd
}

// SetMarkdownImage publishes a decoded image to both standard and assistant
// Markdown option sets so mounted views display it immediately.
func (app *View) SetMarkdownImage(url string, src ui.ImageSource) {
	app.Md.SetImage(url, src)
	app.assistantMd.SetImage(url, src)
}

func (app *View) isDarkTheme() bool {
	if app.Theme != nil {
		return app.Theme.Background.R < 128
	}
	if th := ui.Untrack(ui.Current().Theme); th != nil {
		return th.Background.R < 128
	}
	return false
}

func (app *View) renderOpenUICodeBlock(b *markdown.CodeBlockView) {
	c := ui.Current()
	showNative := func() bool {
		if b.Open() {
			return true
		}
		prog := openui.Parse(b.Code(), false)
		_, ok := prog.Defs["root"]
		return ok
	}
	ui.Show(showNative, func() {
		openuirender.View(b.Code, b.Open, openuirender.Options{
			Mobile:    app.Mobile,
			Dark:      app.isDarkTheme,
			OnPrompt:  app.OnPrompt,
			LoadImage: app.Md.LoadImage,
			OnOpenURL: func(dest string) {
				if app.Md.OnLink != nil && app.Md.OnLink(dest) {
					return
				}
				if ui.SafeToOpen(dest) {
					go mygo.Shell.OpenExternal(dest)
				}
			},
			OnCopy: func(text string) {
				c.WriteClipboard(text)
				if app.SetNotice != nil {
					app.SetNotice(tr("Copied"))
				}
			},
			Markdown: func(src string) {
				markdown.View(src, &app.Md)
			},
		})
	}, func() {
		markdown.DefaultCodeBlock(b)
	})
}
