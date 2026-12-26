package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"miya/internal/agent/antigravity"
	agentmeta "miya/internal/agent/catalog"
	codex "miya/internal/agent/codex/native"
	"miya/internal/agent/login"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/async"
	"miya/internal/automation"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	projectmodel "miya/internal/project/model"
	"miya/internal/uiruntime"
)

func TestCodexMultiProfileRuntimePoolIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake CLI test requires unix")
	}
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("OPENAI_API_KEY", "host-openai-secret")

	cwd := realTempDir(t)
	workHome := filepath.Join(realTempDir(t), "codex-work-home")
	apiHome := filepath.Join(realTempDir(t), "codex-api-home")
	logDir := realTempDir(t)

	// Fake codex app-server speaks JSON-RPC over stdio, logs its env/args and
	// replies to server-initiated approval requests, and returns the same
	// thread ID "shared-codex-tid" across profiles to verify strict isolation.
	fakeCodex := writeExecutableScript(t, t.TempDir(), "fake-codex", `#!/bin/sh
LOGDIR="`+logDir+`"
MARKER="$MIYA_CODEX_MARKER"
COUNT_FILE="$LOGDIR/count-${MARKER}"
COUNT=0
if [ -f "$COUNT_FILE" ]; then
  COUNT=$(cat "$COUNT_FILE")
fi
COUNT=$((COUNT + 1))
printf '%s' "$COUNT" > "$COUNT_FILE"
PROVIDER_ENV=$(env | grep '^MIYA_PROVIDER_KEY' | head -n 1)
printf 'CODEX_HOME=%s\nMARKER=%s\nPROVIDER_ENV=%s\nOPENAI_KEY=%s\nARGS=%s\nLAUNCH=%s\n' \
  "$CODEX_HOME" "$MARKER" "$PROVIDER_ENV" "$OPENAI_API_KEY" "$*" "$COUNT" \
  > "$LOGDIR/codex-${MARKER}-${COUNT}.log"

while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{"userAgent":"fake-codex"}}\n' "$id"
      ;;
    *'"method":"model/list"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{"data":[{"id":"gpt-%s-cli","model":"gpt-%s-cli","displayName":"GPT %s CLI","isDefault":true}]}}\n' "$id" "$MARKER" "$MARKER" "$MARKER"
      ;;
    *'"method":"config/read"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{"config":{"model":"gpt-%s-cli"}}}\n' "$id" "$MARKER"
      ;;
    *'"method":"thread/list"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{"data":[{"id":"shared-codex-tid","name":"Shared %s","preview":"Preview %s","updatedAt":1700000000}]}}\n' "$id" "$MARKER" "$MARKER"
      ;;
    *'"method":"account/rateLimits/read"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"test/triggerApproval"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{}}\n' "$id"
      printf '{"id":42,"method":"item/commandExecution/requestApproval","params":{"threadId":"shared-codex-tid","turnId":"turn-%s","command":"echo %s","reason":"need-%s"}}\n' "$MARKER" "$MARKER" "$MARKER"
      ;;
    *'"method":"test/emitTurnCompleted"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{}}\n' "$id"
      printf '{"method":"turn/completed","params":{"threadId":"shared-codex-tid","turn":{"id":"turn-%s","status":"completed"}}}\n' "$MARKER"
      ;;
    *'"id":42'*'"result":'*)
      printf '%s\n' "$line" >> "$LOGDIR/reply-${MARKER}.log"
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

	c := &Controller{
		Ctx:      ctx,
		Cancel:   cancel,
		Cwd:      cwd,
		Run:      onMain,
		Projects: func() []projectmodel.Project { return []projectmodel.Project{{Name: filepath.Base(cwd), Path: cwd}} },
		Agent:    func() string { return agentmeta.Codex },
		Profiles: profile.Config{
			Version: profile.CurrentVersion,
			Defaults: map[string]string{
				agentmeta.Codex: "codex-work",
			},
			Profiles: []profile.Profile{
				{
					ID:        "codex-work",
					Agent:     agentmeta.Codex,
					Name:      "Codex Work",
					Enabled:   true,
					AuthMode:  profile.AuthNative,
					ConfigDir: workHome,
					Command:   fakeCodex,
					Env:       map[string]string{"MIYA_CODEX_MARKER": "work"},
				},
				{
					ID:         "codex-api",
					Agent:      agentmeta.Codex,
					Name:       "Codex API",
					Enabled:    true,
					AuthMode:   profile.AuthProvider,
					ProviderID: "resp-1",
					ConfigDir:  apiHome,
					Command:    fakeCodex,
					Env:        map[string]string{"MIYA_CODEX_MARKER": "api"},
				},
			},
		},
	}
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{})
	c.Active, c.SetActive = uiruntime.CreateSignal(0)
	c.Status, c.SetStatus = uiruntime.CreateSignal("")
	c.HistoryStatus, c.SetHistoryStatus = uiruntime.CreateSignal("")
	c.Ready, c.SetReady = uiruntime.CreateSignal(false)
	c.Models, c.SetModels = uiruntime.CreateSignal([]codex.Model{})
	c.Model, c.SetModel = uiruntime.CreateSignal("")
	c.Effort, c.SetEffort = uiruntime.CreateSignal("")
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]interaction.Request{})
	c.Draft, c.SetDraft = uiruntime.CreateSignal("")
	c.Attachments, c.SetAttachments = uiruntime.CreateSignal([]string{})
	c.Providers.cfg = provider.Config{
		Providers: []provider.Provider{
			{
				ID:     "resp-1",
				Name:   "Resp Relay",
				APIKey: "sk-resp-v1",
				Endpoints: []provider.Endpoint{
					{API: provider.Responses, BaseURL: "https://resp.example/v1"},
				},
				Models: []string{"resp-fast", "resp-pro"},
			},
		},
	}
	defer func() {
		onMain(func() {
			if c.CodexRuntimes != nil {
				c.CodexRuntimes.CloseAll()
			}
		})
	}()

	// 1. Connect both Codex profiles concurrently.
	onMain(func() {
		c.ConnectProfile("codex-work")
		c.ConnectProfile("codex-api")
	})

	waitUntil(t, 10*time.Second, func() bool {
		var ready bool
		onMain(func() {
			rtWork, okW := c.codexRuntimes().Get("codex-work")
			rtAPI, okA := c.codexRuntimes().Get("codex-api")
			ready = okW && okA && rtWork.Ready && rtAPI.Ready && rtWork.ModelsKnown && rtAPI.ModelsKnown && len(c.Threads()) == 2
		})
		return ready
	}, "both Codex profiles ready with models and discovered threads")

	// Verify isolated launch env/args for both profiles.
	workLog, err := os.ReadFile(filepath.Join(logDir, "codex-work-1.log"))
	if err != nil {
		t.Fatalf("read work codex log: %v", err)
	}
	apiLog, err := os.ReadFile(filepath.Join(logDir, "codex-api-1.log"))
	if err != nil {
		t.Fatalf("read api codex log: %v", err)
	}
	if !strings.Contains(string(workLog), "CODEX_HOME="+workHome) {
		t.Fatalf("codex-work CODEX_HOME mismatch:\n%s", workLog)
	}
	if strings.Contains(string(workLog), "model_provider=") {
		t.Fatalf("codex-work native profile must not receive provider args:\n%s", workLog)
	}
	if !strings.Contains(string(apiLog), "CODEX_HOME="+apiHome) {
		t.Fatalf("codex-api CODEX_HOME mismatch:\n%s", apiLog)
	}
	if !strings.Contains(string(apiLog), "=sk-resp-v1") || !strings.Contains(string(apiLog), "model_provider=") {
		t.Fatalf("codex-api missing provider key/args:\n%s", apiLog)
	}
	if !strings.Contains(string(apiLog), "OPENAI_KEY=\n") {
		t.Fatalf("codex-api must strip host OPENAI_API_KEY:\n%s", apiLog)
	}

	// 2. Verify thread list & FindThread isolation for identical ServerID.
	var workThread, apiThread model.Thread
	onMain(func() {
		workThread = (codexAgentHost{agentWorkspace: agentWorkspace{c}, profileID: "codex-work"}).FindThread("shared-codex-tid")
		apiThread = (codexAgentHost{agentWorkspace: agentWorkspace{c}, profileID: "codex-api"}).FindThread("shared-codex-tid")
	})
	if workThread.ID == 0 || apiThread.ID == 0 || workThread.ID == apiThread.ID {
		t.Fatalf("expected two distinct threads for shared-codex-tid, got work=%+v api=%+v", workThread, apiThread)
	}
	if workThread.ProfileID != "codex-work" || apiThread.ProfileID != "codex-api" {
		t.Fatalf("profile mismatch: work=%q api=%q", workThread.ProfileID, apiThread.ProfileID)
	}

	// 3. Verify per-profile model lists are isolated.
	onMain(func() {
		rtWork, _ := c.codexRuntimes().Get("codex-work")
		rtAPI, _ := c.codexRuntimes().Get("codex-api")
		if len(rtWork.Models) != 1 || rtWork.Models[0].Model != "gpt-work-cli" {
			t.Fatalf("unexpected codex-work models: %+v", rtWork.Models)
		}
		if len(rtAPI.Models) != 2 || rtAPI.Models[0].Model != "resp-fast" || rtAPI.Models[1].Model != "resp-pro" {
			t.Fatalf("unexpected codex-api provider models: %+v", rtAPI.Models)
		}
	})

	// 4. Trigger identical JSON-RPC approval ID 42 on BOTH profiles and verify
	// coexistence, thread resolution, and exact profile reply routing.
	var workClient, apiClient *codex.Client
	onMain(func() {
		workClient = c.codexClientForProfile("codex-work")
		apiClient = c.codexClientForProfile("codex-api")
	})
	if err := workClient.Call(ctx, "test/triggerApproval", map[string]any{}, nil); err != nil {
		t.Fatalf("trigger work approval: %v", err)
	}
	if err := apiClient.Call(ctx, "test/triggerApproval", map[string]any{}, nil); err != nil {
		t.Fatalf("trigger api approval: %v", err)
	}

	waitUntil(t, 5*time.Second, func() bool {
		var n int
		onMain(func() { n = len(c.Approvals()) })
		return n == 2
	}, "two approvals with identical ID 42 from distinct Codex profiles")

	var workApproval, apiApproval interaction.Request
	onMain(func() {
		for _, a := range c.Approvals() {
			switch a.ProfileID {
			case "codex-work":
				workApproval = a
			case "codex-api":
				apiApproval = a
			}
		}
		if workApproval.ProfileID != "codex-work" || apiApproval.ProfileID != "codex-api" {
			t.Fatalf("missing profile-scoped approvals: %+v", c.Approvals())
		}
		wt, okW := c.approvalThread(workApproval)
		at, okA := c.approvalThread(apiApproval)
		if !okW || wt.ID != workThread.ID || !okA || at.ID != apiThread.ID {
			t.Fatalf("approvalThread misrouted: work=(%v,%d want %d) api=(%v,%d want %d)", okW, wt.ID, workThread.ID, okA, at.ID, apiThread.ID)
		}
		// Respond ONLY to codex-api's approval; codex-work's approval must stay pending.
		c.Respond(apiApproval, map[string]any{"decision": "accept"})
		if len(c.Approvals()) != 1 || c.Approvals()[0].ProfileID != "codex-work" {
			t.Fatalf("responding to codex-api removed wrong approval: %+v", c.Approvals())
		}
	})

	waitUntil(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(filepath.Join(logDir, "reply-api.log"))
		return err == nil && strings.Contains(string(data), `"decision":"accept"`)
	}, "codex-api approval reply written to api app-server")
	if _, err := os.Stat(filepath.Join(logDir, "reply-work.log")); !os.IsNotExist(err) {
		t.Fatalf("codex-work app-server must not receive codex-api approval reply")
	}

	// 5. Provider change while codex-api has a busy turn:
	// - codex-api marked Stale, NOT restarted while busy.
	// - codex-work NOT marked Stale and NOT restarted.
	// - When turn/completed arrives on codex-api, ONLY codex-api restarts with new key.
	var workGenBefore, apiGenBefore uint64
	onMain(func() {
		rtW, _ := c.codexRuntimes().Get("codex-work")
		rtA, _ := c.codexRuntimes().Get("codex-api")
		workGenBefore, apiGenBefore = rtW.Generation, rtA.Generation

		c.Update(apiThread.ID, func(th *model.Thread) {
			th.Busy = true
			th.TurnID = "turn-api"
			th.Resumed = true
		})
		c.Providers.cfg.Providers[0].APIKey = "sk-resp-v2"
		c.applyProviders()
		c.restartCodexForProviders()

		if rtW.Stale || rtW.Generation != workGenBefore {
			t.Fatalf("unaffected codex-work should not be stale or restarted: stale=%v gen=%d want=%d", rtW.Stale, rtW.Generation, workGenBefore)
		}
		if !rtA.Stale || rtA.Generation != apiGenBefore {
			t.Fatalf("busy codex-api should be stale and deferred until idle: stale=%v gen=%d want=%d", rtA.Stale, rtA.Generation, apiGenBefore)
		}
	})

	if err := apiClient.Call(ctx, "test/emitTurnCompleted", map[string]any{}, nil); err != nil {
		t.Fatalf("emit turn/completed on codex-api: %v", err)
	}

	waitUntil(t, 10*time.Second, func() bool {
		var ok bool
		onMain(func() {
			rtA, _ := c.codexRuntimes().Get("codex-api")
			ok = rtA.Generation > apiGenBefore && rtA.Ready && !rtA.Stale
		})
		return ok
	}, "codex-api restarted after turn/completed")

	apiLog2, err := os.ReadFile(filepath.Join(logDir, "codex-api-2.log"))
	if err != nil {
		t.Fatalf("read second codex-api launch log: %v", err)
	}
	if !strings.Contains(string(apiLog2), "=sk-resp-v2") {
		t.Fatalf("restarted codex-api did not receive updated provider key:\n%s", apiLog2)
	}
	onMain(func() {
		rtW, _ := c.codexRuntimes().Get("codex-work")
		if rtW.Generation != workGenBefore || !rtW.Ready {
			t.Fatalf("codex-work must remain untouched after codex-api restart: gen=%d want=%d ready=%v", rtW.Generation, workGenBefore, rtW.Ready)
		}
	})

	// 6. Trigger an approval on the new codex-api client too, then disconnect
	// codex-work and verify ONLY codex-work's approval & session state reset.
	var newAPIClient *codex.Client
	onMain(func() {
		newAPIClient = c.codexClientForProfile("codex-api")
		c.Update(workThread.ID, func(th *model.Thread) { th.Resumed = true })
		c.Update(apiThread.ID, func(th *model.Thread) { th.Resumed = true })
	})
	if err := newAPIClient.Call(ctx, "test/triggerApproval", map[string]any{}, nil); err != nil {
		t.Fatalf("trigger approval on restarted codex-api: %v", err)
	}
	waitUntil(t, 5*time.Second, func() bool {
		var n int
		onMain(func() { n = len(c.Approvals()) })
		return n == 2
	}, "approvals pending on both codex-work and restarted codex-api")

	// Close codex-work client to simulate disconnect.
	workClient.Close()

	waitUntil(t, 5*time.Second, func() bool {
		var done bool
		onMain(func() {
			rtW, _ := c.codexRuntimes().Get("codex-work")
			done = !rtW.Ready && len(c.Approvals()) == 1
		})
		return done
	}, "codex-work disconnect cleans only codex-work state")

	onMain(func() {
		approvals := c.Approvals()
		if len(approvals) != 1 || approvals[0].ProfileID != "codex-api" {
			t.Fatalf("expected only codex-api approval to survive codex-work disconnect, got: %+v", approvals)
		}
		if c.ThreadWithID(workThread.ID).Resumed {
			t.Fatalf("codex-work thread should have Resumed reset on disconnect")
		}
		if !c.ThreadWithID(apiThread.ID).Resumed {
			t.Fatalf("codex-api thread must keep Resumed=true when codex-work disconnects")
		}
		rtA, _ := c.codexRuntimes().Get("codex-api")
		if !rtA.Ready {
			t.Fatalf("codex-api runtime must stay Ready when codex-work disconnects")
		}
		// Stale generation callback guard check.
		if c.codexRuntimes().AcceptCallback("codex-api", apiClient, apiGenBefore) {
			t.Fatalf("AcceptCallback must reject stale client/generation")
		}
	})

	// 7. Deleting resp-1 must fail codexLaunchForProfile explicitly (never fall back to native).
	onMain(func() {
		c.Providers.cfg.Delete("resp-1")
		_, _, _, lerr := c.codexLaunchForProfile("codex-api")
		if lerr == nil {
			t.Fatalf("expected explicit error when codex-api provider is deleted")
		}
	})
}

func TestAntigravityMultiProfileEnvAndCacheIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake CLI test requires unix")
	}
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())

	cwd := realTempDir(t)
	workDir := filepath.Join(realTempDir(t), "agy-work")
	altDir := filepath.Join(realTempDir(t), "agy-alt")
	logDir := realTempDir(t)

	// Fake Antigravity ACP CLI speaks ACP v1 over NDJSON, logs
	// ANTIGRAVITY_GEMINI_DIR per profile, returns the same session ID
	// "shared-agy-sid" in session/list, and advertises profile-specific
	// models & commands to prove cache isolation.
	fakeAgy := writeExecutableScript(t, t.TempDir(), "fake-agy", `#!/bin/sh
LOGDIR="`+logDir+`"
MARKER="$MIYA_AGY_MARKER"
printf 'DIR=%s\nMARKER=%s\n' "$ANTIGRAVITY_GEMINI_DIR" "$MARKER" >> "$LOGDIR/agy-${MARKER}.log"

while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"list":{},"load":{},"close":{}}}}}\n' "$id"
      ;;
    *'"method":"session/list"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessions":[{"sessionId":"shared-agy-sid","cwd":"%s","title":"Shared AGY %s"}]}}\n' "$id" "`+cwd+`" "$MARKER"
      ;;
    *'"method":"session/new"'*)
      SID="meta-sid-${MARKER}"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"%s","configOptions":[{"id":"model","currentValue":"model-%s","options":[{"value":"model-%s","name":"Model %s"}]},{"id":"mode","currentValue":"default","options":[{"value":"default","name":"Default"}]}]}}\n' "$id" "$SID" "$MARKER" "$MARKER" "$MARKER"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"cmd-%s","description":"Command for %s"}]}}}\n' "$SID" "$MARKER" "$MARKER"
      ;;
    *'"method":"session/load"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"shared-agy-sid","configOptions":[{"id":"model","currentValue":"model-%s","options":[{"value":"model-%s","name":"Model %s"}]},{"id":"mode","currentValue":"default","options":[{"value":"default","name":"Default"}]}]}}\n' "$id" "$MARKER" "$MARKER" "$MARKER"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"shared-agy-sid","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"history-from-%s"}}}}\n' "$MARKER"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"shared-agy-sid"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"shared-agy-sid","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"reply-from-%s"}}}}\n' "$MARKER"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
    *'"method":"session/close"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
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

	c := &Controller{
		Ctx:    ctx,
		Cancel: cancel,
		Cwd:    cwd,
		Run:    onMain,
		Agent:  func() string { return agentmeta.Antigravity },
		Profiles: profile.Config{
			Version: profile.CurrentVersion,
			Defaults: map[string]string{
				agentmeta.Antigravity: "agy-work",
			},
			Profiles: []profile.Profile{
				{
					ID:        "agy-work",
					Agent:     agentmeta.Antigravity,
					Name:      "AGY Work",
					Enabled:   true,
					AuthMode:  profile.AuthNative,
					ConfigDir: workDir,
					Command:   fakeAgy,
					Env:       map[string]string{"MIYA_AGY_MARKER": "work"},
				},
				{
					ID:        "agy-alt",
					Agent:     agentmeta.Antigravity,
					Name:      "AGY Alt",
					Enabled:   true,
					AuthMode:  profile.AuthNative,
					ConfigDir: altDir,
					Command:   fakeAgy,
					Env:       map[string]string{"MIYA_AGY_MARKER": "alt"},
				},
				{
					ID:         "agy-bad-provider",
					Agent:      agentmeta.Antigravity,
					Name:       "AGY Bad Provider",
					Enabled:    true,
					AuthMode:   profile.AuthProvider,
					ProviderID: "p1",
					ConfigDir:  filepath.Join(realTempDir(t), "agy-bad"),
				},
			},
		},
	}
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{})
	c.Active, c.SetActive = uiruntime.CreateSignal(0)
	c.Status, c.SetStatus = uiruntime.CreateSignal("")
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]interaction.Request{})
	c.Draft, c.SetDraft = uiruntime.CreateSignal("")
	c.Attachments, c.SetAttachments = uiruntime.CreateSignal([]string{})
	c.SetAgentEnabled(agentmeta.Antigravity, true)

	// 1. Verify Antigravity never fabricates provider support.
	onMain(func() {
		if _, err := c.BackendForProfile("agy-bad-provider"); err == nil {
			t.Fatalf("expected BackendForProfile to reject AuthProvider on Antigravity")
		}
		badState := c.antigravityStateForProfile("agy-bad-provider")
		if badState.Binary != "" || badState.Enabled || badState.Problem == "" {
			t.Fatalf("expected antigravityStateForProfile to reject AuthProvider, got %+v", badState)
		}
	})

	// 2. Discover sessions & metadata for both profiles in parallel.
	onMain(func() {
		bWork, err := c.BackendForProfile("agy-work")
		if err != nil {
			t.Fatalf("BackendForProfile(agy-work): %v", err)
		}
		bAlt, err := c.BackendForProfile("agy-alt")
		if err != nil {
			t.Fatalf("BackendForProfile(agy-alt): %v", err)
		}
		bWork.Discover()
		bAlt.Discover()
	})

	waitUntil(t, 10*time.Second, func() bool {
		var done bool
		onMain(func() {
			bWork, _ := c.BackendForProfile("agy-work")
			bAlt, _ := c.BackendForProfile("agy-alt")
			done = len(c.Threads()) == 2 &&
				bWork.Commands(cwd, false).Known &&
				bAlt.Commands(cwd, false).Known
		})
		return done
	}, "both Antigravity profiles discovered shared session and isolated metadata")

	// Verify isolated ANTIGRAVITY_GEMINI_DIR env.
	workLog, err := os.ReadFile(filepath.Join(logDir, "agy-work.log"))
	if err != nil {
		t.Fatalf("read agy-work log: %v", err)
	}
	altLog, err := os.ReadFile(filepath.Join(logDir, "agy-alt.log"))
	if err != nil {
		t.Fatalf("read agy-alt log: %v", err)
	}
	if !strings.Contains(string(workLog), "DIR="+workDir) {
		t.Fatalf("agy-work ANTIGRAVITY_GEMINI_DIR mismatch:\n%s", workLog)
	}
	if !strings.Contains(string(altLog), "DIR="+altDir) {
		t.Fatalf("agy-alt ANTIGRAVITY_GEMINI_DIR mismatch:\n%s", altLog)
	}

	// Verify per-profile metadata/catalog isolation (commands and models).
	var workThread, altThread model.Thread
	onMain(func() {
		bWork, _ := c.BackendForProfile("agy-work")
		bAlt, _ := c.BackendForProfile("agy-alt")

		workCmds := bWork.Commands(cwd, false).Choices
		altCmds := bAlt.Commands(cwd, false).Choices
		if !hasCommand(workCmds, "cmd-work") || hasCommand(workCmds, "cmd-alt") {
			t.Fatalf("unexpected agy-work commands: %+v", workCmds)
		}
		if !hasCommand(altCmds, "cmd-alt") || hasCommand(altCmds, "cmd-work") {
			t.Fatalf("unexpected agy-alt commands: %+v", altCmds)
		}
		workModels := bWork.ModelChoices()
		altModels := bAlt.ModelChoices()
		if !containsString(workModels, "model-work") || containsString(workModels, "model-alt") {
			t.Fatalf("agy-work model choices leaked: %v", workModels)
		}
		if !containsString(altModels, "model-alt") || containsString(altModels, "model-work") {
			t.Fatalf("agy-alt model choices leaked: %v", altModels)
		}

		for _, th := range c.Threads() {
			switch th.ProfileID {
			case "agy-work":
				workThread = th
			case "agy-alt":
				altThread = th
			}
		}
	})
	if workThread.ID == 0 || altThread.ID == 0 || workThread.ID == altThread.ID {
		t.Fatalf("expected two distinct Antigravity threads for shared-agy-sid, got work=%+v alt=%+v", workThread, altThread)
	}

	// 3. Open both threads (replays isolated ACP history) and submit a prompt to each.
	onMain(func() {
		c.BackendOf(workThread).Open(workThread)
		c.BackendOf(altThread).Open(altThread)
	})
	waitUntil(t, 10*time.Second, func() bool {
		var ok bool
		onMain(func() {
			ok = c.ThreadWithID(workThread.ID).HistoryLoaded && c.ThreadWithID(altThread.ID).HistoryLoaded
		})
		return ok
	}, "both Antigravity threads loaded history")

	onMain(func() {
		if id := c.Submit(model.SendRequest{ThreadID: workThread.ID, Text: "ping work"}); id != workThread.ID {
			t.Fatalf("submit workThread got %d want %d (err=%q)", id, workThread.ID, c.LastSubmitError)
		}
		if id := c.Submit(model.SendRequest{ThreadID: altThread.ID, Text: "ping alt"}); id != altThread.ID {
			t.Fatalf("submit altThread got %d want %d (err=%q)", id, altThread.ID, c.LastSubmitError)
		}
	})
	waitUntil(t, 10*time.Second, func() bool {
		var ok bool
		onMain(func() {
			tw := c.ThreadWithID(workThread.ID)
			ta := c.ThreadWithID(altThread.ID)
			ok = !tw.Busy && !ta.Busy &&
				strings.Contains(lastAssistantText(tw), "reply-from-work") &&
				strings.Contains(lastAssistantText(ta), "reply-from-alt")
		})
		return ok
	}, "both Antigravity prompts completed with profile-specific replies")

	// 4. Delete agy-work's shared-agy-sid and verify agy-alt's visibility and
	// saved local history are completely unaffected.
	onMain(func() {
		c.BackendOf(workThread).Delete(c.ThreadWithID(workThread.ID))
	})
	if antigravity.VisibleFor("agy-work", "shared-agy-sid") {
		t.Fatalf("expected shared-agy-sid to be hidden for agy-work after Delete")
	}
	if !antigravity.VisibleFor("agy-alt", "shared-agy-sid") {
		t.Fatalf("deleting agy-work's shared-agy-sid must not hide agy-alt's session")
	}
	altState := c.antigravityStateForProfile("agy-alt")
	altMsgs, err := antigravity.HistoryWithEnv(ctx, altState.Binary, cwd, "agy-alt", "shared-agy-sid", altState.Env)
	if err != nil {
		t.Fatalf("HistoryWithEnv(agy-alt): %v", err)
	}
	if !strings.Contains(fmt.Sprintf("%+v", altMsgs), "reply-from-alt") {
		t.Fatalf("expected agy-alt saved history to survive agy-work deletion, got %+v", altMsgs)
	}
	// Also verify readOnlyHistory uses phoneThreadSnapshot's agyEnv and profileID.
	snap := c.phoneThreadSnapshot(c.ThreadWithID(altThread.ID), cwd)
	roMsgs, roErr := readOnlyHistory(ctx, snap)
	if roErr != "" || !strings.Contains(fmt.Sprintf("%+v", roMsgs), "reply-from-alt") {
		t.Fatalf("readOnlyHistory(agy-alt) failed: err=%q msgs=%+v", roErr, roMsgs)
	}
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func hasCommand(list []model.ComposerChoice, name string) bool {
	for _, c := range list {
		if c.Name == name {
			return true
		}
	}
	return false
}

