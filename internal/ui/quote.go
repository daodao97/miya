package desktopui

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// quoteMenu is the item a message's text adds to its context menu: what is
// selected in it goes to the composer as a quote, to reply to.
func (app *App) quoteMenu(m *ui.Menu, selection string) {
	m.Separator()
	m.Item(tr("Quote in Reply")).Disabled(strings.TrimSpace(selection) == "").OnClick(func() {
		defer app.Bump()
		app.quoteInReply(selection)
	})
}

// quoteInReply puts selection in the composer as a Markdown quote, after
// what is written there, with the caret under it.
func (app *App) quoteInReply(selection string) {
	if app.C.Current().ReadOnly {
		return
	}
	draft := quotedDraft(app.C.State().Draft(), selection)
	app.C.RememberDraft(draft)
	app.Complete.Input.SetRaw(draft)
	app.focusComposer = true
	app.Bump()
}

// quotedDraft is draft with selection quoted after it, and an empty line
// for the reply.
func quotedDraft(draft, selection string) string {
	lines := strings.Split(strings.TrimSpace(selection), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight("> "+l, " ")
	}
	quote := strings.Join(lines, "\n") + "\n\n"
	if draft = strings.TrimRight(draft, "\n "); draft != "" {
		return draft + "\n\n" + quote
	}
	return quote
}
