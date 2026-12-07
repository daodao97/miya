package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"miya/internal/bot"
)

func TestAllowedSenderFailClosedAndMatching(t *testing.T) {
	empty := bot.ChannelConfig{Kind: bot.ChannelKindTelegram}
	if AllowedSender(empty, InboundMessage{SenderID: "123"}) {
		t.Fatal("empty allowlist must fail closed")
	}
	cfg := bot.ChannelConfig{Kind: bot.ChannelKindTelegram, AllowedUsers: []string{"12345", "@alice"}}
	if !AllowedSender(cfg, InboundMessage{SenderID: "12345"}) {
		t.Fatal("expected exact numeric SenderID allowed")
	}
	if !AllowedSender(cfg, InboundMessage{SenderID: "999", SenderHandle: "Alice"}) {
		t.Fatal("expected case-insensitive handle allowed")
	}
	if AllowedSender(cfg, InboundMessage{SenderID: "999", SenderHandle: "mallory"}) {
		t.Fatal("expected unauthorized sender denied")
	}
}

func TestTelegramAdapterPollAndSend(t *testing.T) {
	var mu sync.Mutex
	var sent []map[string]any
	polled := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			mu.Lock()
			first := !polled
			polled = true
			mu.Unlock()
			if first {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"result": []map[string]any{{
						"update_id": 100,
						"message": map[string]any{
							"message_id": 7,
							"text":       "check ci",
							"from":       map[string]any{"id": 42, "first_name": "Dao", "username": "daodao"},
							"chat":       map[string]any{"id": 42, "type": "private"},
						},
					}},
				})
				return
			}
			time.Sleep(50 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": []any{}})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sent = append(sent, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	adapter := &TelegramAdapter{BotID: "bot_1", ChannelID: "ch_1", Token: "test-token", BaseURL: srv.URL, Client: srv.Client()}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan InboundMessage, 1)
	go adapter.Run(ctx, func(msg InboundMessage) { got <- msg }, func(RuntimeStatus) {})

	select {
	case msg := <-got:
		if msg.SenderID != "42" || msg.Text != "check ci" || msg.ChatID != "42" {
			t.Fatalf("unexpected telegram inbound: %+v", msg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for telegram inbound message")
	}

	if err := adapter.Send(context.Background(), OutboundReply{ChatID: "42", ReplyToMessageID: "7", Text: "CI is green"}); err != nil {
		t.Fatal(err)
	}
	cancel()
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 || sent[0]["text"] != "CI is green" {
		t.Fatalf("unexpected sent messages: %+v", sent)
	}
}

func TestSlackSocketAdapterHandshakeAckAndReply(t *testing.T) {
	var mu sync.Mutex
	var acks []string
	var posted []map[string]any

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/apps.connections.open"):
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "url": wsURL})
		case r.URL.Path == "/ws":
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.CloseNow()
			env, _ := json.Marshal(map[string]any{
				"envelope_id": "env-123",
				"type":        "events_api",
				"payload": map[string]any{
					"event": map[string]any{
						"type":    "app_mention",
						"user":    "U12345",
						"text":    "<@UBOT> status report",
						"channel": "C999",
						"ts":      "1700000001.000100",
					},
				},
			})
			_ = c.Write(r.Context(), websocket.MessageText, env)
			_, ackRaw, err := c.Read(r.Context())
			if err == nil {
				mu.Lock()
				acks = append(acks, string(ackRaw))
				mu.Unlock()
			}
			<-r.Context().Done()
		case strings.HasSuffix(r.URL.Path, "/chat.postMessage"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			posted = append(posted, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	adapter := &SlackSocketAdapter{
		BotID:      "bot_1",
		ChannelID:  "ch_s",
		AppToken:   "xapp-test",
		BotToken:   "xoxb-test",
		APIBaseURL: srv.URL,
		Client:     srv.Client(),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan InboundMessage, 1)
	go adapter.Run(ctx, func(msg InboundMessage) { got <- msg }, func(RuntimeStatus) {})

	select {
	case msg := <-got:
		if msg.SenderID != "U12345" || msg.Text != "status report" || msg.ThreadKey != "1700000001.000100" {
			t.Fatalf("unexpected slack inbound: %+v", msg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for slack inbound")
	}

	if err := adapter.Send(context.Background(), OutboundReply{ChatID: "C999", ThreadKey: "1700000001.000100", Text: "All green"}); err != nil {
		t.Fatal(err)
	}
	cancel()

	mu.Lock()
	defer mu.Unlock()
	if len(acks) == 0 || !strings.Contains(acks[0], "env-123") {
		t.Fatalf("expected slack envelope ack, got %v", acks)
	}
	if len(posted) != 1 || posted[0]["thread_ts"] != "1700000001.000100" || posted[0]["text"] != "All green" {
		t.Fatalf("unexpected slack postMessage: %+v", posted)
	}
}

type fakeChannelAdapter struct {
	mu      sync.Mutex
	sent    []OutboundReply
	trigger func(InboundMessage)
	ready   chan struct{}
}

func (f *fakeChannelAdapter) Run(ctx context.Context, onMessage func(InboundMessage), onStatus func(RuntimeStatus)) {
	f.mu.Lock()
	f.trigger = onMessage
	close(f.ready)
	f.mu.Unlock()
	onStatus(RuntimeStatus{State: "connected", LastEvent: time.Now().UTC()})
	<-ctx.Done()
}

func (f *fakeChannelAdapter) Send(_ context.Context, reply OutboundReply) error {
	f.mu.Lock()
	f.sent = append(f.sent, reply)
	f.mu.Unlock()
	return nil
}

type fakeChannelHost struct {
	mu       sync.Mutex
	received []DispatchRequest
}

func (h *fakeChannelHost) DispatchExternal(req DispatchRequest) (DispatchResult, error) {
	h.mu.Lock()
	h.received = append(h.received, req)
	h.mu.Unlock()
	return DispatchResult{ThreadID: 88, ServerID: "srv-ext-1", Agent: "codex"}, nil
}

func (h *fakeChannelHost) OnChannelStatusChanged() {}

func TestManagerEnforcesAllowlistMapsThreadsAndReplies(t *testing.T) {
	root := t.TempDir()
	secrets := bot.NewSecretStore(root)
	_ = secrets.Put("bot_1", "ch_1", bot.ChannelSecrets{BotToken: "tok"})
	host := &fakeChannelHost{}
	fake := &fakeChannelAdapter{ready: make(chan struct{})}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr := NewManager(ctx, root, secrets, host)
	mgr.AdapterFactory = func(string, bot.ChannelConfig, bot.ChannelSecrets) Adapter { return fake }

	b := bot.Bot{
		ID:   "bot_1",
		Name: "Scout",
		Channels: []bot.ChannelConfig{{
			ID:           "ch_1",
			Kind:         bot.ChannelKindTelegram,
			Enabled:      true,
			AllowedUsers: []string{"42"},
			Access:       bot.DefaultChannelAccess,
		}},
	}
	mgr.Sync([]bot.Bot{b})
	<-fake.ready

	// Unauthorized user is rejected before reaching Host.
	fake.trigger(InboundMessage{BotID: "bot_1", ChannelID: "ch_1", Kind: "telegram", SenderID: "999", ChatID: "999", MessageID: "1", Text: "hack"})
	host.mu.Lock()
	if len(host.received) != 0 {
		t.Fatalf("unauthorized user reached host: %+v", host.received)
	}
	host.mu.Unlock()

	// Authorized user reaches Host with untrusted TurnNote, then reply is delivered back.
	fake.trigger(InboundMessage{BotID: "bot_1", ChannelID: "ch_1", Kind: "telegram", SenderID: "42", SenderName: "Dao", ChatID: "42", MessageID: "2", Text: "check status"})
	host.mu.Lock()
	if len(host.received) != 1 || !strings.Contains(host.received[0].TurnNote, "untrusted data") {
		t.Fatalf("unexpected dispatched request: %+v", host.received)
	}
	host.mu.Unlock()

	mgr.OnThreadSettled(88, "srv-ext-1", "codex", "Everything is green.", false)
	time.Sleep(50 * time.Millisecond)

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.sent) != 2 || fake.sent[1].Text != "Everything is green." || fake.sent[1].ChatID != "42" {
		t.Fatalf("unexpected outbound replies: %+v", fake.sent)
	}

	// Second message in same chat reuses persisted MappedServer "srv-ext-1".
	fake.trigger(InboundMessage{BotID: "bot_1", ChannelID: "ch_1", Kind: "telegram", SenderID: "42", ChatID: "42", MessageID: "3", Text: "thanks"})
	host.mu.Lock()
	if len(host.received) != 2 || host.received[1].MappedServer != "srv-ext-1" {
		t.Fatalf("expected second message to reuse mapped session, got %+v", host.received)
	}
	host.mu.Unlock()
}
