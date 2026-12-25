package controller

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/delegation/coordinator"
	"miya/internal/interaction"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/memory"
	"miya/internal/memory/manager"
	projectmodel "miya/internal/project/model"
	"miya/internal/uiruntime"
)

func newTestBotController(t *testing.T, projects ...projectmodel.Project) *Controller {
	t.Helper()
	iso := t.TempDir()
	t.Setenv("MIYA_ISOLATED_DIR", iso)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	c := &Controller{
		WindowState: appmodel.WindowState{
			ReferenceSource: "0123456789abcdef0123456789abcdef",
			ProjectCache:    map[string][]model.Thread{},
		},
	}
	c.Projects, c.SetProjects = uiruntime.CreateSignal(projects)
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{})
	c.Active, c.SetActive = uiruntime.CreateSignal(0)
	c.Agent, c.SetAgent = uiruntime.CreateSignal(model.AgentClaude)
	c.Draft, c.SetDraft = uiruntime.CreateSignal("")
	c.DraftPermission, c.SetDraftPermission = uiruntime.CreateSignal("")
	c.PermissionPolicy, c.SetPermissionPolicy = uiruntime.CreateSignal("on-request")
	c.Status, c.SetStatus = uiruntime.CreateSignal("")
	c.HistoryStatus, c.SetHistoryStatus = uiruntime.CreateSignal("")
	c.Ready, c.SetReady = uiruntime.CreateSignal(true)
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]interaction.Request(nil))
	c.Revision, c.SetRevision = uiruntime.CreateSignal(0)
	if len(projects) > 0 {
		c.Cwd = projects[0].Path
	} else {
		c.Cwd = t.TempDir()
	}
	c.InitBots(filepath.Join(iso, "bots"))
	return c
}

