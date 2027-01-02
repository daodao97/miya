package widgets

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	projectgit "miya/internal/project/git"
	"miya/locales"
)

// DiffReviewComment holds one line-anchored or file-anchored review comment
// staged in the Git panel before sending back to the active conversation.
type DiffReviewComment struct {
	ID      int
	Path    string
	Side    editor.DiffSide
	Start   int // 0-based inclusive line index
	End     int // 0-based inclusive line index
	Excerpt string
	Body    string
}

type reviewCommentKey struct{ id int }

type reviewDraftKey struct {
	path  string
	side  editor.DiffSide
	start int
	end   int
}

type GitChangesState struct {
	Source           projectgit.DiffSource
	Snapshot         *projectgit.DiffSnapshot
	Busy             bool
	Error            string
	Path             string
	SideNote         string
	View             *editor.DiffState
	ListScroll       *ui.ScrollState
	OnSendReview     func(prompt string)
	OnSaveFile       func(relPath, content string)
	OnStageFile      func(relPath string, unstage bool)
	SplitLayout      bool
	IgnoreWhitespace bool
	Editable         bool
	Saving           bool
	SaveError        string
	Comments         []DiffReviewComment
	commentDraftLine *editor.DiffLineRange
	commentDraftText string
	nextCommentID    int
	lastHunk         int
	sourceName       *ui.Signal[string]
	rev              *ui.Signal[uint64]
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
	s.commentDraftLine, s.commentDraftText = nil, ""
	if file.Binary {
		s.SideNote = locales.T("Binary file; no diff available")
		s.Bump()
		return false
	}
	s.Bump()
	return true
}

func (s *GitChangesState) canEditWorkingTree() bool {
	return s != nil && s.OnSaveFile != nil && s.Source != projectgit.SourceStaged && s.Path != ""
}

func (s *GitChangesState) SetSides(old, new string) {
	lang := editor.LanguageFor(s.Path)
	before, after := editor.NewBuffer(old), editor.NewBuffer(new)
	before.SetLanguage(lang)
	after.SetLanguage(lang)
	layout := editor.DiffUnified
	if s.SplitLayout {
		layout = editor.DiffSplit
	}
	editable := s.canEditWorkingTree()
	d := &editor.DiffState{
		Old:              before,
		New:              after,
		Layout:           layout,
		IgnoreWhitespace: s.IgnoreWhitespace,
		Editable:         editable && s.Editable,
	}
	if s.OnSendReview != nil {
		d.LineSelection = true
		d.OnGutterButton = func(r editor.DiffLineRange) {
			s.StartComment(r)
		}
		d.RenderAnnotation = s.renderReviewAnnotation
	}
	if editable {
		d.RenderHunkActions = func(bar ui.Element, a *editor.DiffHunkActions) {
			bar.Style(style.Direction(style.Horizontal), style.Gap(4), style.Align(style.Center)).Children(func() {
				rev := Quiet().Key("revert-hunk").Label(locales.T("Revert hunk")).Tooltip(locales.T("Revert hunk")).Style(
					style.Height(22), style.Padding(0, 7), style.Radius(5),
					style.Background(Panel), style.BorderWidth(1), style.BorderColor(Border),
					style.FontSize(11), style.TextColor(Ink), HoverColors,
				)
				rev.Children(func() {
					ui.Text(locales.T("Revert")).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(Ink), style.SingleLine(true))
				})
				rev.OnClick(func() {
					a.Revert()
					s.Bump()
				})
			})
		}
	}
	s.SaveError = ""
	s.lastHunk = -1
	s.View = d
	s.syncReviewAnnotations()
	s.Bump()
}

// ToggleEditable toggles inline editing of the working-tree side of the diff.
func (s *GitChangesState) ToggleEditable() {
	if !s.canEditWorkingTree() {
		return
	}
	s.Editable = !s.Editable
	if s.View != nil {
		s.View.Editable = s.Editable
		s.View.Refresh()
	}
	s.Bump()
}

