package widgets

import (
	"fmt"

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

func GitWorktrees(c *ui.Context, rows []worktree.Integration, busy bool, problem string, action GitWorktreeActionState, actions GitWorktreeActions) {
	ui.Scroll(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Padding(10, 12).Gap(8).Children(func() {
			if busy {
				MutedText(c, locales.T("Scanning worktrees…"))
			}
			if problem != "" {
				ui.Text(c, problem).TextColor(Danger).Wrap()
			}
			if action.Message != "" {
				ui.Text(c, action.Message).FillWidth().Wrap()
			}
			if len(rows) == 0 && !busy && problem == "" {
				MutedText(c, locales.T("No Git worktrees in this workspace.")).Wrap()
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
						ui.Text(c.Key(label), label).FontSize(12).FontWeight(600).TextColor(Muted)
						heading = true
					}
					gitWorktreeRow(c.Key(row.Directory), row, action, actions)
				}
			}
		})
	})
}

func gitWorktreeRow(c *ui.Context, row worktree.Integration, action GitWorktreeActionState, actions GitWorktreeActions) {
	ui.Column(c).FillWidth().Padding(6, 0).Gap(3).BorderWidth(1, 0, 0, 0).BorderColor(Line).Children(func() {
		head := row.Head[:min(8, len(row.Head))]
		label := row.Branch + " · " + head
		if row.Branch == "" {
			label = fmt.Sprintf(locales.T("Detached HEAD: %s"), head)
		}
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			Icon(c, "git-branch", 13, Muted)
			ui.Text(c, label).FontSize(12).FontWeight(600).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(label)
		})
		dir := ui.Text(c, row.Directory).FontSize(11).TextColor(Muted).MinWidth(0)
		if actions.Touch {
			dir.Wrap().Selectable()
		} else {
			dir.SingleLine().Ellipsis("…").Tooltip(row.Directory)
		}
		if row.Error != "" {
			ui.Text(c, row.Error).TextColor(Danger).Wrap()
		} else {
			ui.Text(c, WorktreeIntegrationLabel(row)).FontSize(11).TextColor(Muted).Wrap()
		}
		ui.Row(c).FillWidth().Gap(4).Wrap().Children(func() {
			button := func(key, label string, disabled bool) bool {
				b := Quiet(c.Key(key)).Disabled(disabled)
				if actions.Touch {
					b.MinHeight(44)
				}
				return b.Children(func() { ui.Text(c, label) }).Clicked()
			}
			if actions.OpenFolder != nil && button("open-folder", locales.T("Open folder"), false) {
				actions.OpenFolder(row)
			}
			if actions.Recent != nil {
				if open := actions.Recent(row.Directory); open != nil && button("conversation", locales.T("Recent conversation"), false) {
					open()
				}
			}
			if row.Error != "" {
				return
			}
			if actions.Review != nil && button("diff", locales.T("Worktree changes"), action.Busy) {
				actions.Review(row)
			}
			if actions.Apply == nil {
				return
			}
			if row.State == worktree.NeedsMerge && !row.Dirty && button("merge", locales.T("Merge worktree"), action.Busy) {
				actions.Apply(row, false)
			}
			if row.State == worktree.NeedsPush && row.Branch == row.Target && button("push", locales.T("Push target branch"), action.Busy) {
				actions.Apply(row, true)
			}
		})
		if action.Directory != row.Directory {
			return
		}
		if action.Busy {
			ui.Text(c, locales.T("Loading…")).TextColor(Muted)
		} else if action.Patch != "" {
			ui.Scroll(c.Key("patch")).FillWidth().MaxHeight(360).Children(func() {
				ui.Text(c, action.Patch).FillWidth().Font(MonoFont).Wrap().Selectable()
			})
			if action.Truncated {
				ui.Text(c, locales.T("Diff preview truncated.")).TextColor(Muted)
			}
		}
	})
}
