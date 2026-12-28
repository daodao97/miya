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
func SidebarActivity(groups func() (waiting, running, completed []model.Thread), fontSize, headerInset float32, color s.Color, row func(func() model.Thread)) {
	waiting := ui.NewMemoFunc(func() []model.Thread { w, _, _ := groups(); return w }, nil)
	running := ui.NewMemoFunc(func() []model.Thread { _, r, _ := groups(); return r }, nil)
	completed := ui.NewMemoFunc(func() []model.Thread { _, _, c := groups(); return c }, nil)
	section := func(key, label string, items *ui.Memo[[]model.Thread]) {
		ui.Show(func() bool { return len(items.Get()) > 0 }, func() {
			ui.Column().Key(key).Style(s.Width(s.Fill), s.Margin(16, 0, 0, 0), s.Gap(2), RowMotion).Children(func() {
				ui.Text(label).Style(EyebrowLabel(fontSize), s.FontWeight(500), s.TextColor(color), s.Padding(0, headerInset, 4, headerInset))
				SidebarThreads(items.Get, func(th func() model.Thread) {
					ui.Column().Style(s.Width(s.Fill), RowMotion).Children(func() {
						row(th)
					})
				})
			})
		})
	}
	section("waiting", tr("Waiting for you"), waiting)
	section("running", tr("In progress"), running)
	section("completed", tr("Completed"), completed)
}

// SidebarRecentList folds the whole list as one panel. A keyed For revives
// the exiting panel if reopened mid-fold. Show would mount another copy
// below it until the first one finishes collapsing.
func SidebarRecentList(expanded func() bool, threads func() []model.Thread, gap float32, row func(func() model.Thread)) {
	panel := []string{"recent-threads"}
	ui.For(func() []string {
		if expanded() {
			return panel
		}
		return nil
	}, func(key string) string { return key }, func(key string) {
		ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(gap), Disclosure).Children(func() {
			SidebarThreads(threads, row)
		})
	})
}

// SidebarThreads keeps a conversation row mounted during draft and reply
// updates. Each row can read the latest thread for labels and click handlers.
func SidebarThreads(threads func() []model.Thread, row func(func() model.Thread)) {
	ui.ForStore(threads, func(thread model.Thread) int { return thread.ID }, func(thread *ui.Store[model.Thread]) {
		row(thread.Get)
	})
}
