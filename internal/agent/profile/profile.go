package profile

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"miya/internal/agent/catalog"
	"miya/internal/agent/provider"
	"miya/internal/appdir"
	"miya/internal/fsutil"
)

const CurrentVersion = 1

type AuthMode string

const (
	AuthNative   AuthMode = "native"
	AuthProvider AuthMode = "provider"
)

var idPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)

// Profile describes a configured execution identity for an Agent type.
type Profile struct {
	ID                   string            `json:"id"`
	Name                 string            `json:"name"`
	Agent                string            `json:"agent"`
	Enabled              bool              `json:"enabled"`
	Archived             bool              `json:"archived,omitempty"`
	Legacy               bool              `json:"legacy,omitempty"`
	AuthMode             AuthMode          `json:"authMode"`
	ProviderID           string            `json:"providerId,omitempty"`
	ReuseClaudeProfileID string            `json:"reuseClaudeProfileId,omitempty"`
	ConfigDir            string            `json:"configDir,omitempty"`
	Command              string            `json:"command,omitempty"`
	Env                  map[string]string `json:"env,omitempty"`
	Model                string            `json:"model,omitempty"`
	Effort               string            `json:"effort,omitempty"`
}

// View is a credential-free projection of Profile safe for UI, phone, and MCP.
type View struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	Agent                string   `json:"agent"`
	Enabled              bool     `json:"enabled"`
	Archived             bool     `json:"archived,omitempty"`
	Legacy               bool     `json:"legacy,omitempty"`
	AuthMode             AuthMode `json:"authMode"`
	ProviderID           string   `json:"providerId,omitempty"`
	ProviderName         string   `json:"providerName,omitempty"`
	ReuseClaudeProfileID string   `json:"reuseClaudeProfileId,omitempty"`
	ConfigDir            string   `json:"configDir,omitempty"`
	EffectiveConfigDir   string   `json:"effectiveConfigDir,omitempty"`
	HasCommand           bool     `json:"hasCommand,omitempty"`
	EnvKeys              []string `json:"envKeys,omitempty"`
	Model                string   `json:"model,omitempty"`
	Effort               string   `json:"effort,omitempty"`
	Default              bool     `json:"default,omitempty"`
	Usable               bool     `json:"usable"`
	Reason               string   `json:"reason,omitempty"`
}

// Edit carries user-supplied fields to create or update a Profile.
type Edit struct {
	ID                   string            `json:"id,omitempty"`
	Name                 string            `json:"name"`
	Agent                string            `json:"agent"`
	Enabled              *bool             `json:"enabled,omitempty"`
	AuthMode             AuthMode          `json:"authMode"`
	ProviderID           string            `json:"providerId,omitempty"`
	ReuseClaudeProfileID string            `json:"reuseClaudeProfileId,omitempty"`
	ConfigDir            string            `json:"configDir,omitempty"`
	Command              *string           `json:"command,omitempty"`
	Env                  map[string]string `json:"env,omitempty"`
	ReplaceEnv           bool              `json:"replaceEnv,omitempty"`
	Model                string            `json:"model,omitempty"`
	Effort               string            `json:"effort,omitempty"`
	MakeDefault          bool              `json:"makeDefault,omitempty"`
}

// Usage summarizes active references to a Profile or Provider.
type Usage struct {
	Threads     int      `json:"threads,omitempty"`
	Bots        int      `json:"bots,omitempty"`
	Automations int      `json:"automations,omitempty"`
	ProfileIDs  []string `json:"profileIds,omitempty"`
}

func (u Usage) InUse() bool {
	return u.Threads > 0 || u.Bots > 0 || u.Automations > 0 || len(u.ProfileIDs) > 0
}

// Config is the persisted profile store for Miya.
type Config struct {
	Version  int               `json:"version"`
	Profiles []Profile         `json:"profiles,omitempty"`
	Defaults map[string]string `json:"defaults,omitempty"`
}

// LegacyID returns the deterministic legacy profile identifier for an agent.
func LegacyID(agent string) string {
	norm := catalog.Normalize(agent)
	if norm == "" {
		norm = strings.ToLower(strings.TrimSpace(agent))
	}
	return norm + "-default"
}

