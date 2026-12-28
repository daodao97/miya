package desktopui

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent"
	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/cliupdate"
	"miya/internal/agent/login"
	threadlist "miya/internal/chat/history"
	"miya/internal/controller"
	"miya/internal/prefs"
	projectmodel "miya/internal/project/model"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

func TestFirstLaunchDueFreshAndLegacyMigration(t *testing.T) {
	t.Setenv("MIYA_FIRST_LAUNCH", "")
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())

	if !FirstLaunchDue() {
		t.Fatal("expected fresh install to require first launch")
	}
	// Checking twice before completion still reports due.
	if !FirstLaunchDue() {
		t.Fatal("expected incomplete first launch to remain due")
	}
	prefs.Save(firstLaunchDoneKey, "1")
	if FirstLaunchDue() {
		t.Fatal("expected completed first launch not to be due")
	}

	// Override hook forces onboarding even when done.
	t.Setenv("MIYA_FIRST_LAUNCH", "1")
	if !FirstLaunchDue() {
		t.Fatal("expected MIYA_FIRST_LAUNCH=1 to force first launch")
	}
	t.Setenv("MIYA_FIRST_LAUNCH", "0")
	if FirstLaunchDue() {
		t.Fatal("expected MIYA_FIRST_LAUNCH=0 to skip first launch")
	}

	// Existing user with last-workspace is silently migrated and not interrupted.
	t.Setenv("MIYA_FIRST_LAUNCH", "")
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	prefs.Save("last-workspace", "/tmp/existing-project")
	if FirstLaunchDue() {
		t.Fatal("expected existing user with last-workspace to skip first launch")
	}
	if prefs.Load(firstLaunchDoneKey) != "1" {
		t.Fatal("expected legacy user to be marked done")
	}

	// Existing user with thread cache is also silently migrated.
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(threadlist.CachePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(threadlist.CachePath(), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if FirstLaunchDue() {
		t.Fatal("expected existing user with thread cache to skip first launch")
	}

	// Existing user with saved remote workspace is also silently migrated.
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(workspaces.RemoteServerPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workspaces.RemoteServerPath(), []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if FirstLaunchDue() {
		t.Fatal("expected existing user with workspace registry to skip first launch")
	}
}

type fakeFirstLaunchHost struct {
	*controller.Controller
	mu          sync.Mutex
	agents      []agent.Availability
	updates     map[string]cliupdate.Info
	loginFn     func(login.Request) (login.State, error)
	upgradeFn   func(id string)
	recheckRuns int
	changedCwd  string
	phoneAction string
	phoneOK     bool
}

func newFakeFirstLaunchHost(t *testing.T) *fakeFirstLaunchHost {
	t.Helper()
	c := controller.NewMirrorController()
	t.Cleanup(c.Cancel)
	return &fakeFirstLaunchHost{
		Controller: c,
		updates:    map[string]cliupdate.Info{},
		phoneOK:    true,
	}
}

func (h *fakeFirstLaunchHost) Agents() []agent.Availability {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]agent.Availability(nil), h.agents...)
}

func (h *fakeFirstLaunchHost) SetAgentEnabled(id string, on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.agents {
		if h.agents[i].ID == id {
			h.agents[i].Enabled = on
		}
	}
}

func (h *fakeFirstLaunchHost) RecheckAgents() {
	h.mu.Lock()
	h.recheckRuns++
	h.mu.Unlock()
}

func (h *fakeFirstLaunchHost) AgentUpdates() map[string]cliupdate.Info {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]cliupdate.Info, len(h.updates))
	for k, v := range h.updates {
		out[k] = v
	}
	return out
}

func (h *fakeFirstLaunchHost) AgentUpdateBusy() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, info := range h.updates {
		if info.Updating {
			return true
		}
	}
	return false
}

func (h *fakeFirstLaunchHost) UpgradeAgent(id string) {
	if h.upgradeFn != nil {
		h.upgradeFn(id)
	}
}

