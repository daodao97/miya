package desktopui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/memory/manager"
	svcproto "miya/internal/service/protocol"
	"miya/internal/translate"
	"miya/internal/widgets"
)

func TestComposerProfilePickerSwitchAndBoundBadge(t *testing.T) {
	app, view := motionApp(t)
	cc := app.C.(*controller.Controller)

	profiles := []profile.View{
		{
			ID:       profile.LegacyID(model.AgentClaude),
			Agent:    model.AgentClaude,
			Name:     "Claude Default",
			AuthMode: profile.AuthNative,
			Enabled:  true,
			Default:  true,
			Legacy:   true,
			Usable:   true,
		},
		{
			ID:           "claude-work",
			Agent:        model.AgentClaude,
			Name:         "Claude Work",
			AuthMode:     profile.AuthProvider,
			ProviderID:   "relay-1",
			ProviderName: "Relay Anthropic",
			Enabled:      true,
			Usable:       true,
		},
		{
			ID:       profile.LegacyID(model.AgentCodex),
			Agent:    model.AgentCodex,
			Name:     "Codex Default",
			AuthMode: profile.AuthNative,
			Enabled:  true,
			Default:  true,
			Legacy:   true,
			Usable:   true,
		},
	}

	cc.ApplyState(svcproto.State{
		Cwd: cc.Cwd,
		AgentAccounts: map[string]bool{
			model.AgentClaude: true,
			model.AgentCodex:  true,
		},
		Profiles: profiles,
		ProfileDefaults: map[string]string{
			model.AgentClaude: profile.LegacyID(model.AgentClaude),
			model.AgentCodex:  profile.LegacyID(model.AgentCodex),
		},
	})
	cc.State().SetAgent(model.AgentClaude)
	app.Refresh()
	view.Frame()
	view.Advance(time.Second)

	// New conversation on Claude (2 usable profiles): picker is shown.
	if err := view.Click("Claude Default"); err != nil {
		t.Fatalf("click profile picker trigger: %v (texts=%q)", err, view.Texts())
	}
	view.Frame()
	view.Advance(time.Second)

	if !app.profileOpen {
		t.Fatalf("profile popover did not open after click; texts=%q", view.Texts())
	}
	if r, ok := view.Find(tr("Profiles")); !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("profile popover header %q not visible: ok=%v rect=%+v texts=%q", tr("Profiles"), ok, r, view.Texts())
	}
	if err := view.Click("Claude Work"); err != nil {
		t.Fatalf("click Claude Work option: %v (texts=%q)", err, view.Texts())
	}
	view.Frame()
	view.Advance(time.Second)

	if cc.CurrentProfileID() != "claude-work" {
		t.Fatalf("expected CurrentProfileID=claude-work, got %q", cc.CurrentProfileID())
	}
	if app.profileOpen {
		t.Fatalf("profile popover stayed open after selecting profile")
	}
	if !view.HasText("Claude Work") || view.HasText("Claude Default") {
		t.Fatalf("expected composer profile picker to re-render with Claude Work selected; texts=%q", view.Texts())
	}

	// Switching to Codex (only single legacy profile) keeps composer uncluttered.
	cc.State().SetAgent(model.AgentCodex)
	cc.SelectProfile("")
	app.Refresh()
	view.Frame()
	view.Advance(time.Second)
	if view.HasText("Codex Default") {
		t.Fatalf("expected single legacy Codex profile to hide picker, texts=%q", view.Texts())
	}

	// Existing conversation bound to claude-work shows read-only badge and cannot open picker.
	cc.ApplyState(svcproto.State{
		Cwd: cc.Cwd,
		AgentAccounts: map[string]bool{
			model.AgentClaude: true,
			model.AgentCodex:  true,
		},
		Profiles: profiles,
		ProfileDefaults: map[string]string{
			model.AgentClaude: profile.LegacyID(model.AgentClaude),
			model.AgentCodex:  profile.LegacyID(model.AgentCodex),
		},
		Threads: []model.Thread{{
			ID:        42,
			Title:     "Bound thread",
			Agent:     model.AgentClaude,
			ProfileID: "claude-work",
		}},
	})
	cc.Mirror.SetActive(42)
	app.Refresh()
	view.Frame()
	view.Advance(time.Second)

	if !view.HasText("Claude Work") {
		t.Fatalf("expected bound profile badge %q on existing thread, texts=%q", "Claude Work", view.Texts())
	}
	// Idle existing conversation allows switching profile for follow-up turns.
	_ = view.Click("Claude Work")
	view.Frame()
	view.Advance(time.Second)
	if !app.profileOpen {
		t.Fatalf("expected clicking profile picker on idle thread to open profile switcher")
	}
	app.profileOpen = false

	// Busy existing conversation locks profile switching until the turn completes.
	cc.ApplyState(svcproto.State{
		Cwd: cc.Cwd,
		AgentAccounts: map[string]bool{
			model.AgentClaude: true,
			model.AgentCodex:  true,
		},
		Profiles: profiles,
		ProfileDefaults: map[string]string{
			model.AgentClaude: profile.LegacyID(model.AgentClaude),
			model.AgentCodex:  profile.LegacyID(model.AgentCodex),
		},
		Threads: []model.Thread{{
			ID:        42,
			Title:     "Bound thread",
			Agent:     model.AgentClaude,
			ProfileID: "claude-work",
			Busy:      true,
		}},
	})
	cc.Mirror.SetActive(42)
	app.Refresh()
	view.Frame()
	view.Advance(time.Second)
	_ = view.Click("Claude Work")
	view.Frame()
	view.Advance(time.Second)
	if app.profileOpen {
		t.Fatalf("clicking profile badge while thread is busy must not open profile switcher")
	}
	if cc.CurrentProfileID() != "claude-work" {
		t.Fatalf("bound conversation profile changed unexpectedly: %q", cc.CurrentProfileID())
	}
}

