package controller

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"miya/internal/agent/catalog"
	claudeagent "miya/internal/agent/claude"
	claude "miya/internal/agent/claude/native"
	piagent "miya/internal/agent/pi"
	pinative "miya/internal/agent/pi/native"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/chat/model"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
)

type claudeProfileRuntime struct {
	providerArgs []string
	providerFrom string
	providerAt   time.Time

	models       []claude.Model
	modelsTried  time.Time
	defaultModel string

	cmdCache   map[string]ClaudeCommandList
	cmdLoading map[string]bool
}

type piProfileRuntime struct {
	provider     pinative.Provider
	providerFrom string
	providerAt   time.Time

	cmdCache   map[string]ClaudeCommandList
	cmdLoading map[string]bool
}

func (c *Controller) claudeRuntime(profileID string) *claudeProfileRuntime {
	if c.claudeProfiles == nil {
		c.claudeProfiles = map[string]*claudeProfileRuntime{}
	}
	rt, ok := c.claudeProfiles[profileID]
	if !ok {
		rt = &claudeProfileRuntime{}
		c.claudeProfiles[profileID] = rt
	}
	return rt
}

func (c *Controller) piRuntime(profileID string) *piProfileRuntime {
	if c.piProfiles == nil {
		c.piProfiles = map[string]*piProfileRuntime{}
	}
	rt, ok := c.piProfiles[profileID]
	if !ok {
		rt = &piProfileRuntime{}
		c.piProfiles[profileID] = rt
	}
	return rt
}

func (c *Controller) invalidateProfileRuntimes() {
	for _, rt := range c.claudeProfiles {
		rt.providerFrom = ""
		rt.providerAt = time.Time{}
	}
	for _, rt := range c.piProfiles {
		rt.providerFrom = ""
		rt.providerAt = time.Time{}
	}
}

func (c *Controller) isLegacyProfile(agentID, profileID string) bool {
	pid := strings.TrimSpace(profileID)
	if pid == "" || pid == profile.LegacyID(agentID) {
		return true
	}
	if p, ok := c.Profiles.Find(pid); ok {
		return p.Legacy
	}
	return false
}

// ClaudeConfigDir returns the effective CLAUDE_CONFIG_DIR for the default
// Claude Code profile without relying on process-global overrides.
func (c *Controller) ClaudeConfigDir() string {
	return c.claudeConfigDirForProfile(c.DefaultProfileID(catalog.Claude))
}

func (c *Controller) claudeConfigDirForProfile(profileID string) string {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		pid = c.DefaultProfileID(catalog.Claude)
	}
	if len(c.Profiles.Profiles) == 0 {
		return profile.EnvValue(c.ClaudeEnv, "CLAUDE_CONFIG_DIR")
	}
	p, ok := c.Profiles.Find(pid)
	if !ok || p.Agent != catalog.Claude {
		return ""
	}
	if dir, err := profile.ResolveHomeDir(p); err == nil && dir != "" {
		return dir
	}
	var cmdEnv []string
	if strings.TrimSpace(p.Command) != "" {
		if cmd, err := claude.ParseCommand(p.Command); err == nil {
			cmdEnv = cmd.Env
		}
	} else if p.Legacy {
		cmdEnv = c.ClaudeEnv
	}
	env := profile.MergeEnv(cmdEnv, profile.MapToEnv(p.Env))
	return profile.EnvValue(env, "CLAUDE_CONFIG_DIR")
}

func (c *Controller) claudeProfileProviderArgs(profileID string, target provider.Target, baseArgs []string) ([]string, error) {
	if c.Remote != nil {
		return append([]string(nil), baseArgs...), nil
	}
	rt := c.claudeRuntime(profileID)
	from := profileID + "\x00" + target.ID + "\x00" + target.APIKey + "\x00" + target.BaseURL + "\x00" + strings.Join(target.Models, "\x00") + "\x00" + strings.Join(baseArgs, "\x00")
	if from == rt.providerFrom && time.Since(rt.providerAt) < 5*time.Second {
		return append([]string(nil), rt.providerArgs...), nil
	}
	args, err := provider.ClaudeArgsForProfile(target, profileID, baseArgs)
	if err != nil {
		return nil, err
	}
	rt.providerArgs, rt.providerFrom, rt.providerAt = append([]string(nil), args...), from, time.Now()
	return args, nil
}