// ValidID reports whether id satisfies the profile identifier grammar.
func ValidID(id string) bool {
	if !idPattern.MatchString(id) {
		return false
	}
	if strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) {
		return false
	}
	return true
}

// NormalizeID normalizes a user-supplied identifier or generates a valid one.
func NormalizeID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		isAlphaNum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlphaNum {
			b.WriteRune(r)
			prevDash = false
			continue
		}
		if (r == '-' || r == '_' || r == ' ' || r == '.') && !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 64 {
		out = strings.Trim(out[:64], "-")
	}
	if ValidID(out) {
		return out
	}
	buf := make([]byte, 4)
	_, _ = rand.Read(buf)
	return "prof-" + hex.EncodeToString(buf)
}

// EnvKeySuffix returns a collision-free suffix for environment variable names.
func EnvKeySuffix(id string) string {
	var b strings.Builder
	for i := 0; i < len(id); i++ {
		c := id[i]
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

// StoreDir returns the root directory for profile configurations and home dirs.
func StoreDir() string {
	return filepath.Join(appdir.Dir(), "profiles")
}

// ConfigPath returns the path to profiles.json under appdir.Dir().
func ConfigPath() string {
	return filepath.Join(appdir.Dir(), "profiles.json")
}

// DefaultHomeDir returns the isolated home directory for a non-legacy profile.
func DefaultHomeDir(id string) (string, error) {
	if !ValidID(id) {
		return "", fmt.Errorf("invalid profile id %q", id)
	}
	rootRaw, err := filepath.Abs(StoreDir())
	if err != nil {
		return "", err
	}
	root := evalSymlinksBestEffort(filepath.Clean(rootRaw))
	target := evalSymlinksBestEffort(filepath.Join(root, id, "home"))
	prefix := root + string(os.PathSeparator)
	if !strings.HasPrefix(target, prefix) {
		return "", fmt.Errorf("profile path escapes store root: %q", target)
	}
	return target, nil
}

// ResolveHomeDir resolves the effective directory for p.
// Legacy profiles without ConfigDir return "" so they inherit existing CLI paths.
func ResolveHomeDir(p Profile) (string, error) {
	if p.ConfigDir != "" {
		return resolveSafePath(p.ConfigDir)
	}
	if p.Legacy {
		return "", nil
	}
	if p.ID == "" {
		return "", errors.New("profile id is required to derive config directory")
	}
	return DefaultHomeDir(p.ID)
}

func resolveSafePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", errors.New("empty path")
	}
	if strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", fmt.Errorf("resolve home for %q: %w", raw, err)
		}
		p = filepath.Join(home, p[2:])
	} else if !filepath.IsAbs(p) {
		rootRaw, err := filepath.Abs(StoreDir())
		if err != nil {
			return "", err
		}
		root := evalSymlinksBestEffort(filepath.Clean(rootRaw))
		target := evalSymlinksBestEffort(filepath.Join(root, p))
		prefix := root + string(os.PathSeparator)
		if !strings.HasPrefix(target, prefix) {
			return "", fmt.Errorf("relative config directory %q escapes profile store root", raw)
		}
		return target, nil
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return evalSymlinksBestEffort(filepath.Clean(abs)), nil
}

// evalSymlinksBestEffort resolves symlinks for path or its deepest existing
// ancestor so non-existent leaf directories under symlinked parents (e.g.
// /var -> /private/var on macOS) normalize identically to existing ones.
func evalSymlinksBestEffort(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	var tail []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			out := filepath.Clean(resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				out = filepath.Join(out, tail[i])
			}
			return filepath.Clean(out)
		}
	}
}

func isUnderStoreDir(p string) bool {
	if p == "" {
		return false
	}
	rootRaw, err := filepath.Abs(StoreDir())
	if err != nil {
		return false
	}
	root := evalSymlinksBestEffort(filepath.Clean(rootRaw))
	clean := evalSymlinksBestEffort(filepath.Clean(p))
	return clean == root || strings.HasPrefix(clean, root+string(os.PathSeparator))
}

