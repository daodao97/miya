package desktopui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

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

type worktreeActionState struct {
	directory string
	patch     string
	message   string
	busy      bool
	truncated bool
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
		})
	})
}

func (app *App) worktreesView(c *ui.Context, p *panelProject) {
	s := &p.worktrees
	if !s.busy {
		if until := time.Until(s.scanned.Add(30 * time.Second)); until > 0 {
			c.After(until)
		} else {
			app.refreshWorktrees(p)
		}
	}
	ui.Scroll(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Padding(10, 12).Gap(8).Children(func() {
			app.worktreeList(c, p)
		})
	})
}

func (app *App) worktreeList(c *ui.Context, p *panelProject) {
	s := &p.worktrees
	if s.busy {
		widgets.MutedText(c, tr("Scanning worktrees…"))
	}
	if s.err != "" {
		ui.Text(c, s.err).TextColor(widgets.Danger).Wrap()
	}
	if message := p.worktreeAction.message; message != "" {
		ui.Text(c, message).FillWidth().Wrap()
	}
	if len(s.rows) == 0 {
		if !s.busy && s.err == "" {
			widgets.MutedText(c, tr("No Git worktrees in this workspace.")).Wrap()
		}
		return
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
	for _, pending := range []bool{true, false} {
		heading := false
		for _, row := range s.rows {
			integrated := row.State == worktree.Integrated || row.State == worktree.InLocalTarget
			if pending != (row.Dirty || !integrated || row.Error != "") {
				continue
			}
			if !heading {
				label := tr("Integrated")
				if pending {
					label = tr("Pending integration")
				}
				ui.Text(c.Key(label), label).FontSize(12).FontWeight(600).TextColor(widgets.Muted)
				heading = true
			}
			app.integrationWorktreeRow(c.Key(row.Directory), p, row, recent[row.Directory])
		}
	}
}

func (app *App) integrationWorktreeRow(c *ui.Context, p *panelProject, row worktree.Integration, recent model.Thread) {
	ui.Column(c).FillWidth().Padding(6, 0).Gap(3).BorderWidth(1, 0, 0, 0).BorderColor(widgets.Line).Children(func() {
		head := row.Head
		if len(head) > 8 {
			head = head[:8]
		}
		label := row.Branch
		if label == "" {
			label = fmt.Sprintf(tr("Detached HEAD: %s"), head)
		} else {
			label += " · " + head
		}
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			widgets.Icon(c, "git-branch", 13, widgets.Muted)
			ui.Text(c, label).FontSize(12).FontWeight(600).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(label)
		})
		ui.Text(c, row.Directory).FontSize(11).TextColor(widgets.Muted).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(row.Directory)
		if row.Error != "" {
			ui.Text(c, row.Error).TextColor(widgets.Danger).Wrap()
		} else {
			ui.Text(c, widgets.WorktreeIntegrationLabel(row)).FontSize(11).TextColor(widgets.Muted).Wrap()
		}
		ui.Row(c).FillWidth().Gap(4).Wrap().Children(func() {
			if widgets.Quiet(c.Key("open-folder")).Children(func() {
				ui.Text(c, tr("Open folder"))
			}).Clicked() {
				if err := mygo.Shell.OpenPath(row.Directory); err != nil {
					p.worktrees.err = err.Error()
				}
			}
			if recent.ID != 0 && widgets.Quiet(c.Key("conversation")).Children(func() {
				ui.Text(c, tr("Recent conversation"))
			}).Clicked() {
				app.SelectThread(recent)
			}
			if row.Error == "" && widgets.Quiet(c.Key("diff")).Disabled(p.worktreeAction.busy).Children(func() {
				ui.Text(c, tr("Worktree changes"))
			}).Clicked() {
				app.reviewWorktree(p, row)
			}
			if row.Error == "" && row.State == worktree.NeedsMerge && !row.Dirty && widgets.Quiet(c.Key("merge")).Disabled(p.worktreeAction.busy).Children(func() {
				ui.Text(c, tr("Merge worktree"))
			}).Clicked() {
				app.confirmWorktreeAction(p, row, false)
			}
			if row.Error == "" && row.State == worktree.NeedsPush && row.Branch == row.Target && widgets.Quiet(c.Key("push")).Disabled(p.worktreeAction.busy).Children(func() {
				ui.Text(c, tr("Push target branch"))
			}).Clicked() {
				app.confirmWorktreeAction(p, row, true)
			}
		})
		if action := p.worktreeAction; action.directory == row.Directory {
			if action.busy {
				ui.Text(c, tr("Loading…")).TextColor(widgets.Muted)
			} else if action.patch != "" {
				ui.Scroll(c.Key("patch")).FillWidth().MaxHeight(360).Children(func() {
					ui.Text(c, action.patch).FillWidth().Font(widgets.MonoFont).Wrap().Selectable()
				})
				if action.truncated {
					ui.Text(c, tr("Diff preview truncated.")).TextColor(widgets.Muted)
				}
			}
		}
	})
}

func (app *App) reviewWorktree(p *panelProject, row worktree.Integration) {
	if p.worktreeAction.directory == row.Directory {
		p.worktreeAction = worktreeActionState{}
		return
	}
	p.worktreeAction = worktreeActionState{directory: row.Directory, busy: true}
	uiruntime.GoAsync(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		patch, truncated, err := worktree.IntegrationDiff(ctx, row)
		app.C.Dispatch(func() {
			result := worktreeActionState{directory: row.Directory, patch: patch, truncated: truncated}
			if err != nil {
				result.message = tr(err.Error())
			} else if patch == "" {
				result.message = tr("No tracked changes to show.")
			}
			p.worktreeAction = result
		})
	})
}

func (app *App) confirmWorktreeAction(p *panelProject, row worktree.Integration, push bool) {
	title, message := tr("Merge worktree"), fmt.Sprintf(tr("Fast-forward %s to %s? This will update its checkout."), row.Target, row.Head)
	if push {
		title, message = tr("Push target branch"), fmt.Sprintf(tr("Push %s to %s?"), row.Target, row.Upstream)
	}
	parent := app.hostWindow()
	p.worktreeAction = worktreeActionState{directory: row.Directory, busy: true}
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
			p.worktreeAction = worktreeActionState{}
			if err != nil {
				p.worktreeAction.message = tr(err.Error())
			} else if confirmed {
				p.worktreeAction.message = tr("Git action completed.")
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
