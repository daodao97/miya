package integration

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/automation"
	"miya/internal/chat/model"
)

func TestMobileConversationHeaderFollowsDrawerSelection(t *testing.T) {
	m := testMobileApp()
	first, second := m.State.Projects[0].Threads[0], m.State.Projects[1].Threads[0]
	m.OpenThread(first)
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	if !tt.HasText(first.Title) {
		t.Fatalf("missing initial conversation title: %q", tt.Texts())
	}
	openMobileDrawer(t, tt)
	if err := tt.Click("Project proj-b"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if err := tt.Click(second.Title); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if m.Open != second.ID || !tt.HasText(second.Title) || tt.HasText(first.Title) || !tt.HasText("Codex · proj-b") {
		t.Fatalf("header did not follow the selected conversation: open=%d texts=%q", m.Open, tt.Texts())
	}
}

func TestMobileConversationHeaderUpdatesWhenListTitleArrives(t *testing.T) {
	m := testMobileApp()
	thread := m.State.Projects[0].Threads[0]
	thread.Title = ""
	m.State.Projects[0].Threads = []model.Thread{thread}
	m.OpenThread(thread)
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	if err := pressMobileComposer(tt); err != nil {
		t.Fatal(err)
	}
	tt.Type("Unsent draft")
	thread.Title = "Title synced from desktop"
	state := m.State
	state.Projects = append([]model.ProjectSnapshot(nil), state.Projects...)
	state.Projects[0].Threads = []model.Thread{thread}
	m.ApplyPhoneState(state)
	tt.Advance(time.Second)
	if !tt.HasText(thread.Title) || tt.HasText("Conversations") {
		t.Fatalf("header did not update when the list title arrived: %q", tt.Texts())
	}
	if m.Draft != "Unsent draft" || !tt.Focused("Message") {
		t.Fatal("title update interrupted the draft")
	}
}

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

func TestMobileKeptDrawerPagesDoNotEvictOpenConversation(t *testing.T) {
	for _, keptPath := range []string{"/bots", "/memory", "/automations"} {
		t.Run(keptPath, func(t *testing.T) {
			m := mobileHomeFixture()
			m.State.BotsSupported = true
			m.State.Memory = true
			m.State.Automations = true
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			tt.Frame()

			// Visit the secondary drawer page so Router retains it in keptPages.
			m.OpenDrawerPage(keptPath)
			tt.Frame()
			tt.Advance(time.Second)

			// 1. Tap a conversation title from the Sidebar Drawer.
			openMobileDrawer(t, tt)
			if err := tt.Click("更新部署配置"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(1500 * time.Millisecond)
			tt.Frame()
			if m.Router().Path() != "/thread" || m.Open != 2 || tt.HasText("Let’s build") {
				t.Fatalf("drawer session tap after visiting %s failed to stay in conversation: path=%q open=%d texts=%q", keptPath, m.Router().Path(), m.Open, tt.Texts())
			}

			// 2. Return to New thread (Home) and tap a conversation title on the Home card.
			openMobileDrawer(t, tt)
			if err := tt.Click("New thread"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(500 * time.Millisecond)
			if err := tt.Click("实现手机端对话列表"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(1500 * time.Millisecond)
			tt.Frame()
			if m.Router().Path() != "/thread" || m.Open != 4 || tt.HasText("Let’s build") {
				t.Fatalf("home card session tap after visiting %s failed to stay in conversation: path=%q open=%d texts=%q", keptPath, m.Router().Path(), m.Open, tt.Texts())
			}
		})
	}
}