func (h *fakeFirstLaunchHost) AccountLoginTarget() func(login.Request) (login.State, error) {
	return func(r login.Request) (login.State, error) {
		if h.loginFn != nil {
			return h.loginFn(r)
		}
		return login.State{Agent: r.Agent, Identity: &login.Identity{LoggedIn: false}}, nil
	}
}

func (h *fakeFirstLaunchHost) Dispatch(f func()) { f() }

func (h *fakeFirstLaunchHost) ChangeWorkspace(path string) error {
	h.mu.Lock()
	h.changedCwd = path
	h.Controller.Cwd = path
	h.mu.Unlock()
	return nil
}

func (h *fakeFirstLaunchHost) PhoneControls() (svcproto.PhoneStatus, func(string), bool) {
	if !h.phoneOK {
		return svcproto.PhoneStatus{}, nil, false
	}
	return svcproto.PhoneStatus{}, func(action string) {
		h.mu.Lock()
		h.phoneAction = action
		h.mu.Unlock()
	}, true
}

func TestFirstLaunchGuidedInstallSignInAndProjectFlow(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_FIRST_LAUNCH", "")
	oldInline := uiruntime.InlineDispatch.Swap(true)
	t.Cleanup(func() { uiruntime.InlineDispatch.Store(oldInline) })

	projDir := filepath.Join(t.TempDir(), "my-app")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	h := newFakeFirstLaunchHost(t)
	h.SetProjects([]projectmodel.Project{{Name: "my-app", Path: projDir}})
	h.agents = []agent.Availability{
		{ID: agentmeta.Codex, Name: "Codex", Enabled: true},
		{ID: agentmeta.Claude, Name: "Claude Code", Path: "/usr/local/bin/claude", Enabled: true},
		{ID: agentmeta.Pi, Name: "Pi"},
	}
	h.updates[agentmeta.Codex] = cliupdate.Info{Install: true, Command: "npm install -g @openai/codex@latest", Via: "npm"}
	h.updates[agentmeta.Claude] = cliupdate.Info{Path: "/usr/local/bin/claude", Version: "1.0.0"}

	var loginMu sync.Mutex
	codexSignedIn := false
	claudeSignedIn := false
	openedURL := ""

	h.loginFn = func(r login.Request) (login.State, error) {
		loginMu.Lock()
		defer loginMu.Unlock()
		switch r.Agent {
		case "codex":
			switch r.Action {
			case "check":
				return login.State{Agent: "codex", Identity: &login.Identity{LoggedIn: codexSignedIn, Email: "dev@example.com"}}, nil
			case "start":
				return login.State{
					Agent: "codex", SessionID: "s1", Method: "device", Phase: "waiting",
					Challenge: login.Challenge{URL: "https://auth.openai.com/device", UserCode: "ABCD-1234"},
				}, nil
			case "status":
				codexSignedIn = true
				return login.State{
					Agent: "codex", SessionID: "s1", Method: "device", Phase: "succeeded",
					Identity: &login.Identity{LoggedIn: true, Email: "dev@example.com"},
				}, nil
			}
		case "claude":
			switch r.Action {
			case "check":
				return login.State{Agent: "claude", Identity: &login.Identity{LoggedIn: claudeSignedIn}}, nil
			case "start":
				return login.State{
					Agent: "claude", SessionID: "c1", Method: "browser", Phase: "waiting",
					Challenge: login.Challenge{URL: "https://claude.ai/oauth/authorize"},
				}, nil
			case "submit":
				claudeSignedIn = true
				return login.State{
					Agent: "claude", SessionID: "c1", Method: "browser", Phase: "succeeded",
					Identity: &login.Identity{LoggedIn: true, Email: "claude@example.com"},
				}, nil
			}
		}
		return login.State{Agent: r.Agent}, nil
	}

	h.upgradeFn = func(id string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.agents[0].Path = "/usr/local/bin/codex"
		h.updates[id] = cliupdate.Info{Path: "/usr/local/bin/codex", Version: "0.99.0"}
	}

	app := NewChatAppWithController(h)
	doneCalled := false
	closedCalled := false
	fl := NewFirstLaunch(app, func() { doneCalled = true })
	fl.closeWindow = func() { closedCalled = true }
	fl.minOpening = 0
	fl.discoverProjects = func(int) []string { return nil }
	fl.openExternal = func(u string) { openedURL = u }

	view := ui.NewTester(fl.Render, float32(firstLaunchWidth), float32(firstLaunchHeight))
	fl.Begin()

	deadline := time.Now().Add(3 * time.Second)
	for fl.step == flOpening && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if fl.step != flAgents {
		t.Fatalf("step = %v, want flAgents", fl.step)
	}
	view.Frame()

	// Codex is not installed; Claude Code is installed but not signed in.
	for _, want := range []string{"Sign in to an agent", "Codex", "Not installed", "Install", "Claude Code", "Not signed in", "Sign in"} {
		if !view.HasText(want) {
			t.Fatalf("agents step missing %q; texts=%q", want, view.Texts())
		}
	}

	// Step A: Install Codex -> becomes installed & triggers sign-in check.
	fl.InstallAgent(agentmeta.Codex)
	view.Frame()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := fl.logins["codex"]
		if st != nil && st.State.Identity != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	view.Frame()
	if view.HasText("Not installed") {
		t.Fatalf("expected Codex to transition out of Not installed; texts=%q", view.Texts())
	}

	// Step B: Sign in to Codex -> shows device code inline.
	fl.StartSignIn(agentmeta.Codex)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st := fl.logins["codex"]; st != nil && st.State.UserCode == "ABCD-1234" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	view.Frame()
	if !view.HasText("ABCD-1234") || !view.HasText("Open authorization page") {
		t.Fatalf("inline Codex device login missing; texts=%q", view.Texts())
	}
	fl.openExternal(fl.logins["codex"].State.URL)
	if openedURL != "https://auth.openai.com/device" {
		t.Fatalf("openedURL = %q", openedURL)
	}

	// Poll status -> Codex signs in and collapses inline panel.
	fl.loginAction("codex", "status")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fl.loginExpanded == "" && fl.anyAgentSignedInOrReady() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	view.Frame()
	if !view.HasText("Signed in · dev@example.com") {
		t.Fatalf("expected Codex signed-in status; texts=%q", view.Texts())
	}

	// Step C: Advance to project step -> discovered project is preselected.
	fl.GoToProject()
	view.Frame()
	if fl.step != flProject || fl.selectedProject != projDir {
		t.Fatalf("project step = %v selected = %q, want %q", fl.step, fl.selectedProject, projDir)
	}
	if !view.HasText("Choose a project") || !view.HasText("my-app") {
		t.Fatalf("project view missing expected copy; texts=%q", view.Texts())
	}

	// Step D: Toggle mobile connection, continue to done and finish.
	fl.enablePhone = true
	fl.ContinueFromProject(true)
	view.Frame()
	if fl.step != flDone {
		t.Fatalf("step = %v, want flDone", fl.step)
	}
	if h.changedCwd != projDir {
		t.Fatalf("changedCwd = %q, want %q", h.changedCwd, projDir)
	}
	if h.phoneAction != "start" {
		t.Fatalf("phoneAction = %q, want start", h.phoneAction)
	}
	if !view.HasText("You are all set") || !view.HasText("Get started") {
		t.Fatalf("done view missing expected copy; texts=%q", view.Texts())
	}

	fl.Finish()
	if !doneCalled || !closedCalled {
		t.Fatalf("Finish did not complete callbacks: done=%v closed=%v", doneCalled, closedCalled)
	}
	if prefs.Load(firstLaunchDoneKey) != "1" {
		t.Fatal("firstLaunchDone was not persisted")
	}
}

