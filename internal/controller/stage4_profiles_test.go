package controller

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"miya/internal/agent/catalog"
	codex "miya/internal/agent/codex/native"
	"miya/internal/agent/integrations"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/appdir"
	"miya/internal/automation"
	"miya/internal/bot"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/delegation/coordinator"
	projectmodel "miya/internal/project/model"
	svcclient "miya/internal/service/client"
	"miya/internal/translate"
	"miya/internal/uiruntime"
)

func boolPtr(v bool) *bool       { return &v }
func stringPtr(v string) *string { return &v }

func initStage4Signals(c *Controller) {
	c.Models, c.SetModels = uiruntime.CreateSignal([]codex.Model{})
	c.Model, c.SetModel = uiruntime.CreateSignal("")
	c.Effort, c.SetEffort = uiruntime.CreateSignal("")
	c.Locale, c.SetLocale = uiruntime.CreateSignal("en")
	c.SelectedProfile, c.SetSelectedProfile = uiruntime.CreateSignal("")
}

func setupStage4Controller(t *testing.T) (*Controller, string) {
	t.Helper()
	work := filepath.Join(t.TempDir(), "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatalf("mkdir work: %v", err)
	}
	c := newTestBotController(t, projectmodel.Project{Name: "work", Path: work})
	initStage4Signals(c)
	c.InitBots(filepath.Join(appdir.Dir(), "bots"))
	c.StartAutomations(filepath.Join(appdir.Dir(), "automations.json"), false)
	c.loadProviders()
	c.loadProfiles()
	return c, work
}