func (c *Controller) claudeSnapshotForProfile(profileID string) claudeagent.State {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		pid = c.DefaultProfileID(catalog.Claude)
	}
	if len(c.Profiles.Profiles) == 0 {
		if pid != profile.LegacyID(catalog.Claude) {
			return claudeagent.State{ProfileID: pid, Error: fmt.Sprintf("profile %q not found", pid)}
		}
		args, err := c.claudeLaunchArgsChecked()
		binary, errText := c.ClaudeBinary, c.ClaudeError
		if err != nil {
			binary = ""
			errText = "Claude Code provider: " + err.Error()
			args = nil
		}
		configDir := profile.EnvValue(c.ClaudeEnv, "CLAUDE_CONFIG_DIR")
		return claudeagent.State{
			ProfileID:    pid,
			ConfigDir:    configDir,
			Binary:       binary,
			Error:        errText,
			Command:      c.ClaudeCommand,
			Model:        c.ClaudeModel,
			Effort:       c.ClaudeEffort,
			DefaultModel: c.claudeDefaultModel,
			Models:       c.claudeModels,
			Args:         args,
			Env:          profile.MergeEnv(c.ClaudeEnv),
		}
	}

	p, ok := c.Profiles.Find(pid)
	if !ok {
		return claudeagent.State{ProfileID: pid, Error: fmt.Sprintf("profile %q not found", pid)}
	}
	if p.Agent != catalog.Claude {
		return claudeagent.State{ProfileID: pid, Error: fmt.Sprintf("profile %q belongs to agent %q, not %q", pid, p.Agent, catalog.Claude)}
	}
	if p.Archived {
		return claudeagent.State{ProfileID: pid, Error: fmt.Sprintf("profile %q is archived", pid)}
	}
	if !p.Enabled {
		return claudeagent.State{ProfileID: pid, Error: fmt.Sprintf("profile %q is disabled", pid)}
	}

	var (
		commandStr string
		binary     string
		baseArgs   []string
		cmdEnv     []string
		errText    string
	)
	if strings.TrimSpace(p.Command) != "" {
		commandStr = strings.TrimSpace(p.Command)
		cmd, err := claude.ParseCommand(commandStr)
		if err != nil {
			errText = err.Error()
		} else {
			binary, baseArgs, cmdEnv = cmd.Path, cmd.Args, cmd.Env
		}
	} else if p.Legacy {
		commandStr, binary, baseArgs, cmdEnv, errText = c.ClaudeCommand, c.ClaudeBinary, c.ClaudeArgs, c.ClaudeEnv, c.ClaudeError
	} else if c.ClaudeCommand == "" && c.ClaudeBinary != "" {
		binary = c.ClaudeBinary
	} else {
		cmd, err := claude.ParseCommand("")
		if err != nil {
			errText = err.Error()
		} else {
			binary, baseArgs, cmdEnv = cmd.Path, cmd.Args, cmd.Env
		}
	}

	configDir, dirErr := profile.ResolveHomeDir(p)
	if dirErr != nil {
		return claudeagent.State{ProfileID: p.ID, Command: commandStr, Error: dirErr.Error()}
	}
	env := profile.MergeEnv(cmdEnv, profile.MapToEnv(p.Env))
	if configDir == "" {
		configDir = profile.EnvValue(env, "CLAUDE_CONFIG_DIR")
	}
	env = profile.EnvWithDir(env, "CLAUDE_CONFIG_DIR", configDir)

	var args []string
	switch p.AuthMode {
	case profile.AuthProvider:
		target, ok := c.Providers.cfg.TargetFor(catalog.Claude, p.ProviderID)
		if !ok {
			return claudeagent.State{
				ProfileID: p.ID,
				ConfigDir: configDir,
				Command:   commandStr,
				Error:     fmt.Sprintf("Claude Code provider %q is not available", p.ProviderID),
			}
		}
		var err error
		args, err = c.claudeProfileProviderArgs(p.ID, target, baseArgs)
		if err != nil {
			c.Providers.err = "Claude Code provider: " + err.Error()
			return claudeagent.State{
				ProfileID: p.ID,
				ConfigDir: configDir,
				Command:   commandStr,
				Error:     "Claude Code provider: " + err.Error(),
			}
		}
		// Prevent stale env credentials from silently overriding the provider settings file.
		env = profile.WithoutEnvKeys(env, "ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY")
	case profile.AuthNative:
		args = append([]string(nil), baseArgs...)
	default:
		return claudeagent.State{ProfileID: p.ID, ConfigDir: configDir, Command: commandStr, Error: fmt.Sprintf("unsupported authMode %q", p.AuthMode)}
	}

	if errText != "" {
		binary = ""
	}
	var modelChoice, effortChoice, defaultModel string
	var models []claude.Model
	if p.Legacy {
		modelChoice = textFirst(p.Model, c.ClaudeModel)
		effortChoice = textFirst(p.Effort, c.ClaudeEffort)
		defaultModel = c.claudeDefaultModel
		models = c.claudeModels
	} else {
		rt := c.claudeRuntime(p.ID)
		modelChoice = p.Model
		effortChoice = p.Effort
		defaultModel = rt.defaultModel
		models = rt.models
	}

	return claudeagent.State{
		ProfileID:    p.ID,
		ConfigDir:    configDir,
		Binary:       binary,
		Error:        errText,
		Command:      commandStr,
		Model:        modelChoice,
		Effort:       effortChoice,
		DefaultModel: defaultModel,
		Models:       models,
		Args:         args,
		Env:          env,
	}
}

