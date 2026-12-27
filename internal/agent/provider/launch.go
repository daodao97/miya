package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"miya/internal/agent/catalog"
	"miya/internal/fsutil"
)

var launchProfileIDPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)

// Launch is what a process gets appended, after the user's launch command,
// to reach a provider.
type Launch struct {
	Args []string
	Env  []string
}

// claudeCloudSwitches send Claude Code's requests to a cloud's endpoint in
// place of ANTHROPIC_BASE_URL (magpie's agentenv.ClaudeProviders, Claude
// Code 2.1.300). A provider turns them off for the processes it reaches.
var claudeCloudSwitches = []string{
	"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	"CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_CODE_USE_MANTLE",
}

// claudeEnv is the env block that points Claude Code at t.
func claudeEnv(t Target) map[string]any {
	env := map[string]any{
		"ANTHROPIC_BASE_URL":   t.BaseURL,
		"ANTHROPIC_AUTH_TOKEN": t.APIKey,
		// a key of the user's own would otherwise go along as x-api-key
		"ANTHROPIC_API_KEY": "",
	}
	for _, k := range claudeCloudSwitches {
		env[k] = ""
	}
	// The model pickers name Claude's models and aliases, which a provider
	// may not serve: each alias, and the default, resolve to its model.
	if m := t.Model(); m != "" {
		for _, k := range []string{"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL"} {
			env[k] = m
		}
	}
	return env
}

// ClaudeArgs gives a Claude Code command line t, the provider's Anthropic
// endpoint. The variables go in a settings file passed with --settings,
// which outranks the user's settings.json, where an env block of their own
// would otherwise win over the process' variables. The --settings values
// the command already has are merged into that file beneath the provider,
// since Claude Code reads one; one Miya cannot read is left on the command
// line before Miya's.
func ClaudeArgs(t Target, args []string) ([]string, error) {
	return ClaudeArgsForProfile(t, "", args)
}

