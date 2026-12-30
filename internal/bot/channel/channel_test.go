package channel

import (
	"context"
	"encoding/json"
	"fmt"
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
	// Mutable display name (SenderName) must NEVER bypass AllowedUsers on Telegram or Slack.
	if AllowedSender(cfg, InboundMessage{Kind: bot.ChannelKindTelegram, SenderID: "999", SenderHandle: "mallory", SenderName: "12345"}) {
		t.Fatal("Telegram SenderName matching allowed SenderID must be denied")
	}
	if AllowedSender(cfg, InboundMessage{Kind: bot.ChannelKindTelegram, SenderID: "999", SenderHandle: "mallory", SenderName: "@alice"}) {
		t.Fatal("Telegram SenderName matching allowed @handle must be denied")
	}
	slackCfg := bot.ChannelConfig{Kind: bot.ChannelKindSlack, AllowedUsers: []string{"U12345", "@bob"}}
	if AllowedSender(slackCfg, InboundMessage{Kind: bot.ChannelKindSlack, SenderID: "U99999", SenderName: "U12345"}) {
		t.Fatal("Slack SenderName matching allowed SenderID must be denied")
	}
	if !AllowedSender(slackCfg, InboundMessage{Kind: bot.ChannelKindSlack, SenderID: "U12345", SenderName: "Any Name"}) {
		t.Fatal("Slack verified SenderID must be allowed")
	}
}

