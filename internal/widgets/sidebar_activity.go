package widgets

import (
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func SidebarWaitingDot(c *ui.Context, dark bool, title string) {
	color := ui.Hex("#d97706")
	if dark {
		color = ui.Hex("#f5a524")
	}
	sidebarDot(c, color, tr("Waiting for you: ")+title)
}

func SidebarUnreadDot(c *ui.Context, dark bool, title string) {
	color := ui.Hex("#30a46c")
	if dark {
		color = ui.Hex("#3dd68c")
	}
	sidebarDot(c, color, tr("Unread: ")+title)
}

func sidebarDot(c *ui.Context, color ui.Color, label string) {
	ui.Box(c).Size(8, 8).Shrink(0).Radius(4).Background(color).Label(label)
}

// SidebarActivity shares activity sections while each platform supplies its
// conversation row, typography and palette.
func SidebarActivity(c *ui.Context, waiting, running, completed []model.Thread, fontSize, headerInset float32, color ui.Color, row func(*ui.Context, model.Thread)) {
	for _, group := range []struct {
		key, label string
		threads    []model.Thread
	}{{"waiting", tr("Waiting for you"), waiting}, {"running", tr("In progress"), running}, {"completed", tr("Completed"), completed}} {
		if len(group.threads) == 0 {
			continue
		}
		// Sections and conversations come and go as a table view's rows
		// do: those added grow in, those leaving collapse, and the rest
		// slide to their places, as a conversation moves from In progress
		// to Completed.
		ui.Column(c.Key(group.key)).FillWidth().Margin(20, 0, 0, 0).Gap(2).Transition(RowMotion).Children(func() {
			ui.Text(c, group.label).FontSize(fontSize).TextColor(color).Padding(0, headerInset, 4, headerInset)
			for _, thread := range group.threads {
				ui.Column(c.Key(thread.ID)).FillWidth().Transition(RowMotion).Children(func() { row(c, thread) })
			}
		})
	}
}
