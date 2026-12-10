package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"miya/internal/agent/catalog"
)

func TestSyncHomeSettingsClaudePreservesUserKeysAndClearsOnUnbind(t *testing.T) {
	home := t.TempDir()
	settingsPath := filepath.Join(home, "settings.json")
	initial := `{
  "permissions": {"allow": ["Read"]},
  "env": {
    "CUSTOM_KEEP": "yes",
    "CLAUDE_CODE_USE_BEDROCK": "1"
  }
}`
	if err := os.WriteFile(settingsPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	target := Target{
		Provider: Provider{
			ID:     "p-ds",
			Name:   "DeepSeek",
			APIKey: "sk-ds-secret",
			Models: []string{"deepseek-v4-pro"},
		},
		API:     Anthropic,
		BaseURL: "https://api.deepseek.com/anthropic",
	}
	if err := SyncHomeSettings(catalog.Claude, home, &target); err != nil {
		t.Fatalf("SyncHomeSettings bind: %v", err)
	}

	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal settings.json: %v", err)
	}
	if obj["permissions"] == nil {
		t.Fatalf("lost unrelated permissions field: %s", raw)
	}
	env := obj["env"].(map[string]any)
	if env["CUSTOM_KEEP"] != "yes" {
		t.Fatalf("lost CUSTOM_KEEP: %+v", env)
	}
	if env["ANTHROPIC_BASE_URL"] != "https://api.deepseek.com/anthropic" || env["ANTHROPIC_AUTH_TOKEN"] != "sk-ds-secret" {
		t.Fatalf("missing provider env: %+v", env)
	}
	if env["ANTHROPIC_MODEL"] != "deepseek-v4-pro" {
		t.Fatalf("expected ANTHROPIC_MODEL=deepseek-v4-pro, got %v", env["ANTHROPIC_MODEL"])
	}

	// Unbind must remove Miya provider keys while preserving user settings.
	if err := SyncHomeSettings(catalog.Claude, home, nil); err != nil {
		t.Fatalf("SyncHomeSettings unbind: %v", err)
	}
	raw, err = os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	obj = nil
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	env = obj["env"].(map[string]any)
	if env["CUSTOM_KEEP"] != "yes" {
		t.Fatalf("CUSTOM_KEEP lost after unbind: %+v", env)
	}
	for _, k := range []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_MODEL"} {
		if _, exists := env[k]; exists {
			t.Fatalf("expected %s cleared after unbind, got %+v", k, env)
		}
	}
}

func TestSyncHomeSettingsCodexPreservesTablesAndClearsOnUnbind(t *testing.T) {
	home := t.TempDir()
	cfgPath := filepath.Join(home, "config.toml")
	initial := `approval_policy = "on-request"

[projects."/tmp/demo"]
trust_level = "trusted"
`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	target := Target{
		Provider: Provider{
			ID:     "p-oa",
			Name:   "Relay OpenAI",
			APIKey: "sk-oa-secret",
			Models: []string{"gpt-5.4"},
		},
		API:     Responses,
		BaseURL: "https://relay.example/v1",
	}
	if err := SyncHomeSettings(catalog.Codex, home, &target); err != nil {
		t.Fatalf("SyncHomeSettings codex bind: %v", err)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		`model_provider = "miya-p-oa"`,
		`model = "gpt-5.4"`,
		`approval_policy = "on-request"`,
		`[projects."/tmp/demo"]`,
		`[model_providers.miya-p-oa]`,
		`base_url = "https://relay.example/v1"`,
		`wire_api = "responses"`,
		`requires_openai_auth = false`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("codex config.toml missing %q:\n%s", want, text)
		}
	}
	// Root keys must come before any [table] header.
	if strings.Index(text, `model_provider = `) > strings.Index(text, `[projects.`) {
		t.Fatalf("model_provider must be in root table before sections:\n%s", text)
	}

	// Unbind cleans managed lines and block while keeping user config intact.
	if err := SyncHomeSettings(catalog.Codex, home, nil); err != nil {
		t.Fatalf("SyncHomeSettings codex unbind: %v", err)
	}
	raw, err = os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	text = string(raw)
	if strings.Contains(text, "miya-p-oa") || strings.Contains(text, codexBlockBegin) {
		t.Fatalf("expected managed Codex config removed:\n%s", text)
	}
	if !strings.Contains(text, `approval_policy = "on-request"`) || !strings.Contains(text, `[projects."/tmp/demo"]`) {
		t.Fatalf("lost user Codex config after unbind:\n%s", text)
	}
}