// ClaudeArgsForProfile writes a profile-scoped settings file when profileID is
// non-empty so concurrent profiles sharing one provider do not clobber each
// other's generated settings file.
func ClaudeArgsForProfile(t Target, profileID string, args []string) ([]string, error) {
	merged := map[string]any{}
	env := map[string]any{}
	out := make([]string, 0, len(args)+2)
	for i := 0; i < len(args); i++ {
		value, ok := "", false
		if args[i] == "--settings" && i+1 < len(args) {
			value, ok = args[i+1], true
		} else if v, cut := strings.CutPrefix(args[i], "--settings="); cut {
			value, ok = v, true
		}
		if !ok {
			out = append(out, args[i])
			continue
		}
		settings, read := readSettings(value)
		if !read {
			out = append(out, args[i])
			if args[i] == "--settings" {
				out = append(out, args[i+1])
				i++
			}
			continue
		}
		if args[i] == "--settings" {
			i++
		}
		if e, isMap := settings["env"].(map[string]any); isMap {
			maps.Copy(env, e)
		}
		maps.Copy(merged, settings)
	}
	maps.Copy(env, claudeEnv(t))
	merged["env"] = env
	data, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return nil, err
	}
	fileName := "claude-" + t.ID + ".json"
	if pid := strings.TrimSpace(profileID); pid != "" {
		if !launchProfileIDPattern.MatchString(pid) || strings.Contains(pid, "..") || strings.ContainsAny(pid, `/\`) {
			return nil, fmt.Errorf("invalid profile id %q", profileID)
		}
		sum := sha256.Sum256(data)
		fileName = "claude-" + pid + "-" + t.ID + "-" + hex.EncodeToString(sum[:4]) + ".json"
	}
	dir := filepath.Clean(Dir())
	path := filepath.Clean(filepath.Join(dir, fileName))
	if !strings.HasPrefix(path, dir+string(os.PathSeparator)) {
		return nil, fmt.Errorf("settings path escapes provider dir: %q", path)
	}
	if err := fsutil.WritePrivateFileIfChanged(path, data); err != nil {
		return nil, err
	}
	return append(out, "--settings", path), nil
}

// readSettings reads a --settings value: a file, or inline JSON.
func readSettings(value string) (map[string]any, bool) {
	data := []byte(value)
	if !strings.HasPrefix(strings.TrimSpace(value), "{") {
		if strings.HasPrefix(value, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				value = filepath.Join(home, value[2:])
			}
		}
		var err error
		if data, err = os.ReadFile(value); err != nil {
			return nil, false
		}
	}
	var settings map[string]any
	if json.Unmarshal(data, &settings) != nil || settings == nil {
		return nil, false
	}
	return settings, true
}

// CodexProviderID is the name a provider has among Codex's model_providers.
func CodexProviderID(p Provider) string { return "miya-" + p.ID }

// codexKeyVar is the variable a Codex provider table reads its key from.
// Hyphens, underscores, and other punctuation are encoded reversibly so
// distinct IDs such as "foo-bar" and "foo_bar" never collide.
func codexKeyVar(p Provider) string {
	var b strings.Builder
	b.WriteString("MIYA_PROVIDER_KEY_")
	for i := 0; i < len(p.ID); i++ {
		c := p.ID[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			b.WriteByte(c)
		case c >= 'a' && c <= 'z':
			b.WriteByte(c - 'a' + 'A')
		case c == '-':
			b.WriteString("_H_")
		case c == '_':
			b.WriteString("_U_")
		default:
			b.WriteString(fmt.Sprintf("_X%02X_", c))
		}
	}
	return b.String()
}

// CodexLaunch gives a Codex app-server every provider serving the
// Responses API as a table of model_providers, as config overrides, and
// the chosen one as its model_provider. Codex keeps the provider a thread
// was started on and cannot open it again without that table, so each
// table is passed whether it is chosen or not: a conversation started on a
// provider still opens after Codex is moved to another or back to its own
// configuration. Keys travel in the environment, never on the command line.
func CodexLaunch(c Config) Launch {
	l, _ := CodexLaunchForProvider(c, c.Use[catalog.Codex])
	return l
}

// CodexLaunchForProvider builds Codex app-server launch flags and environment
// for an explicit providerID (or native mode when providerID is empty),
// retaining all configured Responses provider tables for legacy single-profile
// compatibility. When providerID is non-empty and unavailable or incompatible
// with Codex, an error is returned instead of silently falling back to native.
func CodexLaunchForProvider(c Config, providerID string) (Launch, error) {
	return codexLaunch(c, providerID, true)
}

// CodexLaunchForProfile builds Codex app-server launch flags and environment
// for a dedicated profile. Non-legacy profiles only receive their own bound
// provider's table and key (or none in native mode) so unrelated providers'
// secrets never enter the process and unrelated provider edits never restart
// unaffected profiles.
func CodexLaunchForProfile(c Config, providerID string, legacy bool) (Launch, error) {
	return codexLaunch(c, providerID, legacy)
}

func codexLaunch(c Config, providerID string, includeAllTables bool) (Launch, error) {
	var l Launch
	appendTable := func(p Provider, base string) {
		table := "model_providers." + CodexProviderID(p)
		l.Args = append(l.Args,
			"-c", table+".name="+tomlString(p.Name),
			"-c", table+".base_url="+tomlString(base),
			"-c", table+".wire_api="+tomlString("responses"),
			"-c", table+".env_key="+tomlString(codexKeyVar(p)),
		)
		l.Env = append(l.Env, codexKeyVar(p)+"="+p.APIKey)
	}
	if includeAllTables {
		for _, p := range c.Providers {
			base, ok := p.Endpoint(Responses)
			if !ok || p.APIKey == "" {
				continue
			}
			appendTable(p, base)
		}
	}
	pid := strings.TrimSpace(providerID)
	if pid == "" {
		return l, nil
	}
	t, ok := c.TargetFor(catalog.Codex, pid)
	if !ok {
		return Launch{}, fmt.Errorf("Codex provider %q is not available", pid)
	}
	if !includeAllTables {
		appendTable(t.Provider, t.BaseURL)
	}
	l.Args = append(l.Args, "-c", "model_provider="+tomlString(CodexProviderID(t.Provider)))
	if m := t.Model(); m != "" {
		l.Args = append(l.Args, "-c", "model="+tomlString(m))
	}
	return l, nil
}

// tomlString quotes s as a TOML basic string, whose escapes are JSON's.
func tomlString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// PiAPI is pi's name for an API, as its providers' api field takes it.
func PiAPI(api API) string {
	switch api {
	case Responses:
		return "openai-responses"
	case Chat:
		return "openai-completions"
	case Gemini:
		return "google-generative-ai"
	}
	return "anthropic-messages"
}

// AntigravityBaseURL normalizes a Gemini provider base URL for agy's
// GOOGLE_GEMINI_BASE_URL, which appends /v1beta/models/... itself.
func AntigravityBaseURL(raw string) string {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if strings.HasSuffix(strings.ToLower(u), "/v1beta") {
		u = strings.TrimRight(u[:len(u)-len("/v1beta")], "/")
	}
	return u
}

// AntigravityEnv returns the environment variables that point Antigravity CLI
// (agy) at a Gemini-compatible provider endpoint.
func AntigravityEnv(t Target) []string {
	env := []string{"GEMINI_API_KEY=" + t.APIKey}
	if base := AntigravityBaseURL(t.BaseURL); base != "" {
		env = append(env, "GOOGLE_GEMINI_BASE_URL="+base)
	}
	return env
}
