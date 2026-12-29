package channel

import (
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
	"time"

	"miya/internal/bot"
)

const (
	telegramDefaultAPI  = "https://api.telegram.org"
	telegramMaxRunes    = 4000
	telegramPollTimeout = 25
)

// TelegramAdapter connects outbound to the Telegram Bot API using getUpdates
// long polling — no public webhook or open port is required.
type TelegramAdapter struct {
	BotID     string
	ChannelID string
	Token     string
	BaseURL   string // optional override for tests
	Client    *http.Client
}

func (a *TelegramAdapter) apiURL(method string) string {
	base := strings.TrimRight(a.BaseURL, "/")
	if base == "" {
		base = telegramDefaultAPI
	}
	return base + "/bot" + a.Token + "/" + method
}

func (a *TelegramAdapter) httpClient() *http.Client {
	if a.Client != nil {
		return a.Client
	}
	return &http.Client{Timeout: 40 * time.Second}
}

type tgUpdateResponse struct {
	OK          bool       `json:"ok"`
	Description string     `json:"description,omitempty"`
	Result      []tgUpdate `json:"result,omitempty"`
}

type tgUpdate struct {
	UpdateID int64      `json:"update_id"`
	Message  *tgMessage `json:"message,omitempty"`
}

type tgMessage struct {
	MessageID       int64    `json:"message_id"`
	MessageThreadID int64    `json:"message_thread_id,omitempty"`
	Text            string   `json:"text,omitempty"`
	Caption         string   `json:"caption,omitempty"`
	From            *tgUser  `json:"from,omitempty"`
	Chat            tgChat   `json:"chat"`
	Date            int64    `json:"date"`
}

type tgUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

type tgChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

func (a *TelegramAdapter) Run(ctx context.Context, onMessage func(InboundMessage), onStatus func(RuntimeStatus)) {
	if strings.TrimSpace(a.Token) == "" {
		onStatus(RuntimeStatus{State: "error", Error: "Missing Telegram bot token"})
		return
	}
	onStatus(RuntimeStatus{State: "connecting"})
	var offset int64
	connected := false
	backoff := time.Second

	for {
		if ctx.Err() != nil {
			onStatus(RuntimeStatus{State: "off"})
			return
		}
		updates, err := a.poll(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				onStatus(RuntimeStatus{State: "off"})
				return
			}
			connected = false
			onStatus(RuntimeStatus{State: "error", Error: err.Error()})
			select {
			case <-ctx.Done():
				onStatus(RuntimeStatus{State: "off"})
				return
			case <-time.After(backoff):
				backoff = min(backoff*2, 30*time.Second)
			}
			continue
		}
		backoff = time.Second
		if !connected {
			connected = true
			onStatus(RuntimeStatus{State: "connected", LastEvent: time.Now().UTC()})
		}
		for _, upd := range updates {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			if upd.Message == nil || upd.Message.From == nil || upd.Message.From.IsBot {
				continue
			}
			text := strings.TrimSpace(upd.Message.Text)
			if text == "" {
				text = strings.TrimSpace(upd.Message.Caption)
			}
			if text == "" {
				continue
			}
			name := strings.TrimSpace(upd.Message.From.FirstName + " " + upd.Message.From.LastName)
			if name == "" {
				name = upd.Message.From.Username
			}
			threadKey := ""
			if upd.Message.MessageThreadID != 0 {
				threadKey = strconv.FormatInt(upd.Message.MessageThreadID, 10)
			}
			onStatus(RuntimeStatus{State: "connected", LastEvent: time.Now().UTC()})
			isGroup := upd.Message.Chat.Type != "" && upd.Message.Chat.Type != "private"
			onMessage(InboundMessage{
				BotID:        a.BotID,
				ChannelID:    a.ChannelID,
				Kind:         bot.ChannelKindTelegram,
				SenderID:     strconv.FormatInt(upd.Message.From.ID, 10),
				SenderHandle: upd.Message.From.Username,
				SenderName:   name,
				ChatID:       strconv.FormatInt(upd.Message.Chat.ID, 10),
				ThreadKey:    threadKey,
				MessageID:    strconv.FormatInt(upd.Message.MessageID, 10),
				IsGroup:      isGroup,
				Text:         text,
				ReceivedAt:   time.Now().UTC(),
			})
		}
	}
}

func (a *TelegramAdapter) sanitizeError(err error) error {
	if err == nil {
		return nil
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return fmt.Errorf("telegram %s failed: %s", urlErr.Op, a.scrubToken(urlErr.Err.Error()))
	}
	return errors.New(a.scrubToken(err.Error()))
}

func (a *TelegramAdapter) scrubToken(s string) string {
	tok := strings.TrimSpace(a.Token)
	if tok == "" {
		return s
	}
	return strings.ReplaceAll(s, tok, "[redacted]")
}

func (a *TelegramAdapter) poll(ctx context.Context, offset int64) ([]tgUpdate, error) {
	body, _ := json.Marshal(map[string]any{
		"offset":          offset,
		"timeout":         telegramPollTimeout,
		"allowed_updates": []string{"message"},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.apiURL("getUpdates"), bytes.NewReader(body))
	if err != nil {
		return nil, a.sanitizeError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.httpClient().Do(req)
	if err != nil {
		return nil, a.sanitizeError(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, a.sanitizeError(err)
	}
	var parsed tgUpdateResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("telegram decode: %w", a.sanitizeError(err))
	}
	if !parsed.OK {
		if parsed.Description == "" {
			return nil, fmt.Errorf("telegram HTTP %d", resp.StatusCode)
		}
		return nil, errors.New(a.scrubToken(parsed.Description))
	}
	return parsed.Result, nil
}

func (a *TelegramAdapter) Send(ctx context.Context, reply OutboundReply) error {
	if strings.TrimSpace(a.Token) == "" {
		return errors.New("missing Telegram bot token")
	}
	chunks := SplitChunks(reply.Text, telegramMaxRunes)
	for i, chunk := range chunks {
		payload := map[string]any{
			"chat_id": reply.ChatID,
			"text":    chunk,
		}
		if reply.ThreadKey != "" {
			if tid, err := strconv.ParseInt(reply.ThreadKey, 10, 64); err == nil {
				payload["message_thread_id"] = tid
			}
		}
		if i == 0 && reply.ReplyToMessageID != "" {
			if mid, err := strconv.ParseInt(reply.ReplyToMessageID, 10, 64); err == nil {
				payload["reply_to_message_id"] = mid
			}
		}
		data, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.apiURL("sendMessage"), bytes.NewReader(data))
		if err != nil {
			return a.sanitizeError(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := a.httpClient().Do(req)
		if err != nil {
			return a.sanitizeError(err)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		var parsed struct {
			OK          bool   `json:"ok"`
			Description string `json:"description"`
		}
		if json.Unmarshal(raw, &parsed) != nil || !parsed.OK {
			if parsed.Description != "" {
				return errors.New(a.scrubToken(parsed.Description))
			}
			return fmt.Errorf("telegram sendMessage failed (%d)", resp.StatusCode)
		}
	}
	return nil
}