// SaveCurrent persists unsaved edits or hunk reverts back to the workspace file.
func (s *GitChangesState) SaveCurrent() {
	if !s.canEditWorkingTree() || s.View == nil || s.View.New == nil || s.Saving || !s.View.New.Modified() {
		return
	}
	s.OnSaveFile(s.Path, s.View.New.String())
}

// ToggleLayout switches between unified and side-by-side split diff layouts.
func (s *GitChangesState) ToggleLayout() {
	s.SplitLayout = !s.SplitLayout
	if s.View != nil {
		if s.SplitLayout {
			s.View.Layout = editor.DiffSplit
		} else {
			s.View.Layout = editor.DiffUnified
		}
		s.View.Refresh()
	}
	s.Bump()
}

// ToggleIgnoreWhitespace toggles intra-line ASCII whitespace comparison.
func (s *GitChangesState) ToggleIgnoreWhitespace() {
	s.IgnoreWhitespace = !s.IgnoreWhitespace
	if s.View != nil {
		s.View.IgnoreWhitespace = s.IgnoreWhitespace
		s.View.Refresh()
	}
	s.Bump()
}

// ToggleExpandAll expands or collapses all unchanged context blocks in the diff.
func (s *GitChangesState) ToggleExpandAll() {
	if s.View == nil {
		return
	}
	if s.View.Expanded() {
		s.View.CollapseAll()
	} else {
		s.View.ExpandAll()
	}
	s.Bump()
}

// StepHunk jumps to the previous (-1) or next (+1) changed hunk in the active diff.
func (s *GitChangesState) StepHunk(delta int) bool {
	if s.View == nil {
		return false
	}
	hunks := s.View.Hunks()
	n := len(hunks)
	if n == 0 {
		return false
	}
	cur, inside := s.View.CurrentHunk()
	target := 0
	switch {
	case inside:
		target = (cur + delta + n) % n
	case s.lastHunk >= 0 && s.lastHunk < n:
		target = (s.lastHunk + delta + n) % n
	case delta < 0:
		target = n - 1
	default:
		target = 0
	}
	s.lastHunk = target
	s.View.GoToHunk(target)
	s.Bump()
	return true
}

// StartComment opens the inline review composer anchored to line range r.
func (s *GitChangesState) StartComment(r editor.DiffLineRange) {
	if s.Path == "" {
		return
	}
	if r.Start > r.End {
		r.Start, r.End = r.End, r.Start
	}
	if r.Start < 0 {
		r.Start = 0
	}
	if r.End < r.Start {
		r.End = r.Start
	}
	cp := r
	s.commentDraftLine = &cp
	s.commentDraftText = ""
	s.syncReviewAnnotations()
	s.Bump()
}

// CancelComment dismisses the open inline review composer.
func (s *GitChangesState) CancelComment() {
	s.commentDraftLine = nil
	s.commentDraftText = ""
	s.syncReviewAnnotations()
	s.Bump()
}

// AddComment saves a review comment for the currently open line range.
func (s *GitChangesState) AddComment(body string) bool {
	body = strings.TrimSpace(body)
	if body == "" || s.commentDraftLine == nil || s.Path == "" {
		return false
	}
	r := *s.commentDraftLine
	s.nextCommentID++
	s.Comments = append(s.Comments, DiffReviewComment{
		ID:      s.nextCommentID,
		Path:    s.Path,
		Side:    r.Side,
		Start:   r.Start,
		End:     r.End,
		Excerpt: s.lineExcerpt(r),
		Body:    body,
	})
	s.commentDraftLine = nil
	s.commentDraftText = ""
	s.syncReviewAnnotations()
	s.Bump()
	return true
}

// RemoveComment deletes one staged review comment by ID.
func (s *GitChangesState) RemoveComment(id int) {
	next := s.Comments[:0]
	for _, c := range s.Comments {
		if c.ID != id {
			next = append(next, c)
		}
	}
	s.Comments = next
	s.syncReviewAnnotations()
	s.Bump()
}

