package model

import (
	"net/url"
	"regexp"
	"strings"

	agentmeta "miya/internal/agent/catalog"
)

// Stable IDs are retained in saved references and older wire formats.
const (
	AgentCodex  = agentmeta.Codex
	AgentClaude = agentmeta.Claude
)

var Backends = agentmeta.IDs()

func AgentName(id string) string       { return agentmeta.For(id).Name }
func RegisteredBackend(id string) bool { _, ok := agentmeta.Lookup(id); return ok }

var profileIDPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)

// ValidProfileID reports whether profileID is a valid canonical profile identifier.
func ValidProfileID(profileID string) bool {
	if !profileIDPattern.MatchString(profileID) {
		return false
	}
	if strings.Contains(profileID, "..") || strings.ContainsAny(profileID, `/\`) {
		return false
	}
	return true
}

// LegacyProfileID returns the deterministic fallback profile ID for an agent backend.
func LegacyProfileID(backend string) string {
	norm := NormalizeAgentID(backend)
	if norm == "" {
		norm = strings.ToLower(strings.TrimSpace(backend))
	}
	return norm + "-default"
}

// SourceIDPattern matches the ID of a Miya installation in a thread URL.
var SourceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ThreadRef identifies a backend session and its execution profile.
type ThreadRef struct {
	Source    string `json:"source"`
	Backend   string `json:"backend"`
	ProfileID string `json:"profileId,omitempty"`
	SessionID string `json:"sessionId"`
}

func (r ThreadRef) Valid() bool {
	if !SourceIDPattern.MatchString(r.Source) || !RegisteredBackend(r.Backend) {
		return false
	}
	if r.SessionID == "" || strings.ContainsAny(r.SessionID, "\x00\r\n") {
		return false
	}
	if r.ProfileID != "" && !ValidProfileID(r.ProfileID) {
		return false
	}
	return true
}

func (r ThreadRef) URL() string {
	if !r.Valid() {
		return ""
	}
	base := "miya://" + r.Source + "/thread/" + r.Backend + "/"
	if r.ProfileID != "" {
		return base + r.ProfileID + "/" + url.PathEscape(r.SessionID)
	}
	return base + url.PathEscape(r.SessionID)
}

// EffectiveProfileID returns r.ProfileID when explicitly recorded, or the
// deterministic legacy profile ID for older 3-segment references.
func (r ThreadRef) EffectiveProfileID() string {
	if p := strings.TrimSpace(r.ProfileID); p != "" {
		return p
	}
	return LegacyProfileID(r.Backend)
}

// Canonical returns r normalized with its effective profile identity so legacy
// 3-segment URLs and explicit legacy-profile 4-segment URLs map to one identity.
func (r ThreadRef) Canonical() ThreadRef {
	if !r.Valid() {
		return r
	}
	r.ProfileID = r.EffectiveProfileID()
	return r
}

// SameThread reports whether r and other refer to the same backend session
// under the same execution profile (normalizing legacy 3-segment refs).
func (r ThreadRef) SameThread(other ThreadRef) bool {
	return r.Valid() && other.Valid() && r.Canonical() == other.Canonical()
}

// MessagePart is the lossless composer representation. The explicit text
// spelling @[title](URL) survives backend history and plain-text clipboard
// round trips; a bare URL is ordinary text and does not load any context.
type MessagePart struct {
	Type          string     `json:"type"`
	Text          string     `json:"text,omitempty"`
	Ref           *ThreadRef `json:"ref,omitempty"`
	TitleSnapshot string     `json:"titleSnapshot,omitempty"`
	Agent         string     `json:"agent,omitempty"`
}

// NormalizeAgentID maps an agent name a user or agent wrote to its backend
// ID, or "" when it names no backend.
func NormalizeAgentID(id string) string { return agentmeta.Normalize(id) }

// ThreadAgent is a conversation's agent; conversations from before agents
// were recorded are Codex's.
func ThreadAgent(t Thread) string {
	if t.Agent == "" {
		return AgentCodex
	}
	return t.Agent
}

// ThreadProfileID returns the persisted profile ID of t, or the deterministic
// legacy profile ID for unmigrated threads.
func ThreadProfileID(t Thread) string {
	if strings.TrimSpace(t.ProfileID) != "" {
		return strings.TrimSpace(t.ProfileID)
	}
	return LegacyProfileID(ThreadAgent(t))
}
