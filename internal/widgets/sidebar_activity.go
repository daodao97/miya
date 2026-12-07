package widgets

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func SidebarWaitingDot(dark bool, title string) {
	color := s.Hex("#d97706")
	if dark {
		color = s.Hex("#f5a524")
	}
	sidebarDot(color, tr("Waiting for you: ")+title)
}

func SidebarUnreadDot(dark bool, title string) {
	color := s.Hex("#30a46c")
	if dark {
		color = s.Hex("#3dd68c")
	}
	sidebarDot(color, tr("Unread: ")+title)
}

func sidebarDot(color s.Color, label string) {
	ui.Box().Style(s.Width(8), s.Height(8), s.NoShrink(true), s.Radius(4), s.Background(color)).Label(label)
}

// SidebarActivity shares activity sections while each platform supplies its
// conversation row, typography and palette. groups returns the waiting,
// running and completed threads reactively.
func SidebarActivity(groups func() (waiting, running, completed []model.Thread), fontSize, headerInset float32, color s.Color, row func(model.Thread)) {
	type activityGroup struct {
		key, label string
		threads    []model.Thread
	}
	waiting := ui.NewMemoFunc(func() []model.Thread { w, _, _ := groups(); return w }, nil)
	running := ui.NewMemoFunc(func() []model.Thread { _, r, _ := groups(); return r }, nil)
	completed := ui.NewMemoFunc(func() []model.Thread { _, _, c := groups(); return c }, nil)
	section := func(key, label string, items *ui.Memo[[]model.Thread]) {
		ui.Show(func() bool { return len(items.Get()) > 0 }, func() {
			ui.Column().Key(key).Style(s.Width(s.Fill), s.Margin(20, 0, 0, 0), s.Gap(2), RowMotion).Children(func() {
				ui.Text(label).Style(s.FontSize(fontSize), s.TextColor(color), s.Padding(0, headerInset, 4, headerInset))
				ui.For(items.Get, func(th model.Thread) int { return th.ID }, func(th model.Thread) {
					ui.Column().Style(s.Width(s.Fill), RowMotion).Children(func() {
						row(th)
					})
				})
			})
		})
	}
	_ = activityGroup{}
	section("waiting", tr("Waiting for you"), waiting)
	section("running", tr("In progress"), running)
	section("completed", tr("Completed"), completed)
}
