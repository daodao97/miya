//go:build miya_mobile_patch

package integration

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

// This exercises the mobile build's staged MyGo in the real message list.
func TestMobileMessageLongPressShowsReadOnlySelection(t *testing.T) {
	for _, role := range []string{"user", "assistant"} {
		t.Run(role, func(t *testing.T) {
			m := testMobileApp()
			thread := m.State.Projects[0].Threads[0]
			thread.HistoryLoaded = true
			const first = "Beacon signal"
			const second = "Second paragraph"
			thread.Messages = []model.Message{{ID: 10, Role: role, Status: "completed", Content: first + "\n\n" + second}}
			m.OpenThread(thread)
			m.ShowThread(thread)

			tt := ui.NewTester(m.ViewRoot, 390, 844)
			tt.Frame()
			bounds, ok := tt.Find(first)
			if !ok {
				// User messages can keep their paragraphs in one text node.
				bounds, ok = tt.Find(first + "\n\n" + second)
			}
			if !ok {
				t.Fatalf("message text is missing from %q", tt.Texts())
			}
			at := ui.Point{X: bounds.X + 12, Y: bounds.Y + 9}
			hold := func() {
				t.Helper()
				tt.FingerDown(at)
				tt.Advance(600 * time.Millisecond)
				tt.FingerUp(at)
				if menu, _ := tt.EditMenu(); !slices.Equal(menu, []string{"copy", "selectAll"}) {
					t.Fatalf("long press opened %q, want the read-only edit menu", menu)
				}
			}
			hold()
			if _, active := tt.TextCaret(); active {
				t.Fatal("selecting a message opened an editable text input")
			}
			if !tt.Command("copy") || tt.Clipboard() != "Beacon" {
				t.Fatalf("copy did not use the selected word: %q", tt.Clipboard())
			}
			hold()
			if !tt.Command("selectAll") {
				t.Fatal("select all did not act on the message")
			}
			if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") {
				t.Fatal("the edit menu did not offer copy after select all")
			}
			if !tt.Command("copy") ||
				!strings.Contains(tt.Clipboard(), first) || !strings.Contains(tt.Clipboard(), second) {
				t.Fatalf("select all did not include both paragraphs: %q", tt.Clipboard())
			}
		})
	}
}

func TestMobileSwipingMessageTextScrollsWithoutSelecting(t *testing.T) {
	testMobileMessageSelectionWhileScrolling(t, false)
}

func TestMobileSwipingMessageTextKeepsExistingSelection(t *testing.T) {
	testMobileMessageSelectionWhileScrolling(t, true)
}

func testMobileMessageSelectionWhileScrolling(t *testing.T, withSelection bool) {
	t.Helper()
	m := testMobileApp()
	thread := m.State.Projects[0].Threads[0]
	thread.HistoryLoaded = true
	body := strings.TrimSpace(strings.Repeat("A tall reply keeps the message body under the finger while scrolling. ", 80))
	thread.Messages = []model.Message{{ID: 10, Role: "assistant", Status: "completed", Content: body}}
	m.OpenThread(thread)
	m.ShowThread(thread)
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	before, ok := tt.Find(body)
	from := ui.Point{X: before.X + 42, Y: 380}
	if !ok || !before.Contains(from) {
		t.Fatalf("long reply does not cover the start of the swipe: %v", before)
	}

	if withSelection {
		hold := ui.Point{X: from.X, Y: from.Y - 60}
		tt.FingerDown(hold)
		tt.Advance(600 * time.Millisecond)
		tt.FingerUp(hold)
		if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") {
			t.Fatalf("long press did not select message text: menu=%v", menu)
		}
	}
	tt.FingerDown(from)
	tt.Advance(120 * time.Millisecond)
	tt.FingerMove(ui.Point{X: from.X, Y: from.Y + 20})
	tt.FingerMove(ui.Point{X: from.X, Y: from.Y + 95})
	tt.FingerUp(ui.Point{X: from.X, Y: from.Y + 110})
	after, ok := tt.Find(body)
	if !ok || after.Y < before.Y+50 {
		t.Errorf("the reply did not scroll with the swipe: before=%v after=%v", before, after)
	}
	if menu, _ := tt.EditMenu(); len(menu) != 0 {
		t.Errorf("a swipe left the edit menu open: %v", menu)
	}
	if copied := tt.Command("copy"); copied != withSelection {
		t.Errorf("after scrolling copy was available=%v, want %v", copied, withSelection)
	}
	if withSelection && (tt.Clipboard() == "" || !strings.Contains(body, tt.Clipboard())) {
		t.Errorf("copy did not return the selected message text: %q", tt.Clipboard())
	}
}
