package controller

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	agentpolicy "miya/internal/agent/policy"
	"miya/internal/agent/profile"
	"miya/internal/automation"
	"miya/internal/bot"
	botchannel "miya/internal/bot/channel"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/memory/manager"
	projectgit "miya/internal/project/git"
	"miya/internal/textutil"
	"miya/internal/uiruntime"
)

type botControllerState struct {
	store      *bot.Store
	secrets    *bot.SecretStore
	turns      *bot.TurnContext
	channels   *botchannel.Manager
	tidyStop   func()
	turnSeq    atomic.Uint64
	recipients map[int][]string // explicit group addressees for the active turn
}

func (c *Controller) initBotSignals() {
	if c.Bots == nil || c.SetBots == nil {
		c.Bots, c.SetBots = uiruntime.CreateSignal([]bot.View{})
	}
}

// InitBots opens the bot store at root (defaulting to bot.DefaultDir()) and
// loads existing bots into controller state.
func (c *Controller) InitBots(root string) {
	c.initBotSignals()
	if c.Remote != nil {
		return
	}
	if root == "" {
		root = bot.DefaultDir()
	}
	store, err := bot.NewStore(root)
	if err != nil {
		log.Printf("miya: bots store: %v", err)
		return
	}
	c.botsState.store = store
	c.botsState.secrets = bot.NewSecretStore(store.Root())
	c.botsState.turns = bot.NewTurnContext()
	c.SetBots(store.List())
}

// EnsureDefaultBot seeds the built-in Miya coordinator bot on fresh setups so
// users have a ready-to-use cross-project assistant out of the box.
func (c *Controller) EnsureDefaultBot() {
	if c.Remote != nil || c.botsState.store == nil {
		return
	}
	agent := ""
	if avail := c.AvailableAgents(); len(avail) > 0 {
		agent = avail[0]
		if cur := c.CurrentAgent(); cur != "" {
			for _, id := range avail {
				if id == cur {
					agent = cur
					break
				}
			}
		}
	}
	if agent == "" {
		agent = textutil.FirstNonEmpty(c.CurrentAgent(), model.AgentCodex)
	}
	pid := ""
	if len(c.Profiles.Profiles) > 0 && agent != "" {
		pid = c.DefaultProfileID(agent)
	}
	pol := agentpolicy.Normalize(c.SelectedPermissionPolicy())
	if _, created, err := c.botsState.store.EnsureDefault(agent, pid, pol); err != nil {
		log.Printf("miya: ensure default bot: %v", err)
	} else if created {
		c.botsChanged()
	}
}

func (c *Controller) ensureBotStore() (*bot.Store, error) {
	if c.botsState.store != nil {
		return c.botsState.store, nil
	}
	store, err := bot.NewStore(bot.DefaultDir())
	if err != nil {
		return nil, err
	}
	c.botsState.store = store
	if c.botsState.turns == nil {
		c.botsState.turns = bot.NewTurnContext()
	}
	return store, nil
}

func (c *Controller) botsChanged() {
	if c.botsState.store != nil && c.SetBots != nil {
		c.SetBots(c.botsState.store.List())
	}
	c.BotsRevision++
	c.stateChanged()
}

// BotModelChoices returns the available model and thinking effort IDs for a
// bot's configured agent/profile so settings can offer lightweight overrides.
func (c *Controller) BotModelChoices(agentID, profileID string) ([]string, []string) {
	agentID = model.NormalizeAgentID(agentID)
	if agentID == "" {
		return nil, nil
	}
	if len(c.Profiles.Profiles) > 0 && strings.TrimSpace(profileID) != "" {
		if b, err := c.BackendForProfile(profileID); err == nil && b != nil {
			return b.ModelChoices(), b.EffortChoices()
		}
	}
	if b := c.BackendFor(agentID); b != nil {
		return b.ModelChoices(), b.EffortChoices()
	}
	return nil, nil
}

