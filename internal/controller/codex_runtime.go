package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"miya/internal/agent/account"
	"miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	codexagent "miya/internal/agent/codex"
	codex "miya/internal/agent/codex/native"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/appdir"
	"miya/internal/appmodel"
	threadlist "miya/internal/chat/history"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	dg "miya/internal/delegation"
	mcpconfig "miya/internal/mcp/config"
	"miya/internal/uiruntime"
)

// CodexRuntime tracks connection, generation, model catalog, launch state, and
// busy/stale state for a single Codex profile.
type CodexRuntime struct {
	ProfileID   string
	Client      *codex.Client
	Connecting  bool
	Generation  uint64
	Cancel      context.CancelFunc
	connectDone chan struct{}
	Models      []codex.Model
	ModelsKnown bool
	Model       string
	Effort      string
	Ready       bool
	Status      string
	Applied     string
	Stale       bool
	QuotaLimits account.Limits
}

// CodexRuntimeManager manages per-profile Codex runtimes without sharing a
// single client or cross-contaminating connection generations.
type CodexRuntimeManager struct {
	mu       sync.RWMutex
	runtimes map[string]*CodexRuntime
	wg       sync.WaitGroup
}

func NewCodexRuntimeManager() *CodexRuntimeManager {
	return &CodexRuntimeManager{
		runtimes: make(map[string]*CodexRuntime),
	}
}

func (m *CodexRuntimeManager) ensureLocked(profileID string) *CodexRuntime {
	id := profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	if m.runtimes == nil {
		m.runtimes = make(map[string]*CodexRuntime)
	}
	rt, ok := m.runtimes[id]
	if !ok {
		rt = &CodexRuntime{ProfileID: id}
		m.runtimes[id] = rt
	}
	return rt
}

func (m *CodexRuntimeManager) Ensure(profileID string) *CodexRuntime {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ensureLocked(profileID)
}

func (m *CodexRuntimeManager) Get(profileID string) (*CodexRuntime, bool) {
	id := profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	m.mu.RLock()
	defer m.mu.RUnlock()
	rt, ok := m.runtimes[id]
	return rt, ok
}

func (m *CodexRuntimeManager) All() []*CodexRuntime {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*CodexRuntime, 0, len(m.runtimes))
	for _, rt := range m.runtimes {
		out = append(out, rt)
	}
	return out
}

func (m *CodexRuntimeManager) NextGeneration(profileID string, client *codex.Client, cancel context.CancelFunc) uint64 {
	m.mu.Lock()
	rt := m.ensureLocked(profileID)
	prevCancel := rt.Cancel
	if rt.connectDone != nil {
		close(rt.connectDone)
	}
	rt.Generation++
	rt.Client = client
	rt.Cancel = cancel
	rt.Connecting = true
	rt.connectDone = make(chan struct{})
	gen := rt.Generation
	m.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	return gen
}

func (m *CodexRuntimeManager) isConnectingOrReady(profileID string) bool {
	id := profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	m.mu.RLock()
	defer m.mu.RUnlock()
	rt, ok := m.runtimes[id]
	return ok && (rt.Connecting || rt.Ready)
}

func (m *CodexRuntimeManager) beginConnect(profileID string, cancel context.CancelFunc, applied, status string) uint64 {
	m.mu.Lock()
	rt := m.ensureLocked(profileID)
	prevCancel := rt.Cancel
	if rt.connectDone != nil {
		close(rt.connectDone)
	}
	rt.Generation++
	rt.Client = nil
	rt.Cancel = cancel
	rt.Connecting = true
	rt.connectDone = make(chan struct{})
	rt.Applied = applied
	rt.Stale = false
	rt.Status = status
	gen := rt.Generation
	m.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	return gen
}

func (m *CodexRuntimeManager) failConnect(profileID, status string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rt := m.ensureLocked(profileID)
	rt.Ready = false
	rt.Status = status
	rt.Connecting = false
	if rt.connectDone != nil {
		close(rt.connectDone)
		rt.connectDone = nil
	}
}

func (m *CodexRuntimeManager) failGeneration(profileID string, gen uint64, status string) bool {
	id := profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	m.mu.Lock()
	defer m.mu.Unlock()
	rt, ok := m.runtimes[id]
	if !ok || rt.ProfileID != id || rt.Generation != gen {
		return false
	}
	rt.Ready = false
	rt.Status = status
	rt.Connecting = false
	if rt.connectDone != nil {
		close(rt.connectDone)
		rt.connectDone = nil
	}
	return true
}

