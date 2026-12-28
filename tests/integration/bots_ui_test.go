package integration

import (
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/controller"
	phoneproto "miya/internal/phone/protocol"
	projectmodel "miya/internal/project/model"
	"miya/internal/widgets"
)

func saveBotSnapshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("MIYA_BOT_SNAPSHOT_DIR")
	if dir == "" {
		dir = os.Getenv("MIYA_SNAPSHOT")
	} else {
		// Keep the original filenames for existing bot-only previews.
		name = strings.TrimSuffix(name, "-light")
	}
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestBotsReturnToChatAlignsWithList(t *testing.T) {
	app, tt := testApp(t)
	app.Section = "Bots"
	app.Refresh()
	app.Refresh()
	tt.Resize(1512, 949)
	tt.Advance(time.Second)

	intro, ok := tt.Find("Personal agents with Markdown SOUL.md and MEMORY.md that coordinate work across your registered projects.")
	if !ok {
		t.Fatal("Bots list is missing")
	}
	back, ok := tt.Find("Back to chat")
	if !ok {
		t.Fatal("Bots list is missing Back to chat")
	}
	if back.X != intro.X || back.Y >= intro.Y {
		t.Fatalf("Back to chat is not aligned above the Bots list: back=%+v intro=%+v", back, intro)
	}
	if err := tt.Click("Back to chat"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if _, ok := tt.Find("Message Codex"); app.Section != "" || !ok {
		t.Fatal("Back to chat did not return to the conversation")
	}
}

func TestDesktopAndMobileBotsUILayout(t *testing.T) {
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) { checkBotsLayout(t, theme) })
	}
}

