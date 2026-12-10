package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"miya/internal/agent/catalog"
	"miya/internal/fsutil"
)

const (
	codexManagedLineTag = "# miya-managed"
	codexBlockBegin     = "# BEGIN MIYA PROVIDER"
	codexBlockEnd       = "# END MIYA PROVIDER"
)

// SyncHomeSettings writes (when target != nil) or clears (when target == nil)
// Miya-managed provider settings inside a profile's agent home directory while
// preserving unrelated user configuration.
//
// Target files:
//   - Claude Code: <homeDir>/settings.json ("env" block)
//   - Codex:       <homeDir>/config.toml (root model_provider/model + [model_providers.miya-*])
//   - Pi:          <homeDir>/models.json ("providers.miya-*") and <homeDir>/settings.json (defaultProvider/defaultModel)
//   - Antigravity: <homeDir>/antigravity-cli/settings.json ("modelProvider": "gemini" + customModelsConfig)
func SyncHomeSettings(agentID, homeDir string, target *Target) error {
	dir := strings.TrimSpace(homeDir)
	if dir == "" {
		return fmt.Errorf("agent home directory is required for %s", agentID)
	}
	switch catalog.Normalize(agentID) {
	case catalog.Claude:
		return syncClaudeHomeSettings(dir, target)
	case catalog.Codex:
		return syncCodexHomeSettings(dir, target)
	case catalog.Pi:
		return syncPiHomeSettings(dir, target)
	case catalog.Antigravity:
		return syncAntigravityHomeSettings(dir, target)
	default:
		return nil
	}
}

func readJSONObject(path string) (map[string]any, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, false, nil
		}
		return nil, false, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return map[string]any{}, true, nil
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, true, fmt.Errorf("parse %s: %w", path, err)
	}
	if obj == nil {
		obj = map[string]any{}
	}
	return obj, true, nil
}

func writeJSONObject(path string, obj map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fsutil.WritePrivateFileIfChanged(path, data)
}

var claudeModelEnvKeys = []string{
	"ANTHROPIC_MODEL",
	"ANTHROPIC_DEFAULT_OPUS_MODEL",
	"ANTHROPIC_DEFAULT_SONNET_MODEL",
	"ANTHROPIC_DEFAULT_HAIKU_MODEL",
}

func syncClaudeHomeSettings(homeDir string, target *Target) error {
	path := filepath.Join(homeDir, "settings.json")
	obj, exists, err := readJSONObject(path)
	if err != nil {
		return err
	}
	if target == nil && !exists {
		return nil
	}
	var envMap map[string]any
	if raw, ok := obj["env"]; ok && raw != nil {
		m, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: env field is not a JSON object", path)
		}
		envMap = maps.Clone(m)
	}
	if target != nil {
		if envMap == nil {
			envMap = map[string]any{}
		}
		for _, k := range claudeModelEnvKeys {
			delete(envMap, k)
		}
		maps.Copy(envMap, claudeEnv(*target))
		obj["env"] = envMap
		return writeJSONObject(path, obj)
	}
	if envMap == nil {
		return nil
	}
	for _, k := range []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY"} {
		delete(envMap, k)
	}
	for _, k := range claudeModelEnvKeys {
		delete(envMap, k)
	}
	for _, k := range claudeCloudSwitches {
		if v, ok := envMap[k].(string); ok && v == "" {
			delete(envMap, k)
		}
	}
	if len(envMap) == 0 {
		delete(obj, "env")
	} else {
		obj["env"] = envMap
	}
	return writeJSONObject(path, obj)
}

