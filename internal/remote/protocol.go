package remote

import (
	"encoding/json"

	"miya/internal/interaction"
)

// ProtocolVersion is bumped whenever a frame's meaning changes. The phone
// refuses a desktop whose version it does not know.
const ProtocolVersion = 5

// Frame is one line from the desktop to the phone.
//
//	hello   the first frame: Version and Host
//	state   Data is the desktop's projects, its conversations without
//	        messages, and the approvals waiting for an answer
//	thread  Data brings the phone's copy of Thread up to date: its
//	        metadata, the order of its messages and those that changed.
//	        Every frame after hello is compressed (Conn.CompressSends).
//	commands Data is a project's Claude Code slash commands
//	automations Data is the requested automation list and run history
//	automation-run Data acknowledges RequestID with the updated list; Error says why it failed
//	automation-draft / automation-create Data acknowledges RequestID with the draft / saved automation
//	collaboration Data acknowledges RequestID with an on-demand task/API result
//	image   Data is a requested attachment thumbnail
//	sent    answers a send: Thread took the message, or Error says why not
//	ping    keeps an idle connection checked
type Frame struct {
	RequestID string `json:"requestId,omitempty"`
	// SessionID in hello identifies a warm phoneSession on the desktop that can
	// be resumed across brief disconnects via Op:"resume" without resending
	// full state or conversation history.
	SessionID string `json:"sessionId,omitempty"`
	// Seq numbers resumable outbound frames so a reconnecting phone can replay
	// only missed frames since its last received Seq.
	Seq uint64 `json:"seq,omitempty"`
	// AttachmentToken advertises binary attachments in hello. Older peers
	// ignore it and keep sending inline images; the control version is unchanged.
	AttachmentToken string `json:"attachmentToken,omitempty"`
	// PingReply in hello advertises that the desktop immediately replies to
	// client Op:"ping" requests with a Frame{Type:"ping"} for fast foreground
	// liveness probes. Older peers ignore it.
	PingReply bool `json:"pingReply,omitempty"`
	// EchoUDP in hello advertises that the desktop serves UDP echo probes on
	// EchoPort for client-side direct-path packet loss detection.
	EchoUDP bool `json:"echoUDP,omitempty"`
	// DesktopUDP in hello advertises that the desktop serves low-latency
	// encrypted UDP datagrams (over both Tailcat and LAN) for remote desktop
	// media and input.
	DesktopUDP bool `json:"desktopUDP,omitempty"`
	// UpdatedLink in hello informs an already-paired phone when the desktop's
	// DERP relay region changed (for example after configuring a custom DERP)
	// while keeping the same cryptographic identity.
	UpdatedLink string `json:"updatedLink,omitempty"`
	// LANAddrs in hello advertises the desktop's private LAN host:port
	// addresses for authenticated TLS 1.3 direct connections on the same Wi-Fi.
	LANAddrs []string `json:"lanAddrs,omitempty"`
	// Attachment identifies a single-use thumbnail on the private HTTP stream.
	Attachment string          `json:"attachment,omitempty"`
	Type       string          `json:"type"`
	Version    int             `json:"version,omitempty"`
	Host       string          `json:"host,omitempty"`
	Thread     int             `json:"thread,omitempty"`
	Error      string          `json:"error,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
}

// Request is one line from the phone to the desktop.
//
//	subscribe  send Thread's messages, 0 for none; Have lists the
//	           messages the phone holds already
//	send       send Text into Thread, or start a conversation of Agent in
//	           Project when Thread is 0
//	stop       stop Thread's running turn
//	commands   send the Claude Code commands of Project
//	automations send the automation list and run history
//	automation-run run AutomationID now; RequestID correlates the reply
//	automation-draft turn Text into settings for Project and Agent
//	automation-create save Automation; RequestID makes creation safe to retry
//	respond    answer the approval whose ID is Approval, allowing it or not
//
// SendOptions are explicit per-message settings chosen on the phone.
// A nil Options pointer follows desktop defaults; empty values within an
// explicit choice ask the agent to use its own default.
type SendOptions struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
	Policy string `json:"policy"`
}

type Request struct {
	RunKey     string `json:"runKey,omitempty"`
	SessionID  string `json:"sessionId,omitempty"`
	ClientID   string `json:"clientId,omitempty"`
	ClientName string `json:"clientName,omitempty"`
	ClientOS   string `json:"clientOS,omitempty"`
	ResumeSeq  uint64 `json:"resumeSeq,omitempty"`
	AckSeq     uint64 `json:"ackSeq,omitempty"`
	StateDelta bool   `json:"stateDelta,omitempty"`
	// Collaboration is an additive, capability-gated user API. Older peers do
	// not advertise delegationV1 and must never receive this operation.
	Collaboration json.RawMessage `json:"collaboration,omitempty"`
	Automation    json.RawMessage `json:"automation,omitempty"`
	Bot           json.RawMessage `json:"bot,omitempty"`
	Git           json.RawMessage `json:"git,omitempty"`
	DesktopAction string          `json:"desktopAction,omitempty"`
	WindowOnly    bool            `json:"windowOnly,omitempty"`
	// WindowPick asks for a lease that may choose any window or the full
	// desktop. Older desktops ignore it and open the full desktop.
	WindowPick        bool                  `json:"windowPick,omitempty"`
	WindowID          uint32                `json:"windowId,omitempty"`
	WindowPID         int                   `json:"windowPid,omitempty"`
	DesktopToken      string                `json:"desktopToken,omitempty"`
	AutomationID      string                `json:"automationId,omitempty"`
	RequestID         string                `json:"requestId,omitempty"`
	MemoryScope       string                `json:"memoryScope,omitempty"`
	BinaryAttachments bool                  `json:"binaryAttachments,omitempty"`
	Reference         string                `json:"reference,omitempty"`
	ImageSource       string                `json:"imageSource,omitempty"`
	ApprovalVersion   string                `json:"approvalVersion,omitempty"`
	Options           *SendOptions          `json:"options,omitempty"`
	Steer             bool                  `json:"steer,omitempty"`
	QueuedID          int                   `json:"queuedId,omitempty"`
	MessageID         int                   `json:"messageId,omitempty"`
	Response          *interaction.Response `json:"response,omitempty"`
	Result            json.RawMessage       `json:"result,omitempty"`
	Remember          bool                  `json:"remember,omitempty"`
	ReadVersion       uint64                `json:"readVersion,omitempty"`
	// ReadCompletedAtMs acknowledges the completed result received by the phone,
	// independently of APNs registration and its per-device notification version.
	ReadCompletedAtMs int64           `json:"readCompletedAtMs,omitempty"`
	WaitingVersion    int64           `json:"waitingVersion,omitempty"`
	Push              json.RawMessage `json:"push,omitempty"`
	Op                string          `json:"op"`
	Thread            int             `json:"thread"`
	// ServerID is the durable identity; Thread is a desktop-local number.
	// Optional for compatibility with phones that only send Thread.
	ServerID  string `json:"serverId,omitempty"`
	Project          string `json:"project,omitempty"`
	Agent            string `json:"agent,omitempty"`
	ProfileID        string `json:"profileId,omitempty"`
	AgentDeviceID    string `json:"agentDeviceId,omitempty"`
	AgentDeviceName  string `json:"agentDeviceName,omitempty"`
	AgentProfileName string `json:"agentProfileName,omitempty"`
	// A retry identifies the failed session above, independently of its destination.
	TargetAgent     string `json:"targetAgent,omitempty"`
	TargetProfileID string `json:"targetProfileId,omitempty"`
	Text            string `json:"text,omitempty"`
	// Lang is the language a translate request asks for; older desktops
	// ignore it and translate into Simplified Chinese. Model is the model of
	// Agent that translates, its default when empty.
	Lang  string `json:"lang,omitempty"`
	Model string `json:"model,omitempty"`
	// Keys are the translations a translation-lookup asks for
	// (translate.Key).
	Keys []string `json:"keys,omitempty"`
	// Translation is the settings a translation-settings request keeps.
	Translation       json.RawMessage `json:"translation,omitempty"`
	ProjectIconsShown *bool           `json:"projectIconsShown,omitempty"`
	Approval          json.RawMessage `json:"approval,omitempty"`
	Allow             bool            `json:"allow,omitempty"`
	// Images go with a send, as attachments of the message.
	Images []Image `json:"images,omitempty"`
	// Have is what the phone holds of Thread as it subscribes.
	Have []Seen `json:"have,omitempty"`
}

// Seen is a message the phone holds: its ID and its fingerprint.
type Seen struct {
	ID int    `json:"id"`
	FP uint64 `json:"fp"`
}

// Image is a picture a phone attaches to a message.
type Image struct {
	Name string `json:"name"`
	Data []byte `json:"data,omitempty"`
	ID   string `json:"id,omitempty"`
}