// BotViews returns all configured bots on this host (or mirrored from service).
func (c *Controller) BotViews() []bot.View {
	if c.Remote != nil {
		if c.Bots != nil {
			return append([]bot.View(nil), c.Bots()...)
		}
		return nil
	}
	if c.botsState.store != nil {
		return c.botsState.store.List()
	}
	if c.Bots != nil {
		return append([]bot.View(nil), c.Bots()...)
	}
	return nil
}

// isBotHomePath reports whether path lives under the bots home root (either
// this controller's store root or the default appdir bots root).
func (c *Controller) isBotHomePath(path string) bool {
	if path == "" {
		return false
	}
	if c.botsState.store != nil && c.botsState.store.IsHomePath(path) {
		return true
	}
	return bot.IsHomePath(path)
}

func (c *Controller) isInternalWorkspace(path string) bool {
	return legacyContactWorkspace(path) || c.isBotHomePath(path) || isDesktopVoiceWorkspace(path)
}

// BotForPath returns the bot owning workspace path, if any.
func (c *Controller) BotForPath(path string) (bot.Bot, bool) {
	if path == "" {
		return bot.Bot{}, false
	}
	if c.botsState.store != nil {
		return c.botsState.store.ByHomePath(path)
	}
	// Mirror windows can match against mirrored BotViews.
	clean := filepath.Clean(path)
	for _, v := range c.BotViews() {
		if filepath.Clean(v.HomePath) == clean {
			return bot.Bot{
				ID: v.ID, Builtin: v.Builtin, Version: v.Version, Name: v.Name, Avatar: v.Avatar, Folder: v.Folder, Members: v.Members,
				Agent: v.Agent, ProfileID: v.ProfileID, Model: v.Model, Effort: v.Effort, Policy: v.Policy,
				Paused: v.Paused, FirstRun: v.FirstRun, HomeServerID: v.HomeServerID,
				HomeAgent: v.HomeAgent, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt,
			}, true
		}
	}
	return bot.Bot{}, false
}

// BotIDForWorkspace returns the bot ID owning workspace path, or "" if not a bot home.
func (c *Controller) BotIDForWorkspace(path string) string {
	b, ok := c.BotForPath(path)
	if !ok {
		return ""
	}
	return b.ID
}

// IsRegisteredProject reports whether path is an explicit non-internal project in Miya.
func (c *Controller) IsRegisteredProject(path string) bool {
	if path == "" || c.isInternalWorkspace(path) {
		return false
	}
	clean := filepath.Clean(path)
	if c.Projects != nil {
		for _, p := range c.Projects() {
			if filepath.Clean(p.Path) == clean {
				return true
			}
		}
	}
	return false
}

// RegisteredProjects returns all registered code projects on this machine for
// MCP tools, enriched with waiting-thread counts and live Git status.
func (c *Controller) RegisteredProjects() []mcpproto.ProjectInfo {
	if c.Projects == nil {
		return nil
	}
	projects := c.Projects()
	out := make([]mcpproto.ProjectInfo, 0, len(projects))
	for _, p := range projects {
		if c.isInternalWorkspace(p.Path) {
			continue
		}
		threads := c.projectThreads(p.Path)
		busy := false
		waiting := 0
		for _, t := range threads {
			if t.Busy || t.Loading {
				busy = true
			}
			if c.ThreadAwaitsUser(t) {
				waiting++
			}
		}
		out = append(out, mcpproto.ProjectInfo{
			Name:    p.Name,
			Path:    p.Path,
			Busy:    busy,
			Threads: len(threads),
			Waiting: waiting,
		})
	}
	if len(out) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		defer cancel()
		var wg sync.WaitGroup
		for i := range out {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				st, err := projectgit.CollectRepoStatus(ctx, out[idx].Path)
				if err != nil || !st.IsRepo {
					return
				}
				out[idx].Branch = st.HeadLabel()
				out[idx].Dirty = st.TotalChanges()
				out[idx].Ahead = st.Ahead
				out[idx].Behind = st.Behind
			}(i)
		}
		wg.Wait()
	}
	return out
}