func TestFirstLaunchRemoteFallbackWhenServiceDisconnected(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	oldInline := uiruntime.InlineDispatch.Swap(true)
	t.Cleanup(func() { uiruntime.InlineDispatch.Store(oldInline) })

	h := newFakeFirstLaunchHost(t)
	h.Remote = svcclient.NewClosedClient()
	app := NewChatAppWithController(h)
	fl := NewFirstLaunch(app, nil)
	fl.minOpening = 0

	// Directly enter failed state to avoid waiting the full 8s timeout in unit tests.
	fl.step = flFailed
	fl.failReason = tr("Could not connect to the Miya background service.")
	view := ui.NewTester(fl.Render, float32(firstLaunchWidth), float32(firstLaunchHeight))
	view.Frame()
	if !view.HasText("Background service did not start") || !view.HasText("Retry") || !view.HasText("Connect to a remote server") {
		t.Fatalf("failed view missing expected copy; texts=%q", view.Texts())
	}

	fl.OpenRemote()
	view.Frame()
	if fl.step != flRemote || !view.HasText("Connect to a remote workspace") {
		t.Fatalf("remote step not shown; texts=%q", view.Texts())
	}

	fl.remoteLink = "not-a-valid-link"
	fl.ConnectRemote()
	view.Frame()
	if fl.remoteErr == "" {
		t.Fatal("expected invalid remote link error")
	}

	fl.BackFromRemote()
	if fl.step != flFailed {
		t.Fatalf("BackFromRemote step = %v, want flFailed", fl.step)
	}
}

