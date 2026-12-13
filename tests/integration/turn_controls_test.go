package integration

import (
	"github.com/egoist/mygo/ui"
	"miya/internal/agentui"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/widgets"
	"testing"
	"time"
)

func TestTurnControlsAndPinnedPage(t *testing.T) {
	canvas, side, panel, ink, muted, line := widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line
	hover, chosen, bubble, danger := widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger
	defer func() {
		widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line = canvas, side, panel, ink, muted, line
		widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger = hover, chosen, bubble, danger
	}()
	th := model.Thread{ID: 1, ServerID: "s1", Agent: "codex", Title: "Prepare release", Busy: true, HistoryLoaded: true, Resumed: true, Queue: []model.QueuedMessage{{ID: 10, SendRequest: model.SendRequest{Text: "Check the export"}}, {ID: 11, SendRequest: model.SendRequest{Text: "Write the release notes"}}}}
	page := agentui.Meta{ID: "preview", Version: 1, Title: "Release checklist", Display: "inline", Status: agentui.Closed, Ref: model.ThreadRef{Source: testReferenceSource, Backend: "codex", ProfileID: "codex-default", SessionID: "s1"}}
	for _, theme := range []string{"light", "dark"} {
		t.Run("desktop-"+theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			app.Appearance = theme
			app.ApplyAppearance()
			c := app.C.(*controller.Controller)
			page.PinnedProject = c.Cwd
			c.AgentUIs = []agentui.Meta{page}
			c.SetThreads([]model.Thread{th})
			c.SetActive(1)
			c.SetReady(true)
			app.ExpandedProject = c.Cwd
			app.Refresh()
			tt.Advance(time.Second)
			if err := tt.Click("Split turns"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(time.Second)
			if !c.Current().QueueSeparate || !tt.HasText("Combine") || !tt.HasText(page.Title) {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "controls-desktop-"+theme)
			if err := tt.Click(page.Title); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if !app.AgentPanelVisible() {
				t.Fatal("shortcut did not open the page")
			}
		})
	}
	for _, theme := range []string{"light", "dark"} {
		t.Run("mobile-"+theme, func(t *testing.T) {
			m := testMobileApp()
			m.State.TurnControls = true
			m.State.ReferenceSource = testReferenceSource
			m.State.Projects[0].Threads = []model.Thread{th}
			page.PinnedProject = m.State.Projects[0].Path
			m.State.AgentUIs = []agentui.Meta{page}
			m.OpenThread(th)
			m.ShowThread(th)
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetDark(theme == "dark")
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			tt.Advance(time.Second)
			if !tt.HasText("Split turns") {
				t.Fatal(tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "controls-mobile-"+theme)
		})
	}
}
