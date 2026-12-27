package client

import (
	"encoding/json"
	"fmt"
	"time"

	"miya/internal/bot"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/textutil"
)

type MobileBots struct {
	Detail   *bot.Detail
	Loading  bool
	Saving   bool
	Err      string
	Note     string
	Pending  string
	Action   string
	SentAt   time.Time
}

func (m *Client) sendBotRequest(req phoneproto.BotRequest) bool {
	if !m.CanSend() || !m.State.BotsSupported {
		m.Bots.Loading = false
		m.Bots.Saving = false
		m.Bots.Pending = ""
		if !m.CanSend() {
			m.Bots.Err = m.disconnectedSendError()
		}
		return false
	}
	raw, err := json.Marshal(req)
	if err != nil {
		m.Bots.Err = err.Error()
		return false
	}
	id := textutil.NewID()
	m.Bots.Pending = id
	m.Bots.Action = req.Action
	m.Bots.SentAt = time.Now()
	m.Bots.Err = ""
	m.Bots.Note = ""
	if req.Action == "detail" || req.Action == "list" {
		m.Bots.Loading = true
	} else {
		m.Bots.Saving = true
	}
	conn, gen := m.Conn, m.Generation
	wire := remote.Request{Op: "bots", RequestID: id, Bot: raw}
	go func() {
		if err := m.write(conn, wire); err != nil {
			m.onMain(gen, func() {
				if m.Bots.Pending == id {
					m.Bots.Pending, m.Bots.Loading, m.Bots.Saving = "", false, false
					m.Bots.Err = err.Error()
				}
			})
		}
	}()
	return true
}

func (m *Client) LoadBotDetail(botID string) {
	m.sendBotRequest(phoneproto.BotRequest{Action: "detail", ID: botID})
}

func (m *Client) CreateBot(in bot.CreateInput) {
	cp := in
	m.sendBotRequest(phoneproto.BotRequest{Action: "create", Create: &cp})
}

func (m *Client) UpdateBot(in bot.UpdateInput) {
	cp := in
	m.sendBotRequest(phoneproto.BotRequest{Action: "update", Update: &cp})
}

func (m *Client) DeleteBot(botID string, removeFiles bool) {
	m.sendBotRequest(phoneproto.BotRequest{Action: "delete", ID: botID, RemoveFiles: removeFiles})
}

func (m *Client) ResetBotChat(botID string) {
	m.sendBotRequest(phoneproto.BotRequest{Action: "new-chat", ID: botID})
}

func (m *Client) SaveBotFiles(in bot.FilesUpdate) {
	cp := in
	m.sendBotRequest(phoneproto.BotRequest{Action: "save-files", Files: &cp})
}

func (m *Client) UndoBotMemory(botID string) {
	m.sendBotRequest(phoneproto.BotRequest{Action: "undo-memory", ID: botID})
}

func (m *Client) ConfigureBotLookAround(in bot.LookAroundUpdate) {
	cp := in
	m.sendBotRequest(phoneproto.BotRequest{Action: "look-around", LookAround: &cp})
}

func (m *Client) RunBotLookAroundNow(botID string) {
	m.sendBotRequest(phoneproto.BotRequest{Action: "look-now", ID: botID})
}

func (m *Client) TidyBotMemory(botID string) {
	m.sendBotRequest(phoneproto.BotRequest{Action: "tidy-memory", ID: botID})
}

func (m *Client) SaveBotChannel(in bot.ChannelSaveInput) {
	cp := in
	m.sendBotRequest(phoneproto.BotRequest{Action: "save-channel", Channel: &cp})
}

func (m *Client) DeleteBotChannel(botID, channelID string) {
	m.sendBotRequest(phoneproto.BotRequest{Action: "delete-channel", ID: botID, ChannelID: channelID})
}

func (m *Client) ReceiveBots(raw json.RawMessage, message string) {
	var reply phoneproto.BotReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		m.Bots.Loading = false
		m.Bots.Saving = false
		m.Bots.Err = tr("Failed to read bot response")
		return
	}
	if m.Bots.Pending != "" && reply.RequestID != "" && reply.RequestID != m.Bots.Pending {
		return
	}
	m.Bots.Pending, m.Bots.Loading, m.Bots.Saving = "", false, false
	if message != "" {
		m.Bots.Err = message
		return
	}
	if reply.Bots != nil {
		m.State.Bots = reply.Bots
	}
	if reply.Detail != nil {
		cp := *reply.Detail
		m.Bots.Detail = &cp
	}
	switch reply.Action {
	case "look-now":
		m.Bots.Note = tr("Started Look around check")
	case "tidy-memory":
		if reply.Tidy != nil && reply.Tidy.Changed {
			m.Bots.Note = fmt.Sprintf(tr("Removed %d duplicates, kept %d lines"), reply.Tidy.RemovedDuplicate, reply.Tidy.KeptLines)
		} else {
			m.Bots.Note = tr("Saved")
		}
	case "undo-memory":
		m.Bots.Note = tr("Restored previous memory")
	case "save-channel":
		m.Bots.Note = tr("Saved channel")
	case "detail", "list", "":
	default:
		m.Bots.Note = tr("Saved")
	}
}