func (m *CodexRuntimeManager) completeConnect(profileID string, gen uint64, client *codex.Client, status string) bool {
	id := profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	m.mu.Lock()
	defer m.mu.Unlock()
	rt, ok := m.runtimes[id]
	if !ok || rt.ProfileID != id || rt.Generation != gen {
		return false
	}
	rt.Client = client
	rt.Ready = true
	rt.Status = status
	rt.QuotaLimits = account.Limits{}
	rt.Connecting = false
	if rt.connectDone != nil {
		close(rt.connectDone)
		rt.connectDone = nil
	}
	return true
}

func (m *CodexRuntimeManager) disconnectCallback(profileID string, client *codex.Client, gen uint64, status string) bool {
	id := profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	m.mu.Lock()
	defer m.mu.Unlock()
	rt, ok := m.runtimes[id]
	if !ok || rt.ProfileID != id || rt.Client != client || rt.Generation != gen {
		return false
	}
	rt.Ready = false
	rt.Connecting = false
	if rt.connectDone != nil {
		close(rt.connectDone)
		rt.connectDone = nil
	}
	if status != "" {
		rt.Status = status
	}
	return true
}

func (m *CodexRuntimeManager) resetProfile(profileID string) (context.CancelFunc, *codex.Client) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rt := m.ensureLocked(profileID)
	cancel := rt.Cancel
	client := rt.Client
	rt.Cancel = nil
	rt.Client = nil
	rt.Generation++
	rt.Connecting = false
	if rt.connectDone != nil {
		close(rt.connectDone)
		rt.connectDone = nil
	}
	rt.Ready = false
	return cancel, client
}

func (m *CodexRuntimeManager) resetAll() ([]context.CancelFunc, []*codex.Client) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var cancels []context.CancelFunc
	var clients []*codex.Client
	for _, rt := range m.runtimes {
		rt.Generation++
		if rt.Cancel != nil {
			cancels = append(cancels, rt.Cancel)
			rt.Cancel = nil
		}
		if rt.Client != nil {
			clients = append(clients, rt.Client)
			rt.Client = nil
		}
		rt.Connecting = false
		if rt.connectDone != nil {
			close(rt.connectDone)
			rt.connectDone = nil
		}
		rt.Ready = false
	}
	return cancels, clients
}

func (m *CodexRuntimeManager) providerCheckInfo(profileID string) (active bool, applied string) {
	id := profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	m.mu.RLock()
	defer m.mu.RUnlock()
	rt, ok := m.runtimes[id]
	if !ok {
		return false, ""
	}
	return rt.Client != nil || rt.Connecting, rt.Applied
}

func (m *CodexRuntimeManager) isStale(profileID string) bool {
	id := profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	m.mu.RLock()
	defer m.mu.RUnlock()
	rt, ok := m.runtimes[id]
	return ok && rt.Stale
}

func (m *CodexRuntimeManager) setModels(profileID string, models []codex.Model, selected string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rt := m.ensureLocked(profileID)
	rt.Models = append([]codex.Model(nil), models...)
	rt.ModelsKnown = true
	if rt.Model == "" {
		rt.Model = selected
	}
}

func (m *CodexRuntimeManager) FinishConnect(profileID string) {
	id := profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if rt, ok := m.runtimes[id]; ok {
		rt.Connecting = false
		if rt.connectDone != nil {
			close(rt.connectDone)
			rt.connectDone = nil
		}
	}
}

func (m *CodexRuntimeManager) ConnectWaitChannel(profileID string) <-chan struct{} {
	id := profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	m.mu.RLock()
	defer m.mu.RUnlock()
	if rt, ok := m.runtimes[id]; ok && rt.Connecting {
		return rt.connectDone
	}
	return nil
}

func (m *CodexRuntimeManager) AcceptCallback(profileID string, client *codex.Client, gen uint64) bool {
	id := profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	m.mu.RLock()
	defer m.mu.RUnlock()
	rt, ok := m.runtimes[id]
	if !ok {
		return false
	}
	return rt.ProfileID == id && rt.Client == client && rt.Generation == gen
}

func (m *CodexRuntimeManager) AcceptGeneration(profileID string, gen uint64) bool {
	id := profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	m.mu.RLock()
	defer m.mu.RUnlock()
	rt, ok := m.runtimes[id]
	if !ok {
		return false
	}
	return rt.ProfileID == id && rt.Generation == gen
}

func (m *CodexRuntimeManager) MarkStale(profileID string, stale bool) {
	rt := m.Ensure(profileID)
	m.mu.Lock()
	defer m.mu.Unlock()
	rt.Stale = stale
}