func TestSyncHomeSettingsPiModelsAndSettings(t *testing.T) {
	home := t.TempDir()
	modelsPath := filepath.Join(home, "models.json")
	settingsPath := filepath.Join(home, "settings.json")
	if err := os.WriteFile(modelsPath, []byte(`{"providers":{"ollama":{"baseUrl":"http://localhost:11434/v1"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	target := Target{
		Provider: Provider{
			ID:     "p-ds",
			Name:   "DeepSeek",
			APIKey: "sk-ds-secret",
			Models: []string{"deepseek-flash", "deepseek-v4-pro"},
		},
		API:     Anthropic,
		BaseURL: "https://api.deepseek.com/anthropic",
	}
	if err := SyncHomeSettings(catalog.Pi, home, &target); err != nil {
		t.Fatalf("SyncHomeSettings pi bind: %v", err)
	}

	rawModels, err := os.ReadFile(modelsPath)
	if err != nil {
		t.Fatal(err)
	}
	var modelsObj map[string]any
	if err := json.Unmarshal(rawModels, &modelsObj); err != nil {
		t.Fatal(err)
	}
	provs := modelsObj["providers"].(map[string]any)
	if provs["ollama"] == nil {
		t.Fatalf("lost user provider ollama: %s", rawModels)
	}
	miyaProv := provs["miya-p-ds"].(map[string]any)
	if miyaProv["baseUrl"] != "https://api.deepseek.com/anthropic" || miyaProv["api"] != "anthropic-messages" || miyaProv["authHeader"] != true {
		t.Fatalf("unexpected pi provider entry: %+v", miyaProv)
	}

	rawSettings, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var settingsObj map[string]any
	if err := json.Unmarshal(rawSettings, &settingsObj); err != nil {
		t.Fatal(err)
	}
	if settingsObj["theme"] != "dark" || settingsObj["defaultProvider"] != "miya-p-ds" || settingsObj["defaultModel"] != "deepseek-flash" {
		t.Fatalf("unexpected pi settings.json: %+v", settingsObj)
	}

	// Unbind removes miya-* provider and defaultProvider/defaultModel while preserving user entries.
	if err := SyncHomeSettings(catalog.Pi, home, nil); err != nil {
		t.Fatalf("SyncHomeSettings pi unbind: %v", err)
	}
	rawModels, _ = os.ReadFile(modelsPath)
	modelsObj = nil
	_ = json.Unmarshal(rawModels, &modelsObj)
	provs = modelsObj["providers"].(map[string]any)
	if provs["ollama"] == nil || provs["miya-p-ds"] != nil {
		t.Fatalf("unexpected models.json after unbind: %s", rawModels)
	}
	rawSettings, _ = os.ReadFile(settingsPath)
	settingsObj = nil
	_ = json.Unmarshal(rawSettings, &settingsObj)
	if settingsObj["theme"] != "dark" || settingsObj["defaultProvider"] != nil || settingsObj["defaultModel"] != nil {
		t.Fatalf("unexpected settings.json after unbind: %s", rawSettings)
	}
}

func TestSyncHomeSettingsPiGeminiProtocol(t *testing.T) {
	home := t.TempDir()
	target := Target{
		Provider: Provider{
			ID:     "p-gem",
			Name:   "Gemini Relay",
			APIKey: "sk-gem-secret",
			Models: []string{"gemini-2.5-pro"},
		},
		API:     Gemini,
		BaseURL: "https://generativelanguage.googleapis.com/v1beta",
	}
	if err := SyncHomeSettings(catalog.Pi, home, &target); err != nil {
		t.Fatalf("SyncHomeSettings pi gemini: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(home, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	entry := obj["providers"].(map[string]any)["miya-p-gem"].(map[string]any)
	if entry["api"] != "google-generative-ai" {
		t.Fatalf("expected google-generative-ai, got %+v", entry)
	}
	if _, hasAuthHeader := entry["authHeader"]; hasAuthHeader {
		t.Fatalf("gemini provider should not set authHeader: %+v", entry)
	}
}

func TestSyncHomeSettingsAntigravityGemini(t *testing.T) {
	home := t.TempDir()
	settingsPath := filepath.Join(home, "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, []byte(`{
  "trustedWorkspaces": ["/tmp/work"],
  "customModelsConfig": {
    "customModels": {
      "user-model": {
        "modelName": "gemini-api://user-custom",
        "label": "User Custom"
      }
    }
  }
}`), 0o600); err != nil {
		t.Fatal(err)
	}

	target := Target{
		Provider: Provider{
			ID:     "p-agym",
			Name:   "agym",
			APIKey: "sk-agym-secret",
			Models: []string{"gemini-2.5-pro"},
		},
		Endpoint: Endpoint{
			API:     Gemini,
			BaseURL: "https://relay.example.com/v1beta",
		},
	}
	if err := SyncHomeSettings(catalog.Antigravity, home, &target); err != nil {
		t.Fatalf("SyncHomeSettings antigravity bind: %v", err)
	}

	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["modelProvider"] != "gemini" {
		t.Fatalf("expected modelProvider=gemini, got %+v", obj)
	}
	if _, ok := obj["trustedWorkspaces"]; !ok {
		t.Fatalf("lost user trustedWorkspaces: %s", raw)
	}
	models := obj["customModelsConfig"].(map[string]any)["customModels"].(map[string]any)
	if models["user-model"] == nil {
		t.Fatalf("lost user custom model: %s", raw)
	}
	miyaModel := models["miya-p-agym-0"].(map[string]any)
	if miyaModel["modelName"] != "gemini-api://gemini-2.5-pro" || miyaModel["label"] != "gemini-2.5-pro" {
		t.Fatalf("unexpected miya custom model: %+v", miyaModel)
	}

	if env := AntigravityEnv(target); len(env) != 2 || env[0] != "GEMINI_API_KEY=sk-agym-secret" || env[1] != "GOOGLE_GEMINI_BASE_URL=https://relay.example.com" {
		t.Fatalf("unexpected AntigravityEnv: %v", env)
	}

	// Unbind removes modelProvider and miya-* custom models while preserving user entries.
	if err := SyncHomeSettings(catalog.Antigravity, home, nil); err != nil {
		t.Fatalf("SyncHomeSettings antigravity unbind: %v", err)
	}
	raw, _ = os.ReadFile(settingsPath)
	obj = nil
	_ = json.Unmarshal(raw, &obj)
	if obj["modelProvider"] != nil {
		t.Fatalf("expected modelProvider removed on unbind: %s", raw)
	}
	models = obj["customModelsConfig"].(map[string]any)["customModels"].(map[string]any)
	if models["user-model"] == nil || models["miya-p-agym-0"] != nil {
		t.Fatalf("unexpected customModels after unbind: %s", raw)
	}
}
