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
	BotID         string
	Channel       bot.ChannelConfig
	Message       InboundMessage
	MappedServer  string
	MappedAgent   string
	Prompt        string
	TurnNote      string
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
	pending  map[int][]pendingReply   // Miya thread ID -> queued outbound replies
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
	}
	m.loadThreads()
	return m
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
				func(st RuntimeStatus) { m.updateStatus(key, st) },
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

func (m *Manager) updateStatus(key string, st RuntimeStatus) {
	m.mu.Lock()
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
	if !AllowedSender(cfg, msg) {
		ctx, cancel := context.WithTimeout(m.parent, 10*time.Second)
		defer cancel()
		_ = rc.adapter.Send(ctx, OutboundReply{
			ChatID:           msg.ChatID,
			ThreadKey:        msg.ThreadKey,
			ReplyToMessageID: msg.MessageID,
			Text:             "This Miya bot only accepts requests from authorized users.",
		})
		return
	}

	prompt, turnNote := FormatUntrustedInbound(msg)
	res, err := host.DispatchExternal(DispatchRequest{
		BotID:        botID,
		Channel:      cfg,
		Message:      msg,
		MappedServer: binding.ServerID,
		MappedAgent:  binding.Agent,
		Prompt:       prompt,
		TurnNote:     turnNote,
	})
	if err != nil {
		ctx, cancel := context.WithTimeout(m.parent, 10*time.Second)
		defer cancel()
		_ = rc.adapter.Send(ctx, OutboundReply{
			ChatID:           msg.ChatID,
			ThreadKey:        msg.ThreadKey,
			ReplyToMessageID: msg.MessageID,
			Text:             fmt.Sprintf("Could not start bot turn: %v", err),
		})
		return
	}

	m.mu.Lock()
	if res.ServerID != "" {
		m.threads[mk] = threadBinding{ServerID: res.ServerID, Agent: res.Agent}
		m.saveThreadsLocked()
	}
	m.pending[res.ThreadID] = append(m.pending[res.ThreadID], pendingReply{
		BotID:        botID,
		ChannelID:    channelID,
		ThreadMapKey: mk,
		Reply: OutboundReply{
			ChatID:           msg.ChatID,
			ThreadKey:        msg.ThreadKey,
			ReplyToMessageID: msg.MessageID,
		},
	})
	m.mu.Unlock()
}

// OnThreadSettled records newly learned ServerIDs and sends any queued reply
// back to the originating external channel when a bot conversation settles.
func (m *Manager) OnThreadSettled(threadID int, serverID, agent, replyText string, failed bool) {
	m.mu.Lock()
	items := m.pending[threadID]
	if len(items) == 0 {
		m.mu.Unlock()
		return
	}
	delete(m.pending, threadID)
	type delivery struct {
		adapter Adapter
		reply   OutboundReply
	}
	var deliveries []delivery
	for _, item := range items {
		if serverID != "" {
			m.threads[item.ThreadMapKey] = threadBinding{ServerID: serverID, Agent: agent}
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
	if serverID != "" {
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
