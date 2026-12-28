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
	bar := ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(6), style.Align(style.Center))
	if touch {
		return bar.Style(style.MinHeight(44), style.Padding(2, 16))
	}
	return bar.Style(style.Height(38), style.PaddingX(10), style.BorderColor(Line), style.BorderWidth(0, 0, 1, 0))
}

func gitFont(touch bool, desktop, phone float32) float32 {
	if !touch {
		return desktop
	}
	if scale := ui.Current().Preferences().TextScale; scale > 0 {
		return phone * scale
	}
	return phone
}

func GitHeader(root string, status projectgit.RepoStatus, touch bool) {
	if !status.IsRepo {
		return
	}
	nameSize := min(20, gitFont(touch, 12, 15))
	metaSize := min(18, gitFont(touch, 11, 13))
	gitBar(touch).Children(func() {
		ui.Text(filepath.Base(root)).Style(style.FontSize(nameSize), style.FontWeight(600), style.MinWidth(0), style.MaxWidth(style.Percent(45)), style.SingleLine(true), style.Ellipsis("…")).Tooltip(root)
		ui.Box().Style(style.Width(1), style.Height(14), style.NoShrink(true), style.Margin(0, 3, 0, 3), style.Background(Line))
		icon := "git-branch"
		if status.Detached && status.Tag == "" {
			icon = "git-commit"
		}
		Icon(icon, 14, Muted).Style(style.NoShrink(true))
		ui.Text(status.HeadLabel()).Style(style.FontSize(nameSize), style.FontWeight(600), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).Tooltip(GitSummary(status))
		if status.Upstream != "" {
			ui.Text(status.Upstream).Style(style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(metaSize), TabularNums, style.TextColor(Muted))
		}
		ui.Spacer()
		if status.Ahead > 0 {
			ui.Textf("↑%d", status.Ahead).Style(style.FontSize(metaSize), TabularNums, style.TextColor(Success), style.NoShrink(true))
		}
		if status.Behind > 0 {
			ui.Textf("↓%d", status.Behind).Style(style.FontSize(metaSize), TabularNums, style.TextColor(WarnInk), style.NoShrink(true))
		}
	})
}

// GitTabs is the desktop inspector's toolbar. On the phone the navigation
// bar owns refresh and the segments use the same control as other pages.
func GitTabs(view *ui.Signal[int], refreshDisabled func() bool, refresh func()) {
	gitBar(false).Children(func() {
		ui.Segmented(view, locales.T("Changes"), locales.T("Worktrees")).Key("git-view").Label(locales.T("Git"))
		ui.Show(func() bool { return view.Get() == 1 }, func() {
			ui.Spacer()
			ToolButton("refresh", locales.T("Refresh")).OnClick(refresh).Disabled(refreshDisabled)
		})
	})
}

func gitMessage(title, detail string, touch bool) {
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(6), style.Padding(24)).Children(func() {
		ui.Text(title).Style(style.FontWeight(500), style.TextAlign(style.Center))
		if detail != "" {
			ui.Text(detail).Style(style.FontSize(gitFont(touch, 12, 14)), style.TextColor(Muted), style.TextAlign(style.Center))
		}
	})
}