func (c *Controller) CreateBot(in bot.CreateInput) (bot.View, error) {
	if c.Remote != nil {
		var view bot.View
		err := c.Remote.Call("botCreate", in, &view)
		return view, err
	}
	store, err := c.ensureBotStore()
	if err != nil {
		return bot.View{}, err
	}
	if in.Agent != "" {
		in.Agent = model.NormalizeAgentID(in.Agent)
	}
	in.ProfileID = strings.TrimSpace(in.ProfileID)
	if len(c.Profiles.Profiles) > 0 {
		if in.ProfileID != "" {
			p, ok := c.Profiles.Find(in.ProfileID)
			if !ok {
				return bot.View{}, fmt.Errorf("profile %q not found", in.ProfileID)
			}
			if _, err := c.BackendForProfile(in.ProfileID); err != nil {
				return bot.View{}, err
			}
			if in.Agent != "" && in.Agent != p.Agent {
				return bot.View{}, fmt.Errorf("profile %q does not belong to agent %s", in.ProfileID, in.Agent)
			}
			in.Agent = p.Agent
		} else if in.Agent != "" {
			in.ProfileID = c.DefaultProfileID(in.Agent)
		}
	}
	if in.Policy != "" {
		in.Policy = agentpolicy.Normalize(in.Policy)
	}
	view, err := store.Create(in)
	if err != nil {
		return bot.View{}, err
	}
	c.botsChanged()
	return view, nil
}

func (c *Controller) UpdateBot(in bot.UpdateInput) (bot.View, error) {
	if c.Remote != nil {
		var view bot.View
		err := c.Remote.Call("botUpdate", in, &view)
		return view, err
	}
	store, err := c.ensureBotStore()
	if err != nil {
		return bot.View{}, err
	}
	if in.Agent != nil && *in.Agent != "" {
		norm := model.NormalizeAgentID(*in.Agent)
		in.Agent = &norm
	}
	if len(c.Profiles.Profiles) > 0 {
		if in.ProfileID != nil {
			pid := strings.TrimSpace(*in.ProfileID)
			in.ProfileID = &pid
			if pid != "" {
				p, ok := c.Profiles.Find(pid)
				if !ok {
					return bot.View{}, fmt.Errorf("profile %q not found", pid)
				}
				if _, err := c.BackendForProfile(pid); err != nil {
					return bot.View{}, err
				}
				if in.Agent != nil && *in.Agent != "" && *in.Agent != p.Agent {
					return bot.View{}, fmt.Errorf("profile %q does not belong to agent %s", pid, *in.Agent)
				}
				agentCopy := p.Agent
				in.Agent = &agentCopy
			}
		} else if in.Agent != nil && *in.Agent != "" {
			if existing, ok := store.Get(in.ID); ok && existing.Agent != *in.Agent {
				pid := c.DefaultProfileID(*in.Agent)
				in.ProfileID = &pid
			}
		}
	}
	if in.Policy != nil && *in.Policy != "" {
		norm := agentpolicy.Normalize(*in.Policy)
		in.Policy = &norm
	}
	view, err := store.Update(in)
	if err != nil {
		return bot.View{}, err
	}
	if b, ok := store.Get(in.ID); ok && b.LookAround.AutomationID != "" && c.Auto != nil {
		if in.Agent != nil || in.ProfileID != nil {
			if idx, found := c.Auto.Store.Find(b.LookAround.AutomationID); found {
				autoCopy := c.Auto.Store.Automations[idx]
				autoCopy.Agent = textFirst(b.Agent, model.AgentCodex)
				autoCopy.ProfileID = b.ProfileID
				if autoCopy.ProfileID == "" && b.Agent != "" {
					autoCopy.ProfileID = model.LegacyProfileID(b.Agent)
				}
				_, _ = c.AutomationOp("automationSave", automation.Request{Automation: &autoCopy})
			}
		}
		if in.Paused != nil {
			_, _ = c.AutomationOp("automationToggle", automation.Request{ID: b.LookAround.AutomationID, Enabled: b.LookAround.Enabled && !b.Paused})
		}
	}
	if in.Paused != nil {
		c.syncBotChannels()
	}
	c.botsChanged()
	return view, nil
}

