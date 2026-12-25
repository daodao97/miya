package controller

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"miya/internal/agent/policy"
	"miya/internal/automation"
	"miya/internal/bot"
	botchannel "miya/internal/bot/channel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/textutil"
)

// startBotServices starts outbound channel adapters and nightly idle memory
// tidy-up on the background service controller.
func (c *Controller) startBotServices() {
	if c.Remote != nil || c.botsState.store == nil {
		return
	}
	root := c.botsState.store.Root()
	if c.botsState.secrets == nil {
		c.botsState.secrets = bot.NewSecretStore(root)
	}
	if c.botsState.channels == nil {
		c.botsState.channels = botchannel.NewManager(c.parentContext(), root, c.botsState.secrets, botChannelHost{c})
	}
	c.syncBotChannels()
	c.startBotTidyLoop()
}

func (c *Controller) stopBotRuntime() {
	if c.botsState.tidyStop != nil {
		c.botsState.tidyStop()
		c.botsState.tidyStop = nil
	}
	if c.botsState.channels != nil {
		c.botsState.channels.Stop()
	}
}

func (c *Controller) hasActiveBotChannels() bool {
	return c.botsState.channels != nil && c.botsState.channels.HasActive()
}

func (c *Controller) syncBotChannels() {
	if c.Remote != nil || c.botsState.store == nil || c.botsState.channels == nil {
		return
	}
	c.botsState.channels.Sync(c.botsState.store.All())
}

func (c *Controller) startBotTidyLoop() {
	if c.botsState.tidyStop != nil || c.Remote != nil {
		return
	}
	done := make(chan struct{})
	c.botsState.tidyStop = func() {
		select {
		case <-done:
		default:
			close(done)
		}
	}
	go func() {
		ticker := time.NewTicker(30 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-c.parentContext().Done():
				return
			case <-ticker.C:
				c.Dispatch(c.runIdleBotMemoryTidy)
			}
		}
	}()
}

// runIdleBotMemoryTidy tidies MEMORY.md at most once per day after 03:00 local
// time while the user has no foreground turns running and the bot is idle.
func (c *Controller) runIdleBotMemoryTidy() {
	if c.Remote != nil || c.botsState.store == nil {
		return
	}
	if c.Pressure != nil && c.Pressure.Waiting() {
		return
	}
	now := time.Now()
	if now.Hour() < 3 {
		return
	}
	todayCutoff := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, now.Location())
	for _, b := range c.botsState.store.All() {
		if b.Paused || !b.MemoryTidy.Enabled {
			continue
		}
		if !b.MemoryTidy.LastTidied.IsZero() && !b.MemoryTidy.LastTidied.Before(todayCutoff) {
			continue
		}
		home := c.botsState.store.HomePath(b)
		if c.ProjectBusy(home) {
			continue
		}
		if _, res, err := c.botsState.store.TidyMemory(b.ID); err == nil && res.Changed {
			c.botsChanged()
		}
	}
}

