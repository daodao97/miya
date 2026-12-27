package nsui

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/chat/model"
	"miya/internal/nswidgets"
	"miya/internal/project/worktree"
)

type worktreeState struct {
	busy    bool
	rows    []worktree.Integration
	err     string
	scanned time.Time
}

type worktreeActionState struct {
	directory string
	patch     string
	message   string
	busy      bool
	truncated bool
	confirm   *worktreeConfirm
}

type worktreeConfirm struct {
	row  worktree.Integration
	push bool
}

func (p *panel) refreshWorktrees() {
	st := p.worktrees.GetUntracked()
	root := p.cwd.GetUntracked()
	if st.busy || root == "" || p.host.RemoteHost() {
		return
	}
	st.busy = true
	st.err = ""
	p.worktrees.Set(st)
	parent := p.context()
	go func() {
		ctx, cancel := context.WithTimeout(parent, 25*time.Second)
		defer cancel()
		rows, err := worktree.InspectIntegration(ctx, root)
		var problem string
		if err != nil && !errors.Is(err, worktree.ErrNotRepository) {
			problem = err.Error()
		}
		p.cx.Post(func() {
			if p.cwd.GetUntracked() != root {
				return
			}
			p.worktrees.Set(worktreeState{rows: rows, err: problem, scanned: time.Now()})
		})
	}()
}

func (p *panel) reviewWorktree(row worktree.Integration) {
	cur := p.worktreeAction.GetUntracked()
	if cur.directory == row.Directory && cur.confirm == nil {
		p.worktreeAction.Set(worktreeActionState{})
		return
	}
	p.worktreeAction.Set(worktreeActionState{directory: row.Directory, busy: true})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		patch, truncated, err := worktree.IntegrationDiff(ctx, row)
		p.cx.Post(func() {
			res := worktreeActionState{directory: row.Directory, patch: patch, truncated: truncated}
			if err != nil {
				res.message = tr(err.Error())
			} else if patch == "" {
				res.message = tr("No tracked changes to show.")
			}
			p.worktreeAction.Set(res)
		})
	}()
}

func (p *panel) applyWorktree(row worktree.Integration, push bool) {
	p.worktreeAction.Set(worktreeActionState{directory: row.Directory, busy: true})
	root := p.cwd.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := worktree.ApplyIntegration(ctx, row, push)
		p.cx.Post(func() {
			res := worktreeActionState{}
			if err != nil {
				res.message = tr(err.Error())
			} else {
				res.message = tr("Git action completed.")
			}
			p.worktreeAction.Set(res)
			p.refreshWorktrees()
			if p.cwd.GetUntracked() == root {
				if p.find(surfaceReview) != nil {
					p.refreshDiff()
				}
				if p.onRepoChanged != nil {
					p.onRepoChanged(root)
				}
			}
		})
	}()
}

func (p *panel) worktreesView(cx *core.Scope) core.Node {
	colors := nswidgets.ColorsOf(cx)
	cx.Effect(func() {
		p.cwd.Get()
		cx.Untrack(func() {
			st := p.worktrees.GetUntracked()
			if !st.busy && (st.scanned.IsZero() || time.Since(st.scanned) >= 30*time.Second) {
				p.refreshWorktrees()
			}
		})
	})
	return core.View{TestID: "panel-worktrees", Style: ui.FillRest, Children: []core.Node{
		panelBar(cx,
			core.Text{Content: tr("Worktrees"), Style: core.Style{FontSize: 12, FontWeight: ui.Semibold, FlexGrow: 1}},
			core.Show{When: func() bool { return p.worktrees.Get().busy }, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 12} }},
			nswidgets.ToolButton("refresh", tr("Refresh"), p.refreshWorktrees),
		),
		core.Scroll{Style: ui.FillRest, Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				st := p.worktrees.Get()
				act := p.worktreeAction.Get()
				recent := make(map[string]model.Thread)
				for _, project := range p.host.ThreadRefProjects() {
					clean := filepath.Clean(project.Path)
					for _, t := range project.Threads {
						if t.ID != 0 && t.LastActivityAt >= recent[clean].LastActivityAt {
							recent[clean] = t
						}
					}
				}
				var nodes []core.Node
				if st.busy && len(st.rows) == 0 {
					nodes = append(nodes, nswidgets.MutedText(cx, func() string { return tr("Scanning worktrees…") }))
				}
				if st.err != "" {
					nodes = append(nodes, core.Text{Content: st.err, Selectable: core.SelectableOn, StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: colors.Danger()} }})
				}
				if act.message != "" {
					nodes = append(nodes, core.Text{Content: act.message, Selectable: core.SelectableOn, Style: core.Style{FontSize: 12}})
				}
				if act.confirm != nil {
					c := act.confirm
					title, msg := nswidgets.GitWorktreeConfirmation(c.row, c.push)
					nodes = append(nodes, autoCard(cx,
						core.Text{Content: title, Style: core.Style{FontSize: 13, FontWeight: ui.Semibold}},
						core.Text{Content: msg, StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: colors.Muted()} }},
						settingsActions(
							settingsButton("worktree-confirm-cancel", tr("Cancel"), func() { p.worktreeAction.Set(worktreeActionState{}) }, nil),
							ui.Button{TestID: "worktree-confirm-apply", Text: title, OnPress: func() { p.applyWorktree(c.row, c.push) }},
						),
					))
				}
				if len(st.rows) == 0 && !st.busy && st.err == "" {
					nodes = append(nodes, nswidgets.MutedText(cx, func() string { return tr("No Git worktrees in this workspace.") }))
				}
				for _, pending := range []bool{true, false} {
					heading := false
					for _, row := range st.rows {
						row := row
						integrated := row.State == worktree.Integrated || row.State == worktree.InLocalTarget
						if pending != (row.Dirty || !integrated || row.Error != "") {
							continue
						}
						if !heading {
							label := tr("Integrated")
							if pending {
								label = tr("Pending integration")
							}
							nodes = append(nodes, core.Text{Content: label, StyleFunc: func() core.Style { return core.Style{FontSize: 12, FontWeight: ui.Semibold, Color: colors.Muted()} }})
							heading = true
						}
						nodes = append(nodes, p.worktreeRow(cx, row, act, recent[filepath.Clean(row.Directory)]))
					}
				}
				return core.View{Style: core.Style{Padding: core.Symmetric(10, 12), Gap: 8}, Children: nodes}
			}),
		}},
	}}
}

