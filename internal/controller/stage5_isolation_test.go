package controller

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"miya/internal/agent/catalog"
	"miya/internal/agent/login"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	threadlist "miya/internal/chat/history"
	"miya/internal/chat/model"
)

func fakeAgyPath(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestStage5AntigravityProfileValidationAndForcedFileStorage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", fakeAgyPath(t))
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_SERVICE", "0")

	c := NewLocalWindowController()
	t.Cleanup(c.Cancel)

	// 1. Non-legacy Antigravity profile without ConfigDir auto-generates an isolated directory under StoreDir.
	autoView, err := c.SaveProfile(profile.Edit{
		ID:       "agy-auto-dir",
		Agent:    catalog.Antigravity,
		Name:     "Agy Auto Dir",
		AuthMode: profile.AuthNative,
	})
	if err != nil {
		t.Fatalf("SaveProfile(agy-auto-dir): %v", err)
	}
	wantAutoDir, err := profile.DefaultHomeDir("agy-auto-dir")
	if err != nil {
		t.Fatalf("DefaultHomeDir: %v", err)
	}
	if autoView.ConfigDir != wantAutoDir {
		t.Fatalf("expected auto-generated ConfigDir %q, got %q", wantAutoDir, autoView.ConfigDir)
	}
	stAuto := c.antigravityStateForProfile("agy-auto-dir")
	if stAuto.Problem != "" {
		t.Fatalf("unexpected problem on agy-auto-dir: %q", stAuto.Problem)
	}
	if got := profile.EnvValue(stAuto.Env, "ANTIGRAVITY_GEMINI_DIR"); got != wantAutoDir {
		t.Fatalf("expected ANTIGRAVITY_GEMINI_DIR=%q, got %q", wantAutoDir, got)
	}
	if got := profile.EnvValue(stAuto.Env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE"); got != "1" {
		t.Fatalf("expected AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 on auto-dir profile, got %q", got)
	}

	// 2. Non-legacy Antigravity profile with isolated ConfigDir succeeds and forces file token storage.
	isoDir := realTempDir(t)
	if _, err := c.SaveProfile(profile.Edit{
		ID:        "agy-work",
		Agent:     catalog.Antigravity,
		Name:      "Agy Work",
		AuthMode:  profile.AuthNative,
		ConfigDir: isoDir,
	}); err != nil {
		t.Fatalf("SaveProfile(agy-work): %v", err)
	}

	stWork := c.antigravityStateForProfile("agy-work")
	if stWork.Problem != "" {
		t.Fatalf("unexpected problem on agy-work: %q", stWork.Problem)
	}
	if got := profile.EnvValue(stWork.Env, "ANTIGRAVITY_GEMINI_DIR"); got != isoDir {
		t.Fatalf("expected ANTIGRAVITY_GEMINI_DIR=%q, got %q (env=%v)", isoDir, got, stWork.Env)
	}
	if got := profile.EnvValue(stWork.Env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE"); got != "1" {
		t.Fatalf("expected AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 on non-legacy profile, got %q (env=%v)", got, stWork.Env)
	}

	// 3. Legacy Antigravity profile keeps backward compatibility (does not force file-only storage).
	stLegacy := c.antigravityStateForProfile(profile.LegacyID(catalog.Antigravity))
	if got := profile.EnvValue(stLegacy.Env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE"); got != "" {
		t.Fatalf("legacy Antigravity profile should not force AGY_CLI_FORCE_FILE_TOKEN_STORAGE, got %q", got)
	}
}