func (m *CodexRuntimeManager) SetReady(profileID string, ready bool, applied string) {
	rt := m.Ensure(profileID)
	m.mu.Lock()
	defer m.mu.Unlock()
	rt.Ready = ready
	rt.Connecting = false
	if rt.connectDone != nil {
		close(rt.connectDone)
		rt.connectDone = nil
	}
	if ready {
		rt.Stale = false
		if applied != "" {
			rt.Applied = applied
		}
	}
}

func (m *CodexRuntimeManager) CloseAll() {
	type runtimeHandle struct {
		cancel context.CancelFunc
		client *codex.Client
	}
	m.mu.Lock()
	handles := make([]runtimeHandle, 0, len(m.runtimes))
	for _, rt := range m.runtimes {
		rt.Generation++
		rt.Connecting = false
		rt.Ready = false
		if rt.connectDone != nil {
			close(rt.connectDone)
			rt.connectDone = nil
		}
		handles = append(handles, runtimeHandle{cancel: rt.Cancel, client: rt.Client})
		rt.Cancel = nil
		rt.Client = nil
	}
	m.mu.Unlock()
	for _, h := range handles {
		if h.cancel != nil {
			h.cancel()
		}
		if h.client != nil {
			h.client.Close()
		}
	}
	m.wg.Wait()
}

func (c *Controller) codexRuntimes() *CodexRuntimeManager {
	if c.CodexRuntimes == nil {
		c.CodexRuntimes = NewCodexRuntimeManager()
	}
	return c.CodexRuntimes
}

func (c *Controller) normalizeCodexProfileID(profileID string) string {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		return c.DefaultProfileID(catalog.Codex)
	}
	return pid
}

func (c *Controller) isPrimaryCodexProfile(profileID string) bool {
	pid := c.normalizeCodexProfileID(profileID)
	return pid == c.DefaultProfileID(catalog.Codex)
}

func (c *Controller) ownsPrimaryCodexClient(profileID string) bool {
	pid := c.normalizeCodexProfileID(profileID)
	if c.primaryCodexProfileID != "" {
		return c.primaryCodexProfileID == pid
	}
	return c.isPrimaryCodexProfile(pid)
}

func (c *Controller) codexAdapterFor(profileID string) *codexagent.Adapter {
	return codexagent.New(codexAgentHost{agentWorkspace: agentWorkspace{c}, profileID: c.normalizeCodexProfileID(profileID)})
}

// codexClientForProfile returns the live Codex app-server client bound to
// profileID without silently falling back to another profile's client.
func (c *Controller) codexClientForProfile(profileID string) *codex.Client {
	pid := c.normalizeCodexProfileID(profileID)
	if c.ownsPrimaryCodexClient(pid) {
		return c.Client
	}
	m := c.codexRuntimes()
	m.mu.RLock()
	defer m.mu.RUnlock()
	if rt, ok := m.runtimes[profile.ResolveThreadProfileID(model.AgentCodex, pid)]; ok {
		return rt.Client
	}
	return nil
}

// Selecting a model or effort can create a runtime in a desktop window
// even when the background service owns the connection.
func (rt *CodexRuntime) hasConnectionState() bool {
	return rt != nil && (rt.Client != nil || rt.Connecting || rt.Ready || rt.Status != "")
}

// codexReadyForProfile reports whether profileID's Codex runtime is ready.
func (c *Controller) codexReadyForProfile(profileID string) bool {
	pid := c.normalizeCodexProfileID(profileID)
	m := c.codexRuntimes()
	m.mu.RLock()
	rt := m.runtimes[profile.ResolveThreadProfileID(model.AgentCodex, pid)]
	hasState := rt.hasConnectionState()
	ready := rt != nil && rt.Ready
	m.mu.RUnlock()
	if hasState {
		return ready
	}
	if c.ownsPrimaryCodexClient(pid) && c.Ready != nil {
		return c.Ready()
	}
	return false
}

