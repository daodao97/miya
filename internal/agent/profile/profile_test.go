package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"miya/internal/agent/catalog"
	"miya/internal/agent/provider"
)

func TestValidIDAndNormalizeID(t *testing.T) {
	valid := []string{"codex-default", "claude-max", "p1", "work-2026"}
	for _, id := range valid {
		if !ValidID(id) {
			t.Fatalf("expected ValidID(%q) = true", id)
		}
	}

	invalid := []string{"", "../etc", "codex/work", "Codex_Default", "-bad", "bad-", "a..b"}
	for _, id := range invalid {
		if ValidID(id) {
			t.Fatalf("expected ValidID(%q) = false", id)
		}
	}

	if got := NormalizeID("Work Account #1"); got != "work-account-1" {
		t.Fatalf("NormalizeID = %q, want work-account-1", got)
	}
}

func TestEnvKeySuffixNoCollision(t *testing.T) {
	s1 := EnvKeySuffix("foo-bar")
	s2 := EnvKeySuffix("foo_bar")
	if s1 == s2 {
		t.Fatalf("collision between foo-bar and foo_bar: %q", s1)
	}
}

func TestValidateAndConfigConstraints(t *testing.T) {
	prov := provider.Provider{
		ID:        "p1",
		Name:      "Custom",
		APIKey:    "sk-test",
		Endpoints: []provider.Endpoint{{API: provider.Responses, BaseURL: "https://example.com/v1"}},
	}
	provCfg := provider.Config{Providers: []provider.Provider{prov}}

	// Provider profile must reference a usable compatible provider.
	badProvProf := Profile{
		ID:         "codex-api",
		Name:       "API",
		Agent:      catalog.Codex,
		Enabled:    true,
		AuthMode:   AuthProvider,
		ProviderID: "missing",
	}
	if err := Validate(badProvProf, provCfg); err == nil {
		t.Fatal("expected error for missing provider")
	}

	// Native profile cannot set providerId.
	badNativeProf := Profile{
		ID:         "codex-nat",
		Name:       "Native",
		Agent:      catalog.Codex,
		Enabled:    true,
		AuthMode:   AuthNative,
		ProviderID: "p1",
	}
	if err := Validate(badNativeProf, provCfg); err == nil {
		t.Fatal("expected error when native profile sets providerId")
	}

	// Duplicate config directories across profiles must fail validation.
	sharedDir := t.TempDir()
	cfg := Config{
		Version: CurrentVersion,
		Profiles: []Profile{
			{ID: "p-one", Name: "One", Agent: catalog.Codex, Enabled: true, AuthMode: AuthNative, ConfigDir: sharedDir},
			{ID: "p-two", Name: "Two", Agent: catalog.Codex, Enabled: true, AuthMode: AuthNative, ConfigDir: sharedDir},
		},
	}
	if err := ValidateConfig(cfg, provCfg); err == nil {
		t.Fatal("expected error when two profiles share configDir")
	}
}

func TestMigrateIdempotentAndResolveHomeDir(t *testing.T) {
	isolated := t.TempDir()
	t.Setenv("MIYA_ISOLATED_DIR", isolated)

	provCfg := provider.Config{
		Providers: []provider.Provider{
			{
				ID:        "p-codex",
				Name:      "Relay",
				APIKey:    "secret-key",
				Endpoints: []provider.Endpoint{{API: provider.Responses, BaseURL: "https://relay.example.com/v1"}},
			},
		},
		Use: map[string]string{
			catalog.Codex: "p-codex",
		},
	}

	migrated := MigrateFromLegacy(Config{}, provCfg, []LegacySeed{
		{Agent: catalog.Codex, Enabled: true, Model: "gpt-5.4", Effort: "high"},
	})
	if err := ValidateConfig(migrated, provCfg); err != nil {
		t.Fatalf("ValidateConfig failed after migration: %v", err)
	}

	codexDef, ok := migrated.DefaultFor(catalog.Codex)
	if !ok || codexDef.ID != LegacyID(catalog.Codex) {
		t.Fatalf("unexpected default for codex: %+v, ok=%v", codexDef, ok)
	}
	if codexDef.AuthMode != AuthProvider || codexDef.ProviderID != "p-codex" {
		t.Fatalf("expected migrated codex profile to keep provider p-codex, got %+v", codexDef)
	}
	if dir, err := ResolveHomeDir(codexDef); err != nil || dir != "" {
		t.Fatalf("expected legacy profile without ConfigDir to resolve to empty dir, got %q, err=%v", dir, err)
	}

	// Idempotent re-migration preserves existing profile fields.
	migrated.Profiles[0].Name = "Renamed Legacy"
	again := MigrateFromLegacy(migrated, provCfg, nil)
	found, _ := again.Find(codexDef.ID)
	if found.Name != "Renamed Legacy" {
		t.Fatalf("re-migration overwrote profile name: got %q", found.Name)
	}

	// Non-legacy profile gets an isolated directory under StoreDir().
	newProf := Profile{
		ID:       "codex-work",
		Name:     "Work",
		Agent:    catalog.Codex,
		Enabled:  true,
		AuthMode: AuthNative,
	}
	homeDir, err := ResolveHomeDir(newProf)
	if err != nil {
		t.Fatalf("ResolveHomeDir failed: %v", err)
	}
	expectedPrefix := filepath.Join(evalSymlinksBestEffort(StoreDir()), "codex-work") + string(os.PathSeparator)
	if len(homeDir) <= len(expectedPrefix) || homeDir[:len(expectedPrefix)] != expectedPrefix {
		t.Fatalf("expected homeDir under %q, got %q", expectedPrefix, homeDir)
	}

	// Views never expose raw credentials or env maps.
	views := again.Views(provCfg)
	if len(views) == 0 {
		t.Fatal("expected non-empty views")
	}

	// Save & Load roundtrip.
	cfgPath := filepath.Join(t.TempDir(), "profiles.json")
	if err := SaveTo(cfgPath, again); err != nil {
		t.Fatalf("SaveTo failed: %v", err)
	}
	loaded, err := LoadFrom(cfgPath)
	if err != nil {
		t.Fatalf("LoadFrom failed: %v", err)
	}
	if len(loaded.Profiles) != len(again.Profiles) {
		t.Fatalf("loaded profiles count = %d, want %d", len(loaded.Profiles), len(again.Profiles))
	}
}