func (p *panel) worktreeRow(cx *core.Scope, row worktree.Integration, act worktreeActionState, recent model.Thread) core.Node {
	colors := nswidgets.ColorsOf(cx)
	head := row.Head
	if len(head) > 8 {
		head = head[:8]
	}
	title := row.Branch
	if title == "" {
		title = head
	}
	summary := nswidgets.WorktreeIntegrationLabel(row)
	if row.Error != "" {
		summary = row.Error
	}
	actions := []core.Node{
		settingsButton("wt-open-"+filepath.Base(row.Directory), tr("Open folder"), func() {
			cx.OpenURL((&url.URL{Scheme: "file", Path: row.Directory}).String(), nil)
		}, nil),
	}
	if recent.ID != 0 {
		actions = append(actions, settingsButton("wt-thread-"+filepath.Base(row.Directory), tr("Recent conversation"), func() {
			p.host.SelectThread(recent)
		}, nil))
	}
	if row.Error == "" {
		actions = append(actions, settingsButton("wt-diff-"+filepath.Base(row.Directory), tr("Worktree changes"), func() {
			p.reviewWorktree(row)
		}, func() bool { return act.busy }))
		if row.State == worktree.NeedsMerge && !row.Dirty {
			actions = append(actions, settingsButton("wt-merge-"+filepath.Base(row.Directory), tr("Merge worktree"), func() {
				p.worktreeAction.Set(worktreeActionState{directory: row.Directory, confirm: &worktreeConfirm{row: row, push: false}})
			}, func() bool { return act.busy }))
		}
		if row.State == worktree.NeedsPush && !row.Dirty && row.Upstream != "" {
			actions = append(actions, settingsButton("wt-push-"+filepath.Base(row.Directory), tr("Push target branch"), func() {
				p.worktreeAction.Set(worktreeActionState{directory: row.Directory, confirm: &worktreeConfirm{row: row, push: true}})
			}, func() bool { return act.busy }))
		}
	}
	children := []core.Node{
		core.Text{Content: title, Selectable: core.SelectableOn, Style: core.Style{FontSize: 13, FontWeight: ui.Semibold}},
		core.Text{Content: row.Directory, Selectable: core.SelectableOn, StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.Muted()} }},
		core.Text{Content: summary, Selectable: core.SelectableOn, StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: colors.Muted()} }},
		settingsActions(actions...),
	}
	if act.directory == row.Directory && act.patch != "" {
		children = append(children, core.Scroll{
			Style: core.Style{MaxHeight: core.Pt(240)},
			Children: []core.Node{
				core.Text{Content: act.patch, Selectable: core.SelectableOn, Style: core.Style{FontSize: 11}},
			},
		})
		if act.truncated {
			children = append(children, nswidgets.MutedText(cx, func() string { return tr("Diff truncated.") }))
		}
	}
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{Padding: core.Symmetric(8, 0), Gap: 4, Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: colors.Line()}}
		},
		Children: children,
	}
}