func TestTelegramAdapterScrubsTokenFromErrors(t *testing.T) {
	secret := "123456:SUPER-SECRET-TG-TOKEN"
	// Closed server triggers a *url.Error whose raw error contains the full API URL with token.
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := srv.URL
	srv.Close()

	adapter := &TelegramAdapter{BotID: "bot_1", ChannelID: "ch_1", Token: secret, BaseURL: closedURL, Client: srv.Client()}
	if _, err := adapter.poll(context.Background(), 0); err == nil {
		t.Fatal("expected poll error on closed server")
	} else if strings.Contains(err.Error(), secret) {
		t.Fatalf("poll error leaked telegram token: %q", err.Error())
	}
	if err := adapter.Send(context.Background(), OutboundReply{ChatID: "42", Text: "hi"}); err == nil {
		t.Fatal("expected send error on closed server")
	} else if strings.Contains(err.Error(), secret) {
		t.Fatalf("send error leaked telegram token: %q", err.Error())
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
	ctx, cancel := context.WithCancel(t.Context())
	ack := make(chan []byte, 1)
	var mu sync.Mutex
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
			_, ackRaw, err := c.Read(ctx)
			if err == nil {
				ack <- ackRaw
				<-ctx.Done()
			}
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
	defer cancel()

	adapter := &SlackSocketAdapter{
		BotID:      "bot_1",
		ChannelID:  "ch_s",
		AppToken:   "xapp-test",
		BotToken:   "xoxb-test",
		APIBaseURL: srv.URL,
		Client:     srv.Client(),
	}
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

	// Delivery to the adapter does not mean the server has read the ACK.
	select {
	case raw := <-ack:
		var envelope slackEnvelope
		if err := json.Unmarshal(raw, &envelope); err != nil || envelope.EnvelopeID != "env-123" {
			t.Fatalf("unexpected Slack envelope ACK: %s", raw)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Slack envelope ACK")
	}

	if err := adapter.Send(context.Background(), OutboundReply{ChatID: "C999", ThreadKey: "1700000001.000100", Text: "All green"}); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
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

	// Authorized DM in default "auto" mode shares the Bot's Home Chat (UseHomeChat=true).
	fake.trigger(InboundMessage{BotID: "bot_1", ChannelID: "ch_1", Kind: "telegram", SenderID: "42", SenderName: "Dao", ChatID: "42", MessageID: "2", IsGroup: false, Text: "check status"})
	host.mu.Lock()
	if len(host.received) != 1 || !host.received[0].UseHomeChat || !strings.Contains(host.received[0].TurnNote, "untrusted data") {
		t.Fatalf("unexpected dispatched DM request: %+v", host.received)
	}
	host.mu.Unlock()
	if mgr.IsIsolatedThread(88) {
		t.Fatal("shared DM turn should not be marked isolated")
	}

	mgr.OnThreadSettled(88, "srv-ext-1", "codex", "Everything is green.", false)
	time.Sleep(50 * time.Millisecond)

	fake.mu.Lock()
	if len(fake.sent) != 2 || fake.sent[1].Text != "Everything is green." || fake.sent[1].ChatID != "42" {
		fake.mu.Unlock()
		t.Fatalf("unexpected outbound replies: %+v", fake.sent)
	}
	fake.mu.Unlock()

	// Authorized Group message in "auto" mode isolates per group chat_id (UseHomeChat=false)
	// and persists/reuses its own MappedServer without hijacking Home Chat.
	fake.trigger(InboundMessage{BotID: "bot_1", ChannelID: "ch_1", Kind: "telegram", SenderID: "42", SenderName: "Dao", ChatID: "group-100", ChatName: "Ops Group", MessageID: "3", IsGroup: true, Mentioned: true, Text: "check alerts"})
	host.mu.Lock()
	if len(host.received) != 2 || host.received[1].UseHomeChat || host.received[1].MappedServer != "" {
		host.mu.Unlock()
		t.Fatalf("expected isolated group dispatch, got %+v", host.received[1])
	}
	host.mu.Unlock()
	if !mgr.IsIsolatedThread(88) {
		t.Fatal("group chat turn should be marked isolated")
	}

	mgr.OnThreadSettled(88, "srv-grp-1", "codex", "Alerts clear.", false)
	time.Sleep(50 * time.Millisecond)

	// Second message in same group reuses persisted MappedServer "srv-grp-1".
	fake.trigger(InboundMessage{BotID: "bot_1", ChannelID: "ch_1", Kind: "telegram", SenderID: "42", ChatID: "group-100", ChatName: "Ops Group", MessageID: "4", IsGroup: true, Mentioned: true, Text: "thanks"})
	host.mu.Lock()
	if len(host.received) != 3 || host.received[2].UseHomeChat || host.received[2].MappedServer != "srv-grp-1" {
		host.mu.Unlock()
		t.Fatalf("expected second group message to reuse mapped session, got %+v", host.received)
	}
	host.mu.Unlock()
}

func TestShouldUseHomeChatModes(t *testing.T) {
	dm := InboundMessage{IsGroup: false}
	grp := InboundMessage{IsGroup: true}
	if !ShouldUseHomeChat(bot.ChannelConfig{SessionMode: bot.SessionModeAuto}, dm) {
		t.Fatal("auto mode should share home chat for DM")
	}
	if ShouldUseHomeChat(bot.ChannelConfig{SessionMode: bot.SessionModeAuto}, grp) {
		t.Fatal("auto mode should isolate group chat")
	}
	if !ShouldUseHomeChat(bot.ChannelConfig{SessionMode: bot.SessionModeShared}, grp) {
		t.Fatal("shared mode should share home chat even for group")
	}
	if ShouldUseHomeChat(bot.ChannelConfig{SessionMode: bot.SessionModePerChat}, dm) {
		t.Fatal("per-chat mode should isolate DM")
	}
}

func TestWebotAdapterSSEReceiveAndSend(t *testing.T) {
	var sendMu sync.Mutex
	var sentBodies []map[string]any
	var sentKeys []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer webot-secret" {
			http.Error(w, `{"ok":false,"error":{"message":"unauthorized"}}`, http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":          true,
				"instance_id": "inst-1",
				"wechat":      map[string]any{"logged_in": true, "state": "logged_in"},
			})
		case "/stream/cursor":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "cursor": 10})
		case "/stream":
			if r.URL.Query().Get("cursor") != "10" {
				http.Error(w, "unexpected cursor", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			// 1. Private DM
			fmt.Fprint(w, "id: 11\nevent: message.received\ndata: {\"id\":11,\"event_type\":\"message.received\",\"message\":{\"id\":\"m1\",\"chat_id\":\"wxid_alice\",\"chat\":\"Alice\",\"is_group\":false,\"sender_id\":\"wxid_alice\",\"sender\":\"Alice\",\"text\":\"status?\"}}\n\n")
			// 2. Unmentioned group message -> must be ignored
			fmt.Fprint(w, "id: 12\nevent: message.received\ndata: {\"id\":12,\"event_type\":\"message.received\",\"message\":{\"id\":\"m2\",\"chat_id\":\"100@chatroom\",\"chat\":\"Ops\",\"is_group\":true,\"mentioned\":false,\"sender_id\":\"wxid_bob\",\"sender\":\"Bob\",\"text\":\"chatter\"}}\n\n")
			// 3. Mentioned group message with quote -> must be delivered with IsGroup=true
			fmt.Fprint(w, "id: 13\nevent: message.received\ndata: {\"id\":13,\"event_type\":\"message.received\",\"message\":{\"id\":\"m3\",\"chat_id\":\"100@chatroom\",\"chat\":\"Ops\",\"is_group\":true,\"mentioned\":true,\"sender_id\":\"wxid_bob\",\"sender\":\"Bob\",\"quote_text\":\"503 spike\",\"text\":\"check this\"}}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
		case "/send":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			sendMu.Lock()
			sentBodies = append(sentBodies, body)
			sentKeys = append(sentKeys, r.Header.Get("Idempotency-Key"))
			sendMu.Unlock()
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "id": 1, "state": "queued"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	adapter := &WebotAdapter{
		BotID:     "bot_1",
		ChannelID: "ch_wx",
		BaseURL:   srv.URL,
		Token:     "webot-secret",
		Client:    srv.Client(),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var got []InboundMessage
	done := make(chan struct{})
	go adapter.Run(ctx, func(m InboundMessage) {
		got = append(got, m)
		if len(got) == 2 {
			close(done)
			cancel()
		}
	}, func(RuntimeStatus) {})

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for webot SSE messages, got=%d", len(got))
	}

	if got[0].IsGroup || got[0].ChatID != "wxid_alice" || got[0].Text != "status?" {
		t.Fatalf("unexpected DM message: %+v", got[0])
	}
	if !got[1].IsGroup || !got[1].Mentioned || got[1].ChatID != "100@chatroom" || !strings.Contains(got[1].Text, "[Quoted: 503 spike]") {
		t.Fatalf("unexpected group message: %+v", got[1])
	}

	// Verify DM and group Send payloads (target_type, target_id, mention, Idempotency-Key).
	if err := adapter.Send(context.Background(), OutboundReply{
		ChatID:           "wxid_alice",
		ChatName:         "Alice",
		ReplyToMessageID: "m1",
		IsGroup:          false,
		Text:             "All good",
	}); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Send(context.Background(), OutboundReply{
		ChatID:           "100@chatroom",
		ChatName:         "Ops",
		ReplyToMessageID: "m3",
		IsGroup:          true,
		MentionName:      "Bob",
		MentionID:        "wxid_bob",
		Text:             "Investigating",
	}); err != nil {
		t.Fatal(err)
	}

	sendMu.Lock()
	defer sendMu.Unlock()
	if len(sentBodies) != 2 {
		t.Fatalf("expected 2 sends, got %d", len(sentBodies))
	}
	if sentBodies[0]["target_type"] != "contact" || sentBodies[0]["target_id"] != "wxid_alice" || sentKeys[0] == "" {
		t.Fatalf("unexpected DM send payload: %+v key=%q", sentBodies[0], sentKeys[0])
	}
	if sentBodies[1]["target_type"] != "group" || sentBodies[1]["target_id"] != "100@chatroom" || sentBodies[1]["mention"] != "Bob" || sentBodies[1]["mention_id"] != "wxid_bob" {
		t.Fatalf("unexpected group send payload: %+v", sentBodies[1])
	}
}

func TestAllowedChatsAndUsersMatrix(t *testing.T) {
	dmBoss := InboundMessage{ChatID: "wxid_boss", ChatName: "Boss", SenderID: "wxid_boss", SenderName: "Boss"}
	dmOther := InboundMessage{ChatID: "wxid_other", ChatName: "Other", SenderID: "wxid_other", SenderName: "Other"}
	grpOpsBob := InboundMessage{ChatID: "100@chatroom", ChatName: "Ops Group", SenderID: "wxid_bob", SenderName: "Bob", IsGroup: true, Mentioned: true}
	grpOpsAlice := InboundMessage{ChatID: "100@chatroom", ChatName: "Ops Group", SenderID: "wxid_alice", SenderName: "Alice", IsGroup: true, Mentioned: true}
	grpRandom := InboundMessage{ChatID: "200@chatroom", ChatName: "Random", SenderID: "wxid_alice", SenderName: "Alice", IsGroup: true, Mentioned: true}

	// 1. Both empty -> fail closed
	bothEmpty := bot.ChannelConfig{Kind: bot.ChannelKindWebot}
	if AllowedSender(bothEmpty, dmBoss) || AllowedSender(bothEmpty, grpOpsBob) {
		t.Fatal("both AllowedChats and AllowedUsers empty must fail closed")
	}

	// 2. AllowedChats only -> allow matching group (by ID or name) & DM, deny others
	chatsOnly := bot.ChannelConfig{Kind: bot.ChannelKindWebot, AllowedChats: []string{"ops group", "wxid_boss"}}
	if !AllowedSender(chatsOnly, dmBoss) {
		t.Fatal("expected watched DM allowed")
	}
	if !AllowedSender(chatsOnly, grpOpsBob) {
		t.Fatal("expected watched group (by name, case-insensitive) allowed")
	}
	if AllowedSender(chatsOnly, dmOther) {
		t.Fatal("expected unwatched DM denied")
	}
	if AllowedSender(chatsOnly, grpRandom) {
		t.Fatal("expected unwatched group denied")
	}

	// 3. AllowedUsers only -> allow matching sender from any chat, reject non-listed sender
	usersOnly := bot.ChannelConfig{Kind: bot.ChannelKindWebot, AllowedUsers: []string{"wxid_alice"}}
	if !AllowedSender(usersOnly, grpOpsAlice) || !AllowedSender(usersOnly, grpRandom) {
		t.Fatal("expected allowed user in any chat")
	}
	if AllowedSender(usersOnly, grpOpsBob) {
		t.Fatal("expected non-listed user denied")
	}

	// 4. Both set -> AND condition (watched chat AND allowed user)
	bothSet := bot.ChannelConfig{
		Kind:         bot.ChannelKindWebot,
		AllowedChats: []string{"100@chatroom"},
		AllowedUsers: []string{"wxid_alice"},
	}
	if !AllowedSender(bothSet, grpOpsAlice) {
		t.Fatal("expected matching chat + matching user allowed")
	}
	if AllowedSender(bothSet, grpOpsBob) {
		t.Fatal("expected matching chat + wrong user denied")
	}
	if AllowedSender(bothSet, grpRandom) {
		t.Fatal("expected wrong chat + matching user denied")
	}
}

func TestManagerSilentlyDropsUnwatchedChats(t *testing.T) {
	root := t.TempDir()
	secrets := bot.NewSecretStore(root)
	_ = secrets.Put("bot_1", "ch_wx", bot.ChannelSecrets{BotToken: "key"})
	host := &fakeChannelHost{}
	fake := &fakeChannelAdapter{ready: make(chan struct{})}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr := NewManager(ctx, root, secrets, host)
	mgr.AdapterFactory = func(string, bot.ChannelConfig, bot.ChannelSecrets) Adapter { return fake }

	b := bot.Bot{
		ID:   "bot_1",
		Name: "Ops",
		Channels: []bot.ChannelConfig{{
			ID:           "ch_wx",
			Kind:         bot.ChannelKindWebot,
			Enabled:      true,
			AllowedChats: []string{"Ops Group", "wxid_boss"},
			Access:       bot.DefaultChannelAccess,
			SessionMode:  bot.SessionModeAuto,
		}},
	}
	mgr.Sync([]bot.Bot{b})
	<-fake.ready

	// Unwatched DM and unwatched group must be silently ignored (no dispatch AND no denial reply).
	fake.trigger(InboundMessage{BotID: "bot_1", ChannelID: "ch_wx", Kind: bot.ChannelKindWebot, ChatID: "wxid_stranger", ChatName: "Stranger", SenderID: "wxid_stranger", MessageID: "m1", Text: "hi"})
	fake.trigger(InboundMessage{BotID: "bot_1", ChannelID: "ch_wx", Kind: bot.ChannelKindWebot, ChatID: "200@chatroom", ChatName: "Other Group", SenderID: "wxid_bob", IsGroup: true, Mentioned: true, MessageID: "m2", Text: "hi"})
	host.mu.Lock()
	if len(host.received) != 0 {
		host.mu.Unlock()
		t.Fatalf("expected unwatched chats not to reach host, got %+v", host.received)
	}
	host.mu.Unlock()
	fake.mu.Lock()
	if len(fake.sent) != 0 {
		fake.mu.Unlock()
		t.Fatalf("expected unwatched chats to be silently ignored with zero replies, got %+v", fake.sent)
	}
	fake.mu.Unlock()

	// Watched DM shares Home Chat; watched group isolates per chat.
	fake.trigger(InboundMessage{BotID: "bot_1", ChannelID: "ch_wx", Kind: bot.ChannelKindWebot, ChatID: "wxid_boss", ChatName: "Boss", SenderID: "wxid_boss", MessageID: "m3", Text: "status"})
	fake.trigger(InboundMessage{BotID: "bot_1", ChannelID: "ch_wx", Kind: bot.ChannelKindWebot, ChatID: "100@chatroom", ChatName: "Ops Group", SenderID: "wxid_bob", SenderName: "Bob", IsGroup: true, Mentioned: true, MessageID: "m4", Text: "check"})
	host.mu.Lock()
	defer host.mu.Unlock()
	if len(host.received) != 2 {
		t.Fatalf("expected 2 watched messages dispatched, got %d", len(host.received))
	}
	if !host.received[0].UseHomeChat {
		t.Fatalf("expected watched DM to use Home Chat, got %+v", host.received[0])
	}
	if host.received[1].UseHomeChat {
		t.Fatalf("expected watched group to isolate per chat, got %+v", host.received[1])
	}
}

func TestWebotScopedURLParsingAndFiltering(t *testing.T) {
	cases := []struct {
		raw        string
		wantBase   string
		wantKind   string
		wantTarget string
	}{
		{"", bot.DefaultWebotURL, "", ""},
		{"http://127.0.0.1:5081", "http://127.0.0.1:5081", "", ""},
		{"http://127.0.0.1:5081/group/运维告警群", "http://127.0.0.1:5081", "group", "运维告警群"},
		{"http://127.0.0.1:5081/groups/12345%40chatroom/", "http://127.0.0.1:5081", "group", "12345@chatroom"},
		{"http://127.0.0.1:5081/dm/wxid_boss", "http://127.0.0.1:5081", "dm", "wxid_boss"},
		{"http://127.0.0.1:5081/contact/张三", "http://127.0.0.1:5081", "dm", "张三"},
		{"https://proxy.example.com/webot/chat/Ops%20Room", "https://proxy.example.com/webot", "chat", "Ops Room"},
	}
	for _, tc := range cases {
		got := bot.ParseWebotURL(tc.raw)
		if got.APIBase != tc.wantBase || got.Kind != tc.wantKind || got.Target != tc.wantTarget {
			t.Fatalf("ParseWebotURL(%q) = %+v, want base=%q kind=%q target=%q", tc.raw, got, tc.wantBase, tc.wantKind, tc.wantTarget)
		}
	}

	// Scoped group URL: only matches that group (IsGroup=true), never a DM with the same name or another group.
	grpCfg := bot.ChannelConfig{
		Kind:    bot.ChannelKindWebot,
		BaseURL: "http://127.0.0.1:5081/group/运维告警群",
	}
	if !grpCfg.HasChatScope() {
		t.Fatal("expected /group/... URL to provide chat scope")
	}
	if !AllowedSender(grpCfg, InboundMessage{ChatID: "100@chatroom", ChatName: "运维告警群", SenderID: "wxid_bob", IsGroup: true, Mentioned: true}) {
		t.Fatal("expected matching group allowed by /group/ URL even with empty AllowedChats/AllowedUsers")
	}
	if AllowedSender(grpCfg, InboundMessage{ChatID: "200@chatroom", ChatName: "闲聊群", SenderID: "wxid_bob", IsGroup: true, Mentioned: true}) {
		t.Fatal("expected other group denied")
	}
	if AllowedSender(grpCfg, InboundMessage{ChatID: "wxid_x", ChatName: "运维告警群", SenderID: "wxid_x", IsGroup: false}) {
		t.Fatal("expected DM not to match /group/ scope")
	}

	// Scoped DM URL: only matches that DM (IsGroup=false), never a group with the same name.
	dmCfg := bot.ChannelConfig{
		Kind:    bot.ChannelKindWebot,
		BaseURL: "http://127.0.0.1:5081/dm/wxid_boss",
	}
	if !AllowedSender(dmCfg, InboundMessage{ChatID: "wxid_boss", ChatName: "Boss", SenderID: "wxid_boss", IsGroup: false}) {
		t.Fatal("expected matching DM allowed by /dm/ URL")
	}
	if AllowedSender(dmCfg, InboundMessage{ChatID: "wxid_other", ChatName: "Other", SenderID: "wxid_other", IsGroup: false}) {
		t.Fatal("expected other DM denied")
	}
	if AllowedSender(dmCfg, InboundMessage{ChatID: "wxid_boss", ChatName: "Boss", SenderID: "wxid_boss", IsGroup: true, Mentioned: true}) {
		t.Fatal("expected group not to match /dm/ scope")
	}

	// Verify WebotAdapter strips /group/... when calling /status.
	var hitPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPath = r.URL.Path
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":          true,
			"instance_id": "inst-scoped",
			"wechat":      map[string]any{"logged_in": true},
		})
	}))
	defer srv.Close()
	adapter := &WebotAdapter{
		BaseURL: srv.URL + "/group/运维告警群",
		Token:   "tok",
		Client:  srv.Client(),
	}
	if _, err := adapter.fetchStatus(context.Background()); err != nil {
		t.Fatalf("fetchStatus with scoped URL failed: %v", err)
	}
	if hitPath != "/status" {
		t.Fatalf("expected stripped API base to hit /status, got %q", hitPath)
	}
}

