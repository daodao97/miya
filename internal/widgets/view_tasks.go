package widgets

import (
	"fmt"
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

// TaskStatusBar is shared by the desktop and phone composers. Besides loops
// and goals it lists the sub-agents still running, whichever agent started
// them, which would otherwise scroll away with the message list; each row
// leaves once its agent ends. Only a working conversation lists them: a
// launch snapshot that never got a final state must not linger after the
// turn (Claude keeps the conversation busy while background agents run).
func TaskStatusBar(t model.Thread, approval bool, p TaskPalette, action func(string, string)) {
	var agents []model.SubAgent
	if t.Busy {
		agents = subagent.ActiveAgents(t.Messages)
	}
	if len(t.Tasks) == 0 && len(agents) == 0 {
		return
	}
	// The bar comes in over the composer as a card does, and its rows
	// come, go and make room as a table's.
	ui.Column().Key("task-status").Style(s.Width(s.Fill), s.MinWidth(0), s.Background(p.Surface), s.BorderWidth(1), s.BorderColor(p.Border), s.Radius(12), Reveal).Children(func() {
		ui.ScrollView().Key("task-rows").Style(s.Width(s.Fill), s.MaxHeight(174)).Children(func() {
			// Keyed by the conversation, so that showing another one shows
			// its rows at once, rather than collapse and grow them.
			ui.Column().Key(t.ID).Style(s.Width(s.Fill), s.Gap(2), s.Padding(8, 12)).Children(func() {
				for _, task := range t.Tasks {
					task := task
					ui.Row().Key(task.ID).Style(s.Width(s.Fill), s.MinWidth(0), s.MinHeight(40), s.Gap(10), s.Align(s.Center), RowMotion).Children(func() {
						label := appmodel.TaskStatusLabel(t, task, approval)
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
								if label == tr("Running") || label == tr("Starting") {
									ui.Spinner().Style(s.FontSize(12), s.TextColor(p.Ink))
								} else {
									Icon("clock", 13, p.Muted)
								}
								kind := tr("Goal")
								if task.Kind == "loop" {
									kind = tr("Loop")
								} else if task.Kind == "follow_up" {
									kind = tr("Follow-up")
								} else if task.Kind == "auto_resume" {
									kind = tr("Auto-resume")
								}
								ui.Text(kind+" · "+label).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(p.Ink), s.NoShrink(true))
								ui.Text(msgfmt.NativeText(task.Title)).Style(s.FontSize(12), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0)).Tooltip(task.Title)
							})
							if detail := appmodel.TaskDetail(task); detail != "" {
								ui.Text(msgfmt.NativeText(detail)).Style(s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…")).Tooltip(detail)
							}
						})
						// glyph turns the button into a square icon button; name stays
						// its accessible label and tooltip.
						button := func(name, command, glyph string) {
							b := ui.ButtonBase().Key(command).Style(s.MinHeight(44), s.Padding(4, 10), s.Radius(10), s.NoShrink(true)).Label(name).Disabled(t.ReadOnly || t.TaskPending || t.TaskStopping)
							if glyph != "" {
								b.Style(s.Width(44), s.Padding(0, 0), s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center)).Tooltip(name)
								b.Children(func() { Icon(glyph, 17, p.Muted) })
							} else {
								b.Children(func() {
									ui.Text(name).Style(s.FontSize(12), s.TextColor(p.Muted))
								})
							}
							b.OnClick(func() {
								action(task.ID, command)
							})
						}
						if task.Kind == "follow_up" {
							if task.Status == "blocked" {
								button(tr("Dismiss follow-up"), "dismiss", "trash-2")
							} else {
								button(tr("Cancel follow-up"), "cancel", "x")
							}
						} else if task.Kind == "auto_resume" {
							button(tr("Cancel auto-resume"), "cancel", "x")
						} else if task.Kind == "goal" {
							switch task.Status {
							case "active":
								button(tr("Pause goal"), "pause", "player-pause")
							case "paused", "blocked", "usageLimited", "budgetLimited":
								button(tr("Resume goal"), "resume", "player-play")
							}
							button(tr("Clear goal"), "clear", "trash-2")
						} else if task.Status == "waiting" || task.Status == "running" {
							name := tr("Stop loop")
							if activeLoops(t) > 1 {
								name = tr("Stop all loops")
							}
							button(name, "stop", "")
						} else if model.LoopFinished(task) {
							button(tr("Clear loop"), "clear", "trash-2")
						}
					})
				}
				for i, a := range agents {
					subAgentStatusRow(i, a, p)
				}
			})
		})
	})
}

func subAgentStatusRow(i int, a model.SubAgent, p TaskPalette) {
	key := a.ID
	if key == "" {
		key = fmt.Sprintf("subagent-%d", i)
	}
	ui.Row().Key(key).Style(s.Width(s.Fill), s.MinWidth(0), s.MinHeight(40), s.Gap(10), s.Align(s.Center), RowMotion).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
				if a.Status == subagent.Running {
					ui.Spinner().Style(s.FontSize(12), s.TextColor(p.Ink))
				} else {
					Icon("clock", 13, p.Muted)
				}
				ui.Text(tr("Subagent")+" · "+subagent.StatusLabel(a.Status)).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(p.Ink), s.NoShrink(true))
				name := textutil.FirstNonEmpty(a.Name, a.ID)
				ui.Text(msgfmt.NativeText(name)).Style(s.FontSize(12), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0)).Tooltip(name)
			})
			var parts []string
			if a.Steps > 0 {
				parts = append(parts, fmt.Sprintf(tr("%d steps"), a.Steps))
			}
			if a.Detail != "" {
				parts = append(parts, textutil.FirstLine(a.Detail))
			}
			if detail := strings.Join(parts, " · "); detail != "" {
				ui.Text(msgfmt.NativeText(detail)).Style(s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…")).Tooltip(detail)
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