// codexLaunchForProfile resolves the binary, deduplicated environment (with
// CODEX_HOME), and provider arguments for a Codex profile without mutating
// process-global env or silently falling back on provider failure.
func (c *Controller) codexLaunchForProfile(profileID string) (binary string, launch provider.Launch, configDir string, err error) {
	pid := c.normalizeCodexProfileID(profileID)
	if len(c.Profiles.Profiles) == 0 {
		if pid != profile.LegacyID(catalog.Codex) {
			return "", provider.Launch{}, "", fmt.Errorf("profile %q not found", pid)
		}
		l := c.codexLaunch()
		env := profile.MergeEnv(os.Environ(), l.Env)
		return "", provider.Launch{Args: append([]string(nil), l.Args...), Env: env}, "", nil
	}

	p, ok := c.Profiles.Find(pid)
	if !ok {
		return "", provider.Launch{}, "", fmt.Errorf("profile %q not found", pid)
	}
	if p.Agent != catalog.Codex {
		return "", provider.Launch{}, "", fmt.Errorf("profile %q belongs to agent %q, not %q", pid, p.Agent, catalog.Codex)
	}
	if p.Archived {
		return "", provider.Launch{}, "", fmt.Errorf("profile %q is archived", pid)
	}
	if !p.Enabled {
		return "", provider.Launch{}, "", fmt.Errorf("profile %q is disabled", pid)
	}

	configDir, err = profile.ResolveHomeDir(p)
	if err != nil {
		return "", provider.Launch{}, "", err
	}

	var cmdArgs, cmdEnv []string
	if strings.TrimSpace(p.Command) != "" {
		cmd, perr := claude.ParseCommandFor(strings.TrimSpace(p.Command), "codex")
		if perr != nil {
			return "", provider.Launch{}, "", perr
		}
		binary, cmdArgs, cmdEnv = cmd.Path, cmd.Args, cmd.Env
	}

	var provLaunch provider.Launch
	switch p.AuthMode {
	case profile.AuthProvider:
		provLaunch, err = provider.CodexLaunchForProfile(c.Providers.cfg, p.ProviderID, p.Legacy)
		if err != nil {
			return "", provider.Launch{}, "", err
		}
	case profile.AuthNative:
		provLaunch, err = provider.CodexLaunchForProfile(c.Providers.cfg, "", p.Legacy)
		if err != nil {
			return "", provider.Launch{}, "", err
		}
	default:
		return "", provider.Launch{}, "", fmt.Errorf("unsupported authMode %q", p.AuthMode)
	}

	env := profile.MergeEnv(os.Environ(), cmdEnv, profile.MapToEnv(p.Env), provLaunch.Env)
	if configDir != "" {
		env = profile.EnvWithDir(env, "CODEX_HOME", configDir)
	}
	if p.AuthMode == profile.AuthProvider {
		// Prevent a host OPENAI_API_KEY from silently participating in a provider profile.
		env = profile.WithoutEnvKeys(env, "OPENAI_API_KEY")
	}

	args := append(append([]string(nil), cmdArgs...), provLaunch.Args...)
	return binary, provider.Launch{Args: args, Env: env}, configDir, nil
}

func (c *Controller) codexProviderModelsForProfile(profileID string) ([]codex.Model, bool) {
	pid := c.normalizeCodexProfileID(profileID)
	if len(c.Profiles.Profiles) == 0 {
		return c.codexProviderModels()
	}
	p, ok := c.Profiles.Find(pid)
	if !ok || p.AuthMode != profile.AuthProvider {
		return nil, false
	}
	t, ok := c.Providers.cfg.TargetFor(catalog.Codex, p.ProviderID)
	if !ok || len(t.Models) == 0 {
		return nil, false
	}
	out := make([]codex.Model, len(t.Models))
	for i, m := range t.Models {
		out[i] = codex.Model{ID: m, Model: m, DisplayName: m, IsDefault: i == 0}
	}
	return out, true
}

func (c *Controller) codexSnapshotForProfile(profileID string) codexagent.State {
	pid := c.normalizeCodexProfileID(profileID)
	primary := c.isPrimaryCodexProfile(pid)
	ownsPrimary := c.ownsPrimaryCodexClient(pid)
	m := c.codexRuntimes()
	m.mu.RLock()
	rt, hasRT := m.runtimes[profile.ResolveThreadProfileID(model.AgentCodex, pid)]
	s := codexagent.State{ProfileID: pid}
	hasConnState := false
	if hasRT {
		s.Client = rt.Client
		s.Generation = rt.Generation
		s.Ready = rt.Ready
		s.Status = rt.Status
		s.Model = rt.Model
		s.Effort = rt.Effort
		s.Models = slices.Clone(rt.Models)
		s.ModelsKnown = rt.ModelsKnown
		hasConnState = rt.hasConnectionState()
	}
	m.mu.RUnlock()
	if ownsPrimary {
		s.Client = c.Client
		if !hasConnState && c.Ready != nil {
			s.Ready = c.Ready()
		}
		if s.Status == "" && c.Status != nil {
			s.Status = c.Status()
		}
	}
	if primary {
		if s.Model == "" && c.Model != nil {
			s.Model = c.Model()
		}
		if s.Effort == "" && c.Effort != nil {
			s.Effort = c.Effort()
		}
		if ownsPrimary && !s.ModelsKnown && c.Models != nil {
			s.ModelsKnown = true
			s.Models = c.Models()
		}
	}
	if len(c.Profiles.Profiles) > 0 {
		if p, ok := c.Profiles.Find(pid); ok {
			if s.Model == "" {
				s.Model = p.Model
			}
			if s.Effort == "" {
				s.Effort = p.Effort
			}
		}
	}
	return s
}