// LoadBotDetail keeps file and RPC reads off the window executor. Snapshot
// live threads and approvals only after returning to that executor: they
// are reactive UI state and cannot be read by a background goroutine.
func (c *Controller) LoadBotDetail(id string, done func(bot.Detail, error)) {
	client, source := c.Remote, c.ReferenceSource
	var store *bot.Store
	if client == nil {
		var err error
		store, err = c.ensureBotStore()
		if err != nil {
			c.Dispatch(func() { done(bot.Detail{}, err) })
			return
		}
	}
	go func() {
		var detail bot.Detail
		var err error
		if client != nil {
			err = client.Call("botDetail", id, &detail)
		} else {
			detail, err = store.Detail(id)
		}
		c.Dispatch(func() {
			if c.Remote != client || c.ReferenceSource != source || (store != nil && c.botsState.store != store) {
				done(bot.Detail{}, errors.New(tr("The connected workspace changed; retry from the original workspace")))
				return
			}
			if err == nil && store != nil {
				detail = c.enrichBotDetail(detail)
			}
			done(detail, err)
		})
	}()
}

func (c *Controller) BotDetail(id string) (bot.Detail, error) {
	if c.Remote != nil {
		var detail bot.Detail
		err := c.Remote.Call("botDetail", id, &detail)
		return detail, err
	}
	store, err := c.ensureBotStore()
	if err != nil {
		return bot.Detail{}, err
	}
	detail, err := store.Detail(id)
	if err != nil {
		return bot.Detail{}, err
	}
	return c.enrichBotDetail(detail), nil
}

func (c *Controller) SaveBotFiles(in bot.FilesUpdate) (bot.Detail, error) {
	if c.Remote != nil {
		var detail bot.Detail
		err := c.Remote.Call("botSaveFiles", in, &detail)
		return detail, err
	}
	store, err := c.ensureBotStore()
	if err != nil {
		return bot.Detail{}, err
	}
	detail, err := store.SaveFiles(in)
	if err != nil {
		return bot.Detail{}, err
	}
	c.botsChanged()
	return c.enrichBotDetail(detail), nil
}

func (c *Controller) UndoBotMemory(id string) (bot.Detail, error) {
	if c.Remote != nil {
		var detail bot.Detail
		err := c.Remote.Call("botUndoMemory", id, &detail)
		return detail, err
	}
	store, err := c.ensureBotStore()
	if err != nil {
		return bot.Detail{}, err
	}
	detail, err := store.UndoMemory(id)
	if err != nil {
		return bot.Detail{}, err
	}
	c.botsChanged()
	return c.enrichBotDetail(detail), nil
}

func (c *Controller) ForgetBotMemory(workspace, fact string) (bool, error) {
	store, err := c.ensureBotStore()
	if err != nil {
		return false, err
	}
	b, ok := store.ByHomePath(workspace)
	if !ok {
		return false, bot.ErrNotFound
	}
	forgot, err := store.ForgetMemory(b.ID, fact)
	if err != nil {
		return false, err
	}
	if forgot {
		c.botsChanged()
	}
	return forgot, nil
}

func (c *Controller) BotRules(workspace string) ([]string, error) {
	store, err := c.ensureBotStore()
	if err != nil {
		return nil, err
	}
	b, ok := store.ByHomePath(workspace)
	if !ok {
		return nil, bot.ErrNotFound
	}
	return bot.ReadRules(store.HomePath(b)), nil
}

func (c *Controller) AddBotRule(workspace, rule string) ([]string, bool, error) {
	store, err := c.ensureBotStore()
	if err != nil {
		return nil, false, err
	}
	b, ok := store.ByHomePath(workspace)
	if !ok {
		return nil, false, bot.ErrNotFound
	}
	rules, added, err := store.AddRule(b.ID, rule)
	if err != nil {
		return nil, false, err
	}
	if added {
		c.botsChanged()
	}
	return rules, added, nil
}

func (c *Controller) RemoveBotRule(workspace, selector string) ([]string, string, bool, error) {
	store, err := c.ensureBotStore()
	if err != nil {
		return nil, "", false, err
	}
	b, ok := store.ByHomePath(workspace)
	if !ok {
		return nil, "", false, bot.ErrNotFound
	}
	rules, removedText, removed, err := store.RemoveRule(b.ID, selector)
	if err != nil {
		return nil, "", false, err
	}
	if removed {
		c.botsChanged()
	}
	return rules, removedText, removed, nil
}

