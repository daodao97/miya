package integration

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/controller"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/widgets"
)

func TestBotSettingsEntryAndAsyncDetailLoadDesktop(t *testing.T) {
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			c := app.C.(*controller.Controller)
			c.Connecting = true // Keep workspace switches from launching the local codex CLI.
			c.InitBots(t.TempDir())
			scout, err := c.CreateBot(bot.CreateInput{Name: "Scout", Agent: appmodel.AgentCodex, Policy: "on-request", Purpose: "Review releases"})
			if err != nil {
				t.Fatal(err)
			}
			// Route Controller.Dispatch through an explicit queue so we verify
			// that async completion itself triggers a reactive UI update (no stuck Loading…).
			dispatched := make(chan func(), 16)
			c.Run = func(fn func()) { dispatched <- fn }

			app.Appearance = theme
			app.ApplyAppearance()
			app.Refresh()
			tt.SetScale(2)
			tt.Frame()
			tt.Advance(time.Second)

			// Bots sidebar row must not show a trailing Bot settings gear icon.
			if _, ok := tt.Find("Bot settings"); ok {
				t.Fatalf("Bots sidebar should not render a Bot settings button before opening a bot: %v", tt.Texts())
			}

			// Clicking the bot opens its chat and exposes Bot settings in the top-right header.
			if err := tt.Click("Scout"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			for len(dispatched) > 0 {
				(<-dispatched)()
			}
			settingsRect, ok := tt.Find("Bot settings")
			if !ok {
				t.Fatalf("top-right Bot settings button missing in bot chat: %v", tt.Texts())
			}
			if settingsRect.X < 600 || settingsRect.Y > 60 {
				t.Fatalf("expected Bot settings in top-right header, got rect=%v", settingsRect)
			}
			saveMobileNativeSnapshot(t, tt, "bot-chat-header-desktop-"+theme)

			// Click top-right Bot settings -> shows Loading…, then async dispatch must
			// bump the UI out of Loading… without any external Refresh().
			if err := tt.Click("Bot settings"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("Loading…") {
				t.Fatalf("expected Loading… before async BotDetail dispatch completes: %v", tt.Texts())
			}
			deadline := time.After(2 * time.Second)
			for app.Bots.Loading {
				select {
				case fn := <-dispatched:
					fn()
				case <-deadline:
					t.Fatal("timed out waiting for async BotDetail dispatch")
				}
			}
			tt.Frame()
			if tt.HasText("Loading…") || !tt.HasText("Profile & runtime") {
				t.Fatalf("bot settings stayed stuck in Loading… after async dispatch: %v", tt.Texts())
			}

			// Verify error path stops loading and renders Retry instead of infinite loading loop.
			app.ShowBotDetail("nonexistent-bot-id")
			app.Bump()
			tt.Frame()
			deadline = time.After(2 * time.Second)
			for app.Bots.Loading {
				select {
				case fn := <-dispatched:
					fn()
				case <-deadline:
					t.Fatal("timed out waiting for error BotDetail dispatch")
				}
			}
			tt.Frame()
			if app.Bots.Loading || tt.HasText("Loading…") || !tt.HasText("Retry") {
				t.Fatalf("failed bot detail should stop loading and show Retry: loading=%v err=%q texts=%v", app.Bots.Loading, app.Bots.Err, tt.Texts())
			}
			// Re-rendering again must not re-enter an infinite loading loop.
			app.Bump()
			tt.Frame()
			if app.Bots.Loading || tt.HasText("Loading…") {
				t.Fatalf("failed bot detail re-entered infinite loading loop: loading=%v texts=%v", app.Bots.Loading, tt.Texts())
			}
			_ = scout
		})
	}
}

func TestBotSettingsEntryAndDetailLoadMobile(t *testing.T) {
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		t.Run(theme, func(t *testing.T) {
			m := testMobileApp()
			m.Connected = true
			m.State.BotsSupported = true
			m.State.Bots = []bot.View{{ID: "scout", Name: "Scout", Agent: appmodel.AgentCodex, HomePath: "/bot/scout", HomeServerID: "home-90"}}
			m.State.BotThreads = map[string][]model.Thread{
				"/bot/scout": {{ID: 90, Agent: appmodel.AgentCodex, ServerID: "home-90", Title: "Scout"}},
			}
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetScale(2)
			tt.SetDark(dark)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			openMobileDrawer(t, tt)

			// Drawer bot row must not render a trailing Bot settings gear icon.
			if _, ok := tt.Find("Bot settings"); ok {
				t.Fatalf("mobile drawer Bots list should not show Bot settings gear icon: %v", tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "bot-drawer-no-gear-mobile-"+theme)

			// Tapping the bot opens its chat and exposes Bot settings in the top-right nav bar.
			if err := tt.Click("Scout"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			settingsRect, ok := tt.Find("Bot settings")
			if !ok || settingsRect.X < 300 || settingsRect.Y > 120 || settingsRect.W < 44 || settingsRect.H < 44 {
				t.Fatalf("expected >=44x44 Bot settings button in mobile top-right nav bar, got ok=%v rect=%v", ok, settingsRect)
			}
			saveMobileNativeSnapshot(t, tt, "bot-chat-header-mobile-"+theme)

			// Without a live Conn, opening Bot settings must not stay stuck in Loading….
			if err := tt.Click("Bot settings"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if m.Bots.Loading || tt.HasText("Loading…") {
				t.Fatalf("mobile bot settings stuck in Loading… when Conn is nil: loading=%v texts=%v", m.Bots.Loading, tt.Texts())
			}

			// With a live Conn, clicking Retry requests detail and ReceiveBots displays it.
			left, right := net.Pipe()
			m.Conn = remote.NewPipeConn(left)
			host := remote.NewPipeConn(right)
			defer host.Close()
			defer m.Conn.Close()

			if err := tt.Click("Retry"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !m.Bots.Loading {
				t.Fatal("expected mobile bot detail to enter Loading state while request is in flight")
			}
			host.SetReadDeadline(time.Now().Add(time.Second))
			var req remote.Request
			if err := host.Receive(&req); err != nil {
				t.Fatal(err)
			}
			if req.Op != "bots" {
				t.Fatalf("unexpected op %q", req.Op)
			}
			reply, _ := json.Marshal(phoneproto.BotReply{
				RequestID: req.RequestID,
				Action:    "detail",
				Detail: &bot.Detail{
					Bot:  m.State.Bots[0],
					Soul: "# Miya\n",
				},
			})
			m.ReceiveBots(reply, "")
			m.Refresh()
			tt.Advance(time.Second)
			if m.Bots.Loading || tt.HasText("Loading…") || !tt.HasText("Profile & runtime") {
				t.Fatalf("mobile bot detail did not render after ReceiveBots: loading=%v texts=%v", m.Bots.Loading, tt.Texts())
			}
		})
	}
}
