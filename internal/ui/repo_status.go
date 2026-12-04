package desktopui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	projectgit "miya/internal/project/git"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

type repoStatusState struct {
	mu           sync.Mutex
	cwd          string
	status       projectgit.RepoStatus
	busy         bool
	gen          int
	loadedAt     time.Time
	lastTurnBusy bool
}

func (app *App) repoRootFor(t model.Thread) string {
	if t.ID != 0 {
		if root := app.C.ThreadWorkspace(t.ID); root != "" {
			return root
		}
	}
	return app.C.State().Cwd
}

func (app *App) currentRepoStatus(t model.Thread) projectgit.RepoStatus {
	root := app.repoRootFor(t)
	s := &app.repoStatus
	s.mu.Lock()
	if root == "" {
		s.cwd = ""
		s.status = projectgit.RepoStatus{}
		s.busy = false
		s.loadedAt = time.Time{}
		s.lastTurnBusy = t.Busy
		s.gen++
		s.mu.Unlock()
		return projectgit.RepoStatus{}
	}
	refresh := false
	if s.cwd != root {
		s.cwd = root
		s.status = projectgit.RepoStatus{}
		s.busy = false
		s.loadedAt = time.Time{}
		s.lastTurnBusy = t.Busy
		s.gen++
		refresh = true
	} else {
		if s.lastTurnBusy && !t.Busy {
			s.busy = false
			s.gen++
			refresh = true
		} else if !s.busy {
			ttl := 5 * time.Second
			if t.Busy {
				ttl = 3 * time.Second
			}
			if s.loadedAt.IsZero() || time.Since(s.loadedAt) >= ttl {
				refresh = true
			}
		}
		s.lastTurnBusy = t.Busy
	}
	st := s.status
	if !refresh {
		s.mu.Unlock()
		return st
	}
	s.busy = true
	gen := s.gen
	s.mu.Unlock()
	app.fetchRepoStatus(root, gen)
	return st
}

func (app *App) forceRefreshRepoStatus(root string) {
	if root == "" {
		root = app.C.State().Cwd
	}
	if root == "" {
		return
	}
	s := &app.repoStatus
	s.mu.Lock()
	if s.cwd != root {
		s.cwd = root
		s.status = projectgit.RepoStatus{}
	}
	s.gen++
	s.busy = true
	gen := s.gen
	s.mu.Unlock()
	app.fetchRepoStatus(root, gen)
}

func (app *App) fetchRepoStatus(root string, gen int) {
	files := app.C.WorkspaceFiles()
	parent := app.C.State().Ctx
	if parent == nil {
		parent = context.Background()
	}
	uiruntime.GoAsync(func() {
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		st, err := files.RepoStatus(ctx, root)
		app.C.Dispatch(func() {
			s := &app.repoStatus
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.gen != gen || s.cwd != root {
				return
			}
			s.busy = false
			s.loadedAt = time.Now()
			if err == nil {
				s.status = st
			}
		})
	})
}

func (app *App) headerRepoStatus(c *ui.Context, t model.Thread) {
	st := app.currentRepoStatus(t)
	if !st.IsRepo || st.HeadLabel() == "" {
		return
	}
	head := st.HeadLabel()
	icon := "git-branch"
	if st.Detached && st.Tag == "" {
		icon = "git-commit"
	}
	b := widgets.Quiet(c.Key("repo-status")).PaddingX(8).Gap(6).
		MaxWidth(320).MinWidth(0).Shrink(1).Transition(widgets.HoverColors).
		Label(repoStatusLabel(st)).Tooltip(repoStatusTooltip(st))
	b.Children(func() {
		widgets.Icon(c, icon, 13, widgets.Muted)
		ui.Text(c, head).FontSize(12).TextColor(widgets.Muted).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…")
		if st.Ahead > 0 || st.Behind > 0 {
			ui.Row(c.Key("commits")).Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
				if st.Ahead > 0 {
					ui.Text(c, fmt.Sprintf("↑%d", st.Ahead)).FontSize(11).TextColor(widgets.Success).Shrink(0)
				}
				if st.Behind > 0 {
					ui.Text(c, fmt.Sprintf("↓%d", st.Behind)).FontSize(11).TextColor(widgets.WarnInk).Shrink(0)
				}
			})
		}
		if st.TotalChanges() > 0 {
			ui.Row(c.Key("changes")).Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
				if st.Conflicted > 0 {
					ui.Text(c, fmt.Sprintf("~%d", st.Conflicted)).FontSize(11).TextColor(widgets.Danger).Shrink(0)
				}
				if st.Staged > 0 {
					ui.Text(c, fmt.Sprintf("+%d", st.Staged)).FontSize(11).TextColor(widgets.Success).Shrink(0)
				}
				if st.Unstaged > 0 {
					ui.Text(c, fmt.Sprintf("!%d", st.Unstaged)).FontSize(11).TextColor(widgets.WarnInk).Shrink(0)
				}
				if st.Untracked > 0 {
					ui.Text(c, fmt.Sprintf("?%d", st.Untracked)).FontSize(11).TextColor(widgets.LinkInk).Shrink(0)
				}
			})
		}
	})
	if b.Clicked() {
		p := app.Panel()
		app.openSurface(p, surfaceDiff)
		if root := app.repoRootFor(t); root != p.project.Cwd {
			app.forceRefreshRepoStatus(root)
		}
	}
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

func repoStatusTooltip(st projectgit.RepoStatus) string {
	var lines []string
	head := st.HeadLabel()
	if st.Detached {
		lines = append(lines, fmt.Sprintf(tr("Detached HEAD: %s"), head))
	} else {
		line := fmt.Sprintf(tr("Branch: %s"), head)
		if st.Upstream != "" {
			line += " (" + st.Upstream + ")"
		}
		lines = append(lines, line)
	}
	if st.Ahead > 0 || st.Behind > 0 {
		var ab []string
		if st.Ahead > 0 {
			ab = append(ab, fmt.Sprintf(tr("Ahead %d"), st.Ahead))
		}
		if st.Behind > 0 {
			ab = append(ab, fmt.Sprintf(tr("Behind %d"), st.Behind))
		}
		lines = append(lines, strings.Join(ab, " · "))
	}
	if st.TotalChanges() > 0 {
		var ch []string
		if st.Conflicted > 0 {
			ch = append(ch, fmt.Sprintf(tr("Conflicted %d"), st.Conflicted))
		}
		if st.Staged > 0 {
			ch = append(ch, fmt.Sprintf(tr("Staged %d"), st.Staged))
		}
		if st.Unstaged > 0 {
			ch = append(ch, fmt.Sprintf(tr("Modified %d"), st.Unstaged))
		}
		if st.Untracked > 0 {
			ch = append(ch, fmt.Sprintf(tr("Untracked %d"), st.Untracked))
		}
		lines = append(lines, strings.Join(ch, " · "))
	} else {
		lines = append(lines, tr("Working tree clean"))
	}
	lines = append(lines, tr("Click to review changes"))
	return strings.Join(lines, "\n")
}
