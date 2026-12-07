package integration

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/automation"
)

func TestMobileDrawerDestinationsReturnToDrawer(t *testing.T) {
	for _, fromConversation := range []bool{false, true} {
		for _, destination := range []struct{ label, path string }{
			{"thread-one", "/thread"}, {"Automations", "/automations"}, {"Settings", "/settings"},
		} {
			t.Run(fmt.Sprintf("fromConversation=%v/%s", fromConversation, destination.path), func(t *testing.T) {
				m := testMobileApp()
				if fromConversation {
					m.OpenThread(m.State.Projects[0].Threads[0])
				}
				tt := ui.NewTester(m.ViewRoot, 390, 844)
				setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
				openMobileDrawer(t, tt)
				if err := tt.Click(destination.label); err != nil {
					t.Fatal(err)
				}
				tt.Advance(time.Second)
				if m.Router().Path() != destination.path || m.Menu || !m.Router().DisableBackGesture {
					t.Fatal("drawer destination should own its drawer and edge gesture")
				}
				m.Draft = "保留当前页面的草稿"
				history := len(m.Router().History())
				openMobileDrawer(t, tt)
				if !m.Menu || m.Router().Path() != destination.path || len(m.Router().History()) != history || m.Draft != "保留当前页面的草稿" {
					t.Fatal("the arrow should reveal the drawer without changing history or page state")
				}
				saveMobileNativeSnapshot(t, tt, fmt.Sprintf("drawer-return-%v-%s", fromConversation, destination.label))
				tt.ClickAt(ui.Point{X: 370, Y: 400})
				tt.Advance(time.Second)
				if m.Menu || m.Router().Path() != destination.path {
					t.Fatal("dismissing the drawer should reveal the same destination")
				}
				dragOver(tt, 8, 40, 350, 120*time.Millisecond)
				if m.Menu || m.Router().Path() != destination.path {
					t.Fatal("a cancelled edge swipe should keep the same destination")
				}
				drag(tt, 8, 300, 350)
				if !m.Menu || m.Router().Path() != destination.path || len(m.Router().History()) != history || m.Draft != "保留当前页面的草稿" {
					t.Fatal("an edge swipe should reveal the drawer without navigating back")
				}
			})
		}
	}
}

func TestMobileDrawerChildPagesReturnToTheirParent(t *testing.T) {
	for _, destination := range []struct{ label, path, child, childPath string }{
		{"Settings", "/settings", "Reply translation", "/settings/translation"},
		{"Settings", "/settings", "Language", "/settings/language"},
		{"Settings", "/settings", "Voice input", "/settings/voice"},
		{"Automations", "/automations", "仓库日报", "/automation"},
	} {
		t.Run(destination.path, func(t *testing.T) {
			m := testMobileApp()
			m.State.Automations = true
			data, _ := json.Marshal([]automation.View{mobileAutomationFixture()})
			m.ReceiveAutomations(data, "")
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			tt.Frame()
			openMobileDrawer(t, tt)
			if err := tt.Click(destination.label); err != nil {
				t.Fatal(err)
			}
			if destination.path == "/settings" && tt.HasText("Model and permissions") {
				t.Fatal("settings still links to the removed conversation settings")
			}
			if err := tt.Click(destination.child); err != nil {
				t.Fatal(err)
			}
			if m.Router().Path() != destination.childPath || m.Router().DisableBackGesture || tt.HasText("Open sidebar") {
				t.Fatal("a child page should use ordinary back navigation")
			}
			if err := tt.Click("Back"); err != nil {
				t.Fatal(err)
			}
			if m.Router().Path() != destination.path || m.Menu || !m.Router().DisableBackGesture {
				t.Fatal("a child page should return to its parent without opening the drawer")
			}
			openMobileDrawer(t, tt)
			if !m.Menu || m.Router().Path() != destination.path {
				t.Fatal("the parent's back arrow should reveal the drawer")
			}
		})
	}
}