func syncCodexHomeSettings(homeDir string, target *Target) error {
	path := filepath.Join(homeDir, "config.toml")
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if target == nil && os.IsNotExist(err) {
		return nil
	}

	cleaned := stripCodexManagedConfig(string(raw))
	if target == nil {
		return writeTextPrivate(path, cleaned)
	}

	rootLines, restLines := splitTOMLRootAndSections(cleaned)
	// Avoid duplicate root keys when the user previously set model_provider or model.
	filteredRoot := make([]string, 0, len(rootLines))
	wantModel := target.Model()
	for _, line := range rootLines {
		key := tomlAssignmentKey(line)
		if key == "model_provider" {
			continue
		}
		if wantModel != "" && key == "model" {
			continue
		}
		filteredRoot = append(filteredRoot, line)
	}

	managedRoot := []string{
		fmt.Sprintf("model_provider = %s %s", tomlString(CodexProviderID(target.Provider)), codexManagedLineTag),
	}
	if wantModel != "" {
		managedRoot = append(managedRoot, fmt.Sprintf("model = %s %s", tomlString(wantModel), codexManagedLineTag))
	}

	var b strings.Builder
	for _, line := range managedRoot {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	for _, line := range filteredRoot {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	restText := strings.TrimLeft(strings.Join(restLines, "\n"), "\n")
	if restText != "" {
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n\n") {
			b.WriteByte('\n')
		}
		b.WriteString(strings.TrimRight(restText, "\n"))
		b.WriteByte('\n')
	}
	if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n\n") {
		b.WriteByte('\n')
	}
	b.WriteString(codexBlockBegin)
	b.WriteByte('\n')
	b.WriteString(fmt.Sprintf("[model_providers.%s]\n", CodexProviderID(target.Provider)))
	b.WriteString(fmt.Sprintf("name = %s\n", tomlString(target.Name)))
	b.WriteString(fmt.Sprintf("base_url = %s\n", tomlString(target.BaseURL)))
	b.WriteString("wire_api = \"responses\"\n")
	b.WriteString(fmt.Sprintf("env_key = %s\n", tomlString(codexKeyVar(target.Provider))))
	b.WriteString("requires_openai_auth = false\n")
	b.WriteString(codexBlockEnd)
	b.WriteByte('\n')

	return writeTextPrivate(path, b.String())
}

func writeTextPrivate(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return fsutil.WritePrivateFileIfChanged(path, []byte(text))
}

func stripCodexManagedConfig(content string) string {
	if content == "" {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var out []string
	inBlock := false
	inRoot := true
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == codexBlockBegin {
			inBlock = true
			continue
		}
		if inBlock {
			if trimmed == codexBlockEnd {
				inBlock = false
			}
			continue
		}
		if strings.HasPrefix(trimmed, "[") && !strings.HasPrefix(trimmed, "[[") {
			inRoot = false
		}
		if inRoot && strings.HasSuffix(trimmed, codexManagedLineTag) {
			continue
		}
		out = append(out, line)
	}
	result := strings.TrimSpace(strings.Join(out, "\n"))
	if result == "" {
		return ""
	}
	return result + "\n"
}

func splitTOMLRootAndSections(content string) (rootLines []string, restLines []string) {
	if strings.TrimSpace(content) == "" {
		return nil, nil
	}
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			return trimTrailingBlankLines(lines[:i]), lines[i:]
		}
	}
	return trimTrailingBlankLines(lines), nil
}

func trimTrailingBlankLines(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func tomlAssignmentKey(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return ""
	}
	k, _, ok := strings.Cut(trimmed, "=")
	if !ok {
		return ""
	}
	return strings.TrimSpace(k)
}

