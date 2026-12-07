package controller

import (
	"encoding/json"

	"miya/internal/async"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
)

func (ps *phoneSession) onBots(r remote.Request) bool {
	var req phoneproto.BotRequest
	if len(r.Bot) > 0 && json.Unmarshal(r.Bot, &req) != nil {
		data, _ := json.Marshal(phoneproto.BotReply{RequestID: r.RequestID})
		return ps.send(remote.Frame{Type: "bots", Data: data, Error: "Invalid bot request"})
	}
	type result struct {
		reply phoneproto.BotReply
		err   string
	}
	res, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() result {
		reply := phoneproto.BotReply{RequestID: r.RequestID, Action: req.Action}
		switch req.Action {
		case "", "list":
			reply.Bots = ps.c.BotViews()
		case "detail":
			d, err := ps.c.BotDetail(req.ID)
			if err != nil {
				return result{reply: reply, err: err.Error()}
			}
			reply.Detail = &d
		case "create":
			if req.Create == nil {
				return result{reply: reply, err: "Missing bot details"}
			}
			v, err := ps.c.CreateBot(*req.Create)
			if err != nil {
				return result{reply: reply, err: err.Error()}
			}
			reply.Bot = &v
			if d, err := ps.c.BotDetail(v.ID); err == nil {
				reply.Detail = &d
			}
			reply.Bots = ps.c.BotViews()
		case "update":
			if req.Update == nil {
				return result{reply: reply, err: "Missing bot update"}
			}
			v, err := ps.c.UpdateBot(*req.Update)
			if err != nil {
				return result{reply: reply, err: err.Error()}
			}
			reply.Bot = &v
			if d, err := ps.c.BotDetail(v.ID); err == nil {
				reply.Detail = &d
			}
			reply.Bots = ps.c.BotViews()
		case "save-files":
			if req.Files == nil {
				return result{reply: reply, err: "Missing bot files"}
			}
			d, err := ps.c.SaveBotFiles(*req.Files)
			if err != nil {
				return result{reply: reply, err: err.Error()}
			}
			reply.Detail = &d
			reply.Bots = ps.c.BotViews()
		case "undo-memory":
			d, err := ps.c.UndoBotMemory(req.ID)
			if err != nil {
				return result{reply: reply, err: err.Error()}
			}
			reply.Detail = &d
			reply.Bots = ps.c.BotViews()
		case "new-chat":
			if err := ps.c.ResetBotChat(req.ID); err != nil {
				return result{reply: reply, err: err.Error()}
			}
			reply.Bots = ps.c.BotViews()
		case "delete":
			if err := ps.c.DeleteBot(req.ID, req.RemoveFiles); err != nil {
				return result{reply: reply, err: err.Error()}
			}
			reply.Bots = ps.c.BotViews()
		case "look-around":
			if req.LookAround == nil {
				return result{reply: reply, err: "Missing Look around settings"}
			}
			d, err := ps.c.ConfigureBotLookAround(*req.LookAround)
			if err != nil {
				return result{reply: reply, err: err.Error()}
			}
			reply.Detail = &d
			reply.Bots = ps.c.BotViews()
		case "look-now":
			if err := ps.c.RunBotLookAroundNow(req.ID); err != nil {
				return result{reply: reply, err: err.Error()}
			}
			if d, err := ps.c.BotDetail(req.ID); err == nil {
				reply.Detail = &d
			}
		case "tidy-memory":
			d, tidyRes, err := ps.c.TidyBotMemory(req.ID)
			if err != nil {
				return result{reply: reply, err: err.Error()}
			}
			reply.Detail = &d
			reply.Tidy = &tidyRes
			reply.Bots = ps.c.BotViews()
		case "save-channel":
			if req.Channel == nil {
				return result{reply: reply, err: "Missing channel settings"}
			}
			d, err := ps.c.SaveBotChannel(*req.Channel)
			if err != nil {
				return result{reply: reply, err: err.Error()}
			}
			reply.Detail = &d
			reply.Bots = ps.c.BotViews()
		case "delete-channel":
			d, err := ps.c.DeleteBotChannel(req.ID, req.ChannelID)
			if err != nil {
				return result{reply: reply, err: err.Error()}
			}
			reply.Detail = &d
			reply.Bots = ps.c.BotViews()
		default:
			return result{reply: reply, err: "Unknown bot action"}
		}
		return result{reply: reply}
	})
	if !ok {
		return false
	}
	data, _ := json.Marshal(res.reply)
	return ps.send(remote.Frame{Type: "bots", Data: data, Error: res.err})
}