// ConnectProfile starts or connects the Codex app-server runtime for profileID.
// Concurrent connect requests for the same profile are deduplicated, and all
// async callbacks validate (profileID, client, generation).
func (c *Controller) ConnectProfile(profileID string) {
	if c.Remote != nil {
		if !c.Remote.Connected() {
			c.ReconnectService()
			return
		}
		c.forward("profileConnect", profileID)
		return
	}
	pid := c.normalizeCodexProfileID(profileID)
	primary := c.isPrimaryCodexProfile(pid)
	rtMgr := c.codexRuntimes()
	rtMgr.Ensure(pid)
	if rtMgr.isConnectingOrReady(pid) {
		return
	}
	if c.ownsPrimaryCodexClient(pid) && (c.Connecting || (c.Ready != nil && c.Ready())) {
		return
	}

	binary, launch, _, err := c.codexLaunchForProfile(pid)
	if err != nil {
		rtMgr.failConnect(pid, err.Error())
		if primary {
			c.primaryCodexProfileID = pid
			c.Connecting = false
			if c.SetReady != nil {
				c.SetReady(false)
			}
			if c.SetStatus != nil {
				c.SetStatus(err.Error())
			}
		}
		uiruntime.Invalidate()
		return
	}

	c.resetCodexSessionsForProfile(pid)
	connectionCtx, cancel := context.WithCancel(c.parentContext())
	applied := launchKey(launch)
	generation := rtMgr.beginConnect(pid, cancel, applied, "Connecting to Codex…")

	cwd := c.Cwd
	if primary {
		prevPrimary := c.primaryCodexProfileID
		c.primaryCodexProfileID = pid
		c.Connecting = true
		c.connectionID++
		c.Providers.codexApplied, c.Providers.codexStale = applied, false
		if (prevPrimary == "" || prevPrimary == pid) && c.connectionCancel != nil {
			c.connectionCancel()
		}
		c.connectionCancel = cancel
		if c.SetStatus != nil {
			c.SetStatus("Connecting to Codex…")
		}
		if c.SetHistoryStatus != nil {
			c.SetHistoryStatus("Loading conversations…")
		}
	}

	rtMgr.wg.Add(1)
	go func() {
		defer rtMgr.wg.Done()
		ctx, done := context.WithTimeout(connectionCtx, 15*time.Second)
		client, err := codex.StartWithEnv(ctx, binary, cwd, launch.Env, append(mcpconfig.CodexArgs(cwd), launch.Args...)...)
		done()
		if err != nil {
			if connectionCtx.Err() != nil || !rtMgr.AcceptGeneration(pid, generation) {
				return
			}
			c.Dispatch(func() {
				if !rtMgr.failGeneration(pid, generation, err.Error()) {
					return
				}
				if c.ownsPrimaryCodexClient(pid) {
					c.Connecting = false
					if c.SetStatus != nil {
						c.SetStatus(err.Error())
					}
					if c.SetHistoryStatus != nil {
						c.SetHistoryStatus("Unable to load conversations: " + err.Error() + ". Reconnect to retry.")
					}
				}
				c.refreshAgentAccounts()
				uiruntime.Invalidate()
			})
			return
		}
		watchDone := make(chan struct{})
		go func() {
			defer close(watchDone)
			select {
			case <-connectionCtx.Done():
				client.Close()
			case <-client.Done():
			}
		}()
		defer func() { <-watchDone }()
		if connectionCtx.Err() != nil || !rtMgr.AcceptGeneration(pid, generation) {
			client.Close()
			return
		}
		c.Dispatch(func() {
			if !rtMgr.completeConnect(pid, generation, client, "Connected · Codex app-server") {
				go client.Close()
				return
			}
			if c.isPrimaryCodexProfile(pid) {
				c.primaryCodexProfileID = pid
				c.Client = client
				c.Connecting = false
				if c.SetReady != nil {
					c.SetReady(true)
				}
				if c.SetStatus != nil {
					c.SetStatus("Connected · Codex app-server")
				}
				c.QuotaLimits = account.Limits{}
				c.refreshQuota()
			} else if c.primaryCodexProfileID == pid {
				c.primaryCodexProfileID = ""
				c.Connecting = false
			}
			c.refreshAgentAccounts()
			c.registerCodexSkills(connectionCtx, client)
			c.loadThreadListForProfile(pid, connectionCtx, client, c.Cwd, generation)
			c.loadModelsForProfile(pid, connectionCtx, client, generation)
			uiruntime.Invalidate()
		})
		for frame := range client.Events() {
			// AcceptGeneration (not AcceptCallback) is required here: c.Dispatch is
			// asynchronous, so early server notifications can arrive before
			// completeConnect publishes rt.Client. Checking rt.Client here would
			// prematurely exit the reader loop and stall client.Events() once full.
			if connectionCtx.Err() != nil || !rtMgr.AcceptGeneration(pid, generation) {
				client.Close()
				break
			}
			f := frame
			c.Dispatch(func() {
				if rtMgr.AcceptCallback(pid, client, generation) {
					c.codexAdapterFor(pid).Handle(f)
					if f.Method == "turn/completed" {
						c.codexTurnSettledForProfile(pid)
					}
				}
			})
		}
		if connectionCtx.Err() != nil || !rtMgr.AcceptGeneration(pid, generation) {
			return
		}
		c.Dispatch(func() {
			status := ""
			if client.Err() != nil {
				status = client.Err().Error()
			}
			if !rtMgr.disconnectCallback(pid, client, generation, status) {
				return
			}
			c.removeApprovalsForProfile(pid, generation)
			c.resetCodexSessionsForProfile(pid)
			if c.ownsPrimaryCodexClient(pid) {
				if c.SetReady != nil {
					c.SetReady(false)
				}
				if c.SetStatus != nil && client.Err() != nil {
					c.SetStatus(client.Err().Error())
				}
				if c.SetHistoryStatus != nil {
					c.SetHistoryStatus("Connection lost. Reconnect to retry.")
				}
			}
			c.refreshAgentAccounts()
			uiruntime.Invalidate()
		})
	}()
}