func syncPiHomeSettings(homeDir string, target *Target) error {
	modelsPath := filepath.Join(homeDir, "models.json")
	settingsPath := filepath.Join(homeDir, "settings.json")

	// 1. Update models.json
	modelsObj, modelsExists, err := readJSONObject(modelsPath)
	if err != nil {
		return err
	}
	if target != nil || modelsExists {
		var providersMap map[string]any
		if raw, ok := modelsObj["providers"]; ok && raw != nil {
			m, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("%s: providers field is not a JSON object", modelsPath)
			}
			providersMap = maps.Clone(m)
		}
		if target != nil {
			if providersMap == nil {
				providersMap = map[string]any{}
			}
			for k := range providersMap {
				if strings.HasPrefix(k, "miya-") {
					delete(providersMap, k)
				}
			}
			modelsList := make([]map[string]any, 0, len(target.Models))
			for _, id := range target.Models {
				modelsList = append(modelsList, map[string]any{
					"id":            id,
					"name":          id,
					"reasoning":     true,
					"input":         []string{"text", "image"},
					"cost":          map[string]any{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0},
					"contextWindow": 200000,
					"maxTokens":     32000,
				})
			}
			entry := map[string]any{
				"baseUrl": target.BaseURL,
				"api":     PiAPI(target.API),
				"apiKey":  target.APIKey,
				"models":  modelsList,
			}
			if target.API == Anthropic {
				entry["authHeader"] = true
			}
			providersMap["miya-"+target.ID] = entry
			modelsObj["providers"] = providersMap
			if err := writeJSONObject(modelsPath, modelsObj); err != nil {
				return err
			}
		} else if providersMap != nil {
			changed := false
			for k := range providersMap {
				if strings.HasPrefix(k, "miya-") {
					delete(providersMap, k)
					changed = true
				}
			}
			if changed {
				if len(providersMap) == 0 {
					delete(modelsObj, "providers")
				} else {
					modelsObj["providers"] = providersMap
				}
				if err := writeJSONObject(modelsPath, modelsObj); err != nil {
					return err
				}
			}
		}
	}

	// 2. Update settings.json (defaultProvider / defaultModel)
	settingsObj, settingsExists, err := readJSONObject(settingsPath)
	if err != nil {
		return err
	}
	if target != nil {
		settingsObj["defaultProvider"] = "miya-" + target.ID
		if m := target.Model(); m != "" {
			settingsObj["defaultModel"] = m
		} else {
			delete(settingsObj, "defaultModel")
		}
		return writeJSONObject(settingsPath, settingsObj)
	}
	if !settingsExists {
		return nil
	}
	if dp, ok := settingsObj["defaultProvider"].(string); ok && strings.HasPrefix(dp, "miya-") {
		delete(settingsObj, "defaultProvider")
		delete(settingsObj, "defaultModel")
		return writeJSONObject(settingsPath, settingsObj)
	}
	return nil
}

func syncAntigravityHomeSettings(homeDir string, target *Target) error {
	path := filepath.Join(homeDir, "antigravity-cli", "settings.json")
	obj, exists, err := readJSONObject(path)
	if err != nil {
		return err
	}
	if target == nil && !exists {
		return nil
	}

	var cfgMap map[string]any
	var customModels map[string]any
	if rawCfg, ok := obj["customModelsConfig"]; ok && rawCfg != nil {
		m, ok := rawCfg.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: customModelsConfig field is not a JSON object", path)
		}
		cfgMap = maps.Clone(m)
		if rawModels, ok := cfgMap["customModels"]; ok && rawModels != nil {
			mm, ok := rawModels.(map[string]any)
			if !ok {
				return fmt.Errorf("%s: customModelsConfig.customModels field is not a JSON object", path)
			}
			customModels = maps.Clone(mm)
		}
	}

	if target != nil {
		obj["modelProvider"] = "gemini"
		if customModels != nil {
			for k := range customModels {
				if strings.HasPrefix(k, "miya-") {
					delete(customModels, k)
				}
			}
		}
		if len(target.Models) > 0 {
			if cfgMap == nil {
				cfgMap = map[string]any{}
			}
			if customModels == nil {
				customModels = map[string]any{}
			}
			for i, m := range target.Models {
				customModels[fmt.Sprintf("miya-%s-%d", target.ID, i)] = map[string]any{
					"modelName": "gemini-api://" + m,
					"label":     m,
				}
			}
			cfgMap["customModels"] = customModels
			obj["customModelsConfig"] = cfgMap
		} else if cfgMap != nil {
			if len(customModels) == 0 {
				delete(cfgMap, "customModels")
			} else {
				cfgMap["customModels"] = customModels
			}
			if len(cfgMap) == 0 {
				delete(obj, "customModelsConfig")
			} else {
				obj["customModelsConfig"] = cfgMap
			}
		}
		return writeJSONObject(path, obj)
	}

	changed := false
	if mp, ok := obj["modelProvider"].(string); ok && mp == "gemini" {
		delete(obj, "modelProvider")
		changed = true
	}
	if customModels != nil {
		for k := range customModels {
			if strings.HasPrefix(k, "miya-") {
				delete(customModels, k)
				changed = true
			}
		}
		if changed {
			if len(customModels) == 0 {
				delete(cfgMap, "customModels")
			} else {
				cfgMap["customModels"] = customModels
			}
			if len(cfgMap) == 0 {
				delete(obj, "customModelsConfig")
			} else {
				obj["customModelsConfig"] = cfgMap
			}
		}
	}
	if !changed {
		return nil
	}
	return writeJSONObject(path, obj)
}