func TestSettingsAgentsProfilesAndProviderReferenceProtection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_SERVICE", "0")

	cc := controller.NewLocalWindowController()
	t.Cleanup(cc.Cancel)
	app := NewChatAppWithController(cc)

	const secretAPIKey = "sk-ant-ui-secret-999"
	const secretCmd = "claude-secret-cmd"
	const secretEnvVal = "super-secret-env-val"

	if err := cc.SaveProvider(provider.Edit{
		Name:   "Relay Anthropic",
		APIKey: secretAPIKey,
		Endpoints: []provider.Endpoint{{
			API:     provider.Anthropic,
			BaseURL: "https://relay.example.com/anthropic",
		}},
		Models: []string{"claude-sonnet-4-6"},
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	provViews := cc.ProviderViews()
	if len(provViews) != 1 {
		t.Fatalf("expected 1 provider, got %d", len(provViews))
	}
	provID := provViews[0].ID

	agentsView := ui.NewTester(func() {
		ui.Dynamic(func() {
			app.track()
			app.agentsPane()
		})
	}, 780, 1200)
	agentsView.Advance(time.Second)

	if !agentsView.HasText(tr("Agent profiles")) {
		t.Fatalf("missing %q in Agents settings; texts=%q", tr("Agent profiles"), agentsView.Texts())
	}
	if err := agentsView.Click(tr("Add profile")); err != nil {
		t.Fatalf("click Add profile: %v (texts=%q)", err, agentsView.Texts())
	}
	agentsView.Frame()
	agentsView.Advance(time.Second)

	if !app.profileEdit.open {
		t.Fatalf("profile form did not open after clicking Add profile")
	}

	// Fill and save a provider-backed Claude profile with hidden command & env.
	app.profileEdit.agent = model.AgentClaude
	app.profileEdit.name = "Claude Relay"
	app.profileEdit.authMode = profile.AuthProvider
	app.profileEdit.providerID = provID
	app.profileEdit.command = secretCmd
	app.profileEdit.envLines = "MY_TOKEN=" + secretEnvVal
	app.saveProfile()
	app.Bump()
	agentsView.Frame()
	agentsView.Advance(time.Second)

	if app.profileEdit.open {
		t.Fatalf("expected profile form to close after save, err=%q", app.profileEdit.err)
	}
	if !agentsView.HasText("Claude Relay") {
		t.Fatalf("saved profile %q not rendered in Agents settings; texts=%q", "Claude Relay", agentsView.Texts())
	}
	if !agentsView.HasText("Relay Anthropic") {
		t.Fatalf("provider badge %q not rendered on profile row; texts=%q", "Relay Anthropic", agentsView.Texts())
	}
	joinedAgentsTexts := strings.Join(agentsView.Texts(), "\n")
	if !strings.Contains(joinedAgentsTexts, "MY_TOKEN") {
		t.Fatalf("expected env key MY_TOKEN summary in Agents settings; texts=%q", agentsView.Texts())
	}
	for _, secret := range []string{secretAPIKey, secretCmd, secretEnvVal} {
		if strings.Contains(joinedAgentsTexts, secret) {
			t.Fatalf("secret %q leaked into Agents settings UI", secret)
		}
	}

	// Verify Providers settings shows referencing profile and displays delete protection error visibly.
	providersView := ui.NewTester(func() {
		ui.Dynamic(func() {
			app.track()
			app.providerSettings()
		})
	}, 780, 900)
	providersView.Advance(time.Second)

	joinedProvTexts := strings.Join(providersView.Texts(), "\n")
	if !strings.Contains(joinedProvTexts, "Claude Relay") {
		t.Fatalf("expected referencing profile Claude Relay in Providers settings; texts=%q", providersView.Texts())
	}

	if err := providersView.Click(tr("Delete")); err != nil {
		t.Fatalf("click provider Delete: %v (texts=%q)", err, providersView.Texts())
	}
	providersView.Frame()
	providersView.Advance(time.Second)

	if len(cc.ProviderViews()) != 1 {
		t.Fatalf("provider referenced by active profile should not be deleted")
	}
	if app.providerRowErr == "" {
		t.Fatalf("expected providerRowErr to be populated on blocked delete")
	}
	if !providersView.HasText(app.providerRowErr) {
		t.Fatalf("expected delete error %q to be visibly rendered even when provider form is closed; texts=%q", app.providerRowErr, providersView.Texts())
	}
}

func TestDesktopBotAutomationMemoryAndTranslationProfileSelectors(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_SERVICE", "0")

	cc := controller.NewLocalWindowController()
	t.Cleanup(cc.Cancel)
	app := NewChatAppWithController(cc)

	// Add a second Claude profile so profile pickers become visible across Bots, Automations, Memory, and Translation.
	if _, err := cc.SaveProfile(profile.Edit{
		ID:        "claude-work",
		Agent:     model.AgentClaude,
		Name:      "Claude Work",
		AuthMode:  profile.AuthNative,
		ConfigDir: t.TempDir(),
	}); err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}

	// 1. Bot create view shows Profile list and selects claude-work.
	app.ShowNewBot()
	app.Bots.NewAgent = model.AgentClaude
	botView := ui.NewTester(func() {
		ui.Dynamic(func() {
			app.track()
			app.botProfileList(tr("Profile"), app.Bots.NewAgent, app.Bots.NewProfileID, func(pid string) {
				app.Bots.NewProfileID = pid
			})
		})
	}, 720, 420)
	botView.Advance(time.Second)

	if !botView.HasText("Claude Work") {
		t.Fatalf("expected Claude Work in bot profile list; texts=%q", botView.Texts())
	}
	if err := botView.Click("Claude Work"); err != nil {
		t.Fatalf("click Claude Work in bot profile list: %v", err)
	}
	botView.Frame()
	if app.Bots.NewProfileID != "claude-work" {
		t.Fatalf("expected Bots.NewProfileID=claude-work, got %q", app.Bots.NewProfileID)
	}

	// 2. Automation form composer shows profile chips and binds Autos.ProfileID.
	app.OpenAutomationForm(nil)
	app.Autos.Agent = model.AgentClaude
	autoView := ui.NewTester(func() {
		ui.Dynamic(func() {
			app.track()
			app.automationComposer()
		})
	}, 780, 320)
	autoView.Advance(time.Second)

	if !autoView.HasText("Claude Work") {
		t.Fatalf("expected Claude Work chip in automation composer; texts=%q", autoView.Texts())
	}
	if err := autoView.Click("Claude Work"); err != nil {
		t.Fatalf("click Claude Work in automation composer: %v", err)
	}
	autoView.Frame()
	if app.Autos.ProfileID != "claude-work" {
		t.Fatalf("expected Autos.ProfileID=claude-work, got %q", app.Autos.ProfileID)
	}

	// 3. Memory settings shows Extraction profile selector and updates MemoryProfileID.
	app.Memories.List.Extractors = []manager.ExtractorOption{{Agent: model.AgentClaude, Available: true}}
	app.Memories.List.Settings.ExtractorAgent = model.AgentClaude
	app.Memories.List.ExtractorAvailable = true
	memView := ui.NewTester(func() {
		ui.Dynamic(func() {
			app.track()
			app.memorySettings()
		})
	}, 780, 600)
	memView.Advance(time.Second)

	if !memView.HasText(tr("Extraction profile")) || !memView.HasText("Claude Work") {
		t.Fatalf("expected Extraction profile selector with Claude Work; texts=%q", memView.Texts())
	}
	if err := memView.Click("Claude Work"); err != nil {
		t.Fatalf("click Claude Work in memory settings: %v", err)
	}
	memView.Frame()
	if got := cc.MemoryProfileID(); got != "claude-work" {
		t.Fatalf("expected MemoryProfileID=claude-work, got %q", got)
	}

	// 4. Translation settings shows Translating profile selector when agent is Claude.
	prevSave := widgets.SaveTranslationSettings
	t.Cleanup(func() { widgets.SaveTranslationSettings = prevSave })
	var saved translate.Settings
	widgets.SaveTranslationSettings = func(s translate.Settings) { saved = s }
	widgets.SetTranslationSettings(translate.Settings{Off: false, Agent: model.AgentClaude})

	transView := ui.NewTester(func() {
		ui.Dynamic(func() {
			app.track()
			widgets.TranslationSettingsWithProfiles(func(string) []widgets.TranslationModel { return nil }, func(agent string) []widgets.TranslationProfile {
				var out []widgets.TranslationProfile
				for _, pv := range app.usableProfilesForAgent(agent) {
					out = append(out, widgets.TranslationProfile{Value: pv.ID, Label: pv.Name})
				}
				return out
			})
		})
	}, 780, 500)
	transView.Advance(time.Second)

	if !transView.HasText(tr("Translating profile")) {
		t.Fatalf("expected Translating profile row in translation settings; texts=%q", transView.Texts())
	}
	widgets.SetTranslationProfile("claude-work")
	if saved.ProfileID != "claude-work" {
		t.Fatalf("expected saved translation ProfileID=claude-work, got %+v", saved)
	}
}