func TestMigratePreservesInvalidProviderWithoutNativeFallback(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	provCfg := provider.Config{
		Use: map[string]string{
			catalog.Codex: "deleted-provider",
		},
	}
	migrated := MigrateFromLegacy(Config{}, provCfg, nil)
	p, ok := migrated.Find(LegacyID(catalog.Codex))
	if !ok {
		t.Fatal("missing legacy codex profile")
	}
	if p.AuthMode != AuthProvider || p.ProviderID != "deleted-provider" {
		t.Fatalf("expected invalid legacy provider binding to be preserved without falling back to native, got %+v", p)
	}
	views := migrated.Views(provCfg)
	for _, v := range views {
		if v.ID == p.ID && v.Usable {
			t.Fatalf("expected legacy profile with missing provider to be unusable: %+v", v)
		}
	}
}

func TestDefaultForNoSilentFallbackAndDirectoryCollisionChecks(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	codexNative := filepath.Join(t.TempDir(), "native-codex")
	if err := os.MkdirAll(codexNative, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", codexNative)

	// Disabled or archived explicit default must not silently fall back to another profile.
	cfg := Config{
		Version: CurrentVersion,
		Profiles: []Profile{
			{ID: "codex-a", Name: "A", Agent: catalog.Codex, Enabled: false, AuthMode: AuthNative},
			{ID: "codex-b", Name: "B", Agent: catalog.Codex, Enabled: true, AuthMode: AuthNative},
		},
		Defaults: map[string]string{catalog.Codex: "codex-a"},
	}
	if p, ok := cfg.DefaultFor(catalog.Codex); ok {
		t.Fatalf("DefaultFor must not fall back to another profile when default is disabled, got %+v", p)
	}
	if err := ValidateConfig(cfg, provider.Config{}); err == nil {
		t.Fatal("ValidateConfig must reject disabled default profile")
	}

	// Custom profile pointing at legacy CODEX_HOME must collide with legacy profile.
	colliding := Config{
		Version: CurrentVersion,
		Profiles: []Profile{
			{ID: LegacyID(catalog.Codex), Name: "Codex", Agent: catalog.Codex, Enabled: true, Legacy: true, AuthMode: AuthNative},
			{ID: "codex-work", Name: "Work", Agent: catalog.Codex, Enabled: true, AuthMode: AuthNative, ConfigDir: codexNative},
		},
	}
	if err := ValidateConfig(colliding, provider.Config{}); err == nil {
		t.Fatal("expected directory collision between legacy profile and custom profile using CODEX_HOME")
	}

	// Symlinked ancestor with non-existent leaf must still detect duplicate directory.
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	linkDir := filepath.Join(base, "link")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	symlinkCfg := Config{
		Version: CurrentVersion,
		Profiles: []Profile{
			{ID: "codex-one", Name: "One", Agent: catalog.Codex, Enabled: true, AuthMode: AuthNative, ConfigDir: filepath.Join(realDir, "future")},
			{ID: "codex-two", Name: "Two", Agent: catalog.Codex, Enabled: true, AuthMode: AuthNative, ConfigDir: filepath.Join(linkDir, "future")},
		},
	}
	if err := ValidateConfig(symlinkCfg, provider.Config{}); err == nil {
		t.Fatal("expected duplicate directory error across symlinked parent")
	}

	// Symlink escape inside StoreDir must be rejected by DefaultHomeDir.
	outside := t.TempDir()
	if err := os.MkdirAll(StoreDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(StoreDir(), "codex-escape")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := DefaultHomeDir("codex-escape"); err == nil {
		t.Fatal("expected DefaultHomeDir to reject symlink escaping StoreDir")
	}
}

func TestEnvMergeAndDirIsolation(t *testing.T) {
	merged := MergeEnv(
		[]string{"A=1", "CLAUDE_CONFIG_DIR=/old", "B=2"},
		MapToEnv(map[string]string{"B": "22", "C": "3"}),
	)
	withDir := EnvWithDir(merged, "CLAUDE_CONFIG_DIR", "/isolated/work")
	if got := EnvValue(withDir, "CLAUDE_CONFIG_DIR"); got != "/isolated/work" {
		t.Fatalf("CLAUDE_CONFIG_DIR = %q, want /isolated/work", got)
	}
	if got := EnvValue(withDir, "B"); got != "22" {
		t.Fatalf("B = %q, want 22", got)
	}
	count := 0
	for _, kv := range withDir {
		if strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected deduplicated CLAUDE_CONFIG_DIR, got %v", withDir)
	}
	stripped := WithoutEnvKeys(withDir, "A", "C")
	if EnvValue(stripped, "A") != "" || EnvValue(stripped, "C") != "" || EnvValue(stripped, "B") != "22" {
		t.Fatalf("unexpected WithoutEnvKeys result: %v", stripped)
	}
}

func TestReuseClaudeProfileValidationAndViews(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	provCfg := provider.Config{
		Providers: []provider.Provider{
			{ID: "p-anth", Name: "Anthropic", APIKey: "sk-test", Endpoints: []provider.Endpoint{{API: provider.Anthropic, BaseURL: "https://relay.example"}}},
		},
	}

	// Non-Pi profile cannot set ReuseClaudeProfileID.
	badAgent := Profile{ID: "claude-x", Name: "X", Agent: catalog.Claude, Enabled: true, AuthMode: AuthNative, ReuseClaudeProfileID: "claude-work"}
	if err := Validate(badAgent, provCfg); err == nil {
		t.Fatal("expected error for reuseClaudeProfileId on non-Pi profile")
	}

	// AuthProvider Pi profile cannot also set ReuseClaudeProfileID.
	badMode := Profile{ID: "pi-x", Name: "X", Agent: catalog.Pi, Enabled: true, AuthMode: AuthProvider, ProviderID: "p-anth", ReuseClaudeProfileID: "claude-work"}
	if err := Validate(badMode, provCfg); err == nil {
		t.Fatal("expected error for reuseClaudeProfileId with provider authMode")
	}

	// Valid config when referenced Claude profile is enabled and active.
	cfg := Config{
		Version: CurrentVersion,
		Profiles: []Profile{
			{ID: "claude-work", Name: "Work", Agent: catalog.Claude, Enabled: true, AuthMode: AuthProvider, ProviderID: "p-anth"},
			{ID: "pi-reuse", Name: "Pi Reuse", Agent: catalog.Pi, Enabled: true, AuthMode: AuthNative, ReuseClaudeProfileID: "claude-work"},
		},
	}
	if err := ValidateConfig(cfg, provCfg); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}
	views := cfg.Views(provCfg)
	if len(views) != 2 || !views[1].Usable || views[1].ReuseClaudeProfileID != "claude-work" {
		t.Fatalf("unexpected views: %+v", views)
	}

	// Disabling referenced Claude profile fails validation and marks Pi view unusable.
	cfg.Profiles[0].Enabled = false
	if err := ValidateConfig(cfg, provCfg); err == nil {
		t.Fatal("expected ValidateConfig to reject disabled referenced Claude profile")
	}
	views = cfg.Views(provCfg)
	if views[1].Usable || !strings.Contains(views[1].Reason, "disabled") {
		t.Fatalf("expected unusable Pi view with disabled reason, got %+v", views[1])
	}

	// Archiving referenced Claude profile also fails validation.
	cfg.Profiles[0].Enabled = true
	cfg.Profiles[0].Archived = true
	if err := ValidateConfig(cfg, provCfg); err == nil {
		t.Fatal("expected ValidateConfig to reject archived referenced Claude profile")
	}
	views = cfg.Views(provCfg)
	if views[1].Usable || !strings.Contains(views[1].Reason, "archived") {
		t.Fatalf("expected unusable Pi view with archived reason, got %+v", views[1])
	}
}