func (c *Controller) loadThreadListForProfile(profileID string, ctx context.Context, client *codex.Client, cwd string, generation uint64) {
	pid := c.normalizeCodexProfileID(profileID)
	primary := c.isPrimaryCodexProfile(pid)
	projectPaths := []string{cwd}
	if c.Projects != nil {
		for _, project := range c.Projects() {
			if project.Path != "" && project.Path != cwd {
				projectPaths = append(projectPaths, project.Path)
			}
		}
	}
	watchdog := time.AfterFunc(20*time.Second, func() {
		c.Dispatch(func() {
			if primary && c.codexRuntimes().AcceptCallback(pid, client, generation) && c.Cwd == cwd && c.HistoryStatus != nil && c.HistoryStatus() == "Loading conversations…" {
				if c.SetHistoryStatus != nil {
					c.SetHistoryStatus("History request timed out. Reconnect to retry.")
				}
			}
		})
	})

	type result struct {
		cwd  string
		data []codex.Thread
		err  error
	}
	var received int
	apply := func(result result) {
		if result.cwd == cwd {
			watchdog.Stop()
		}
		c.Dispatch(func() {
			if !c.codexRuntimes().AcceptCallback(pid, client, generation) {
				return
			}
			received++
			if c.ProjectCache == nil {
				c.ProjectCache = make(map[string][]model.Thread)
			}

			projectPath, _ := filepath.Abs(result.cwd)
			items := c.ProjectCache[projectPath]
			if projectPath == c.Cwd && c.Threads != nil {
				items = append([]model.Thread(nil), c.Threads()...)
				for _, local := range c.ProjectCache[projectPath] {
					found := false
					for _, item := range items {
						if item.ID == local.ID || (item.ServerID != "" && item.ServerID == local.ServerID && model.ThreadAgent(item) == model.ThreadAgent(local) && model.ThreadProfileID(item) == model.ThreadProfileID(local)) {
							found = true
							break
						}
					}
					if !found {
						items = append(items, local)
					}
				}
			}
			for _, remote := range result.data {
				found := false
				for i := range items {
					if model.ThreadAgent(items[i]) == appmodel.AgentCodex && model.ThreadProfileID(items[i]) == pid && items[i].ServerID == remote.ID {
						found = true
						items[i].Title = msgfmt.ConversationTitle(remote.Name, remote.Preview, items[i].Title)
						items[i].Age = time.Unix(remote.UpdatedAt, 0).Format("Jan 2")
						if !items[i].Busy {
							items[i].LastActivityAt = max(items[i].LastActivityAt, remote.UpdatedAt*1000)
						}
						break
					}
				}
				if !found {
					items = append(items, model.Thread{
						ID:             c.NextID(),
						Agent:          appmodel.AgentCodex,
						ProfileID:      pid,
						ServerID:       remote.ID,
						Title:          msgfmt.ConversationTitle(remote.Name, remote.Preview, ""),
						Project:        filepath.Base(projectPath),
						Age:            time.Unix(remote.UpdatedAt, 0).Format("Jan 2"),
						LastActivityAt: remote.UpdatedAt * 1000,
					})
				}
			}
			if len(items) > maxVisibleThreads {
				items = items[:maxVisibleThreads]
			}
			c.ProjectCache[projectPath] = append([]model.Thread(nil), items...)
			if projectPath == c.Cwd && c.SetThreads != nil {
				c.SetThreads(items)
				if primary && c.SetHistoryStatus != nil {
					if result.err != nil && len(items) == 0 {
						c.SetHistoryStatus("History unavailable: " + result.err.Error())
					} else {
						c.SetHistoryStatus("")
					}
				}
			}
			if received == len(projectPaths) {
				c.RefreshProjectOrder()
			}
			threadlist.Persist(c.ProjectCache)
		})
	}

	sem := make(chan struct{}, 4)
	for _, projectPath := range projectPaths {
		go func() {
			info, err := os.Stat(projectPath)
			if err != nil {
				apply(result{cwd: projectPath, err: err})
				return
			}
			if !info.IsDir() {
				apply(result{cwd: projectPath, err: fmt.Errorf("workspace is not a directory: %s", projectPath)})
				return
			}
			sem <- struct{}{}
			defer func() { <-sem }()
			callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			var history struct {
				Data []codex.Thread `json:"data"`
			}
			err = client.Call(callCtx, "thread/list", map[string]any{
				"cwd": projectPath, "limit": threadPageSize, "sortKey": "updated_at",
				"modelProviders": []string{}, "sourceKinds": []string{"cli", "vscode", "exec", "appServer", "unknown"},
			}, &history)
			if len(history.Data) > threadPageSize {
				history.Data = history.Data[:threadPageSize]
			}
			apply(result{cwd: projectPath, data: history.Data, err: err})
		}()
	}
	go func() {
		<-ctx.Done()
		watchdog.Stop()
	}()
}

