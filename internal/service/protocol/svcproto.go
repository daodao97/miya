// Package protocol is what a window and the background service say over the
// service socket: one JSON Request per line from the window, one Envelope per
// line back. Field names and JSON tags are the wire format between versions.
package protocol

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"time"

	"miya/internal/agent"
	"miya/internal/agent/account"
	"miya/internal/agent/cliupdate"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/agentui"
	"miya/internal/appdir"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	projectmodel "miya/internal/project/model"
	"miya/internal/translate"
)

const Version = 2

type Request struct {
	Context context.Context `json:"-"`
	ID      int64           `json:"id,omitempty"`
	Op      string          `json:"op"`
	Args    json.RawMessage `json:"args,omitempty"`

	// Only the server may attach the return stream of an agent connection.
	AgentStream AgentStream `json:"-"`
}

type Envelope struct {
	AgentEvent   *AgentEvent     `json:"agentEvent,omitempty"`
	ID           int64           `json:"id,omitempty"`
	Result       json.RawMessage `json:"result,omitempty"`
	Error        string          `json:"error,omitempty"`
	Event        string          `json:"event,omitempty"`
	State        *State          `json:"state,omitempty"`
	Messages     *ThreadMessages `json:"messages,omitempty"`
	Draft        *Draft          `json:"draft,omitempty"`
	PanelRequest *PanelRequest   `json:"panelRequest,omitempty"`
}

type AgentSessionState struct {
	Binary, Problem, Model, Effort string
	Catalog                        map[string]agent.SessionMetadata `json:"catalog,omitempty"`
}

type Answer struct {
	ID       json.RawMessage      `json:"id"`
	Response interaction.Response `json:"response"`
}

// State is everything a window shows but the messages.
type State struct {
	TurnControls       bool                       `json:"turnControls,omitempty"`
	AgentUIs           []agentui.Meta             `json:"agentUIs,omitempty"`
	Antigravity        *AgentSessionState         `json:"antigravity,omitempty"`
	Collaboration      *model.CollaborationStatus `json:"collaboration,omitempty"`
	MemoryRevision     uint64                     `json:"memoryRevision,omitempty"`
	BotsRevision       uint64                     `json:"botsRevision,omitempty"`
	AutomationRevision uint64                     `json:"automationRevision,omitempty"`
	Bots               []bot.View                 `json:"bots,omitempty"`
	// TranslationRevision counts the replies translated (translationLookup).
	TranslationRevision uint64 `json:"translationRevision,omitempty"`
	// Translation is how replies translate (translationSettings sets it),
	// Translating the keys of the translations under way.
	Translation        *translate.Settings    `json:"translation,omitempty"`
	Translating        []string               `json:"translating,omitempty"`
	ReferenceSource    string                 `json:"referenceSource"`
	FastMode           bool                   `json:"fastMode"`
	Cwd                string                 `json:"cwd"`
	Projects           []projectmodel.Project `json:"projects"`
	ProjectIconsShown  *bool                  `json:"projectIconsShown,omitempty"`
	ProjectBusy        map[string]bool        `json:"projectBusy,omitempty"`
	Threads            []model.Thread         `json:"threads"`
	Approvals          []interaction.Request  `json:"approvals"`
	Status             string                 `json:"status"`
	HistoryStatus      string                 `json:"historyStatus"`
	Ready              bool                   `json:"ready"`
	Models             []LegacyModel          `json:"models"`
	Model              string                 `json:"model"`
	Effort             string                 `json:"effort"`
	PermissionPolicy   string                 `json:"permissionPolicy"`
	Locale             string                 `json:"locale"`
	ClaudeCommand      string                 `json:"claudeCommand"`
	ClaudeError        string                 `json:"claudeError"`
	ClaudeBinary       string                 `json:"claudeBinary"`
	ClaudeArgs         []string               `json:"claudeArgs"`
	ClaudeEnv          []string               `json:"claudeEnv"`
	ClaudeModel        string                 `json:"claudeModel"`
	ClaudeEffort       string                 `json:"claudeEffort"`
	ClaudeDefaultModel string                 `json:"claudeDefaultModel"`
	ClaudeModels       []ClaudeModel          `json:"claudeModels,omitempty"`
	PiCommand          string                 `json:"piCommand,omitempty"`
	PiError            string                 `json:"piError,omitempty"`
	PiBinary           string                 `json:"piBinary,omitempty"`
	PiArgs             []string               `json:"piArgs,omitempty"`
	PiEnv              []string               `json:"piEnv,omitempty"`
	PiModel            string                 `json:"piModel,omitempty"`
	PiEffort           string                 `json:"piEffort,omitempty"`
	// Providers are those configured in Miya, never their keys, and
	// ProviderUse the one each agent uses.
	Providers     []provider.View   `json:"providers,omitempty"`
	ProviderUse   map[string]string `json:"providerUse,omitempty"`
	ProviderError string            `json:"providerError,omitempty"`
	// Profiles are credential-free execution identity views synchronized to
	// windows and mobile clients.
	Profiles        []profile.View    `json:"profiles,omitempty"`
	ProfileDefaults map[string]string `json:"profileDefaults,omitempty"`
	ProfileError    string            `json:"profileError,omitempty"`
	MemoryProfileID string            `json:"memoryProfileId,omitempty"`
	// AgentUpdates is discovered and executed on the service host.
	AgentUpdates     map[string]cliupdate.Info `json:"agentUpdates,omitempty"`
	AgentEnvironment cliupdate.Environment     `json:"agentEnvironment,omitempty"`
	// AgentAccounts records which agents have usable credentials on this host.
	AgentAccounts map[string]bool `json:"agentAccounts"`
	// AgentEnabled holds the agents the user turned on or off.
	AgentEnabled map[string]bool     `json:"agentEnabled,omitempty"`
	Account      account.Display     `json:"account"`
	AccountReset account.ResetAction `json:"accountReset"`
	QuotaLimits  account.Limits      `json:"quotaLimits"`
	QuotaStatus  string              `json:"quotaStatus"`
	Phone        PhoneStatus         `json:"phone"`

	ProjectThreads map[string][]model.Thread `json:"projectThreads,omitempty"`
	DesktopUnread  map[string]int64          `json:"desktopUnread,omitempty"`

	// Waiting are the conversations that wait for the person, by the key of
	// DesktopUnread, each with what it waits for.
	Waiting         map[string]string `json:"waiting,omitempty"`
	WaitingVersions map[string]int64  `json:"waitingVersions,omitempty"`
}

