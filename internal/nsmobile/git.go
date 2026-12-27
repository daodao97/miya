package nsmobile

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/nswidgets"
	phoneproto "miya/internal/phone/protocol"
	projectgit "miya/internal/project/git"
	"miya/internal/project/worktree"
)

func (m *App) gitPage(cx *core.Scope) core.Node {
	colors := nswidgets.ColorsOf(cx)
	confirmDir := core.NewSignal(cx, "")
	confirmPush := core.NewSignal(cx, false)

	return core.Dynamic(func(cx *core.Scope) core.Node {
		m.revision.Get()
		g := m.Git
		if g == nil || g.Link != m.Link {
			return m.groupedPage(cx, groupedState(cx, "git-branch", func() string { return tr("Not connected to desktop") }, nil, nil))
		}
		_, scanning := g.Pending[phoneproto.GitWorktrees]
		tabs := ui.Tabs[int]{
			TestID:   "mobile-git-tabs",
			Equal:    true,
			Value:    func() int { return g.Tab },
			TabStyle: core.Style{Height: core.Pt(44)},
			Options: []ui.Option[int]{
				{Value: 0, Label: tr("Changes"), TestID: "git-tab-changes"},
				{Value: 1, Label: tr("Worktrees"), TestID: "git-tab-worktrees"},
			},
			OnChange: func(v int) {
				m.act(func() {
					g.Tab = v
					if v == 1 && !g.WorktreesRead && m.Connected {
						m.RefreshGitWorktrees()
					}
				})()
			},
		}

		headerNodes := []core.Node{tabs}
		if g.Status.IsRepo && g.Status.HeadLabel() != "" {
			headerNodes = append(headerNodes, m.group(cx, "", nil, gRow{
				Label:  g.Status.HeadLabel(),
				Detail: nswidgets.GitSummary(g.Status),
				Icon:   "git-branch",
			}))
		}

		if g.Tab == 0 {
			names := projectgit.DiffSourceNames()
			var srcOpts []ui.Option[projectgit.DiffSource]
			for i, n := range names {
				srcOpts = append(srcOpts, ui.Option[projectgit.DiffSource]{Value: projectgit.DiffSource(i), Label: n})
			}
			sourceBar := core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					ui.Select[projectgit.DiffSource]{
						TestID:   "mobile-git-source",
						Label:    tr("Review source"),
						Options:  srcOpts,
						Value:    func() projectgit.DiffSource { return g.Source },
						OnChange: func(src projectgit.DiffSource) { m.act(func() { m.SetGitSource(src) })() },
						Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					},
					m.button("mobile-git-refresh", tr("Refresh"), live(m, func() bool { return g.DiffBusy || !m.Connected }), m.RefreshGitChanges),
				},
			}
			sections := append(headerNodes, sourceBar)
			if g.DiffErr != "" {
				sections = append(sections, core.Text{Content: g.DiffErr, StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: colors.Danger()} }})
			}
			if g.DiffBusy && g.Diff == nil {
				sections = append(sections, groupedState(cx, "file-diff", func() string { return tr("Loading changes…") }, func() bool { return true }, nil))
				return m.groupedPage(cx, sections...)
			}
			if g.Diff == nil || len(g.Diff.Files) == 0 {
				sections = append(sections, groupedState(cx, "file-diff", func() string { return tr("No changes") }, nil, nil))
				return m.groupedPage(cx, sections...)
			}
			var fileRows []gRow
			for i, f := range g.Diff.Files {
				idx, file := i, f
				val := fmt.Sprintf("+%d −%d", file.Added, file.Deleted)
				if file.Binary {
					val = tr("Binary")
				}
				fileRows = append(fileRows, gRow{
					ID:      "git-file-" + file.Path,
					Label:   file.Path,
					Value:   func() string { return val },
					Checked: func() bool { return g.SelectedPath == file.Path },
					Press:   func() { m.SelectGitFile(idx) },
				})
			}
			sections = append(sections, m.group(cx, fmt.Sprintf(tr("%d files"), len(g.Diff.Files)), nil, fileRows...))
			if g.SideNote != "" {
				sections = append(sections, groupedState(cx, "file", func() string { return g.SideNote }, nil, nil))
			} else if g.SideReady {
				sections = append(sections, core.View{
					TestID: "mobile-git-diff",
					StyleFunc: func() core.Style {
						return core.Style{MinHeight: core.Pt(240), MaxHeight: core.Pt(420), CornerRadius: 12, Overflow: core.Hidden, Background: colors.Canvas(), BorderWidth: 1, BorderColor: colors.Line()}
					},
					Children: []core.Node{
						diff.DiffView{
							Language:   g.SelectedPath,
							Unified:    true,
							Selectable: true,
							OldValue:   func() string { return g.OldText },
							NewValue:   func() string { return g.NewText },
							Style:      ui.FillRest,
						},
					},
				})
			}
			return m.groupedPage(cx, sections...)
		}

		// Worktrees tab
		sections := append(headerNodes, m.button("mobile-wt-refresh", tr("Refresh"), live(m, func() bool { return scanning || !m.Connected }), m.RefreshGitWorktrees))
		if scanning && len(g.Rows) == 0 {
			sections = append(sections, groupedState(cx, "git-branch", func() string { return tr("Scanning worktrees…") }, func() bool { return true }, nil))
		}
		if g.WorktreesErr != "" {
			sections = append(sections, core.Text{Content: g.WorktreesErr, StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: colors.Danger()} }})
		}
		if g.ActionMsg != "" {
			sections = append(sections, core.Text{Content: g.ActionMsg, Style: core.Style{FontSize: 13}})
		}
		if len(g.Rows) == 0 && !scanning && g.WorktreesErr == "" {
			sections = append(sections, groupedState(cx, "git-branch", func() string { return tr("No Git worktrees in this workspace.") }, nil, nil))
		}
		for _, wt := range g.Rows {
			wt := wt
			label := wt.Branch
			if label == "" && len(wt.Head) >= 8 {
				label = wt.Head[:8]
			}
			detail := nswidgets.WorktreeIntegrationLabel(wt)
			if wt.Error != "" {
				detail = wt.Error
			}
			var actions []core.Node
			if wt.Error == "" && m.State.ProjectGitReview {
				actions = append(actions, m.button("wt-diff-"+wt.Branch, tr("Worktree changes"), func() bool { return g.ActionBusy }, func() { m.ReviewGitWorktree(wt) }))
				if wt.State == worktree.NeedsMerge && !wt.Dirty {
					actions = append(actions, m.button("wt-merge-"+wt.Branch, tr("Merge worktree"), func() bool { return g.ActionBusy }, func() {
						confirmDir.Set(wt.Directory)
						confirmPush.Set(false)
					}))
				}
				if wt.State == worktree.NeedsPush && !wt.Dirty && wt.Upstream != "" {
					actions = append(actions, m.button("wt-push-"+wt.Branch, tr("Push target branch"), func() bool { return g.ActionBusy }, func() {
						confirmDir.Set(wt.Directory)
						confirmPush.Set(true)
					}))
				}
			}
			cardChildren := []core.Node{
				core.Text{Content: label, Style: core.Style{FontSize: 16, FontWeight: 600}},
				core.Text{Content: wt.Directory, StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: colors.Muted()} }},
				core.Text{Content: detail, StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: colors.Muted()} }},
			}
			if len(actions) > 0 {
				cardChildren = append(cardChildren, row(actions...))
			}
			if confirmDir.Get() == wt.Directory {
				title, msg := nswidgets.GitWorktreeConfirmation(wt, confirmPush.Get())
				cardChildren = append(cardChildren,
					core.Text{Content: msg, Style: core.Style{FontSize: 13}},
					row(
						m.button("wt-confirm-cancel", tr("Cancel"), nil, func() { confirmDir.Set("") }),
						m.button("wt-confirm-apply", title, nil, func() {
							push := confirmPush.Get()
							confirmDir.Set("")
							m.ApplyGitWorktree(wt, push)
						}),
					),
				)
			}
			if g.ActionDir == wt.Directory && strings.TrimSpace(g.ActionPatch) != "" {
				cardChildren = append(cardChildren, core.Scroll{
					Style:    core.Style{MaxHeight: core.Pt(200)},
					Children: []core.Node{core.Text{Content: g.ActionPatch, Selectable: core.SelectableOn, Style: core.Style{FontSize: 11}}},
				})
			}
			sections = append(sections, core.View{
				StyleFunc: func() core.Style {
					return core.Style{Padding: core.All(12), Gap: 6, CornerRadius: 12, Background: colors.Panel()}
				},
				Children: cardChildren,
			})
		}
		return m.groupedPage(cx, sections...)
	})
}
