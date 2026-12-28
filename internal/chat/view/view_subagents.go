package view

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/chat/subagent"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// subAgentList shows the sub-agents an activity tracks, whichever agent's
// adapter reported them: each one's state, name and latest step.
func subAgentList(agents []model.SubAgent) {
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), s.Padding(12), s.Background(widgets.Subtle), s.Radius(8)).Children(func() {
		for i, a := range agents {
			marker, color := subAgentMarker(a.Status)
			ui.Row().Key(i).Style(s.Gap(8), s.Align(s.Start)).Children(func() {
				// Status markers share one width, so names line up and
				// they cross over as the agent ends.
				ui.Box().Style(s.Width(16), s.Height(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					if a.Status == subagent.Running {
						widgets.RunningDot(14, widgets.Accent).Key("running").Style(widgets.CrossFade)
					} else {
						ui.Text(marker).Key("marker").Style(s.FontSize(12), s.TextColor(color), widgets.CrossFade).ContentTransition(ui.ContentTransition{Animation: widgets.SpringQuick})
					}
				})
				ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(msgfmt.NativeText(textutil.FirstNonEmpty(a.Name, a.ID))).Style(s.FontSize(12), s.TextColor(widgets.Ink), s.SingleLine(true), s.Ellipsis("…"))
					line := subagent.StatusLabel(a.Status)
					if a.Steps > 0 {
						line += fmt.Sprintf(tr(" · %d steps"), a.Steps)
					}
					if a.Detail != "" {
						line += " · " + a.Detail
					}
					ui.Text(msgfmt.NativeText(line)).Style(s.FontSize(12), s.TextColor(color)).Selectable()
				})
			})
		}
	})
}

func subAgentMarker(status string) (string, s.Color) {
	switch status {
	case subagent.Completed:
		return "✓", widgets.Success
	case subagent.Failed:
		return "✕", widgets.Failed
	case subagent.Running:
		return "◉", widgets.Ink
	case subagent.Interrupted:
		return "■", widgets.Muted
	}
	return "○", widgets.Muted
}