func piProviderFromTarget(target provider.Target) pinative.Provider {
	return pinative.Provider{
		BaseURL: target.BaseURL,
		Token:   target.APIKey,
		Bearer:  target.API == provider.Anthropic,
		Model:   target.Model(),
		Source:  target.Name,
		API:     provider.PiAPI(target.API),
		Name:    target.Name,
		Models:  slices.Clone(target.Models),
	}
}

func (c *Controller) piProviderFromClaudeProfile(piProfileID, claudeProfileID string) (pinative.Provider, string, error) {
	if err := profile.ValidateReuseClaudeProfile(claudeProfileID, c.Profiles, c.Providers.cfg); err != nil {
		return pinative.Provider{}, "", err
	}
	cp, ok := c.Profiles.Find(claudeProfileID)
	if !ok {
		return pinative.Provider{}, "", fmt.Errorf("referenced Claude profile %q not found", claudeProfileID)
	}
	cpSnap := c.claudeSnapshotForProfile(cp.ID)
	if cpSnap.Error != "" {
		return pinative.Provider{}, "", fmt.Errorf("referenced Claude profile %q: %s", cp.ID, cpSnap.Error)
	}
	claudeModel := textFirst(cpSnap.Model, cpSnap.DefaultModel)
	if cp.AuthMode == profile.AuthProvider {
		target, ok := c.Providers.cfg.TargetFor(catalog.Claude, cp.ProviderID)
		if !ok {
			return pinative.Provider{}, "", fmt.Errorf("referenced Claude profile %q provider %q is not available", cp.ID, cp.ProviderID)
		}
		return piProviderFromTarget(target), claudeModel, nil
	}
	rt := c.piRuntime(piProfileID)
	from := cp.ID + "\x00" + strings.Join(cpSnap.Args, "\x00") + "\x01" + strings.Join(cpSnap.Env, "\x00")
	if from != rt.providerFrom || time.Since(rt.providerAt) > 5*time.Second {
		rt.provider = pinative.ProviderFromClaude(cpSnap.Args, cpSnap.Env)
		rt.providerFrom = from
		rt.providerAt = time.Now()
	}
	return rt.provider, claudeModel, nil
}

