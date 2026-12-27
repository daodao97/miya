//go:build !windows

package integration

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/login"
	"miya/internal/appmodel"
	"miya/internal/controller"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
)

func TestNativeLoginServiceOwnsDeviceCodeAndKeepsRestartBusy(t *testing.T) {
	f := newServiceFixture(t)
	binary, err := filepath.Abs("testdata/account-login-cli.py")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("CODEX_BINARY", binary)
	t.Setenv("CODEX_HOME", home)
	cl, err := svcclient.Dial(f.sock)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	var started login.State
	if err := cl.Call("accountLogin", login.Request{Action: "start", Agent: "codex"}, &started); err != nil {
		t.Fatal(err)
	}
	var state login.State
	deadline := time.After(10 * time.Second)
	for {
		if err := cl.Call("accountLogin", login.Request{Action: "status", Agent: "codex", SessionID: started.SessionID}, &state); err != nil {
			t.Fatal(err)
		}
		if state.Phase == "waiting" {
			break
		}
		if !state.Active() {
			t.Fatalf("device login failed: %+v", state)
		}
		select {
		case <-deadline:
			t.Fatal("native device login did not start")
		default:
			runtime.Gosched()
		}
	}
	if state.UserCode != "ABCD-1234" {
		t.Fatal("device code did not cross service transport")
	}
	busy := false
	f.serv.Do(func() { busy = f.C.ServiceBusy() })
	if !busy {
		t.Fatal("idle restart could interrupt native authorization")
	}
	var snapshot svcproto.State
	if err := cl.Call("state", nil, &snapshot); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(snapshot)
	if string(data) == "" || containsSecret(data, "ABCD-1234") || containsSecret(data, "fixture-login") {
		t.Fatal("one-time login state leaked into broadcast snapshots")
	}
	if err := cl.Call("accountLogin", login.Request{Action: "cancel", Agent: "codex", SessionID: started.SessionID}, &state); err != nil {
		t.Fatal(err)
	}
	if state.Active() || state.URL != "" || state.UserCode != "" {
		t.Fatal("cancel retained active challenge")
	}
	if err := os.WriteFile(filepath.Join(home, "fixture-signed-in"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cl.Call("accountLogin", login.Request{Action: "check", Agent: "codex"}, &state); err != nil {
		t.Fatal(err)
	}
	if state.Identity == nil || state.Identity.Email != filepath.Base(home)+"@example.invalid" {
		t.Fatalf("status did not use the service's native account directory: %+v", state)
	}
}

func containsSecret(data []byte, value string) bool { return strings.Contains(string(data), value) }

func TestAntigravityLoginThroughService(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ANTIGRAVITY_GEMINI_DIR", dir)
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "1")
	const link = "https://accounts.google.com/o/oauth2/auth?code_challenge=fixture&state=fixture-state&redirect_uri=https%3A%2F%2Fantigravity.google%2Foauth-callback"
	script := `#!/bin/sh
touch "$ANTIGRAVITY_GEMINI_DIR/started"
if [ "$*" = "login --status" ]; then
  if [ -s "$ANTIGRAVITY_GEMINI_DIR/cli-account" ]; then
    printf 'Signed in as %s (Google OAuth).\n' "$(cat "$ANTIGRAVITY_GEMINI_DIR/cli-account")"
    exit 0
  fi
  echo "Error: not signed in; run 'agy login' to sign in" >&2
  exit 1
fi
test "$*" = "acp --login --disable-telemetry" && test -n "$SSH_CONNECTION" || exit 1
printf '  %s\n' '` + link + `' >&2
IFS= read -r code && test "$code" = 'fixture/code' || exit 1
mkdir -p "$ANTIGRAVITY_GEMINI_DIR/antigravity-cli"
printf 'fixture' > "$ANTIGRAVITY_GEMINI_DIR/antigravity-cli/antigravity-oauth-token"
printf 'alice@example.com' > "$ANTIGRAVITY_GEMINI_DIR/cli-account"
`
	if err := os.WriteFile(filepath.Join(dir, "agy"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	f := newServiceFixture(t)
	cl, err := svcclient.Dial(f.sock)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	call := func(action, session, code string) login.State {
		t.Helper()
		var state login.State
		if err := cl.Call("accountLogin", login.Request{
			Agent: catalog.Antigravity, Action: action, SessionID: session, Code: code,
		}, &state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	check := call("check", "", "")
	if check.Identity == nil || check.Identity.LoggedIn {
		t.Fatalf("expected signed-out status, got %+v", check)
	}
	if _, err := os.Stat(filepath.Join(dir, "started")); !os.IsNotExist(err) {
		t.Fatalf("checking status launched the CLI: %v", err)
	}
	waitFor := func(session string, ready func(login.State) bool) login.State {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			state := call("status", session, "")
			if ready(state) {
				return state
			}
			if !state.Active() || time.Now().After(deadline) {
				t.Fatalf("unexpected Antigravity login state: %+v", state)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	start := call("start", "", "")
	waiting := waitFor(start.SessionID, func(s login.State) bool { return s.Phase == "waiting" })
	if waiting.URL != link || waiting.Method != "browser" {
		t.Fatalf("unexpected browser challenge: %+v", waiting)
	}
	const callback = "https://antigravity.google/oauth-callback?code=fixture%2Fcode&state="
	call("submit", start.SessionID, callback+"old-state")
	waitFor(start.SessionID, func(s login.State) bool { return s.Phase == "waiting" && s.Error != "" })
	call("submit", start.SessionID, callback+"fixture-state")
	success := waitFor(start.SessionID, func(s login.State) bool { return s.Phase == "succeeded" })
	if success.Identity == nil || !success.Identity.LoggedIn || success.Identity.Email != "alice@example.com" || success.URL != "" {
		t.Fatalf("completion did not verify native credentials and clear the link: %+v", success)
	}

	// Switching accounts in agy can leave the previous Gemini account on disk.
	if err := os.WriteFile(filepath.Join(dir, "google_accounts.json"), []byte(`{"active":"alice@example.com"}`), 0600); err != nil {
		t.Fatal(err)
	}
	account := filepath.Join(dir, "cli-account")
	if err := os.WriteFile(account, []byte("bob@example.com"), 0600); err != nil {
		t.Fatal(err)
	}
	check = call("check", start.SessionID, "")
	if check.Identity == nil || !check.Identity.LoggedIn || check.Identity.Email != "bob@example.com" {
		t.Fatalf("check did not follow the CLI account switch: %+v", check)
	}

	// The token marker and google_accounts.json both survive this sign-out.
	if err := os.Remove(account); err != nil {
		t.Fatal(err)
	}
	check = call("check", start.SessionID, "")
	if check.Identity == nil || check.Identity.LoggedIn || check.Identity.Email != "" {
		t.Fatalf("check ignored explicit CLI sign-out: %+v", check)
	}
}

func loginEndpoint(t *testing.T, tag string) (*svcclient.Client, <-chan login.Request) {
	t.Helper()
	a, b := net.Pipe()
	cl := svcclient.NewClient(a)
	t.Cleanup(func() { cl.Close(); b.Close() })
	requests := make(chan login.Request, 4)
	go func() {
		dec, enc := json.NewDecoder(bufio.NewReader(b)), json.NewEncoder(b)
		for {
			var r svcproto.Request
			if dec.Decode(&r) != nil {
				return
			}
			var req login.Request
			_ = json.Unmarshal(r.Args, &req)
			requests <- req
			data, _ := json.Marshal(login.State{Agent: req.Agent, SessionID: tag, Phase: "waiting"})
			if enc.Encode(svcproto.Envelope{ID: r.ID, Result: data}) != nil {
				return
			}
		}
	}()
	return cl, requests
}

func TestLoginTargetIsCapturedBeforeAWindowSwitchesServers(t *testing.T) {
	a, requestsA := loginEndpoint(t, "server-a")
	b, requestsB := loginEndpoint(t, "server-b")
	c := &controller.Controller{WindowState: appmodel.WindowState{Remote: a}}
	targetA := c.AccountLoginTarget()
	c.Remote = b
	state, err := targetA(login.Request{Agent: "claude", Action: "submit", SessionID: "original", Code: "one-time#state"})
	if err != nil || state.SessionID != "server-a" {
		t.Fatal("authorization followed current server instead of its original target", state, err)
	}
	req := <-requestsA
	if req.Code != "one-time#state" || req.SessionID != "original" {
		t.Fatal("native code was not scoped to its original attempt")
	}
	select {
	case <-requestsB:
		t.Fatal("code reached a different server")
	default:
	}
}