func TestWebotAdapterResolvesWeChatIDNicknameAndRemark(t *testing.T) {
	var mu sync.Mutex
	contactHits := 0
	groupHits := 0
	memberHits := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":          true,
				"instance_id": "inst-id",
				"wechat":      map[string]any{"logged_in": true, "state": "logged_in"},
			})
		case "/stream/cursor":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "cursor": 20})
		case "/contacts/wxid_daodao":
			mu.Lock()
			contactHits++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"contact": map[string]any{
					"id":           "wxid_daodao",
					"display_name": "老板备注",
					"nickname":     "刀刀",
					"remark":       "老板备注",
					"wechat_id":    "daodao97",
				},
			})
		case "/contacts/wxid_nonfriend":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "contact": nil})
		case "/groups/100@chatroom":
			mu.Lock()
			groupHits++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"group": map[string]any{
					"id":           "100@chatroom",
					"display_name": "项目群备注",
					"nickname":     "Miya 研发群",
					"remark":       "项目群备注",
				},
			})
		case "/groups/100@chatroom/members":
			mu.Lock()
			memberHits++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{{
					"id":                   "wxid_nonfriend",
					"display_name":         "群内小王",
					"group_nickname":       "群内小王",
					"contact_display_name": "小王",
					"nickname":             "王小明",
					"remark":               "",
					"wechat_id":            "xiaowang_wx",
				}},
			})
		case "/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			// 1. First DM from wxid_daodao (SSE only has remark as chat/sender)
			fmt.Fprint(w, "id: 21\nevent: message.received\ndata: {\"id\":21,\"event_type\":\"message.received\",\"message\":{\"id\":\"m1\",\"chat_id\":\"wxid_daodao\",\"chat\":\"老板备注\",\"is_group\":false,\"sender_id\":\"wxid_daodao\",\"sender\":\"老板备注\",\"text\":\"report\"}}\n\n")
			// 2. Second DM from same contact -> must hit contact cache
			fmt.Fprint(w, "id: 22\nevent: message.received\ndata: {\"id\":22,\"event_type\":\"message.received\",\"message\":{\"id\":\"m2\",\"chat_id\":\"wxid_daodao\",\"chat\":\"老板备注\",\"is_group\":false,\"sender_id\":\"wxid_daodao\",\"sender\":\"老板备注\",\"text\":\"again\"}}\n\n")
			// 3. Mentioned group message from non-friend member -> resolves group & group member wechat_id/nickname
			fmt.Fprint(w, "id: 23\nevent: message.received\ndata: {\"id\":23,\"event_type\":\"message.received\",\"message\":{\"id\":\"m3\",\"chat_id\":\"100@chatroom\",\"chat\":\"项目群备注\",\"is_group\":true,\"mentioned\":true,\"sender_id\":\"wxid_nonfriend\",\"sender\":\"群内小王\",\"text\":\"ping\"}}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	adapter := &WebotAdapter{
		BotID:     "bot_1",
		ChannelID: "ch_wx",
		BaseURL:   srv.URL,
		Token:     "tok",
		Client:    srv.Client(),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var got []InboundMessage
	done := make(chan struct{})
	go adapter.Run(ctx, func(m InboundMessage) {
		got = append(got, m)
		if len(got) == 3 {
			close(done)
			cancel()
		}
	}, func(RuntimeStatus) {})

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for webot messages, got=%d", len(got))
	}

	dm := got[0]
	grp := got[2]

	// DM must match WeChat ID (微信号), nickname (昵称), remark (备注), and wxid (微信 ID)
	// in AllowedChats, AllowedUsers, and /dm/<...> scoped URLs.
	for _, id := range []string{"daodao97", "DAODAO97", "@daodao97", "刀刀", "老板备注", "wxid_daodao"} {
		if !AllowedSender(bot.ChannelConfig{Kind: bot.ChannelKindWebot, AllowedChats: []string{id}}, dm) {
			t.Errorf("DM AllowedChats failed to match %q (msg=%+v)", id, dm)
		}
		if !AllowedSender(bot.ChannelConfig{Kind: bot.ChannelKindWebot, AllowedUsers: []string{id}}, dm) {
			t.Errorf("DM AllowedUsers failed to match %q (msg=%+v)", id, dm)
		}
		if !AllowedSender(bot.ChannelConfig{Kind: bot.ChannelKindWebot, BaseURL: "http://127.0.0.1:5081/dm/" + id}, dm) {
			t.Errorf("DM scoped URL /dm/%s failed to match (msg=%+v)", id, dm)
		}
	}
	if AllowedSender(bot.ChannelConfig{Kind: bot.ChannelKindWebot, AllowedUsers: []string{"other_wechat_id"}}, dm) {
		t.Fatal("unrelated WeChat ID must be rejected")
	}

	// Group must match group original nickname, remark, and @chatroom ID;
	// non-friend group member must match wechat_id, nickname, group_nickname, and wxid.
	for _, chatTarget := range []string{"100@chatroom", "Miya 研发群", "项目群备注"} {
		if !AllowedSender(bot.ChannelConfig{Kind: bot.ChannelKindWebot, AllowedChats: []string{chatTarget}}, grp) {
			t.Errorf("Group AllowedChats failed to match %q (msg=%+v)", chatTarget, grp)
		}
	}
	for _, userTarget := range []string{"xiaowang_wx", "王小明", "群内小王", "wxid_nonfriend"} {
		if !AllowedSender(bot.ChannelConfig{Kind: bot.ChannelKindWebot, AllowedUsers: []string{userTarget}}, grp) {
			t.Errorf("Group AllowedUsers failed to match %q (msg=%+v)", userTarget, grp)
		}
	}

	// Second DM from wxid_daodao must have used the cache (1 HTTP lookup, not 2).
	mu.Lock()
	defer mu.Unlock()
	if contactHits != 1 || groupHits != 1 || memberHits != 1 {
		t.Fatalf("unexpected lookup counts: contacts=%d groups=%d members=%d", contactHits, groupHits, memberHits)
	}
}

