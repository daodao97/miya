package desktopui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/chat/model"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// profileEditor holds inline form state for creating or editing a Profile.
// Secret values (raw command or env values) are never loaded back into UI state.
type profileEditor struct {
	open          bool
	id            string
	agent         string
	name          string
	enabled       bool
	authMode      profile.AuthMode
	providerID    string
	reuseClaudeID      string
	configDir          string
	effectiveConfigDir string
	command       string
	hasCommand    bool
	clearCommand  bool
	envLines      string
	envKeys       []string
	replaceEnv    bool
	model         string
	effort        string
	inUse         bool
	legacy        bool
	err           string
}

func newProfileEditor(v profile.View, usage profile.Usage, defaultAgent string) profileEditor {
	agentID := v.Agent
	if agentID == "" {
		agentID = textutil.FirstNonEmpty(defaultAgent, catalog.Claude)
	}
	authMode := v.AuthMode
	if authMode == "" {
		authMode = profile.AuthNative
	}
	enabled := true
	if v.ID != "" {
		enabled = v.Enabled
	}
	return profileEditor{
		open:          true,
		id:            v.ID,
		agent:         agentID,
		name:          v.Name,
		enabled:       enabled,
		authMode:      authMode,
		providerID:    v.ProviderID,
		reuseClaudeID:      v.ReuseClaudeProfileID,
		configDir:          v.ConfigDir,
		effectiveConfigDir: v.EffectiveConfigDir,
		hasCommand:    v.HasCommand,
		envKeys:       append([]string(nil), v.EnvKeys...),
		model:         v.Model,
		effort:        v.Effort,
		inUse:         usage.InUse(),
		legacy:        v.Legacy,
	}
}

func (e *profileEditor) buildEdit() (profile.Edit, error) {
	enabled := e.enabled
	out := profile.Edit{
		ID:                   e.id,
		Name:                 strings.TrimSpace(e.name),
		Agent:                e.agent,
		Enabled:              &enabled,
		AuthMode:             e.authMode,
		ProviderID:           strings.TrimSpace(e.providerID),
		ReuseClaudeProfileID: strings.TrimSpace(e.reuseClaudeID),
		ConfigDir:            strings.TrimSpace(e.configDir),
		Model:                strings.TrimSpace(e.model),
		Effort:               strings.TrimSpace(e.effort),
		ReplaceEnv:           e.replaceEnv,
	}
	if e.authMode != profile.AuthProvider {
		out.ProviderID = ""
	} else {
		out.ReuseClaudeProfileID = ""
	}
	if e.agent != catalog.Pi {
		out.ReuseClaudeProfileID = ""
	}
	if e.clearCommand {
		empty := ""
		out.Command = &empty
	} else if cmd := strings.TrimSpace(e.command); cmd != "" {
		out.Command = &cmd
	}
	if strings.TrimSpace(e.envLines) != "" || e.replaceEnv {
		envMap := map[string]string{}
		for _, line := range strings.Split(e.envLines, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			k, v, ok := strings.Cut(trimmed, "=")
			k = strings.TrimSpace(k)
			if !ok || k == "" {
				return profile.Edit{}, errors.New(tr("Environment variables must use KEY=VALUE format"))
			}
			envMap[k] = v
		}
		out.Env = envMap
	}
	return out, nil
}

