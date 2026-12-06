package widgets

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	projectgit "miya/internal/project/git"
	"miya/locales"
)

type GitChangesState struct {
	Source     projectgit.DiffSource
	Snapshot   *projectgit.DiffSnapshot
	Busy       bool
	Error      string
	Path       string
	SideNote   string
	View       *editor.DiffState
	sourceName string
}

func (s *GitChangesState) SetError(message string) {
	if s.Snapshot != nil {
		message = locales.T("Refresh failed: ") + message
	}
	s.Error = message
}

func (s *GitChangesState) SetSnapshot(snap projectgit.DiffSnapshot) int {
	previous := s.Path
	s.Snapshot, s.Error = &snap, ""
	s.Path, s.SideNote, s.View = "", "", nil
	for i, file := range snap.Files {
		if file.Path == previous {
			return i
		}
	}
	if len(snap.Files) > 0 {
		return 0
	}
	return -1
}

// SelectFile resets the preview and reports whether text needs to be loaded.
func (s *GitChangesState) SelectFile(i int) bool {
	if s.Snapshot == nil || i < 0 || i >= len(s.Snapshot.Files) {
		return false
	}
	file := s.Snapshot.Files[i]
	s.Path, s.SideNote, s.View = file.Path, "", nil
	if file.Binary {
		s.SideNote = locales.T("Binary file; no diff available")
		return false
	}
	return true
}

func (s *GitChangesState) SetSides(old, new string) {
	lang := editor.LanguageFor(s.Path)
	before, after := editor.NewBuffer(old), editor.NewBuffer(new)
	before.SetLanguage(lang)
	after.SetLanguage(lang)
	s.View = &editor.DiffState{Old: before, New: after, Layout: editor.DiffUnified}
}

func gitBar(c *ui.Context, touch bool) ui.Element {
	row := ui.Row(c).FillWidth().Shrink(0).Padding(0, 10).Gap(4).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(Line)
	if touch {
		return row.MinHeight(44)
	}
	return row.Height(38)
}

func gitRefresh(c *ui.Context, touch bool) ui.Element {
	button := ToolButton(c, "refresh", locales.T("Refresh"))
	if touch {
		button.Size(44, 44)
	}
	return button
}

func GitHeader(c *ui.Context, root string, status projectgit.RepoStatus, touch bool) {
	if !status.IsRepo {
		return
	}
	gitBar(c, touch).Children(func() {
		ui.Text(c, filepath.Base(root)).FontSize(12).FontWeight(600).MinWidth(0).MaxWidthPercent(45).
			SingleLine().Ellipsis("…").Tooltip(root)
		ui.Box(c).Width(1).Height(14).Shrink(0).MarginX(3).Background(Line)
		icon := "git-branch"
		if status.Detached && status.Tag == "" {
			icon = "git-commit"
		}
		Icon(c, icon, 14, Muted).Shrink(0)
		ui.Text(c, status.HeadLabel()).FontSize(12).FontWeight(600).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(GitSummary(status))
		if status.Upstream != "" {
			ui.Text(c, status.Upstream).MinWidth(0).SingleLine().Ellipsis("…").FontSize(11).TextColor(Muted)
		}
		ui.Spacer(c)
		if status.Ahead > 0 {
			ui.Text(c, fmt.Sprintf("↑%d", status.Ahead)).FontSize(11).TextColor(Success).Shrink(0)
		}
		if status.Behind > 0 {
			ui.Text(c, fmt.Sprintf("↓%d", status.Behind)).FontSize(11).TextColor(WarnInk).Shrink(0)
		}
	})
}

func GitTabs(c *ui.Context, view *int, touch, refreshDisabled bool, refresh func()) {
	gitBar(c, touch).Children(func() {
		tabs := ui.Segmented(c.Key("git-view"), view, locales.T("Changes"), locales.T("Worktrees")).Label(locales.T("Git"))
		if touch {
			tabs.MinHeight(44)
		}
		if *view == 1 {
			ui.Spacer(c)
			if gitRefresh(c.Key("refresh-worktrees"), touch).Disabled(refreshDisabled).Clicked() {
				refresh()
			}
		}
	})
}

