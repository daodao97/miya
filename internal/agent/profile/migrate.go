package profile

import (
	"strings"

	"miya/internal/agent/catalog"
	"miya/internal/agent/provider"
)

// LegacySeed describes existing per-agent state used during migration.
type LegacySeed struct {
	Agent     string
	Enabled   bool
	Command   string
	Env       map[string]string
	ConfigDir string
	Model     string
	Effort    string
}

// MigrateFromLegacy builds a deterministic profile Config from existing provider
// settings and per-agent seeds without mutating existing provider configurations.
// It is idempotent and preserves existing profiles and defaults when present.
func MigrateFromLegacy(existing Config, provCfg provider.Config, seeds []LegacySeed) Config {
	out := Config{
		Version:  CurrentVersion,
		Profiles: append([]Profile(nil), existing.Profiles...),
		Defaults: make(map[string]string, len(existing.Defaults)),
	}
	for k, v := range existing.Defaults {
		out.Defaults[k] = v
	}
	if out.Profiles == nil {
		out.Profiles = []Profile{}
	}

	indexByID := make(map[string]int, len(out.Profiles))
	for i, p := range out.Profiles {
		indexByID[p.ID] = i
	}

	seedByAgent := make(map[string]LegacySeed, len(seeds))
	for _, s := range seeds {
		norm := catalog.Normalize(s.Agent)
		if norm == "" {
			continue
		}
		s.Agent = norm
		seedByAgent[norm] = s
	}

	for _, desc := range catalog.All() {
		agentID := desc.ID
		legID := LegacyID(agentID)
		seed, hasSeed := seedByAgent[agentID]

		authMode := AuthNative
		providerID := ""
		if chosenID := strings.TrimSpace(provCfg.Use[agentID]); chosenID != "" {
			// Preserve an explicit legacy provider binding even if the provider
			// is currently missing, disabled, or incompatible so Miya reports an
			// error instead of silently falling back to the user's native account.
			authMode = AuthProvider
			providerID = chosenID
		}

		var envCopy map[string]string
		if len(seed.Env) > 0 {
			envCopy = make(map[string]string, len(seed.Env))
			for k, v := range seed.Env {
				envCopy[k] = v
			}
		}

		if idx, exists := indexByID[legID]; !exists {
			enabled := !desc.OptIn || desc.EnableWhenInstalled
			if hasSeed {
				enabled = seed.Enabled
			}
			p := Profile{
				ID:         legID,
				Name:       desc.Name,
				Agent:      agentID,
				Enabled:    enabled,
				Legacy:     true,
				AuthMode:   authMode,
				ProviderID: providerID,
				ConfigDir:  strings.TrimSpace(seed.ConfigDir),
				Command:    strings.TrimSpace(seed.Command),
				Env:        envCopy,
				Model:      strings.TrimSpace(seed.Model),
				Effort:     strings.TrimSpace(seed.Effort),
			}
			out.Profiles = append(out.Profiles, p)
			indexByID[legID] = len(out.Profiles) - 1
		} else {
			// Preserve user edits on re-migration while ensuring Legacy flag stays set.
			p := out.Profiles[idx]
			p.Legacy = true
			out.Profiles[idx] = p
		}

		legProf := out.Profiles[indexByID[legID]]
		if curDef := strings.TrimSpace(out.Defaults[agentID]); curDef == "" && !legProf.Archived && legProf.Enabled {
			out.Defaults[agentID] = legID
		}
	}

	return out
}

// ResolveThreadProfileID returns the immutable profile ID bound to a thread,
// falling back to the deterministic legacy profile ID for unmigrated threads.
func ResolveThreadProfileID(agentID, boundProfileID string) string {
	if trimmed := strings.TrimSpace(boundProfileID); trimmed != "" {
		return trimmed
	}
	return LegacyID(agentID)
}
