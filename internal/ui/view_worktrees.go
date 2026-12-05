package desktopui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/project/worktree"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

const worktreesSection = "Git"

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

func (app *App) showWorktrees() {
	app.Section = worktreesSection
	app.refreshWorktrees()
}

func (app *App) refreshWorktrees() {
	if app.worktrees.busy || app.C.RemoteHost() {
		return
	}
	state := app.C.State()
	roots := []string{state.Cwd}
	for _, project := range state.Projects() {
		roots = append(roots, project.Path)
	}

	app.worktrees.busy = true
	app.worktrees.err = ""
	parent := state.Ctx
	if parent == nil {
		parent = context.Background()
	}
	uiruntime.GoAsync(func() {
		ctx, cancel := context.WithTimeout(parent, 25*time.Second)
		defer cancel()
		seen := make(map[string]bool)
		seenRows := make(map[string]bool)
		var rows []worktree.Integration
		var problems []string
		for _, root := range roots {
			if ctx.Err() != nil {
				break
			}
			if root == "" || seen[root] {
				continue
			}
			seen[root] = true
			found, err := worktree.InspectIntegration(ctx, root)
			if errors.Is(err, worktree.ErrNotRepository) {
				continue
			}
			if err != nil {
				problems = append(problems, root+": "+err.Error())
				continue
			}
			for _, row := range found {
				if !seenRows[row.Directory] {
					rows = append(rows, row)
					seenRows[row.Directory] = true
				}
				seen[row.Directory] = true
			}
		}
		if err := ctx.Err(); err != nil {
			problems = append(problems, err.Error())
		}
		app.C.Dispatch(func() {
			app.worktrees = worktreesViewState{rows: rows, err: strings.Join(problems, "\n"), scanned: time.Now()}
		})
	})
}

func (app *App) worktreesView(c *ui.Context) {
	if app.C.RemoteHost() {
		ui.Text(c, tr("Open the local workspace to inspect its worktrees.")).TextColor(widgets.Muted)
		return
	}
	s := &app.worktrees
	current := app.C.Current()
	if status := app.currentRepoStatus(current); status.IsRepo {
		ui.Text(c, widgets.GitSummary(status)).FillWidth().Wrap().Selectable()
		if widgets.Quiet(c.Key("review-current")).AlignSelf(ui.Start).Children(func() {
			ui.Text(c, tr("Open review"))
		}).Clicked() {
			app.Section = ""
			app.openSurface(app.Panel(), surfaceDiff)
		}
	}
	if !s.busy {
		if until := time.Until(s.scanned.Add(30 * time.Second)); until > 0 {
			c.After(until)
		} else {
			app.refreshWorktrees()
		}
	}
	if widgets.Quiet(c.Key("refresh")).AlignSelf(ui.Start).Disabled(s.busy).Children(func() {
		ui.Text(c, tr("Refresh"))
	}).Clicked() {
		app.refreshWorktrees()
		app.forceRefreshRepoStatus(app.repoRootFor(current))
	}
	if s.busy {
		ui.Text(c, tr("Scanning worktrees…")).TextColor(widgets.Muted)
	}
	if s.err != "" {
		ui.Text(c, s.err).TextColor(widgets.Danger).Wrap()
	}
	if message := app.worktreeAction.message; message != "" {
		ui.Text(c, message).FillWidth().Wrap()
	}
	if len(s.rows) == 0 && !s.busy && s.err == "" {
		ui.Text(c, tr("No Git worktrees in this workspace.")).TextColor(widgets.Muted)
		return
	}
	if len(s.rows) != 0 {
		ui.Text(c, tr("Worktrees")).FontSize(18).FontWeight(600)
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
				ui.Text(c, label).FontSize(15).FontWeight(600)
				heading = true
			}
			app.integrationWorktreeRow(c.Key(row.Directory), row, recent[row.Directory])
		}
	}
}

func (app *App) integrationWorktreeRow(c *ui.Context, row worktree.Integration, recent model.Thread) {
	ui.Column(c).Padding(12).Gap(5).Border(1, widgets.Line).Radius(8).Children(func() {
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
		ui.Text(c, label).FontWeight(600).Wrap()
		ui.Text(c, row.Directory).FontSize(11).TextColor(widgets.Muted).Wrap()
		if row.Error != "" {
			ui.Text(c, row.Error).TextColor(widgets.Danger).Wrap()
		} else {
			ui.Text(c, widgets.WorktreeIntegrationLabel(row)).TextColor(widgets.Muted).Wrap()
		}
		ui.Row(c).Gap(8).Wrap().Children(func() {
			if widgets.Quiet(c.Key("open-folder")).Children(func() {
				ui.Text(c, tr("Open folder"))
			}).Clicked() {
				if err := mygo.Shell.OpenPath(row.Directory); err != nil {
					app.worktrees.err = err.Error()
				}
			}
			if recent.ID != 0 && widgets.Quiet(c.Key("conversation")).Children(func() {
				ui.Text(c, tr("Recent conversation"))
			}).Clicked() {
				app.SelectThread(recent)
			}
			if row.Error == "" && widgets.Quiet(c.Key("diff")).Disabled(app.worktreeAction.busy).Children(func() {
				ui.Text(c, tr("Worktree changes"))
			}).Clicked() {
				app.reviewWorktree(row)
			}
			if row.Error == "" && row.State == worktree.NeedsMerge && !row.Dirty && widgets.Quiet(c.Key("merge")).Disabled(app.worktreeAction.busy).Children(func() {
				ui.Text(c, tr("Merge worktree"))
			}).Clicked() {
				app.confirmWorktreeAction(row, false)
			}
			if row.Error == "" && row.State == worktree.NeedsPush && row.Branch == row.Target && widgets.Quiet(c.Key("push")).Disabled(app.worktreeAction.busy).Children(func() {
				ui.Text(c, tr("Push target branch"))
			}).Clicked() {
				app.confirmWorktreeAction(row, true)
			}
		})
		if action := app.worktreeAction; action.directory == row.Directory {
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

func (app *App) reviewWorktree(row worktree.Integration) {
	if app.worktreeAction.directory == row.Directory {
		app.worktreeAction = worktreeActionState{}
		return
	}
	app.worktreeAction = worktreeActionState{directory: row.Directory, busy: true}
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
			app.worktreeAction = result
		})
	})
}

func (app *App) confirmWorktreeAction(row worktree.Integration, push bool) {
	title, message := tr("Merge worktree"), fmt.Sprintf(tr("Fast-forward %s to %s? This will update its checkout."), row.Target, row.Head)
	if push {
		title, message = tr("Push target branch"), fmt.Sprintf(tr("Push %s to %s?"), row.Target, row.Upstream)
	}
	parent := app.hostWindow()
	app.worktreeAction = worktreeActionState{directory: row.Directory, busy: true}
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
			app.worktreeAction = worktreeActionState{}
			if err != nil {
				app.worktreeAction.message = tr(err.Error())
			} else if confirmed {
				app.worktreeAction.message = tr("Git action completed.")
			}
			if confirmed {
				app.refreshWorktrees()
				app.forceRefreshRepoStatus(app.repoRootFor(app.C.Current()))
			}
		})
	})
}