// nativeDefaultDir returns the native default configuration directory for
// agentID, used to prevent a custom profile from colliding with a legacy
// profile's inherited directory.
func nativeDefaultDir(agentID string) string {
	switch catalog.Normalize(agentID) {
	case catalog.Codex:
		if dir := strings.TrimSpace(os.Getenv("CODEX_HOME")); dir != "" {
			if p, err := resolveSafePath(dir); err == nil && !isUnderStoreDir(p) {
				return p
			}
		}
		if p, err := resolveSafePath("~/.codex"); err == nil {
			return p
		}
	case catalog.Claude:
		if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
			if p, err := resolveSafePath(dir); err == nil && !isUnderStoreDir(p) {
				return p
			}
		}
		if p, err := resolveSafePath("~/.claude"); err == nil {
			return p
		}
	case catalog.Pi:
		if dir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); dir != "" {
			if p, err := resolveSafePath(dir); err == nil && !isUnderStoreDir(p) {
				return p
			}
		}
		if p, err := resolveSafePath("~/.pi/agent"); err == nil {
			return p
		}
	case catalog.Antigravity:
		if dir := strings.TrimSpace(os.Getenv("ANTIGRAVITY_GEMINI_DIR")); dir != "" {
			if p, err := resolveSafePath(dir); err == nil && !isUnderStoreDir(p) {
				return p
			}
		}
		if p, err := resolveSafePath("~/.gemini"); err == nil {
			return p
		}
	}
	return ""
}

func effectiveConfigDir(p Profile) (string, error) {
	return EffectiveHomeDir(p)
}

// EffectiveHomeDir resolves the agent home directory for p, including the
// agent's native default directory (~/.claude, ~/.codex, ~/.pi/agent, ~/.gemini)
// when p is a legacy profile without an explicit ConfigDir.
func EffectiveHomeDir(p Profile) (string, error) {
	dir, err := ResolveHomeDir(p)
	if err != nil {
		return "", err
	}
	if dir != "" {
		return dir, nil
	}
	if p.Legacy {
		if envKey := dirEnvKey(p.Agent); envKey != "" && len(p.Env) > 0 {
			if raw := strings.TrimSpace(p.Env[envKey]); raw != "" {
				return resolveSafePath(raw)
			}
		}
		return nativeDefaultDir(p.Agent), nil
	}
	return "", nil
}

func dirEnvKey(agentID string) string {
	switch catalog.Normalize(agentID) {
	case catalog.Codex:
		return "CODEX_HOME"
	case catalog.Claude:
		return "CLAUDE_CONFIG_DIR"
	case catalog.Pi:
		return "PI_CODING_AGENT_DIR"
	case catalog.Antigravity:
		return "ANTIGRAVITY_GEMINI_DIR"
	}
	return ""
}

func validateStructure(p Profile) error {
	if !ValidID(p.ID) {
		return fmt.Errorf("invalid profile id %q", p.ID)
	}
	if _, ok := catalog.Lookup(p.Agent); !ok {
		return fmt.Errorf("unknown agent %q", p.Agent)
	}
	switch p.AuthMode {
	case AuthNative:
		if strings.TrimSpace(p.ProviderID) != "" {
			return errors.New("native profile must not specify providerId")
		}
	case AuthProvider:
		if strings.TrimSpace(p.ProviderID) == "" {
			return errors.New("provider authMode requires providerId")
		}
	default:
		return fmt.Errorf("unsupported authMode %q", p.AuthMode)
	}
	if ref := strings.TrimSpace(p.ReuseClaudeProfileID); ref != "" {
		if p.Agent != catalog.Pi {
			return errors.New("reuseClaudeProfileId is only supported for pi profiles")
		}
		if p.AuthMode != AuthNative {
			return errors.New("provider authMode must not also specify reuseClaudeProfileId")
		}
		if !ValidID(ref) {
			return fmt.Errorf("invalid reuseClaudeProfileId %q", ref)
		}
	}
	if _, err := ResolveHomeDir(p); err != nil {
		return err
	}
	return nil
}

// RequiresIsolatedConfigDir reports whether non-legacy profiles of agentID
// must declare a dedicated config directory (with isolated file-backed token
// storage) rather than sharing the default native directory or system keychain.
func RequiresIsolatedConfigDir(agentID string) bool {
	return catalog.Normalize(agentID) == catalog.Antigravity
}

