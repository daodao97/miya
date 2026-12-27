// Package bot manages Miya's personal agents (Bots): each bot owns a
// persistent home directory with Markdown SOUL.md, MEMORY.md, memory/, and
// skills/, runs on any configured agent backend, and coordinates work across
// registered projects via Miya's delegation and automation primitives.
package bot

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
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
	DefaultFolderSlug         = "bot"
	DefaultCoordinatorName    = "Miya"
	DefaultCoordinatorPurpose = "Coordinates work across all your projects: delegates tasks, follows up in-flight work, runs workspace briefings, and keeps your standing rules."
	DefaultLookAroundCron     = "0 9,13,17 * * 1-5"
	ChannelKindTelegram     = "telegram"
	ChannelKindSlack        = "slack"
	ChannelKindWebot        = "webot"
	DefaultWebotURL         = "http://127.0.0.1:5081"
	DefaultChannelAccess    = "external"
	SessionModeAuto         = "auto"     // DMs share the bot's Home Chat; groups isolate per chat_id
	SessionModeShared       = "shared"   // All messages share the bot's Home Chat
	SessionModePerChat      = "per-chat" // Every DM/group uses its own isolated session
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
	Kind         string   `json:"kind"` // "telegram", "slack", or "webot"
	Label        string   `json:"label,omitempty"`
	BaseURL      string   `json:"baseUrl,omitempty"` // optional API base URL (e.g. http://127.0.0.1:5081 or .../group/<name> for webot)
	Enabled      bool     `json:"enabled,omitempty"`
	AllowedChats []string `json:"allowedChats,omitempty"` // optional chat/group IDs or names to watch
	AllowedUsers []string `json:"allowedUsers,omitempty"`
	Access       string   `json:"access,omitempty"`
	SessionMode  string   `json:"sessionMode,omitempty"` // "auto", "shared", or "per-chat"
}

// WebotURLScope holds the parsed Webot API root and optional chat-scoped
// shorthand extracted from BaseURL, such as:
//   - http://127.0.0.1:5081/group/<group-name-or-chatroom-id>
//   - http://127.0.0.1:5081/groups/<group-name-or-chatroom-id>
//   - http://127.0.0.1:5081/dm/<contact-name-or-wxid>
//   - http://127.0.0.1:5081/contact/<contact-name-or-wxid>
//   - http://127.0.0.1:5081/contacts/<contact-name-or-wxid>
//   - http://127.0.0.1:5081/user/<contact-name-or-wxid>
//   - http://127.0.0.1:5081/chat/<chat-name-or-id>
type WebotURLScope struct {
	APIBase string // stripped HTTP API root (default DefaultWebotURL)
	Kind    string // "", "group", "dm", or "chat"
	Target  string // decoded group/contact/chat name or ID
}

// ParseWebotURL splits a Webot URL into its underlying HTTP API root and any
// trailing /group/<target>, /dm/<target>, /contact/<target>, or /chat/<target>
// shorthand scope.
func ParseWebotURL(raw string) WebotURLScope {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return WebotURLScope{APIBase: DefaultWebotURL}
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return WebotURLScope{APIBase: trimmed}
	}
	escaped := strings.Trim(u.EscapedPath(), "/")
	if escaped == "" {
		return WebotURLScope{APIBase: trimmed}
	}
	segs := strings.Split(escaped, "/")
	if len(segs) < 2 {
		return WebotURLScope{APIBase: trimmed}
	}
	var kind string
	switch strings.ToLower(segs[len(segs)-2]) {
	case "group", "groups":
		kind = "group"
	case "dm", "contact", "contacts", "user", "users":
		kind = "dm"
	case "chat", "chats":
		kind = "chat"
	default:
		return WebotURLScope{APIBase: trimmed}
	}
	target, err := url.PathUnescape(segs[len(segs)-1])
	if err != nil {
		target = segs[len(segs)-1]
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return WebotURLScope{APIBase: trimmed}
	}
	baseU := *u
	baseU.RawQuery = ""
	baseU.Fragment = ""
	baseU.RawPath = ""
	prefix := segs[:len(segs)-2]
	if len(prefix) == 0 {
		baseU.Path = ""
	} else {
		decoded := make([]string, len(prefix))
		for i, seg := range prefix {
			if p, decErr := url.PathUnescape(seg); decErr == nil {
				decoded[i] = p
			} else {
				decoded[i] = seg
			}
		}
		baseU.Path = "/" + strings.Join(decoded, "/")
	}
	return WebotURLScope{
		APIBase: strings.TrimRight(baseU.String(), "/"),
		Kind:    kind,
		Target:  target,
	}
}