func TestStage5ProfileAwareLoginManagerAndAccountChecks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_SERVICE", "0")

	c := NewLocalWindowController()
	t.Cleanup(c.Cancel)

	fakeBin := filepath.Join(realTempDir(t), "fake-agy")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	dirSignedIn := realTempDir(t)
	dirSignedOut := realTempDir(t)

	tok := filepath.Join(dirSignedIn, "antigravity-cli", "antigravity-oauth-token")
	if err := os.MkdirAll(filepath.Dir(tok), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tok, []byte("token-profile-a"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Disable legacy antigravity-default so checks strictly prove non-legacy isolation.
	if err := c.SetProfileEnabled(profile.LegacyID(catalog.Antigravity), false); err != nil {
		t.Fatalf("disable legacy antigravity: %v", err)
	}
	cmdA := fakeBin
	if _, err := c.SaveProfile(profile.Edit{
		ID:        "agy-a",
		Agent:     catalog.Antigravity,
		Name:      "Agy A",
		AuthMode:  profile.AuthNative,
		ConfigDir: dirSignedIn,
		Command:   &cmdA,
	}); err != nil {
		t.Fatalf("SaveProfile(agy-a): %v", err)
	}
	cmdB := fakeBin
	if _, err := c.SaveProfile(profile.Edit{
		ID:        "agy-b",
		Agent:     catalog.Antigravity,
		Name:      "Agy B",
		AuthMode:  profile.AuthNative,
		ConfigDir: dirSignedOut,
		Command:   &cmdB,
	}); err != nil {
		t.Fatalf("SaveProfile(agy-b): %v", err)
	}

	target := c.AccountLoginTarget()

	// 1. Login check for agy-a reports LoggedIn=true with ProfileID=agy-a.
	stA, err := target(login.Request{Action: "check", Agent: catalog.Antigravity, ProfileID: "agy-a"})
	if err != nil {
		t.Fatalf("check agy-a: %v", err)
	}
	if stA.ProfileID != "agy-a" || stA.Identity == nil || !stA.Identity.LoggedIn {
		t.Fatalf("expected agy-a LoggedIn=true, got %+v", stA)
	}

	// 2. Login check for agy-b reports LoggedIn=false with ProfileID=agy-b (never falls back to agy-a or host keychain).
	stB, err := target(login.Request{Action: "check", Agent: catalog.Antigravity, ProfileID: "agy-b"})
	if err != nil {
		t.Fatalf("check agy-b: %v", err)
	}
	if stB.ProfileID != "agy-b" || stB.Identity == nil || stB.Identity.LoggedIn {
		t.Fatalf("expected agy-b LoggedIn=false, got %+v", stB)
	}

	// 3. agentAccountCheck marks Antigravity available because agy-a is signed in.
	if check := c.agentAccountCheck(catalog.Antigravity); !check(context.Background()) {
		t.Fatalf("expected Antigravity agentAccountCheck=true when agy-a is signed in")
	}

	// Disable agy-a leaving only signed-out agy-b -> must report false.
	if err := c.SetProfileEnabled("agy-a", false); err != nil {
		t.Fatalf("disable agy-a: %v", err)
	}
	if check := c.agentAccountCheck(catalog.Antigravity); check(context.Background()) {
		t.Fatalf("expected Antigravity agentAccountCheck=false when only signed-out agy-b is enabled")
	}

	// 4. Provider-backed Claude profile explicitly rejects native sign-in, yet makes Claude account check available.
	if err := c.SaveProvider(provider.Edit{
		Name:   "Relay Claude",
		APIKey: "sk-ant-stage5",
		Endpoints: []provider.Endpoint{{
			API:     provider.Anthropic,
			BaseURL: "https://relay.example.com/anthropic",
		}},
		Models: []string{"claude-sonnet-4-6"},
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	provID := c.ProviderViews()[0].ID
	if _, err := c.SaveProfile(profile.Edit{
		ID:         "claude-relay",
		Agent:      catalog.Claude,
		Name:       "Claude Relay",
		AuthMode:   profile.AuthProvider,
		ProviderID: provID,
	}); err != nil {
		t.Fatalf("SaveProfile(claude-relay): %v", err)
	}
	if _, err := target(login.Request{Action: "check", Agent: "claude", ProfileID: "claude-relay"}); err == nil || !strings.Contains(err.Error(), "model provider") {
		t.Fatalf("expected provider-backed profile to reject native sign-in explicitly, got err=%v", err)
	}
	if check := c.agentAccountCheck(catalog.Claude); !check(context.Background()) {
		t.Fatalf("expected Claude agentAccountCheck=true when active provider-backed profile exists")
	}
}

func TestStage5AntigravityProviderWritesSettingsAndEnv(t *testing.T) {
	t.Setenv("HOME", realTempDir(t))
	t.Setenv("PATH", fakeAgyPath(t))
	t.Setenv("MIYA_ISOLATED_DIR", realTempDir(t))
	t.Setenv("MIYA_SERVICE", "0")

	c := NewLocalWindowController()
	t.Cleanup(c.Cancel)

	if err := c.SaveProvider(provider.Edit{
		Name:   "agym",
		APIKey: "sk-agym-key",
		Endpoints: []provider.Endpoint{{
			API:     provider.Gemini,
			BaseURL: "https://agym.example.com/v1beta",
		}},
		Models: []string{"gemini-2.5-pro"},
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	provID := c.ProviderViews()[0].ID

	// Relative ConfigDir (like "agy1") resolves safely under profile.StoreDir().
	if _, err := c.SaveProfile(profile.Edit{
		ID:         "agy-custom",
		Agent:      catalog.Antigravity,
		Name:       "agy1",
		AuthMode:   profile.AuthProvider,
		ProviderID: provID,
		ConfigDir:  "agy1",
	}); err != nil {
		t.Fatalf("SaveProfile(agy-custom): %v", err)
	}

	st := c.antigravityStateForProfile("agy-custom")
	if st.Problem != "" {
		t.Fatalf("unexpected problem: %q", st.Problem)
	}
	if !strings.HasPrefix(st.ConfigDir, profile.StoreDir()) {
		t.Fatalf("expected relative ConfigDir resolved under StoreDir %q, got %q", profile.StoreDir(), st.ConfigDir)
	}
	if got := profile.EnvValue(st.Env, "GEMINI_API_KEY"); got != "sk-agym-key" {
		t.Fatalf("expected GEMINI_API_KEY=sk-agym-key, got %q", got)
	}
	if got := profile.EnvValue(st.Env, "GOOGLE_GEMINI_BASE_URL"); got != "https://agym.example.com" {
		t.Fatalf("expected GOOGLE_GEMINI_BASE_URL=https://agym.example.com, got %q", got)
	}

	settingsPath := filepath.Join(st.ConfigDir, "antigravity-cli", "settings.json")
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("expected settings.json written to %s: %v", settingsPath, err)
	}
	if !strings.Contains(string(data), `"modelProvider": "gemini"`) || !strings.Contains(string(data), `"gemini-api://gemini-2.5-pro"`) {
		t.Fatalf("unexpected antigravity settings.json:\n%s", data)
	}

	// Switching back to native sign-in clears modelProvider from settings.json.
	if _, err := c.SaveProfile(profile.Edit{
		ID:        "agy-custom",
		Agent:     catalog.Antigravity,
		Name:      "agy1",
		AuthMode:  profile.AuthNative,
		ConfigDir: "agy1",
	}); err != nil {
		t.Fatalf("SaveProfile(agy-custom native): %v", err)
	}
	data, err = os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"modelProvider"`) {
		t.Fatalf("expected modelProvider cleared after switching to native:\n%s", data)
	}
}

func TestRepairCachedThreadProfilesAntigravity(t *testing.T) {
	home := realTempDir(t)
	isolated := realTempDir(t)
	project := realTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MIYA_ISOLATED_DIR", isolated)
	t.Setenv("MIYA_SERVICE", "0")
	t.Setenv("QUICKGUI_WORKSPACE", project)

	c := NewLocalWindowController()
	t.Cleanup(c.Cancel)

	if err := c.SaveProvider(provider.Edit{
		Name:   "agym",
		APIKey: "sk-agym-key",
		Endpoints: []provider.Endpoint{{
			API:     provider.Gemini,
			BaseURL: "https://agym.example.com/v1beta",
		}},
		Models: []string{"gemini-2.5-pro"},
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	provID := c.ProviderViews()[0].ID

	if _, err := c.SaveProfile(profile.Edit{
		ID:         "antigravity-agy1",
		Agent:      catalog.Antigravity,
		Name:       "agy1",
		AuthMode:   profile.AuthProvider,
		ProviderID: provID,
		ConfigDir:  "agy1",
	}); err != nil {
		t.Fatalf("SaveProfile(antigravity-agy1): %v", err)
	}

	agy1DB := filepath.Join(profile.StoreDir(), "agy1", "antigravity-cli", "conversations", "sess-agy1.db")
	if err := os.MkdirAll(filepath.Dir(agy1DB), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agy1DB, []byte("sqlite"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyDB := filepath.Join(home, ".gemini", "antigravity-cli", "conversations", "sess-legacy.db")
	if err := os.MkdirAll(filepath.Dir(legacyDB), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyDB, []byte("sqlite"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Simulate an older cache where ProfileID was stripped by threadlist.Write.
	threadlist.Write(map[string][]model.Thread{
		project: {
			{ID: 1, ServerID: "sess-agy1", Title: "agy1 chat", Agent: catalog.Antigravity, Project: filepath.Base(project), Resumed: true},
			{ID: 2, ServerID: "sess-legacy", Title: "legacy chat", Agent: catalog.Antigravity, Project: filepath.Base(project), Resumed: true},
		},
	})

	restarted := NewLocalWindowController()
	t.Cleanup(restarted.Cancel)

	gotBySID := map[string]string{}
	for _, th := range restarted.ProjectCache[project] {
		gotBySID[th.ServerID] = th.ProfileID
	}
	if gotBySID["sess-agy1"] != "antigravity-agy1" {
		t.Fatalf("expected sess-agy1 repaired to antigravity-agy1, got %q", gotBySID["sess-agy1"])
	}
	if gotBySID["sess-legacy"] != "" {
		t.Fatalf("expected sess-legacy to remain unbound to legacy default, got %q", gotBySID["sess-legacy"])
	}

	reloaded := threadlist.Load()[project]
	if len(reloaded) != 2 {
		t.Fatalf("expected 2 persisted threads after repair, got %d", len(reloaded))
	}
	persistedBySID := map[string]string{}
	for _, th := range reloaded {
		persistedBySID[th.ServerID] = th.ProfileID
	}
	if persistedBySID["sess-agy1"] != "antigravity-agy1" {
		t.Fatalf("expected repaired ProfileID persisted to cache, got %q", persistedBySID["sess-agy1"])
	}
}
