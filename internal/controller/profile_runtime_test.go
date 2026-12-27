package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	agentmeta "miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	"miya/internal/agent/claude/native/transcript"
	piagent "miya/internal/agent/pi"
	pinative "miya/internal/agent/pi/native"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	projectmodel "miya/internal/project/model"
	"miya/internal/uiruntime"
)

func realTempDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(d); err == nil {
		return resolved
	}
	return d
}

func writeExecutableScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeClaudeTranscriptIn(t *testing.T, configDir, cwd, sessionID string, lines ...string) string {
	t.Helper()
	dir := transcript.ProjectDirIn(configDir, cwd)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, sessionID+".jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestClaudeMultiProfileParallelIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake CLI test requires unix")
	}
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	transcript.ConfigOverride = ""

	cwd := realTempDir(t)
	workCfgDir := filepath.Join(realTempDir(t), "claude-work")
	relayCfgDir := filepath.Join(realTempDir(t), "claude-relay")
	logDir := realTempDir(t)

	// Fake claude CLI records its invoked CLAUDE_CONFIG_DIR, MIYA_MARKER, and --settings
	// into a marker-specific file and emits a valid stream-json turn.
	fakeClaude := writeExecutableScript(t, t.TempDir(), "fake-claude", `#!/bin/sh
LOGDIR="`+logDir+`"
SETTINGS=""
SESSION=""
PREV=""
for arg in "$@"; do
  if [ "$PREV" = "--settings" ]; then
    SETTINGS="$arg"
  elif [ "$PREV" = "--session-id" ] || [ "$PREV" = "--resume" ]; then
    SESSION="$arg"
  fi
  PREV="$arg"
done
printf 'DIR=%s\nMARKER=%s\nSETTINGS=%s\nSESSION=%s\nENV_KEY=%s\n' \
  "$CLAUDE_CONFIG_DIR" "$MIYA_MARKER" "$SETTINGS" "$SESSION" "$ANTHROPIC_API_KEY" \
  > "$LOGDIR/claude-${MIYA_MARKER}.log"
# Respond to control_request initialize, then consume the user message and emit turn frames.
while IFS= read -r line; do
  case "$line" in
    *'"type":"control_request"'*)
      req_id=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
      printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{}}}\n' "$req_id"
      ;;
    *'"type":"user"'*)
      printf '{"type":"system","subtype":"init","session_id":"%s","model":"model-%s"}\n' "$SESSION" "$MIYA_MARKER"
      printf '{"type":"assistant","message":{"id":"msg-%s","role":"assistant","content":[{"type":"text","text":"reply-from-%s"}]}}\n' "$MIYA_MARKER" "$MIYA_MARKER"
      printf '{"type":"result","subtype":"success","session_id":"%s","is_error":false,"result":"reply-from-%s"}\n' "$SESSION" "$MIYA_MARKER"
      break
      ;;
  esac
done
`)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var dispatchMu sync.Mutex
	onMain := func(fn func()) {
		dispatchMu.Lock()
		defer dispatchMu.Unlock()
		fn()
	}
	var threads []model.Thread
	var approvals []interaction.Request
	active := 0
	draft := ""
	var attachments []string

	c := &Controller{
		Ctx:            ctx,
		Cwd:            cwd,
		Threads:        func() []model.Thread { return append([]model.Thread(nil), threads...) },
		SetThreads:     func(v []model.Thread) { threads = append([]model.Thread(nil), v...) },
		Active:         func() int { return active },
		SetActive:      func(v int) { active = v },
		Draft:          func() string { return draft },
		SetDraft:       func(v string) { draft = v },
		Attachments:    func() []string { return append([]string(nil), attachments...) },
		SetAttachments: func(v []string) { attachments = append([]string(nil), v...) },
		Approvals:      func() []interaction.Request { return append([]interaction.Request(nil), approvals...) },
		SetApprovals:   func(v []interaction.Request) { approvals = append([]interaction.Request(nil), v...) },
		Projects:       func() []projectmodel.Project { return nil },
		SetStatus:      func(string) {},
		Run:            onMain,
	}
	c.loadProviders()
	if err := c.SaveProvider(provider.Edit{
		Name:      "RelayClaude",
		APIKey:    "sk-relay-secret",
		Models:    []string{"relay-sonnet"},
		Endpoints: []provider.Endpoint{{API: provider.Anthropic, BaseURL: "https://relay-claude.example"}},
	}); err != nil {
		t.Fatal(err)
	}
	relayProviderID := c.ProviderViews()[0].ID

	c.Profiles = profile.Config{
		Version: profile.CurrentVersion,
		Profiles: []profile.Profile{
			{
				ID:        "claude-work",
				Name:      "Claude Work",
				Agent:     agentmeta.Claude,
				Enabled:   true,
				AuthMode:  profile.AuthNative,
				ConfigDir: workCfgDir,
				Command:   "CLAUDE_CONFIG_DIR=/stale/ignored " + fakeClaude,
				Env:       map[string]string{"MIYA_MARKER": "work", "CLAUDE_CONFIG_DIR": "/env/ignored"},
			},
			{
				ID:         "claude-relay",
				Name:       "Claude Relay",
				Agent:      agentmeta.Claude,
				Enabled:    true,
				AuthMode:   profile.AuthProvider,
				ProviderID: relayProviderID,
				ConfigDir:  relayCfgDir,
				Command:    fakeClaude,
				Env:        map[string]string{"MIYA_MARKER": "relay", "ANTHROPIC_API_KEY": "sk-stale-env"},
			},
		},
		Defaults: map[string]string{agentmeta.Claude: "claude-work"},
	}

	// 1. Verify isolated snapshots, env deduplication, and provider settings injection.
	workSnap := c.claudeSnapshotForProfile("claude-work")
	relaySnap := c.claudeSnapshotForProfile("claude-relay")
	if workSnap.Error != "" || relaySnap.Error != "" {
		t.Fatalf("unexpected snapshot errors: work=%+v relay=%+v", workSnap, relaySnap)
	}
	if workSnap.ConfigDir != workCfgDir || relaySnap.ConfigDir != relayCfgDir {
		t.Fatalf("config dirs not isolated: work=%q relay=%q", workSnap.ConfigDir, relaySnap.ConfigDir)
	}
	if got := profile.EnvValue(workSnap.Env, "CLAUDE_CONFIG_DIR"); got != workCfgDir {
		t.Fatalf("work CLAUDE_CONFIG_DIR = %q, want %q", got, workCfgDir)
	}
	if got := profile.EnvValue(relaySnap.Env, "CLAUDE_CONFIG_DIR"); got != relayCfgDir {
		t.Fatalf("relay CLAUDE_CONFIG_DIR = %q, want %q", got, relayCfgDir)
	}
	if profile.EnvValue(relaySnap.Env, "ANTHROPIC_API_KEY") != "" {
		t.Fatalf("expected provider mode to strip conflicting ANTHROPIC_API_KEY, got %v", relaySnap.Env)
	}
	if slices.Contains(workSnap.Args, "--settings") {
		t.Fatalf("native profile should not receive provider --settings: %v", workSnap.Args)
	}
	if !slices.Contains(relaySnap.Args, "--settings") {
		t.Fatalf("provider profile should receive --settings: %v", relaySnap.Args)
	}
	if transcript.ConfigOverride != "" {
		t.Fatalf("global transcript.ConfigOverride was mutated: %q", transcript.ConfigOverride)
	}

	// 2. Run both Claude profiles concurrently and verify process env/settings/reply isolation.
	var idWork, idRelay int
	onMain(func() {
		idWork = c.Submit(model.SendRequest{Agent: agentmeta.Claude, ProfileID: "claude-work", Text: "hello work"})
		idRelay = c.Submit(model.SendRequest{Agent: agentmeta.Claude, ProfileID: "claude-relay", Text: "hello relay"})
	})
	if idWork == 0 || idRelay == 0 || idWork == idRelay {
		t.Fatalf("expected two distinct running threads, got work=%d relay=%d err=%q", idWork, idRelay, c.LastSubmitError)
	}
	waitUntil(t, 5*time.Second, func() bool {
		var done bool
		onMain(func() {
			tw := c.ThreadWithID(idWork)
			tr := c.ThreadWithID(idRelay)
			done = !tw.Busy && !tr.Busy && len(tw.Messages) >= 2 && len(tr.Messages) >= 2
		})
		return done
	}, "both Claude profile turns to complete")

	var tw, tr model.Thread
	onMain(func() {
		tw, tr = c.ThreadWithID(idWork), c.ThreadWithID(idRelay)
	})
	if tw.ProfileID != "claude-work" || tr.ProfileID != "claude-relay" {
		t.Fatalf("profile bindings wrong: work=%q relay=%q", tw.ProfileID, tr.ProfileID)
	}
	if tw.Messages[len(tw.Messages)-1].Content != "reply-from-work" || tr.Messages[len(tr.Messages)-1].Content != "reply-from-relay" {
		t.Fatalf("cross-contaminated replies: work=%+v relay=%+v", tw.Messages, tr.Messages)
	}
	workLog, err := os.ReadFile(filepath.Join(logDir, "claude-work.log"))
	if err != nil {
		t.Fatal(err)
	}
	relayLog, err := os.ReadFile(filepath.Join(logDir, "claude-relay.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(workLog), "DIR="+workCfgDir) || !strings.Contains(string(workLog), "SETTINGS=\n") {
		t.Fatalf("unexpected work process log:\n%s", workLog)
	}
	if !strings.Contains(string(relayLog), "DIR="+relayCfgDir) || !strings.Contains(string(relayLog), "ENV_KEY=\n") || !strings.Contains(string(relayLog), "SETTINGS=") {
		t.Fatalf("unexpected relay process log:\n%s", relayLog)
	}
	// Verify relay settings file contains the relay provider URL.
	for _, line := range strings.Split(string(relayLog), "\n") {
		if path, ok := strings.CutPrefix(line, "SETTINGS="); ok && path != "" {
			data, rerr := os.ReadFile(path)
			if rerr != nil || !strings.Contains(string(data), "https://relay-claude.example") {
				t.Fatalf("relay settings file %q invalid: %s (%v)", path, data, rerr)
			}
		}
	}

	// 3. Transcript discovery, Open/LoadHistory, readOnlyHistory, Fork, Rewind, Archive isolation with identical ServerID.
	sharedSID := "shared-session-id"
	writeClaudeTranscriptIn(t, workCfgDir, cwd, sharedSID,
		`{"type":"user","uuid":"u1","cwd":`+jsonString(cwd)+`,"timestamp":"2026-10-31T01:00:00Z","message":{"content":"Work prompt 1"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","timestamp":"2026-10-31T01:00:01Z","message":{"content":[{"type":"text","text":"Work answer 1"}]}}`,
		`{"type":"user","uuid":"u2","parentUuid":"a1","cwd":`+jsonString(cwd)+`,"timestamp":"2026-10-31T01:00:02Z","message":{"content":"Work prompt 2"}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","timestamp":"2026-10-31T01:00:03Z","message":{"content":[{"type":"text","text":"Work answer 2"}]}}`)
	writeClaudeTranscriptIn(t, relayCfgDir, cwd, sharedSID,
		`{"type":"user","uuid":"u1","cwd":`+jsonString(cwd)+`,"timestamp":"2026-10-31T02:00:00Z","message":{"content":"Relay prompt 1"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","timestamp":"2026-10-31T02:00:01Z","message":{"content":[{"type":"text","text":"Relay answer 1"}]}}`)

	c.LoadClaudeSessionsSync()
	var discWork, discRelay model.Thread
	for _, th := range c.Threads() {
		if th.ServerID == sharedSID {
			switch th.ProfileID {
			case "claude-work":
				discWork = th
			case "claude-relay":
				discRelay = th
			}
		}
	}
	if discWork.ID == 0 || discRelay.ID == 0 || discWork.ID == discRelay.ID {
		t.Fatalf("expected both profiles' shared-session-id to be discovered separately: work=%+v relay=%+v", discWork, discRelay)
	}

	// Open both via BackendOf(t) and verify each loads its own profile's transcript.
	onMain(func() { c.BackendOf(discWork).Open(discWork) })
	waitUntil(t, 3*time.Second, func() bool {
		var loaded bool
		onMain(func() { loaded = c.ThreadWithID(discWork.ID).HistoryLoaded })
		return loaded
	}, "work history load")
	onMain(func() { c.BackendOf(discRelay).Open(discRelay) })
	waitUntil(t, 3*time.Second, func() bool {
		var loaded bool
		onMain(func() { loaded = c.ThreadWithID(discRelay.ID).HistoryLoaded })
		return loaded
	}, "relay history load")

	var loadedWork, loadedRelay model.Thread
	onMain(func() { loadedWork, loadedRelay = c.ThreadWithID(discWork.ID), c.ThreadWithID(discRelay.ID) })
	if len(loadedWork.Messages) != 4 || loadedWork.Messages[1].Content != "Work answer 1" {
		t.Fatalf("work history mismatch: %+v", loadedWork.Messages)
	}
	if len(loadedRelay.Messages) != 2 || loadedRelay.Messages[1].Content != "Relay answer 1" {
		t.Fatalf("relay history mismatch: %+v", loadedRelay.Messages)
	}

	// Verify readOnlyHistory (phone/reference snapshot) respects per-profile configDir.
	roWork, statusWork := readOnlyHistory(ctx, c.phoneThreadSnapshot(loadedWork, cwd))
	roRelay, statusRelay := readOnlyHistory(ctx, c.phoneThreadSnapshot(loadedRelay, cwd))
	if statusWork != "" || statusRelay != "" || len(roWork) != 4 || roWork[1].Content != "Work answer 1" || len(roRelay) != 2 || roRelay[1].Content != "Relay answer 1" {
		t.Fatalf("readOnlyHistory cross-contaminated: work=(%v,%q) relay=(%v,%q)", roWork, statusWork, roRelay, statusRelay)
	}

	// Fork work thread and verify fork stays under claude-work with transcript in workCfgDir (not relayCfgDir).
	forkID, err := c.ForkThread(loadedWork.ID, loadedWork.Messages[2].ID)
	if err != nil {
		t.Fatalf("ForkThread failed: %v", err)
	}
	forkThread := c.ThreadWithID(forkID)
	if forkThread.ProfileID != "claude-work" || forkThread.ServerID == "" || forkThread.ServerID == sharedSID {
		t.Fatalf("unexpected fork thread: %+v", forkThread)
	}
	forkHistory, err := transcript.Parse(transcript.FindIn(workCfgDir, cwd, forkThread.ServerID))
	if err != nil || len(forkHistory) != 2 || forkHistory[1].Content != "Work answer 1" || forkThread.Draft != "Work prompt 2" {
		t.Fatalf("unexpected native branch or draft: %+v, %q, %v", forkHistory, forkThread.Draft, err)
	}
	if transcript.FindIn(relayCfgDir, cwd, forkThread.ServerID) != "" {
		t.Fatal("forked transcript leaked into relayCfgDir")
	}

	// Rewind work's second prompt and verify the rewound transcript stays in workCfgDir and
	// marks work's old session superseded without affecting relay's identical ServerID!
	onMain(func() {
		c.Rewind(loadedWork.ID, loadedWork.Messages[2].ID, "Work prompt 2 edited")
	})
	waitUntil(t, 5*time.Second, func() bool {
		var done bool
		onMain(func() {
			th := c.ThreadWithID(loadedWork.ID)
			done = !th.Busy && th.ServerID != sharedSID && len(th.Messages) >= 4
		})
		return done
	}, "work rewind to complete")
	var rewoundWork model.Thread
	onMain(func() { rewoundWork = c.ThreadWithID(loadedWork.ID) })
	if rewoundWork.ProfileID != "claude-work" || rewoundWork.ServerID == sharedSID {
		t.Fatalf("unexpected rewound thread: %+v", rewoundWork)
	}
	if transcript.FindIn(workCfgDir, cwd, rewoundWork.ServerID) == "" {
		t.Fatal("expected rewound transcript inside workCfgDir")
	}
	if transcript.FindIn(relayCfgDir, cwd, rewoundWork.ServerID) != "" {
		t.Fatal("rewound transcript leaked into relayCfgDir")
	}
	if !transcript.LoadSupersededIn(workCfgDir)[sharedSID] {
		t.Fatal("expected workCfgDir to mark sharedSID superseded after rewind")
	}
	if transcript.LoadSupersededIn(relayCfgDir)[sharedSID] {
		t.Fatal("relayCfgDir should NOT mark sharedSID superseded after work rewind")
	}
	if len(transcript.ListIn(relayCfgDir, cwd)) == 0 {
		t.Fatal("relay's shared-session-id disappeared after rewinding work's session")
	}

	// Archive rewound work thread and verify relay's shared-session-id remains untouched.
	onMain(func() { c.BackendOf(rewoundWork).Archive(rewoundWork) })
	if !transcript.LoadSupersededIn(workCfgDir)[rewoundWork.ServerID] {
		t.Fatal("expected workCfgDir to mark rewound session superseded after archive")
	}
	if transcript.LoadSupersededIn(relayCfgDir)[sharedSID] {
		t.Fatal("relayCfgDir should still NOT mark sharedSID superseded")
	}

	// 4. Verify isolated slash command cache and per-profile model cache.
	c.setClaudeCommandsForProfile("claude-work", cwd, []model.ComposerChoice{{Name: "work-cmd"}}, time.Hour)
	c.setClaudeCommandsForProfile("claude-relay", cwd, []model.ComposerChoice{{Name: "relay-cmd"}}, time.Hour)
	wCmds, wKnown := c.ClaudeCommandsForProfile("claude-work", cwd)
	rCmds, rKnown := c.ClaudeCommandsForProfile("claude-relay", cwd)
	if !wKnown || !rKnown || len(wCmds) != 1 || wCmds[0].Name != "work-cmd" || len(rCmds) != 1 || rCmds[0].Name != "relay-cmd" {
		t.Fatalf("command caches leaked: work=%+v relay=%+v", wCmds, rCmds)
	}
	c.NoteClaudeModelForProfile("claude-work", "claude-work-model")
	c.NoteClaudeModelForProfile("claude-relay", "claude-relay-model")
	if c.claudeSnapshotForProfile("claude-work").DefaultModel != "claude-work-model" || c.claudeSnapshotForProfile("claude-relay").DefaultModel != "claude-relay-model" {
		t.Fatalf("default models leaked: work=%q relay=%q", c.claudeSnapshotForProfile("claude-work").DefaultModel, c.claudeSnapshotForProfile("claude-relay").DefaultModel)
	}

	// 5. DeleteProvider rejects deleting a provider still referenced by active profile claude-relay.
	if err := c.DeleteProvider(relayProviderID); err == nil {
		t.Fatal("expected DeleteProvider to fail while referenced by active profile claude-relay")
	}
	// If the referenced provider disappears (e.g., edited out of providers.json),
	// claude-relay must fail explicitly (never silently fall back to native!).
	c.Providers.cfg.Delete(relayProviderID)
	c.applyProviders()
	brokenSnap := c.claudeSnapshotForProfile("claude-relay")
	if brokenSnap.Binary != "" || brokenSnap.Error == "" {
		t.Fatalf("expected claude-relay to fail explicitly when provider missing, got %+v", brokenSnap)
	}
	// Verify claude.HistoryPathFor isolates non-legacy profiles.
	if claude.HistoryPathFor("claude-work", sharedSID) == claude.HistoryPathFor("claude-relay", sharedSID) {
		t.Fatal("expected distinct local Claude history paths per profile")
	}
}

