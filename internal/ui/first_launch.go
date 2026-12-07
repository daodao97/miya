package desktopui

import (
	"context"
	"github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"miya/internal/agent"
	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/login"
	threadlist "miya/internal/chat/history"
	phoneserver "miya/internal/phone/server"
	"miya/internal/prefs"
	"miya/internal/service/workspaces"
	"miya/internal/textutil"
	"miya/internal/uiruntime"
)

const (
	firstLaunchDoneKey    = "firstLaunchDone"
	firstLaunchCheckedKey = "firstLaunchChecked"
)

type firstLaunchStep uint8

const (
	flOpening firstLaunchStep = iota
	flFailed
	flAgents
	flRemote
	flProject
	flDone
)

type projectCandidate struct {
	Name string
	Path string
}

// FirstLaunchDue reports whether this computer has never finished Miya's
// first-launch onboarding. Call it before starting the background service so
// that the initial default workspace is not mistaken for an earlier setup.
func FirstLaunchDue() bool {
	switch strings.TrimSpace(os.Getenv("MIYA_FIRST_LAUNCH")) {
	case "1":
		return true
	case "0":
		return false
	}
	markEarlierSetup()
	return prefs.Load(firstLaunchDoneKey) != "1"
}

// markEarlierSetup records firstLaunchDone once for computers that already
// used Miya before first-launch onboarding existed, so existing users are
// never interrupted on upgrade.
func markEarlierSetup() {
	if prefs.Load(firstLaunchCheckedKey) == "1" {
		return
	}
	prefs.Save(firstLaunchCheckedKey, "1")
	if hasEarlierSetup() {
		prefs.Save(firstLaunchDoneKey, "1")
	}
}