// ClearComments discards all staged review comments and closes any draft.
func (s *GitChangesState) ClearComments() {
	s.Comments = nil
	s.commentDraftLine = nil
	s.commentDraftText = ""
	s.syncReviewAnnotations()
	s.Bump()
}

func (s *GitChangesState) commentCountForPath(p string) int {
	n := 0
	for _, c := range s.Comments {
		if c.Path == p {
			n++
		}
	}
	return n
}

func (s *GitChangesState) lineExcerpt(r editor.DiffLineRange) string {
	if s.View == nil {
		return ""
	}
	buf := s.View.New
	if r.Side == editor.DiffOld {
		buf = s.View.Old
	}
	if buf == nil || buf.LineCount() == 0 {
		return ""
	}
	start := max(0, min(r.Start, buf.LineCount()-1))
	end := max(start, min(r.End, buf.LineCount()-1))
	if end-start > 2 {
		end = start + 2
	}
	lines := make([]string, 0, end-start+1)
	for i := start; i <= end; i++ {
		if trimmed := strings.TrimSpace(buf.Line(i)); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return strings.Join(lines, " / ")
}

func formatCommentLineLabel(side editor.DiffSide, start, end int) string {
	label := fmt.Sprintf("L%d", start+1)
	if end > start {
		label = fmt.Sprintf("L%d–L%d", start+1, end+1)
	}
	if side == editor.DiffOld {
		label += " (old)"
	}
	return label
}

// FormatReviewPrompt formats staged diff comments into a concise, file-cited
// prompt ready for the active agent conversation.
func FormatReviewPrompt(comments []DiffReviewComment) string {
	if len(comments) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(locales.T("Please address these code review comments:"))
	b.WriteString("\n")
	for i, c := range comments {
		fmt.Fprintf(&b, "\n%d. @%s (%s):\n", i+1, c.Path, formatCommentLineLabel(c.Side, c.Start, c.End))
		if c.Excerpt != "" {
			fmt.Fprintf(&b, "> %s\n", c.Excerpt)
		}
		b.WriteString(c.Body)
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

func (s *GitChangesState) syncReviewAnnotations() {
	if s.View == nil {
		return
	}
	var anns []editor.DiffAnnotation
	var marks []editor.DiffScrollMark
	for _, c := range s.Comments {
		if c.Path != s.Path {
			continue
		}
		height := float32(40)
		if len([]rune(c.Body)) > 64 || strings.Contains(c.Body, "\n") {
			height = 56
		}
		anns = append(anns, editor.DiffAnnotation{
			Side:   c.Side,
			Line:   c.End,
			Height: height,
			Key:    reviewCommentKey{id: c.ID},
		})
		marks = append(marks, editor.DiffScrollMark{
			Side:  c.Side,
			Start: c.Start,
			End:   c.End + 1,
			Color: Accent,
		})
	}
	if s.commentDraftLine != nil && s.Path != "" {
		r := *s.commentDraftLine
		anns = append(anns, editor.DiffAnnotation{
			Side:   r.Side,
			Line:   r.End,
			Height: 94,
			Key:    reviewDraftKey{path: s.Path, side: r.Side, start: r.Start, end: r.End},
		})
		marks = append(marks, editor.DiffScrollMark{
			Side:  r.Side,
			Start: r.Start,
			End:   r.End + 1,
			Color: WarnInk,
		})
	}
	s.View.Annotations = anns
	s.View.ScrollMarks = marks
	s.View.Refresh()
}

func (s *GitChangesState) renderReviewAnnotation(a editor.DiffAnnotation) {
	switch k := a.Key.(type) {
	case reviewCommentKey:
		var comment *DiffReviewComment
		for i := range s.Comments {
			if s.Comments[i].ID == k.id {
				comment = &s.Comments[i]
				break
			}
		}
		if comment == nil {
			return
		}
		c := *comment
		ui.Row().Key(fmt.Sprintf("review-comment:%d", c.ID)).Style(
			style.Width(style.Fill), style.MinWidth(0), style.Padding(6, 12), style.Gap(8), style.Align(style.Center),
			style.Background(Subtle), style.BorderColor(Line), style.BorderWidth(1, 0, 1, 0),
		).Children(func() {
			ui.Text(formatCommentLineLabel(c.Side, c.Start, c.End)).Style(
				style.FontSize(11), style.FontWeight(600), style.TextColor(LinkInk), TabularNums, style.NoShrink(true),
			)
			ui.Text(c.Body).Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(Ink), style.MaxLines(2), style.Ellipsis("…"))
			del := Quiet().Key(fmt.Sprintf("review-remove:%d", c.ID)).Label(locales.T("Remove comment")).Tooltip(locales.T("Remove comment")).
				Style(style.Width(24), style.Height(24), style.Padding(0), style.Justify(style.Center), style.NoShrink(true))
			del.Children(func() { Icon("x", 13, Muted) })
			del.OnClick(func() { s.RemoveComment(c.ID) })
		})
	case reviewDraftKey:
		draftSig := ui.NewSignal(s.commentDraftText)
		submit := func() {
			s.AddComment(draftSig.Peek())
		}
		ui.Column().Key("review-draft").Style(
			style.Width(style.Fill), style.MinWidth(0), style.Padding(8, 12), style.Gap(6),
			style.Background(Panel), style.BorderColor(Accent), style.BorderWidth(1, 0, 1, 0),
		).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				Icon("message-circle", 13, LinkInk)
				ui.Text(formatCommentLineLabel(k.side, k.start, k.end)).Style(
					style.FontSize(11), style.FontWeight(600), style.TextColor(LinkInk), TabularNums,
				)
				ui.Spacer()
				SmallButton(locales.T("Cancel"), false).Key("review-draft-cancel").OnClick(s.CancelComment)
				ui.PrimaryButton(locales.T("Add comment")).Key("review-draft-save").Style(style.Height(26), style.Padding(0, 10), style.FontSize(12)).OnClick(submit)
			})
			in := ui.TextInput(draftSig).Placeholder(locales.T("Add a review comment for this code…"))
			in.Key("review-draft-input").Label(locales.T("Review comment")).Style(style.Width(style.Fill), style.FontSize(12)).AutoFocus()
			in.OnChange(func() { s.commentDraftText = draftSig.Peek() })
			in.OnSubmit(submit)
		})
	}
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
				if p.OnSendReview != nil && p.Path != "" && p.View != nil {
					ToolButton("message-circle", locales.T("Add review comment")).Key("add-review-comment").OnClick(func() {
						if r, ok := p.View.SelectedLines(); ok {
							p.StartComment(r)
							return
						}
						line := max(0, p.View.CursorPos().Line)
						p.StartComment(editor.DiffLineRange{Side: p.View.ActiveSide(), Start: line, End: line})
					})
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
		})
		type gitBodyMode int
		const (
			gitBodyLoading gitBodyMode = iota
			gitBodyError
			gitBodyEmpty
			gitBodyFiles
		)
		ui.DynamicOn(func() gitBodyMode {
			_ = p.sigRev().Get()
			switch {
			case p.Snapshot == nil && p.Error != "":
				return gitBodyError
			case p.Snapshot == nil:
				return gitBodyLoading
			case len(p.Snapshot.Files) == 0:
				return gitBodyEmpty
			default:
				return gitBodyFiles
			}
		}, func(mode gitBodyMode) {
			switch mode {
			case gitBodyError:
				ui.Dynamic(func() {
					_ = p.sigRev().Get()
					gitMessage(locales.T("Unable to read changes"), p.Error, touch)
				})
				return
			case gitBodyLoading:
				ui.Row().Style(style.Grow(1), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Spinner()
					MutedText(locales.T("Loading changes…")).Style(style.FontSize(gitFont(touch, 12, 14)))
				})
				return
			case gitBodyEmpty:
				ui.Dynamic(func() {
					_ = p.sigRev().Get()
					if p.Snapshot != nil {
						gitMessage(locales.T("No changes"), projectgit.DiffSourceNames()[p.Snapshot.Source]+locales.T(" is empty"), touch)
					}
				})
				return
			}
			type gitFileRow struct {
				index int
				key   string
				file  projectgit.ChangedFile
			}
			rows := ui.NewMemoFunc(func() []gitFileRow {
				_ = p.sigRev().Get()
				if p.Snapshot == nil {
					return nil
				}
				seen := make(map[string]int, len(p.Snapshot.Files))
				out := make([]gitFileRow, len(p.Snapshot.Files))
				for i, f := range p.Snapshot.Files {
					key := f.Path
					if n := seen[key]; n > 0 {
						key = fmt.Sprintf("%s#%d", f.Path, n)
					}
					seen[f.Path]++
					out[i] = gitFileRow{index: i, key: key, file: f}
				}
				return out
			}, slices.Equal)
			list := ui.List(rows, func(r gitFileRow) string { return r.key }, func(r gitFileRow, _ ui.ListRow) {
				isSelected := func() bool {
					_ = p.sigRev().Get()
					return r.file.Path == p.Path
				}
				commentCount := func() int {
					_ = p.sigRev().Get()
					return p.commentCountForPath(r.file.Path)
				}
				gitChangedFile(r.file, isSelected, commentCount, touch, func() {
					openFile(r.index)
				})
			}).Overscan(8).RowLabel(func(r gitFileRow) string { return r.file.Path })
			if touch {
				rowEst := max(float32(52), gitFont(true, 12, 15)*3.6)
				list.EstimatedRowHeight(rowEst).Style(
					style.Width(style.Fill),
					style.Height(func() float32 {
						return min(float32(180), float32(len(rows.Get()))*(rowEst+1)+7)
					}),
					style.NoShrink(true),
					style.Padding(4, 8),
					style.Gap(1),
				)
			} else {
				list.RowHeight(26).Style(
					style.Width(style.Fill),
					style.Height(func() float32 {
						return min(float32(180), float32(len(rows.Get()))*27+7)
					}),
					style.NoShrink(true),
					style.Padding(4, 8),
					style.Gap(1),
				)
			}
			list.Element.Key("changed-files").TrackScroll(p.ListScroll)
			ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(Line))
			ui.Dynamic(func() {
				_ = p.sigRev().Get()
				switch {
				case p.SideNote != "":
					gitMessage(path.Base(p.Path), p.SideNote, touch)
				case p.View != nil:
					gitDiffToolbar(p, touch)
					if p.SaveError != "" {
						ui.Text(p.SaveError).Role(ui.RoleAlert).Style(style.FontSize(gitFont(touch, 11, 13)), style.TextColor(Danger), style.Padding(4, 10))
					}
					dv := editor.DiffView(p.View).Key("diff:"+p.Path).Style(style.Grow(1), style.Width(style.Fill), style.Background(Canvas))
					if p.canEditWorkingTree() {
						dv.OnShortcut(ui.Cmd, ui.KeyS, p.SaveCurrent)
					}
				default:
					ui.Row().Style(style.Grow(1), style.Justify(style.Center), style.Align(style.Center)).Children(func() { ui.Spinner() })
				}
			})
			if p.OnSendReview != nil {
				ui.DynamicOn(func() int {
					_ = p.sigRev().Get()
					return len(p.Comments)
				}, func(count int) {
					if count == 0 {
						return
					}
					padV, padH := float32(8), float32(12)
					if touch {
						padV, padH = 10, 16
					}
					ui.Row().Key("review-tray").Style(
						style.Width(style.Fill), style.NoShrink(true), style.Align(style.Center), style.Gap(8),
						style.Padding(padV, padH), style.Background(Panel), style.BorderColor(Line), style.BorderWidth(1, 0, 0, 0), Reveal,
					).Children(func() {
						Icon("message-circle", 15, LinkInk)
						label := fmt.Sprintf(locales.T("%d review comments"), count)
						if count == 1 {
							label = locales.T("1 review comment")
						}
						ui.Text(label).Style(style.Grow(1), style.MinWidth(0), style.FontSize(gitFont(touch, 12, 14)), style.FontWeight(500), style.TextColor(Ink), TabularNums, style.SingleLine(true), style.Ellipsis("…"))
						SmallButton(locales.T("Clear"), false).Key("review-clear").OnClick(p.ClearComments)
						ui.PrimaryButton(locales.T("Send to chat")).Key("review-send").Style(style.Height(gitFont(touch, 28, 36)), style.Padding(0, 12), style.FontSize(gitFont(touch, 12, 14))).OnClick(func() {
							prompt := FormatReviewPrompt(p.Comments)
							if prompt == "" {
								return
							}
							p.ClearComments()
							p.OnSendReview(prompt)
						})
					})
				})
			}
		})
	})
}