func (c *Controller) piSnapshotForProfile(profileID string) piagent.State {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		pid = c.DefaultProfileID(catalog.Pi)
	}
	if len(c.Profiles.Profiles) == 0 {
		if pid != profile.LegacyID(catalog.Pi) {
			return piagent.State{ProfileID: pid, Error: fmt.Sprintf("profile %q not found", pid)}
		}
		configDir := profile.EnvValue(c.Pi.Env, "PI_CODING_AGENT_DIR")
		return piagent.State{
			ProfileID:   pid,
			ConfigDir:   configDir,
			Binary:      c.Pi.Binary,
			Error:       c.Pi.Error,
			Command:     c.Pi.Command,
			Args:        append([]string(nil), c.Pi.Args...),
			Env:         profile.MergeEnv(c.Pi.Env),
			Model:       c.Pi.Model,
			Effort:      c.Pi.Effort,
			Provider:    c.piProvider(),
			ClaudeModel: textFirst(c.ClaudeModel, c.claudeDefaultModel),
		}
	}

	p, ok := c.Profiles.Find(pid)
	if !ok {
		return piagent.State{ProfileID: pid, Error: fmt.Sprintf("profile %q not found", pid)}
	}
	if p.Agent != catalog.Pi {
		return piagent.State{ProfileID: pid, Error: fmt.Sprintf("profile %q belongs to agent %q, not %q", pid, p.Agent, catalog.Pi)}
	}
	if p.Archived {
		return piagent.State{ProfileID: pid, Error: fmt.Sprintf("profile %q is archived", pid)}
	}
	if !p.Enabled {
		return piagent.State{ProfileID: pid, Error: fmt.Sprintf("profile %q is disabled", pid)}
	}

	var (
		commandStr string
		binary     string
		args       []string
		cmdEnv     []string
		errText    string
	)
	if strings.TrimSpace(p.Command) != "" {
		commandStr = strings.TrimSpace(p.Command)
		cmd, err := claude.ParseCommandFor(commandStr, "pi")
		if err != nil {
			errText = err.Error()
		} else {
			binary, args, cmdEnv = cmd.Path, cmd.Args, cmd.Env
		}
	} else if p.Legacy {
		commandStr, binary, args, cmdEnv, errText = c.Pi.Command, c.Pi.Binary, append([]string(nil), c.Pi.Args...), c.Pi.Env, c.Pi.Error
	} else if c.Pi.Command == "" && c.Pi.Binary != "" {
		binary = c.Pi.Binary
	} else {
		cmd, err := claude.ParseCommandFor("", "pi")
		if err != nil {
			errText = err.Error()
		} else {
			binary, args, cmdEnv = cmd.Path, cmd.Args, cmd.Env
		}
	}

	configDir, dirErr := profile.ResolveHomeDir(p)
	if dirErr != nil {
		return piagent.State{ProfileID: p.ID, Command: commandStr, Error: dirErr.Error()}
	}
	env := profile.MergeEnv(cmdEnv, profile.MapToEnv(p.Env))
	if configDir == "" {
		configDir = profile.EnvValue(env, "PI_CODING_AGENT_DIR")
	}
	env = profile.EnvWithDir(env, "PI_CODING_AGENT_DIR", configDir)

	var prov pinative.Provider
	var claudeModel string
	switch p.AuthMode {
	case profile.AuthProvider:
		target, ok := c.Providers.cfg.TargetFor(catalog.Pi, p.ProviderID)
		if !ok {
			return piagent.State{
				ProfileID: p.ID,
				ConfigDir: configDir,
				Command:   commandStr,
				Error:     fmt.Sprintf("Pi provider %q is not available", p.ProviderID),
			}
		}
		prov = piProviderFromTarget(target)
	case profile.AuthNative:
		if ref := strings.TrimSpace(p.ReuseClaudeProfileID); ref != "" {
			var err error
			prov, claudeModel, err = c.piProviderFromClaudeProfile(p.ID, ref)
			if err != nil {
				return piagent.State{
					ProfileID: p.ID,
					ConfigDir: configDir,
					Command:   commandStr,
					Error:     err.Error(),
				}
			}
		} else if p.Legacy {
			// Legacy pi-default retains backward-compatible reuse of legacy Claude settings.
			prov = c.piProvider()
			claudeModel = textFirst(c.ClaudeModel, c.claudeDefaultModel)
		}
		// Non-legacy native Pi profiles never implicitly inherit Claude's global provider.
	default:
		return piagent.State{ProfileID: p.ID, ConfigDir: configDir, Command: commandStr, Error: fmt.Sprintf("unsupported authMode %q", p.AuthMode)}
	}

	if errText != "" {
		binary = ""
	}
	modelChoice, effortChoice := p.Model, p.Effort
	if p.Legacy {
		modelChoice = textFirst(p.Model, c.Pi.Model)
		effortChoice = textFirst(p.Effort, c.Pi.Effort)
	}

	return piagent.State{
		ProfileID:   p.ID,
		ConfigDir:   configDir,
		Binary:      binary,
		Error:       errText,
		Command:     commandStr,
		Args:        args,
		Env:         env,
		Model:       modelChoice,
		Effort:      effortChoice,
		Provider:    prov,
		ClaudeModel: claudeModel,
	}
}

