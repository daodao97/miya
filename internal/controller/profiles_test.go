package controller

import (
	"os"
	"strings"
	"testing"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/chat/model"
	projectmodel "miya/internal/project/model"
)

func TestControllerProfileMigrationAndExplicitRouting(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := &Controller{
		ReferenceSource: strings.Repeat("b", 32),
	}
	c.loadProviders()
	c.loadProfiles()

	if got := c.DefaultProfileID(agentmeta.Codex); got != "codex-default" {
		t.Fatalf("DefaultProfileID(codex) = %q, want codex-default", got)
	}
	if len(c.ProfileViews()) == 0 {
		t.Fatal("expected non-empty profile views after migration")
	}

	// Unknown/non-existent profile must error explicitly without fallback.
	if _, err := c.BackendForProfile("non-existent-profile"); err == nil {
		t.Fatal("expected error for non-existent profile")
	}

	// Archived profile must error explicitly.
	c.Profiles.Profiles = append(c.Profiles.Profiles, profile.Profile{
		ID:       "codex-archived",
		Name:     "Archived",
		Agent:    agentmeta.Codex,
		Enabled:  true,
		Archived: true,
		AuthMode: profile.AuthNative,
	})
	if _, err := c.BackendForProfile("codex-archived"); err == nil {
		t.Fatal("expected error for archived profile")
	}

	// ThreadRef carries ProfileID when set.
	ref := c.ThreadRef(model.Thread{
		Agent:     agentmeta.Codex,
		ProfileID: "codex-default",
		ServerID:  "thread-abc",
	})
	if ref.ProfileID != "codex-default" || !strings.Contains(ref.URL(), "/codex/codex-default/") {
		t.Fatalf("unexpected ThreadRef: %+v url=%q", ref, ref.URL())
	}
}

func TestResolveSendProfileRejectsMismatchAndConflict(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := &Controller{}
	c.loadProviders()
	c.loadProfiles()

	// Existing thread bound to codex-default switches cleanly to Claude's default profile when requested.
	th := model.Thread{ID: 10, Agent: agentmeta.Codex, ProfileID: "codex-default"}
	reqSwitchAgent := model.SendRequest{ThreadID: 10, Agent: agentmeta.Claude, Text: "hi"}
	if err := c.resolveSendProfile(th, &reqSwitchAgent); err != nil {
		t.Fatalf("unexpected error when switching thread agent to Claude: %v", err)
	}
	if reqSwitchAgent.Agent != agentmeta.Claude || reqSwitchAgent.ProfileID != profile.LegacyID(agentmeta.Claude) {
		t.Fatalf("expected resolved switch to %s/%s, got %s/%s", agentmeta.Claude, profile.LegacyID(agentmeta.Claude), reqSwitchAgent.Agent, reqSwitchAgent.ProfileID)
	}

	// Existing thread rejects profileID that belongs to a different agent than req.Agent.
	reqConflictProfile := model.SendRequest{ThreadID: 10, Agent: agentmeta.Codex, ProfileID: profile.LegacyID(agentmeta.Claude), Text: "hi"}
	if err := c.resolveSendProfile(th, &reqConflictProfile); err == nil {
		t.Fatal("expected error when request profile belongs to a different agent than request agent")
	}

	// New thread with profile belonging to another agent fails.
	newWrongAgent := model.SendRequest{Agent: agentmeta.Claude, ProfileID: "codex-default", Text: "hi"}
	if err := c.resolveSendProfile(model.Thread{}, &newWrongAgent); err == nil {
		t.Fatal("expected error when new thread profile belongs to different agent")
	}
}

