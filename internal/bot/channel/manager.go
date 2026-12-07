package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"miya/internal/bot"
	"miya/internal/fsutil"
)

const threadMapFileName = "channel-threads.json"

// DispatchRequest is delivered by the channel manager to the Miya controller
// when an authorized external message arrives.
type DispatchRequest struct {
	BotID        string
	Channel      bot.ChannelConfig
	Message      InboundMessage
	UseHomeChat  bool
	MappedServer string
	MappedAgent  string
	Prompt       string
	TurnNote     string
}

// DispatchResult is returned by the Miya controller after submitting the turn.
type DispatchResult struct {
	ThreadID int
	ServerID string
	Agent    string
}

// Host connects Manager to Miya's background service controller.
type Host interface {
	DispatchExternal(req DispatchRequest) (DispatchResult, error)
	OnChannelStatusChanged()
}

type threadBinding struct {
	ServerID string `json:"serverId"`
	Agent    string `json:"agent,omitempty"`
}

type pendingReply struct {
	BotID        string
	ChannelID    string
	ThreadMapKey string
	Reply        OutboundReply
}

type runningChannel struct {
	key        string
	configHash string
	adapter    Adapter
	cancel     context.CancelFunc
}

// Manager supervises outbound channel adapters for all bots, enforces
// Who-can-ask allowlists, persists external-thread <-> Miya-session mappings,
// and delivers completed assistant replies back to the originating platform.
type Manager struct {
	mu      sync.Mutex
	parent  context.Context
	root    string
	secrets *bot.SecretStore
	host    Host

	// Optional factory override for unit tests.
	AdapterFactory func(botID string, cfg bot.ChannelConfig, sec bot.ChannelSecrets) Adapter

	running  map[string]*runningChannel // botID/channelID -> running
	configs  map[string]bot.ChannelConfig
	statuses map[string]RuntimeStatus
	threads  map[string]threadBinding // botID/channelID/chatID/threadKey -> binding
	pending  map[int][]pendingReply   // Miya thread ID -> queued outbound replies for active external turn
	awaiting map[int][]pendingReply   // Miya thread ID -> outbound reply targets waiting for delegated/follow-up continuations
	isolated map[int]bool             // Miya thread IDs created for isolated external chats/groups
}

func NewManager(ctx context.Context, root string, secrets *bot.SecretStore, host Host) *Manager {
	if ctx == nil {
		ctx = context.Background()
	}
	m := &Manager{
		parent:   ctx,
		root:     root,
		secrets:  secrets,
		host:     host,
		running:  map[string]*runningChannel{},
		configs:  map[string]bot.ChannelConfig{},
		statuses: map[string]RuntimeStatus{},
		threads:  map[string]threadBinding{},
		pending:  map[int][]pendingReply{},
		awaiting: map[int][]pendingReply{},
		isolated: map[int]bool{},
	}
	m.loadThreads()
	return m
}

// IsIsolatedThread reports whether threadID was created for an isolated
// external chat/group so it should never overwrite the bot's primary Home Chat.
func (m *Manager) IsIsolatedThread(threadID int) bool {
	if m == nil || threadID == 0 {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.isolated[threadID]
}

func chanKey(botID, channelID string) string { return botID + "/" + channelID }

func mapKey(botID, channelID, chatID, threadKey string) string {
	return botID + "/" + channelID + "/" + chatID + "/" + threadKey
}

func (m *Manager) loadThreads() {
	if m.root == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(m.root, threadMapFileName))
	if err != nil {
		return
	}
	var loaded map[string]threadBinding
	if json.Unmarshal(raw, &loaded) == nil && loaded != nil {
		m.threads = loaded
	}
}

func (m *Manager) saveThreadsLocked() {
	if m.root == "" {
		return
	}
	_ = fsutil.WritePrivateJSON(filepath.Join(m.root, threadMapFileName), m.threads)
}

func configFingerprint(cfg bot.ChannelConfig, sec bot.ChannelSecrets) string {
	data, _ := json.Marshal(struct {
		C bot.ChannelConfig
		S bot.ChannelSecrets
	}{cfg, sec})
	return string(data)
}

func (m *Manager) makeAdapter(botID string, cfg bot.ChannelConfig, sec bot.ChannelSecrets) Adapter {
	if m.AdapterFactory != nil {
		return m.AdapterFactory(botID, cfg, sec)
	}
	switch cfg.Kind {
	case bot.ChannelKindTelegram:
		return &TelegramAdapter{BotID: botID, ChannelID: cfg.ID, Token: sec.BotToken}
	case bot.ChannelKindSlack:
		return &SlackSocketAdapter{BotID: botID, ChannelID: cfg.ID, AppToken: sec.AppToken, BotToken: sec.BotToken}
	case bot.ChannelKindWebot:
		return &WebotAdapter{BotID: botID, ChannelID: cfg.ID, BaseURL: cfg.BaseURL, Token: sec.BotToken}
	default:
		return nil
	}
}

