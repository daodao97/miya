package channel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"miya/internal/bot"
)

const (
	webotMaxRunes         = 3000
	webotLookupTimeout    = 3 * time.Second
	webotCacheHitTTL      = 5 * time.Minute
	webotCacheMissTTL     = 30 * time.Second
)

// WebotAdapter connects outbound to a local or tunneled Webot WeChat HTTP + SSE
// runtime (default http://127.0.0.1:5081) using Bearer token authentication.
type WebotAdapter struct {
	BotID     string
	ChannelID string
	BaseURL   string
	Token     string
	Client    *http.Client // for REST calls (/status, /stream/cursor, /contacts, /groups, /send)
	SSEClient *http.Client // for long-lived /stream SSE connections (no overall timeout)

	cacheMu  sync.Mutex
	contacts map[string]webotContactCacheEntry
	groups   map[string]webotGroupCacheEntry
}

type webotContactCacheEntry struct {
	contact *webotDirectoryContact
	expires time.Time
}

type webotGroupCacheEntry struct {
	group   *webotDirectoryGroup
	expires time.Time
}

type webotDirectoryContact struct {
	ID                 string `json:"id"`
	DisplayName        string `json:"display_name"`
	Nickname           string `json:"nickname"`
	Remark             string `json:"remark"`
	WeChatID           string `json:"wechat_id"`
	GroupNickname      string `json:"group_nickname"`
	ContactDisplayName string `json:"contact_display_name"`
}

type webotDirectoryGroup struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Nickname    string `json:"nickname"`
	Remark      string `json:"remark"`
}

type webotContactResp struct {
	OK      bool                   `json:"ok"`
	Contact *webotDirectoryContact `json:"contact"`
}

type webotGroupResp struct {
	OK    bool                 `json:"ok"`
	Group *webotDirectoryGroup `json:"group"`
}

type webotGroupMembersResp struct {
	OK    bool                    `json:"ok"`
	Items []webotDirectoryContact `json:"items"`
}

func (a *WebotAdapter) baseURL() string {
	return bot.ParseWebotURL(a.BaseURL).APIBase
}