func TestFirstLaunchZeroAgentsAndClaudeBrowserSignIn(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	oldInline := uiruntime.InlineDispatch.Swap(true)
	t.Cleanup(func() { uiruntime.InlineDispatch.Store(oldInline) })

	h := newFakeFirstLaunchHost(t)
	h.agents = []agent.Availability{
		{ID: agentmeta.Codex, Name: "Codex", Enabled: true},
		{ID: agentmeta.Claude, Name: "Claude Code", Enabled: true},
	}
	h.updates[agentmeta.Codex] = cliupdate.Info{Install: true, Command: "npm install -g @openai/codex@latest", Via: "npm"}
	h.updates[agentmeta.Claude] = cliupdate.Info{Install: true, Command: "curl -fsSL https://claude.ai/install.sh | bash", Via: "self"}

	var submittedCode string
	h.loginFn = func(r login.Request) (login.State, error) {
		switch r.Action {
		case "check":
			return login.State{Agent: r.Agent, Identity: &login.Identity{LoggedIn: false}}, nil
		case "start":
			return login.State{
				Agent: r.Agent, SessionID: "cl-1", Method: "browser", Phase: "waiting",
				Challenge: login.Challenge{URL: "https://claude.ai/oauth/authorize"},
			}, nil
		case "submit":
			submittedCode = r.Code
			return login.State{
				Agent: r.Agent, SessionID: "cl-1", Method: "browser", Phase: "succeeded",
				Identity: &login.Identity{LoggedIn: true, Email: "claude@example.com"},
			}, nil
		}
		return login.State{Agent: r.Agent}, nil
	}

	app := NewChatAppWithController(h)
	fl := NewFirstLaunch(app, nil)
	fl.minOpening = 0
	fl.discoverProjects = func(int) []string { return nil }
	fl.step = flAgents

	view := ui.NewTester(fl.Render, float32(firstLaunchWidth), float32(firstLaunchHeight))
	view.Frame()
	for _, want := range []string{"Install an agent to get started", "Skip for now", "Codex", "Claude Code"} {
		if !view.HasText(want) {
			t.Fatalf("empty agents step missing %q; texts=%q", want, view.Texts())
		}
	}

	// Simulate Claude Code now installed, then complete browser code sign-in.
	h.mu.Lock()
	h.agents[1].Path = "/usr/local/bin/claude"
	h.updates[agentmeta.Claude] = cliupdate.Info{Path: "/usr/local/bin/claude", Version: "1.0.0"}
	h.mu.Unlock()

	fl.StartSignIn(agentmeta.Claude)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st := fl.logins["claude"]; st != nil && st.State.URL != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	view.Frame()
	if !view.HasText("Open authorization page") || !view.HasText("Submit code") {
		t.Fatalf("Claude inline browser login missing; texts=%q", view.Texts())
	}

	fl.logins["claude"].Draft = "authcode#state123"
	fl.loginAction("claude", "submit")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fl.loginExpanded == "" && fl.anyAgentSignedInOrReady() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	view.Frame()
	if submittedCode != "authcode#state123" {
		t.Fatalf("submittedCode = %q, want authcode#state123", submittedCode)
	}
	if !view.HasText("Signed in · claude@example.com") {
		t.Fatalf("expected Claude signed-in status; texts=%q", view.Texts())
	}
}