func sortProfileViews(views []profile.View) {
	// Group views in catalog agent order so each agent's profiles stay together.
	order := catalog.IDs()
	slices.SortStableFunc(views, func(a, b profile.View) int {
		ia, ib := slices.Index(order, a.Agent), slices.Index(order, b.Agent)
		if ia != ib {
			return ia - ib
		}
		if a.Default != b.Default {
			if a.Default {
				return -1
			}
			return 1
		}
		if a.Archived != b.Archived {
			if !a.Archived {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}

// profileSettings renders the Agent profiles management group under Settings → Agents.
func (app *App) profileSettings() {
	ordered := slices.Clone(app.C.ProfileViews())
	sortProfileViews(ordered)
	rows := make([]func(), 0, len(ordered)+2)

	for _, v := range ordered {
		rows = append(rows, func() {
			app.profileRow(v)
		})
	}
	if len(ordered) == 0 {
		rows = append(rows, func() {
			widgets.MutedText(tr("No profiles configured yet. Add a profile to bind an agent to a separate account, config directory, or model provider."))
		})
	}
	if msg := textutil.FirstNonEmpty(app.profileActionErr, app.C.ProfileStoreError()); msg != "" {
		rows = append(rows, func() {
			ui.Text(msg).Style(s.TextColor(widgets.Danger), s.FontSize(11)).Selectable()
		})
	}

	widgets.SettingsGroupActions(
		tr("Agent profiles"),
		tr("Profiles bind an agent to a specific account, config directory, or model provider. Existing conversations, bots, and automations stay pinned to their profile even when defaults change."),
		func() {
			widgets.SmallButton(tr("Add profile"), app.profileEdit.open).Key("add-profile").OnClick(func() {
				defer app.Bump()
				app.profileActionErr = ""
				app.profileEdit = newProfileEditor(profile.View{}, profile.Usage{}, app.C.CurrentAgent())
			})
		},
		rows...,
	)

}

func (app *App) usableProfilesForAgent(agentID string) []profile.View {
	var out []profile.View
	for _, v := range app.C.ProfileViews() {
		if v.Agent == agentID && !v.Archived && v.Enabled && v.Usable {
			out = append(out, v)
		}
	}
	return out
}

func (app *App) profileDisplayName(profileID string) string {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		return ""
	}
	for _, v := range app.C.ProfileViews() {
		if v.ID == pid {
			return textutil.FirstNonEmpty(v.Name, v.ID)
		}
	}
	return pid
}

func (app *App) defaultProfileForAgent(agentID string) string {
	if defs := app.C.ProfileDefaults(); defs != nil {
		if pid := strings.TrimSpace(defs[agentID]); pid != "" {
			return pid
		}
	}
	if usable := app.usableProfilesForAgent(agentID); len(usable) > 0 {
		return usable[0].ID
	}
	return profile.LegacyID(agentID)
}

func profileAuthSummary(v profile.View) string {
	if v.AuthMode == profile.AuthProvider {
		return textutil.FirstNonEmpty(v.ProviderName, v.ProviderID, tr("Model provider"))
	}
	if v.ConfigDir != "" {
		return v.ConfigDir
	}
	return tr("Native sign-in")
}

func (app *App) profileRow(v profile.View) {
	ui.Column().Key("profile:"+v.ID).Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(7), s.Background(widgets.Bubble), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				widgets.AgentIcon(v.Agent, 16)
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text(v.Name).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(widgets.Ink))
					if v.Default {
						badge(tr("Default"))
					}
					if v.Archived {
						badge(tr("Archived"))
					} else if !v.Enabled {
						badge(tr("Disabled"))
					}
					if v.AuthMode == profile.AuthProvider {
						badge(textutil.FirstNonEmpty(v.ProviderName, v.ProviderID, tr("Model provider")))
					} else {
						badge(tr("Native sign-in"))
						if !v.Archived && v.Enabled && catalog.For(v.Agent).LoginMethod != "" {
							app.account.ensureProfileLoginChecked(v.Agent, v.ID)
							if email := app.account.profileEmail(v); email != "" {
								widgets.SmallButton(email, false).Key("account-link:"+v.ID).Tooltip(tr("View account and quota details")).OnClick(func() {
									defer app.Bump()
									app.openSettings(AccountSettingsTab)
								})
							}
						}
					}
				})
				var details []string
				details = append(details, model.AgentName(v.Agent))
				if v.Model != "" {
					details = append(details, v.Model)
				}
				if v.HasCommand {
					details = append(details, tr("Custom command"))
				}
				if len(v.EnvKeys) > 0 {
					details = append(details, fmt.Sprintf(tr("Env: %s"), strings.Join(v.EnvKeys, ", ")))
				}
				ui.Text(strings.Join(details, " · ")).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…")).Selectable()
				if dir := textutil.FirstNonEmpty(v.EffectiveConfigDir, v.ConfigDir); dir != "" {
					ui.Text(dir).Style(s.Font(widgets.MonoFont), s.FontSize(11), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…")).Selectable()
				}
				if !v.Usable && v.Reason != "" {
					ui.Text(v.Reason).Style(s.FontSize(11), s.TextColor(widgets.Danger))
				}
			})
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if !v.Default && v.Enabled && !v.Archived && v.Usable {
					widgets.SmallButton(tr("Set default"), false).Key("default:"+v.ID).OnClick(func() {
						defer app.Bump()
						app.profileActionErr = ""
						if err := app.C.SetDefaultProfile(v.Agent, v.ID); err != nil {
							app.profileActionErr = err.Error()
						}
					})
				}
				widgets.SmallButton(tr("Edit"), false).Key("edit:"+v.ID).OnClick(func() {
					defer app.Bump()
					app.profileActionErr = ""
					app.profileEdit = newProfileEditor(v, app.C.ProfileUsage(v.ID), v.Agent)
				})
				if !v.Archived {
					on := ui.NewSignal(v.Enabled)
					ui.Switch(on, "").Key("enable:"+v.ID).Label(v.Name).Style(s.NoShrink(true)).OnChange(func() {
						defer app.Bump()
						app.profileActionErr = ""
						if err := app.C.SetProfileEnabled(v.ID, on.Peek()); err != nil {
							app.profileActionErr = err.Error()
						}
					})
				}
				if !v.Legacy {
					archiveLabel := tr("Archive")
					if v.Archived {
						archiveLabel = tr("Restore")
					}
					widgets.SmallButton(archiveLabel, false).Key("archive:"+v.ID).OnClick(func() {
						defer app.Bump()
						app.profileActionErr = ""
						if err := app.C.ArchiveProfile(v.ID, !v.Archived); err != nil {
							app.profileActionErr = err.Error()
						}
					})
					widgets.SmallButton(tr("Delete"), false).Key("delete:"+v.ID).OnClick(func() {
						defer app.Bump()
						app.profileActionErr = ""
						if err := app.C.DeleteProfile(v.ID); err != nil {
							app.profileActionErr = err.Error()
							return
						}
						if app.profileEdit.id == v.ID {
							app.profileEdit = profileEditor{}
						}
					})
				}
			})
		})
	})
}