// enrichBotDetail populates live Workbench data (Needs-you Attention items,
// Automations, Threads, delegated Tasks, and live Channel statuses).
func (c *Controller) enrichBotDetail(d bot.Detail) bot.Detail {
	b, ok := c.BotForPath(d.Bot.HomePath)
	if !ok && c.botsState.store != nil {
		b, _ = c.botsState.store.Get(d.Bot.ID)
	}
	home := d.Bot.HomePath

	// 1. Conversations in this bot's home + waiting state cards.
	threads := c.projectThreads(home)
	threadRefs := map[string]bool{}
	for _, t := range threads {
		if ref := c.ThreadRef(t).URL(); ref != "" {
			threadRefs[ref] = true
		}
		ts := bot.ThreadSummary{
			ID:             t.ID,
			ServerID:       t.ServerID,
			Title:          strings.TrimSpace(t.Title),
			Agent:          model.ThreadAgent(t),
			Busy:           t.Busy || t.Loading,
			LastActivityAt: t.LastActivityAt,
			IsHome:         t.ServerID != "" && t.ServerID == d.Bot.HomeServerID,
		}
		if ts.Title == "" {
			ts.Title = d.Bot.Name
		}
		if card, hasCard := c.StateCard(t); hasCard && card.Waiting() {
			ts.WaitingFor = card.WaitingFor
			d.Attention = append(d.Attention, bot.AttentionItem{
				Kind:     "waiting",
				Title:    ts.Title,
				Detail:   card.WaitingFor,
				At:       time.UnixMilli(card.WrittenAtMs),
				ThreadID: t.ID,
			})
		}
		d.Threads = append(d.Threads, ts)
	}
	sort.SliceStable(d.Threads, func(i, j int) bool {
		return d.Threads[i].LastActivityAt > d.Threads[j].LastActivityAt
	})

	// 2. Automations belonging to this bot + their NeedsAttention items.
	if c.Auto != nil {
		now := c.Auto.Now()
		var botViews []automation.View
		for _, a := range c.Auto.Store.Automations {
			v := c.Auto.View(a, now)
			if v.BotID == d.Bot.ID || v.Project == home || (d.LookAround.AutomationID != "" && v.ID == d.LookAround.AutomationID) {
				botViews = append(botViews, v)
				sum := bot.AutomationSummary{
					ID:           v.ID,
					Name:         v.Name,
					Project:      v.Project,
					ScheduleText: v.ScheduleText,
					Access:       string(v.Access),
					Enabled:      v.Enabled,
					Running:      v.Running,
					Next:         v.Next,
					IsLookAround: v.ID == d.LookAround.AutomationID,
				}
				for i := len(v.Runs) - 1; i >= 0; i-- {
					r := v.Runs[i]
					if r.Result != automation.Running && r.Result != automation.Skipped {
						sum.LastResult = r.Result
						sum.LastSummary = r.Summary
						break
					}
				}
				d.Automations = append(d.Automations, sum)
			}
		}
		for _, att := range automation.NeedsAttention(botViews) {
			d.Attention = append(d.Attention, bot.AttentionItem{
				Kind:       att.Kind,
				Title:      att.Name,
				Detail:     att.Detail,
				At:         att.At,
				Automation: att.ID,
				Review:     att.Review,
			})
		}
	}

	// 3. Active/recent delegated tasks started by this bot's conversations.
	if c.Collaboration != nil && c.Collaboration.Manager != nil && len(threadRefs) > 0 {
		snap := c.Collaboration.Manager.View()
		for _, task := range snap.Tasks {
			if !threadRefs[task.From] {
				continue
			}
			d.ActiveTasks = append(d.ActiveTasks, bot.TaskSummary{
				ID:        task.ID,
				Title:     textutil.FirstNonEmpty(task.Title, task.Prompt),
				Workspace: task.Workspace,
				Agent:     task.Agent,
				State:     string(task.State),
			})
		}
		sort.SliceStable(d.ActiveTasks, func(i, j int) bool {
			return d.ActiveTasks[i].ID > d.ActiveTasks[j].ID
		})
		if len(d.ActiveTasks) > 10 {
			d.ActiveTasks = d.ActiveTasks[:10]
		}
	}

	// 4. Live external channel statuses.
	if c.botsState.channels != nil {
		d.Channels = c.botsState.channels.StatusesForBot(b)
	} else if len(b.Channels) > 0 {
		for _, ch := range b.Channels {
			hasToken := c.botsState.secrets != nil && c.botsState.secrets.HasToken(b.ID, ch.ID)
			d.Channels = append(d.Channels, bot.ChannelStatus{
				ChannelConfig: ch,
				HasToken:      hasToken,
				State:         "off",
			})
		}
	}

	return d
}

