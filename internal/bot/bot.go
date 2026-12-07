// Package bot manages Miya's personal agents (Bots): each bot owns a
// persistent home directory with Markdown SOUL.md, MEMORY.md, memory/, and
// skills/, runs on any configured agent backend, and coordinates work across
// registered projects via Miya's delegation and automation primitives.
package bot

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"miya/internal/appdir"
)

const (
	FormatVersion           = 1
	MaxNameRunes            = 64
	MaxSoulBytes            = 64 << 10
	MaxMemoryBytes          = 128 << 10
	MemoryIndexCap          = 120
	DefaultFolderSlug       = "bot"
	DefaultLookAroundCron   = "0 9,13,17 * * 1-5"
	ChannelKindTelegram     = "telegram"
	ChannelKindSlack        = "slack"
	DefaultChannelAccess    = "external"
)

// LookAroundConfig controls a bot's built-in read-only scheduled check.
type LookAroundConfig struct {
	Enabled      bool   `json:"enabled,omitempty"`
	Schedule     string `json:"schedule,omitempty"`
	Focus        string `json:"focus,omitempty"`
	AutomationID string `json:"automationId,omitempty"`
}

// MemoryTidyConfig controls automatic idle cleanup of MEMORY.md.
type MemoryTidyConfig struct {
	Enabled     bool      `json:"enabled,omitempty"`
	LastTidied  time.Time `json:"lastTidied,omitzero"`
	LastSummary string    `json:"lastSummary,omitempty"`
}

// ChannelConfig stores non-secret settings for one outbound external channel.
// Credentials live in SecretStore, never in bots.json or UI state snapshots.
type ChannelConfig struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"` // "telegram" or "slack"
	Label        string   `json:"label,omitempty"`
	Enabled      bool     `json:"enabled,omitempty"`
	AllowedUsers []string `json:"allowedUsers,omitempty"`
	Access       string   `json:"access,omitempty"`
}

// ChannelStatus is the live runtime view of a bot's configured channel.
type ChannelStatus struct {
	ChannelConfig
	HasToken   bool      `json:"hasToken,omitempty"`
	State      string    `json:"state,omitempty"` // "off", "connecting", "connected", "error"
	Error      string    `json:"error,omitempty"`
	LastEvent  time.Time `json:"lastEvent,omitzero"`
}

type AttentionItem struct {
	Kind       string    `json:"kind"`
	Title      string    `json:"title"`
	Detail     string    `json:"detail,omitempty"`
	At         time.Time `json:"at,omitzero"`
	ThreadID   int       `json:"threadId,omitempty"`
	Automation string    `json:"automation,omitempty"`
	Review     string    `json:"review,omitempty"`
}

type AutomationSummary struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Project      string    `json:"project,omitempty"`
	ScheduleText string    `json:"scheduleText,omitempty"`
	Access       string    `json:"access,omitempty"`
	Enabled      bool      `json:"enabled"`
	Running      bool      `json:"running,omitempty"`
	LastResult   string    `json:"lastResult,omitempty"`
	LastSummary  string    `json:"lastSummary,omitempty"`
	Next         time.Time `json:"next,omitzero"`
	IsLookAround bool      `json:"isLookAround,omitempty"`
}

type ThreadSummary struct {
	ID             int    `json:"id"`
	ServerID       string `json:"serverId,omitempty"`
	Title          string `json:"title"`
	Agent          string `json:"agent,omitempty"`
	Busy           bool   `json:"busy,omitempty"`
	WaitingFor     string `json:"waitingFor,omitempty"`
	LastActivityAt int64  `json:"lastActivityAt,omitempty"`
	IsHome         bool   `json:"isHome,omitempty"`
}

type TaskSummary struct {
	ID        string `json:"id"`
	Title     string `json:"title,omitempty"`
	Workspace string `json:"workspace,omitempty"`
	Agent     string `json:"agent,omitempty"`
	State     string `json:"state"`
}

type TidyResult struct {
	Changed          bool `json:"changed"`
	RemovedDuplicate int  `json:"removedDuplicate,omitempty"`
	RedactedSecrets  int  `json:"redactedSecrets,omitempty"`
	KeptLines        int  `json:"keptLines"`
}

type LookAroundUpdate struct {
	ID       string  `json:"id"`
	Enabled  bool    `json:"enabled"`
	Schedule *string `json:"schedule,omitempty"`
	Focus    *string `json:"focus,omitempty"`
}

type ChannelSaveInput struct {
	BotID        string   `json:"botId"`
	ChannelID    string   `json:"channelId,omitempty"`
	Kind         string   `json:"kind"`
	Label        string   `json:"label,omitempty"`
	Enabled      bool     `json:"enabled"`
	AllowedUsers []string `json:"allowedUsers,omitempty"`
	Access       string   `json:"access,omitempty"`
	// Secret tokens are optional on edit (empty keeps existing stored secret).
	BotToken string `json:"botToken,omitempty"`
	AppToken string `json:"appToken,omitempty"`
}

// Bot is the persisted record for one personal agent on this host.
type Bot struct {
	ID           string           `json:"id"`
	Version      uint64           `json:"version"`
	Name         string           `json:"name"`
	Folder       string           `json:"folder"`
	Agent        string           `json:"agent,omitempty"`
	Model        string           `json:"model,omitempty"`
	Effort       string           `json:"effort,omitempty"`
	Policy       string           `json:"policy,omitempty"`
	Paused       bool             `json:"paused,omitempty"`
	FirstRun     bool             `json:"firstRun,omitempty"`
	HomeServerID string           `json:"homeServerId,omitempty"`
	HomeAgent    string           `json:"homeAgent,omitempty"`
	LookAround   LookAroundConfig `json:"lookAround,omitzero"`
	MemoryTidy   MemoryTidyConfig `json:"memoryTidy,omitzero"`
	Channels     []ChannelConfig  `json:"channels,omitempty"`
	CreatedAt    time.Time        `json:"createdAt"`
	UpdatedAt    time.Time        `json:"updatedAt"`
}