// Sync reconciles running channel adapters against the current bot list.
func (m *Manager) Sync(bots []bot.Bot) {
	m.mu.Lock()
	defer m.mu.Unlock()

	wanted := map[string]bool{}
	for _, b := range bots {
		for _, ch := range b.Channels {
			key := chanKey(b.ID, ch.ID)
			m.configs[key] = ch
			if !ch.Enabled || b.Paused {
				if cur, ok := m.running[key]; ok {
					cur.cancel()
					delete(m.running, key)
				}
				m.statuses[key] = RuntimeStatus{State: "off"}
				continue
			}
			wanted[key] = true
			var sec bot.ChannelSecrets
			if m.secrets != nil {
				sec, _ = m.secrets.Get(b.ID, ch.ID)
			}
			fp := configFingerprint(ch, sec)
			if cur, ok := m.running[key]; ok && cur.configHash == fp {
				continue
			}
			if cur, ok := m.running[key]; ok {
				cur.cancel()
				delete(m.running, key)
			}
			adapter := m.makeAdapter(b.ID, ch, sec)
			if adapter == nil {
				m.statuses[key] = RuntimeStatus{State: "error", Error: "Unsupported channel kind"}
				continue
			}
			runCtx, cancel := context.WithCancel(m.parent)
			rc := &runningChannel{key: key, configHash: fp, adapter: adapter, cancel: cancel}
			m.running[key] = rc
			m.statuses[key] = RuntimeStatus{State: "connecting"}
			botID, channelID := b.ID, ch.ID
			go adapter.Run(runCtx,
				func(msg InboundMessage) { m.handleInbound(botID, channelID, msg) },
				func(st RuntimeStatus) { m.updateStatus(key, rc, st) },
			)
		}
	}
	for key, cur := range m.running {
		if !wanted[key] {
			cur.cancel()
			delete(m.running, key)
			delete(m.statuses, key)
			delete(m.configs, key)
		}
	}
}

// Stop terminates all running channel adapters.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, cur := range m.running {
		cur.cancel()
		delete(m.running, key)
	}
}

// HasActive reports whether at least one outbound channel adapter is running.
func (m *Manager) HasActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.running) > 0
}

// StatusesForBot returns combined config + live status rows for one bot.
func (m *Manager) StatusesForBot(b bot.Bot) []bot.ChannelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]bot.ChannelStatus, 0, len(b.Channels))
	for _, ch := range b.Channels {
		key := chanKey(b.ID, ch.ID)
		st := m.statuses[key]
		if st.State == "" {
			st.State = "off"
		}
		hasToken := m.secrets != nil && m.secrets.HasToken(b.ID, ch.ID)
		out = append(out, bot.ChannelStatus{
			ChannelConfig: ch,
			HasToken:      hasToken,
			State:         st.State,
			Error:         st.Error,
			LastEvent:     st.LastEvent,
		})
	}
	return out
}

func (m *Manager) updateStatus(key string, rc *runningChannel, st RuntimeStatus) {
	m.mu.Lock()
	if m.running[key] != rc {
		m.mu.Unlock()
		return
	}
	prev := m.statuses[key]
	m.statuses[key] = st
	host := m.host
	m.mu.Unlock()
	if host != nil && (prev.State != st.State || prev.Error != st.Error) {
		host.OnChannelStatusChanged()
	}
}

func (m *Manager) handleInbound(botID, channelID string, msg InboundMessage) {
	key := chanKey(botID, channelID)
	m.mu.Lock()
	cfg, ok := m.configs[key]
	rc := m.running[key]
	mk := mapKey(botID, channelID, msg.ChatID, msg.ThreadKey)
	binding := m.threads[mk]
	host := m.host
	m.mu.Unlock()

	if !ok || rc == nil || host == nil {
		return
	}
	// Silently ignore messages outside the channel's watched chat/group scope.
	if cfg.HasChatScope() && !AllowedChat(cfg, msg) {
		return
	}
	if !AllowedSender(cfg, msg) {
		// In group chats, stay silent for unauthorized senders rather than
		// spamming the group with denial notices.
		if !msg.IsGroup {
			ctx, cancel := context.WithTimeout(m.parent, 10*time.Second)
			defer cancel()
			_ = rc.adapter.Send(ctx, OutboundReply{
				ChatID:           msg.ChatID,
				ChatName:         msg.ChatName,
				ThreadKey:        msg.ThreadKey,
				ReplyToMessageID: msg.MessageID,
				IsGroup:          msg.IsGroup,
				Text:             "This Miya bot only accepts requests from authorized users.",
			})
		}
		return
	}

	useHome := ShouldUseHomeChat(cfg, msg)
	mappedServer, mappedAgent := "", ""
	if !useHome {
		mappedServer, mappedAgent = binding.ServerID, binding.Agent
	}
	prompt, turnNote := FormatUntrustedInbound(msg)
	res, err := host.DispatchExternal(DispatchRequest{
		BotID:        botID,
		Channel:      cfg,
		Message:      msg,
		UseHomeChat:  useHome,
		MappedServer: mappedServer,
		MappedAgent:  mappedAgent,
		Prompt:       prompt,
		TurnNote:     turnNote,
	})
	if err != nil {
		ctx, cancel := context.WithTimeout(m.parent, 10*time.Second)
		defer cancel()
		_ = rc.adapter.Send(ctx, OutboundReply{
			ChatID:           msg.ChatID,
			ChatName:         msg.ChatName,
			ThreadKey:        msg.ThreadKey,
			ReplyToMessageID: msg.MessageID,
			IsGroup:          msg.IsGroup,
			MentionName:      msg.SenderName,
			MentionID:        msg.SenderID,
			Text:             fmt.Sprintf("Could not start bot turn: %v", err),
		})
		return
	}

	m.mu.Lock()
	if !useHome {
		m.isolated[res.ThreadID] = true
		if res.ServerID != "" {
			m.threads[mk] = threadBinding{ServerID: res.ServerID, Agent: res.Agent}
			m.saveThreadsLocked()
		}
	}
	pendingMapKey := mk
	if useHome {
		pendingMapKey = ""
	}
	m.pending[res.ThreadID] = append(m.pending[res.ThreadID], pendingReply{
		BotID:        botID,
		ChannelID:    channelID,
		ThreadMapKey: pendingMapKey,
		Reply: OutboundReply{
			ChatID:           msg.ChatID,
			ChatName:         msg.ChatName,
			ThreadKey:        msg.ThreadKey,
			ReplyToMessageID: msg.MessageID,
			IsGroup:          msg.IsGroup,
			MentionName:      msg.SenderName,
			MentionID:        msg.SenderID,
		},
	})
	m.mu.Unlock()
}