func TestDesktopProviderManagedInProfilesAndWritesHomeSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("MIYA_SERVICE", "0")

	cc := controller.NewLocalWindowController()
	t.Cleanup(cc.Cancel)
	app := NewChatAppWithController(cc)

	if err := cc.SaveProvider(provider.Edit{
		Name:   "DeepSeek",
		APIKey: "sk-ds-test-6153",
		Endpoints: []provider.Endpoint{{
			API:     provider.Anthropic,
			BaseURL: "https://api.deepseek.com/anthropic",
		}},
		Models: []string{"deepseek-v4-pro"},
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	provID := cc.ProviderViews()[0].ID

	workDir := t.TempDir()
	if _, err := cc.SaveProfile(profile.Edit{
		ID:        "claude-work",
		Agent:     model.AgentClaude,
		Name:      "Claude Work",
		AuthMode:  profile.AuthNative,
		ConfigDir: workDir,
	}); err != nil {
		t.Fatalf("SaveProfile claude-work: %v", err)
	}

	// 1. Model providers card must NOT contain agent/profile switches.
	providersView := ui.NewTester(func() {
		ui.Dynamic(func() {
			app.track()
			app.providerSettings()
		})
	}, 840, 900)
	providersView.Advance(time.Second)

	for _, info := range providersView.AccessAll() {
		if info.Role == ui.RoleSwitch {
			t.Fatalf("unexpected switch %q on Model providers card; switches belong in Agent profiles", info.Name)
		}
	}

	// 2. Associating DeepSeek inside Agent profiles form writes <workDir>/settings.json.
	app.profileEdit = newProfileEditor(profile.View{
		ID:        "claude-work",
		Name:      "Claude Work",
		Agent:     model.AgentClaude,
		AuthMode:  profile.AuthNative,
		ConfigDir: workDir,
	}, model.AgentClaude)

	formView := ui.NewTester(func() {
		ui.Dynamic(func() {
			app.track()
			app.profileForm()
		})
	}, 840, 1200)
	formView.Advance(time.Second)

	if err := formView.Click(tr("Model provider")); err != nil {
		t.Fatalf("click Model provider in profile form: %v (texts=%q)", err, formView.Texts())
	}
	formView.Frame()
	formView.Advance(time.Second)

	if !formView.HasText("DeepSeek") {
		t.Fatalf("expected DeepSeek option in profile form; texts=%q", formView.Texts())
	}
	if err := formView.Click("DeepSeek"); err != nil {
		t.Fatalf("click DeepSeek in profile form: %v", err)
	}
	formView.Frame()
	if err := formView.Click(tr("Save")); err != nil {
		t.Fatalf("click Save in profile form: %v", err)
	}
	formView.Frame()
	formView.Advance(time.Second)

	if app.profileEdit.open {
		t.Fatalf("expected profile form closed after save, err=%q", app.profileEdit.err)
	}
	var workView, legacyView profile.View
	for _, pv := range cc.ProfileViews() {
		switch pv.ID {
		case "claude-work":
			workView = pv
		case profile.LegacyID(model.AgentClaude):
			legacyView = pv
		}
	}
	if workView.AuthMode != profile.AuthProvider || workView.ProviderID != provID {
		t.Fatalf("expected claude-work bound to DeepSeek (%s), got %+v", provID, workView)
	}
	if legacyView.AuthMode != profile.AuthNative || legacyView.ProviderID != "" {
		t.Fatalf("expected legacy claude-default unchanged (native), got %+v", legacyView)
	}
	data, err := os.ReadFile(filepath.Join(workDir, "settings.json"))
	if err != nil {
		t.Fatalf("expected settings.json written to claude-work home: %v", err)
	}
	if !strings.Contains(string(data), `"ANTHROPIC_BASE_URL": "https://api.deepseek.com/anthropic"`) {
		t.Fatalf("unexpected settings.json content:\n%s", data)
	}

	// 3. Provider card now shows read-only referencing profile summary.
	app.Bump()
	providersView.Frame()
	providersView.Advance(time.Second)
	if !strings.Contains(strings.Join(providersView.Texts(), "\n"), "Claude Work") {
		t.Fatalf("expected Claude Work listed as referencing profile on Provider card; texts=%q", providersView.Texts())
	}
}

func TestDesktopProviderFormSingleBaseURLAndProtocol(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MIYA_SERVICE", "0")

	cc := controller.NewLocalWindowController()
	t.Cleanup(cc.Cancel)
	app := NewChatAppWithController(cc)

	view := ui.NewTester(func() {
		ui.Dynamic(func() {
			app.track()
			app.providerSettings()
		})
		app.providerDialogView()
	}, 840, 1100)
	view.Advance(time.Second)

	if err := view.Click(tr("Add provider")); err != nil {
		t.Fatalf("click Add provider: %v", err)
	}
	view.Frame()
	view.Advance(time.Second)

	if !app.providerEdit.open {
		t.Fatalf("expected provider form open")
	}
	if _, ok := view.AccessNamed(tr("Base URL")); !ok {
		t.Fatalf("expected Base URL input immediately visible in provider form; access=%+v", view.AccessAll())
	}
	// Multi-select: Anthropic is selected by default; toggle OpenAI Responses and Google Gemini on as well.
	if err := view.Click(tr("OpenAI Responses")); err != nil {
		t.Fatalf("click OpenAI Responses protocol: %v (texts=%q)", err, view.Texts())
	}
	view.Frame()
	if err := view.Click(tr("Google Gemini")); err != nil {
		t.Fatalf("click Google Gemini protocol: %v (texts=%q)", err, view.Texts())
	}
	view.Frame()

	app.providerEdit.name = "agym"
	app.providerEdit.baseURL = "https://relay.example.com/v1"
	app.providerEdit.key = "sk-agym-1234"
	app.providerEdit.models = "gemini-2.5-pro\ngpt-5.4"
	app.saveProvider()
	app.Bump()
	view.Frame()

	if app.providerEdit.open {
		t.Fatalf("expected provider form closed after save, err=%q", app.providerEdit.err)
	}
	views := cc.ProviderViews()
	if len(views) != 1 || len(views[0].Endpoints) != 3 {
		t.Fatalf("expected 1 provider with 3 endpoints sharing one Base URL, got %+v", views)
	}
	wantAPIs := []provider.API{provider.Anthropic, provider.Responses, provider.Gemini}
	for i, want := range wantAPIs {
		ep := views[0].Endpoints[i]
		if ep.API != want || ep.BaseURL != "https://relay.example.com/v1" {
			t.Fatalf("endpoint[%d] = %+v, want API=%q BaseURL=https://relay.example.com/v1", i, ep, want)
		}
	}

	// Opening Edit pre-populates all selected protocols and the shared Base URL.
	ed := newProviderEditor(views[0])
	if ed.baseURL != "https://relay.example.com/v1" {
		t.Fatalf("unexpected baseURL on edit: %q", ed.baseURL)
	}
	for _, want := range wantAPIs {
		idx := -1
		for i, a := range provider.APIs {
			if a == want {
				idx = i
				break
			}
		}
		if idx < 0 || !ed.apis[idx] {
			t.Fatalf("expected protocol %q selected on edit; apis=%v", want, ed.apis)
		}
	}
}

func TestDesktopAntigravityProfileFormAllowsNativeOrProvider(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_SERVICE", "0")

	cc := controller.NewLocalWindowController()
	t.Cleanup(cc.Cancel)
	app := NewChatAppWithController(cc)

	if err := cc.SaveProvider(provider.Edit{
		Name:   "agym",
		APIKey: "sk-agym-9999",
		Endpoints: []provider.Endpoint{{
			API:     provider.Gemini,
			BaseURL: "https://agym.example.com/v1beta",
		}},
		Models: []string{"gemini-2.5-pro"},
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	provID := cc.ProviderViews()[0].ID

	app.profileEdit = newProfileEditor(profile.View{}, model.AgentCodex)

	formView := ui.NewTester(func() {
		ui.Dynamic(func() {
			app.track()
			app.profileForm()
		})
	}, 840, 1200)
	formView.Advance(time.Second)

	if err := formView.Click(model.AgentName("antigravity")); err != nil {
		t.Fatalf("click Antigravity agent button: %v (texts=%q)", err, formView.Texts())
	}
	formView.Frame()
	formView.Advance(time.Second)

	if !formView.HasText(tr("Native sign-in")) || !formView.HasText(tr("Model provider")) {
		t.Fatalf("expected Native sign-in and Model provider options for Antigravity; texts=%q", formView.Texts())
	}
	if err := formView.Click(tr("Model provider")); err != nil {
		t.Fatalf("click Model provider for Antigravity: %v (texts=%q)", err, formView.Texts())
	}
	formView.Frame()
	formView.Advance(time.Second)

	if !formView.HasText("agym") {
		t.Fatalf("expected Gemini provider agym selectable for Antigravity; texts=%q", formView.Texts())
	}

	app.profileEdit.name = "agy1"
	app.profileEdit.configDir = "agy1"
	app.saveProfile()
	app.Bump()
	formView.Frame()

	if app.profileEdit.open {
		t.Fatalf("expected profile form closed after save, err=%q", app.profileEdit.err)
	}
	var saved profile.View
	for _, pv := range cc.ProfileViews() {
		if pv.Name == "agy1" {
			saved = pv
			break
		}
	}
	if saved.ID == "" || saved.AuthMode != profile.AuthProvider || saved.ProviderID != provID {
		t.Fatalf("expected Antigravity profile bound to agym (%s), got %+v", provID, saved)
	}
	settingsPath := filepath.Join(profile.StoreDir(), "agy1", "antigravity-cli", "settings.json")
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("expected antigravity settings.json at %s: %v", settingsPath, err)
	}
	if !strings.Contains(string(data), `"modelProvider": "gemini"`) {
		t.Fatalf("unexpected antigravity settings.json:\n%s", data)
	}
}

func TestDesktopComposerProfileSwitchUpdatesChatView(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_SERVICE", "0")

	cc := controller.NewLocalWindowController()
	t.Cleanup(cc.Cancel)
	app := NewChatAppWithController(cc)

	if err := cc.SaveProvider(provider.Edit{
		Name:   "agym",
		APIKey: "sk-agym-9999",
		Endpoints: []provider.Endpoint{{
			API:     provider.Gemini,
			BaseURL: "https://agym.example.com/v1beta",
		}},
		Models: []string{"gemini-2.5-pro"},
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	provID := cc.ProviderViews()[0].ID

	cc.SetAgentEnabled("antigravity", true)
	if _, err := cc.SaveProfile(profile.Edit{
		ID:       profile.LegacyID("antigravity"),
		Agent:    "antigravity",
		Name:     "Antigravity Default",
		AuthMode: profile.AuthNative,
	}); err != nil {
		t.Fatalf("SaveProfile(antigravity-default): %v", err)
	}
	if _, err := cc.SaveProfile(profile.Edit{
		ID:         "antigravity-agy1",
		Agent:      "antigravity",
		Name:       "agy1",
		AuthMode:   profile.AuthProvider,
		ProviderID: provID,
		ConfigDir:  "agy1",
	}); err != nil {
		t.Fatalf("SaveProfile(antigravity-agy1): %v", err)
	}
	cc.AgentAccounts = map[string]bool{"antigravity": true}
	cc.SetAgent("antigravity")
	cc.SelectProfile("")

	view := ui.NewTester(func() {
		app.chatView()
	}, 960, 720)
	view.Advance(time.Second)

	if got := cc.CurrentProfileID(); got != "antigravity-default" {
		t.Fatalf("expected initial profile antigravity-default, got %q", got)
	}
	if err := view.Click("Antigravity Default"); err != nil {
		t.Fatalf("open profile picker: %v (texts=%q)", err, view.Texts())
	}
	view.Frame()
	view.Advance(time.Second)

	if err := view.Click("agy1"); err != nil {
		t.Fatalf("select agy1 profile: %v (texts=%q)", err, view.Texts())
	}
	view.Frame()
	view.Advance(time.Second)

	if got := cc.CurrentProfileID(); got != "antigravity-agy1" {
		t.Fatalf("expected CurrentProfileID=antigravity-agy1 after click, got %q", got)
	}
	if !view.HasText("agy1") || view.HasText("Antigravity Default") {
		t.Fatalf("expected composer to re-render showing selected profile agy1; texts=%q", view.Texts())
	}
}

func TestDesktopEditReferencedProfileAllowsChangingAuthAndProvider(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_SERVICE", "0")

	cc := controller.NewLocalWindowController()
	t.Cleanup(cc.Cancel)
	app := NewChatAppWithController(cc)

	for _, p := range []provider.Edit{
		{
			Name:      "agy1",
			APIKey:    "sk-agy1",
			Endpoints: []provider.Endpoint{{API: provider.Gemini, BaseURL: "https://agy1.example.com/v1beta"}},
			Models:    []string{"gemini-2.5-pro"},
		},
		{
			Name:      "yimo",
			APIKey:    "sk-yimo",
			Endpoints: []provider.Endpoint{{API: provider.Gemini, BaseURL: "https://yimo.example.com/v1beta"}},
			Models:    []string{"gemini-2.5-flash"},
		},
	} {
		if err := cc.SaveProvider(p); err != nil {
			t.Fatalf("SaveProvider(%s): %v", p.Name, err)
		}
	}
	var agyID, yimoID string
	for _, pv := range cc.ProviderViews() {
		switch pv.Name {
		case "agy1":
			agyID = pv.ID
		case "yimo":
			yimoID = pv.ID
		}
	}
	saved, err := cc.SaveProfile(profile.Edit{
		ID:         "antigravity-agy1",
		Agent:      "antigravity",
		Name:       "agy1",
		AuthMode:   profile.AuthProvider,
		ProviderID: agyID,
		ConfigDir:  "agy1",
	})
	if err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}

	// Reference the profile from an existing thread.
	cc.SetThreads([]model.Thread{{
		ID:        1,
		ServerID:  "sess-agy1",
		Agent:     "antigravity",
		ProfileID: saved.ID,
		Title:     "Existing thread",
	}})

	app.profileEdit = newProfileEditor(saved, saved.Agent)
	formView := ui.NewTester(func() {
		ui.Dynamic(func() {
			app.track()
			app.profileForm()
		})
	}, 840, 1200)
	formView.Advance(time.Second)

	// Switch provider from agy1 -> yimo and save.
	if err := formView.Click("yimo"); err != nil {
		t.Fatalf("click yimo provider: %v (texts=%q)", err, formView.Texts())
	}
	formView.Frame()
	if err := formView.Click(tr("Save")); err != nil {
		t.Fatalf("click Save after provider switch: %v", err)
	}
	formView.Frame()
	if app.profileEdit.open {
		t.Fatalf("expected profile form closed after provider switch, err=%q", app.profileEdit.err)
	}

	var cur profile.View
	for _, pv := range cc.ProfileViews() {
		if pv.ID == saved.ID {
			cur = pv
			break
		}
	}
	if cur.AuthMode != profile.AuthProvider || cur.ProviderID != yimoID {
		t.Fatalf("expected profile switched to yimo (%s), got %+v", yimoID, cur)
	}

	// Re-open edit form and switch auth mode to Native sign-in and save.
	app.profileEdit = newProfileEditor(cur, cur.Agent)
	app.Bump()
	formView.Frame()
	formView.Advance(time.Second)
	if err := formView.Click(tr("Native sign-in")); err != nil {
		t.Fatalf("click Native sign-in: %v (texts=%q)", err, formView.Texts())
	}
	formView.Frame()
	if err := formView.Click(tr("Save")); err != nil {
		t.Fatalf("click Save after native switch: %v", err)
	}
	formView.Frame()
	if app.profileEdit.open {
		t.Fatalf("expected profile form closed after native switch, err=%q", app.profileEdit.err)
	}

	for _, pv := range cc.ProfileViews() {
		if pv.ID == saved.ID {
			cur = pv
			break
		}
	}
	if cur.AuthMode != profile.AuthNative || cur.ProviderID != "" {
		t.Fatalf("expected profile switched to AuthNative, got %+v", cur)
	}
}
