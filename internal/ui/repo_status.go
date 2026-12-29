package desktopui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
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

func (app *App) currentRepoStatus(root string, turnBusy bool) projectgit.RepoStatus {
	s := &app.repoStatus
	s.mu.Lock()
	if root == "" {
		s.cwd = ""
		s.status = projectgit.RepoStatus{}
		s.busy = false
		s.loadedAt = time.Time{}
		s.lastTurnBusy = turnBusy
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
		s.lastTurnBusy = turnBusy
		s.gen++
		refresh = true
	} else {
		if s.lastTurnBusy && !turnBusy {
			s.busy = false
			s.gen++
			refresh = true
		} else if !s.busy {
			ttl := 5 * time.Second
			if turnBusy {
				ttl = 3 * time.Second
			}
			if s.loadedAt.IsZero() || time.Since(s.loadedAt) >= ttl {
				refresh = true
			}
		}
		s.lastTurnBusy = turnBusy
	}
	st := s.status
	if !refresh {
		s.mu.Unlock()
		return st
	}
	s.busy = true
	gen := s.gen
	s.mu.Unlock()
	app.fetchRepoStatus(root, gen, ui.Current().Post)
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
	app.fetchRepoStatus(root, gen, app.C.Dispatch)
}

func (app *App) fetchRepoStatus(root string, gen int, dispatch func(func())) {
	files := app.C.WorkspaceFiles()
	parent := app.C.State().Ctx
	if parent == nil {
		parent = context.Background()
	}
	uiruntime.GoAsync(func() {
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		st, err := files.RepoStatus(ctx, root)
		dispatch(func() {
			defer app.Bump()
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

func (app *App) headerRepoStatusSlot() {
	ui.DynamicOn(func() projectgit.RepoStatus {
		app.track()
		if app.Section != "" {
			return projectgit.RepoStatus{}
		}
		if _, inBot := app.chatBot(); inBot {
			return projectgit.RepoStatus{}
		}
		t := app.C.Current()
		return app.currentRepoStatus(app.repoRootFor(t), t.Busy)
	}, func(st projectgit.RepoStatus) {
		app.renderHeaderRepoStatus(st)
	})
}

func (app *App) headerRepoStatus(t model.Thread) {
	app.renderHeaderRepoStatus(app.currentRepoStatus(app.repoRootFor(t), t.Busy))
}

func (app *App) renderHeaderRepoStatus(st projectgit.RepoStatus) {
	if !st.IsRepo || st.HeadLabel() == "" {
		return
	}
	head := st.HeadLabel()
	icon := "git-branch"
	if st.Detached && st.Tag == "" {
		icon = "git-commit"
	}
	b := widgets.Quiet().Key("repo-status").Style(style.PaddingX(8)).Style(style.Gap(6)).
		Style(style.MaxWidth(320)).Style(style.MinWidth(0)).Style(style.Shrink(1)).Style(widgets.HoverColors).
		Label(repoStatusLabel(st)).Tooltip(repoStatusTooltip(st))
	b.Children(func() {
		widgets.Icon(icon, 13, widgets.Muted)
		ui.Text(head).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"))
		if st.Ahead > 0 || st.Behind > 0 {
			ui.Row().Key("commits").Style(style.NoShrink(true), style.Gap(4), style.Align(style.Center)).Children(func() {
				if st.Ahead > 0 {
					ui.Textf("↑%d", st.Ahead).Style(style.FontSize(11), style.TextColor(widgets.Success), style.FontFeatures("tnum"), style.NoShrink(true))
				}
				if st.Behind > 0 {
					ui.Textf("↓%d", st.Behind).Style(style.FontSize(11), style.TextColor(widgets.WarnInk), style.FontFeatures("tnum"), style.NoShrink(true))
				}
			})
		}
		if st.TotalChanges() > 0 {
			ui.Row().Key("changes").Style(style.NoShrink(true), style.Gap(4), style.Align(style.Center)).Children(func() {
				if st.Conflicted > 0 {
					ui.Textf("~%d", st.Conflicted).Style(style.FontSize(11), style.TextColor(widgets.Danger), style.FontFeatures("tnum"), style.NoShrink(true))
				}
				if st.Staged > 0 {
					ui.Textf("+%d", st.Staged).Style(style.FontSize(11), style.TextColor(widgets.Success), style.FontFeatures("tnum"), style.NoShrink(true))
				}
				if st.Unstaged > 0 {
					ui.Textf("!%d", st.Unstaged).Style(style.FontSize(11), style.TextColor(widgets.WarnInk), style.FontFeatures("tnum"), style.NoShrink(true))
				}
				if st.Untracked > 0 {
					ui.Textf("?%d", st.Untracked).Style(style.FontSize(11), style.TextColor(widgets.LinkInk), style.FontFeatures("tnum"), style.NoShrink(true))
				}
			})
		}
	})
	b.OnClick(func() {
		defer app.Bump()
		app.openSurface(app.Panel(), surfaceDiff)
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

func repoStatusTooltip(st projectgit.RepoStatus) string {
	return widgets.GitSummary(st)
}
