package integration

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agentui"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/widgets"
)

func TestAgentUISurfaces(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			syncPanel(t)
			canvas, side, panel, ink, muted, line := widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line
			hover, chosen, bubble, danger := widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger
			defer func() {
				widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line = canvas, side, panel, ink, muted, line
				widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger = hover, chosen, bubble, danger
			}()
			page := agentui.Meta{ID: "preview", Item: "call-1", Display: "inline", Version: 1, Title: "Release checklist", Status: agentui.Submitted, Ref: model.ThreadRef{Source: testReferenceSource, Backend: "codex", ProfileID: "codex-default", SessionID: "s1"}}
			thread := model.Thread{ID: 1, Agent: "codex", Title: "Prepare release", ServerID: "s1", HistoryLoaded: true, Messages: []model.Message{
				{ID: 1, Role: "user", Content: "Help me review the release checklist."},
				{ID: 2, Role: "tool", Kind: "mcpToolCall", ItemID: page.Item, Status: "completed", Item: &model.Activity{Tool: "show_ui", Server: "miya"}},
				{ID: 3, Role: "assistant", Content: "I saved your selections.", Status: "completed"},
			}}
			app, tt := testApp(t)
			defer tt.Close()
			tt.SetTitleBar(ui.TitleBar{Left: 82, Height: 38, Bottom: 29})
			app.Appearance = theme
			tt.SetDark(theme == "dark")
			app.Refresh()
			c := app.C.(*controller.Controller)
			c.AgentUIs = []agentui.Meta{page}
			c.SetThreads([]model.Thread{thread})
			c.SetActive(1)
			tt.Frame()
			tt.Advance(time.Second)
			if !tt.HasText(page.Title) {
				t.Fatalf("desktop missing page %q", tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "agent-ui-desktop-"+theme)
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			checkInline := func(expanded bool) {
				t.Helper()
				tt.Advance(time.Second)
				if _, ok := tt.Find("Open"); !ok {
					t.Fatal("inline disclosure replaced the separate open button")
				}
				_, panel := tt.Find("Resize right panel")
				if _, ok := tt.Find("Back to chat"); ok || panel {
					t.Fatal("inline disclosure changed the conversation layout")
				}
				body, found := tt.Find("The browser requires an app window")
				if found != expanded {
					t.Fatalf("inline visibility = %v, want %v", found, expanded)
				}
				if expanded {
					title, ok := tt.Find(page.Title)
					if !ok || body.Y < title.Y+title.H || body.X < title.X || body.X > title.X+title.W {
						t.Fatalf("page body must be under the title, title=%v body=%v", title, body)
					}
				}
			}
			click(page.Title)
			checkInline(true)
			saveMobileNativeSnapshot(t, tt, "agent-ui-inline-"+theme)
			click(page.Title)
			checkInline(false)
			assertPanel := func() {
				t.Helper()
				divider, ok := tt.Find("Resize right panel")
				expand, found := tt.Find("Expand")
				if !app.AgentPanelVisible() || !ok || !found || expand.X <= divider.X {
					t.Fatalf("expected a preview beside the conversation, divider=%v expand=%v", divider, expand)
				}
				if send, ok := tt.Find("Send message"); !ok || send.X+send.W > divider.X {
					t.Fatalf("preview clipped the composer: send=%v divider=%v", send, divider)
				}
				if _, show := tt.Find("Show right panel"); show {
					t.Fatal("show panel button still visible while preview occupies the right panel")
				}
			}
			assertReturned := func() {
				t.Helper()
				if app.AgentPanelVisible() || !tt.HasText(page.Title) {
					t.Fatal("return lost the page in the message list")
				}
				if _, ok := tt.Find("Open"); !ok {
					t.Fatal("page cannot be opened again")
				}
				if _, ok := tt.Find("Back to chat"); ok {
					t.Fatal("fullscreen still covers the conversation")
				}
				// A headless tester has no native window. Its fallback is
				// mounted in exactly the same slot as the live web view.
				if body := tt.HasText("The browser requires an app window"); body != (c.AgentUIs[0].Status == agentui.Open) {
					t.Fatalf("wrong inline body after returning to %q", c.AgentUIs[0].Status)
				}
			}
			// Open is a local navigation choice, including on historical pages
			// that originally requested fullscreen.
			for _, status := range []string{agentui.Submitted, agentui.Closed, agentui.History, agentui.Open} {
				c.AgentUIs[0].Status = status
				if status == agentui.History {
					c.AgentUIs[0].Display = "fullscreen"
				} else {
					c.AgentUIs[0].Display = "inline"
				}
				app.Refresh()
				tt.Frame()
				clickPanelToggle(t, tt, "Open")
				assertPanel()
				if tt.HasText("Read only") {
					t.Fatalf("%s page presented as read only", status)
				}
				if status == agentui.Closed {
					tt.Advance(time.Second)
					saveMobileNativeSnapshot(t, tt, "agent-ui-reopen-"+theme)
				}
				click("Collapse")
				if tt.HasText("Open a panel") {
					t.Fatal("the workspace chooser flashed during preview dismissal")
				}
				tt.Advance(widgets.SpringPane.Spring.SettleTime())
				if status == agentui.Open {
					// Returning to a previously folded message respects its state.
					checkInline(false)
					click(page.Title)
					checkInline(true)
				}
				assertReturned()
			}
			clickPanelToggle(t, tt, "Open")
			clickPanelToggle(t, tt, "Expand")
			if back, ok := tt.Find("Back to chat"); !ok || back.X < 82 || back.Y > 44 {
				t.Fatalf("fullscreen return control obscured by the title bar: %v", back)
			}
			click("Back to chat")
			assertReturned()
			clickPanelToggle(t, tt, "Show right panel")
			click("Files")
			files := app.Panel().Surfaces[0]
			click("Open")
			assertPanel()
			click("Collapse")
			if _, ok := tt.Find("Hide right panel"); !ok || !tt.HasText("Create file") || app.Panel().Surfaces[0] != files {
				t.Fatal("the previous workspace panel was lost")
			}
			clickPanelToggle(t, tt, "Hide right panel")
			assertReturned()
			click("Open")
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			assertReturned()
			click("Open")
			tt.Key(ui.Cmd|ui.Alt, ui.KeyB)
			tt.Frame()
			assertReturned()
			if app.Panel().Visible {
				t.Fatal("hiding the preview opened the regular panel")
			}
			c.AgentUIs[0].Status = agentui.Open
			c.AgentUIs[0].Display = "panel"
			app.Refresh()
			tt.Frame()
			tt.Advance(time.Second)
			saveMobileNativeSnapshot(t, tt, "agent-ui-panel-"+theme)
			assertPanel()
			tt.Resize(780, 580)
			tt.Advance(time.Second)
			assertPanel()
			saveMobileNativeSnapshot(t, tt, "agent-ui-narrow-"+theme)
			click("Collapse")
			assertReturned()
			if _, ok := tt.Find("Hide sidebar"); !ok {
				t.Fatal("the sidebar did not return with the conversation")
			}
			clickPanelToggle(t, tt, "Open")
			tt.Resize(1180, 820)
			tt.Frame()
			click("Collapse")
			assertReturned()
			c.AgentUIs[0].Display = "fullscreen"
			app.Refresh()
			tt.Frame()
			saveMobileNativeSnapshot(t, tt, "agent-ui-full-"+theme)
			if _, ok := tt.Find("Back to chat"); !ok {
				t.Fatal("fullscreen did not open")
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			assertReturned()
			click("Open")
			assertPanel()
			c.SetActive(0)
			tt.Frame()
			if tt.HasText(page.Title) {
				t.Fatal("page escaped conversation")
			}

			m := testMobileApp()
			m.State.AgentUIs = []agentui.Meta{page}
			m.State.Projects[0].Threads[0] = thread
			m.OpenThread(thread)
			m.ShowThread(thread)
			tt = ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetDark(theme == "dark")
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			tt.Frame()
			tt.Advance(time.Second)
			if !tt.HasText(page.Title) {
				t.Fatalf("phone missing page %q", tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "agent-ui-phone-"+theme)
			if r, ok := tt.Find(page.Title); !ok || r.H < 44 || r.W < 44 {
				t.Fatalf("missing phone disclosure target %v", r)
			}
			click(page.Title)
			checkInline(true)
			saveMobileNativeSnapshot(t, tt, "agent-ui-phone-inline-"+theme)
			click(page.Title)
			checkInline(false)
			if err := tt.Click("Open"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			saveMobileNativeSnapshot(t, tt, "agent-ui-phone-preview-"+theme)
			if r, ok := tt.Find("Collapse"); !ok || r.H < 44 || r.W < 44 || r.Y < 59 {
				t.Fatalf("missing phone collapse target %v", r)
			}
			if err := tt.Click("Collapse"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
