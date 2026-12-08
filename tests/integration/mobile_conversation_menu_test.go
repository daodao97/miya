package integration

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
)

func TestMobileConversationMenuShowsClearWaitingForCards(t *testing.T) {
	m := testMobileApp()
	thread := m.State.Projects[0].Threads[0]
	m.OpenThread(thread)
	key := appmodel.DesktopUnreadKey(thread)
	m.State.Waiting = map[string]string{key: "Give feedback"}
	m.State.WaitingVersions = map[string]int64{key: 123}
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if _, ok := tt.Find("Clear waiting status"); !ok {
		t.Fatal("waiting card has no clear action")
	}
	m.State.WaitingVersions = nil
	m.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Clear waiting status"); ok {
		t.Fatal("a waiting status without a dismissible card offered the action")
	}
}

func TestMobileConversationActionsSheet(t *testing.T) {
	for _, width := range []int{320, 390} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("width=%d/dark=%v", width, dark), func(t *testing.T) {
				m := testMobileApp()
				m.OpenThread(m.State.Projects[0].Threads[0])
				m.Draft = "保留草稿"
				tt := ui.NewTester(m.ViewRoot, float32(width), 844)
				tt.SetDark(dark)
				setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
				tt.SetPreferences(ui.Preferences{TextScale: 1.8})
				tt.Frame()
				open := func() {
					t.Helper()
					if err := tt.Click("More"); err != nil {
						t.Fatal(err)
					}
					tt.Advance(time.Second)
				}
				open()
				files, filesOK := tt.Find("Project files")
				web, webOK := tt.Find("Web services")
				tasks, tasksOK := tt.Find("Background tasks")
				cancel, cancelOK := tt.Find("Cancel")
				if !filesOK || !webOK || !tasksOK || !cancelOK || files.Y < 71 || files.H < 58 || web.H < 58 || web.Y+0.1 < files.Y+files.H || tasks.Y+0.1 < web.Y+web.H || cancel.Y+0.1 < tasks.Y+tasks.H || cancel.Y+cancel.H > 810 || cancel.X < 12 || cancel.X+cancel.W > float32(width)-12 {
					t.Fatalf("sheet actions overlap or leave the bottom safe area: files=%v web=%v tasks=%v cancel=%v", files, web, tasks, cancel)
				}
				saveMobileNativeSnapshot(t, tt, fmt.Sprintf("conversation-actions-%d-dark-%v", width, dark))
				tt.SetPreferences(ui.Preferences{TextScale: 1})
				tt.Frame()
				saveMobileNativeSnapshot(t, tt, fmt.Sprintf("conversation-actions-normal-%d-dark-%v", width, dark))
				tt.SetLocale("zh-Hans")
				tt.Advance(time.Second)
				saveMobileNativeSnapshot(t, tt, fmt.Sprintf("conversation-actions-zh-%d-dark-%v", width, dark))
				tt.SetLocale("en")
				tt.SetPreferences(ui.Preferences{TextScale: 1.8})
				tt.Advance(time.Second)
				if err := tt.Click("Cancel"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(time.Second)
				if tt.HasText("Project files") || m.Draft != "保留草稿" || m.Open != 1 {
					t.Fatal("cancel should dismiss the sheet and preserve the current conversation and draft")
				}
				open()
				tt.ClickAt(ui.Point{X: 10, Y: 120})
				tt.Advance(time.Second)
				if tt.HasText("Project files") || m.Draft != "保留草稿" {
					t.Fatal("backdrop should dismiss without changing the draft")
				}
			})
		}
	}
}