func TestProfileCRUDAndReferenceProtection(t *testing.T) {
	c, _ := setupStage4Controller(t)

	// 1. Add a Claude provider with a secret API key.
	if err := c.SaveProvider(provider.Edit{
		Name: "Acme Anthropic",
		Endpoints: []provider.Endpoint{
			{API: provider.Anthropic, BaseURL: "https://api.acme.example"},
		},
		APIKey: "sk-ant-acme-secret",
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	if len(c.ProviderViews()) != 1 {
		t.Fatalf("expected 1 provider view, got %d", len(c.ProviderViews()))
	}
	provID := c.ProviderViews()[0].ID

	// 2. Create a non-legacy profile referencing provID.
	saved, err := c.SaveProfile(profile.Edit{
		ID:         "claude-acme",
		Agent:      catalog.Claude,
		Name:       "Claude Acme",
		Enabled:    boolPtr(true),
		AuthMode:   profile.AuthProvider,
		ProviderID: provID,
		ConfigDir:  filepath.Join(t.TempDir(), "claude-acme"),
		Env:        map[string]string{"ACME_TOKEN": "secret-env-val"},
	})
	if err != nil {
		t.Fatalf("SaveProfile create: %v", err)
	}
	if saved.ID != "claude-acme" || saved.ProviderID != provID {
		t.Fatalf("unexpected saved profile: %+v", saved)
	}

	// 3. DeleteProvider must be blocked while referenced by active non-legacy profile.
	if err := c.DeleteProvider(provID); err == nil {
		t.Fatalf("expected DeleteProvider to fail while referenced by active profile claude-acme")
	}

	// 4. Bind an existing thread to claude-acme.
	c.SetThreads([]model.Thread{{
		ID:        1,
		ServerID:  "sess-1",
		Agent:     catalog.Claude,
		ProfileID: "claude-acme",
		Title:     "Bound thread",
	}})

	// 5. Mutating AuthMode or ProviderID on a referenced profile is allowed.
	switchedNative, err := c.SaveProfile(profile.Edit{
		ID:       "claude-acme",
		Agent:    catalog.Claude,
		Name:     "Claude Acme",
		Enabled:  boolPtr(true),
		AuthMode: profile.AuthNative,
	})
	if err != nil {
		t.Fatalf("expected SaveProfile to allow AuthMode change on referenced profile: %v", err)
	}
	if switchedNative.AuthMode != profile.AuthNative || switchedNative.ProviderID != "" {
		t.Fatalf("unexpected profile after switching to native: %+v", switchedNative)
	}

	// Switching back to provider and updating display name / model succeeds.
	updated, err := c.SaveProfile(profile.Edit{
		ID:         "claude-acme",
		Agent:      catalog.Claude,
		Name:       "Claude Acme Renamed",
		Enabled:    boolPtr(true),
		AuthMode:   profile.AuthProvider,
		ProviderID: provID,
		Model:      "claude-sonnet-4-5",
	})
	if err != nil {
		t.Fatalf("expected SaveProfile update to succeed: %v", err)
	}
	if updated.Name != "Claude Acme Renamed" || updated.Model != "claude-sonnet-4-5" || updated.AuthMode != profile.AuthProvider || updated.ProviderID != provID {
		t.Fatalf("unexpected updated profile: %+v", updated)
	}

	// 6. DeleteProfile blocks referenced profiles and legacy profiles.
	if err := c.DeleteProfile("claude-acme"); err == nil {
		t.Fatalf("expected DeleteProfile to reject referenced profile")
	}
	if err := c.DeleteProfile(profile.LegacyID(catalog.Claude)); err == nil {
		t.Fatalf("expected DeleteProfile to reject legacy profile")
	}

	// 7. SetDefaultProfile updates default without mutating existing threads.
	if err := c.SetDefaultProfile(catalog.Claude, "claude-acme"); err != nil {
		t.Fatalf("SetDefaultProfile: %v", err)
	}
	if got := c.DefaultProfileID(catalog.Claude); got != "claude-acme" {
		t.Fatalf("DefaultProfileID(claude) = %q, want claude-acme", got)
	}
	if err := c.SetDefaultProfile(catalog.Claude, profile.LegacyID(catalog.Claude)); err != nil {
		t.Fatalf("SetDefaultProfile legacy: %v", err)
	}
	if got := model.ThreadProfileID(c.Threads()[0]); got != "claude-acme" {
		t.Fatalf("existing thread profile drifted to %q after default switch", got)
	}

	// 8. Archiving claude-acme releases active provider reference so DeleteProvider succeeds.
	if err := c.ArchiveProfile("claude-acme", true); err != nil {
		t.Fatalf("ArchiveProfile: %v", err)
	}
	if err := c.DeleteProvider(provID); err != nil {
		t.Fatalf("expected DeleteProvider to succeed after archiving referencing profile, got: %v", err)
	}

	// 9. An unused non-legacy profile can be deleted.
	unused, err := c.SaveProfile(profile.Edit{
		ID:       "claude-temp",
		Agent:    catalog.Claude,
		Name:     "Temp",
		Enabled:  boolPtr(true),
		AuthMode: profile.AuthNative,
	})
	if err != nil {
		t.Fatalf("SaveProfile temp: %v", err)
	}
	if err := c.DeleteProfile(unused.ID); err != nil {
		t.Fatalf("DeleteProfile unused: %v", err)
	}
	if _, ok := c.Profiles.Find(unused.ID); ok {
		t.Fatalf("expected deleted profile to be removed")
	}
}

func TestProfileServiceAndPhoneSnapshotCredentialFree(t *testing.T) {
	c, _ := setupStage4Controller(t)

	const (
		apiSecret = "sk-ant-super-secret-999"
		envSecret = "env-secret-888"
		cmdSecret = "cmd-secret-777"
	)

	if err := c.SaveProvider(provider.Edit{
		Name: "Secret Provider",
		Endpoints: []provider.Endpoint{
			{API: provider.Anthropic, BaseURL: "https://secret.example"},
		},
		APIKey: apiSecret,
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	provID := c.ProviderViews()[0].ID

	if _, err := c.SaveProfile(profile.Edit{
		ID:         "claude-secret",
		Agent:      catalog.Claude,
		Name:       "Claude Secret",
		Enabled:    boolPtr(true),
		AuthMode:   profile.AuthProvider,
		ProviderID: provID,
		Command:    stringPtr("INLINE_KEY=" + cmdSecret + " /bin/echo"),
		Env:        map[string]string{"MY_SECRET_ENV": envSecret},
	}); err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}
	c.SetMemoryProfileID("claude-secret")

	svcState := c.SnapshotState()
	svcJSON, err := json.Marshal(svcState)
	if err != nil {
		t.Fatalf("marshal svcState: %v", err)
	}
	phoneState := c.PhoneSnapshot()
	phoneJSON, err := json.Marshal(phoneState)
	if err != nil {
		t.Fatalf("marshal phoneState: %v", err)
	}
	mcpAgents := c.agentList("")
	mcpJSON, err := json.Marshal(mcpAgents)
	if err != nil {
		t.Fatalf("marshal mcp agentList: %v", err)
	}

	for name, payload := range map[string]string{
		"service Snapshot": string(svcJSON),
		"phone Snapshot":   string(phoneJSON),
		"MCP list_agents":  string(mcpJSON),
	} {
		for _, secret := range []string{apiSecret, envSecret, cmdSecret} {
			if strings.Contains(payload, secret) {
				t.Fatalf("%s leaked secret %q in payload: %s", name, secret, payload)
			}
		}
	}

	// Verify mirror controller applies profile views, defaults, and memoryProfileID.
	mirror := NewMirrorController()
	t.Cleanup(mirror.Cancel)
	mirror.Remote = &svcclient.Client{}
	mirror.ApplyState(svcState)
	if got := mirror.MemoryProfileID(); got != "claude-secret" {
		t.Fatalf("mirror MemoryProfileID = %q, want claude-secret", got)
	}
	foundSecretView := false
	for _, v := range mirror.ProfileViews() {
		if v.ID == "claude-secret" {
			foundSecretView = true
			if v.ProviderName != "Secret Provider" || !v.HasCommand || len(v.EnvKeys) != 1 || v.EnvKeys[0] != "MY_SECRET_ENV" {
				t.Fatalf("unexpected mirrored profile view: %+v", v)
			}
		}
	}
	if !foundSecretView {
		t.Fatalf("expected claude-secret in mirrored ProfileViews")
	}
	if len(phoneState.Profiles) == 0 {
		t.Fatalf("expected credential-free profiles in PhoneSnapshot")
	}
}

func TestDelegationAndMCPProfileRouting(t *testing.T) {
	c, work := setupStage4Controller(t)
	c.ClaudeBinary = "/bin/echo"
	c.SetAgentEnabled(catalog.Claude, true)

	if _, err := c.SaveProfile(profile.Edit{
		ID:        "claude-work",
		Agent:     catalog.Claude,
		Name:      "Claude Work",
		Enabled:   boolPtr(true),
		AuthMode:  profile.AuthNative,
		ConfigDir: filepath.Join(t.TempDir(), "claude-work"),
	}); err != nil {
		t.Fatalf("SaveProfile claude-work: %v", err)
	}
	if _, err := c.SaveProfile(profile.Edit{
		ID:       "claude-disabled",
		Agent:    catalog.Claude,
		Name:     "Claude Disabled",
		Enabled:  boolPtr(false),
		AuthMode: profile.AuthNative,
	}); err != nil {
		t.Fatalf("SaveProfile claude-disabled: %v", err)
	}

	caller := model.Thread{
		ID:            1,
		ServerID:      "caller-sess",
		Agent:         catalog.Claude,
		ProfileID:     profile.LegacyID(catalog.Claude),
		HistoryLoaded: true,
	}
	target := model.Thread{
		ID:            2,
		ServerID:      "target-sess",
		Agent:         catalog.Claude,
		ProfileID:     "claude-work",
		HistoryLoaded: true,
	}
	c.SetThreads([]model.Thread{caller, target})

	// 1. MCP list_agents exposes default_profile_id and profiles array.
	listed := c.agentList("")
	profilesRaw, ok := listed["profiles"].([]map[string]any)
	if !ok || len(profilesRaw) == 0 {
		t.Fatalf("expected profiles list in agentList, got %#v", listed)
	}
	foundWork := false
	for _, p := range profilesRaw {
		if p["id"] == "claude-work" {
			foundWork = true
			if p["ready"] != true {
				t.Fatalf("expected claude-work ready=true, got %#v", p)
			}
		}
	}
	if !foundWork {
		t.Fatalf("claude-work not found in list_agents profiles: %#v", profilesRaw)
	}

	// 2. prepareDelegation with explicit profile_id binds StartInput.ProfileID.
	in, err := c.prepareDelegation(caller, coordinator.Args{
		RequestID: "req-1",
		ProfileID: "claude-work",
		Task:      "Inspect module",
	})
	if err != nil {
		t.Fatalf("prepareDelegation start_task: %v", err)
	}
	if in.Agent != catalog.Claude || in.ProfileID != "claude-work" {
		t.Fatalf("expected agent=claude-code profile=claude-work, got agent=%q profile=%q", in.Agent, in.ProfileID)
	}

	// 3. delegation.Manager accepts 5-segment profile ThreadRef URLs and persists ProfileID.
	mgr, err := dg.Open(dg.NewStore(t.TempDir()), dg.Options{})
	if err != nil {
		t.Fatalf("dg.Open: %v", err)
	}
	targetURL := c.ThreadRef(target).URL()
	if !strings.Contains(targetURL, "/claude-work/") {
		t.Fatalf("expected 5-segment ThreadRef URL with profile, got %q", targetURL)
	}
	in.Target = targetURL
	in.Workspace = work
	task, err := mgr.Create(in)
	if err != nil {
		t.Fatalf("mgr.Create with 5-segment target URL: %v", err)
	}
	if task.ProfileID != "claude-work" {
		t.Fatalf("task.ProfileID = %q, want claude-work", task.ProfileID)
	}
	pub := coordinator.TaskPublic(task)
	if pub["profile_id"] != "claude-work" {
		t.Fatalf("TaskPublic missing profile_id: %#v", pub)
	}

	// 4. send_thread with conflicting profile_id is rejected.
	if _, err := c.prepareDelegation(caller, coordinator.Args{
		RequestID: "req-2",
		Thread:    targetURL,
		ProfileID: profile.LegacyID(catalog.Claude),
		Task:      "Continue",
	}); err == nil || !strings.Contains(err.Error(), "INVALID_ARGUMENT") {
		t.Fatalf("expected INVALID_ARGUMENT for conflicting profile_id on send_thread, got %v", err)
	}

	// 5. Unknown and disabled profile_id are explicitly rejected.
	if _, err := c.prepareDelegation(caller, coordinator.Args{
		RequestID: "req-3",
		ProfileID: "no-such-profile",
		Task:      "Inspect",
	}); err == nil || !strings.Contains(err.Error(), "INVALID_ARGUMENT") {
		t.Fatalf("expected INVALID_ARGUMENT for unknown profile_id, got %v", err)
	}
	if _, err := c.prepareDelegation(caller, coordinator.Args{
		RequestID: "req-4",
		ProfileID: "claude-disabled",
		Task:      "Inspect",
	}); err == nil || !strings.Contains(err.Error(), "AGENT_UNAVAILABLE") {
		t.Fatalf("expected AGENT_UNAVAILABLE for disabled profile_id, got %v", err)
	}
}

func TestBotAndAutomationPersistentProfileBinding(t *testing.T) {
	c, work := setupStage4Controller(t)

	if _, err := c.SaveProfile(profile.Edit{
		ID:       "claude-alpha",
		Agent:    catalog.Claude,
		Name:     "Alpha",
		Enabled:  boolPtr(true),
		AuthMode: profile.AuthNative,
	}); err != nil {
		t.Fatalf("SaveProfile alpha: %v", err)
	}
	if _, err := c.SaveProfile(profile.Edit{
		ID:       "claude-beta",
		Agent:    catalog.Claude,
		Name:     "Beta",
		Enabled:  boolPtr(true),
		AuthMode: profile.AuthNative,
	}); err != nil {
		t.Fatalf("SaveProfile beta: %v", err)
	}

	// Default is claude-alpha when creating the Bot.
	if err := c.SetDefaultProfile(catalog.Claude, "claude-alpha"); err != nil {
		t.Fatalf("SetDefaultProfile alpha: %v", err)
	}
	botView, err := c.CreateBot(bot.CreateInput{
		Name:  "OpsBot",
		Agent: catalog.Claude,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	if botView.ProfileID != "claude-alpha" {
		t.Fatalf("CreateBot ProfileID = %q, want claude-alpha", botView.ProfileID)
	}

	// Switch default to claude-beta; existing Bot must stay bound to claude-alpha.
	if err := c.SetDefaultProfile(catalog.Claude, "claude-beta"); err != nil {
		t.Fatalf("SetDefaultProfile beta: %v", err)
	}
	req := model.SendRequest{Text: "check status"}
	if _, _, err := c.prepareBotTurn(model.Thread{}, &req, botView.HomePath); err != nil {
		t.Fatalf("prepareBotTurn: %v", err)
	}
	if req.ProfileID != "claude-alpha" {
		t.Fatalf("Bot turn drifted to ProfileID=%q after default switch; want claude-alpha", req.ProfileID)
	}

	// Legacy Bot without persisted ProfileID must resolve to LegacyID (not the new default claude-beta).
	legacyBot, err := c.botsState.store.Create(bot.CreateInput{
		Name:  "LegacyBot",
		Agent: catalog.Claude,
	})
	if err != nil {
		t.Fatalf("store.Create legacyBot: %v", err)
	}
	legacyReq := model.SendRequest{Text: "hello"}
	if _, _, err := c.prepareBotTurn(model.Thread{}, &legacyReq, legacyBot.HomePath); err != nil {
		t.Fatalf("prepareBotTurn legacy: %v", err)
	}
	if legacyReq.ProfileID != profile.LegacyID(catalog.Claude) {
		t.Fatalf("Legacy Bot resolved to %q, want %q", legacyReq.ProfileID, profile.LegacyID(catalog.Claude))
	}

	// Automation created while default is claude-beta must pin claude-beta.
	res, err := c.AutomationOp("automationSave", automation.Request{
		Automation: &automation.Automation{
			Name:         "Nightly",
			Project:      work,
			Agent:        catalog.Claude,
			Schedule:     "0 9 * * *",
			Instructions: "Check tests",
			Enabled:      true,
		},
	})
	if err != nil {
		t.Fatalf("automationSave: %v", err)
	}
	autoView := res.(automation.View)
	if autoView.ProfileID != "claude-beta" {
		t.Fatalf("Automation ProfileID = %q, want claude-beta", autoView.ProfileID)
	}

	// Switching default back to claude-alpha must not change saved automation's ProfileID.
	if err := c.SetDefaultProfile(catalog.Claude, "claude-alpha"); err != nil {
		t.Fatalf("SetDefaultProfile alpha: %v", err)
	}
	idx, ok := c.Auto.Store.Find(autoView.ID)
	if !ok {
		t.Fatalf("automation not found in store")
	}
	if got := c.Auto.Store.Automations[idx].EffectiveProfileID(); got != "claude-beta" {
		t.Fatalf("Automation EffectiveProfileID = %q, want claude-beta", got)
	}

	// Legacy Automation without persisted ProfileID resolves to LegacyID.
	legacyAuto := automation.Automation{Agent: catalog.Claude}
	if got := legacyAuto.EffectiveProfileID(); got != profile.LegacyID(catalog.Claude) {
		t.Fatalf("Legacy Automation EffectiveProfileID = %q, want %q", got, profile.LegacyID(catalog.Claude))
	}
}

func TestMemoryAndTranslationExplicitProfile(t *testing.T) {
	c, work := setupStage4Controller(t)
	c.ClaudeBinary = "/bin/echo"

	workDir := filepath.Join(realTempDir(t), "claude-work-cfg")
	if _, err := c.SaveProfile(profile.Edit{
		ID:        "claude-work",
		Agent:     catalog.Claude,
		Name:      "Claude Work",
		Enabled:   boolPtr(true),
		AuthMode:  profile.AuthNative,
		ConfigDir: workDir,
	}); err != nil {
		t.Fatalf("SaveProfile claude-work: %v", err)
	}
	if _, err := c.SaveProfile(profile.Edit{
		ID:       "claude-off",
		Agent:    catalog.Claude,
		Name:     "Claude Off",
		Enabled:  boolPtr(false),
		AuthMode: profile.AuthNative,
	}); err != nil {
		t.Fatalf("SaveProfile claude-off: %v", err)
	}

	// 1. Memory explicit profile routes claudeCLIForProfile to claude-work's CLAUDE_CONFIG_DIR.
	c.SetMemoryProfileID("claude-work")
	cli := c.claudeCLIForProfile(c.MemoryProfileID())
	if got := envValue(cli.Env, "CLAUDE_CONFIG_DIR"); got != workDir {
		t.Fatalf("Memory claudeCLI CLAUDE_CONFIG_DIR = %q, want %q", got, workDir)
	}

	// 2. Translation with disabled or unknown explicit ProfileID fails explicitly (no silent fallback).
	c.Translation = translate.Settings{ProfileID: "claude-off"}
	if _, err := c.prepareTranslate(context.Background(), translate.Request{Text: "hello", Project: work}); err == nil {
		t.Fatalf("expected prepareTranslate to fail for disabled ProfileID")
	}
	c.Translation = translate.Settings{ProfileID: "nonexistent-profile"}
	if _, err := c.prepareTranslate(context.Background(), translate.Request{Text: "hello", Project: work}); err == nil {
		t.Fatalf("expected prepareTranslate to fail for unknown ProfileID")
	}

	// 3. Translation with valid explicit ProfileID passes StrictAgent=true and isolated CLAUDE_CONFIG_DIR.
	var capturedAgents integrations.TranslateAgents
	var capturedReq translate.Request
	oldTranslateWith := translateWith
	translateWith = func(_ context.Context, agents integrations.TranslateAgents, r translate.Request) (string, error) {
		capturedAgents = agents
		capturedReq = r
		return "你好", nil
	}
	t.Cleanup(func() { translateWith = oldTranslateWith })

	c.Translation = translate.Settings{ProfileID: "claude-work"}
	reply, err := c.prepareTranslate(context.Background(), translate.Request{
		Text:    "hello explicit profile",
		Lang:    "zh-Hans",
		Project: work,
	})
	if err != nil {
		t.Fatalf("prepareTranslate claude-work: %v", err)
	}
	out, err := reply()
	if err != nil {
		t.Fatalf("translate reply: %v", err)
	}
	if res := out.(translate.Result); res.Text != "你好" {
		t.Fatalf("unexpected translation result: %+v", res)
	}
	if !capturedAgents.StrictAgent {
		t.Fatalf("expected StrictAgent=true for explicit translation profile")
	}
	if capturedReq.Agent != catalog.Claude || capturedReq.ProfileID != "claude-work" {
		t.Fatalf("unexpected captured translate request: %+v", capturedReq)
	}
	if got := envValue(capturedAgents.Claude.Env, "CLAUDE_CONFIG_DIR"); got != workDir {
		t.Fatalf("translation Claude CLAUDE_CONFIG_DIR = %q, want %q", got, workDir)
	}
}

func TestSetProfileProviderAppliesToSpecificProfile(t *testing.T) {
	c, _ := setupStage4Controller(t)

	if err := c.SaveProvider(provider.Edit{
		Name:   "DeepSeek",
		APIKey: "sk-ds-1234",
		Endpoints: []provider.Endpoint{
			{API: provider.Anthropic, BaseURL: "https://api.deepseek.com/anthropic"},
		},
		Models: []string{"deepseek-v4-pro"},
	}); err != nil {
		t.Fatalf("SaveProvider DeepSeek: %v", err)
	}
	if err := c.SaveProvider(provider.Edit{
		Name:   "Relay",
		APIKey: "sk-relay-5678",
		Endpoints: []provider.Endpoint{
			{API: provider.Anthropic, BaseURL: "https://relay.example.com/anthropic"},
		},
		Models: []string{"claude-sonnet-4-6"},
	}); err != nil {
		t.Fatalf("SaveProvider Relay: %v", err)
	}
	var dsID, relayID string
	for _, pv := range c.ProviderViews() {
		switch pv.Name {
		case "DeepSeek":
			dsID = pv.ID
		case "Relay":
			relayID = pv.ID
		}
	}
	if dsID == "" || relayID == "" {
		t.Fatalf("expected both providers, got %+v", c.ProviderViews())
	}

	workDir := filepath.Join(t.TempDir(), "claude-work")
	if _, err := c.SaveProfile(profile.Edit{
		ID:        "claude-work",
		Agent:     catalog.Claude,
		Name:      "Claude Work",
		Enabled:   boolPtr(true),
		AuthMode:  profile.AuthNative,
		ConfigDir: workDir,
	}); err != nil {
		t.Fatalf("SaveProfile claude-work: %v", err)
	}

	findView := func(id string) profile.View {
		t.Helper()
		for _, v := range c.ProfileViews() {
			if v.ID == id {
				return v
			}
		}
		t.Fatalf("profile %q not found in views", id)
		return profile.View{}
	}

	// 1. Applying DeepSeek to claude-work writes <workDir>/settings.json and must NOT affect legacy claude-default.
	if err := c.SetProfileProvider("claude-work", dsID, true); err != nil {
		t.Fatalf("SetProfileProvider claude-work -> DeepSeek: %v", err)
	}
	workSettings, err := os.ReadFile(filepath.Join(workDir, "settings.json"))
	if err != nil {
		t.Fatalf("expected settings.json written in claude-work home: %v", err)
	}
	if !strings.Contains(string(workSettings), `"ANTHROPIC_BASE_URL": "https://api.deepseek.com/anthropic"`) {
		t.Fatalf("unexpected claude-work settings.json:\n%s", workSettings)
	}
	workView := findView("claude-work")
	if workView.AuthMode != profile.AuthProvider || workView.ProviderID != dsID {
		t.Fatalf("claude-work = %+v, want AuthProvider/%s", workView, dsID)
	}
	legacyView := findView(profile.LegacyID(catalog.Claude))
	if legacyView.AuthMode != profile.AuthNative || legacyView.ProviderID != "" {
		t.Fatalf("legacy claude-default should stay native, got %+v", legacyView)
	}
	if got := c.ProviderUse()[catalog.Claude]; got != "" {
		t.Fatalf("legacy ProviderUse[claude] = %q, want empty", got)
	}

	// 2. Switching claude-work from DeepSeek to Relay replaces its provider and updates <workDir>/settings.json.
	if err := c.SetProfileProvider("claude-work", relayID, true); err != nil {
		t.Fatalf("SetProfileProvider claude-work -> Relay: %v", err)
	}
	workSettings, err = os.ReadFile(filepath.Join(workDir, "settings.json"))
	if err != nil {
		t.Fatalf("read updated settings.json: %v", err)
	}
	if !strings.Contains(string(workSettings), `"ANTHROPIC_BASE_URL": "https://relay.example.com/anthropic"`) {
		t.Fatalf("expected updated Relay URL in claude-work settings.json:\n%s", workSettings)
	}
	workView = findView("claude-work")
	if workView.AuthMode != profile.AuthProvider || workView.ProviderID != relayID {
		t.Fatalf("claude-work = %+v, want AuthProvider/%s", workView, relayID)
	}

	// 2b. Editing Relay provider re-syncs claude-work's settings.json automatically.
	if err := c.SaveProvider(provider.Edit{
		ID:     relayID,
		Name:   "Relay",
		APIKey: "sk-relay-updated",
		Endpoints: []provider.Endpoint{
			{API: provider.Anthropic, BaseURL: "https://relay2.example.com/anthropic"},
		},
		Models: []string{"claude-sonnet-4-6"},
	}); err != nil {
		t.Fatalf("SaveProvider update Relay: %v", err)
	}
	workSettings, _ = os.ReadFile(filepath.Join(workDir, "settings.json"))
	if !strings.Contains(string(workSettings), `"ANTHROPIC_BASE_URL": "https://relay2.example.com/anthropic"`) {
		t.Fatalf("expected edited provider synced into claude-work settings.json:\n%s", workSettings)
	}

	// 3. Applying DeepSeek to legacy claude-default syncs legacy ProviderUse without touching claude-work.
	if err := c.SetProfileProvider(profile.LegacyID(catalog.Claude), dsID, true); err != nil {
		t.Fatalf("SetProfileProvider claude-default -> DeepSeek: %v", err)
	}
	if got := c.ProviderUse()[catalog.Claude]; got != dsID {
		t.Fatalf("legacy ProviderUse[claude] = %q, want %q", got, dsID)
	}
	if v := findView("claude-work"); v.ProviderID != relayID {
		t.Fatalf("claude-work drifted after legacy toggle: %+v", v)
	}

	// 4. Incompatible protocol (Anthropic-only provider on Codex profile) is rejected.
	if err := c.SetProfileProvider(profile.LegacyID(catalog.Codex), dsID, true); err == nil {
		t.Fatalf("expected error applying Anthropic-only provider to Codex profile")
	}

	// 5. Turning off DeepSeek on legacy profile clears ProviderUse and reverts to native.
	if err := c.SetProfileProvider(profile.LegacyID(catalog.Claude), dsID, false); err != nil {
		t.Fatalf("SetProfileProvider claude-default off: %v", err)
	}
	if got := c.ProviderUse()[catalog.Claude]; got != "" {
		t.Fatalf("expected legacy ProviderUse[claude] cleared, got %q", got)
	}

	// 6. Changing provider or switching back to native is still allowed when referenced by a thread.
	c.SetThreads([]model.Thread{{
		ID:        10,
		ServerID:  "sess-lock",
		Agent:     catalog.Claude,
		ProfileID: "claude-work",
		Title:     "Referenced thread",
	}})
	if err := c.SetProfileProvider("claude-work", dsID, true); err != nil {
		t.Fatalf("expected SetProfileProvider switch to succeed on referenced profile claude-work: %v", err)
	}
	if v := findView("claude-work"); v.AuthMode != profile.AuthProvider || v.ProviderID != dsID {
		t.Fatalf("referenced profile claude-work = %+v, want AuthProvider/%s", v, dsID)
	}
	workSettings, err = os.ReadFile(filepath.Join(workDir, "settings.json"))
	if err != nil || !strings.Contains(string(workSettings), `"ANTHROPIC_BASE_URL": "https://api.deepseek.com/anthropic"`) {
		t.Fatalf("expected DeepSeek URL synced into claude-work settings.json: err=%v\n%s", err, workSettings)
	}
	if err := c.SetProfileProvider("claude-work", dsID, false); err != nil {
		t.Fatalf("expected SetProfileProvider off to succeed on referenced profile claude-work: %v", err)
	}
	if v := findView("claude-work"); v.AuthMode != profile.AuthNative || v.ProviderID != "" {
		t.Fatalf("referenced profile claude-work = %+v, want AuthNative", v)
	}
}