func (a *WebotAdapter) httpClient() *http.Client {
	if a.Client != nil {
		return a.Client
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (a *WebotAdapter) sseClient() *http.Client {
	if a.SSEClient != nil {
		return a.SSEClient
	}
	if a.Client != nil {
		cp := *a.Client
		cp.Timeout = 0
		return &cp
	}
	return &http.Client{Timeout: 0}
}

type webotStatusResp struct {
	OK         bool   `json:"ok"`
	InstanceID string `json:"instance_id"`
	WeChat     struct {
		LoggedIn bool   `json:"logged_in"`
		State    string `json:"state"`
		Message  string `json:"message"`
	} `json:"wechat"`
	Error *webotAPIError `json:"error,omitempty"`
}

type webotCursorResp struct {
	OK     bool           `json:"ok"`
	Cursor int64          `json:"cursor"`
	Error  *webotAPIError `json:"error,omitempty"`
}

type webotAPIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type webotEvent struct {
	ID        int64          `json:"id"`
	EventID   string         `json:"event_id"`
	EventType string         `json:"event_type"`
	CreatedTS int64          `json:"created_ts"`
	Message   *webotMessage  `json:"message,omitempty"`
	Error     *webotAPIError `json:"error,omitempty"`
}

type webotMessage struct {
	ID              string `json:"id"`
	Type            string `json:"type"`
	Text            string `json:"text"`
	ChatID          string `json:"chat_id"`
	Chat            string `json:"chat"`
	IsGroup         bool   `json:"is_group"`
	SenderID        string `json:"sender_id"`
	Sender          string `json:"sender"`
	Mentioned       bool   `json:"mentioned"`
	QuoteText       string `json:"quote_text"`
	VoiceTranscript string `json:"voice_transcript"`
	RecvTS          int64  `json:"recv_ts"`
}

var errWebotCursorGone = errors.New("webot cursor expired")

func (a *WebotAdapter) Run(ctx context.Context, onMessage func(InboundMessage), onStatus func(RuntimeStatus)) {
	if strings.TrimSpace(a.Token) == "" {
		onStatus(RuntimeStatus{State: "error", Error: "Missing Webot API key (WX_WECHAT_API_KEY)"})
		return
	}
	var cursor int64
	var instanceID string
	anchored := false
	backoff := time.Second

	for {
		if ctx.Err() != nil {
			onStatus(RuntimeStatus{State: "off"})
			return
		}
		onStatus(RuntimeStatus{State: "connecting"})
		status, err := a.fetchStatus(ctx)
		if err != nil {
			if ctx.Err() != nil {
				onStatus(RuntimeStatus{State: "off"})
				return
			}
			onStatus(RuntimeStatus{State: "error", Error: err.Error()})
			if !sleepCtx(ctx, backoff) {
				onStatus(RuntimeStatus{State: "off"})
				return
			}
			backoff = min(backoff*2, 30*time.Second)
			continue
		}
		if status.InstanceID != "" && instanceID != "" && status.InstanceID != instanceID {
			anchored = false
		}
		if status.InstanceID != "" {
			instanceID = status.InstanceID
		}
		if !status.WeChat.LoggedIn {
			msg := strings.TrimSpace(status.WeChat.Message)
			if msg == "" {
				msg = "WeChat is not logged in yet in Webot"
			}
			onStatus(RuntimeStatus{State: "connecting", Error: msg})
			if !sleepCtx(ctx, min(backoff, 5*time.Second)) {
				onStatus(RuntimeStatus{State: "off"})
				return
			}
			backoff = min(backoff*2, 15*time.Second)
			continue
		}
		if !anchored {
			c, err := a.fetchCursor(ctx)
			if err != nil {
				if ctx.Err() != nil {
					onStatus(RuntimeStatus{State: "off"})
					return
				}
				onStatus(RuntimeStatus{State: "error", Error: err.Error()})
				if !sleepCtx(ctx, backoff) {
					onStatus(RuntimeStatus{State: "off"})
					return
				}
				backoff = min(backoff*2, 30*time.Second)
				continue
			}
			cursor = c
			anchored = true
		}

		backoff = time.Second
		nextCursor, err := a.streamLoop(ctx, cursor, onMessage, onStatus)
		if nextCursor > cursor {
			cursor = nextCursor
		}
		if ctx.Err() != nil {
			onStatus(RuntimeStatus{State: "off"})
			return
		}
		if errors.Is(err, errWebotCursorGone) {
			anchored = false
			continue
		}
		if err != nil {
			onStatus(RuntimeStatus{State: "error", Error: err.Error()})
		}
		if !sleepCtx(ctx, backoff) {
			onStatus(RuntimeStatus{State: "off"})
			return
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func (a *WebotAdapter) fetchStatus(ctx context.Context) (webotStatusResp, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL()+"/status", nil)
	if err != nil {
		return webotStatusResp{}, err
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	resp, err := a.httpClient().Do(req)
	if err != nil {
		return webotStatusResp{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return webotStatusResp{}, err
	}
	var out webotStatusResp
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode >= 300 || !out.OK {
		if out.Error != nil && out.Error.Message != "" {
			return out, errors.New(out.Error.Message)
		}
		return out, fmt.Errorf("webot /status HTTP %d", resp.StatusCode)
	}
	return out, nil
}

func (a *WebotAdapter) fetchCursor(ctx context.Context) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL()+"/stream/cursor", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	resp, err := a.httpClient().Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, err
	}
	var out webotCursorResp
	if err := json.Unmarshal(raw, &out); err != nil {
		return 0, err
	}
	if resp.StatusCode >= 300 || !out.OK {
		if out.Error != nil && out.Error.Message != "" {
			return 0, errors.New(out.Error.Message)
		}
		return 0, fmt.Errorf("webot /stream/cursor HTTP %d", resp.StatusCode)
	}
	return out.Cursor, nil
}

func (a *WebotAdapter) streamLoop(ctx context.Context, cursor int64, onMessage func(InboundMessage), onStatus func(RuntimeStatus)) (int64, error) {
	url := fmt.Sprintf("%s/stream?cursor=%d", a.baseURL(), cursor)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return cursor, err
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := a.sseClient().Do(req)
	if err != nil {
		return cursor, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusGone {
		return cursor, errWebotCursorGone
	}
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return cursor, fmt.Errorf("webot /stream HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	onStatus(RuntimeStatus{State: "connected"})
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 2<<20)

	var evName, evID string
	var dataLines []string
	flush := func() error {
		if len(dataLines) == 0 {
			evName, evID = "", ""
			return nil
		}
		payload := strings.Join(dataLines, "\n")
		curName, curID := evName, evID
		evName, evID, dataLines = "", "", dataLines[:0]

		if n, err := strconv.ParseInt(strings.TrimSpace(curID), 10, 64); err == nil && n > cursor {
			cursor = n
		}
		if curName == "stream.error" {
			return errWebotCursorGone
		}
		var ev webotEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			return nil
		}
		if ev.ID > cursor {
			cursor = ev.ID
		}
		eventType := ev.EventType
		if eventType == "" {
			eventType = curName
		}
		if eventType == "stream.error" {
			return errWebotCursorGone
		}
		if eventType != "message.received" || ev.Message == nil {
			return nil
		}
		m := ev.Message
		isGroup := m.IsGroup || strings.HasSuffix(strings.TrimSpace(m.ChatID), "@chatroom")
		// In group chats, only respond when explicitly @-mentioned so the bot
		// never interrupts unrelated group conversations.
		if isGroup && !m.Mentioned {
			return nil
		}
		text := strings.TrimSpace(m.Text)
		if text == "" {
			text = strings.TrimSpace(m.VoiceTranscript)
		}
		if text == "" {
			return nil
		}
		if q := strings.TrimSpace(m.QuoteText); q != "" {
			text = fmt.Sprintf("[Quoted: %s]\n%s", q, text)
		}
		chatID := strings.TrimSpace(m.ChatID)
		if chatID == "" {
			chatID = strings.TrimSpace(m.Chat)
		}
		senderID := strings.TrimSpace(m.SenderID)
		if senderID == "" && !isGroup {
			senderID = chatID
		}
		senderName := strings.TrimSpace(m.Sender)
		if senderName == "" && !isGroup {
			senderName = strings.TrimSpace(m.Chat)
		}
		msgID := strings.TrimSpace(m.ID)
		if msgID == "" && ev.ID > 0 {
			msgID = strconv.FormatInt(ev.ID, 10)
		}
		chatName := strings.TrimSpace(m.Chat)
		var senderHandle string
		var senderAliases, chatAliases []string
		if !isGroup {
			lookupID := senderID
			if lookupID == "" {
				lookupID = chatID
			}
			if contact := a.lookupContact(ctx, lookupID); contact != nil {
				senderHandle = strings.TrimSpace(contact.WeChatID)
				aliases := uniqueNonEmpty(contact.ID, contact.WeChatID, contact.Nickname, contact.Remark, contact.DisplayName)
				senderAliases = aliases
				chatAliases = aliases
				if senderName == "" || senderName == senderID {
					senderName = firstNonEmpty(contact.DisplayName, contact.Nickname, contact.Remark, senderName)
				}
				if chatName == "" || chatName == chatID {
					chatName = firstNonEmpty(contact.DisplayName, contact.Nickname, contact.Remark, chatName)
				}
			}
		} else {
			if group := a.lookupGroup(ctx, chatID); group != nil {
				chatAliases = uniqueNonEmpty(group.ID, group.DisplayName, group.Nickname, group.Remark)
				if chatName == "" || chatName == chatID {
					chatName = firstNonEmpty(group.DisplayName, group.Nickname, group.Remark, chatName)
				}
			}
			contact := a.lookupContact(ctx, senderID)
			if contact == nil {
				contact = a.lookupGroupMember(ctx, chatID, senderID)
			}
			if contact != nil {
				senderHandle = strings.TrimSpace(contact.WeChatID)
				senderAliases = uniqueNonEmpty(contact.ID, contact.WeChatID, contact.Nickname, contact.Remark, contact.DisplayName, contact.GroupNickname, contact.ContactDisplayName)
				if senderName == "" || senderName == senderID {
					senderName = firstNonEmpty(contact.DisplayName, contact.GroupNickname, contact.Nickname, contact.Remark, senderName)
				}
			}
		}
		onStatus(RuntimeStatus{State: "connected", LastEvent: time.Now().UTC()})
		onMessage(InboundMessage{
			BotID:         a.BotID,
			ChannelID:     a.ChannelID,
			Kind:          bot.ChannelKindWebot,
			SenderID:      senderID,
			SenderHandle:  senderHandle,
			SenderName:    senderName,
			SenderAliases: senderAliases,
			ChatID:        chatID,
			ChatName:      chatName,
			ChatAliases:   chatAliases,
			MessageID:     msgID,
			IsGroup:       isGroup,
			Mentioned:     m.Mentioned,
			Text:          text,
			ReceivedAt:    time.Now().UTC(),
		})
		return nil
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := flush(); err != nil {
				return cursor, err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			evName = value
		case "id":
			evID = value
		case "data":
			dataLines = append(dataLines, value)
		}
	}
	if err := flush(); err != nil {
		return cursor, err
	}
	if err := scanner.Err(); err != nil {
		return cursor, err
	}
	return cursor, io.EOF
}

func (a *WebotAdapter) Send(ctx context.Context, reply OutboundReply) error {
	if strings.TrimSpace(a.Token) == "" {
		return errors.New("missing Webot API key")
	}
	target := strings.TrimSpace(reply.ChatName)
	if target == "" {
		target = strings.TrimSpace(reply.ChatID)
	}
	if target == "" {
		return errors.New("missing WeChat target")
	}
	targetType := "contact"
	if reply.IsGroup || strings.HasSuffix(strings.TrimSpace(reply.ChatID), "@chatroom") {
		targetType = "group"
	}
	chunks := SplitChunks(reply.Text, webotMaxRunes)
	for i, chunk := range chunks {
		body := map[string]any{
			"target":      target,
			"target_type": targetType,
			"content":     chunk,
		}
		if strings.TrimSpace(reply.ChatID) != "" {
			body["target_id"] = strings.TrimSpace(reply.ChatID)
		}
		if targetType == "group" && i == 0 && strings.TrimSpace(reply.MentionName) != "" {
			body["mention"] = strings.TrimSpace(reply.MentionName)
			if strings.TrimSpace(reply.MentionID) != "" {
				body["mention_id"] = strings.TrimSpace(reply.MentionID)
			}
		}
		raw, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL()+"/send", bytes.NewReader(raw))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+a.Token)
		req.Header.Set("Content-Type", "application/json")
		if reply.ReplyToMessageID != "" {
			key := fmt.Sprintf("miya-%s-%s-%d", a.ChannelID, reply.ReplyToMessageID, i)
			if reply.DeliverySeq > 0 {
				key = fmt.Sprintf("miya-%s-%s-s%d-%d", a.ChannelID, reply.ReplyToMessageID, reply.DeliverySeq, i)
			}
			req.Header.Set("Idempotency-Key", key)
		}
		resp, err := a.httpClient().Do(req)
		if err != nil {
			return err
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("webot /send HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
		}
	}
	return nil
}

func (a *WebotAdapter) lookupContact(ctx context.Context, contactID string) *webotDirectoryContact {
	contactID = strings.TrimSpace(contactID)
	if contactID == "" || strings.HasSuffix(contactID, "@chatroom") {
		return nil
	}
	now := time.Now()
	a.cacheMu.Lock()
	if entry, ok := a.contacts[contactID]; ok && now.Before(entry.expires) {
		a.cacheMu.Unlock()
		return entry.contact
	}
	a.cacheMu.Unlock()

	reqCtx, cancel := context.WithTimeout(ctx, webotLookupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, a.baseURL()+"/contacts/"+url.PathEscape(contactID), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	resp, err := a.httpClient().Do(req)
	var found *webotDirectoryContact
	if err == nil {
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body.Close()
		if readErr == nil && resp.StatusCode < 300 {
			var out webotContactResp
			if json.Unmarshal(raw, &out) == nil && out.OK && out.Contact != nil {
				found = out.Contact
			}
		}
	}

	ttl := webotCacheMissTTL
	if found != nil {
		ttl = webotCacheHitTTL
	}
	a.cacheMu.Lock()
	if a.contacts == nil {
		a.contacts = map[string]webotContactCacheEntry{}
	}
	a.contacts[contactID] = webotContactCacheEntry{contact: found, expires: time.Now().Add(ttl)}
	a.cacheMu.Unlock()
	return found
}

func (a *WebotAdapter) lookupGroup(ctx context.Context, groupID string) *webotDirectoryGroup {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return nil
	}
	now := time.Now()
	a.cacheMu.Lock()
	if entry, ok := a.groups[groupID]; ok && now.Before(entry.expires) {
		a.cacheMu.Unlock()
		return entry.group
	}
	a.cacheMu.Unlock()

	reqCtx, cancel := context.WithTimeout(ctx, webotLookupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, a.baseURL()+"/groups/"+url.PathEscape(groupID), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	resp, err := a.httpClient().Do(req)
	var found *webotDirectoryGroup
	if err == nil {
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body.Close()
		if readErr == nil && resp.StatusCode < 300 {
			var out webotGroupResp
			if json.Unmarshal(raw, &out) == nil && out.OK && out.Group != nil {
				found = out.Group
			}
		}
	}

	ttl := webotCacheMissTTL
	if found != nil {
		ttl = webotCacheHitTTL
	}
	a.cacheMu.Lock()
	if a.groups == nil {
		a.groups = map[string]webotGroupCacheEntry{}
	}
	a.groups[groupID] = webotGroupCacheEntry{group: found, expires: time.Now().Add(ttl)}
	a.cacheMu.Unlock()
	return found
}

func (a *WebotAdapter) lookupGroupMember(ctx context.Context, groupID, senderID string) *webotDirectoryContact {
	groupID = strings.TrimSpace(groupID)
	senderID = strings.TrimSpace(senderID)
	if groupID == "" || senderID == "" {
		return nil
	}
	cacheKey := groupID + "/" + senderID
	now := time.Now()
	a.cacheMu.Lock()
	if entry, ok := a.contacts[cacheKey]; ok && now.Before(entry.expires) {
		a.cacheMu.Unlock()
		return entry.contact
	}
	a.cacheMu.Unlock()

	reqCtx, cancel := context.WithTimeout(ctx, webotLookupTimeout)
	defer cancel()
	endpoint := fmt.Sprintf("%s/groups/%s/members?query=%s&limit=10", a.baseURL(), url.PathEscape(groupID), url.QueryEscape(senderID))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	resp, err := a.httpClient().Do(req)
	var found *webotDirectoryContact
	if err == nil {
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body.Close()
		if readErr == nil && resp.StatusCode < 300 {
			var out webotGroupMembersResp
			if json.Unmarshal(raw, &out) == nil && out.OK {
				for i := range out.Items {
					if strings.EqualFold(strings.TrimSpace(out.Items[i].ID), senderID) {
						c := out.Items[i]
						found = &c
						break
					}
				}
			}
		}
	}

	ttl := webotCacheMissTTL
	if found != nil {
		ttl = webotCacheHitTTL
	}
	a.cacheMu.Lock()
	if a.contacts == nil {
		a.contacts = map[string]webotContactCacheEntry{}
	}
	a.contacts[cacheKey] = webotContactCacheEntry{contact: found, expires: time.Now().Add(ttl)}
	a.cacheMu.Unlock()
	return found
}

func uniqueNonEmpty(values ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		key := strings.ToLower(v)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, v)
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