func lastAssistantText(t model.Thread) string {
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if t.Messages[i].Role == "assistant" {
			return t.Messages[i].Content
		}
	}
	return ""
}

// Keep json imported if needed for future assertions.
var _ = json.RawMessage{}

func TestAutomationSaveAndRunNowConnectsSecondaryCodexProfile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake CLI test requires unix")
	}
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())

	cwd := realTempDir(t)
	defaultHome := filepath.Join(realTempDir(t), "codex-default-home")
	secondaryHome := filepath.Join(realTempDir(t), "codex-secondary-home")
	logDir := realTempDir(t)

	fakeCodex := writeExecutableScript(t, t.TempDir(), "fake-codex-auto", `#!/bin/sh
LOGDIR="`+logDir+`"
MARKER="$MIYA_CODEX_MARKER"
printf 'CODEX_HOME=%s\nMARKER=%s\n' "$CODEX_HOME" "$MARKER" > "$LOGDIR/launch-${MARKER}.log"

while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"fake-codex"}}\n' "$id"
      ;;
    *'"method":"model/list"'*)
      printf '{"id":%s,"result":{"data":[]}}\n' "$id"
      ;;
    *'"method":"config/read"'*)
      printf '{"id":%s,"result":{"config":{}}}\n' "$id"
      ;;
    *'"method":"thread/list"'*)
      printf '{"id":%s,"result":{"data":[]}}\n' "$id"
      ;;
    *'"method":"account/rateLimits/read"'*)
      printf '{"id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf 'THREAD_START=%s\n' "$MARKER" >> "$LOGDIR/turns-${MARKER}.log"
      printf '{"id":%s,"result":{"thread":{"id":"auto-tid-%s"},"sandbox":{"type":"workspaceWrite"},"approvalPolicy":"on-request"}}\n' "$id" "$MARKER"
      ;;
    *'"method":"turn/start"'*)
      printf 'TURN_START=%s\n' "$MARKER" >> "$LOGDIR/turns-${MARKER}.log"
      printf '{"id":%s,"result":{"turn":{"id":"turn-1-%s","status":"inProgress"}}}\n' "$id" "$MARKER"
      printf '{"method":"item/completed","params":{"threadId":"auto-tid-%s","turnId":"turn-1-%s","item":{"id":"msg-1","type":"agentMessage","text":"done-by-%s"}}}\n' "$MARKER" "$MARKER" "$MARKER"
      printf '{"method":"turn/completed","params":{"threadId":"auto-tid-%s","turn":{"id":"turn-1-%s","status":"completed"}}}\n' "$MARKER" "$MARKER"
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

	c := &Controller{
		Ctx:      ctx,
		Cancel:   cancel,
		Cwd:      cwd,
		Run:      onMain,
		Projects: func() []projectmodel.Project { return []projectmodel.Project{{Name: filepath.Base(cwd), Path: cwd}} },
		Agent:    func() string { return agentmeta.Codex },
		Profiles: profile.Config{
			Version: profile.CurrentVersion,
			Defaults: map[string]string{
				agentmeta.Codex:  profile.LegacyID(agentmeta.Codex),
				agentmeta.Claude: profile.LegacyID(agentmeta.Claude),
			},
			Profiles: []profile.Profile{
				{
					ID:        profile.LegacyID(agentmeta.Codex),
					Agent:     agentmeta.Codex,
					Name:      "Codex",
					Legacy:    true,
					Enabled:   true,
					AuthMode:  profile.AuthNative,
					ConfigDir: defaultHome,
					Command:   fakeCodex,
					Env:       map[string]string{"MIYA_CODEX_MARKER": "default"},
				},
				{
					ID:        "codex-secondary",
					Agent:     agentmeta.Codex,
					Name:      "Codex Secondary",
					Enabled:   true,
					AuthMode:  profile.AuthNative,
					ConfigDir: secondaryHome,
					Command:   fakeCodex,
					Env:       map[string]string{"MIYA_CODEX_MARKER": "secondary"},
				},
				{
					ID:       profile.LegacyID(agentmeta.Claude),
					Agent:    agentmeta.Claude,
					Name:     "Claude Code",
					Legacy:   true,
					Enabled:  true,
					AuthMode: profile.AuthNative,
				},
			},
		},
	}
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{})
	c.Active, c.SetActive = uiruntime.CreateSignal(0)
	c.Status, c.SetStatus = uiruntime.CreateSignal("")
	c.HistoryStatus, c.SetHistoryStatus = uiruntime.CreateSignal("")
	c.Ready, c.SetReady = uiruntime.CreateSignal(false)
	c.Models, c.SetModels = uiruntime.CreateSignal([]codex.Model{})
	c.Model, c.SetModel = uiruntime.CreateSignal("")
	c.Effort, c.SetEffort = uiruntime.CreateSignal("")
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]interaction.Request{})
	c.Draft, c.SetDraft = uiruntime.CreateSignal("")
	c.Attachments, c.SetAttachments = uiruntime.CreateSignal([]string{})
	c.PermissionPolicy = func() string { return "full" }

	onMain(func() {
		c.StartAutomations(filepath.Join(t.TempDir(), "automations.json"), false)
		// Only connect the default Codex profile at startup, matching real service startup.
		c.ConnectProfile(c.DefaultProfileID(agentmeta.Codex))
	})
	defer func() {
		onMain(func() {
			if c.CodexRuntimes != nil {
				c.CodexRuntimes.CloseAll()
			}
		})
	}()

	waitUntil(t, 10*time.Second, func() bool {
		var ready bool
		onMain(func() {
			ready = c.codexReadyForProfile(profile.LegacyID(agentmeta.Codex))
		})
		return ready
	}, "default Codex profile ready")

	// Save an initial Claude automation, then modify its execution agent/profile
	// to the unconnected secondary Codex profile (Enabled: false, simulating
	// "Save and run once" without enabling the schedule) and run it immediately.
	var initial automation.View
	onMain(func() {
		res, err := c.AutomationOp("automationSave", automation.Request{
			Automation: &automation.Automation{
				Name:         "Switch Profile Run",
				Project:      cwd,
				Agent:        agentmeta.Claude,
				Schedule:     "0 9 * * *",
				Instructions: "Run check",
				Enabled:      false,
			},
		})
		if err != nil {
			t.Fatalf("save initial automation: %v", err)
		}
		initial = res.(automation.View)
	})

	var runReply any
	onMain(func() {
		edited := initial.Automation
		edited.Agent = agentmeta.Codex
		edited.ProfileID = "codex-secondary"
		edited.Enabled = false
		if _, err := c.AutomationOp("automationSave", automation.Request{Automation: &edited}); err != nil {
			t.Fatalf("save edited automation: %v", err)
		}
		var err error
		runReply, err = c.AutomationOp("automationRunNow", automation.Request{ID: edited.ID})
		if err != nil {
			t.Fatalf("automationRunNow prepare failed: %v", err)
		}
	})

	if d, ok := runReply.(async.Reply); ok {
		if _, err := d(); err != nil {
			t.Fatalf("automationRunNow async execution failed: %v", err)
		}
	}

	// The fake CLI logs turn/start before the controller processes the
	// events. Wait for completion before releasing the isolated data dir.
	waitUntil(t, 10*time.Second, func() bool {
		var done bool
		onMain(func() {
			for _, th := range c.Threads() {
				if th.ServerID == "auto-tid-secondary" && !th.Busy && lastAssistantText(th) == "done-by-secondary" {
					done = true
				}
			}
		})
		return done
	}, "secondary Codex profile connected on demand and completed the automation turn")

	if _, err := os.Stat(filepath.Join(logDir, "turns-default.log")); err == nil {
		t.Fatalf("default Codex profile must not receive secondary profile's automation run")
	}
}

func TestNewNativeCodexProfileCreatesHomeAndAllowsDeviceLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("python3 shebang fixture requires unix")
	}

	fixtureCLI, err := filepath.Abs("../../testdata/account-login-cli.py")
	if err != nil {
		t.Fatal(err)
	}

	// Exercise the profile and login paths without discovering installed CLIs.
	c, _ := setupStage4Controller(t)

	saved, err := c.SaveProfile(profile.Edit{
		Name:     "dev1",
		Agent:    agentmeta.Codex,
		AuthMode: profile.AuthNative,
		Command:  &fixtureCLI,
	})
	if err != nil {
		t.Fatalf("SaveProfile(dev1): %v", err)
	}
	if info, err := os.Stat(saved.EffectiveConfigDir); err != nil || !info.IsDir() {
		t.Fatalf("expected SaveProfile to materialize native profile home %q: %v", saved.EffectiveConfigDir, err)
	}

	// Simulate an already-saved profile whose home directory was not created yet.
	if err := os.RemoveAll(saved.EffectiveConfigDir); err != nil {
		t.Fatal(err)
	}

	target := c.AccountLoginTarget()
	checked, err := target(login.Request{
		Action:    "check",
		Agent:     "codex",
		ProfileID: saved.ID,
		Method:    "device",
	})
	if err != nil {
		t.Fatalf("native login check failed on missing home dir: %v", err)
	}
	if checked.Identity == nil || checked.Identity.LoggedIn {
		t.Fatalf("expected signed-out identity, got %+v", checked)
	}

	started, err := target(login.Request{
		Action:    "start",
		Agent:     "codex",
		ProfileID: saved.ID,
		Method:    "device",
	})
	if err != nil {
		t.Fatalf("native login start failed: %v", err)
	}
	t.Cleanup(func() {
		if _, err := target(login.Request{Action: "cancel", Agent: "codex", ProfileID: saved.ID, SessionID: started.SessionID}); err != nil {
			t.Errorf("native login cancel failed: %v", err)
			return
		}
		// Cancellation returns before the CLI handles it. Wait for the fixture's
		// final write before TempDir removes the profile home.
		marker := filepath.Join(saved.EffectiveConfigDir, "fixture-cancelled")
		waitUntil(t, 5*time.Second, func() bool {
			data, err := os.ReadFile(marker)
			return err == nil && string(data) == "cancelled"
		}, "native Codex fixture to acknowledge cancellation")
	})

	waitUntil(t, 10*time.Second, func() bool {
		st, err := target(login.Request{
			Action:    "status",
			Agent:     "codex",
			ProfileID: saved.ID,
			SessionID: started.SessionID,
		})
		return err == nil && st.Phase == "waiting" && st.UserCode == "ABCD-1234"
	}, "native Codex profile device code generated")
}