var _ = context.Background

func TestFirstLaunchAgentCodeKeepsProjectLocal(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	h := newFakeFirstLaunchHost(t)
	app := NewChatAppWithController(h)
	fl := NewFirstLaunch(app, nil)
	fl.discoveredProjects = []projectCandidate{{Name: "Test", Path: t.TempDir()}}
	fl.OpenRemote()
	view := ui.NewTester(fl.Render, float32(firstLaunchWidth), float32(firstLaunchHeight))
	defer view.Close()
	view.Advance(time.Second)
	agent, _ := shareCodes()
	if err := view.Click(tr("Connection code")); err != nil {
		t.Fatal(err)
	}
	view.Type(agent)
	view.Advance(time.Second)
	if err := view.Click(tr("Pair computer")); err != nil {
		t.Fatal(err, view.Texts())
	}
	view.Advance(time.Second)
	saved, err := workspaces.Load()
	if fl.step != flProject || fl.finished || fl.remoteBusy || fl.remoteErr != "" || err != nil || len(saved.Items) != 2 || saved.Active != workspaces.Local || saved.Items[1].Link != agent {
		t.Fatalf("agent grant did not advance into local project choice: step %d, %v, %q", fl.step, err, fl.remoteErr)
	}
	fl.Cleanup()
}

func TestFirstLaunchSnapshots(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	for _, appearance := range []string{"light", "dark"} {
		h := newFakeFirstLaunchHost(t)
		h.agents = []agent.Availability{
			{ID: agentmeta.Codex, Name: "Codex", Enabled: true},
			{ID: agentmeta.Claude, Name: "Claude Code", Path: "/usr/local/bin/claude", Enabled: true},
			{ID: agentmeta.Pi, Name: "Pi"},
		}
		h.updates[agentmeta.Codex] = cliupdate.Info{Install: true, Via: "npm", Command: "npm install -g @openai/codex@latest"}
		app := NewChatAppWithController(h)
		app.Appearance = appearance
		fl := NewFirstLaunch(app, nil)
		fl.failReason = tr("Could not connect to the Miya background service.")
		fl.discoveredProjects = []projectCandidate{{"Miya", "~/Projects/Miya"}, {"Mobile", "~/Projects/Mobile"}}
		fl.selectedProject = fl.discoveredProjects[0].Path
		view := ui.NewTester(fl.Render, firstLaunchWidth, firstLaunchHeight)
		for step, name := range []string{flOpening: "opening", flFailed: "failed", flAgents: "agents", flRemote: "remote", flProject: "project", flDone: "done"} {
			fl.step = firstLaunchStep(step)
			app.Refresh()
			view.Frame()
			view.Advance(time.Second)
			path := filepath.Join(dir, "first-launch-"+name+"-"+appearance+".png")
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, view.Image())
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
		view.Close()
	}
}

func TestFirstLaunchProjectKeyboardSelection(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	h := newFakeFirstLaunchHost(t)
	fl := NewFirstLaunch(NewChatAppWithController(h), nil)
	fl.step = flProject
	fl.discoveredProjects = []projectCandidate{{"First", "/projects/first"}, {"Second", "/projects/second"}}
	fl.selectedProject = fl.discoveredProjects[0].Path
	tt := ui.NewTester(fl.Render, firstLaunchWidth, firstLaunchHeight)
	defer tt.Close()
	tt.Frame()
	if err := tt.Focus("First"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if fl.selectedProject != "/projects/second" || !tt.Checked("Second") || tt.Checked("First") {
		t.Fatalf("project selection failed: %q", fl.selectedProject)
	}
}