func (c *Controller) loadModelsForProfile(profileID string, ctx context.Context, client *codex.Client, generation uint64) {
	pid := c.normalizeCodexProfileID(profileID)
	primary := c.isPrimaryCodexProfile(pid)
	go func() {
		var models struct {
			Data []codex.Model `json:"data"`
		}
		var config struct {
			Config struct {
				Model string `json:"model"`
			} `json:"config"`
		}
		if err := client.Call(ctx, "model/list", map[string]any{"limit": 100}, &models); err != nil {
			return
		}
		_ = client.Call(ctx, "config/read", map[string]any{}, &config)
		c.Dispatch(func() {
			if !c.codexRuntimes().AcceptCallback(pid, client, generation) {
				return
			}
			if list, ok := c.codexProviderModelsForProfile(pid); ok {
				models.Data = list
			}
			selected := config.Config.Model
			if selected == "" {
				for _, m := range models.Data {
					if m.IsDefault {
						selected = m.Model
						break
					}
				}
			}
			if selected == "" && len(models.Data) > 0 {
				selected = models.Data[0].Model
			}
			c.codexRuntimes().setModels(pid, models.Data, selected)
			if primary {
				if c.SetModels != nil {
					c.SetModels(models.Data)
				}
				if c.SetModel != nil && c.SetEffort != nil {
					c.SelectModel(selected)
				}
			}
			uiruntime.Invalidate()
		})
	}()
}

func (c *Controller) restartCodexProfile(profileID string) {
	pid := c.normalizeCodexProfileID(profileID)
	ownsPrimary := c.ownsPrimaryCodexClient(pid)
	cancel, oldRTClient := c.codexRuntimes().resetProfile(pid)
	if cancel != nil {
		cancel()
	}
	if oldRTClient != nil {
		go oldRTClient.Close()
	}
	if ownsPrimary {
		c.connectionID++
		if c.connectionCancel != nil {
			c.connectionCancel()
		}
		if c.Client != nil {
			old := c.Client
			c.Client = nil
			if old != oldRTClient {
				go old.Close()
			}
		}
		c.Connecting = false
		if c.SetReady != nil {
			c.SetReady(false)
		}
	}
	c.ConnectProfile(pid)
}