// AntigravityIsolatedEnv builds the child environment for an Antigravity profile.
// Non-legacy profiles force file-backed token storage inside their dedicated
// ANTIGRAVITY_GEMINI_DIR so they never share or overwrite the single system
// keychain entry used by the legacy default profile.
func AntigravityIsolatedEnv(base []string, configDir string, legacy bool) []string {
	env := MergeEnv(base)
	if strings.TrimSpace(configDir) != "" {
		env = EnvWithDir(env, "ANTIGRAVITY_GEMINI_DIR", configDir)
	}
	if !legacy {
		env = MergeEnv(env, []string{"AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1"})
	}
	return env
}

// Validate checks structural invariants and provider compatibility for a Profile.
func Validate(p Profile, provCfg provider.Config) error {
	if err := validateStructure(p); err != nil {
		return err
	}
	if p.AuthMode == AuthProvider {
		prov, ok := provCfg.Find(p.ProviderID)
		if !ok {
			return fmt.Errorf("provider %q not found", p.ProviderID)
		}
		if !prov.Usable() {
			return fmt.Errorf("provider %q is not usable", p.ProviderID)
		}
		if !provider.Supports(p.Agent, prov.Endpoints) {
			return fmt.Errorf("provider %q does not support agent %q", p.ProviderID, p.Agent)
		}
	}
	return nil
}

// ValidateConfig checks uniqueness, defaults, and duplicate resolved directories.
func ValidateConfig(cfg Config, provCfg provider.Config) error {
	seenID := map[string]bool{}
	seenDirs := map[string]string{}
	byID := map[string]Profile{}

	for _, p := range cfg.Profiles {
		if seenID[p.ID] {
			return fmt.Errorf("duplicate profile id %q", p.ID)
		}
		seenID[p.ID] = true
		if p.Archived {
			if err := validateStructure(p); err != nil {
				return err
			}
		} else if err := Validate(p, provCfg); err != nil {
			return err
		}
		if dir, err := effectiveConfigDir(p); err == nil && dir != "" {
			if prevID, dup := seenDirs[dir]; dup && prevID != p.ID {
				return fmt.Errorf("profiles %q and %q share config directory %q", prevID, p.ID, dir)
			}
			seenDirs[dir] = p.ID
		}
		byID[p.ID] = p
	}

	for _, p := range cfg.Profiles {
		if p.Archived {
			continue
		}
		if ref := strings.TrimSpace(p.ReuseClaudeProfileID); ref != "" {
			if err := ValidateReuseClaudeProfile(ref, cfg, provCfg); err != nil {
				return fmt.Errorf("profile %q: %w", p.ID, err)
			}
		}
	}

	for agentID, defID := range cfg.Defaults {
		if _, ok := catalog.Lookup(agentID); !ok {
			return fmt.Errorf("unknown agent %q in defaults", agentID)
		}
		defProf, ok := byID[defID]
		if !ok {
			return fmt.Errorf("default profile %q for agent %q does not exist", defID, agentID)
		}
		if defProf.Agent != agentID {
			return fmt.Errorf("default profile %q belongs to agent %q, not %q", defID, defProf.Agent, agentID)
		}
		if defProf.Archived {
			return fmt.Errorf("default profile %q for agent %q is archived", defID, agentID)
		}
		if !defProf.Enabled {
			return fmt.Errorf("default profile %q for agent %q is disabled", defID, agentID)
		}
	}
	return nil
}

// Index returns the first matching profile index, or -1 if absent.
func (c Config) Index(id string) int {
	for i := range c.Profiles {
		if c.Profiles[i].ID == id {
			return i
		}
	}
	return -1
}

// Find looks up a profile by ID.
func (c Config) Find(id string) (Profile, bool) {
	if i := c.Index(id); i >= 0 {
		return c.Profiles[i], true
	}
	return Profile{}, false
}

// DefaultFor returns the configured default profile for agentID if it is active
// and enabled. If an explicit default is configured but missing, archived, or
// disabled, DefaultFor returns false instead of silently switching to another
// profile or account.
func (c Config) DefaultFor(agentID string) (Profile, bool) {
	if id := strings.TrimSpace(c.Defaults[agentID]); id != "" {
		if p, ok := c.Find(id); ok && p.Agent == agentID && !p.Archived && p.Enabled {
			return p, true
		}
		return Profile{}, false
	}
	if p, ok := c.Find(LegacyID(agentID)); ok && p.Agent == agentID && !p.Archived && p.Enabled {
		return p, true
	}
	return Profile{}, false
}

