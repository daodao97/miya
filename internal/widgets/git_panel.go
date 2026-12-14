package widgets

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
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
	ListScroll *ui.ScrollState
	sourceName *ui.Signal[string]
	rev        *ui.Signal[uint64]
}

func (s *GitChangesState) sigRev() *ui.Signal[uint64] {
	if s.rev == nil {
		s.rev = ui.NewSignal[uint64](0)
	}
	return s.rev
}

func (s *GitChangesState) sigSource() *ui.Signal[string] {
	names := projectgit.DiffSourceNames()
	want := names[s.Source]
	if s.sourceName == nil {
		s.sourceName = ui.NewSignal(want)
	}
	return s.sourceName
}

// Bump notifies views bound to this state that its fields changed.
func (s *GitChangesState) Bump() {
	s.sigRev().Update(func(v uint64) uint64 { return v + 1 })
}

func (s *GitChangesState) SetError(message string) {
	if s.Snapshot != nil {
		message = locales.T("Refresh failed: ") + message
	}
	s.Error = message
	s.Bump()
}

func (s *GitChangesState) SetSnapshot(snap projectgit.DiffSnapshot) int {
	previous := s.Path
	s.Snapshot, s.Error = &snap, ""
	s.Path, s.SideNote, s.View = "", "", nil
	s.Bump()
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
		s.Bump()
		return false
	}
	s.Bump()
	return true
}

func (s *GitChangesState) SetSides(old, new string) {
	lang := editor.LanguageFor(s.Path)
	before, after := editor.NewBuffer(old), editor.NewBuffer(new)
	before.SetLanguage(lang)
	after.SetLanguage(lang)
	s.View = &editor.DiffState{Old: before, New: after, Layout: editor.DiffUnified}
	s.Bump()
}

func gitBar(touch bool) ui.Element {
	heightAttr := style.Height(38)
	if touch {
		heightAttr = style.MinHeight(44)
	}
	return ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), heightAttr, style.Padding(0, 10), style.Gap(4), style.Align(style.Center), style.BorderColor(Line), style.BorderWidth(0, 0, 1, 0))
}

func gitRefresh(touch bool) ui.Element {
	button := ToolButton("refresh", locales.T("Refresh"))
	if touch {
		button.Style(style.Width(44), style.Height(44))
	}
	return button
}

func GitHeader(root string, status projectgit.RepoStatus, touch bool) {
	if !status.IsRepo {
		return
	}
	gitBar(touch).Children(func() {
		ui.Text(filepath.Base(root)).Style(style.FontSize(12), style.FontWeight(600), style.MinWidth(0), style.MaxWidth(style.Percent(45)), style.SingleLine(true), style.Ellipsis("…")).Tooltip(root)
		ui.Box().Style(style.Width(1), style.Height(14), style.NoShrink(true), style.Margin(0, 3, 0, 3), style.Background(Line))
		icon := "git-branch"
		if status.Detached && status.Tag == "" {
			icon = "git-commit"
		}
		Icon(icon, 14, Muted).Style(style.NoShrink(true))
		ui.Text(status.HeadLabel()).Style(style.FontSize(12), style.FontWeight(600), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).Tooltip(GitSummary(status))
		if status.Upstream != "" {
			ui.Text(status.Upstream).Style(style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(11), style.TextColor(Muted))
		}
		ui.Spacer()
		if status.Ahead > 0 {
			ui.Textf("↑%d", status.Ahead).Style(style.FontSize(11), style.TextColor(Success), style.NoShrink(true))
		}
		if status.Behind > 0 {
			ui.Textf("↓%d", status.Behind).Style(style.FontSize(11), style.TextColor(WarnInk), style.NoShrink(true))
		}
	})
}

func GitTabs(view *ui.Signal[int], touch bool, refreshDisabled func() bool, refresh func()) {
	gitBar(touch).Children(func() {
		tabs := ui.Segmented(view, locales.T("Changes"), locales.T("Worktrees")).Key("git-view").Label(locales.T("Git"))
		if touch {
			tabs.Style(style.MinHeight(44))
		}
		ui.Show(func() bool { return view.Get() == 1 }, func() {
			ui.Spacer()
			btn := gitRefresh(touch).OnClick(func() {
				refresh()
			})
			if refreshDisabled != nil {
				btn.Disabled(refreshDisabled)
			}
		})
	})
}

func gitMessage(title, detail string) {
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(6), style.Padding(24)).Children(func() {
		ui.Text(title).Style(style.FontWeight(500), style.TextAlign(style.Center))
		if detail != "" {
			ui.Text(detail).Style(style.FontSize(12), style.TextColor(Muted), style.TextAlign(style.Center))
		}
	})
}

