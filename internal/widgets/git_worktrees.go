package widgets

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/project/worktree"
	"miya/locales"
)

type GitWorktreeActionState struct {
	Directory string
	Patch     string
	Message   string
	Busy      bool
	Truncated bool
}

type GitWorktreeActions struct {
	Touch      bool
	ListScroll *ui.ScrollState
	OpenFolder func(worktree.Integration)
	Recent     func(string) func()
	Review     func(worktree.Integration)
	Apply      func(worktree.Integration, bool)
}

func GitWorktreeConfirmation(row worktree.Integration, push bool) (title, message string) {
	if push {
		return locales.T("Push target branch"), fmt.Sprintf(locales.T("Push %s to %s?"), row.Target, row.Upstream)
	}
	return locales.T("Merge worktree"), fmt.Sprintf(locales.T("Fast-forward %s to %s? This will update its checkout."), row.Target, row.Head)
}

func GitWorktrees(rows []worktree.Integration, busy bool, problem string, action GitWorktreeActionState, actions GitWorktreeActions) {
	ui.ScrollView().TrackScroll(actions.ListScroll).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8)).Children(func() {
			if busy {
				MutedText(locales.T("Scanning worktrees…"))
			}
			if problem != "" {
				ui.Text(problem).Style(s.TextColor(Danger))
			}
			if action.Message != "" {
				ui.Text(action.Message).Style(s.Width(s.Fill))
			}
			if len(rows) == 0 && !busy && problem == "" {
				MutedText(locales.T("No Git worktrees in this workspace.")).Style(s.Wrap(true))
			}
			for _, pending := range []bool{true, false} {
				heading := false
				for _, row := range rows {
					integrated := row.State == worktree.Integrated || row.State == worktree.InLocalTarget
					if pending != (row.Dirty || !integrated || row.Error != "") {
						continue
					}
					if !heading {
						label := locales.T("Integrated")
						if pending {
							label = locales.T("Pending integration")
						}
						ui.Text(label).Key(label).Style(s.FontSize(gitFont(actions.Touch, 12, 14)), s.FontWeight(600), s.TextColor(Muted))
						heading = true
					}
					gitWorktreeRow(row, action, actions)
				}
			}
		})
	})
}

func gitWorktreeRow(row worktree.Integration, action GitWorktreeActionState, actions GitWorktreeActions) {
	title, meta := gitFont(actions.Touch, 12, 16), gitFont(actions.Touch, 11, 13)
	item := ui.Column().Key(row.Directory).Style(s.Width(s.Fill), s.Padding(6, 0), s.Gap(3), s.BorderColor(Line), s.BorderWidth(1, 0, 0, 0))
	if actions.Touch {
		item.Style(s.Padding(12, 4), s.Gap(6))
	}
	item.Children(func() {
		head := row.Head[:min(8, len(row.Head))]
		label := row.Branch + " · " + head
		if row.Branch == "" {
			label = fmt.Sprintf(locales.T("Detached HEAD: %s"), head)
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			Icon("git-branch", 13, Muted)
			ui.Text(label).Style(s.FontSize(title), s.FontWeight(600), s.MinWidth(0), s.MaxLines(2), s.Ellipsis("…")).Tooltip(label)
		})
		dir := ui.Text(row.Directory).Style(s.FontSize(meta), s.TextColor(Muted), s.MinWidth(0))
		if actions.Touch {
			dir.Style(s.Wrap(true)).Selectable()
		} else {
			dir.Style(s.SingleLine(true), s.Ellipsis("…")).Tooltip(row.Directory)
		}
		if row.Error != "" {
			ui.Text(row.Error).Style(s.TextColor(Danger))
		} else {
			ui.Text(WorktreeIntegrationLabel(row)).Style(s.FontSize(meta), s.TextColor(Muted))
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Wrap(true)).Children(func() {
			button := func(key, label string, disabled bool, onClick func()) {
				b := Quiet().Key(key).Disabled(disabled)
				if actions.Touch {
					b.Style(s.MinHeight(44), s.Height(s.Auto), s.MaxWidth(s.Percent(100)), s.Padding(8, 10), s.FontSize(gitFont(true, 12, 14)), s.TextColor(LinkInk), s.Radius(10), s.Background(NavigationSelection))
				}
				b.Children(func() { ui.Text(label) }).OnClick(onClick)
			}
			if actions.OpenFolder != nil {
				button("open-folder", locales.T("Open folder"), false, func() { actions.OpenFolder(row) })
			}
			if actions.Recent != nil {
				if open := actions.Recent(row.Directory); open != nil {
					button("conversation", locales.T("Recent conversation"), false, open)
				}
			}
			if row.Error != "" {
				return
			}
			if actions.Review != nil {
				button("diff", locales.T("Worktree changes"), action.Busy, func() { actions.Review(row) })
			}
			if actions.Apply == nil {
				return
			}
			if row.State == worktree.NeedsMerge && !row.Dirty {
				button("merge", locales.T("Merge worktree"), action.Busy, func() { actions.Apply(row, false) })
			}
			if row.State == worktree.NeedsPush && row.Branch == row.Target {
				button("push", locales.T("Push target branch"), action.Busy, func() { actions.Apply(row, true) })
			}
		})
		if action.Directory != row.Directory {
			return
		}
		if action.Busy {
			ui.Text(locales.T("Loading…")).Style(s.TextColor(Muted))
		} else if action.Patch != "" {
			ui.ScrollView().Key("patch").Style(s.Width(s.Fill), s.MaxHeight(360)).Children(func() {
				ui.Text(action.Patch).Style(s.Width(s.Fill), s.Font(MonoFont)).Selectable()
			})
			if action.Truncated {
				ui.Text(locales.T("Diff preview truncated.")).Style(s.TextColor(Muted))
			}
		}
	})
}