func (c *Controller) updateProfileField(profileID string, mutate func(*profile.Profile)) {
	pid := strings.TrimSpace(profileID)
	if pid == "" || len(c.Profiles.Profiles) == 0 {
		return
	}
	for i := range c.Profiles.Profiles {
		if c.Profiles.Profiles[i].ID == pid {
			mutate(&c.Profiles.Profiles[i])
			c.ProfileViewsCache = c.Profiles.Views(c.Providers.cfg)
			if c.Remote == nil && c.ProfileError == "" {
				if err := profile.Save(c.Profiles); err != nil {
					c.ProfileError = err.Error()
				}
			}
			c.invalidateProfileRuntimes()
			uiruntime.Invalidate()
			return
		}
	}
}

func (c *Controller) setClaudeModelForProfile(profileID, v string) {
	if c.isLegacyProfile(catalog.Claude, profileID) {
		c.setClaudeModel(v)
		c.updateProfileField(profile.LegacyID(catalog.Claude), func(p *profile.Profile) { p.Model = v })
		return
	}
	c.updateProfileField(profileID, func(p *profile.Profile) { p.Model = v })
}

func (c *Controller) setClaudeEffortForProfile(profileID, v string) {
	if c.isLegacyProfile(catalog.Claude, profileID) {
		c.setClaudeEffort(v)
		c.updateProfileField(profile.LegacyID(catalog.Claude), func(p *profile.Profile) { p.Effort = v })
		return
	}
	c.updateProfileField(profileID, func(p *profile.Profile) { p.Effort = v })
}

func (c *Controller) setClaudeCommandForProfile(profileID, v string) {
	if c.isLegacyProfile(catalog.Claude, profileID) {
		c.SetClaudeCommand(v)
		return
	}
	c.updateProfileField(profileID, func(p *profile.Profile) { p.Command = strings.TrimSpace(v) })
}

func (c *Controller) setPiModelForProfile(profileID, v string) {
	if c.isLegacyProfile(catalog.Pi, profileID) {
		c.setAgentChoice("piModel", &c.Pi.Model, v)
		c.updateProfileField(profile.LegacyID(catalog.Pi), func(p *profile.Profile) { p.Model = v })
		return
	}
	c.updateProfileField(profileID, func(p *profile.Profile) { p.Model = v })
}

func (c *Controller) setPiEffortForProfile(profileID, v string) {
	if c.isLegacyProfile(catalog.Pi, profileID) {
		c.setAgentChoice("piEffort", &c.Pi.Effort, v)
		c.updateProfileField(profile.LegacyID(catalog.Pi), func(p *profile.Profile) { p.Effort = v })
		return
	}
	c.updateProfileField(profileID, func(p *profile.Profile) { p.Effort = v })
}

func (c *Controller) setPiCommandForProfile(profileID, v string) {
	if c.isLegacyProfile(catalog.Pi, profileID) {
		c.SetPiCommand(v)
		return
	}
	c.updateProfileField(profileID, func(p *profile.Profile) { p.Command = strings.TrimSpace(v) })
}

func (c *Controller) NoteClaudeModelForProfile(profileID, m string) {
	if c.isLegacyProfile(catalog.Claude, profileID) {
		c.NoteClaudeModel(m)
		return
	}
	if m == "" {
		return
	}
	rt := c.claudeRuntime(profileID)
	if p, ok := c.Profiles.Find(profileID); ok && p.Model != "" {
		return
	}
	if m == rt.defaultModel {
		return
	}
	rt.defaultModel = m
	uiruntime.Invalidate()
}

func (c *Controller) RefreshClaudeModelsForProfile(profileID string) {
	if c.isLegacyProfile(catalog.Claude, profileID) {
		c.RefreshClaudeModels()
		return
	}
	rt := c.claudeRuntime(profileID)
	wait := claudeModelsKept
	if len(rt.models) == 0 {
		wait = claudeModelsRetry
	}
	if c.Cwd == "" || c.Ctx == nil || time.Since(rt.modelsTried) < wait {
		return
	}
	rt.modelsTried = time.Now()
	c.loadClaudeCommandsForProfile(profileID, c.Cwd)
}

