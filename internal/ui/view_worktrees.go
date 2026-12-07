package desktopui

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"

	"miya/internal/chat/model"
	"miya/internal/project/worktree"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

type worktreesViewState struct {
	busy    bool
	rows    []worktree.Integration
	err     string
	scanned time.Time
}

func (app *App) refreshWorktrees(p *panelProject) {
	if p.worktrees.busy || p.Cwd == "" || app.C.RemoteHost() {
		return
	}
	p.worktrees.busy = true
	p.worktrees.err = ""
	parent := app.C.State().Ctx
	if parent == nil {
		parent = context.Background()
	}
	uiruntime.GoAsync(func() {
		ctx, cancel := context.WithTimeout(parent, 25*time.Second)
		defer cancel()
		rows, err := worktree.InspectIntegration(ctx, p.Cwd)
		var problem string
		if err != nil && !errors.Is(err, worktree.ErrNotRepository) {
			problem = err.Error()
		}
		app.C.Dispatch(func() {
			p.worktrees = worktreesViewState{rows: rows, err: problem, scanned: time.Now()}
			app.Bump()
		})
	})
}

func (app *App) worktreesView(p *panelProject) {
	widgets.TimedView(app.track, func(after func(time.Duration)) {
		s := &p.worktrees
		if !s.busy {
			if until := time.Until(s.scanned.Add(30 * time.Second)); until > 0 {
				// TODO(mygo 1.0): after(d) asked for a frame later; after(d, fn) runs fn then (returning a cancel func): change state in fn
				after(until)
			} else {
				app.refreshWorktrees(p)
			}
		}
		recent := make(map[string]model.Thread)
		for _, project := range app.C.ThreadRefProjects() {
			path := filepath.Clean(project.Path)
			for _, thread := range project.Threads {
				if thread.ID != 0 && thread.LastActivityAt >= recent[path].LastActivityAt {
					recent[path] = thread
				}
			}
		}
		widgets.GitWorktrees(s.rows, s.busy, s.err, p.worktreeAction, widgets.GitWorktreeActions{
			OpenFolder: func(row worktree.Integration) {
				if err := mygo.Shell.OpenPath(row.Directory); err != nil {
					s.err = err.Error()
				}
			},
			Recent: func(dir string) func() {
				thread := recent[dir]
				if thread.ID == 0 {
					return nil
				}
				return func() { app.SelectThread(thread) }
			},
			Review: func(row worktree.Integration) { app.reviewWorktree(p, row) },
			Apply:  func(row worktree.Integration, push bool) { app.confirmWorktreeAction(p, row, push) },
		})
	})
}

func (app *App) reviewWorktree(p *panelProject, row worktree.Integration) {
	if p.worktreeAction.Directory == row.Directory {
		p.worktreeAction = widgets.GitWorktreeActionState{}
		return
	}
	p.worktreeAction = widgets.GitWorktreeActionState{Directory: row.Directory, Busy: true}
	uiruntime.GoAsync(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		patch, truncated, err := worktree.IntegrationDiff(ctx, row)
		app.C.Dispatch(func() {
			result := widgets.GitWorktreeActionState{Directory: row.Directory, Patch: patch, Truncated: truncated}
			if err != nil {
				result.Message = tr(err.Error())
			} else if patch == "" {
				result.Message = tr("No tracked changes to show.")
			}
			p.worktreeAction = result
		})
	})
}

func (app *App) confirmWorktreeAction(p *panelProject, row worktree.Integration, push bool) {
	title, message := widgets.GitWorktreeConfirmation(row, push)
	parent := app.hostWindow()
	p.worktreeAction = widgets.GitWorktreeActionState{Directory: row.Directory, Busy: true}
	uiruntime.GoAsync(func() {
		choice, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Title: title, Message: message,
			Buttons: []string{tr("Cancel"), title}})
		confirmed := err == nil && choice.Button == 1
		if confirmed {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			err = worktree.ApplyIntegration(ctx, row, push)
		}
		app.C.Dispatch(func() {
			p.worktreeAction = widgets.GitWorktreeActionState{}
			if err != nil {
				p.worktreeAction.Message = tr(err.Error())
			} else if confirmed {
				p.worktreeAction.Message = tr("Git action completed.")
			}
			if confirmed {
				app.refreshWorktrees(p)
				if app.C.State().Cwd == p.Cwd {
					app.refreshDiff(p)
				}
			}
		})
	})
}
