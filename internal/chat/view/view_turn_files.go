package view

import (
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/egoist/mygo/ui"

	msgfmt "miya/internal/chat/presentation"
	chattext "miya/internal/chat/text"
	"miya/internal/widgets"
)

// turnFilesView is the line under a reply that changed files: its files and
// lines added and removed, opening to a row a file, which opens to its diff.
func (app *View) turnFilesView(c *ui.Context, g msgfmt.MessageGroup) {
	if len(g.Files) == 0 {
		return
	}
	if app.filesOpen == nil {
		app.filesOpen = map[string]bool{}
	}
	key := strconv.Itoa(g.ID)
	open := app.filesOpen[key]
	height := float32(28)
	if app.Mobile {
		height = 44
	}
	label := fmt.Sprintf(tr("%d files changed"), len(g.Files))
	if len(g.Files) == 1 {
		label = filepath.Base(g.Files[0].Path)
	}
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		header := widgets.Quiet(c.Key("header")).Height(height).PaddingX(0).Gap(6).AlignSelf(ui.Start).
			Role(ui.RoleDisclosure).Expanded(open).Label(label).Transition(widgets.HoverColors)
		header.Children(func() {
			widgets.Icon(c, "file-diff", 14, widgets.Muted)
			widgets.MutedText(c, label).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…")
			diffStatsView(c.Key("stats"), msgfmt.FilesStats(g.Files), false)
			app.Chevron(c, open)
		})
		if len(g.Files) == 1 {
			header.Tooltip(g.Files[0].Path)
		}
		if header.Clicked() {
			app.filesOpen[key] = !open
			app.holdPlace()
		}
		if !open {
			return
		}
		if len(g.Files) == 1 {
			// The line names the one file: it opens to its diff.
			if f := g.Files[0]; f.Diff != "" {
				ui.Column(c.Key("diff")).FillWidth().Padding(0, 0, 4, 20).Transition(widgets.FoldReveal).Children(func() { diffView(c, f.Diff) })
			}
			return
		}
		ui.Column(c.Key("files")).FillWidth().Gap(2).Transition(widgets.FoldReveal).Children(func() { app.turnFileRows(c, g, key, height) })
	})
}

// turnFileRows are the files of a reply, each opening to its diff.
func (app *View) turnFileRows(c *ui.Context, g msgfmt.MessageGroup, key string, height float32) {
	for _, f := range g.Files {
		fileKey := key + ":" + f.Path
		shown := app.filesOpen[fileKey]
		row := widgets.Quiet(c.Key(fileKey)).FillWidth().Height(height).Padding(0, 8, 0, 20).Gap(8).
			Role(ui.RoleDisclosure).Expanded(shown).Label(f.Path).Tooltip(f.Path).Transition(widgets.HoverColors)
		row.Children(func() {
			ui.Text(c, filepath.Base(f.Path)).FontSize(12).TextColor(widgets.Ink).Shrink(0).SingleLine()
			if dir := filepath.Dir(f.Path); dir != "." {
				ui.Text(c, chattext.ShortPath(dir)).FontSize(12).TextColor(widgets.Muted).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…")
			}
			ui.Spacer(c)
			diffStatsView(c.Key("stats"), f.Stats, false)
		})
		if row.Clicked() && f.Diff != "" {
			app.filesOpen[fileKey] = !shown
			app.holdPlace()
		}
		if shown && f.Diff != "" {
			ui.Column(c.Key(fileKey+":diff")).FillWidth().Padding(0, 0, 4, 20).Transition(widgets.FoldReveal).Children(func() { diffView(c, f.Diff) })
		}
	}
}