func GitChanges(p *GitChangesState, touch bool, refresh func(), openFile func(int)) {
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
		gitBar(touch).Children(func() {
			names := projectgit.DiffSourceNames()
			sourceSig := p.sigSource()
			source := ui.Select(sourceSig, names).Key("source").Label(locales.T("Review source")).Style(style.FontSize(12))
			if touch {
				source.Style(style.MinHeight(44), style.MinWidth(0), style.MaxWidth(style.Percent(48)))
			}
			source.OnChange(func() {
				previous, chosen := p.Source, sourceSig.Peek()
				for i, name := range names {
					if name == chosen {
						p.Source = projectgit.DiffSource(i)
					}
				}
				if p.Source != previous && p.ListScroll != nil {
					p.ListScroll.ScrollTo(0, 0)
				}
				p.Snapshot, p.View, p.Path, p.Error = nil, nil, "", ""
				p.Bump()
				refresh()
			})
			ui.Spacer()
			ui.Dynamic(func() {
				_ = p.sigRev().Get()
				if p.Snapshot != nil {
					ui.Textf(locales.T("%d files"), len(p.Snapshot.Files)).Style(style.FontSize(11), style.TextColor(Muted))
					ui.Textf("+%d", p.Snapshot.Added).Style(style.FontSize(11), style.TextColor(Success))
					ui.Textf("−%d", p.Snapshot.Deleted).Style(style.FontSize(11), style.TextColor(Danger))
				}
				if p.Busy {
					ui.Spinner().Style(style.FontSize(12))
				}
			})
			gitRefresh(touch).OnClick(func() {
				refresh()
			})
		})
		ui.Dynamic(func() {
			_ = p.sigRev().Get()
			if p.Error != "" && p.Snapshot != nil {
				ui.Text(p.Error).Style(style.FontSize(11), style.TextColor(Danger), style.Padding(4, 10))
			}
			switch {
			case p.Snapshot == nil && p.Error != "":
				gitMessage(locales.T("Unable to read changes"), p.Error)
				return
			case p.Snapshot == nil:
				ui.Row().Style(style.Grow(1), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Spinner()
					MutedText(locales.T("Loading changes…"))
				})
				return
			case len(p.Snapshot.Files) == 0:
				gitMessage(locales.T("No changes"), projectgit.DiffSourceNames()[p.Snapshot.Source]+locales.T(" is empty"))
				return
			}
			ui.ScrollView().Key("changed-files").TrackScroll(p.ListScroll).Style(style.MaxHeight(180), style.NoShrink(true)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(4, 8), style.Gap(1)).Children(func() {
					for i, f := range p.Snapshot.Files {
						gitChangedFile(f, f.Path == p.Path, touch, func() {
							openFile(i)
						})
					}
				})
			})
			ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(Line))
			switch {
			case p.SideNote != "":
				gitMessage(path.Base(p.Path), p.SideNote)
			case p.View != nil:
				editor.DiffView(p.View).Key("diff:"+p.Path).Style(style.Grow(1), style.Width(style.Fill), style.Background(Canvas))
			default:
				ui.Row().Style(style.Grow(1), style.Justify(style.Center), style.Align(style.Center)).Children(func() { ui.Spinner() })
			}
		})
	})
}

func gitChangedFile(f projectgit.ChangedFile, selected, touch bool, onSelect func()) {
	height := float32(26)
	if touch {
		height = 44
	}
	row := Quiet().Key(f.Path).Style(style.Width(style.Fill), style.Height(height), style.Gap(6), style.Padding(0, 6, 0, 6)).Label(f.Path)
	if selected {
		row.Style(style.Background(Chosen))
	}
	row.Children(func() {
		Icon("file", 13, Muted)
		dir, name := path.Split(f.Path)
		ui.Text(name).Style(style.MinWidth(0), style.MaxWidth(style.Percent(60)), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(12))
		ui.Text(strings.TrimSuffix(dir, "/")).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(11), style.TextColor(Muted))
		switch {
		case f.Binary:
			ui.Text(locales.T("Binary")).Style(style.FontSize(11), style.TextColor(Muted))
		default:
			if f.Untracked {
				ui.Text(locales.T("New file")).Style(style.FontSize(11), style.TextColor(Muted))
			}
			ui.Textf("+%d", f.Added).Style(style.FontSize(11), style.TextColor(Success))
			ui.Textf("−%d", f.Deleted).Style(style.FontSize(11), style.TextColor(Danger))
		}
	})
	row.OnClick(func() {
		if !selected && onSelect != nil {
			onSelect()
		}
	})
}