// ConfigureBotLookAround creates, updates, or pauses a bot's built-in
// read-only Look around automation.
func (c *Controller) ConfigureBotLookAround(in bot.LookAroundUpdate) (bot.Detail, error) {
	if c.Remote != nil {
		var detail bot.Detail
		err := c.Remote.Call("botLookAround", in, &detail)
		return detail, err
	}
	store, err := c.ensureBotStore()
	if err != nil {
		return bot.Detail{}, err
	}
	b, ok := store.Get(in.ID)
	if !ok {
		return bot.Detail{}, bot.ErrNotFound
	}
	cfg := b.LookAround
	cfg.Enabled = in.Enabled
	if in.Schedule != nil {
		cfg.Schedule = strings.TrimSpace(*in.Schedule)
	}
	if cfg.Schedule == "" {
		cfg.Schedule = bot.DefaultLookAroundCron
	}
	if in.Focus != nil {
		cfg.Focus = strings.TrimSpace(*in.Focus)
	}
	if c.Auto != nil {
		if cfg.Enabled {
			agent := textutil.FirstNonEmpty(b.Agent, model.AgentCodex)
			pid := b.ProfileID
			if pid == "" {
				if b.Agent != "" {
					pid = model.LegacyProfileID(b.Agent)
				} else if len(c.Profiles.Profiles) > 0 {
					pid = c.DefaultProfileID(agent)
				}
			}
			a := automation.Automation{
				ID:           cfg.AutomationID,
				Name:         b.Name + " · Look around",
				Project:      store.HomePath(b),
				BotID:        b.ID,
				Agent:        agent,
				ProfileID:    pid,
				Schedule:     cfg.Schedule,
				Instructions: lookAroundInstructions(b.Name, cfg.Focus),
				Rounds:       1,
				Enabled:      !b.Paused,
				Access:       automation.AccessRead,
			}
			saved, err := c.Auto.Save(a)
			if err != nil {
				return bot.Detail{}, err
			}
			cfg.AutomationID = saved.ID
		} else if cfg.AutomationID != "" {
			_, _ = c.AutomationOp("automationToggle", automation.Request{ID: cfg.AutomationID, Enabled: false})
		}
	}
	if _, err := store.UpdateLookAround(b.ID, cfg); err != nil {
		return bot.Detail{}, err
	}
	c.botsChanged()
	return c.BotDetail(b.ID)
}

// RunBotLookAroundNow runs the bot's Look around automation immediately.
func (c *Controller) RunBotLookAroundNow(id string) error {
	if c.Remote != nil {
		return c.Remote.Call("botLookNow", id, nil)
	}
	store, err := c.ensureBotStore()
	if err != nil {
		return err
	}
	b, ok := store.Get(id)
	if !ok {
		return bot.ErrNotFound
	}
	if b.Paused {
		return errors.New("This bot is paused. Resume it before running Look around.")
	}
	if c.Auto == nil {
		return errors.New("Automations require the Miya background service")
	}
	autoID := b.LookAround.AutomationID
	if autoID == "" {
		// Create the read-only automation on demand (paused if LookAround wasn't enabled) so RunNow works.
		cfg := b.LookAround
		if cfg.Schedule == "" {
			cfg.Schedule = bot.DefaultLookAroundCron
		}
		agent := textutil.FirstNonEmpty(b.Agent, model.AgentCodex)
		pid := b.ProfileID
		if pid == "" {
			if b.Agent != "" {
				pid = model.LegacyProfileID(b.Agent)
			} else if len(c.Profiles.Profiles) > 0 {
				pid = c.DefaultProfileID(agent)
			}
		}
		saved, err := c.Auto.Save(automation.Automation{
			Name:         b.Name + " · Look around",
			Project:      store.HomePath(b),
			BotID:        b.ID,
			Agent:        agent,
			ProfileID:    pid,
			Schedule:     cfg.Schedule,
			Instructions: lookAroundInstructions(b.Name, cfg.Focus),
			Rounds:       1,
			Enabled:      cfg.Enabled,
			Access:       automation.AccessRead,
		})
		if err != nil {
			return err
		}
		cfg.AutomationID = saved.ID
		if _, err := store.UpdateLookAround(b.ID, cfg); err != nil {
			return err
		}
		autoID = saved.ID
	}
	return c.AutomationCall("automationRunNow", automation.Request{ID: autoID}, nil)
}