func (c *Controller) ResetBotChat(id string) error {
	if c.Remote != nil {
		return c.Remote.Call("botNewChat", id, nil)
	}
	store, err := c.ensureBotStore()
	if err != nil {
		return err
	}
	if b, ok := store.Get(id); ok && b.HomeServerID != "" && c.botsState.turns != nil {
		c.botsState.turns.Forget(b.HomeServerID)
	}
	if err := store.SetHomeThread(id, "", ""); err != nil {
		return err
	}
	c.botsChanged()
	return nil
}

func (c *Controller) DeleteBot(id string, removeFiles bool) error {
	if c.Remote != nil {
		return c.Remote.Call("botDelete", struct {
			ID          string `json:"id"`
			RemoveFiles bool   `json:"removeFiles"`
		}{ID: id, RemoveFiles: removeFiles}, nil)
	}
	store, err := c.ensureBotStore()
	if err != nil {
		return err
	}
	b, ok := store.Get(id)
	if !ok {
		return bot.ErrNotFound
	}
	home := store.HomePath(b)
	for _, t := range c.projectThreads(home) {
		if t.Busy {
			c.StopThread(t.ID)
		}
		if c.botsState.turns != nil {
			c.botsState.turns.Forget(botTurnKey(t))
		}
	}
	if b.LookAround.AutomationID != "" && c.Auto != nil {
		c.Auto.Delete(b.LookAround.AutomationID)
	}
	if err := store.Delete(id, removeFiles); err != nil {
		return err
	}
	if c.botsState.secrets != nil {
		_ = c.botsState.secrets.DeleteBot(id)
	}
	c.syncBotChannels()
	delete(c.ProjectCache, home)
	c.botsChanged()
	return nil
}

// OpenBot switches the active workspace to the bot's home directory and opens
// its primary Home Chat (or prepares a new chat with the bot's defaults).
func (c *Controller) OpenBot(id string, fresh bool) error {
	var target bot.View
	found := false
	for _, v := range c.BotViews() {
		if v.ID == id {
			target = v
			found = true
			break
		}
	}
	if !found {
		return bot.ErrNotFound
	}
	if fresh {
		if err := c.ResetBotChat(id); err != nil {
			return err
		}
		target.HomeServerID = ""
		target.HomeAgent = ""
	}
	if err := c.ChangeWorkspace(target.HomePath); err != nil {
		return err
	}
	if !fresh && target.HomeServerID != "" {
		for _, t := range c.Threads() {
			if t.ServerID == target.HomeServerID && (target.HomeAgent == "" || model.ThreadAgent(t) == target.HomeAgent) && (target.ProfileID == "" || model.ThreadProfileID(t) == target.ProfileID) {
				c.SelectThread(t)
				return nil
			}
		}
	}
	c.NewThread()
	if target.ProfileID != "" {
		c.SelectProfile(target.ProfileID)
	} else if target.Agent != "" && c.SetAgent != nil && c.AgentEnabled(target.Agent) {
		c.SetAgent(target.Agent)
	}
	if target.Policy != "" && c.SetDraftPermission != nil {
		c.SetDraftPermission(target.Policy)
	}
	return nil
}

func botTurnKey(t model.Thread) string {
	if t.ServerID != "" {
		return t.ServerID
	}
	if t.ID != 0 {
		return fmt.Sprintf("thread-%d", t.ID)
	}
	return ""
}

