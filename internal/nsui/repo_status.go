package nsui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/chat/model"
	"miya/internal/nswidgets"
	projectgit "miya/internal/project/git"
)

type repoStatusBar struct {
	cx       *core.Scope
	host     Host
	status   *core.Signal[projectgit.RepoStatus]
	cwd      string
	gen      int
	busy     bool
	loadedAt time.Time
	lastBusy bool
}

func newRepoStatusBar(cx *core.Scope, c Host) *repoStatusBar {
	return &repoStatusBar{
		cx:     cx,
		host:   c,
		status: core.NewSignal(cx, projectgit.RepoStatus{}),
	}
}

func (r *repoStatusBar) rootFor(t model.Thread) string {
	if t.ID != 0 {
		if ws := r.host.ThreadWorkspace(t.ID); ws != "" {
			return ws
		}
	}
	return r.host.State().Cwd
}

func (r *repoStatusBar) forceRefresh(root string) {
	if root == "" {
		root = r.host.State().Cwd
	}
	if root == "" {
		return
	}
	if r.cwd != root {
		r.cwd = root
		r.status.Set(projectgit.RepoStatus{})
	}
	r.gen++
	r.busy = true
	r.fetch(root, r.gen)
}

func (r *repoStatusBar) sync(root string, turnBusy bool) {
	if root == "" {
		r.cwd = ""
		r.status.Set(projectgit.RepoStatus{})
		r.busy = false
		r.loadedAt = time.Time{}
		r.lastBusy = turnBusy
		r.gen++
		return
	}
	refresh := false
	if r.cwd != root {
		r.cwd = root
		r.status.Set(projectgit.RepoStatus{})
		r.busy = false
		r.loadedAt = time.Time{}
		r.lastBusy = turnBusy
		r.gen++
		refresh = true
	} else {
		if r.lastBusy && !turnBusy {
			r.busy = false
			r.gen++
			refresh = true
		} else if !r.busy {
			ttl := 5 * time.Second
			if turnBusy {
				ttl = 3 * time.Second
			}
			if r.loadedAt.IsZero() || time.Since(r.loadedAt) >= ttl {
				refresh = true
			}
		}
		r.lastBusy = turnBusy
	}
	if !refresh {
		return
	}
	r.busy = true
	r.fetch(root, r.gen)
}

func (r *repoStatusBar) fetch(root string, gen int) {
	files := r.host.WorkspaceFiles()
	parent := r.host.State().Ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		st, err := files.RepoStatus(ctx, root)
		r.cx.Post(func() {
			if r.gen != gen || r.cwd != root {
				return
			}
			r.busy = false
			r.loadedAt = time.Now()
			if err == nil {
				r.status.Set(st)
			}
		})
	}()
}

func (r *repoStatusBar) view(cx *core.Scope, onOpenReview func()) core.Node {
	current := Live(r.host.Current)
	cwd := Live(func() string { return r.host.State().Cwd })
	cx.Effect(func() {
		t := current()
		_ = cwd()
		root := r.rootFor(t)
		cx.Untrack(func() {
			r.sync(root, t.Busy)
		})
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		st := r.status.Get()
		if !st.IsRepo || st.HeadLabel() == "" {
			return core.Group(nil)
		}
		colors := nswidgets.ColorsOf(cx)
		icon := "git-branch"
		if st.Detached && st.Tag == "" {
			icon = "git-commit"
		}
		parts := []core.Node{
			nswidgets.Icon(icon, 13, colors.Muted),
			core.Text{
				Content:  st.HeadLabel(),
				MaxLines: 1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12, Color: colors.Muted(), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
				},
			},
		}
		if st.Ahead > 0 {
			parts = append(parts, core.Text{
				Content:   fmt.Sprintf("↑%d", st.Ahead),
				StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.Success(), FlexShrink: core.NoShrink} },
			})
		}
		if st.Behind > 0 {
			parts = append(parts, core.Text{
				Content:   fmt.Sprintf("↓%d", st.Behind),
				StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.WarnInk(), FlexShrink: core.NoShrink} },
			})
		}
		if st.Conflicted > 0 {
			parts = append(parts, core.Text{
				Content:   fmt.Sprintf("~%d", st.Conflicted),
				StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.Danger(), FlexShrink: core.NoShrink} },
			})
		}
		if st.Staged > 0 {
			parts = append(parts, core.Text{
				Content:   fmt.Sprintf("+%d", st.Staged),
				StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.Success(), FlexShrink: core.NoShrink} },
			})
		}
		if st.Unstaged > 0 {
			parts = append(parts, core.Text{
				Content:   fmt.Sprintf("!%d", st.Unstaged),
				StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.WarnInk(), FlexShrink: core.NoShrink} },
			})
		}
		if st.Untracked > 0 {
			parts = append(parts, core.Text{
				Content:   fmt.Sprintf("?%d", st.Untracked),
				StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.Link(), FlexShrink: core.NoShrink} },
			})
		}
		btn := core.View{
			TestID:  "repo-status",
			Role:    core.RoleButton,
			Label:   repoStatusLabel(st),
			OnPress: func(core.PressEvent) { onOpenReview() },
			Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Height: core.Pt(26), Padding: core.Symmetric(0, 8), CornerRadius: 6, MaxWidth: core.Pt(320), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
			StyleFunc: func() core.Style {
				return core.Style{Hover: &core.Style{Background: colors.Hover()}}
			},
			Children: parts,
		}
		return ui.Tooltip{Text: nswidgets.GitSummary(st), Trigger: btn}
	})
}

func repoStatusLabel(st projectgit.RepoStatus) string {
	parts := []string{st.HeadLabel()}
	if st.Ahead > 0 {
		parts = append(parts, fmt.Sprintf("↑%d", st.Ahead))
	}
	if st.Behind > 0 {
		parts = append(parts, fmt.Sprintf("↓%d", st.Behind))
	}
	if st.Conflicted > 0 {
		parts = append(parts, fmt.Sprintf("~%d", st.Conflicted))
	}
	if st.Staged > 0 {
		parts = append(parts, fmt.Sprintf("+%d", st.Staged))
	}
	if st.Unstaged > 0 {
		parts = append(parts, fmt.Sprintf("!%d", st.Unstaged))
	}
	if st.Untracked > 0 {
		parts = append(parts, fmt.Sprintf("?%d", st.Untracked))
	}
	return strings.Join(parts, " ")
}