func TestCodexRuntimeManagerIsolationAndBusyScope(t *testing.T) {
	mgr := NewCodexRuntimeManager()
	gen1 := mgr.NextGeneration("codex-personal", nil, nil)
	gen2 := mgr.NextGeneration("codex-personal", nil, nil)
	if gen2 <= gen1 {
		t.Fatalf("expected generation to increment: gen1=%d gen2=%d", gen1, gen2)
	}
	if mgr.AcceptCallback("codex-personal", nil, gen1) {
		t.Fatal("stale generation callback must be rejected")
	}
	if !mgr.AcceptCallback("codex-personal", nil, gen2) {
		t.Fatal("current generation callback should be accepted")
	}
	if mgr.AcceptCallback("codex-work", nil, gen2) {
		t.Fatal("callback for another profile must be rejected")
	}

	c := &Controller{
		Threads: func() []model.Thread {
			return []model.Thread{
				{ID: 1, Agent: agentmeta.Codex, ProfileID: "codex-work", Busy: true},
				{ID: 2, Agent: agentmeta.Codex, ProfileID: "codex-personal", Busy: false},
			}
		},
	}
	if !c.codexBusyForProfile("codex-work") {
		t.Fatal("expected codex-work to be busy")
	}
	if c.codexBusyForProfile("codex-personal") {
		t.Fatal("expected codex-personal not to be busy when only codex-work is busy")
	}

	// Empty profileID normalizes to legacy codex-default in NextGeneration & AcceptCallback.
	legGen := mgr.NextGeneration("", nil, nil)
	if !mgr.AcceptCallback("", nil, legGen) {
		t.Fatal("AcceptCallback must accept normalized legacy empty profileID")
	}
	if !mgr.AcceptCallback(profile.LegacyID(agentmeta.Codex), nil, legGen) {
		t.Fatal("AcceptCallback must accept explicit legacy profileID matching empty NextGeneration")
	}
}