func lookAroundInstructions(botName, focus string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Read-only workspace briefing (Look around) for %s.\n", botName)
	b.WriteString("1. Call `list_projects` to inspect all registered projects (including live Git branch, dirty file counts, ahead/behind commits, busy threads, and waiting counts), and call `list_tasks` to check active, failed, or waiting delegated tasks.\n")
	b.WriteString("2. For any project with waiting conversations, busy work, or notable Git changes, inspect `list_threads(project=...)`.\n")
	b.WriteString("3. Surface only actionable items: conversations waiting for the owner, stalled/failed tasks, dirty working trees or unpushed/behind branches worth attention.\n")
	if focus != "" {
		fmt.Fprintf(&b, "4. Pay special attention to: %s\n", focus)
	}
	b.WriteString("5. This run is strictly read-only: do not edit files, commit, push, or send external messages.\n")
	b.WriteString("6. Call `report_result` with concise, scannable findings grouped by project; set `needs_user: true` with `user_action` only when something genuinely needs the owner's decision or follow-up. If everything is clean and quiet, report that there is nothing to report.")
	return b.String()
}

// TidyBotMemory runs deterministic MEMORY.md cleanup (dedup + secret redaction)
// while saving an Undo snapshot first.
func (c *Controller) TidyBotMemory(id string) (bot.Detail, bot.TidyResult, error) {
	if c.Remote != nil {
		var out struct {
			Detail bot.Detail     `json:"detail"`
			Result bot.TidyResult `json:"result"`
		}
		err := c.Remote.Call("botTidyMemory", id, &out)
		return out.Detail, out.Result, err
	}
	store, err := c.ensureBotStore()
	if err != nil {
		return bot.Detail{}, bot.TidyResult{}, err
	}
	detail, res, err := store.TidyMemory(id)
	if err != nil {
		return bot.Detail{}, bot.TidyResult{}, err
	}
	c.botsChanged()
	return c.enrichBotDetail(detail), res, nil
}

// SaveBotChannel creates or updates an outbound channel config and its secrets.
func (c *Controller) SaveBotChannel(in bot.ChannelSaveInput) (bot.Detail, error) {
	if c.Remote != nil {
		var detail bot.Detail
		err := c.Remote.Call("botSaveChannel", in, &detail)
		return detail, err
	}
	store, err := c.ensureBotStore()
	if err != nil {
		return bot.Detail{}, err
	}
	if c.botsState.secrets == nil {
		c.botsState.secrets = bot.NewSecretStore(store.Root())
	}
	cfg := bot.ChannelConfig{
		ID:           in.ChannelID,
		Kind:         in.Kind,
		Label:        strings.TrimSpace(in.Label),
		BaseURL:      strings.TrimSpace(in.BaseURL),
		Enabled:      in.Enabled,
		AllowedChats: in.AllowedChats,
		AllowedUsers: in.AllowedUsers,
		Access:       strings.TrimSpace(in.Access),
		SessionMode:  strings.TrimSpace(in.SessionMode),
	}
	saved, _, err := store.SaveChannel(in.BotID, cfg)
	if err != nil {
		return bot.Detail{}, err
	}
	if in.BotToken != "" || in.AppToken != "" {
		sec, _ := c.botsState.secrets.Get(in.BotID, saved.ID)
		if in.BotToken != "" {
			sec.BotToken = strings.TrimSpace(in.BotToken)
		}
		if in.AppToken != "" {
			sec.AppToken = strings.TrimSpace(in.AppToken)
		}
		if err := c.botsState.secrets.Put(in.BotID, saved.ID, sec); err != nil {
			return bot.Detail{}, err
		}
	}
	c.syncBotChannels()
	c.botsChanged()
	return c.BotDetail(in.BotID)
}

// DeleteBotChannel removes a channel config and its stored secrets from a bot.
func (c *Controller) DeleteBotChannel(botID, channelID string) (bot.Detail, error) {
	if c.Remote != nil {
		var detail bot.Detail
		err := c.Remote.Call("botDeleteChannel", struct {
			BotID     string `json:"botId"`
			ChannelID string `json:"channelId"`
		}{BotID: botID, ChannelID: channelID}, &detail)
		return detail, err
	}
	store, err := c.ensureBotStore()
	if err != nil {
		return bot.Detail{}, err
	}
	if _, err := store.DeleteChannel(botID, channelID); err != nil {
		return bot.Detail{}, err
	}
	if c.botsState.secrets != nil {
		_ = c.botsState.secrets.Delete(botID, channelID)
	}
	c.syncBotChannels()
	c.botsChanged()
	return c.BotDetail(botID)
}

