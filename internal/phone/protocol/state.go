// Package protocol is the data the background service and the phone pass in
// the Data of remote frames and requests. Field names and JSON tags are the
// wire format: changing them breaks phones and desktops of other versions.
package protocol

import (
	"encoding/json"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/agentui"
	"miya/internal/automation"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	"miya/internal/memory/manager"
	"miya/internal/notification"
	"miya/internal/remote"
	"miya/internal/translate"
)

type State struct {
	TurnControls   bool                       `json:"turnControls,omitempty"`
	SendReceipts   bool                       `json:"sendReceipts,omitempty"`
	ProfileRetry   bool                       `json:"profileRetry,omitempty"`
	AgentUIs       []agentui.Meta             `json:"agentUIs,omitempty"`
	Collaboration  *model.CollaborationStatus `json:"collaboration,omitempty"`
	DesktopWindows bool                       `json:"desktopWindows,omitempty"`
	DesktopControl bool                       `json:"desktopControl,omitempty"`
	DesktopVoice   bool                       `json:"desktopVoice,omitempty"`
	MemoryRevision     uint64                     `json:"memoryRevision,omitempty"`
	BotsRevision       uint64                     `json:"botsRevision,omitempty"`
	AutomationRevision uint64                     `json:"automationRevision,omitempty"`
	BotsSupported  bool                       `json:"botsSupported,omitempty"`
	Bots           []bot.View                 `json:"bots,omitempty"`
	BotThreads     map[string][]model.Thread  `json:"botThreads,omitempty"`
	// TranslationRevision counts the replies the desktop translated: the
	// phone asks for those it shows untranslated (translation-lookup) as it
	// changes.
	TranslationRevision uint64 `json:"translationRevision,omitempty"`
	// Translation is how replies translate, the desktop's, which the phone
	// shows and changes (translation-settings); Translating the keys of
	// the translations under way on the desktop.
	Translation     *translate.Settings `json:"translation,omitempty"`
	Translating     []string            `json:"translating,omitempty"`
	Memory          bool                `json:"memory,omitempty"`
	ReferenceSource string              `json:"referenceSource"`
	Files           bool                `json:"files,omitempty"`
	ProjectIcons    bool                `json:"projectIcons,omitempty"`
	// New hosts send the shared setting even when icons are turned off.
	ProjectIconsShown *bool `json:"projectIconsShown,omitempty"`
	ProjectGit        bool  `json:"projectGit,omitempty"`
	ProjectGitReview  bool  `json:"projectGitReview,omitempty"`
	RemoteFiles       bool  `json:"remoteFiles,omitempty"`
	WebPorts          bool  `json:"webPorts,omitempty"`
	Runtime           bool  `json:"runtime,omitempty"`
	WebServices       bool  `json:"webServices,omitempty"`
	FileReferences    bool  `json:"fileReferences,omitempty"`
	AutomationWebhook bool  `json:"automationWebhook,omitempty"`
	// AutomationBriefing says the desktop reads and sets the daily briefing
	// through automation-briefing.
	AutomationBriefing bool `json:"automationBriefing,omitempty"`
	// AutomationReview says the desktop decides on reviews and revokes
	// grants from a phone.
	AutomationReview bool `json:"automationReview,omitempty"`
	Automations      bool `json:"automations,omitempty"`
	AutomationRun    bool `json:"automationRun,omitempty"`
	AutomationCreate bool `json:"automationCreate,omitempty"`
	// Translate says the desktop translates replies with an agent, into the
	// language a translate request's Lang names.
	Translate bool                    `json:"translate,omitempty"`
	Projects  []model.ProjectSnapshot `json:"projects"`
	// An empty map is authoritative; nil means an older desktop that only
	// provides per-phone push unread state.
	CompletionUnread map[string]int64 `json:"completionUnread"`
	// Waiting are the conversations that wait for the person, by the key of
	// CompletionUnread, each with what it waits for. An older desktop sends
	// none.
	Waiting map[string]string `json:"waiting,omitempty"`
	// WaitingVersions identifies the state cards the user can dismiss.
	WaitingVersions map[string]int64        `json:"waitingVersions,omitempty"`
	Status          string                  `json:"status"`
	Approvals       []interaction.Request   `json:"approvals"`
	Agents          []AgentOptions          `json:"agents"`
	PairedComputers []PairedComputer        `json:"pairedComputers,omitempty"`
	Profiles        []profile.View          `json:"profiles,omitempty"`
	ProfileDefaults map[string]string       `json:"profileDefaults,omitempty"`
	Quotas          []AgentQuota            `json:"quotas,omitempty"`
	Notifications   notification.PhoneState `json:"notifications"`
	// Agent, Model and Effort are the desktop's defaults for new messages.
	Agent  string `json:"agent"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// ThreadDelta brings the phone's copy of a conversation up to date:
// its metadata, the order of all its messages, and the messages the phone
// does not have as they are now. Reset drops what the phone had first.
type ThreadDelta struct {
	Thread  model.Thread    `json:"thread"`
	Order   []int           `json:"order"`
	Changed []model.Message `json:"changed,omitempty"`
	Reset   bool            `json:"reset,omitempty"`
}

type ApprovalReply struct {
	ID json.RawMessage `json:"id"`
}

type FormField struct {
	Type        string            `json:"type"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Enum        []json.RawMessage `json:"enum"`
}