// ThreadMessages updates a conversation's messages: Order lists them all by
// ID, Changed has those the window does not have as they are now. Reset
// drops what the window had first.
type ThreadMessages struct {
	Thread  int             `json:"thread"`
	Order   []int           `json:"order"`
	Changed []model.Message `json:"changed,omitempty"`
	Reset   bool            `json:"reset,omitempty"`
}

type Draft struct {
	Thread      int      `json:"thread"`
	Text        string   `json:"text"`
	Attachments []string `json:"attachments,omitempty"`
}

type Hello struct {
	Release    string    `json:"release,omitempty"`
	SelfUpdate bool      `json:"selfUpdate,omitempty"`
	Remote     bool      `json:"remote,omitempty"`
	Version    int       `json:"version"`
	Exe        string    `json:"exe"`
	ExeTime    time.Time `json:"exeTime"`
	PID        int       `json:"pid"`
	Busy       bool      `json:"busy"`
}

type ThreadValue struct {
	Thread int    `json:"thread"`
	Value  string `json:"value"`
}

type TaskAction struct {
	Thread       int
	Task, Action string
}

type Respond struct {
	Remember bool            `json:"remember,omitempty"`
	ID       json.RawMessage `json:"id"`
	Result   any             `json:"result"`
}

type Queued struct {
	Thread int `json:"thread"`
	ID     int `json:"id"`
}

type Rewind struct {
	Thread       int    `json:"thread"`
	Message      int    `json:"message"`
	Text         string `json:"text"`
	RestoreFiles bool   `json:"restoreFiles,omitempty"`
}

type RestorePreviewRequest struct {
	Thread  int `json:"thread"`
	Message int `json:"message"`
}

type RestorePreview struct {
	Available     bool     `json:"available"`
	Files         []string `json:"files,omitempty"`
	BlockedReason string   `json:"blockedReason,omitempty"`
}

type ForkRequest struct {
	Thread  int `json:"thread"`
	Message int `json:"message,omitempty"`
}

type AsideRequest struct {
	Thread   int    `json:"thread"`
	Question string `json:"question"`
}

type Command struct {
	Thread  int    `json:"thread"`
	Agent   string `json:"agent"`
	Command string `json:"command"`
	Policy  string `json:"policy"`
}

type CommandResult struct {
	FastMode bool   `json:"fastMode"`
	Thread   int    `json:"thread"`
	Message  string `json:"message"`
}

type ProjectRequest struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

type WorkspaceResult struct {
	Cwd   string `json:"cwd,omitempty"`
	Error string `json:"error,omitempty"`
}

// Socket is in appdir.Dir unless that path is too long for a socket.
func Socket() string {
	p := filepath.Join(appdir.Dir(), "service.sock")
	if len(p) < 100 {
		return p
	}
	h := fnv.New32a()
	h.Write([]byte(p))
	return filepath.Join(os.TempDir(), fmt.Sprintf("miya-%d", os.Getuid()), fmt.Sprintf("%x.sock", h.Sum32()))
}