func TestPiMultiProfileIsolationAndClaudeReuse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake CLI test requires unix")
	}
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	uiruntime.InlineDispatch.Store(true)
	t.Cleanup(func() { uiruntime.InlineDispatch.Store(false) })

	cwd := realTempDir(t)
	piNativeDir := filepath.Join(realTempDir(t), "pi-native")
	piProvDir := filepath.Join(realTempDir(t), "pi-prov")
	piReuseDir := filepath.Join(realTempDir(t), "pi-reuse")
	claudeWorkDir := filepath.Join(realTempDir(t), "claude-work")
	claudeAltDir := filepath.Join(realTempDir(t), "claude-alt")
	logDir := realTempDir(t)

	// Fake pi RPC binary logs PI_CODING_AGENT_DIR, extension, model, and answers get_state + prompt.
	// Deliberately returns the SAME sessionId ("same-pi-sid") for every profile to verify record isolation!
	fakePi := writeExecutableScript(t, t.TempDir(), "fake-pi", `#!/bin/sh
LOGDIR="`+logDir+`"
EXT=""
MODEL=""
PREV=""
for arg in "$@"; do
  if [ "$PREV" = "--extension" ] || [ "$PREV" = "-e" ]; then
    EXT="$EXT ${arg##*/}"
  elif [ "$PREV" = "--model" ]; then
    MODEL="$arg"
  fi
  PREV="$arg"
done
printf 'DIR=%s\nMARKER=%s\nEXT=%s\nMODEL=%s\n' "$PI_CODING_AGENT_DIR" "$MIYA_PI_MARKER" "$EXT" "$MODEL" > "$LOGDIR/pi-${MIYA_PI_MARKER}.log"
while IFS= read -r line; do
  case "$line" in
    *'"type":"get_state"'*)
      id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{"sessionId":"same-pi-sid","sessionFile":"%s/session.jsonl","model":{"id":"%s"}}}\n' "$id" "$PI_CODING_AGENT_DIR" "${MODEL:-native-model}"
      ;;
    *'"type":"prompt"'*)
      id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"agent_start"}\n'
      printf '{"type":"message_start","message":{"role":"assistant","timestamp":1000}}\n'
      printf '{"type":"message_end","message":{"role":"assistant","timestamp":1000,"model":"%s","content":[{"type":"text","text":"pi-reply-%s"}],"stopReason":"end_turn"}}\n' "${MODEL:-native-model}" "$MIYA_PI_MARKER"
      printf '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"end_turn"}]}\n'
      ;;
  esac
done
`)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var dispatchMu sync.Mutex
	onMain := func(fn func()) {
		dispatchMu.Lock()
		defer dispatchMu.Unlock()
		fn()
	}
	var threads []model.Thread
	var approvals []interaction.Request
	active := 0
	draft := ""
	var attachments []string

	c := &Controller{
		Ctx:            ctx,
		Cwd:            cwd,
		Threads:        func() []model.Thread { return append([]model.Thread(nil), threads...) },
		SetThreads:     func(v []model.Thread) { threads = append([]model.Thread(nil), v...) },
		Active:         func() int { return active },
		SetActive:      func(v int) { active = v },
		Draft:          func() string { return draft },
		SetDraft:       func(v string) { draft = v },
		Attachments:    func() []string { return append([]string(nil), attachments...) },
		SetAttachments: func(v []string) { attachments = append([]string(nil), v...) },
		Approvals:      func() []interaction.Request { return append([]interaction.Request(nil), approvals...) },
		SetApprovals:   func(v []interaction.Request) { approvals = append([]interaction.Request(nil), v...) },
		Projects:       func() []projectmodel.Project { return nil },
		SetStatus:      func(string) {},
		Run:            onMain,
	}
	c.loadProviders()
	// Configure global Claude env with a provider to prove non-legacy native Pi does NOT implicitly inherit it.
	c.ClaudeEnv = []string{"ANTHROPIC_BASE_URL=https://global-claude.example", "ANTHROPIC_AUTH_TOKEN=sk-global"}

	if err := c.SaveProvider(provider.Edit{
		Name:      "ClaudeWorkProv",
		APIKey:    "sk-cw",
		Models:    []string{"cw-model"},
		Endpoints: []provider.Endpoint{{API: provider.Anthropic, BaseURL: "https://cw.example"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveProvider(provider.Edit{
		Name:      "ClaudeAltProv",
		APIKey:    "sk-ca",
		Models:    []string{"ca-model"},
		Endpoints: []provider.Endpoint{{API: provider.Anthropic, BaseURL: "https://ca.example"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveProvider(provider.Edit{
		Name:      "PiResponsesProv",
		APIKey:    "sk-pi",
		Models:    []string{"gpt-pi"},
		Endpoints: []provider.Endpoint{{API: provider.Responses, BaseURL: "https://pi-oa.example/v1"}},
	}); err != nil {
		t.Fatal(err)
	}
	views := c.ProviderViews()
	cwProvID, caProvID, piProvID := views[0].ID, views[1].ID, views[2].ID

	c.Profiles = profile.Config{
		Version: profile.CurrentVersion,
		Profiles: []profile.Profile{
			{ID: "claude-work", Name: "Claude Work", Agent: agentmeta.Claude, Enabled: true, AuthMode: profile.AuthProvider, ProviderID: cwProvID, ConfigDir: claudeWorkDir, Command: "/bin/sh"},
			{ID: "claude-alt", Name: "Claude Alt", Agent: agentmeta.Claude, Enabled: true, AuthMode: profile.AuthProvider, ProviderID: caProvID, ConfigDir: claudeAltDir, Command: "/bin/sh"},
			{ID: "pi-native", Name: "Pi Native", Agent: agentmeta.Pi, Enabled: true, AuthMode: profile.AuthNative, ConfigDir: piNativeDir, Command: fakePi, Env: map[string]string{"MIYA_PI_MARKER": "native"}},
			{ID: "pi-prov", Name: "Pi Provider", Agent: agentmeta.Pi, Enabled: true, AuthMode: profile.AuthProvider, ProviderID: piProvID, ConfigDir: piProvDir, Command: fakePi, Env: map[string]string{"MIYA_PI_MARKER": "prov"}},
			{ID: "pi-reuse", Name: "Pi Reuse Claude", Agent: agentmeta.Pi, Enabled: true, AuthMode: profile.AuthNative, ReuseClaudeProfileID: "claude-work", ConfigDir: piReuseDir, Command: fakePi, Env: map[string]string{"MIYA_PI_MARKER": "reuse"}},
		},
		Defaults: map[string]string{
			agentmeta.Claude: "claude-work",
			agentmeta.Pi:     "pi-native",
		},
	}

	// 1. Non-legacy native Pi profile uses its own PI_CODING_AGENT_DIR and does NOT inherit global Claude provider.
	natSnap := c.piSnapshotForProfile("pi-native")
	if natSnap.Error != "" || natSnap.ConfigDir != piNativeDir || profile.EnvValue(natSnap.Env, "PI_CODING_AGENT_DIR") != piNativeDir {
		t.Fatalf("unexpected pi-native snapshot: %+v", natSnap)
	}
	if natSnap.Provider.Usable() {
		t.Fatalf("non-legacy native Pi must NOT implicitly inherit global Claude provider: %+v", natSnap.Provider)
	}

	// 2. Provider Pi profile gets its own Responses provider.
	provSnap := c.piSnapshotForProfile("pi-prov")
	if provSnap.Error != "" || provSnap.ConfigDir != piProvDir || provSnap.Provider.BaseURL != "https://pi-oa.example/v1" || provSnap.Provider.API != "openai-responses" {
		t.Fatalf("unexpected pi-prov snapshot: %+v", provSnap)
	}

	// 3. Explicit ReuseClaudeProfileID pins to claude-work, unaffected by changing Claude's default profile!
	reuseSnap := c.piSnapshotForProfile("pi-reuse")
	if reuseSnap.Error != "" || reuseSnap.Provider.BaseURL != "https://cw.example" || !reuseSnap.Provider.Bearer {
		t.Fatalf("unexpected pi-reuse snapshot: %+v", reuseSnap)
	}
	c.Profiles.Defaults[agentmeta.Claude] = "claude-alt"
	reuseAfterSwitch := c.piSnapshotForProfile("pi-reuse")
	if reuseAfterSwitch.Provider.BaseURL != "https://cw.example" {
		t.Fatalf("switching Claude default silently changed pi-reuse auth to %+v", reuseAfterSwitch.Provider)
	}

	// 4. Disabling referenced Claude profile fails explicitly (never falls back to native or default Claude).
	c.Profiles.Profiles[0].Enabled = false
	if _, err := c.BackendForProfile("pi-reuse"); err == nil {
		t.Fatal("expected BackendForProfile to reject pi-reuse when referenced Claude profile is disabled")
	}
	disabledSnap := c.piSnapshotForProfile("pi-reuse")
	if disabledSnap.Binary != "" || !strings.Contains(disabledSnap.Error, "disabled") {
		t.Fatalf("expected explicit disabled error on pi-reuse snapshot, got %+v", disabledSnap)
	}
	c.Profiles.Profiles[0].Enabled = true

	// 5. Concurrent runs on pi-native and pi-prov with identical SessionID stay completely isolated.
	var idNat, idProv int
	onMain(func() {
		idNat = c.Submit(model.SendRequest{Agent: agentmeta.Pi, ProfileID: "pi-native", Text: "hi native"})
		idProv = c.Submit(model.SendRequest{Agent: agentmeta.Pi, ProfileID: "pi-prov", Text: "hi prov"})
	})
	if idNat == 0 || idProv == 0 || idNat == idProv {
		t.Fatalf("expected two Pi threads, got nat=%d prov=%d err=%q", idNat, idProv, c.LastSubmitError)
	}
	waitUntil(t, 5*time.Second, func() bool {
		var done bool
		onMain(func() {
			tn, tp := c.ThreadWithID(idNat), c.ThreadWithID(idProv)
			done = !tn.Busy && !tp.Busy && tn.ServerID == "same-pi-sid" && tp.ServerID == "same-pi-sid" && len(tn.Messages) >= 2 && len(tp.Messages) >= 2
		})
		return done
	}, "both Pi profile turns to complete")

	var tn, tp model.Thread
	onMain(func() {
		tn, tp = c.ThreadWithID(idNat), c.ThreadWithID(idProv)
	})
	if tn.Messages[len(tn.Messages)-1].Content != "pi-reply-native" || tp.Messages[len(tp.Messages)-1].Content != "pi-reply-prov" {
		t.Fatalf("Pi replies cross-contaminated: nat=%+v prov=%+v", tn.Messages, tp.Messages)
	}
	natLog, err := os.ReadFile(filepath.Join(logDir, "pi-native.log"))
	if err != nil {
		t.Fatal(err)
	}
	provLog, err := os.ReadFile(filepath.Join(logDir, "pi-prov.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(natLog), "DIR="+piNativeDir) || !strings.Contains(string(natLog), "EXT= miya-questions.ts\n") {
		t.Fatalf("unexpected pi-native log:\n%s", natLog)
	}
	if !strings.Contains(string(provLog), "DIR="+piProvDir) || !strings.Contains(string(provLog), "miya-provider.ts") || !strings.Contains(string(provLog), "miya-questions.ts") || !strings.Contains(string(provLog), "MODEL=gpt-pi") {
		t.Fatalf("unexpected pi-prov log:\n%s", provLog)
	}

	// Verify isolated session records on disk and readOnlyHistory for identical ServerID.
	if pinative.HistoryPathFor("pi-native", "same-pi-sid") == pinative.HistoryPathFor("pi-prov", "same-pi-sid") {
		t.Fatal("expected isolated Pi record paths per profile")
	}
	hNat, err := piagent.HistoryFor("pi-native", "same-pi-sid")
	if err != nil || len(hNat) < 2 || hNat[len(hNat)-1].Content != "pi-reply-native" {
		t.Fatalf("pi-native history wrong: %+v (%v)", hNat, err)
	}
	hProv, err := piagent.HistoryFor("pi-prov", "same-pi-sid")
	if err != nil || len(hProv) < 2 || hProv[len(hProv)-1].Content != "pi-reply-prov" {
		t.Fatalf("pi-prov history wrong: %+v (%v)", hProv, err)
	}
	roProv, stProv := readOnlyHistory(ctx, c.phoneThreadSnapshot(tp, cwd))
	if stProv != "" || len(roProv) < 2 || roProv[len(roProv)-1].Content != "pi-reply-prov" {
		t.Fatalf("readOnlyHistory for pi-prov wrong: %+v (%q)", roProv, stProv)
	}

	// Deleting pi-native's thread must NOT delete pi-prov's record with the same ServerID!
	c.BackendOf(tn).Delete(tn)
	if _, err := piagent.HistoryFor("pi-native", "same-pi-sid"); err == nil {
		t.Fatal("expected pi-native record to be removed after Delete")
	}
	if hProvAfter, err := piagent.HistoryFor("pi-prov", "same-pi-sid"); err != nil || len(hProvAfter) < 2 {
		t.Fatalf("deleting pi-native affected pi-prov record: %+v (%v)", hProvAfter, err)
	}

	// 6. Verify isolated Pi slash command cache.
	c.setPiCommandsForProfile("pi-native", cwd, []model.ComposerChoice{{Name: "pi-nat-cmd"}}, time.Hour)
	c.setPiCommandsForProfile("pi-prov", cwd, []model.ComposerChoice{{Name: "pi-prov-cmd"}}, time.Hour)
	nc, nk := c.PiCommandsForProfile("pi-native", cwd)
	pc, pk := c.PiCommandsForProfile("pi-prov", cwd)
	if !nk || !pk || len(nc) != 1 || nc[0].Name != "pi-nat-cmd" || len(pc) != 1 || pc[0].Name != "pi-prov-cmd" {
		t.Fatalf("Pi command caches leaked: nat=%+v prov=%+v", nc, pc)
	}

	// Clean up running Pi RPC processes.
	c.BackendOf(tp).Archive(tp)
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return fmt.Sprintf("%s", b)
}