// View is the lightweight bot summary pushed to desktop windows and phones.
type View struct {
	ID           string    `json:"id"`
	Version      uint64    `json:"version"`
	Name         string    `json:"name"`
	Folder       string    `json:"folder"`
	HomePath     string    `json:"homePath"`
	Purpose      string    `json:"purpose,omitempty"`
	Agent        string    `json:"agent,omitempty"`
	Model        string    `json:"model,omitempty"`
	Effort       string    `json:"effort,omitempty"`
	Policy       string    `json:"policy,omitempty"`
	Paused       bool      `json:"paused,omitempty"`
	FirstRun     bool      `json:"firstRun,omitempty"`
	HomeServerID     string    `json:"homeServerId,omitempty"`
	HomeAgent        string    `json:"homeAgent,omitempty"`
	CanUndoMem       bool      `json:"canUndoMemory,omitempty"`
	LookAroundOn     bool      `json:"lookAroundOn,omitempty"`
	MemoryTidyOn     bool      `json:"memoryTidyOn,omitempty"`
	EnabledChannels  int       `json:"enabledChannels,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// Detail includes a bot's Markdown files, workbench state, routines, and channels.
type Detail struct {
	Bot          View                `json:"bot"`
	Soul         string              `json:"soul"`
	Memory       string              `json:"memory"`
	MemoryTopics []string            `json:"memoryTopics,omitempty"`
	Skills       []string            `json:"skills,omitempty"`
	LookAround   LookAroundConfig    `json:"lookAround,omitzero"`
	MemoryTidy   MemoryTidyConfig    `json:"memoryTidy,omitzero"`
	Attention    []AttentionItem     `json:"attention,omitempty"`
	Automations  []AutomationSummary `json:"automations,omitempty"`
	Threads      []ThreadSummary     `json:"threads,omitempty"`
	ActiveTasks  []TaskSummary       `json:"activeTasks,omitempty"`
	Channels     []ChannelStatus     `json:"channels,omitempty"`
}

type CreateInput struct {
	Name    string `json:"name"`
	Purpose string `json:"purpose,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Policy  string `json:"policy,omitempty"`
}

type UpdateInput struct {
	ID         string  `json:"id"`
	Version    uint64  `json:"version,omitempty"`
	Name       *string `json:"name,omitempty"`
	Agent      *string `json:"agent,omitempty"`
	Model      *string `json:"model,omitempty"`
	Effort     *string `json:"effort,omitempty"`
	Policy     *string `json:"policy,omitempty"`
	Paused     *bool   `json:"paused,omitempty"`
	MemoryTidy *bool   `json:"memoryTidy,omitempty"`
}

type FilesUpdate struct {
	ID     string  `json:"id"`
	Soul   *string `json:"soul,omitempty"`
	Memory *string `json:"memory,omitempty"`
}

var (
	ErrNotFound     = errors.New("Bot not found")
	ErrNameRequired = errors.New("Bot name is required")
	ErrNameInvalid  = errors.New("Bot name is invalid")
	ErrNameExists   = errors.New("A bot with that name already exists")
	ErrVersion      = errors.New("Bot was modified elsewhere; reload and try again")
	ErrHomeNotOwned = errors.New("Bot home folder belongs to another bot")
	ErrNoUndo       = errors.New("No previous MEMORY.md snapshot is available to restore")
)

// DefaultDir returns the host's bots root directory (<appdir>/bots).
func DefaultDir() string {
	return filepath.Join(appdir.Dir(), "bots")
}

// IsHomePath reports whether path lives inside Miya's bots home root.
// Bot home folders are internal agent homes, never code projects.
func IsHomePath(path string) bool {
	return IsHomePathIn(DefaultDir(), path)
}

// IsHomePathIn reports whether path is inside root (a bots root directory).
func IsHomePathIn(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	cleanRoot := filepath.Clean(root)
	cleanPath := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(cleanRoot); err == nil {
		cleanRoot = resolved
	}
	if resolved, err := filepath.EvalSymlinks(cleanPath); err == nil {
		cleanPath = resolved
	}
	if cleanPath == cleanRoot {
		return true
	}
	rel, err := filepath.Rel(cleanRoot, cleanPath)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ValidateName trims and checks a bot name. Control characters are rejected
// because names are rendered into Markdown headers and prompts.
func ValidateName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", ErrNameRequired
	}
	if utf8.RuneCountInString(name) > MaxNameRunes {
		return "", ErrNameInvalid
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", ErrNameInvalid
		}
	}
	return name, nil
}

// Slugify produces a safe lowercase directory name matching [a-z0-9-]+.
func Slugify(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return DefaultFolderSlug
	}
	if len(slug) > 40 {
		slug = strings.Trim(slug[:40], "-")
		if slug == "" {
			return DefaultFolderSlug
		}
	}
	return slug
}

// PurposeFromSoul extracts the first concise non-heading summary line from SOUL.md.
func PurposeFromSoul(soul string) string {
	for _, line := range strings.Split(soul, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "<!--") {
			continue
		}
		trimmed = strings.TrimPrefix(trimmed, "- ")
		trimmed = strings.TrimPrefix(trimmed, "* ")
		trimmed = strings.TrimSpace(trimmed)
		if trimmed == "" {
			continue
		}
		if utf8.RuneCountInString(trimmed) > 160 {
			runes := []rune(trimmed)
			return string(runes[:159]) + "…"
		}
		return trimmed
	}
	return ""
}

func newID() string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return "bot_" + hex.EncodeToString(buf[:])
}