func checkBotsLayout(t *testing.T, theme string) {
	app, tt := testApp(t)
	defer tt.Close()
	app.Appearance = theme
	c := app.C.(*controller.Controller)
	iso := t.TempDir()
	c.InitBots(filepath.Join(iso, "bots"))
	c.SetProjects([]projectmodel.Project{
		{Name: "miya", Path: c.Cwd},
		{Name: "project-alpha", Path: filepath.Join(iso, "project-alpha")},
	})

	view, err := c.CreateBot(bot.CreateInput{
		Name:    "Scout",
		Purpose: "Tracks pull requests, CI failures, and delegates fixes across projects.",
		Agent:   model.AgentCodex,
		Policy:  "on-request",
	})
	if err != nil {
		t.Fatal(err)
	}
	mem := "# Memory\n\n- [2026-12-07] Prefer concise Chinese summaries.\n- [2026-12-07] Always run go vet before shipping.\n"
	rules := []string{"Always lead briefings with blockers.", "Run go vet before finishing."}
	if _, err := c.SaveBotFiles(bot.FilesUpdate{ID: view.ID, Memory: &mem, Rules: &rules}); err != nil {
		t.Fatal(err)
	}

	// 1. Desktop: open bot home chat and verify sidebar + welcome view.
	// Also verify that even if a project was left expanded in the sidebar,
	// bot conversations never leak under that project's thread list.
	miyaProj := c.Cwd
	c.Cwd = view.HomePath
	c.NewThread()
	botThread := model.Thread{ID: 777, Title: "Bot-only private ops check", Agent: model.AgentCodex}
	c.SetThreads([]model.Thread{botThread})
	app.Workspace = c.Cwd
	app.ExpandedProject = miyaProj
	app.Section = "Bots"
	app.Refresh()
	app.Bots.Mode = ""
	tt.Resize(1200, 960)
	tt.Frame()
	if _, ok := tt.Find("Bot-only private ops check"); ok {
		t.Fatal("bot conversation leaked under expanded project in desktop sidebar")
	}

	c.SetThreads(nil)
	c.NewThread()
	app.ExpandedProject = ""
	app.Section = ""
	app.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Scout"); !ok {
		t.Fatal("desktop sidebar/home did not render bot name Scout")
	}
	if _, ok := tt.Find("SOUL.md & MEMORY.md"); !ok {
		t.Fatal("desktop bot home did not render SOUL.md & MEMORY.md button")
	}
	if _, ok := tt.Find("Workspace briefing"); !ok {
		t.Fatal("desktop bot home missing Workspace briefing starter chip")
	}
	if err := tt.Click("Workspace briefing"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if c.Draft() == "" {
		t.Fatal("clicking Workspace briefing starter did not populate draft")
	}
	c.SetDraft("")
	saveBotSnapshot(t, tt, "desktop-bot-home-"+theme)

	// 2. Desktop: open Bot Detail / Markdown editor & workbench page.
	if _, err := c.SaveBotChannel(bot.ChannelSaveInput{
		BotID:        view.ID,
		Kind:         bot.ChannelKindTelegram,
		Label:        "@scout_bot",
		Enabled:      false,
		AllowedUsers: []string{"42"},
		BotToken:     "test-token",
	}); err != nil {
		t.Fatal(err)
	}
	detail, err := c.BotDetail(view.ID)
	if err != nil {
		t.Fatal(err)
	}
	app.Bots.Mode = "detail"
	app.Bots.Tab = 0 // General
	app.Bots.SelectedID = view.ID
	app.Bots.Detail = &detail
	app.Bots.EditName = detail.Bot.Name
	app.Bots.EditAgent = detail.Bot.Agent
	app.Bots.EditPolicy = detail.Bot.Policy
	app.Bots.SoulText = detail.Soul
	app.Bots.MemoryText = detail.Memory
	app.Section = "Bots"
	app.Refresh()
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	if _, ok := tt.Find("Profile & runtime"); !ok {
		t.Fatal("desktop bot General tab missing Profile & runtime group")
	}
	if _, ok := tt.Find("Permission mode"); !ok {
		t.Fatal("desktop bot General tab missing Permission mode group")
	}
	saveBotSnapshot(t, tt, "desktop-bot-detail-general-"+theme)

	if err := tt.Focus("General"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if app.Bots.Tab != 1 || !tt.Checked("Memory") {
		t.Fatal("bot settings toolbar did not follow keyboard selection")
	}
	tt.Advance(400 * time.Millisecond)
	if _, ok := tt.Find("SOUL.md"); !ok {
		t.Fatal("desktop bot Memory tab missing SOUL.md editor")
	}
	if _, ok := tt.Find("Standing rules"); !ok {
		t.Fatal("desktop bot Memory tab missing Standing rules group")
	}
	if _, ok := tt.Find("Always lead briefings with blockers."); !ok {
		t.Fatal("desktop bot Memory tab missing saved standing rule")
	}
	if _, ok := tt.Find("MEMORY.md"); !ok {
		t.Fatal("desktop bot Memory tab missing MEMORY.md editor")
	}
	if _, ok := tt.Find("Undo"); !ok {
		t.Fatal("desktop bot Memory tab missing Undo button when CanUndoMem=true")
	}
	if _, ok := tt.Find("Tidy now"); !ok {
		t.Fatal("desktop bot Memory tab missing Tidy now button")
	}
	saveBotSnapshot(t, tt, "desktop-bot-detail-memory-"+theme)

	app.Bots.Tab = 2 // Automations
	app.Refresh()
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	if _, ok := tt.Find("Look around & automations"); !ok {
		t.Fatal("desktop bot Automations tab missing Look around & automations group")
	}
	saveBotSnapshot(t, tt, "desktop-bot-detail-automations-"+theme)

	app.Bots.Tab = 3 // Channels
	app.Refresh()
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	if _, ok := tt.Find("External channels"); !ok {
		t.Fatal("desktop bot Channels tab missing External channels group")
	}
	saveBotSnapshot(t, tt, "desktop-bot-detail-channels-"+theme)

	// 3. Mobile: sync snapshot from controller -> open drawer + /bots list + detail editor.
	m := testMobileApp()
	m.PushDisabled = true
	m.Connected = true
	data, err := json.Marshal(c.PhoneSnapshot())
	if err != nil {
		t.Fatal(err)
	}
	var state phoneproto.State
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	m.ApplyPhoneState(state)

	mt := ui.NewTester(m.ViewRoot, 390, 852)
	defer mt.Close()
	mt.SetDark(theme == "dark")
	setSafeInsets(mt, safeInsets{Top: 59, Bottom: 34})
	openMobileDrawer(t, mt)
	if _, ok := mt.Find("Bots"); !ok {
		t.Fatal("mobile drawer missing Bots section heading when BotsSupported=true")
	}
	if _, ok := mt.Find("Scout"); !ok {
		t.Fatal("mobile drawer should list bot Scout directly without a secondary page")
	}
	saveBotSnapshot(t, mt, "mobile-drawer-bots-"+theme)

	m.OpenDrawerPage("/bots")
	m.Bots.Mode = "detail"
	m.Bots.Tab = 0 // General
	m.Bots.SelectedID = view.ID
	m.Bots.Detail = &detail
	m.Bots.EditName = detail.Bot.Name
	m.Bots.EditAgent = detail.Bot.Agent
	m.Bots.EditPolicy = detail.Bot.Policy
	m.Bots.EditLookSchedule = bot.DefaultLookAroundCron
	m.Bots.SoulText = detail.Soul
	m.Bots.MemoryText = detail.Memory
	m.Refresh()
	mt.Frame()
	mt.Advance(400 * time.Millisecond)
	if _, ok := mt.Find("Profile & runtime"); !ok {
		t.Fatal("mobile bot General tab missing Profile & runtime")
	}
	saveBotSnapshot(t, mt, "mobile-bot-detail-general-"+theme)

	m.Bots.Tab = 1 // Memory
	m.Refresh()
	mt.Frame()
	mt.Advance(400 * time.Millisecond)
	if _, ok := mt.Find("SOUL.md"); !ok {
		t.Fatal("mobile bot Memory tab missing SOUL.md")
	}
	if _, ok := mt.Find("Standing rules"); !ok {
		t.Fatal("mobile bot Memory tab missing Standing rules")
	}
	if _, ok := mt.Find("MEMORY.md"); !ok {
		t.Fatal("mobile bot Memory tab missing MEMORY.md")
	}
	saveBotSnapshot(t, mt, "mobile-bot-detail-memory-"+theme)

	m.Bots.Tab = 2 // Automations
	m.Refresh()
	mt.Frame()
	mt.Advance(400 * time.Millisecond)
	if _, ok := mt.Find("Look around & automations"); !ok {
		t.Fatal("mobile bot Automations tab missing Look around & automations")
	}
	saveBotSnapshot(t, mt, "mobile-bot-detail-automations-"+theme)

	m.Bots.Tab = 3 // Channels
	m.Refresh()
	mt.Frame()
	mt.Advance(400 * time.Millisecond)
	if _, ok := mt.Find("External channels"); !ok {
		t.Fatal("mobile bot Channels tab missing External channels")
	}
	saveBotSnapshot(t, mt, "mobile-bot-detail-channels-"+theme)
}

func TestMobileBotsKeepScrollOnRefresh(t *testing.T) {
	for _, dark := range []bool{false, true} {
		m := testMobileApp()
		m.State.BotsSupported = true
		for i := range 24 {
			m.State.Bots = append(m.State.Bots, bot.View{ID: fmt.Sprint(i), Name: fmt.Sprintf("Assistant %02d", i)})
		}
		m.OpenDrawerPage("/bots")
		tt := ui.NewTester(m.ViewRoot, 390, 844)
		tt.SetDark(dark)
		setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
		checkMobileScrollOnRefresh(t, tt, "Assistant 10", "Renamed assistant", func() {
			m.State.Bots[10].Name = "Renamed assistant"
			m.Refresh()
		})
		saveMobileNativeSnapshot(t, tt, fmt.Sprintf("bots-scrolled-dark-%v", dark))
	}
}

func TestDesktopBotNameEnablesCreate(t *testing.T) {
	app, tt := testApp(t)
	defer tt.Close()
	app.ShowNewBot()
	app.Refresh()
	tt.Advance(time.Second)
	if create, ok := tt.AccessByRole(ui.RoleButton, "Create bot"); !ok || !create.Disabled {
		t.Fatal("empty name should disable creation")
	}
	tt.Type("Scout")
	tt.Frame()
	if create, ok := tt.AccessByRole(ui.RoleButton, "Create bot"); !ok || create.Disabled || app.Bots.NewName != "Scout" {
		t.Fatalf("entering bot name %q did not enable creation", app.Bots.NewName)
	}
}