func TestBotTurnNoteAndIncrementalUpdates(t *testing.T) {
	projA := filepath.Join(t.TempDir(), "repo-a")
	_ = os.MkdirAll(projA, 0o755)
	c := newTestBotController(t, projectmodel.Project{Name: "repo-a", Path: projA})

	view, err := c.CreateBot(bot.CreateInput{
		Name:    "Scout",
		Purpose: "Tracks issues and coordinates fixes across repos.",
		Agent:   model.AgentClaude,
		Policy:  "on-request",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Bot home must NOT enter registered Projects even if rememberProject is called.
	c.rememberProject(view.HomePath)
	for _, p := range c.Projects() {
		if p.Path == view.HomePath {
			t.Fatalf("bot home %q leaked into Projects", view.HomePath)
		}
	}

	// First turn injects preamble + FirstRun via TurnNote, and PrepareInput renders & StripContext cleans it.
	req1 := model.SendRequest{Text: "Check status of repo-a"}
	botID, tempKey, err := c.prepareBotTurn(model.Thread{}, &req1, view.HomePath)
	if err != nil {
		t.Fatal(err)
	}
	if botID != view.ID || tempKey == "" {
		t.Fatalf("prepareBotTurn returned botID=%q tempKey=%q", botID, tempKey)
	}
	if !strings.Contains(req1.TurnNote, "You are Scout") || !strings.Contains(req1.TurnNote, "## First run") {
		t.Fatalf("TurnNote missing preamble:\n%s", req1.TurnNote)
	}
	prepared := (&manager.Manager{}).PrepareInput(model.Thread{}, req1, view.HomePath, "miya://test-host/thread/claude-code/s1")
	rendered := prepared.Text(req1.Text)
	if !strings.Contains(rendered, "You are Scout") {
		t.Fatalf("rendered input missing TurnNote:\n%s", rendered)
	}
	if stripped := memory.StripContext(rendered); stripped != req1.Text {
		t.Fatalf("StripContext = %q, want %q", stripped, req1.Text)
	}

	// Simulate failed turn: FirstRun must stay true.
	th := model.Thread{
		ID:       7,
		Agent:    model.AgentClaude,
		ServerID: "srv-1",
		Busy:     true,
		Messages: []model.Message{{ID: 1, Role: "user", Content: "Check status"}},
	}
	c.ProjectCache[view.HomePath] = []model.Thread{th}
	c.finishBotTurnSend(botID, tempKey, th.ID)
	failed := th
	failed.Busy = false
	failed.Messages = append(append([]model.Message(nil), th.Messages...), model.Message{ID: 2, Role: "error", Content: "Not logged in"})
	c.botOnThreadUpdate(th, failed, view.HomePath)
	stillFirst, _ := c.BotForPath(view.HomePath)
	if !stillFirst.FirstRun {
		t.Fatal("expected FirstRun to stay true after failed turn")
	}

	// Simulate successful turn completion clearing FirstRun.
	finished := th
	finished.Busy = false
	finished.Messages = append(append([]model.Message(nil), th.Messages...), model.Message{ID: 3, Role: "assistant", Status: "completed", Content: "All clear."})
	c.botOnThreadUpdate(th, finished, view.HomePath)

	updated, ok := c.BotForPath(view.HomePath)
	if !ok || updated.FirstRun || updated.HomeServerID != "srv-1" {
		t.Fatalf("bot state after turn = %+v, ok=%v", updated, ok)
	}

	// Second turn with unchanged files adds no redundant TurnNote.
	req2 := model.SendRequest{Text: "Any updates?"}
	if _, _, err := c.prepareBotTurn(finished, &req2, view.HomePath); err != nil {
		t.Fatal(err)
	}
	if req2.TurnNote != "" {
		t.Fatalf("expected empty TurnNote when files unchanged, got:\n%s", req2.TurnNote)
	}

	// Updating MEMORY.md sends an incremental delta on the next turn.
	nextMem := "# Memory\n\n- [2026-12-07] Always run go vet before shipping.\n"
	if _, err := c.SaveBotFiles(bot.FilesUpdate{ID: view.ID, Memory: &nextMem}); err != nil {
		t.Fatal(err)
	}
	req3 := model.SendRequest{Text: "Ship it"}
	if _, _, err := c.prepareBotTurn(finished, &req3, view.HomePath); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(req3.TurnNote, "MEMORY.md changed") || !strings.Contains(req3.TurnNote, "go vet") {
		t.Fatalf("expected MEMORY.md delta, got:\n%s", req3.TurnNote)
	}

	// Paused bot blocks new messages.
	paused := true
	if _, err := c.UpdateBot(bot.UpdateInput{ID: view.ID, Paused: &paused}); err != nil {
		t.Fatal(err)
	}
	req4 := model.SendRequest{Text: "Hello"}
	if _, _, err := c.prepareBotTurn(finished, &req4, view.HomePath); err == nil {
		t.Fatal("expected error when sending to paused bot")
	}
}

func TestBotCrossProjectMCPAndDelegation(t *testing.T) {
	projA := filepath.Join(t.TempDir(), "alpha")
	projB := filepath.Join(t.TempDir(), "beta")
	unregistered := filepath.Join(t.TempDir(), "other")
	for _, p := range []string{projA, projB, unregistered} {
		_ = os.MkdirAll(p, 0o755)
	}
	c := newTestBotController(t,
		projectmodel.Project{Name: "alpha", Path: projA},
		projectmodel.Project{Name: "beta", Path: projB},
	)
	c.ClaudeBinary = "claude" // marks claude backend ready in unit test

	botView, err := c.CreateBot(bot.CreateInput{Name: "Ops", Agent: model.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	mem := "# Memory\n\n- [2026-12-07] Deploy beta only on Fridays.\n"
	if _, err := c.SaveBotFiles(bot.FilesUpdate{ID: botView.ID, Memory: &mem}); err != nil {
		t.Fatal(err)
	}

	botThread := model.Thread{
		ID:            10,
		Agent:         model.AgentClaude,
		ServerID:      "bot-sess",
		HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "tool", Kind: "mcpToolCall", Status: "inProgress", Content: "mcp__miya__list_projects", Item: &model.Activity{Server: "miya", Tool: "list_projects"}},
		},
	}
	alphaThread := model.Thread{
		ID:            20,
		Agent:         model.AgentClaude,
		ServerID:      "alpha-sess",
		Title:         "Fix alpha tests",
		HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 2, Role: "tool", Kind: "mcpToolCall", Status: "completed", Content: "mcp__miya__list_projects", Item: &model.Activity{Server: "miya", Tool: "list_projects"}},
		},
	}
	betaThread := model.Thread{
		ID:            30,
		Agent:         model.AgentClaude,
		ServerID:      "beta-sess",
		Title:         "Release beta",
		HistoryLoaded: true,
	}
	c.Cwd = projA
	c.SetThreads([]model.Thread{alphaThread})
	c.ProjectCache[projA] = []model.Thread{alphaThread}
	c.ProjectCache[projB] = []model.Thread{betaThread}
	c.ProjectCache[botView.HomePath] = []model.Thread{botThread}

	// 1. list_projects from bot workspace sees all registered projects (alpha + beta, not bot home).
	rawList, err := c.MCP().Handle("mcpBot", mcpproto.Request{Workspace: botView.HomePath, Tool: "list_projects", Arguments: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	resMap := rawList.(map[string]any)
	list := resMap["projects"].([]mcpproto.ProjectInfo)
	if len(list) != 2 {
		t.Fatalf("bot list_projects len = %d, want 2: %+v", len(list), list)
	}

	// 2. list_threads from bot workspace can inspect beta's threads.
	botThread.Messages[0].Item.Tool = "list_threads"
	botThread.Messages[0].Content = "mcp__miya__list_threads"
	c.ProjectCache[botView.HomePath] = []model.Thread{botThread}
	trRes, err := c.MCP().Handle("mcpThreads", mcpproto.Request{Workspace: botView.HomePath, Tool: "list_threads", Project: projB})
	if err != nil {
		t.Fatal(err)
	}
	threadsRes := trRes.(mcpproto.ThreadsResult)
	if len(threadsRes.Threads) != 1 || threadsRes.Threads[0].Title != "Release beta" {
		t.Fatalf("bot list_threads(beta) = %+v", threadsRes.Threads)
	}

	// 3. Ordinary project thread CANNOT list threads in another project.
	alphaThread.Messages[0].Status = "inProgress"
	alphaThread.Messages[0].Item.Tool = "list_threads"
	c.SetThreads([]model.Thread{alphaThread})
	c.ProjectCache[projA] = []model.Thread{alphaThread}
	botThread.Messages[0].Item.Tool = "other"
	c.ProjectCache[botView.HomePath] = []model.Thread{botThread}
	if _, err := c.MCP().Handle("mcpThreads", mcpproto.Request{Workspace: projA, Tool: "list_threads", Project: projB}); err == nil || !strings.Contains(err.Error(), "ACCESS_DENIED") {
		t.Fatalf("expected ACCESS_DENIED for non-bot cross-project list_threads, got %v", err)
	}

	// 4. Cross-project start_task succeeds from Bot for registered project, fails for unregistered or non-bot.
	c.Collaboration = &coordinator.Coordinator{}
	in, err := c.prepareDelegation(botThread, coordinator.Args{RequestID: "r1", Agent: model.AgentClaude, Project: projB, Task: "Check beta build"})
	if err != nil {
		t.Fatalf("bot prepareDelegation(beta) failed: %v", err)
	}
	if in.Workspace != projB {
		t.Fatalf("delegation workspace = %q, want %q", in.Workspace, projB)
	}
	if _, err := c.prepareDelegation(botThread, coordinator.Args{RequestID: "r2", Agent: model.AgentClaude, Project: unregistered, Task: "Check other"}); err == nil || !strings.Contains(err.Error(), "INVALID_ARGUMENT") {
		t.Fatalf("expected INVALID_ARGUMENT for unregistered project, got %v", err)
	}
	if _, err := c.prepareDelegation(alphaThread, coordinator.Args{RequestID: "r3", Agent: model.AgentClaude, Project: projB, Task: "Cross project"}); err == nil || !strings.Contains(err.Error(), "ACCESS_DENIED") {
		t.Fatalf("expected ACCESS_DENIED for non-bot cross-project start_task, got %v", err)
	}

	// 5. Cross-project send_thread from Bot to idle registered project thread succeeds.
	betaRef := c.ThreadRef(betaThread).URL()
	sendIn, err := c.prepareDelegation(botThread, coordinator.Args{RequestID: "r4", Thread: betaRef, Task: "Follow up on beta"})
	if err != nil {
		t.Fatalf("bot send_thread(beta) failed: %v", err)
	}
	if sendIn.Workspace != projB {
		t.Fatalf("send_thread workspace = %q, want %q", sendIn.Workspace, projB)
	}

	// 6. bot_memory_forget works from Bot thread and is denied from ordinary project thread.
	botThread.Messages[0].Item.Tool = "bot_memory_forget"
	botThread.Messages[0].Content = "mcp__miya__bot_memory_forget"
	c.ProjectCache[botView.HomePath] = []model.Thread{botThread}
	alphaThread.Messages[0].Item.Tool = "other"
	c.SetThreads([]model.Thread{alphaThread})
	c.ProjectCache[projA] = []model.Thread{alphaThread}

	forgotRes, err := c.MCP().Handle("mcpBot", mcpproto.Request{
		Workspace: botView.HomePath,
		Tool:      "bot_memory_forget",
		Arguments: json.RawMessage(`{"fact":"Deploy beta only on Fridays"}`),
	})
	if err != nil {
		t.Fatalf("bot_memory_forget failed: %v", err)
	}
	if forgotRes.(map[string]any)["forgot"] != true {
		t.Fatalf("expected forgot=true, got %+v", forgotRes)
	}
	detail, err := c.BotDetail(botView.ID)
	if err != nil || strings.Contains(detail.Memory, "Deploy beta") || !detail.Bot.CanUndoMem {
		t.Fatalf("unexpected bot detail after forget: %+v, err=%v", detail, err)
	}

	// 7. PhoneSnapshot exposes Bots and BotThreads without leaking bot home into Projects.
	snap := c.PhoneSnapshot()
	if !snap.BotsSupported || len(snap.Bots) != 1 || snap.Bots[0].ID != botView.ID {
		t.Fatalf("PhoneSnapshot bots = %+v (supported=%v)", snap.Bots, snap.BotsSupported)
	}
	for _, p := range snap.Projects {
		if p.Path == botView.HomePath {
			t.Fatalf("bot home leaked into PhoneSnapshot.Projects")
		}
	}
	if len(snap.BotThreads[botView.HomePath]) != 1 {
		t.Fatalf("expected 1 bot thread in PhoneSnapshot.BotThreads, got %d", len(snap.BotThreads[botView.HomePath]))
	}

	// 8. A Full-access Bot ("never") delegates with "never" when access is omitted or "full",
	// even if the desktop window's global permission is "on-request".
	fullPolicy := "never"
	if _, err := c.UpdateBot(bot.UpdateInput{ID: botView.ID, Policy: &fullPolicy}); err != nil {
		t.Fatal(err)
	}
	inInherited, err := c.prepareDelegation(botThread, coordinator.Args{RequestID: "r-full-default", Agent: model.AgentClaude, Project: projB, Task: "Run online billing check"})
	if err != nil {
		t.Fatalf("full-access bot omitted access failed: %v", err)
	}
	if inInherited.Effective.Policy != "never" {
		t.Fatalf("full-access bot omitted access policy = %q, want never", inInherited.Effective.Policy)
	}
	inExplicitFull, err := c.prepareDelegation(botThread, coordinator.Args{RequestID: "r-full-explicit", Agent: model.AgentClaude, Project: projB, Access: "full", Task: "Run SSH check"})
	if err != nil {
		t.Fatalf("full-access bot explicit full access failed: %v", err)
	}
	if inExplicitFull.Effective.Policy != "never" {
		t.Fatalf("full-access bot explicit full access policy = %q, want never", inExplicitFull.Effective.Policy)
	}
	inNarrowed, err := c.prepareDelegation(botThread, coordinator.Args{RequestID: "r-full-read", Agent: model.AgentClaude, Project: projB, Access: "read", Task: "Read local docs"})
	if err != nil || inNarrowed.Effective.Policy != "read" {
		t.Fatalf("full-access bot narrowed read = %+v, err=%v", inNarrowed, err)
	}
}

func TestBotStandingRulesMCPTellTaskAndGitBriefing(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "brief-repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "init")
	if err := os.WriteFile(filepath.Join(repo, "dirty.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	c := newTestBotController(t, projectmodel.Project{Name: "brief-repo", Path: repo})
	c.ClaudeBinary = "claude"
	c.Collaboration = NewCollaboration(c, t.TempDir())
	defer c.Collaboration.Stop()

	botView, err := c.CreateBot(bot.CreateInput{Name: "Coordinator", Agent: model.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	botThread := model.Thread{
		ID:            101,
		Agent:         model.AgentClaude,
		ServerID:      "coord-sess",
		HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "tool", Kind: "mcpToolCall", Status: "inProgress", Content: "mcp__miya__bot_rule", Item: &model.Activity{Server: "miya", Tool: "bot_rule"}},
		},
	}
	workerThread := model.Thread{
		ID:            102,
		Agent:         model.AgentClaude,
		ServerID:      "worker-sess",
		Title:         "Audit repo",
		HistoryLoaded: true,
	}
	c.ProjectCache[botView.HomePath] = []model.Thread{botThread}
	c.SetThreads([]model.Thread{workerThread})
	c.ProjectCache[repo] = []model.Thread{workerThread}

	// 1. RegisteredProjects reports live Git branch + dirty file count.
	projs := c.RegisteredProjects()
	if len(projs) != 1 || projs[0].Branch != "main" || projs[0].Dirty != 1 {
		t.Fatalf("RegisteredProjects = %+v, want branch=main dirty=1", projs)
	}

	// 2. bot_rule MCP tool adds, lists, and removes standing rules.
	addRes, err := c.MCP().Handle("mcpBot", mcpproto.Request{
		Workspace: botView.HomePath,
		Tool:      "bot_rule",
		Arguments: json.RawMessage(`{"action":"add","rule":"Always include git branch in briefings."}`),
	})
	if err != nil || addRes.(map[string]any)["added"] != true {
		t.Fatalf("bot_rule add = %+v, err=%v", addRes, err)
	}
	detail, err := c.BotDetail(botView.ID)
	if err != nil || len(detail.Rules) != 1 || detail.Rules[0] != "Always include git branch in briefings." {
		t.Fatalf("BotDetail rules = %+v, err=%v", detail.Rules, err)
	}
	remRes, err := c.MCP().Handle("mcpBot", mcpproto.Request{
		Workspace: botView.HomePath,
		Tool:      "bot_rule",
		Arguments: json.RawMessage(`{"action":"remove","selector":"1"}`),
	})
	if err != nil || remRes.(map[string]any)["removed"] != true {
		t.Fatalf("bot_rule remove = %+v, err=%v", remRes, err)
	}

	// 3. tell_task routes by task_id to the existing task's worker thread and links previous_task_id.
	origTask, err := c.Collaboration.Manager.Create(dg.StartInput{
		From:      c.ThreadRef(botThread).URL(),
		RequestID: "orig-1",
		Target:    c.ThreadRef(workerThread).URL(),
		Agent:     model.AgentClaude,
		Workspace: repo,
		Title:     "Fix export",
		Prompt:    "Fix export bug",
		Notify:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Collaboration.Manager.Observe(dg.Event{
		TaskID: origTask.ID,
		Target: c.ThreadRef(workerThread).URL(),
		State:  dg.Completed,
		Result: dg.Result{Text: "Fixed UTF-8 BOM handling.", Artifacts: []string{filepath.Join(repo, "sample.csv")}},
	}); err != nil {
		t.Fatal(err)
	}

	// workInbox includes workspace name, live git branch/dirty count, and artifacts.
	inbox := c.workInbox()
	if len(inbox.Items) != 1 || inbox.Items[0].Workspace != "brief-repo" || inbox.Items[0].GitBranch != "main" || inbox.Items[0].GitChanges != 1 || len(inbox.Items[0].Artifacts) != 1 {
		t.Fatalf("workInbox item = %+v", inbox.Items)
	}

	// prepareBotTurn injects the recent delegated task ID into TurnNote.
	req := model.SendRequest{Text: "Also handle empty cells"}
	if _, _, err := c.prepareBotTurn(botThread, &req, botView.HomePath); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(req.TurnNote, origTask.ID) || !strings.Contains(req.TurnNote, "tell_task") {
		t.Fatalf("TurnNote missing recent task context:\n%s", req.TurnNote)
	}

	// tell_task via startCollaboration creates a linked follow-up task targeting the same worker thread.
	tellArgs, err := coordinator.Decode("tell_task", json.RawMessage(`{"request_id":"follow-1","task_id":"`+origTask.ID+`","task":"Also handle empty cells"}`))
	if err != nil {
		t.Fatal(err)
	}
	reply, err := c.startCollaboration(botThread, "tell_task", tellArgs)
	if err != nil {
		t.Fatalf("startCollaboration(tell_task) failed: %v", err)
	}
	// Resolve async reply to verify created follow-up task metadata.
	var taskView map[string]any
	if fn, ok := reply.(interface{ Wait() (any, error) }); ok {
		v, err := fn.Wait()
		if err != nil {
			t.Fatal(err)
		}
		taskView = v.(map[string]any)
	} else if m, ok := reply.(map[string]any); ok {
		taskView = m
	}
	if taskView != nil && taskView["previous_task_id"] != origTask.ID {
		t.Fatalf("tell_task previous_task_id = %v, want %q", taskView["previous_task_id"], origTask.ID)
	}
}