// ValidateReuseClaudeProfile validates that refID points to an active,
// enabled, valid Claude Code profile in cfg.
func ValidateReuseClaudeProfile(refID string, cfg Config, provCfg provider.Config) error {
	id := strings.TrimSpace(refID)
	if id == "" {
		return nil
	}
	if !ValidID(id) {
		return fmt.Errorf("invalid referenced Claude profile %q", id)
	}
	target, ok := cfg.Find(id)
	if !ok {
		return fmt.Errorf("referenced Claude profile %q not found", id)
	}
	if target.Agent != catalog.Claude {
		return fmt.Errorf("referenced profile %q belongs to agent %q, not %q", id, target.Agent, catalog.Claude)
	}
	if target.Archived {
		return fmt.Errorf("referenced Claude profile %q is archived", id)
	}
	if !target.Enabled {
		return fmt.Errorf("referenced Claude profile %q is disabled", id)
	}
	if err := Validate(target, provCfg); err != nil {
		return fmt.Errorf("referenced Claude profile %q is invalid: %w", id, err)
	}
	return nil
}

// Views converts profiles into credential-free views with availability status.
func (c Config) Views(provCfg provider.Config) []View {
	out := make([]View, 0, len(c.Profiles))
	for _, p := range c.Profiles {
		usable, reason := checkUsable(p, c, provCfg)
		def := c.Defaults[p.Agent] == p.ID
		var provName string
		if p.AuthMode == AuthProvider && p.ProviderID != "" {
			if pv, ok := provCfg.Find(p.ProviderID); ok {
				provName = pv.Name
			}
		}
		var envKeys []string
		if len(p.Env) > 0 {
			envKeys = make([]string, 0, len(p.Env))
			for k := range p.Env {
				envKeys = append(envKeys, k)
			}
			sort.Strings(envKeys)
		}
		effectiveDir, _ := EffectiveHomeDir(p)
		out = append(out, View{
			ID:                   p.ID,
			Name:                 p.Name,
			Agent:                p.Agent,
			Enabled:              p.Enabled,
			Archived:             p.Archived,
			Legacy:               p.Legacy,
			AuthMode:             p.AuthMode,
			ProviderID:           p.ProviderID,
			ProviderName:         provName,
			ReuseClaudeProfileID: p.ReuseClaudeProfileID,
			ConfigDir:            p.ConfigDir,
			EffectiveConfigDir:   effectiveDir,
			HasCommand:           strings.TrimSpace(p.Command) != "",
			EnvKeys:              envKeys,
			Model:                p.Model,
			Effort:               p.Effort,
			Default:              def,
			Usable:               usable,
			Reason:               reason,
		})
	}
	return out
}

func checkUsable(p Profile, cfg Config, provCfg provider.Config) (bool, string) {
	if p.Archived {
		return false, "archived"
	}
	if !p.Enabled {
		return false, "disabled"
	}
	if err := Validate(p, provCfg); err != nil {
		return false, err.Error()
	}
	if ref := strings.TrimSpace(p.ReuseClaudeProfileID); ref != "" {
		if err := ValidateReuseClaudeProfile(ref, cfg, provCfg); err != nil {
			return false, err.Error()
		}
	}
	return true, ""
}

// Load reads profiles.json; a missing file returns an empty config.
func Load() (Config, error) {
	return LoadFrom(ConfigPath())
}

// LoadFrom reads a profile config from path; a missing file returns an empty config.
func LoadFrom(path string) (Config, error) {
	var cfg Config
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	if cfg.Defaults == nil {
		cfg.Defaults = map[string]string{}
	}
	return cfg, nil
}

// Save writes cfg atomically with private file permissions to ConfigPath().
func Save(cfg Config) error {
	return SaveTo(ConfigPath(), cfg)
}

// SaveTo writes cfg atomically with private file permissions to path.
func SaveTo(path string, cfg Config) error {
	if cfg.Version == 0 {
		cfg.Version = CurrentVersion
	}
	if cfg.Defaults == nil {
		cfg.Defaults = map[string]string{}
	}
	cfg.Profiles = slices.Clone(cfg.Profiles)
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WritePrivateFileIfChanged(path, data)
}