type FormSchema struct {
	Type       string               `json:"type"`
	Required   []string             `json:"required"`
	Properties map[string]FormField `json:"properties"`
}

type ModelOption struct {
	Value         string   `json:"value"`
	Label         string   `json:"label"`
	Efforts       []string `json:"efforts"`
	DefaultEffort string   `json:"defaultEffort"`
}

type AgentOptions struct {
	Commands   []model.ComposerChoice `json:"commands,omitempty"`
	Descriptor agentmeta.Descriptor   `json:"descriptor,omitempty"`
	Agent      string                 `json:"agent"`
	Current    remote.SendOptions     `json:"current"`
	Models     []ModelOption          `json:"models"`
}

// Only subscription usage is shared, never account identity or credentials.
// Agents without real quota data are omitted entirely.
type AgentQuota struct {
	Agent    string              `json:"agent"`
	Windows  []QuotaWindow       `json:"windows"`
	Profiles []AgentProfileQuota `json:"profiles,omitempty"`
}

// AgentProfileQuota carries per-profile subscription usage under an agent's
// shared quota entry without exposing emails, account IDs, or credentials.
type AgentProfileQuota struct {
	ProfileID   string        `json:"profileId,omitempty"`
	ProfileName string        `json:"profileName,omitempty"`
	Plan        string        `json:"plan,omitempty"`
	Windows     []QuotaWindow `json:"windows"`
}

type QuotaWindow struct {
	Label       string  `json:"label"`
	UsedPercent float64 `json:"usedPercent"`
	ResetsAt    int64   `json:"resetsAt,omitempty"`
}

type MemoryResult struct {
	Revision uint64       `json:"revision,omitempty"`
	Project  string       `json:"project"`
	Scope    string       `json:"scope"`
	List     manager.List `json:"list"`
}

type AutomationRunResult struct {
	RequestID string            `json:"requestId"`
	List      []automation.View `json:"list"`
}

// TranslationLookupResult answers a translation-lookup request: the
// translations the desktop keeps of its Keys, by key.
type TranslationLookupResult struct {
	RequestID    string            `json:"requestId"`
	Translations map[string]string `json:"translations,omitempty"`
}

// TranslateResult answers a translate request: Text is the request's Text
// in the language it asked for.
type TranslateResult struct {
	RequestID string `json:"requestId"`
	Text      string `json:"text,omitempty"`
}

type BotRequest struct {
	Action      string                `json:"action"`
	ID          string                `json:"id,omitempty"`
	ChannelID   string                `json:"channelId,omitempty"`
	RemoveFiles bool                  `json:"removeFiles,omitempty"`
	Create      *bot.CreateInput      `json:"create,omitempty"`
	Update      *bot.UpdateInput      `json:"update,omitempty"`
	Files       *bot.FilesUpdate      `json:"files,omitempty"`
	LookAround  *bot.LookAroundUpdate `json:"lookAround,omitempty"`
	Channel     *bot.ChannelSaveInput `json:"channel,omitempty"`
}

type BotReply struct {
	RequestID string          `json:"requestId"`
	Action    string          `json:"action,omitempty"`
	Bot       *bot.View       `json:"bot,omitempty"`
	Detail    *bot.Detail     `json:"detail,omitempty"`
	Tidy      *bot.TidyResult `json:"tidy,omitempty"`
	Bots      []bot.View      `json:"bots,omitempty"`
}

type AutomationFormResult struct {
	RequestID string           `json:"requestId"`
	View      *automation.View `json:"view,omitempty"`
}

type DesktopReply struct {
	RequestID string `json:"requestId"`
	Token     string `json:"token,omitempty"`
}

type CollaborationResult struct {
	RequestID string `json:"request_id"`
	Result    any    `json:"result,omitempty"`
}

// Commands is a project and agent's command catalog. Untagged messages are from legacy servers.
type Commands struct {
	Agent    string                 `json:"agent,omitempty"`
	Project  string                 `json:"project"`
	Commands []model.ComposerChoice `json:"commands"`
}

// PairedComputer identifies a computer paired with the connected desktop whose
// agents can be used on the desktop's local projects. Pairing links are never
// exposed to phones.
type PairedComputer struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	AgentOnly bool   `json:"agentOnly,omitempty"`
}

// PairedAgentOption describes one selectable agent/account on a paired computer.
type PairedAgentOption struct {
	Agent       string        `json:"agent"`
	ProfileID   string        `json:"profileId"`
	ProfileName string        `json:"profileName,omitempty"`
	Model       string        `json:"model,omitempty"`
	Effort      string        `json:"effort,omitempty"`
	Models      []ModelOption `json:"models,omitempty"`
	Efforts     []string      `json:"efforts,omitempty"`
}

// PairedAgentCatalogReply answers a phone's paired-agents lookup for DeviceID.
type PairedAgentCatalogReply struct {
	RequestID string              `json:"requestId,omitempty"`
	DeviceID  string              `json:"deviceId"`
	Options   []PairedAgentOption `json:"options,omitempty"`
}