func (c *Controller) codexTurnSettledForProfile(profileID string) {
	pid := c.normalizeCodexProfileID(profileID)
	if c.codexRuntimes().isStale(pid) && !c.codexBusyForProfile(pid) {
		c.restartCodexProfile(pid)
		return
	}
	if c.isPrimaryCodexProfile(pid) && c.Providers.codexStale && !c.codexBusyForProfile(pid) {
		c.restartCodexProfile(pid)
	}
}

func (c *Controller) removeApprovalsForProfile(profileID string, generation uint64) {
	if c.Approvals == nil || c.SetApprovals == nil {
		return
	}
	pid := c.normalizeCodexProfileID(profileID)
	primary := c.isPrimaryCodexProfile(pid)
	out := []codex.Approval{}
	for _, a := range c.Approvals() {
		if a.Owner() != appmodel.AgentCodex {
			out = append(out, a)
			continue
		}
		ap := strings.TrimSpace(a.ProfileID)
		if ap == "" && primary {
			continue
		}
		if ap == pid && (generation == 0 || a.Generation == 0 || a.Generation == generation) {
			c.deleteApprovalScope(a.ID)
			continue
		}
		out = append(out, a)
	}
	c.SetApprovals(out)
}

func (c *Controller) removeRequestForProfile(profileID string, id json.RawMessage) {
	if c.Approvals == nil || c.SetApprovals == nil {
		return
	}
	pid := c.normalizeCodexProfileID(profileID)
	primary := c.isPrimaryCodexProfile(pid)
	out := []codex.Approval{}
	for _, v := range c.Approvals() {
		if string(v.ID) == string(id) {
			vp := strings.TrimSpace(v.ProfileID)
			if vp == pid || (vp == "" && primary) {
				c.deleteApprovalScope(v.ID)
				continue
			}
		}
		out = append(out, v)
	}
	c.SetApprovals(out)
}

func (c *Controller) resetCodexSessionsForProfile(profileID string) {
	pid := c.normalizeCodexProfileID(profileID)
	for _, t := range c.AllThreads() {
		if model.ThreadAgent(t) == appmodel.AgentCodex && model.ThreadProfileID(t) == pid && t.ExecutionID != "" {
			c.ManagedEvent(t.ExecutionID, dg.Event{State: dg.NeedsAttention, Result: dg.Result{Error: "Codex connection ended before execution could be confirmed"}})
		}
	}
	for path, threads := range c.ProjectCache {
		threads = append([]model.Thread(nil), threads...)
		for i := range threads {
			if model.ThreadAgent(threads[i]) == appmodel.AgentCodex && model.ThreadProfileID(threads[i]) == pid {
				model.ResetConnectionSession(&threads[i])
			}
		}
		c.ProjectCache[path] = threads
	}
	if c.Threads != nil && c.SetThreads != nil {
		threads := append([]model.Thread(nil), c.Threads()...)
		for i := range threads {
			if model.ThreadAgent(threads[i]) == appmodel.AgentCodex && model.ThreadProfileID(threads[i]) == pid {
				model.ResetConnectionSession(&threads[i])
			}
		}
		c.SetThreads(threads)
		if c.ProjectCache != nil && c.Cwd != "" {
			c.ProjectCache[c.Cwd] = append([]model.Thread(nil), threads...)
		}
	}
	if c.Revision != nil && c.SetRevision != nil {
		c.SetRevision(c.Revision() + 1)
	}
}

// codexBusyForProfile reports whether any Codex thread bound to profileID is
// currently running a turn. When profileID is empty, it falls back to all Codex
// threads for backward compatibility.
func (c *Controller) codexBusyForProfile(profileID string) bool {
	targetID := ""
	if profileID != "" {
		targetID = profile.ResolveThreadProfileID(model.AgentCodex, profileID)
	}
	for _, t := range c.AllThreads() {
		if !t.Busy {
			continue
		}
		if t.Agent != "" && t.Agent != model.AgentCodex {
			continue
		}
		if targetID != "" && profile.ResolveThreadProfileID(model.AgentCodex, t.ProfileID) != targetID {
			continue
		}
		return true
	}
	return false
}

// registerCodexSkills materializes Miya's managed progressive-disclosure skills
// (such as miya-ui) under appdir.Dir()/skills and registers that root with the
// connected Codex app-server. It is best-effort so older Codex CLI versions
// without skills/extraRoots/set continue connecting normally.
func (c *Controller) registerCodexSkills(parent context.Context, client *codex.Client) {
	if client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		_ = codexagent.RegisterExtraSkillRoot(ctx, client, appdir.Dir())
	}()
}