func hasEarlierSetup() bool {
	if prefs.Load("last-workspace") != "" {
		return true
	}
	if fileExists(threadlist.CachePath()) {
		return true
	}
	if fileExists(workspaces.RemoteServerPath()) {
		return true
	}
	if phoneserver.LoadEnabled() {
		return true
	}
	return false
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// FirstLaunch coordinates the desktop first-launch wizard: verifying the
// background service, detecting installed agents and sign-in status, guiding
// install/sign-in or remote workspace connection, picking a first project,
// and handing off to the main window.
type FirstLaunch struct {
	viewContext atomic.Pointer[ui.Context]
	app         *App
	step        firstLaunchStep
	failReason  string
	started     bool
	finished    bool
	closed      bool
	window      *mygo.Window
	onDone      func()
	closeWindow func()

	minOpening time.Duration

	// Agent sign-in & install tracking.
	logins         map[string]*AccountLoginUI
	loginChecked   map[string]bool
	loginExpanded  string
	loginCall      func(login.Request) (login.State, error)
	loginDone      chan struct{}
	installing     map[string]bool
	showMoreAgents bool

	// Remote workspace connection form.
	remoteName   string
	remoteLink   string
	remoteBusy   bool
	remoteErr    string
	remoteCancel context.CancelFunc
	remoteGen    uint64

	// First project & optional mobile pairing.
	discoveredProjects []projectCandidate
	selectedProject    string
	projectErr         string
	enablePhone        bool

	// Overridable hooks for tests.
	browseProject    func()
	discoverProjects func(int) []string
	openExternal     func(string)
}

func NewFirstLaunch(app *App, onDone func()) *FirstLaunch {
	fl := &FirstLaunch{
		app:              app,
		step:             flOpening,
		onDone:           onDone,
		minOpening:       650 * time.Millisecond,
		logins:           map[string]*AccountLoginUI{},
		loginChecked:     map[string]bool{},
		installing:       map[string]bool{},
		discoverProjects: environment.DiscoverProjects,
		openExternal: func(url string) {
			go mygo.Shell.OpenExternal(url)
		},
	}
	fl.initLogins()
	return fl
}

func (fl *FirstLaunch) initLogins() {
	fl.stopLogins()
	fl.loginDone = make(chan struct{})
	fl.loginCall = fl.app.C.AccountLoginTarget()
	fl.logins = make(map[string]*AccountLoginUI)
	for _, provider := range agentmeta.SignIn() {
		fl.logins[provider.UsageID] = &AccountLoginUI{}
	}
}

func (fl *FirstLaunch) stopLogins() {
	if fl.loginDone != nil {
		close(fl.loginDone)
		fl.loginDone = nil
	}
	for usageID, state := range fl.logins {
		if state.timer != nil {
			state.timer.Stop()
		}
		state.Draft = ""
		if state.State.Active() && fl.loginCall != nil {
			go cancelLogin(fl.loginCall, usageID, state.State.SessionID)
		}
	}
	fl.logins = nil
}

// Begin starts the opening probe: checks local background service connectivity,
// triggers CLI discovery and sign-in checks, and scans existing projects.
func (fl *FirstLaunch) Begin() {
	if fl.closed {
		return
	}
	fl.started = true
	fl.step = flOpening
	fl.failReason = ""
	fl.invalidate()
	began := time.Now()

	go func() {
		// Wait briefly for the local background service if it is still connecting.
		if !fl.waitForLocalService(8 * time.Second) {
			fl.waitOpening(began)
			fl.app.C.Dispatch(func() {
				if fl.closed {
					return
				}
				fl.failReason = tr("Could not connect to the Miya background service.")
				fl.step = flFailed
				fl.invalidate()
			})
			return
		}

		// Trigger agent CLI discovery and update/install plan check.
		fl.app.C.Dispatch(func() {
			if fl.closed {
				return
			}
			fl.initLogins()
			fl.app.C.RecheckAgents()
		})
		fl.waitForAgentProbe(3500 * time.Millisecond)

		// Start sign-in status checks in parallel for installed sign-in agents.
		fl.app.C.Dispatch(func() {
			if fl.closed {
				return
			}
			fl.checkInstalledSignIns()
		})
		fl.waitForSignInChecks(2200 * time.Millisecond)

		// Discover existing project directories from Codex and Claude Code.
		candidates := fl.collectProjects()

		fl.waitOpening(began)
		fl.app.C.Dispatch(func() {
			if fl.closed || fl.step != flOpening {
				return
			}
			fl.discoveredProjects = candidates
			if fl.selectedProject == "" && len(candidates) > 0 {
				fl.selectedProject = candidates[0].Path
			}
			fl.step = flAgents
			fl.invalidate()
		})
	}()
}

func (fl *FirstLaunch) waitOpening(began time.Time) {
	if fl.minOpening <= 0 {
		return
	}
	if left := fl.minOpening - time.Since(began); left > 0 {
		time.Sleep(left)
	}
}

func (fl *FirstLaunch) waitForLocalService(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if fl.closed {
			return false
		}
		ready := make(chan bool, 1)
		fl.app.C.Dispatch(func() {
			cl := fl.app.C.State().Remote
			// Standalone mode (Windows / MIYA_SERVICE=0) has cl == nil and is immediately ready.
			ready <- cl == nil || cl.Connected()
		})
		if <-ready {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (fl *FirstLaunch) waitForAgentProbe(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for {
		if fl.closed {
			return
		}
		done := make(chan bool, 1)
		fl.app.C.Dispatch(func() {
			updates := fl.app.C.AgentUpdates()
			if len(updates) == 0 {
				done <- false
				return
			}
			for _, id := range []string{agentmeta.Codex, agentmeta.Claude} {
				info, ok := updates[id]
				if !ok || info.Checking {
					done <- false
					return
				}
			}
			done <- true
		})
		if <-done || time.Now().After(deadline) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (fl *FirstLaunch) waitForSignInChecks(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for {
		if fl.closed {
			return
		}
		done := make(chan bool, 1)
		fl.app.C.Dispatch(func() {
			for _, st := range fl.logins {
				if st.Busy {
					done <- false
					return
				}
			}
			done <- true
		})
		if <-done || time.Now().After(deadline) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (fl *FirstLaunch) collectProjects() []projectCandidate {
	home, _ := os.UserHomeDir()
	home = filepath.Clean(home)
	seen := map[string]bool{}
	var out []projectCandidate

	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		path = filepath.Clean(path)
		if path == "/" || path == "." || (home != "" && path == home) || seen[path] {
			return
		}
		st, err := os.Stat(path)
		if err != nil || !st.IsDir() {
			return
		}
		seen[path] = true
		out = append(out, projectCandidate{Name: filepath.Base(path), Path: path})
	}

	existing := make(chan []string, 1)
	fl.app.C.Dispatch(func() {
		var paths []string
		for _, p := range fl.app.C.State().Projects() {
			paths = append(paths, p.Path)
		}
		existing <- paths
	})
	for _, p := range <-existing {
		add(p)
		if len(out) >= 5 {
			return out
		}
	}
	if fl.discoverProjects != nil {
		for _, p := range fl.discoverProjects(6) {
			add(p)
			if len(out) >= 5 {
				return out
			}
		}
	}
	return out
}

func (fl *FirstLaunch) checkInstalledSignIns() {
	agents := fl.app.C.Agents()
	installed := map[string]bool{}
	for _, a := range agents {
		if a.Installed() {
			installed[a.ID] = true
		}
	}
	for _, provider := range agentmeta.SignIn() {
		if !installed[provider.ID] {
			continue
		}
		fl.loginChecked[provider.UsageID] = true
		fl.loginAction(provider.UsageID, "check")
	}
}

// RecheckAgents re-probes CLI availability and sign-in status for installed agents.
func (fl *FirstLaunch) RecheckAgents() {
	fl.app.C.RecheckAgents()
	fl.checkInstalledSignIns()
	fl.invalidate()
}

// InstallAgent starts installing the given agent CLI in the background.
func (fl *FirstLaunch) InstallAgent(id string) {
	if fl.installing == nil {
		fl.installing = map[string]bool{}
	}
	fl.installing[id] = true
	fl.app.C.UpgradeAgent(id)
	fl.invalidate()
}

// syncAgentTransitions detects completed background CLI installs and automatically
// enables the agent and checks its sign-in status so the user can sign in right away.
func (fl *FirstLaunch) syncAgentTransitions() {
	if len(fl.installing) == 0 {
		return
	}
	updates := fl.app.C.AgentUpdates()
	byID := map[string]agent.Availability{}
	for _, a := range fl.app.C.Agents() {
		byID[a.ID] = a
	}
	for id := range fl.installing {
		info := updates[id]
		if info.Updating || info.Checking {
			continue
		}
		delete(fl.installing, id)
		a := byID[id]
		if !a.Installed() {
			continue
		}
		if !a.Enabled {
			fl.app.C.SetAgentEnabled(id, true)
		}
		d := agentmeta.For(id)
		if d.LoginMethod != "" {
			fl.loginChecked[d.UsageID] = true
			fl.loginAction(d.UsageID, "check")
		}
	}
}

// StartSignIn opens the inline sign-in panel for agent id and begins the
// native CLI authorization flow immediately.
func (fl *FirstLaunch) StartSignIn(id string) {
	d := agentmeta.For(id)
	if d.LoginMethod == "" {
		return
	}
	fl.loginExpanded = id
	st := fl.logins[d.UsageID]
	if st == nil {
		st = &AccountLoginUI{}
		fl.logins[d.UsageID] = st
	}
	if !st.State.Active() && !st.Busy {
		fl.loginAction(d.UsageID, "start")
	}
	fl.invalidate()
}

// CloseSignIn cancels any in-flight sign-in for agent id and collapses its panel.
func (fl *FirstLaunch) CloseSignIn(id string) {
	d := agentmeta.For(id)
	if st := fl.logins[d.UsageID]; st != nil && st.State.Active() {
		fl.loginAction(d.UsageID, "cancel")
	}
	if fl.loginExpanded == id {
		fl.loginExpanded = ""
	}
	fl.invalidate()
}

func (fl *FirstLaunch) loginAction(usageID, action string) {
	state := fl.logins[usageID]
	if state == nil || state.Busy {
		return
	}
	if state.timer != nil {
		state.timer.Stop()
	}
	provider := agentmeta.UsageFor(usageID)
	req := login.Request{
		Agent:     usageID,
		Action:    action,
		SessionID: state.State.SessionID,
		Method:    provider.LoginMethod,
	}
	if action == "submit" {
		req.Code, state.Draft = strings.TrimSpace(state.Draft), ""
	}
	state.Busy, state.Error = true, ""
	call := fl.app.C.AccountLoginTarget()
	fl.loginCall = call
	done := fl.loginDone
	go func() {
		result, err := call(req)
		select {
		case <-done:
			if result.Active() {
				cancelLogin(call, usageID, result.SessionID)
			}
			return
		default:
		}
		fl.app.C.Dispatch(func() {
			if fl.closed || fl.logins[usageID] != state {
				if result.Active() {
					go cancelLogin(call, usageID, result.SessionID)
				}
				return
			}
			state.Busy = false
			if err != nil {
				state.Error = err.Error()
				if action == "cancel" {
					state.State.Phase, state.State.Challenge, state.Draft = "cancelled", login.Challenge{}, ""
				}
				if !state.State.ExpiresAt.IsZero() && time.Now().After(state.State.ExpiresAt) {
					state.State.Phase, state.State.Challenge = "failed", login.Challenge{}
					state.State.Error = "Sign-in expired. Generate a new link."
				}
			} else {
				completed := state.State.Phase != "succeeded" && result.Phase == "succeeded"
				if result.Identity == nil {
					result.Identity = state.State.Identity
				}
				state.State = result
				if !result.Active() {
					state.Draft = ""
				}
				if completed {
					if fl.loginExpanded == provider.ID {
						fl.loginExpanded = ""
					}
					fl.app.C.RefreshAccount()
				}
			}
			if state.State.Active() {
				state.timer = time.AfterFunc(2*time.Second, func() {
					fl.app.C.Dispatch(func() {
						if !fl.closed && fl.logins[usageID] == state {
							fl.loginAction(usageID, "status")
						}
					})
				})
			}
			fl.invalidate()
		})
	}()
}

// visibleAgents returns the agents shown in Step 2: always Codex and Claude Code,
// plus any installed opt-in agents (or all agents when showMoreAgents is toggled).
func (fl *FirstLaunch) visibleAgents() (shown []agent.Availability, hiddenCount int) {
	for _, a := range fl.app.C.Agents() {
		d := agentmeta.For(a.ID)
		if !d.OptIn || a.Installed() || fl.showMoreAgents {
			shown = append(shown, a)
		} else {
			hiddenCount++
		}
	}
	return shown, hiddenCount
}

func (fl *FirstLaunch) anyAgentInstalledOrInstalling() bool {
	updates := fl.app.C.AgentUpdates()
	for _, a := range fl.app.C.Agents() {
		if a.Installed() || updates[a.ID].Updating || fl.installing[a.ID] {
			return true
		}
	}
	return false
}

func (fl *FirstLaunch) anyAgentSignedInOrReady() bool {
	for _, a := range fl.app.C.Agents() {
		if !a.Installed() {
			continue
		}
		d := agentmeta.For(a.ID)
		if d.LoginMethod == "" {
			return true
		}
		if st := fl.logins[d.UsageID]; st != nil && st.State.Identity != nil && st.State.Identity.LoggedIn {
			return true
		}
	}
	return false
}

func (fl *FirstLaunch) OpenRemote() {
	fl.remoteErr = ""
	fl.step = flRemote
	fl.invalidate()
}

func (fl *FirstLaunch) BackFromRemote() {
	fl.cancelRemote()
	fl.remoteErr = ""
	if cl := fl.app.C.State().Remote; cl != nil && !cl.Connected() {
		fl.step = flFailed
	} else {
		fl.step = flAgents
	}
	fl.invalidate()
}

func (fl *FirstLaunch) cancelRemote() {
	fl.remoteGen++
	if fl.remoteCancel != nil {
		fl.remoteCancel()
		fl.remoteCancel = nil
	}
	fl.remoteBusy = false
}

// ConnectRemote validates and connects to a remote Miya workspace, then
// completes onboarding directly into that workspace.
func (fl *FirstLaunch) ConnectRemote() {
	if fl.remoteBusy {
		return
	}
	link := strings.TrimSpace(fl.remoteLink)
	if link == "" {
		fl.remoteErr = tr("Paste a connection code.")
		return
	}
	if _, err := workspaces.IDFromLink(link); err != nil {
		fl.remoteErr = err.Error()
		return
	}
	hub := fl.app.EnsureDesktopWorkspaces()
	item := workspaces.Workspace{Name: strings.TrimSpace(fl.remoteName), Link: link}
	fl.cancelRemote()
	fl.remoteBusy = true
	fl.remoteErr = ""
	ctx, cancel := context.WithCancel(fl.app.C.State().Ctx)
	fl.remoteCancel = cancel
	gen := fl.remoteGen
	fl.invalidate()

	go func() {
		cl, state, err := hub.Connect(ctx, item)
		fl.app.C.Dispatch(func() {
			if fl.closed || gen != fl.remoteGen {
				if cl != nil {
					cl.Close()
				}
				return
			}
			fl.remoteBusy = false
			if fl.remoteCancel != nil {
				fl.remoteCancel()
				fl.remoteCancel = nil
			}
			if err != nil {
				if cl != nil {
					cl.Close()
				}
				fl.remoteErr = err.Error()
				fl.invalidate()
				return
			}
			hub.finishConnection(hub.generation, item, cl, state, nil)
			if hub.Err != "" {
				fl.remoteErr = hub.Err
				fl.invalidate()
				return
			}
			fl.Finish()
		})
	}()
}

// GoToProject advances from agent setup to project selection.
func (fl *FirstLaunch) GoToProject() {
	fl.projectErr = ""
	if len(fl.discoveredProjects) == 0 {
		go func() {
			candidates := fl.collectProjects()
			fl.app.C.Dispatch(func() {
				if fl.closed {
					return
				}
				fl.discoveredProjects = candidates
				if fl.selectedProject == "" && len(candidates) > 0 {
					fl.selectedProject = candidates[0].Path
				}
				fl.invalidate()
			})
		}()
	}
	fl.step = flProject
	fl.invalidate()
}

func (fl *FirstLaunch) BackToAgents() {
	fl.projectErr = ""
	fl.step = flAgents
	fl.invalidate()
}

func (fl *FirstLaunch) BrowseProjectFolder() {
	if fl.browseProject != nil {
		fl.browseProject()
		return
	}
	start := fl.selectedProject
	if start == "" {
		start, _ = os.UserHomeDir()
	}
	parent := fl.window
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            parent,
			Title:             tr("Select project directory"),
			DefaultPath:       start,
			ButtonLabel:       tr("Choose"),
			Directory:         true,
			CreateDirectories: true,
		})
		fl.app.C.Dispatch(func() {
			if fl.closed {
				return
			}
			if err != nil {
				fl.projectErr = err.Error()
				fl.invalidate()
				return
			}
			if len(paths) > 0 {
				fl.SelectProjectPath(paths[0])
			}
		})
	}()
}

func (fl *FirstLaunch) SelectProjectPath(path string) {
	path = filepath.Clean(strings.TrimSpace(path))
	if path == "" {
		return
	}
	fl.projectErr = ""
	fl.selectedProject = path
	found := false
	for _, p := range fl.discoveredProjects {
		if p.Path == path {
			found = true
			break
		}
	}
	if !found {
		fl.discoveredProjects = append([]projectCandidate{{Name: filepath.Base(path), Path: path}}, fl.discoveredProjects...)
	}
	fl.invalidate()
}

// ContinueFromProject applies the chosen project and optional mobile toggle,
// then moves to the final ready screen.
func (fl *FirstLaunch) ContinueFromProject(applyProject bool) {
	fl.projectErr = ""
	if applyProject && fl.selectedProject != "" {
		if err := fl.app.C.ChangeWorkspace(fl.selectedProject); err != nil {
			fl.projectErr = err.Error()
			fl.invalidate()
			return
		}
		cwd := fl.app.C.State().Cwd
		fl.app.Workspace = cwd
		fl.app.ProjectPath = cwd
		fl.app.ProjectName = filepath.Base(cwd)
		fl.app.ExpandedProject = cwd
	}
	if fl.enablePhone {
		if _, act, ok := fl.app.C.PhoneControls(); ok && act != nil {
			act("start")
		}
	}
	fl.step = flDone
	fl.invalidate()
}

// Finish persists firstLaunchDone, cleans up onboarding resources, closes the
// onboarding window, and opens the main window.
func (fl *FirstLaunch) Finish() {
	if fl.finished {
		return
	}
	fl.finished = true
	fl.closed = true
	fl.cancelRemote()
	fl.stopLogins()
	prefs.Save(firstLaunchDoneKey, "1")
	if fl.onDone != nil {
		fl.onDone()
	}
	if fl.closeWindow != nil {
		fl.closeWindow()
	}
}

// Cleanup stops background onboarding tasks if the window is closed early.
func (fl *FirstLaunch) Cleanup() {
	if fl.closed {
		return
	}
	fl.closed = true
	fl.cancelRemote()
	fl.stopLogins()
}

func (fl *FirstLaunch) readySummary() string {
	var ready []string
	for _, a := range fl.app.C.Agents() {
		if a.Installed() {
			ready = append(ready, a.Name)
		}
	}
	project := ""
	if fl.selectedProject != "" {
		project = filepath.Base(fl.selectedProject)
	}
	switch {
	case len(ready) > 0 && project != "":
		return strings.Join(ready, ", ") + " · " + project
	case len(ready) > 0:
		return strings.Join(ready, ", ")
	case project != "":
		return project
	default:
		return tr("You can install agents, sign in, or add projects anytime in Settings.")
	}
}

func (fl *FirstLaunch) activeInstallName() string {
	updates := fl.app.C.AgentUpdates()
	for _, d := range agentmeta.All() {
		if updates[d.ID].Updating || fl.installing[d.ID] {
			return d.Name
		}
	}
	return ""
}

func (fl *FirstLaunch) invalidate() {
	if ctx := fl.viewContext.Load(); ctx != nil {
		ctx.Post(fl.app.Bump)
	}
	if fl.window != nil && !fl.window.IsDestroyed() {
		fl.window.Invalidate()
	}
	uiruntime.Invalidate()
}

func (fl *FirstLaunch) isWindowsLocal() bool {
	env := fl.app.C.AgentEnvironment()
	return env.Platform == "windows" || (env.Platform == "" && runtime.GOOS == "windows")
}

func (fl *FirstLaunch) phoneOptionVisible() bool {
	_, _, ok := fl.app.C.PhoneControls()
	return ok
}

func (fl *FirstLaunch) shortenPath(p string) string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" && strings.HasPrefix(p, home) {
		rel := strings.TrimPrefix(p, home)
		if rel == "" {
			return "~"
		}
		if strings.HasPrefix(rel, string(filepath.Separator)) {
			return "~" + rel
		}
	}
	return textutil.FirstNonEmpty(p, "~")
}