func (c *Controller) setClaudeModelsForProfile(profileID string, models []claude.Model) {
	if c.isLegacyProfile(catalog.Claude, profileID) {
		c.setClaudeModels(models)
		return
	}
	rt := c.claudeRuntime(profileID)
	if len(models) == 0 || reflect.DeepEqual(models, rt.models) {
		return
	}
	rt.models = append([]claude.Model(nil), models...)
	uiruntime.Invalidate()
}

func (c *Controller) claudeHostCommands(profileID, project string, load bool) ([]model.ComposerChoice, bool) {
	if load {
		return c.ClaudeCommandsForProfile(profileID, project)
	}
	if c.isLegacyProfile(catalog.Claude, profileID) {
		list, known := c.ClaudeCmdCache[project]
		return list.Choice, known
	}
	rt := c.claudeRuntime(profileID)
	list, known := rt.cmdCache[project]
	return list.Choice, known
}

// ClaudeCommandsForProfile returns Claude Code's slash commands in cwd scoped to profileID.
func (c *Controller) ClaudeCommandsForProfile(profileID, cwd string) ([]model.ComposerChoice, bool) {
	if c.isLegacyProfile(catalog.Claude, profileID) {
		return c.ClaudeCommandsFor(cwd)
	}
	rt := c.claudeRuntime(profileID)
	if l, ok := rt.cmdCache[cwd]; ok {
		if time.Since(l.At) < l.Keep {
			return l.Choice, true
		}
		c.loadClaudeCommandsForProfile(profileID, cwd)
		return l.Choice, true
	}
	c.loadClaudeCommandsForProfile(profileID, cwd)
	return nil, false
}

func (c *Controller) loadClaudeCommandsForProfile(profileID, cwd string) {
	if c.isLegacyProfile(catalog.Claude, profileID) {
		c.loadClaudeCommands(cwd)
		return
	}
	rt := c.claudeRuntime(profileID)
	snap := c.claudeSnapshotForProfile(profileID)
	if cwd == "" || rt.cmdLoading[cwd] || snap.Error != "" || snap.Binary == "" || c.Ctx == nil {
		if (snap.Error != "" || snap.Binary == "") && rt.cmdCache[cwd].At.IsZero() {
			c.setClaudeCommandsForProfile(profileID, cwd, nil, claudeCommandsFailed)
		}
		return
	}
	if rt.cmdLoading == nil {
		rt.cmdLoading = map[string]bool{}
	}
	rt.cmdLoading[cwd] = true
	if c.RemoteHost() {
		cl := c.Remote
		go func() {
			var list svcproto.HostCommands
			err := cl.Call("commands", cwd, &list)
			c.Dispatch(func() {
				delete(rt.cmdLoading, cwd)
				if err == nil && list.Known {
					c.setClaudeCommandsForProfile(profileID, cwd, list.Choices, claudeCommandsKept)
				} else {
					c.setClaudeCommandsForProfile(profileID, cwd, nil, claudeCommandsFailed)
				}
			})
		}()
		return
	}
	binary, args, env, ctx := snap.Binary, append([]string(nil), snap.Args...), append([]string(nil), snap.Env...), c.Ctx
	c.goBg(func() {
		cat, err := claude.ReadCatalog(ctx, binary, args, env, cwd)
		choices := claudeCatalogChoices(cat.Commands)
		c.Dispatch(func() {
			delete(rt.cmdLoading, cwd)
			if err == nil {
				c.setClaudeModelsForProfile(profileID, cat.Models)
			}
			keep := claudeCommandsKept
			if err != nil {
				keep = claudeCommandsFailed
				if old, ok := rt.cmdCache[cwd]; ok && len(old.Choice) > 0 {
					choices = old.Choice
				}
			}
			c.setClaudeCommandsForProfile(profileID, cwd, choices, keep)
		})
	})
}