func GitChanges(p *GitChangesState, touch bool, refresh func(), openFile func(int)) {
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
		countSize := min(18, gitFont(touch, 11, 13))
		bar := gitBar(touch)
		if touch {
			bar.Style(style.Wrap(true), style.Padding(4, 16, 8, 16), style.BorderColor(Line), style.BorderWidth(0, 0, 1, 0))
		}
		bar.Children(func() {
			names := projectgit.DiffSourceNames()
			sourceSig := p.sigSource()
			source := ui.Select(sourceSig, names).Key("source").Label(locales.T("Review source")).Style(style.FontSize(12))
			if touch {
				source.Style(style.MinHeight(44), style.MinWidth(0), style.FontSize(min(18, gitFont(true, 12, 14))), style.MaxWidth(style.Percent(100)))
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
					ui.Row().Style(style.Align(style.Center), style.Gap(6), style.NoShrink(true), style.FontSize(countSize), TabularNums).Children(func() {
						ui.Textf(locales.T("%d files"), len(p.Snapshot.Files)).Style(style.TextColor(Muted))
						ui.Textf("+%d", p.Snapshot.Added).Style(style.TextColor(Success))
						ui.Textf("−%d", p.Snapshot.Deleted).Style(style.TextColor(Danger))
					})
				}
				if p.Busy && p.Snapshot != nil {
					ui.Spinner().Style(style.FontSize(12))
				}
			})
			if !touch {
				ToolButton("refresh", locales.T("Refresh")).OnClick(refresh)
			}
		})
		ui.Dynamic(func() {
			_ = p.sigRev().Get()
			if p.Error != "" && p.Snapshot != nil {
				ui.Text(p.Error).Role(ui.RoleAlert).Style(style.FontSize(gitFont(touch, 11, 13)), style.TextColor(Danger), style.Padding(4, 10))
			}
			switch {
			case p.Snapshot == nil && p.Error != "":
				gitMessage(locales.T("Unable to read changes"), p.Error, touch)
				return
			case p.Snapshot == nil:
				ui.Row().Style(style.Grow(1), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Spinner()
					MutedText(locales.T("Loading changes…")).Style(style.FontSize(gitFont(touch, 12, 14)))
				})
				return
			case len(p.Snapshot.Files) == 0:
				gitMessage(locales.T("No changes"), projectgit.DiffSourceNames()[p.Snapshot.Source]+locales.T(" is empty"), touch)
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
				gitMessage(path.Base(p.Path), p.SideNote, touch)
			case p.View != nil:
				editor.DiffView(p.View).Key("diff:"+p.Path).Style(style.Grow(1), style.Width(style.Fill), style.Background(Canvas))
			default:
				ui.Row().Style(style.Grow(1), style.Justify(style.Center), style.Align(style.Center)).Children(func() { ui.Spinner() })
			}
		})
	})
}

func gitChangedFile(f projectgit.ChangedFile, selected, touch bool, onSelect func()) {
	row := Quiet().Key(f.Path).Style(style.Width(style.Fill), style.Height(26), style.Gap(6), style.Padding(0, 6)).Label(f.Path)
	if touch {
		row.Style(style.Height(style.Auto), style.MinHeight(52), style.Padding(6, 8), style.Gap(10), style.Radius(10))
	}
	if selected {
		row.Style(style.Background(NavigationSelection))
	}
	titleSize, metaSize := gitFont(touch, 12, 15), gitFont(touch, 11, 13)
	row.Children(func() {
		Icon("file", min(20, titleSize+1), Muted)
		dir, name := path.Split(f.Path)
		dir = strings.TrimSuffix(dir, "/")
		if touch {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(name).Style(style.FontSize(titleSize), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
				if dir != "" {
					ui.Text(dir).Style(style.FontSize(metaSize), style.TextColor(Muted), style.SingleLine(true), style.Ellipsis("…"))
				}
			})
		} else {
			ui.Text(name).Style(style.MinWidth(0), style.MaxWidth(style.Percent(60)), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(titleSize))
			ui.Text(dir).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(metaSize), style.TextColor(Muted))
		}
		ui.Row().Style(style.Align(style.Center), style.Gap(6), style.FontSize(min(17, metaSize)), TabularNums).Children(func() {
			if f.Binary {
				ui.Text(locales.T("Binary")).Style(style.TextColor(Muted))
				return
			}
			if f.Untracked {
				ui.Text(locales.T("New file")).Style(style.TextColor(Muted))
			}
			ui.Textf("+%d", f.Added).Style(style.TextColor(Success))
			ui.Textf("−%d", f.Deleted).Style(style.TextColor(Danger))
		})
	})
	row.OnClick(func() {
		if !selected && onSelect != nil {
			onSelect()
		}
	})
}