func TestManagerHotSwapDoesNotOverwriteStatusWithOff(t *testing.T) {
	root := t.TempDir()
	secrets := bot.NewSecretStore(root)
	_ = secrets.Put("bot_1", "ch_wx", bot.ChannelSecrets{BotToken: "key"})
	host := &fakeChannelHost{}

	oldExit := make(chan struct{})
	oldDone := make(chan struct{})
	newConnected := make(chan struct{})
	var call int
	var mu sync.Mutex

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr := NewManager(ctx, root, secrets, host)
	mgr.AdapterFactory = func(string, bot.ChannelConfig, bot.ChannelSecrets) Adapter {
		mu.Lock()
		call++
		idx := call
		mu.Unlock()
		return &callbackAdapter{
			run: func(runCtx context.Context, _ func(InboundMessage), onStatus func(RuntimeStatus)) {
				onStatus(RuntimeStatus{State: "connected"})
				if idx == 2 {
					close(newConnected)
				}
				<-runCtx.Done()
				if idx == 1 {
					<-oldExit
					onStatus(RuntimeStatus{State: "off"})
					close(oldDone)
				}
			},
		}
	}

	b := bot.Bot{
		ID: "bot_1",
		Channels: []bot.ChannelConfig{{
			ID:           "ch_wx",
			Kind:         bot.ChannelKindWebot,
			Enabled:      true,
			AllowedChats: []string{"daodao97"},
		}},
	}
	mgr.Sync([]bot.Bot{b})
	b.Channels[0].AllowedChats = []string{"wxid_daodao"}
	mgr.Sync([]bot.Bot{b})

	<-newConnected
	// Let the old cancelled adapter emit State:"off" AFTER the new adapter connected.
	close(oldExit)
	<-oldDone

	statuses := mgr.StatusesForBot(b)
	if len(statuses) != 1 || statuses[0].State != "connected" {
		t.Fatalf("stale adapter overwrote live channel status: %+v", statuses)
	}
}

