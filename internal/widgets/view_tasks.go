package widgets

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/chat/subagent"
	"miya/internal/textutil"
)

type TaskPalette struct{ Surface, Border, Ink, Muted s.Color }

type taskRowKey struct {
	kind, id string
}

type taskStatusRow struct {
	key                  taskRowKey
	label, title, detail string
	running, disabled    bool
	controls             taskControls
}

type taskControls struct {
	status            string
	stopAll, finished bool
}

// TaskStatusBar is shared by the desktop and phone composers. Besides loops
// and goals it lists the sub-agents still running, whichever agent started
// them, which would otherwise scroll away with the message list; each row
// leaves once its agent ends. Only a working conversation lists them: a
// launch snapshot that never got a final state must not linger after the
// turn (Claude keeps the conversation busy while background agents run).
func TaskStatusBar(current func() (model.Thread, bool), p TaskPalette, action func(string, string)) {
	// Keep the card and each row mounted while the reply streams. Only
	// adding or removing tasks should play Reveal and RowMotion.
	rows := ui.NewMemoFunc(func() []taskStatusRow {
		t, approval := current()
		return taskStatusRows(t, approval)
	}, slices.Equal[[]taskStatusRow])
	ui.Show(func() bool { return len(rows.Get()) > 0 }, func() {
		ui.Column().Key("task-status").Style(s.Width(s.Fill), s.MinWidth(0), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border), s.Radius(12), Reveal).Children(func() {
			ui.ScrollView().Key("task-rows").Style(s.Width(s.Fill), s.MaxHeight(174)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2), s.Padding(8, 12)).Children(func() {
					ui.ForStore(rows, func(r taskStatusRow) taskRowKey { return r.key }, func(row *ui.Store[taskStatusRow]) {
						taskRow(row, p, action)
					})
				})
			})
		})
	})
}

func taskStatusRows(t model.Thread, approval bool) []taskStatusRow {
	var agents []model.SubAgent
	if t.Busy {
		agents = subagent.ActiveAgents(t.Messages)
	}
	rows := make([]taskStatusRow, 0, len(t.Tasks)+len(agents))
	stopAll := activeLoops(t) > 1
	for _, task := range t.Tasks {
		label := appmodel.TaskStatusLabel(t, task, approval)
		kind := tr("Goal")
		switch task.Kind {
		case "loop":
			kind = tr("Loop")
		case "follow_up":
			kind = tr("Follow-up")
		case "auto_resume":
			kind = tr("Auto-resume")
		}
		rows = append(rows, taskStatusRow{
			key:      taskRowKey{task.Kind, task.ID},
			label:    kind + " · " + label,
			title:    task.Title,
			detail:   appmodel.TaskDetail(task),
			running:  label == tr("Running") || label == tr("Starting"),
			disabled: t.ReadOnly || t.TaskPending || t.TaskStopping,
			controls: taskControls{status: task.Status, stopAll: task.Kind == "loop" && stopAll, finished: model.LoopFinished(task)},
		})
	}
	for i, a := range agents {
		id := a.ID
		if id == "" {
			id = fmt.Sprintf("subagent-%d", i)
		}
		var parts []string
		if a.Steps > 0 {
			parts = append(parts, fmt.Sprintf(tr("%d steps"), a.Steps))
		}
		if a.Detail != "" {
			parts = append(parts, textutil.FirstLine(a.Detail))
		}
		rows = append(rows, taskStatusRow{
			key:     taskRowKey{"subagent", id},
			label:   tr("Subagent") + " · " + subagent.StatusLabel(a.Status),
			title:   textutil.FirstNonEmpty(a.Name, a.ID),
			detail:  strings.Join(parts, " · "),
			running: a.Status == subagent.Running,
		})
	}
	return rows
}

func taskRow(row *ui.Store[taskStatusRow], p TaskPalette, action func(string, string)) {
	key := row.Peek().key
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.MinHeight(40), s.Gap(10), s.Align(s.Center), RowMotion).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Show(func() bool { return row.Get().running }, func() { RunningDot(15, Accent) }, func() {
					Icon("clock", 13, p.Muted)
				})
				ui.Text(func() string { return row.Get().label }).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(p.Ink), s.NoShrink(true))
				ui.Text(func() string { return msgfmt.NativeText(row.Get().title) }).Style(s.FontSize(12), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0)).Tooltip(func() string { return row.Get().title })
			})
			ui.Show(func() bool { return row.Get().detail != "" }, func() {
				ui.Text(func() string { return msgfmt.NativeText(row.Get().detail) }).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…")).Tooltip(func() string { return row.Get().detail })
			})
		})
		if key.kind == "subagent" {
			return
		}
		ui.DynamicOn(func() taskControls { return row.Get().controls }, func(controls taskControls) {
			// glyph turns the button into a square icon button; name stays
			// its accessible label and tooltip.
			button := func(name, command, glyph string) {
				b := ui.ButtonBase().Key(command).Style(s.MinHeight(44), s.Padding(4, 10), s.Radius(10), s.NoShrink(true)).Label(name).Disabled(func() bool { return row.Get().disabled })
				if glyph != "" {
					b.Style(s.Width(44), s.Padding(0, 0), s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center)).Tooltip(name)
					b.Children(func() { Icon(glyph, 17, p.Muted) })
				} else {
					b.Children(func() {
						ui.Text(name).Style(s.FontSize(12), s.TextColor(p.Muted))
					})
				}
				b.OnClick(func() {
					action(key.id, command)
				})
			}
			if key.kind == "follow_up" {
				if controls.status == "blocked" {
					button(tr("Dismiss follow-up"), "dismiss", "trash-2")
				} else {
					button(tr("Cancel follow-up"), "cancel", "x")
				}
			} else if key.kind == "auto_resume" {
				button(tr("Cancel auto-resume"), "cancel", "x")
			} else if key.kind == "goal" {
				switch controls.status {
				case "active":
					button(tr("Pause goal"), "pause", "player-pause")
				case "paused", "blocked", "usageLimited", "budgetLimited":
					button(tr("Resume goal"), "resume", "player-play")
				}
				button(tr("Clear goal"), "clear", "trash-2")
			} else if controls.status == "waiting" || controls.status == "running" {
				name := tr("Stop loop")
				if controls.stopAll {
					name = tr("Stop all loops")
				}
				button(name, "stop", "")
			} else if controls.finished {
				button(tr("Clear loop"), "clear", "trash-2")
			}
		})
	})
}

func activeLoops(t model.Thread) int {
	n := 0
	for _, task := range t.Tasks {
		if task.Kind == "loop" && (task.Status == "waiting" || task.Status == "running") {
			n++
		}
	}
	return n
}
