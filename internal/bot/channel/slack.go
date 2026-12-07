package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/coder/websocket"

	"miya/internal/bot"
)

const (
	slackDefaultAPI = "https://slack.com/api"
	slackMaxRunes   = 3500
)

var slackMentionRe = regexp.MustCompile(`<@[A-Z0-9]+>\s*`)

// SlackSocketAdapter connects outbound to Slack Socket Mode using an App-Level
// token (xapp-...) for the WebSocket and a Bot token (xoxb-...) for replies.
// No public webhook URL or central relay server is needed.
type SlackSocketAdapter struct {
	BotID      string
	ChannelID  string
	AppToken   string // xapp-...
	BotToken   string // xoxb-...
	APIBaseURL string // optional override for tests
	Client     *http.Client
}

func (a *SlackSocketAdapter) apiURL(method string) string {
	base := strings.TrimRight(a.APIBaseURL, "/")
	if base == "" {
		base = slackDefaultAPI
	}
	return base + "/" + method
}

func (a *SlackSocketAdapter) httpClient() *http.Client {
	if a.Client != nil {
		return a.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

type slackEnvelope struct {
	EnvelopeID string          `json:"envelope_id"`
	Type       string          `json:"type"`
	Payload    json.RawMessage `json:"payload"`
}

type slackEventPayload struct {
	Event struct {
		Type     string `json:"type"`
		Subtype  string `json:"subtype"`
		BotID    string `json:"bot_id"`
		User     string `json:"user"`
		Text     string `json:"text"`
		Channel  string `json:"channel"`
		TS       string `json:"ts"`
		ThreadTS string `json:"thread_ts"`
		ChanType string `json:"channel_type"`
	} `json:"event"`
}

func (a *SlackSocketAdapter) Run(ctx context.Context, onMessage func(InboundMessage), onStatus func(RuntimeStatus)) {
	if strings.TrimSpace(a.AppToken) == "" || strings.TrimSpace(a.BotToken) == "" {
		onStatus(RuntimeStatus{State: "error", Error: "Missing Slack app token (xapp-) or bot token (xoxb-)"})
		return
	}
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			onStatus(RuntimeStatus{State: "off"})
			return
		}
		onStatus(RuntimeStatus{State: "connecting"})
		wsURL, err := a.openSocketURL(ctx)
		if err != nil {
			if ctx.Err() != nil {
				onStatus(RuntimeStatus{State: "off"})
				return
			}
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
		err = a.consumeSocket(ctx, wsURL, onMessage, onStatus)
		if ctx.Err() != nil {
			onStatus(RuntimeStatus{State: "off"})
			return
		}
		if err != nil {
			onStatus(RuntimeStatus{State: "error", Error: err.Error()})
		}
		select {
		case <-ctx.Done():
			onStatus(RuntimeStatus{State: "off"})
			return
		case <-time.After(backoff):
			backoff = min(backoff*2, 30*time.Second)
		}
	}
}

func (a *SlackSocketAdapter) openSocketURL(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.apiURL("apps.connections.open"), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+a.AppToken)
	resp, err := a.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var parsed struct {
		OK    bool   `json:"ok"`
		URL   string `json:"url"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("slack connections.open decode: %w", err)
	}
	if !parsed.OK || parsed.URL == "" {
		if parsed.Error == "" {
			return "", fmt.Errorf("slack connections.open failed (%d)", resp.StatusCode)
		}
		return "", errors.New("slack: " + parsed.Error)
	}
	return parsed.URL, nil
}

func (a *SlackSocketAdapter) consumeSocket(ctx context.Context, wsURL string, onMessage func(InboundMessage), onStatus func(RuntimeStatus)) error {
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	onStatus(RuntimeStatus{State: "connected", LastEvent: time.Now().UTC()})

	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var env slackEnvelope
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		if env.EnvelopeID != "" {
			ack, _ := json.Marshal(map[string]string{"envelope_id": env.EnvelopeID})
			_ = conn.Write(ctx, websocket.MessageText, ack)
		}
		if env.Type == "disconnect" {
			return nil
		}
		if env.Type != "events_api" {
			continue
		}
		var p slackEventPayload
		if json.Unmarshal(env.Payload, &p) != nil {
			continue
		}
		ev := p.Event
		if ev.BotID != "" || ev.Subtype != "" || ev.User == "" {
			continue
		}
		if ev.Type != "app_mention" && !(ev.Type == "message" && ev.ChanType == "im") {
			continue
		}
		text := strings.TrimSpace(slackMentionRe.ReplaceAllString(ev.Text, ""))
		if text == "" {
			continue
		}
		threadTS := ev.ThreadTS
		if threadTS == "" {
			threadTS = ev.TS
		}
		onStatus(RuntimeStatus{State: "connected", LastEvent: time.Now().UTC()})
		isGroup := ev.ChanType != "im"
		onMessage(InboundMessage{
			BotID:      a.BotID,
			ChannelID:  a.ChannelID,
			Kind:       bot.ChannelKindSlack,
			SenderID:   ev.User,
			SenderName: ev.User,
			ChatID:     ev.Channel,
			ThreadKey:  threadTS,
			MessageID:  ev.TS,
			IsGroup:    isGroup,
			Mentioned:  ev.Type == "app_mention",
			Text:       text,
			ReceivedAt: time.Now().UTC(),
		})
	}
}

func (a *SlackSocketAdapter) Send(ctx context.Context, reply OutboundReply) error {
	if strings.TrimSpace(a.BotToken) == "" {
		return errors.New("missing Slack bot token")
	}
	chunks := SplitChunks(reply.Text, slackMaxRunes)
	for _, chunk := range chunks {
		payload := map[string]any{
			"channel": reply.ChatID,
			"text":    chunk,
		}
		if reply.ThreadKey != "" {
			payload["thread_ts"] = reply.ThreadKey
		}
		data, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.apiURL("chat.postMessage"), bytes.NewReader(data))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+a.BotToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := a.httpClient().Do(req)
		if err != nil {
			return err
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		var parsed struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &parsed) != nil || !parsed.OK {
			if parsed.Error != "" {
				return errors.New("slack: " + parsed.Error)
			}
			return fmt.Errorf("slack chat.postMessage failed (%d)", resp.StatusCode)
		}
	}
	return nil
}