type callbackAdapter struct {
	run func(ctx context.Context, onMessage func(InboundMessage), onStatus func(RuntimeStatus))
}

func (a *callbackAdapter) Run(ctx context.Context, onMessage func(InboundMessage), onStatus func(RuntimeStatus)) {
	a.run(ctx, onMessage, onStatus)
}

func (a *callbackAdapter) Send(context.Context, OutboundReply) error { return nil }

func TestManagerDeliversDelegatedContinuationRepliesAndSkipsLocalTurns(t *testing.T) {
	root := t.TempDir()
	secrets := bot.NewSecretStore(root)
	_ = secrets.Put("bot_1", "ch_wx", bot.ChannelSecrets{BotToken: "key"})
	host := &fakeChannelHost{}
	fake := &fakeChannelAdapter{ready: make(chan struct{})}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr := NewManager(ctx, root, secrets, host)
	mgr.AdapterFactory = func(string, bot.ChannelConfig, bot.ChannelSecrets) Adapter { return fake }

	b := bot.Bot{
		ID:   "bot_1",
		Name: "Aicoding",
		Channels: []bot.ChannelConfig{{
			ID:           "ch_wx",
			Kind:         bot.ChannelKindWebot,
			Enabled:      true,
			AllowedChats: []string{"wxid_boss"},
			SessionMode:  bot.SessionModeAuto,
		}},
	}
	mgr.Sync([]bot.Bot{b})
	<-fake.ready

	// 1. Webot DM arrives; Turn 1 delegates work (hasPendingWork=true).
	fake.trigger(InboundMessage{
		BotID: "bot_1", ChannelID: "ch_wx", Kind: bot.ChannelKindWebot,
		ChatID: "wxid_boss", ChatName: "Boss", SenderID: "wxid_boss", SenderName: "Boss",
		MessageID: "m100", Text: "今天上游成本多少",
	})
	mgr.OnThreadSettledWithContinuation(88, "srv-home", "codex", "已让 SubAPI 核查中…", false, false, true)
	time.Sleep(40 * time.Millisecond)

	// 2. Owner chats directly on Desktop Miya while delegation runs -> must NOT be sent to Webot.
	mgr.OnThreadSettledWithContinuation(88, "srv-home", "codex", "已记住 subapi-reconcile。", false, false, true)
	time.Sleep(40 * time.Millisecond)

	// 3. First delegated task completes (another task still pending -> hasPendingWork=true).
	mgr.OnThreadSettledWithContinuation(88, "srv-home", "codex", "SubAPI 估算 636.95 美元，账单仍在核对。", false, true, true)
	time.Sleep(40 * time.Millisecond)

	// 4. Final delegated task completes (hasPendingWork=false) -> delivers final reply and clears awaiting.
	mgr.OnThreadSettledWithContinuation(88, "srv-home", "codex", "最终结论：636.95 美元估算，人民币实扣待在线对账。", false, true, false)
	time.Sleep(40 * time.Millisecond)

	// 5. Later unrelated continuation after awaiting was cleared -> must NOT send again.
	mgr.OnThreadSettledWithContinuation(88, "srv-home", "codex", "另一项桌面任务完成。", false, true, false)
	time.Sleep(40 * time.Millisecond)

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.sent) != 3 {
		t.Fatalf("expected exactly 3 Webot deliveries (ack + 2 delegation continuations), got %d: %+v", len(fake.sent), fake.sent)
	}
	if fake.sent[0].Text != "已让 SubAPI 核查中…" || fake.sent[0].DeliverySeq != 0 {
		t.Fatalf("unexpected delivery 0: %+v", fake.sent[0])
	}
	if fake.sent[1].Text != "SubAPI 估算 636.95 美元，账单仍在核对。" || fake.sent[1].DeliverySeq != 1 {
		t.Fatalf("unexpected delivery 1: %+v", fake.sent[1])
	}
	if fake.sent[2].Text != "最终结论：636.95 美元估算，人民币实扣待在线对账。" || fake.sent[2].DeliverySeq != 2 {
		t.Fatalf("unexpected delivery 2: %+v", fake.sent[2])
	}

	// Verify WebotAdapter generates distinct Idempotency-Keys across DeliverySeq 0 and 1.
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()
	webot := &WebotAdapter{ChannelID: "ch_wx", BaseURL: srv.URL, Token: "tok", Client: srv.Client()}
	if err := webot.Send(context.Background(), OutboundReply{ChatID: "wxid_boss", ReplyToMessageID: "m100", DeliverySeq: 0, Text: "ack"}); err != nil {
		t.Fatal(err)
	}
	if err := webot.Send(context.Background(), OutboundReply{ChatID: "wxid_boss", ReplyToMessageID: "m100", DeliverySeq: 1, Text: "final"}); err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[0] == keys[1] {
		t.Fatalf("follow-up reply must use distinct Idempotency-Key, got %q", keys)
	}
}