type botChannelHost struct{ c *Controller }

func (h botChannelHost) DispatchExternal(req botchannel.DispatchRequest) (botchannel.DispatchResult, error) {
	v, err := h.c.onMain(func() (any, error) {
		store, err := h.c.ensureBotStore()
		if err != nil {
			return nil, err
		}
		b, ok := store.Get(req.BotID)
		if !ok {
			return nil, bot.ErrNotFound
		}
		if b.Paused {
			return nil, errors.New("bot is paused")
		}
		home := store.HomePath(b)
		targetServer, targetAgent := req.MappedServer, req.MappedAgent
		if req.UseHomeChat {
			targetServer, targetAgent = b.HomeServerID, b.HomeAgent
		}
		var existing model.Thread
		if targetServer != "" {
			for _, t := range h.c.projectThreads(home) {
				if t.ServerID == targetServer && (targetAgent == "" || model.ThreadAgent(t) == targetAgent) {
					existing = t
					break
				}
			}
		}
		perm := "on-request"
		switch req.Channel.Access {
		case "full":
			perm = "never"
		case "read":
			perm = policy.Read
		case "edit":
			perm = policy.Edit
		default:
			if b.Policy != "" {
				perm = policy.Normalize(b.Policy)
			}
		}
		agent := textutil.FirstNonEmpty(b.Agent, model.AgentCodex)
		if existing.ID != 0 {
			agent = model.ThreadAgent(existing)
		}
		sendReq := model.SendRequest{
			ThreadID: existing.ID,
			Project:  home,
			Agent:    agent,
			Text:     req.Prompt,
			TurnNote: req.TurnNote,
			Policy:   perm,
		}
		tid := h.c.SubmitExpanded(sendReq)
		if tid == 0 {
			msg := h.c.LastSubmitError
			if msg == "" {
				msg = "agent is unavailable"
			}
			return nil, errors.New(msg)
		}
		t := h.c.ThreadWithID(tid)
		return botchannel.DispatchResult{
			ThreadID: tid,
			ServerID: t.ServerID,
			Agent:    model.ThreadAgent(t),
		}, nil
	})
	if err != nil {
		return botchannel.DispatchResult{}, err
	}
	return v.(botchannel.DispatchResult), nil
}

func (h botChannelHost) OnChannelStatusChanged() {
	h.c.Dispatch(func() { h.c.botsChanged() })
}

func (c *Controller) notifyBotChannelSettled(old, next model.Thread) {
	if c.botsState.channels == nil || !(old.Busy && !next.Busy) {
		return
	}
	lastUser := -1
	for i := len(next.Messages) - 1; i >= 0; i-- {
		if next.Messages[i].Role == "user" {
			lastUser = i
			break
		}
	}
	reply := ""
	isContinuation := false
	if lastUser >= 0 {
		userText := strings.TrimSpace(next.Messages[lastUser].Content)
		isContinuation = strings.HasPrefix(userText, model.DelegationNoticeHeading) ||
			strings.HasPrefix(userText, "[Miya follow-up]")
		if lastUser+1 < len(next.Messages) {
			reply = strings.TrimSpace(msgfmt.LastReply(next.Messages[lastUser+1:]))
		}
	}
	hasPendingWork := !next.StopRequested && c.threadHasPendingDelegations(next)
	c.botsState.channels.OnThreadSettledWithContinuation(
		next.ID,
		next.ServerID,
		model.ThreadAgent(next),
		reply,
		!botTurnSucceeded(next),
		isContinuation,
		hasPendingWork,
	)
}

func (c *Controller) threadHasPendingDelegations(t model.Thread) bool {
	if c.Collaboration == nil || c.Collaboration.Manager == nil {
		return false
	}
	ref := c.ThreadRef(t).URL()
	if ref == "" {
		return false
	}
	snap := c.Collaboration.Manager.View()
	for _, w := range snap.Watches {
		if w.Notify == ref && w.State.Live() {
			return true
		}
	}
	for _, d := range snap.Deliveries {
		if d.Notify == ref && d.State.Live() {
			return true
		}
	}
	return false
}
