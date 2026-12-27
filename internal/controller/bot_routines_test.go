package controller

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"miya/internal/automation"
	"miya/internal/bot"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	projectmodel "miya/internal/project/model"
	"miya/internal/statecard"
)

func TestBotLookAroundWorkbenchAndChannels(t *testing.T) {
	proj := filepath.Join(t.TempDir(), "repo-a")
	_ = os.MkdirAll(proj, 0o755)
	c := newTestBotController(t, projectmodel.Project{Name: "repo-a", Path: proj})
	c.Auto = automation.NewRunner(automationHost{c}, filepath.Join(t.TempDir(), "automations.json"))
	c.StartStateCards(filepath.Join(t.TempDir(), "status"))

	view, err := c.CreateBot(bot.CreateInput{Name: "Scout", Agent: model.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Configure Look around -> creates read-only automation linked to bot.
	sched := "0 9,15 * * 1-5"
	focus := "Check failing tests in repo-a"
	detail, err := c.ConfigureBotLookAround(bot.LookAroundUpdate{
		ID:       view.ID,
		Enabled:  true,
		Schedule: &sched,
		Focus:    &focus,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !detail.LookAround.Enabled || detail.LookAround.AutomationID == "" {
		t.Fatalf("expected LookAround enabled with AutomationID, got %+v", detail.LookAround)
	}
	if len(detail.Automations) != 1 || detail.Automations[0].Access != string(automation.AccessRead) || !detail.Automations[0].IsLookAround {
		t.Fatalf("unexpected bot automations: %+v", detail.Automations)
	}

	// 2. Waiting StateCard on a Bot thread surfaces under Detail.Attention ("Needs you").
	th := model.Thread{
		ID:             55,
		Agent:          model.AgentClaude,
		ServerID:       "bot-srv-55",
		Title:          "Release check",
		LastActivityAt: time.Now().UnixMilli(),
	}
	c.ProjectCache[view.HomePath] = []model.Thread{th}
	if _, err := c.WriteStateCard(th, model.Message{ID: 1}, statecard.Card{
		Purpose:    "Coordinate release",
		WaitingFor: "Approve deploying v1.2?",
	}); err != nil {
		t.Fatal(err)
	}

	// 3. Save external Telegram channel -> secrets stored separately, never leaked in Detail.
	detail, err = c.SaveBotChannel(bot.ChannelSaveInput{
		BotID:        view.ID,
		Kind:         bot.ChannelKindTelegram,
		Label:        "@scout_tg",
		Enabled:      false, // keep offline in unit test
		AllowedUsers: []string{"42"},
		BotToken:     "123456:ABC-DEF-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Channels) != 1 || !detail.Channels[0].HasToken || detail.Channels[0].Label != "@scout_tg" {
		t.Fatalf("unexpected channels in detail: %+v", detail.Channels)
	}
	if len(detail.Threads) != 1 || detail.Threads[0].WaitingFor != "Approve deploying v1.2?" {
		t.Fatalf("unexpected threads in workbench detail: %+v", detail.Threads)
	}
	foundWaiting := false
	for _, att := range detail.Attention {
		if att.Kind == "waiting" && strings.Contains(att.Detail, "Approve deploying") {
			foundWaiting = true
		}
	}
	if !foundWaiting {
		t.Fatalf("expected waiting attention item, got %+v", detail.Attention)
	}

	// 4. Pausing bot pauses its Look around automation; deleting bot cleans up automation & secrets.
	paused := true
	if _, err := c.UpdateBot(bot.UpdateInput{ID: view.ID, Paused: &paused}); err != nil {
		t.Fatal(err)
	}
	if idx, ok := c.Auto.Store.Find(detail.LookAround.AutomationID); !ok || c.Auto.Store.Automations[idx].Enabled {
		t.Fatalf("expected Look around automation paused when bot paused: idx=%d, ok=%v", idx, ok)
	}

	if err := c.DeleteBot(view.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Auto.Store.Find(detail.LookAround.AutomationID); ok {
		t.Fatal("expected Look around automation deleted when bot deleted")
	}
	if c.botsState.secrets.HasToken(view.ID, detail.Channels[0].ID) {
		t.Fatal("expected channel secret deleted when bot deleted")
	}
}

func TestBotDelegatedWorkerSuppressesDuplicateCompletionUnread(t *testing.T) {
	proj := filepath.Join(t.TempDir(), "repo-a")
	_ = os.MkdirAll(proj, 0o755)
	c := newTestBotController(t, projectmodel.Project{Name: "repo-a", Path: proj})
	c.Collaboration = NewCollaboration(c, filepath.Join(t.TempDir(), "delegations"))
	t.Cleanup(c.Collaboration.Stop)
	c.DesktopUnread = map[string]int64{}

	view, err := c.CreateBot(bot.CreateInput{Name: "Scout", Agent: model.AgentCodex})
	if err != nil {
		t.Fatal(err)
	}
	botThread := model.Thread{ID: 10, ServerID: "srv-bot", Agent: model.AgentCodex, Title: "Scout"}
	projThread := model.Thread{ID: 20, ServerID: "srv-proj", Agent: model.AgentCodex, Title: "User thread"}
	workerThread := model.Thread{ID: 30, ServerID: "srv-worker", Agent: model.AgentCodex, Title: "Worker"}
	c.Cwd = proj
	c.SetThreads([]model.Thread{projThread, workerThread})
	c.ProjectCache[view.HomePath] = []model.Thread{botThread}
	c.ProjectCache[proj] = []model.Thread{projThread, workerThread}

	// 1. Task delegated by Bot with Notify=true -> completion unread & notice suppressed.
	botTask, err := c.Collaboration.Manager.Create(dg.StartInput{
		From:      c.ThreadRef(botThread).URL(),
		RequestID: "req-bot-1",
		Agent:     model.AgentCodex,
		Workspace: proj,
		Prompt:    "Check logs",
		Notify:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	oldWorker := workerThread
	oldWorker.Busy = true
	oldWorker.ExecutionID = botTask.ID
	doneWorker := workerThread
	doneWorker.Busy = false
	doneWorker.ExecutionID = botTask.ID
	doneWorker.CompletedAtMs = time.Now().UnixMilli()
	doneWorker.Messages = []model.Message{{ID: 1, Role: "assistant", Content: "All clear"}}

	if !c.isBotDelegatedCompletion(oldWorker, doneWorker) {
		t.Fatal("expected bot-delegated completion with Notify=true to be detected")
	}
	c.RecordDesktopCompletion(oldWorker, doneWorker)
	if c.DesktopThreadUnread(doneWorker) {
		t.Fatal("expected bot-delegated worker completion NOT to mark desktop unread")
	}

	// 2. Manual user turn on the same worker thread (no ExecutionID) -> NOT suppressed.
	oldManual := workerThread
	oldManual.Busy = true
	doneManual := workerThread
	doneManual.Busy = false
	doneManual.CompletedAtMs = time.Now().UnixMilli() + 10
	doneManual.Messages = []model.Message{{ID: 2, Role: "assistant", Content: "Manual reply"}}
	if c.isBotDelegatedCompletion(oldManual, doneManual) {
		t.Fatal("manual user turn must not be treated as bot-delegated completion")
	}
	c.RecordDesktopCompletion(oldManual, doneManual)
	if !c.DesktopThreadUnread(doneManual) {
		t.Fatal("expected manual turn completion to mark desktop unread")
	}

	// 3. Task delegated by ordinary project thread -> NOT suppressed.
	projTask, err := c.Collaboration.Manager.Create(dg.StartInput{
		From:      c.ThreadRef(projThread).URL(),
		RequestID: "req-proj-1",
		Agent:     model.AgentCodex,
		Workspace: proj,
		Prompt:    "Run tests",
		Notify:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	oldProjWorker := workerThread
	oldProjWorker.Busy = true
	oldProjWorker.ExecutionID = projTask.ID
	doneProjWorker := workerThread
	doneProjWorker.Busy = false
	doneProjWorker.ExecutionID = projTask.ID
	if c.isBotDelegatedCompletion(oldProjWorker, doneProjWorker) {
		t.Fatal("ordinary project delegation must not be treated as bot-delegated completion")
	}
}