func (c *Controller) setClaudeCommandsForProfile(profileID, cwd string, choices []model.ComposerChoice, keep time.Duration) {
	if c.isLegacyProfile(catalog.Claude, profileID) {
		c.setClaudeCommands(cwd, choices, keep)
		return
	}
	rt := c.claudeRuntime(profileID)
	if rt.cmdCache == nil {
		rt.cmdCache = map[string]ClaudeCommandList{}
	}
	rt.cmdCache[cwd] = ClaudeCommandList{At: time.Now(), Keep: keep, Choice: choices}
	if c.CommandsChanged != nil {
		c.CommandsChanged()
	}
	uiruntime.Invalidate()
}

func claudeCatalogChoices(list []claude.SlashCommand) []model.ComposerChoice {
	choices := make([]model.ComposerChoice, 0, len(list))
	for _, cmd := range list {
		if cmd.Name == "" {
			continue
		}
		detail := strings.TrimSpace(cmd.Description)
		if r := []rune(detail); len(r) > 140 {
			detail = string(r[:140]) + "…"
		}
		if cmd.ArgumentHint != "" {
			detail = cmd.ArgumentHint + "  " + detail
		}
		choices = append(choices, model.ComposerChoice{Name: cmd.Name, Detail: detail, ArgumentHint: cmd.ArgumentHint})
	}
	return choices
}

func (c *Controller) piHostCommands(profileID, project string, load bool) ([]model.ComposerChoice, bool) {
	if load {
		return c.PiCommandsForProfile(profileID, project)
	}
	if c.isLegacyProfile(catalog.Pi, profileID) {
		list, known := c.Pi.cmdCache[project]
		return list.Choice, known
	}
	rt := c.piRuntime(profileID)
	list, known := rt.cmdCache[project]
	return list.Choice, known
}

// PiCommandsForProfile returns pi's slash commands in cwd scoped to profileID.
func (c *Controller) PiCommandsForProfile(profileID, cwd string) ([]model.ComposerChoice, bool) {
	if c.isLegacyProfile(catalog.Pi, profileID) {
		return c.PiCommandsFor(cwd)
	}
	rt := c.piRuntime(profileID)
	l, ok := rt.cmdCache[cwd]
	if !ok || time.Since(l.At) >= l.Keep {
		c.loadPiCommandsForProfile(profileID, cwd)
	}
	return l.Choice, ok
}

func (c *Controller) loadPiCommandsForProfile(profileID, cwd string) {
	if c.isLegacyProfile(catalog.Pi, profileID) {
		c.loadPiCommands(cwd)
		return
	}
	rt := c.piRuntime(profileID)
	if cwd == "" || rt.cmdLoading[cwd] || c.Ctx == nil {
		return
	}
	if rt.cmdLoading == nil {
		rt.cmdLoading = map[string]bool{}
	}
	rt.cmdLoading[cwd] = true
	finish := func(choices []model.ComposerChoice, err error) {
		c.Dispatch(func() {
			delete(rt.cmdLoading, cwd)
			keep := claudeCommandsKept
			if err != nil {
				keep = claudeCommandsFailed
				if old, ok := rt.cmdCache[cwd]; ok && len(old.Choice) > 0 {
					choices = old.Choice
				}
			}
			c.setPiCommandsForProfile(profileID, cwd, choices, keep)
		})
	}
	if c.RemoteHost() {
		cl := c.Remote
		go func() {
			var list svcproto.HostCommands
			err := cl.Call("piCommands", cwd, &list)
			finish(list.Choices, err)
		}()
		return
	}
	s, ctx := c.piSnapshotForProfile(profileID), c.Ctx
	c.goBg(func() {
		if s.Binary == "" {
			finish(nil, context.Canceled)
			return
		}
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		choices, err := piagent.ReadCommands(ctx, s, cwd)
		finish(choices, err)
	})
}

func (c *Controller) setPiCommandsForProfile(profileID, cwd string, choices []model.ComposerChoice, keep time.Duration) {
	if c.isLegacyProfile(catalog.Pi, profileID) {
		c.setPiCommands(cwd, choices, keep)
		return
	}
	rt := c.piRuntime(profileID)
	if rt.cmdCache == nil {
		rt.cmdCache = map[string]ClaudeCommandList{}
	}
	rt.cmdCache[cwd] = ClaudeCommandList{At: time.Now(), Keep: keep, Choice: choices}
	if c.CommandsChanged != nil {
		c.CommandsChanged()
	}
	uiruntime.Invalidate()
}