func gitDiffToolbar(p *GitChangesState, touch bool) {
	if p == nil || p.View == nil {
		return
	}
	hunks := p.View.Hunks()
	hunkCount := len(hunks)
	curHunk, inside := p.View.CurrentHunk()
	hunkLabel := ""
	switch {
	case hunkCount == 1:
		hunkLabel = locales.T("1 change")
	case hunkCount > 1 && inside:
		hunkLabel = fmt.Sprintf("%d/%d", curHunk+1, hunkCount)
	case hunkCount > 1 && p.lastHunk >= 0 && p.lastHunk < hunkCount:
		hunkLabel = fmt.Sprintf("%d/%d", p.lastHunk+1, hunkCount)
	case hunkCount > 1:
		hunkLabel = fmt.Sprintf(locales.T("%d changes"), hunkCount)
	}

	barH := float32(30)
	padH := float32(10)
	btnSize := float32(24)
	if touch {
		barH = 38
		padH = 14
		btnSize = 32
	}
	toolbarBtn := func(key, label, tooltip string, active bool, icon func(fg style.Color), onClick func()) {
		fg := Muted
		bg := style.Transparent
		if active {
			fg = LinkInk
			bg = NavigationSelection
		}
		b := Quiet().Key(key).Label(label).Tooltip(tooltip).Checked(active).Style(
			style.Width(btnSize), style.Height(btnSize), style.Padding(0), style.Radius(6),
			style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true),
			style.Background(bg), HoverColors,
		)
		b.Children(func() { icon(fg) })
		b.OnClick(onClick)
	}

	ui.Row().Key("diff-toolbar").Style(
		style.Width(style.Fill), style.Height(barH), style.NoShrink(true),
		style.Padding(0, padH), style.Gap(4), style.Align(style.Center),
		style.Background(Subtle), style.BorderColor(Line), style.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.Text(path.Base(p.Path)).Style(
			style.FontSize(gitFont(touch, 11, 13)), style.FontWeight(500), style.TextColor(Ink),
			style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"),
		).Tooltip(p.Path)
		if hunkLabel != "" {
			ui.Text("·").Style(style.FontSize(11), style.TextColor(Faint), style.NoShrink(true))
			ui.Text(hunkLabel).Style(
				style.FontSize(gitFont(touch, 11, 12)), style.TextColor(Muted), TabularNums, style.NoShrink(true),
			)
		}
		ui.Spacer()
		if hunkCount > 0 {
			toolbarBtn("diff-prev-hunk", locales.T("Previous change"), locales.T("Previous change"), false, func(fg style.Color) {
				Turn(Icon("chevron-down", 14, fg), true, 180)
			}, func() { p.StepHunk(-1) })
			toolbarBtn("diff-next-hunk", locales.T("Next change"), locales.T("Next change"), false, func(fg style.Color) {
				Icon("chevron-down", 14, fg)
			}, func() { p.StepHunk(1) })
		}
		expanded := p.View.Expanded()
		expandLabel := locales.T("Expand context")
		if expanded {
			expandLabel = locales.T("Collapse context")
		}
		toolbarBtn("diff-expand", expandLabel, expandLabel, expanded, func(fg style.Color) {
			Icon("eye", 14, fg)
		}, p.ToggleExpandAll)
		toolbarBtn("diff-whitespace", locales.T("Ignore whitespace"), locales.T("Ignore whitespace"), p.IgnoreWhitespace, func(fg style.Color) {
			Icon("code", 14, fg)
		}, p.ToggleIgnoreWhitespace)
		if !touch {
			if p.canEditWorkingTree() {
				ui.Dynamic(func() {
					_ = p.sigRev().Get()
					if p.View == nil || p.View.New == nil {
						return
					}
					_ = p.View.New.Version()
					if !p.View.New.Modified() && !p.Saving {
						return
					}
					saveLabel := locales.T("Save")
					if p.Saving {
						saveLabel = locales.T("Saving…")
					}
					ui.PrimaryButton(saveLabel).Key("diff-save").Disabled(p.Saving).Style(
						style.Height(btnSize), style.Padding(0, 9), style.FontSize(11), style.Radius(6), style.NoShrink(true),
					).OnClick(p.SaveCurrent)
				})
				editTip := locales.T("Edit file in diff")
				toolbarBtn("diff-edit", editTip, editTip, p.Editable, func(fg style.Color) {
					Icon("pencil", 13, fg)
				}, p.ToggleEditable)
			}
			if p.OnStageFile != nil && p.Path != "" {
				unstage := p.Source == projectgit.SourceStaged
				stageLabel := locales.T("Stage")
				if unstage {
					stageLabel = locales.T("Unstage")
				}
				stageBtn := Quiet().Key("diff-stage").Label(stageLabel).Tooltip(stageLabel).Style(
					style.Height(btnSize), style.Padding(0, 7), style.Radius(6),
					style.Align(style.Center), style.NoShrink(true), HoverColors,
				)
				stageBtn.Children(func() {
					ui.Text(stageLabel).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(Muted), style.SingleLine(true))
				})
				pathCopy := p.Path
				stageBtn.OnClick(func() { p.OnStageFile(pathCopy, unstage) })
			}
			layoutLabel := locales.T("Split")
			layoutTip := locales.T("Side-by-side diff")
			if p.SplitLayout {
				layoutTip = locales.T("Unified diff")
			}
			fg := Muted
			bg := style.Transparent
			if p.SplitLayout {
				fg = LinkInk
				bg = NavigationSelection
			}
			splitBtn := Quiet().Key("diff-layout").Label(layoutTip).Tooltip(layoutTip).Checked(p.SplitLayout).Style(
				style.Height(btnSize), style.Padding(0, 7), style.Gap(4), style.Radius(6),
				style.Align(style.Center), style.NoShrink(true), style.Background(bg), HoverColors,
			)
			splitBtn.Children(func() {
				Icon("layout-sidebar", 13, fg)
				ui.Text(layoutLabel).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true))
			})
			splitBtn.OnClick(p.ToggleLayout)
		}
	})
}

func gitChangedFile(f projectgit.ChangedFile, selected func() bool, commentCount func() int, touch bool, onSelect func()) {
	row := Quiet().Key(f.Path).Style(style.Width(style.Fill), style.Height(26), style.Gap(6), style.Padding(0, 6),
		style.When(selected, style.Background(NavigationSelection))).Label(f.Path)
	if touch {
		row.Style(style.Height(style.Auto), style.MinHeight(52), style.Padding(6, 8), style.Gap(10), style.Radius(10))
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
			if commentCount != nil {
				ui.DynamicOn(commentCount, func(n int) {
					if n <= 0 {
						return
					}
					ui.Row().Key("comment-badge").Style(style.Align(style.Center), style.Gap(2), style.Padding(1, 5), style.Radius(8), style.Background(NavigationSelection)).Children(func() {
						ui.Textf("%d", n).Style(style.FontSize(max(10, metaSize-1)), style.FontWeight(600), style.TextColor(LinkInk), TabularNums)
					})
				})
			}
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
		if !selected() && onSelect != nil {
			onSelect()
		}
	})
}