func (app *App) profileDialogView() {
	open := app.boundBool(
		func() bool { return app.profileEdit.open },
		func(v bool) {
			if !v {
				app.profileEdit = profileEditor{}
			}
		},
	)
	ui.DialogBase(open, func(backdrop, box ui.Element) {
		widgets.DialogMotion(backdrop, box)
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, 0.35)))
		box.Key("profile-form").Style(
			s.Direction(s.Vertical),
			s.Width(540),
			s.MaxWidth(s.Percent(92)),
			s.MaxHeight(s.Percent(88)),
			s.Padding(22),
			s.Gap(14),
			s.Background(widgets.Panel),
			s.BorderWidth(1),
			s.BorderColor(widgets.Border),
			s.Radius(14),
			s.Shadow(s.BoxShadow{Y: 18, Blur: 48, Color: s.RGBA(0, 0, 0, 0.22)}),
			s.TextColor(widgets.Ink),
		)
		ui.Dynamic(func() {
			app.track()
			if !app.profileEdit.open {
				return
			}
			app.profileForm()
		})
	})
}

func (app *App) profileForm() {
	e := &app.profileEdit
	title := tr("Add profile")
	if e.id != "" {
		title = tr("Edit profile")
	}
	providers := app.C.ProviderViews()
	compatibleProviders := make([]provider.View, 0, len(providers))
	for _, pv := range providers {
		if provider.Supports(e.agent, pv.Endpoints) {
			compatibleProviders = append(compatibleProviders, pv)
		}
	}
	authLocked := e.id != "" && !e.legacy && e.inUse

	ui.Row().Style(s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Text(title).Style(s.FontSize(17), s.FontWeight(600), s.Grow(1))
		widgets.ToolButton("x", tr("Close")).Key("profile-close").OnClick(func() {
			defer app.Bump()
			app.profileEdit = profileEditor{}
		})
	})

		ui.ScrollView().Key("profile-form-scroll").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(12), s.Padding(0, 2, 4, 0)).Children(func() {
				if e.id == "" {
					ui.Field(tr("Agent"), func() {
						ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
							for _, id := range catalog.IDs() {
								chosen := e.agent == id
								btn := widgets.SmallButton(model.AgentName(id), false).Key("agent-pick:" + id)
								if chosen {
									btn.Style(s.Background(widgets.Accent.Alpha(0.18)), s.BorderColor(widgets.Accent))
								}
								btn.OnClick(func() {
									defer app.Bump()
									e.agent = id
									e.providerID = ""
									if !slices.Contains(provider.Agents, id) {
										e.authMode = profile.AuthNative
									} else if e.authMode == profile.AuthProvider {
										for _, pv := range providers {
											if provider.Supports(id, pv.Endpoints) {
												e.providerID = pv.ID
												break
											}
										}
									}
								})
							}
						})
					})
				} else {
					ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
						widgets.AgentIcon(e.agent, 16)
						ui.Text(model.AgentName(e.agent)).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(widgets.Muted))
					})
				}

				ui.Field(tr("Name"), func() {
					ui.TextInput(widgets.ValueSignal(&e.name)).Placeholder(tr("e.g. Claude Work")).Key("profile-name").Style(s.Width(s.Fill))
				})

				if slices.Contains(provider.Agents, e.agent) {
					ui.Field(tr("Authentication"), func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
							ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
								nativeBtn := widgets.SmallButton(tr("Native sign-in"), authLocked).Key("auth-native")
								if e.authMode != profile.AuthProvider {
									nativeBtn.Style(s.Background(widgets.Accent.Alpha(0.18)), s.BorderColor(widgets.Accent))
								}
								nativeBtn.OnClick(func() {
									defer app.Bump()
									if !authLocked {
										e.authMode = profile.AuthNative
									}
								})
								provBtn := widgets.SmallButton(tr("Model provider"), authLocked).Key("auth-provider")
								if e.authMode == profile.AuthProvider {
									provBtn.Style(s.Background(widgets.Accent.Alpha(0.18)), s.BorderColor(widgets.Accent))
								}
								provBtn.OnClick(func() {
									defer app.Bump()
									if !authLocked {
										e.authMode = profile.AuthProvider
										if e.providerID == "" && len(compatibleProviders) > 0 {
											e.providerID = compatibleProviders[0].ID
										}
									}
								})
							})
							if authLocked {
								widgets.MutedText(tr("Auth mode and provider cannot be changed while referenced by existing conversations or tasks."))
							}
						})
					})

					if e.authMode != profile.AuthProvider && catalog.For(e.agent).LoginMethod != "" {
						desc := catalog.For(e.agent)
						ui.Field(tr("Official CLI sign-in"), func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
								if e.id != "" {
									app.account.ensureProfileLoginChecked(e.agent, e.id)
									NativeLoginCard(desc.UsageID, app.account.profileLoginState(e.id), func(action string) {
										app.account.profileLoginAction(e.agent, e.id, action)
									})
								} else {
									widgets.MutedText(tr("Save this profile first to authorize with the official CLI."))
								}
							})
						})
					}
					if e.authMode == profile.AuthProvider {
						ui.Field(tr("Model provider"), func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
								if len(compatibleProviders) == 0 {
									widgets.MutedText(tr("No compatible model provider yet. Add one in Model providers below."))
									ui.Textf(tr("needs %s"), agentAPIList(e.agent)).Style(s.FontSize(11), s.TextColor(widgets.Muted))
								} else {
									ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
										for _, pv := range compatibleProviders {
											chosen := e.providerID == pv.ID
											btn := widgets.SmallButton(pv.Name, authLocked).Key("prov-pick:" + pv.ID)
											if chosen {
												btn.Style(s.Background(widgets.Accent.Alpha(0.18)), s.BorderColor(widgets.Accent))
											}
											btn.OnClick(func() {
												defer app.Bump()
												if !authLocked {
													e.providerID = pv.ID
												}
											})
										}
									})
									widgets.MutedText(tr("Saving writes this provider's configuration into the profile's agent home settings file."))
								}
							})
						})
					}
				}

				ui.Field(tr("Config directory"), func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						if e.id != "" {
							dir := textutil.FirstNonEmpty(e.effectiveConfigDir, e.configDir)
							if dir == "" {
								dir = tr("Default")
							}
							ui.Box().Key("profile-config-dir-readonly").Style(
								s.Width(s.Fill),
								s.Padding(8, 10),
								s.Radius(8),
								s.Background(widgets.Bubble),
								s.BorderWidth(1),
								s.BorderColor(widgets.Line),
							).Children(func() {
								ui.Text(dir).Style(s.Font(widgets.MonoFont), s.FontSize(12), s.TextColor(widgets.Muted)).Selectable()
							})
						} else {
							needsDir := !e.legacy && profile.RequiresIsolatedConfigDir(e.agent)
							dirPlaceholder := tr("Optional isolated directory for this profile")
							if !e.legacy {
								dirPlaceholder = tr("Auto-generated if left blank")
							}
							ui.TextInput(widgets.ValueSignal(&e.configDir)).Placeholder(dirPlaceholder).Key("profile-config-dir").Style(s.Font(widgets.MonoFont), s.FontSize(12), s.Width(s.Fill))
							if needsDir {
								widgets.MutedText(tr("Additional profiles for this agent use an isolated config directory (auto-generated if left blank) and store credentials in files inside it instead of the system keychain."))
							}
						}
					})
				})

				cmdPlaceholder := tr("Optional CLI command override")
				if e.hasCommand {
					cmdPlaceholder = tr("Leave blank to keep existing command")
				}
				ui.Field(tr("Command override"), func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						ui.TextInput(widgets.ValueSignal(&e.command)).Placeholder(cmdPlaceholder).Key("profile-command").Style(s.Font(widgets.MonoFont), s.FontSize(12), s.Width(s.Fill))
						if e.hasCommand {
							ui.Switch(widgets.ValueSignal(&e.clearCommand), "").Key("profile-clear-cmd").Label(tr("Clear saved command"))
						}
					})
				})

				ui.Field(tr("Environment variables"), func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						if len(e.envKeys) > 0 {
							widgets.MutedText(fmt.Sprintf(tr("Saved keys (values hidden): %s"), strings.Join(e.envKeys, ", ")))
						}
						ui.TextArea(widgets.ValueSignal(&e.envLines)).Lines(2, 5).Placeholder(tr("KEY=VALUE, one per line")).Key("profile-env").Style(s.Font(widgets.MonoFont), s.FontSize(12), s.Width(s.Fill)).Label(tr("Environment variables"))
						if len(e.envKeys) > 0 {
							ui.Switch(widgets.ValueSignal(&e.replaceEnv), "").Key("profile-replace-env").Label(tr("Replace existing environment variables"))
						}
					})
				})

				modelOpts := app.profileModelOptions(e, providers)
				effortOpts := app.profileEffortOptions(e)
				ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Field(tr("Default model"), func() {
							widgets.SelectOption("profile-model", e.model, modelOpts, func(el ui.Element) {
								el.Label(tr("Default model")).Style(s.Width(s.Fill), s.FontSize(12))
							}, func(next string) {
								defer app.Bump()
								e.model = next
							})
						})
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Field(tr("Default effort"), func() {
							widgets.SelectOption("profile-effort", e.effort, effortOpts, func(el ui.Element) {
								el.Label(tr("Default effort")).Style(s.Width(s.Fill), s.FontSize(12))
							}, func(next string) {
								defer app.Bump()
								e.effort = next
							})
						})
					})
				})

				if e.err != "" {
					ui.Text(e.err).Style(s.TextColor(widgets.Danger), s.FontSize(11)).Selectable()
				}
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			ui.Box().Style(s.Grow(1))
			ui.Button(tr("Cancel")).Key("profile-cancel").OnClick(func() {
				defer app.Bump()
				app.profileEdit = profileEditor{}
			})
			ui.PrimaryButton(tr("Save")).Key("profile-save").OnClick(func() {
				defer app.Bump()
				app.saveProfile()
			})
		})
}