func gitMessage(c *ui.Context, title, detail string) {
	ui.Column(c).FillWidth().Grow(1).AlignItems(ui.Center).Justify(ui.Center).Gap(6).Padding(24).Children(func() {
		ui.Text(c, title).FontWeight(500).Wrap().TextAlign(ui.Center)
		if detail != "" {
			ui.Text(c, detail).FontSize(12).TextColor(Muted).Wrap().TextAlign(ui.Center)
		}
	})
}

func GitChanges(c *ui.Context, p *GitChangesState, touch bool, refresh func(), openFile func(int)) {
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
		gitBar(c.Key("review"), touch).Children(func() {
			names := projectgit.DiffSourceNames()
			p.sourceName = names[p.Source]
			source := ui.Select(c.Key("source"), &p.sourceName, names).Label(locales.T("Review source")).FontSize(12)
			if touch {
				source.MinHeight(44).MinWidth(0).MaxWidthPercent(48)
			}
			if source.Changed() {
				for i, name := range names {
					if name == p.sourceName {
						p.Source = projectgit.DiffSource(i)
					}
				}
				p.Snapshot, p.View, p.Path, p.Error = nil, nil, "", ""
				refresh()
			}
			ui.Spacer(c)
			if p.Snapshot != nil {
				ui.Text(c, fmt.Sprintf(locales.T("%d files"), len(p.Snapshot.Files))).FontSize(11).TextColor(Muted)
				ui.Text(c, fmt.Sprintf("+%d", p.Snapshot.Added)).FontSize(11).TextColor(Success)
				ui.Text(c, fmt.Sprintf("−%d", p.Snapshot.Deleted)).FontSize(11).TextColor(Danger)
			}
			if p.Busy {
				ui.Spinner(c).FontSize(12)
			}
			if gitRefresh(c.Key("refresh"), touch).Clicked() {
				refresh()
			}
		})
		if p.Error != "" && p.Snapshot != nil {
			ui.Text(c, p.Error).FontSize(11).TextColor(Danger).Padding(4, 10).Wrap()
		}
		switch {
		case p.Snapshot == nil && p.Error != "":
			gitMessage(c, locales.T("Unable to read changes"), p.Error)
			return
		case p.Snapshot == nil:
			ui.Row(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Spinner(c)
				MutedText(c, locales.T("Loading changes…"))
			})
			return
		case len(p.Snapshot.Files) == 0:
			gitMessage(c, locales.T("No changes"), projectgit.DiffSourceNames()[p.Snapshot.Source]+locales.T(" is empty"))
			return
		}
		ui.Scroll(c.Key("changed-files")).MaxHeight(180).Shrink(0).Children(func() {
			ui.Column(c).FillWidth().Padding(4, 8).Gap(1).Children(func() {
				for i, f := range p.Snapshot.Files {
					if gitChangedFile(c.Key(f.Path), f, f.Path == p.Path, touch) {
						openFile(i)
					}
				}
			})
		})
		ui.Box(c).Height(1).Shrink(0).Background(Line)
		switch {
		case p.SideNote != "":
			gitMessage(c, path.Base(p.Path), p.SideNote)
		case p.View != nil:
			editor.DiffView(c.Key("diff:"+p.Path), p.View).Grow(1).FillWidth().Background(Canvas)
		default:
			ui.Row(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Children(func() { ui.Spinner(c) })
		}
	})
}

func gitChangedFile(c *ui.Context, f projectgit.ChangedFile, selected, touch bool) bool {
	height := float32(26)
	if touch {
		height = 44
	}
	row := Quiet(c).FillWidth().Height(height).Gap(6).PaddingX(6).Label(f.Path)
	if selected {
		row.Background(Chosen)
	}
	row.Children(func() {
		Icon(c, "file", 13, Muted)
		dir, name := path.Split(f.Path)
		ui.Text(c, name).MinWidth(0).MaxWidthPercent(60).SingleLine().Ellipsis("…").FontSize(12)
		ui.Text(c, strings.TrimSuffix(dir, "/")).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(11).TextColor(Muted)
		switch {
		case f.Binary:
			ui.Text(c, locales.T("Binary")).FontSize(11).TextColor(Muted)
		default:
			if f.Untracked {
				ui.Text(c, locales.T("New file")).FontSize(11).TextColor(Muted)
			}
			ui.Text(c, fmt.Sprintf("+%d", f.Added)).FontSize(11).TextColor(Success)
			ui.Text(c, fmt.Sprintf("−%d", f.Deleted)).FontSize(11).TextColor(Danger)
		}
	})
	return row.Clicked() && !selected
}