// prepareBotTurn injects the Bot Preamble (or compact incremental delta) into
// req.TurnNote and enforces paused state and bot defaults.
func (c *Controller) prepareBotTurn(t model.Thread, req *model.SendRequest, cwd string) (botID, tempKey string, err error) {
	if c.Remote != nil || cwd == "" || req == nil || c.botsState.store == nil {
		return "", "", nil
	}
	b, ok := c.botsState.store.ByHomePath(cwd)
	if !ok {
		return "", "", nil
	}
	if b.Paused {
		return "", "", errors.New("This bot is paused. Resume it before sending messages.")
	}
	if len(b.Members) > 0 && req.Origin == "delegation" {
		// A discussion reply uses the assigned role, not the moderator's preamble.
		return "", "", nil
	}
	if t.ID == 0 {
		if req.ProfileID == "" {
			if b.ProfileID != "" {
				req.ProfileID = b.ProfileID
			} else if b.Agent != "" {
				req.ProfileID = profile.LegacyID(b.Agent)
			}
		}
		if req.Agent == "" && b.Agent != "" {
			req.Agent = b.Agent
		}
		if req.Model == "" && b.Model != "" {
			req.Model = b.Model
		}
		if req.Effort == "" && b.Effort != "" {
			req.Effort = b.Effort
		}
		if req.Policy == "" && b.Policy != "" {
			req.Policy = b.Policy
		}
	}
	// Pure slash commands go directly to the agent without preamble injection.
	if manager.Command(req.Text) {
		return b.ID, "", nil
	}
	if c.botsState.turns == nil {
		c.botsState.turns = bot.NewTurnContext()
	}
	sessionKey := botTurnKey(t)
	if sessionKey == "" {
		seq := c.botsState.turnSeq.Add(1)
		sessionKey = fmt.Sprintf("bot-pending-%d", seq)
		tempKey = sessionKey
	}
	files := bot.ReadHomeFiles(c.botsState.store.HomePath(b))
	recentTasks := c.botRecentTasks(c.botsState.store.HomePath(b))
	note := c.botsState.turns.PrepareWithTasks(sessionKey, b, files, b.FirstRun, recentTasks)
	if s := c.Collaboration; s != nil && s.Manager != nil {
		if ref := c.ThreadRef(t).URL(); ref != "" && (s.IsPaused(ref) || s.Manager.Paused(ref)) {
			note += "\n\n[Miya: receiving_paused=true in this chat. Answer the user's message normally. Do not schedule a wake, retry a task, or ask a question just because delivery is paused. Only the owner can resume automatic delivery.]"
		}
	}
	if len(b.Members) > 0 {
		views := c.BotViews()
		visible, _ := model.SplitReferenceContext(req.Text)
		req.GroupRecipients = bot.Mentioned(views, visible)
		note += "\n\n" + bot.GroupNote(views, cwd, req.GroupRecipients)
	}
	if note != "" {
		if req.TurnNote == "" {
			req.TurnNote = note
		} else {
			req.TurnNote = note + "\n\n" + req.TurnNote
		}
	}
	return b.ID, tempKey, nil
}

func (c *Controller) botRecentTasks(home string) []bot.RecentTask {
	if c.Collaboration == nil || c.Collaboration.Manager == nil || home == "" {
		return nil
	}
	threadRefs := map[string]bool{}
	for _, t := range c.projectThreads(home) {
		if ref := c.ThreadRef(t).URL(); ref != "" {
			threadRefs[ref] = true
		}
	}
	if len(threadRefs) == 0 {
		return nil
	}
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	snap := c.Collaboration.Manager.View()
	var matched []dg.Task
	for _, task := range snap.Tasks {
		if !threadRefs[task.From] {
			continue
		}
		if dg.Terminal(task.State) && !task.FinishedAt.IsZero() && task.FinishedAt.Before(cutoff) {
			continue
		}
		matched = append(matched, task)
	}
	if len(matched) == 0 {
		return nil
	}
	sort.Slice(matched, func(i, j int) bool {
		a, b := matched[i], matched[j]
		if dg.Terminal(a.State) != dg.Terminal(b.State) {
			return !dg.Terminal(a.State)
		}
		return a.CreatedAt.After(b.CreatedAt)
	})
	if len(matched) > 8 {
		matched = matched[:8]
	}
	out := make([]bot.RecentTask, 0, len(matched))
	for _, t := range matched {
		proj := filepath.Base(strings.TrimRight(t.Workspace, string(filepath.Separator)))
		if proj == "." || proj == string(filepath.Separator) {
			proj = ""
		}
		state := string(t.State)
		if t.State == dg.Completed && t.Result.Availability != dg.ResultAvailable {
			state = "no_final_report"
		}
		out = append(out, bot.RecentTask{
			ID:       t.ID,
			Title:    textutil.FirstNonEmpty(t.Title, t.Prompt),
			Project:  proj,
			RoleName: t.RoleName,
			State:    state,
			Waiting:  t.State == dg.Running && t.WaitCause == "approval_or_input",
			Accepted: !t.AcceptedAt.IsZero(),
		})
	}
	return out
}