// MessageFingerprint changes whenever what a window shows of a message does,
// cheaply enough to compute for a whole conversation on every update.
func MessageFingerprint(m model.Message) uint64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%s|%s|%s|%s|%s|%d|%d|%d|%d|%d|", m.Role, m.Kind, m.Status, m.ItemID, m.TurnID, len(m.Content), m.SentAtMs, m.StartedAtMs, m.CompletedAtMs, len(m.Images))
	head, tail := m.Content, m.Content
	if len(head) > 64 {
		head, tail = head[:64], tail[len(tail)-64:]
	}
	h.Write([]byte(head))
	h.Write([]byte(tail))
	h.Write([]byte(m.HandoffTitle))
	if m.Presentation != nil {
		b, _ := json.Marshal(m.Presentation)
		h.Write(b)
	}
	if len(m.Delegations) > 0 {
		b, _ := json.Marshal(m.Delegations)
		h.Write(b)
	}
	if m.Memory != nil {
		b, _ := json.Marshal(m.Memory)
		h.Write(b)
	}
	if m.QuestionAnswer != nil {
		b, _ := json.Marshal(m.QuestionAnswer)
		h.Write(b)
	}
	for _, image := range m.Images {
		fmt.Fprintf(h, "|%d:", len(image))
		h.Write([]byte(image))
	}
	if len(m.Parts) > 0 {
		data, _ := json.Marshal(m.Parts)
		h.Write(data)
	}
	for _, p := range m.Plan {
		h.Write([]byte(p.Status + "|" + p.Step))
	}
	for _, a := range m.Agents {
		fmt.Fprintf(h, "|%s|%s|%s|%s|%d", a.ID, a.Name, a.Status, a.Detail, a.Steps)
	}
	if m.Item != nil {
		fmt.Fprintf(h, "|%d", len(m.Item.Changes))
	}
	return h.Sum64()
}

// ClientIdentity is optionally sent by remote desktop clients inside "hello"
// and AgentHelloOp so the host computer can show which device is connected.
type ClientIdentity struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name,omitempty"`
	OS    string `json:"os,omitempty"`
	Kind  string `json:"kind,omitempty"`
	Probe bool   `json:"probe,omitempty"`
}

// RemoteConnection describes a currently connected external device (phone,
// remote desktop workspace, or paired agent client).
type RemoteConnection struct {
	ID          string `json:"id"`
	ClientID    string `json:"clientId,omitempty"`
	Name        string `json:"name,omitempty"`
	Kind        string `json:"kind"`
	Scope       string `json:"scope"`
	OS          string `json:"os,omitempty"`
	Transport   string `json:"transport,omitempty"`
	RemoteAddr  string `json:"remoteAddr,omitempty"`
	Activity    string `json:"activity,omitempty"`
	ConnectedAt int64  `json:"connectedAt"`
	LastSeenAt  int64  `json:"lastSeenAt"`
}

// RemoteHistoryEntry summarizes past remote connections from one peer+scope.
type RemoteHistoryEntry struct {
	Key              string   `json:"key"`
	ClientID         string   `json:"clientId,omitempty"`
	Name             string   `json:"name,omitempty"`
	Kind             string   `json:"kind"`
	Scope            string   `json:"scope"`
	OS               string   `json:"os,omitempty"`
	Transport        string   `json:"transport,omitempty"`
	RemoteAddr       string   `json:"remoteAddr,omitempty"`
	Agents           []string `json:"agents,omitempty"`
	Connections      int      `json:"connections"`
	FirstConnectedAt int64    `json:"firstConnectedAt"`
	LastConnectedAt  int64    `json:"lastConnectedAt"`
	LastDurationSec  int64    `json:"lastDurationSec,omitempty"`
}

// PhoneStatus is what the settings show of the phone connection; the
// service sends it to its windows.
type PhoneStatus struct {
	AgentSharingSupported bool                 `json:"agentSharingSupported,omitempty"`
	AgentEnabled          bool                 `json:"agentEnabled,omitempty"`
	AgentBusy             bool                 `json:"agentBusy,omitempty"`
	AgentLink             string               `json:"agentLink,omitempty"`
	AgentMessage          string               `json:"agentMessage,omitempty"`
	Enabled               bool                 `json:"enabled,omitempty"`
	Busy                  bool                 `json:"busy,omitempty"`
	Link                  string               `json:"link,omitempty"`
	Peers                 int                  `json:"peers,omitempty"`
	Message               string               `json:"message,omitempty"`
	ActiveConnections     []RemoteConnection   `json:"activeConnections,omitempty"`
	ConnectionHistory     []RemoteHistoryEntry `json:"connectionHistory,omitempty"`
}
