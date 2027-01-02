package view

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	chattext "miya/internal/chat/text"
	"miya/internal/widgets"
)

// turnFilesView is the line under a reply that changed files: its files and
// lines added and removed, opening to a row a file, which opens to its diff.
func (app *View) turnFilesView(g msgfmt.MessageGroup, rows *ListHandle, im bool) {
	if len(g.Files) == 0 {
		return
	}
	key := strconv.Itoa(g.ID)
	isOpen := func() bool { return app.isFileOpen(key) }
	height := app.activityRowHeight()
	label := fmt.Sprintf(tr("%d files changed"), len(g.Files))
	if len(g.Files) == 1 {
		label = filepath.Base(g.Files[0].Path)
	}
	col := ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(2))
	if im && !app.Mobile && slices.ContainsFunc(g.Messages, func(m model.Message) bool { return m.Role == "assistant" }) {
		col.Style(s.Padding(0, 0, 0, 41))
	}
	col.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(4)).Children(func() {
			header := widgets.Quiet().Key("header").Style(s.Height(height), s.MaxWidth(s.Percent(100)), s.MinWidth(0), s.Shrink(1), s.Padding(0, 0), s.Gap(6), s.AlignSelf(s.Start), widgets.HoverColors).
				Role(ui.RoleDisclosure).Expanded(isOpen).Label(label)
			header.Children(func() {
				widgets.Icon("file-diff", 14, widgets.Muted)
				widgets.MutedText(label).Style(s.MinWidth(0), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"))
				diffStatsView(msgfmt.FilesStats(g.Files), false)
				app.Chevron(isOpen)
			})
			if len(g.Files) == 1 {
				header.Tooltip(g.Files[0].Path)
			}
			header.OnClick(func() {
				holdList(rows)
				app.toggleFileOpen(key)
			})
			if len(g.Files) == 1 && app.OpenFileInGit != nil {
				filePath := g.Files[0].Path
				gitBtn := widgets.Quiet().Key("open-git-single").Label(tr("Review in Git")).Tooltip(tr("Review in Git")).
					Style(s.Width(24), s.Height(24), s.Padding(0), s.Justify(s.Center), s.NoShrink(true), widgets.HoverColors)
				gitBtn.Children(func() { widgets.Icon("arrow-up-right", 13, widgets.Muted) })
				gitBtn.OnClick(func() { app.OpenFileInGit(filePath) })
			}
		})
		ui.Show(isOpen, func() {
			if len(g.Files) == 1 {
				// The line names the one file: it opens to its diff.
				if f := g.Files[0]; f.Diff != "" {
					ui.Column().Key("diff").Style(s.Width(s.Fill), s.Padding(0, 0, 4, 20), widgets.FoldReveal).Children(func() { diffView(f.Diff) })
				}
				return
			}
			ui.Column().Key("files").Style(s.Width(s.Fill), s.Gap(2), widgets.FoldReveal).Children(func() { app.turnFileRows(g, key, height, rows) })
		})
	})
}

// turnFileRows are the files of a reply, each opening to its diff.
func (app *View) turnFileRows(g msgfmt.MessageGroup, key string, height float32, rows *ListHandle) {
	for _, f := range g.Files {
		f := f
		fileKey := key + ":" + f.Path
		isShown := func() bool { return app.isFileOpen(fileKey) }
		ui.Row().Key(fileKey + ":wrap").Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(4)).Children(func() {
			row := widgets.Quiet().Key(fileKey).Style(s.Grow(1), s.MinWidth(0), s.Height(height), s.Padding(0, 8, 0, 20), s.Gap(8), widgets.HoverColors).
				Role(ui.RoleDisclosure).Expanded(isShown).Label(f.Path).Tooltip(f.Path)
			row.Children(func() {
				ui.Text(filepath.Base(f.Path)).Style(s.FontSize(12), s.TextColor(widgets.Ink), s.NoShrink(true), s.SingleLine(true))
				if dir := filepath.Dir(f.Path); dir != "." {
					ui.Text(chattext.ShortPath(dir)).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.MinWidth(0), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"))
				}
				ui.Spacer()
				diffStatsView(f.Stats, false)
			})
			row.OnClick(func() {
				if f.Diff != "" {
					holdList(rows)
					app.toggleFileOpen(fileKey)
				}
			})
			if app.OpenFileInGit != nil {
				gitBtn := widgets.Quiet().Key(fileKey + ":git").Label(tr("Review in Git")).Tooltip(tr("Review in Git")).
					Style(s.Width(24), s.Height(24), s.Padding(0), s.Justify(s.Center), s.NoShrink(true), widgets.HoverColors)
				gitBtn.Children(func() { widgets.Icon("arrow-up-right", 13, widgets.Muted) })
				gitBtn.OnClick(func() { app.OpenFileInGit(f.Path) })
			}
		})
		ui.Show(func() bool { return isShown() && f.Diff != "" }, func() {
			ui.Column().Key(fileKey+":diff").Style(s.Width(s.Fill), s.Padding(0, 0, 4, 20), widgets.FoldReveal).Children(func() { diffView(f.Diff) })
		})
	}
}