func (c *Controller) finishBotTurnSend(botID, tempKey string, threadID int) {
	if botID == "" || threadID == 0 || c.botsState.store == nil {
		return
	}
	t := c.ThreadWithID(threadID)
	if t.ID == 0 {
		return
	}
	newKey := botTurnKey(t)
	if tempKey != "" && newKey != "" && c.botsState.turns != nil {
		c.botsState.turns.Rebind(tempKey, newKey)
	}
	if t.ServerID != "" && (c.botsState.channels == nil || !c.botsState.channels.IsIsolatedThread(t.ID)) {
		if b, ok := c.botsState.store.Get(botID); ok && b.HomeServerID == "" {
			if err := c.botsState.store.SetHomeThread(botID, t.ServerID, model.ThreadAgent(t)); err == nil {
				c.botsChanged()
			}
		}
	}
}

func (c *Controller) botOnThreadUpdate(old, next model.Thread, cwd string) {
	if c.Remote != nil || c.botsState.store == nil || next.ID == 0 {
		return
	}
	b, ok := c.botsState.store.ByHomePath(cwd)
	if !ok {
		return
	}
	if !next.Busy {
		delete(c.botsState.recipients, next.ID)
	}
	if len(b.Members) > 0 && next.IsDelegatedRun() {
		return
	}
	if old.ServerID == "" && next.ServerID != "" {
		if c.botsState.turns != nil {
			c.botsState.turns.Rebind(fmt.Sprintf("thread-%d", next.ID), next.ServerID)
		}
		if b.HomeServerID == "" && (c.botsState.channels == nil || !c.botsState.channels.IsIsolatedThread(next.ID)) {
			if err := c.botsState.store.SetHomeThread(b.ID, next.ServerID, model.ThreadAgent(next)); err == nil {
				c.botsChanged()
			}
		}
	}
	if old.Busy && !next.Busy && !next.StopRequested && b.FirstRun && botTurnSucceeded(next) {
		if err := c.botsState.store.MarkFirstRunDone(b.ID); err == nil {
			c.botsChanged()
		}
	}
	c.notifyBotChannelSettled(old, next)
}

func botTurnSucceeded(t model.Thread) bool {
	lastUser := -1
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if t.Messages[i].Role == "user" {
			lastUser = i
			break
		}
	}
	hasReply := false
	for i := lastUser + 1; i < len(t.Messages); i++ {
		m := t.Messages[i]
		if m.Role == "error" || m.Status == "failed" {
			return false
		}
		if m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
			hasReply = true
		}
	}
	return hasReply
}

// isBotDelegatedCompletion reports whether a settled turn belongs to a worker
// task delegated by a Bot with completion wakeup enabled. When true, the Bot
// itself will be woken to synthesize and reply, so Miya suppresses duplicate
// "worker finished" completion notifications and unread badges (approval and
// waiting requests are still surfaced immediately).
func (c *Controller) isBotDelegatedCompletion(old, next model.Thread) bool {
	execID := strings.TrimSpace(next.ExecutionID)
	if execID == "" {
		execID = strings.TrimSpace(old.ExecutionID)
	}
	if execID == "" || c.Collaboration == nil || c.Collaboration.Manager == nil {
		return false
	}
	task, err := c.Collaboration.Manager.Read(execID)
	if err != nil || task.From == "" {
		return false
	}
	if caller, ok := c.ThreadByReference(task.From); ok {
		return c.BotIDForWorkspace(c.ThreadWorkspace(caller.ID)) != ""
	}
	return false
}