// WebotScope returns the parsed URL scope when this channel is a Webot channel.
func (c ChannelConfig) WebotScope() WebotURLScope {
	if c.Kind != ChannelKindWebot {
		return WebotURLScope{}
	}
	return ParseWebotURL(c.BaseURL)
}

// HasChatScope reports whether this channel restricts inbound messages to
// specific chat(s)/group(s), either via AllowedChats or a scoped Webot URL.
func (c ChannelConfig) HasChatScope() bool {
	if len(c.AllowedChats) > 0 {
		return true
	}
	return c.WebotScope().Target != ""
}

// WatchChatLabels returns human-readable labels for all watched chats configured
// on this channel (including any Webot URL path scope).
func (c ChannelConfig) WatchChatLabels() []string {
	var out []string
	if sc := c.WebotScope(); sc.Target != "" {
		out = append(out, sc.Kind+"/"+sc.Target)
	}
	out = append(out, c.AllowedChats...)
	return out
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

// RecentTask is a compact summary of a delegated task started by a bot,
// injected into the bot's turn context so follow-ups route cleanly via tell_task.
type RecentTask struct {
	ID       string
	Title    string
	Project  string
	RoleName string
	State    string
	Waiting  bool
	Accepted bool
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
	BaseURL      string   `json:"baseUrl,omitempty"`
	Enabled      bool     `json:"enabled"`
	AllowedChats []string `json:"allowedChats,omitempty"`
	AllowedUsers []string `json:"allowedUsers,omitempty"`
	Access       string   `json:"access,omitempty"`
	SessionMode  string   `json:"sessionMode,omitempty"`
	// Secret tokens are optional on edit (empty keeps existing stored secret).
	BotToken string `json:"botToken,omitempty"`
	AppToken string `json:"appToken,omitempty"`
}

// ChannelForm holds the shared UI draft state for adding or editing an
// external bot channel on both desktop and mobile.
type ChannelForm struct {
	ChannelEditing  bool
	ChanID          string
	ChanKind        string
	ChanLabel       string
	ChanBaseURL     string
	ChanEnabled     bool
	ChanChats       string
	ChanUsers       string
	ChanAccess      string
	ChanSessionMode string
	ChanBotToken    string
	ChanAppToken    string
}

func (f *ChannelForm) StartAddChannel() {
	*f = ChannelForm{
		ChannelEditing:  true,
		ChanKind:        ChannelKindTelegram,
		ChanEnabled:     true,
		ChanAccess:      DefaultChannelAccess,
		ChanSessionMode: SessionModeAuto,
	}
}

func (f *ChannelForm) StartEditChannel(ch ChannelStatus) {
	mode := ch.SessionMode
	if mode == "" {
		mode = SessionModeAuto
	}
	*f = ChannelForm{
		ChannelEditing:  true,
		ChanID:          ch.ID,
		ChanKind:        ch.Kind,
		ChanLabel:       ch.Label,
		ChanBaseURL:     ch.BaseURL,
		ChanEnabled:     ch.Enabled,
		ChanChats:       strings.Join(ch.AllowedChats, ", "),
		ChanUsers:       strings.Join(ch.AllowedUsers, ", "),
		ChanAccess:      ch.Access,
		ChanSessionMode: mode,
	}
}

func (f *ChannelForm) ChannelSaveInput(botID string) ChannelSaveInput {
	splitCSV := func(raw string) []string {
		var out []string
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '，' }) {
			if s := strings.TrimSpace(part); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return ChannelSaveInput{
		BotID:        botID,
		ChannelID:    f.ChanID,
		Kind:         f.ChanKind,
		Label:        f.ChanLabel,
		BaseURL:      f.ChanBaseURL,
		Enabled:      f.ChanEnabled,
		AllowedChats: splitCSV(f.ChanChats),
		AllowedUsers: splitCSV(f.ChanUsers),
		Access:       f.ChanAccess,
		SessionMode:  f.ChanSessionMode,
		BotToken:     f.ChanBotToken,
		AppToken:     f.ChanAppToken,
	}
}

// Bot is the persisted record for one personal agent on this host.
type Bot struct {
	Members      []string         `json:"members,omitempty"`
	ID           string           `json:"id"`
	Builtin      bool             `json:"builtin,omitempty"`
	Version      uint64           `json:"version"`
	Name         string           `json:"name"`
	Avatar       string           `json:"avatar,omitempty"`
	Folder       string           `json:"folder"`
	Agent        string           `json:"agent,omitempty"`
	ProfileID    string           `json:"profileId,omitempty"`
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
	Members         []string  `json:"members,omitempty"`
	ID              string    `json:"id"`
	Builtin         bool      `json:"builtin,omitempty"`
	Version         uint64    `json:"version"`
	Name            string    `json:"name"`
	Avatar          string    `json:"avatar,omitempty"`
	Folder          string    `json:"folder"`
	HomePath        string    `json:"homePath"`
	Purpose         string    `json:"purpose,omitempty"`
	Agent           string    `json:"agent,omitempty"`
	ProfileID       string    `json:"profileId,omitempty"`
	Model           string    `json:"model,omitempty"`
	Effort          string    `json:"effort,omitempty"`
	Policy          string    `json:"policy,omitempty"`
	Paused          bool      `json:"paused,omitempty"`
	FirstRun        bool      `json:"firstRun,omitempty"`
	HomeServerID    string    `json:"homeServerId,omitempty"`
	HomeAgent       string    `json:"homeAgent,omitempty"`
	CanUndoMem      bool      `json:"canUndoMemory,omitempty"`
	LookAroundOn    bool      `json:"lookAroundOn,omitempty"`
	MemoryTidyOn    bool      `json:"memoryTidyOn,omitempty"`
	EnabledChannels int       `json:"enabledChannels,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// Detail includes a bot's Markdown files, workbench state, routines, and channels.
type Detail struct {
	Bot          View                `json:"bot"`
	Soul         string              `json:"soul"`
	Memory       string              `json:"memory"`
	Rules        []string            `json:"rules,omitempty"`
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
	Members   []string  `json:"members,omitempty"`
	Starters  []Starter `json:"starters,omitempty"`
	Name      string    `json:"name"`
	Avatar    string    `json:"avatar,omitempty"`
	Purpose   string    `json:"purpose,omitempty"`
	Agent     string    `json:"agent,omitempty"`
	ProfileID string    `json:"profileId,omitempty"`
	Model     string    `json:"model,omitempty"`
	Effort    string    `json:"effort,omitempty"`
	Policy    string    `json:"policy,omitempty"`
}

type UpdateInput struct {
	Members    *[]string `json:"members,omitempty"`
	ID         string    `json:"id"`
	Version    uint64    `json:"version,omitempty"`
	Name       *string   `json:"name,omitempty"`
	Avatar     *string   `json:"avatar,omitempty"`
	Agent      *string   `json:"agent,omitempty"`
	ProfileID  *string   `json:"profileId,omitempty"`
	Model      *string   `json:"model,omitempty"`
	Effort     *string   `json:"effort,omitempty"`
	Policy     *string   `json:"policy,omitempty"`
	Paused     *bool     `json:"paused,omitempty"`
	MemoryTidy *bool     `json:"memoryTidy,omitempty"`
}

type FilesUpdate struct {
	ID     string    `json:"id"`
	Soul   *string   `json:"soul,omitempty"`
	Memory *string   `json:"memory,omitempty"`
	Rules  *[]string `json:"rules,omitempty"`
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
		trimmed = strings.ReplaceAll(trimmed, "**", "")
		trimmed = strings.ReplaceAll(trimmed, "__", "")
		trimmed = strings.ReplaceAll(trimmed, "`", "")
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