func TestLoadProfilesDoesNotOverwriteCorruptFile(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	corrupt := "{corrupt-json"
	if err := os.WriteFile(profile.ConfigPath(), []byte(corrupt), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Controller{}
	c.loadProviders()
	c.loadProfiles()

	if c.ProfileError == "" {
		t.Fatal("expected ProfileError when profiles.json is corrupt")
	}
	data, err := os.ReadFile(profile.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != corrupt {
		t.Fatalf("loadProfiles overwrote corrupt profiles.json: got %q", string(data))
	}
}

func TestResolveSendProfileBlocksArchivedExistingAndLegacyConflict(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := &Controller{}
	c.loadProviders()
	c.loadProfiles()
	c.Profiles.Profiles = append(c.Profiles.Profiles, profile.Profile{
		ID:       "codex-archived",
		Name:     "Archived",
		Agent:    agentmeta.Codex,
		Enabled:  true,
		Archived: true,
		AuthMode: profile.AuthNative,
	})

	// Existing thread bound to an archived profile must fail.
	archivedThread := model.Thread{ID: 11, Agent: agentmeta.Codex, ProfileID: "codex-archived"}
	if err := c.resolveSendProfile(archivedThread, &model.SendRequest{ThreadID: 11, Text: "hi"}); err == nil {
		t.Fatal("expected error when sending to thread bound to archived profile")
	}

	// Legacy thread (empty ProfileID) must reject conflicting ProfileID and freeze legacy ID.
	legacyThread := model.Thread{ID: 12, Agent: agentmeta.Codex}
	if err := c.resolveSendProfile(legacyThread, &model.SendRequest{ThreadID: 12, ProfileID: "codex-work", Text: "hi"}); err == nil {
		t.Fatal("expected error when request profile conflicts with legacy thread")
	}
	reqOK := model.SendRequest{ThreadID: 12, Text: "hi"}
	if err := c.resolveSendProfile(legacyThread, &reqOK); err != nil {
		t.Fatalf("unexpected error for valid legacy thread send: %v", err)
	}
	if reqOK.ProfileID != "codex-default" {
		t.Fatalf("expected legacy thread send to freeze codex-default, got %q", reqOK.ProfileID)
	}

	// New thread without explicit profile freezes default profile ID.
	reqNew := model.SendRequest{Agent: agentmeta.Codex, Text: "hello"}
	if err := c.resolveSendProfile(model.Thread{}, &reqNew); err != nil {
		t.Fatalf("unexpected error for new thread: %v", err)
	}
	if reqNew.ProfileID != "codex-default" {
		t.Fatalf("expected new codex thread to freeze codex-default, got %q", reqNew.ProfileID)
	}

	// Busy thread bound to archived profile must not enqueue or steer.
	busyArchived := model.Thread{ID: 13, Agent: agentmeta.Codex, ProfileID: "codex-archived", Busy: true}
	threads := []model.Thread{busyArchived}
	c.Threads = func() []model.Thread { return threads }
	c.SetThreads = func(v []model.Thread) { threads = v }
	if id := c.SubmitExpanded(model.SendRequest{ThreadID: 13, Text: "queued"}); id != 0 {
		t.Fatalf("expected SubmitExpanded on archived busy thread to fail, got %d", id)
	}
	if len(threads[0].Queue) != 0 {
		t.Fatalf("archived busy thread unexpectedly enqueued message: %+v", threads[0].Queue)
	}
}

func TestResolveReferenceIsolatesProfilesWithSameSessionID(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	src := strings.Repeat("a", 32)
	tWork := model.Thread{ID: 1, Agent: agentmeta.Codex, ProfileID: "codex-work", ServerID: "same-sid", HistoryLoaded: true, Messages: []model.Message{{Role: "user", Content: "work secret"}}}
	tPersonal := model.Thread{ID: 2, Agent: agentmeta.Codex, ProfileID: "codex-personal", ServerID: "same-sid", HistoryLoaded: true, Messages: []model.Message{{Role: "user", Content: "personal secret"}}}
	tLegacy := model.Thread{ID: 3, Agent: agentmeta.Codex, ServerID: "legacy-sid", HistoryLoaded: true, Messages: []model.Message{{Role: "user", Content: "legacy msg"}}}

	c := &Controller{
		ReferenceSource: src,
		Cwd:             "/repo",
		Projects:        func() []projectmodel.Project { return nil },
		Threads:         func() []model.Thread { return []model.Thread{tWork, tPersonal, tLegacy} },
	}

	gotWork, msgsWork, err := c.ResolveReference(model.ThreadRef{Source: src, Backend: agentmeta.Codex, ProfileID: "codex-work", SessionID: "same-sid"})
	if err != nil || gotWork.ID != 1 || msgsWork[0].Content != "work secret" {
		t.Fatalf("codex-work lookup failed: got=%+v msgs=%+v err=%v", gotWork, msgsWork, err)
	}
	gotPersonal, msgsPersonal, err := c.ResolveReference(model.ThreadRef{Source: src, Backend: agentmeta.Codex, ProfileID: "codex-personal", SessionID: "same-sid"})
	if err != nil || gotPersonal.ID != 2 || msgsPersonal[0].Content != "personal secret" {
		t.Fatalf("codex-personal lookup failed: got=%+v msgs=%+v err=%v", gotPersonal, msgsPersonal, err)
	}
	// Legacy 3-segment ref and explicit codex-default 4-segment ref resolve to the same legacy thread.
	ref3 := model.ThreadRef{Source: src, Backend: agentmeta.Codex, SessionID: "legacy-sid"}
	ref4 := model.ThreadRef{Source: src, Backend: agentmeta.Codex, ProfileID: "codex-default", SessionID: "legacy-sid"}
	if got3, _, err := c.ResolveReference(ref3); err != nil || got3.ID != 3 {
		t.Fatalf("3-segment legacy ref failed: got=%+v err=%v", got3, err)
	}
	if got4, _, err := c.ResolveReference(ref4); err != nil || got4.ID != 3 {
		t.Fatalf("4-segment codex-default ref failed: got=%+v err=%v", got4, err)
	}
	// Self-reference check blocks referencing own thread across 3-seg and 4-seg spellings.
	if _, _, err := ExpandThreadRefs(model.ReferenceText(ref3, "legacy"), ref4, c.ResolveReference); err == nil {
		t.Fatal("expected self-reference error when 3-seg ref matches 4-seg codex-default self")
	}
}

func TestClaudeProviderSettingsErrorDoesNotFallbackToNative(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	c := &Controller{ClaudeBinary: "/bin/claude"}
	c.loadProviders()
	c.loadProfiles()
	// Configure a provider for Claude, then make the provider settings dir unwritable (a regular file).
	if err := c.SaveProvider(provider.Edit{
		Name:      "Relay",
		APIKey:    "sk-test",
		Endpoints: []provider.Endpoint{{API: provider.Anthropic, BaseURL: "https://relay.example"}},
	}); err != nil {
		t.Fatal(err)
	}
	pid := c.ProviderViews()[0].ID
	if err := c.EnableProvider(agentmeta.Claude, pid, true); err != nil {
		t.Fatal(err)
	}
	// Point default profile to an invalid ID to trigger ClaudeArgsForProfile error.
	c.Profiles.Defaults[agentmeta.Claude] = "../bad"
	snap := claudeAgentHost{agentWorkspace: agentWorkspace{c}}.Snapshot()
	if snap.Binary != "" || snap.Error == "" {
		t.Fatalf("expected Claude snapshot to become unready with error instead of falling back to native, got %+v", snap)
	}
	if cli := c.claudeCLI(); cli.Binary != "" {
		t.Fatalf("expected claudeCLI to refuse launch on provider error, got %+v", cli)
	}
}