// OnThreadSettled records newly learned ServerIDs and sends any queued reply
// back to the originating external channel when a bot conversation settles.
func (m *Manager) OnThreadSettled(threadID int, serverID, agent, replyText string, failed bool) {
	m.OnThreadSettledWithContinuation(threadID, serverID, agent, replyText, failed, false, false)
}

// OnThreadSettledWithContinuation delivers replies for active external turns
// and, when the bot delegated async tasks or scheduled a follow-up, keeps the
// originating external reply targets so delegation/follow-up continuation turns
// also deliver their final answers back to the originating chat. Unrelated
// local desktop turns (isContinuation=false with no pending external turn) are
// never forwarded to external channels.
func (m *Manager) OnThreadSettledWithContinuation(threadID int, serverID, agent, replyText string, failed, isContinuation, hasPendingWork bool) {
	m.mu.Lock()
	var items []pendingReply
	fromPending := len(m.pending[threadID]) > 0
	if fromPending {
		items = m.pending[threadID]
		delete(m.pending, threadID)
		if hasPendingWork {
			m.awaiting[threadID] = mergeAwaitingReplies(m.awaiting[threadID], items)
		} else {
			delete(m.awaiting, threadID)
		}
	} else if isContinuation && len(m.awaiting[threadID]) > 0 {
		items = append([]pendingReply(nil), m.awaiting[threadID]...)
		if hasPendingWork {
			for i := range m.awaiting[threadID] {
				m.awaiting[threadID][i].Reply.DeliverySeq++
			}
		} else {
			delete(m.awaiting, threadID)
		}
	} else {
		if !hasPendingWork {
			delete(m.awaiting, threadID)
		}
		m.mu.Unlock()
		return
	}
	type delivery struct {
		adapter Adapter
		reply   OutboundReply
	}
	var deliveries []delivery
	savedAny := false
	for _, item := range items {
		if serverID != "" && item.ThreadMapKey != "" {
			m.threads[item.ThreadMapKey] = threadBinding{ServerID: serverID, Agent: agent}
			savedAny = true
		}
		if rc := m.running[chanKey(item.BotID, item.ChannelID)]; rc != nil {
			out := item.Reply
			out.Text = replyText
			if out.Text == "" {
				if failed {
					out.Text = "The bot could not complete that request. Check Miya for details."
				} else {
					out.Text = "Done."
				}
			}
			deliveries = append(deliveries, delivery{adapter: rc.adapter, reply: out})
		}
	}
	if savedAny {
		m.saveThreadsLocked()
	}
	m.mu.Unlock()

	for _, d := range deliveries {
		d := d
		go func() {
			ctx, cancel := context.WithTimeout(m.parent, 15*time.Second)
			defer cancel()
			if err := d.adapter.Send(ctx, d.reply); err != nil {
				log.Printf("miya: channel reply send failed: %v", err)
			}
		}()
	}
}

func mergeAwaitingReplies(existing, incoming []pendingReply) []pendingReply {
	out := append([]pendingReply(nil), existing...)
	index := map[string]int{}
	keyOf := func(p pendingReply) string {
		return p.BotID + "\x00" + p.ChannelID + "\x00" + p.Reply.ChatID + "\x00" + p.Reply.ThreadKey
	}
	for i, p := range out {
		index[keyOf(p)] = i
	}
	for _, p := range incoming {
		next := p
		next.Reply.DeliverySeq++
		k := keyOf(next)
		if idx, ok := index[k]; ok {
			out[idx] = next
		} else {
			index[k] = len(out)
			out = append(out, next)
		}
	}
	return out
}