func (app *App) profileModelOptions(e *profileEditor, providers []provider.View) []widgets.Option[string] {
	opts := []widgets.Option[string]{{Value: "", Label: tr("Default model")}}
	seen := map[string]bool{"": true}
	add := func(val, label string) {
		val = strings.TrimSpace(val)
		if val == "" || seen[val] {
			return
		}
		seen[val] = true
		opts = append(opts, widgets.Option[string]{Value: val, Label: textutil.FirstNonEmpty(label, val)})
	}
	if e.authMode == profile.AuthProvider && e.providerID != "" {
		for _, pv := range providers {
			if pv.ID == e.providerID {
				for _, m := range pv.Models {
					add(m, m)
				}
				break
			}
		}
	} else {
		for _, opt := range app.C.AgentModels(e.agent) {
			add(opt.Value, opt.Label)
		}
	}
	if cur := strings.TrimSpace(e.model); cur != "" {
		add(cur, cur)
	}
	return opts
}

func (app *App) profileEffortOptions(e *profileEditor) []widgets.Option[string] {
	opts := []widgets.Option[string]{{Value: "", Label: tr("Default effort")}}
	seen := map[string]bool{"": true}
	add := func(val string) {
		val = strings.TrimSpace(val)
		if val == "" || seen[val] {
			return
		}
		seen[val] = true
		opts = append(opts, widgets.Option[string]{Value: val, Label: tr(val)})
	}

	agentModels := app.C.AgentModels(e.agent)
	var picked []string
	for _, opt := range agentModels {
		if opt.Value == e.model && len(opt.Efforts) > 1 {
			picked = opt.Efforts
			break
		}
	}
	if len(picked) <= 1 {
		for _, opt := range agentModels {
			if opt.Value == "" && len(opt.Efforts) > 1 {
				picked = opt.Efforts
				break
			}
		}
	}
	if len(picked) <= 1 {
		for _, opt := range agentModels {
			for _, eff := range opt.Efforts {
				if eff != "" {
					picked = append(picked, eff)
				}
			}
		}
	}
	if len(picked) == 0 {
		picked = []string{"low", "medium", "high"}
	}
	for _, eff := range picked {
		add(eff)
	}
	if cur := strings.TrimSpace(e.effort); cur != "" {
		add(cur)
	}
	return opts
}

func (app *App) saveProfile() {
	e := &app.profileEdit
	e.err = ""
	edit, err := e.buildEdit()
	if err != nil {
		e.err = err.Error()
		return
	}
	if _, err := app.C.SaveProfile(edit); err != nil {
		e.err = err.Error()
		return
	}
	app.profileEdit = profileEditor{}
	app.refreshUsage()
}
