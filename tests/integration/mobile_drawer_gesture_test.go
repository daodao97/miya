package integration

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/mobile"
)

func TestMobileHomeActivityFollowsDrawerSwipe(t *testing.T) {
	m := testMobileApp()
	thread := &m.State.Projects[1].Threads[0]
	thread.Busy, thread.LiveOperation = true, "command"
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	defer tt.Close()
	setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
	tt.Advance(time.Second)

	// Only the home row shows the operation. The drawer repeats its title.
	const detail = "Running a command"
	home, ok := tt.Find(detail)
	row, found := tt.AccessByRole(ui.RoleButton, thread.Title)
	if !ok || !found {
		t.Fatal("missing running conversation on the new conversation page")
	}
	check := func(dx float32) {
		t.Helper()
		want := home
		want.X += dx
		if got, ok := tt.Find(detail); !ok || got != want {
			t.Fatalf("home activity should move with the page: got %v, want %v", got, want)
		}
		accessible := slices.ContainsFunc(tt.AccessAll(), func(node ui.AccessInfo) bool { return node.ID == row.ID })
		if accessible != (dx == 0) {
			t.Fatalf("the same home row should be accessible only when uncovered: offset=%v accessible=%v", dx, accessible)
		}
	}
	for _, open := range []bool{false, true} {
		at := ui.Point{X: 8, Y: home.Center().Y}
		tt.FingerDown(at)
		at.X += 64
		tt.FingerMove(at)
		tt.Advance(300 * time.Millisecond)
		if !m.DrawerDragging || !m.DrawerVisible {
			t.Fatal("edge swipe did not reveal the drawer")
		}
		check(64)
		if open {
			at.X += 160
			tt.FingerMove(at)
		}
		tt.FingerUp(at)
		tt.Advance(time.Second)
		if m.Menu != open || m.DrawerVisible != open {
			t.Fatalf("drawer did not settle: want open=%v", open)
		}
		if open {
			check(m.DrawerW)
			// Tapping the exposed edge of the card must only close the drawer.
			tt.ClickAt(ui.Point{X: m.DrawerW + 36, Y: home.Center().Y})
			tt.Advance(time.Second)
			if m.DrawerVisible || m.Open != 0 {
				t.Fatal("the home row received a tap through the drawer scrim")
			}
		}
		check(0)
	}
	if err := tt.Click(thread.Title); err != nil || m.Open != thread.ID {
		t.Fatalf("the home row did not resume handling taps: open=%d err=%v", m.Open, err)
	}
}

func TestMobileDrawerConversationListSwipeCloses(t *testing.T) {
	for _, search := range []bool{false, true} {
		t.Run(fmt.Sprint("search=", search), func(t *testing.T) {
			m := testMobileApp()
			m.Draft = "keep draft"
			tt := ui.NewTester(m.ViewRoot, 390, 750)
			tt.Frame()
			openMobileDrawer(t, tt)
			if search {
				if err := tt.Click(mobileDrawerSearchLabel); err != nil {
					t.Fatal(err)
				}
				tt.Type("thread")
				tt.Advance(time.Second)
			}
			row, ok := tt.AccessNamed("thread-one")
			if !ok {
				t.Fatal("conversation missing from drawer")
			}
			// TouchScroll delivers a leftward finger movement as positive DX.
			tt.Scroll(row.Bounds.Center(), 40, 2)
			tt.Advance(time.Second)
			if m.Menu || m.DrawerVisible || m.Open != 0 || m.Router().Path() != "/" || m.Draft != "keep draft" {
				t.Fatal("swiping the conversation row did not close only the drawer")
			}
		})
	}
}

func mobileScrollableDrawerFixture() *mobile.App {
	m := testMobileApp()
	m.ThreadListExpanded = map[string]bool{"/a": true}
	for i := 3; i < 25; i++ {
		m.State.Projects[0].Threads = append(m.State.Projects[0].Threads, model.Thread{ID: i, Title: fmt.Sprintf("conversation-%02d", i)})
	}
	return m
}

func TestMobileDrawerConversationListKeepsVerticalScrollAndTaps(t *testing.T) {
	m := mobileScrollableDrawerFixture()
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	openMobileDrawer(t, tt)
	row, ok := tt.Find("thread-one")
	if !ok {
		t.Fatal("conversation missing from drawer")
	}
	x, y := row.X+row.W/2, row.Y+row.H/2
	for _, delta := range []ui.Point{{X: 3}, {X: -40}, {X: 20, Y: 100}} {
		tt.Scroll(ui.Point{X: x, Y: y}, delta.X, delta.Y)
		if !m.Menu || m.Open != 0 {
			t.Fatal("small, rightward or vertical movement dismissed the drawer or selected a conversation")
		}
	}
	moved, _ := tt.Find("thread-one")
	if moved.Y >= row.Y-50 {
		t.Fatalf("vertical movement did not scroll the list: before=%v after=%v", row, moved)
	}
	tt.Scroll(ui.Point{X: x, Y: y}, 0, -100)
	if err := tt.Click("thread-one"); err != nil {
		t.Fatal(err)
	}
	if m.Open != 1 || m.Menu || m.Router().Path() != "/thread" {
		t.Fatal("conversation tap did not open the conversation")
	}
}

func TestMobileConversationDrawerKeepsDiagonalEdgeSwipe(t *testing.T) {
	m := mobileScrollableDrawerFixture()
	th := m.State.Projects[0].Threads[0]
	th.HistoryLoaded = true
	th.Messages = []model.Message{{ID: 1, Role: "assistant", Content: "已有的回复"}}
	m.OpenThread(th)
	m.ShowThread(th)
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
	tt.Frame()
	// Drift down just as the scrollable list passes under the touch origin.
	start := ui.Point{X: 8, Y: 350}
	path := []ui.Point{{X: 18, Y: 352}, {X: 34, Y: 361}, {X: 42, Y: 368}, {X: 110, Y: 378}, {X: 240, Y: 392}}
	tt.FingerDown(start)
	for _, point := range path {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(point)
		if !m.DrawerDragging || !m.DrawerVisible || m.DrawerOffset.X != point.X-start.X {
			t.Fatalf("drawer stopped following at %v: dragging=%t offset=%v", point, m.DrawerDragging, m.DrawerOffset)
		}
	}
	tt.FingerUp(path[len(path)-1])
	tt.Advance(time.Second)
	if !m.Menu || !m.DrawerVisible || m.Open != th.ID || m.Router().Path() != "/thread" {
		t.Fatal("diagonal swipe did not open the drawer over the conversation")
	}
	if err := tt.Click("conversation-03"); err != nil || m.Open != 3 {
		t.Fatalf("drawer did not resume handling taps: open=%d err=%v", m.Open, err)
	}
}
