package nsui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/chat/model"
	"miya/internal/nswidgets"
	"miya/internal/textutil"
)

func sortProfileViews(views []profile.View) {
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

func profileAuthSummary(v profile.View) string {
	if v.AuthMode == profile.AuthProvider {
		return textutil.FirstNonEmpty(v.ProviderName, v.ProviderID, tr("Model provider"))
	}
	if v.ConfigDir != "" {
		return v.ConfigDir
	}
	return tr("Native sign-in")
}

func profileSettingsGroup(cx *core.Scope, c Host) ui.SettingsGroup {
	editing := core.NewSignal[*profile.View](cx, nil)
	errText := core.NewSignal(cx, "")
	return ui.SettingsGroup{
		ID:    "profiles",
		Title: tr("Agent profiles"),
		Actions: []core.Node{
			ui.Button{
				TestID:  "profile-add",
				Text:    tr("Add profile"),
				Icon:    nswidgets.IconOf("plus"),
				Variant: ui.ButtonSecondary,
				OnPress: func() {
					errText.Set("")
					editing.Set(&profile.View{Agent: textutil.FirstNonEmpty(c.CurrentAgent(), catalog.Claude), Enabled: true, AuthMode: profile.AuthNative})
				},
			},
		},
		Items: []ui.SettingsItem{{
			ID: "profiles-list",
			Content: core.Dynamic(func(cx *core.Scope) core.Node {
				colors := nswidgets.ColorsOf(cx)
				if draft := editing.Get(); draft != nil {
					return profileForm(cx, c, *draft, func() {
						errText.Set("")
						editing.Set(nil)
					})
				}
				ordered := slices.Clone(Live(c.ProfileViews)())
				sortProfileViews(ordered)
				nodes := []core.Node{
					settingsText(cx, func() string {
						return tr("Profiles bind an agent to a specific account, config directory, or model provider. Existing conversations, bots, and automations stay pinned to their profile even when defaults change.")
					}),
				}
				if msg := textutil.FirstNonEmpty(errText.Get(), Live(c.ProfileStoreError)()); msg != "" {
					nodes = append(nodes, core.Text{
						Content:    msg,
						Selectable: core.SelectableOn,
						StyleFunc:  func() core.Style { return core.Style{FontSize: 12, Color: colors.Danger()} },
					})
				}
				if len(ordered) == 0 {
					nodes = append(nodes, settingsText(cx, func() string {
						return tr("No profiles configured yet. Add a profile to bind an agent to a separate account, config directory, or model provider.")
					}))
				}
				for _, v := range ordered {
					v := v
					nodes = append(nodes, profileRow(cx, c, v, errText, func() {
						errText.Set("")
						cp := v
						editing.Set(&cp)
					}))
				}
				return settingsColumn(nodes...)
			}),
		}},
	}
}

func profileBadge(cx *core.Scope, text string) core.Node {
	colors := nswidgets.ColorsOf(cx)
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 6, Background: colors.Subtle()}
		},
		Children: []core.Node{
			core.Text{Content: text, StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.Muted()} }},
		},
	}
}

func profileRow(cx *core.Scope, c Host, v profile.View, errText *core.Signal[string], onEdit func()) core.Node {
	colors := nswidgets.ColorsOf(cx)
	badges := []core.Node{
		core.Text{Content: textutil.FirstNonEmpty(v.Name, v.ID), Style: core.Style{FontSize: 13, FontWeight: ui.Semibold}},
	}
	if v.Default {
		badges = append(badges, profileBadge(cx, tr("Default")))
	}
	if v.Archived {
		badges = append(badges, profileBadge(cx, tr("Archived")))
	} else if !v.Enabled {
		badges = append(badges, profileBadge(cx, tr("Disabled")))
	}
	if v.AuthMode == profile.AuthProvider {
		badges = append(badges, profileBadge(cx, textutil.FirstNonEmpty(v.ProviderName, v.ProviderID, tr("Model provider"))))
	} else {
		badges = append(badges, profileBadge(cx, tr("Native sign-in")))
	}
	details := []string{model.AgentName(v.Agent)}
	if v.Model != "" {
		details = append(details, v.Model)
	}
	if v.HasCommand {
		details = append(details, tr("Custom command"))
	}
	if len(v.EnvKeys) > 0 {
		details = append(details, fmt.Sprintf(tr("Env: %s"), strings.Join(v.EnvKeys, ", ")))
	}
	meta := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6}, Children: badges},
		core.Text{Content: strings.Join(details, " · "), Selectable: core.SelectableOn, StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.Muted()} }},
	}
	if dir := textutil.FirstNonEmpty(v.EffectiveConfigDir, v.ConfigDir); dir != "" {
		meta = append(meta, core.Text{Content: dir, Selectable: core.SelectableOn, StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.Muted()} }})
	}
	if !v.Usable && v.Reason != "" {
		meta = append(meta, core.Text{Content: v.Reason, StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.Danger()} }})
	}

	var actions []core.Node
	if !v.Default && v.Enabled && !v.Archived && v.Usable {
		actions = append(actions, settingsButton("profile-default-"+v.ID, tr("Set default"), func() {
			errText.Set("")
			if err := c.SetDefaultProfile(v.Agent, v.ID); err != nil {
				errText.Set(err.Error())
			}
		}, nil))
	}
	actions = append(actions, settingsButton("profile-edit-"+v.ID, tr("Edit"), onEdit, nil))
	if !v.Archived {
		actions = append(actions, settingsToggle("profile-enable-"+v.ID, v.Name, func() bool { return v.Enabled }, func(on bool) {
			errText.Set("")
			if err := c.SetProfileEnabled(v.ID, on); err != nil {
				errText.Set(err.Error())
			}
		}, nil))
	}
	if !v.Legacy {
		archiveLabel := tr("Archive")
		if v.Archived {
			archiveLabel = tr("Restore")
		}
		actions = append(actions, settingsButton("profile-archive-"+v.ID, archiveLabel, func() {
			errText.Set("")
			if err := c.ArchiveProfile(v.ID, !v.Archived); err != nil {
				errText.Set(err.Error())
			}
		}, nil))
		actions = append(actions, settingsButton("profile-delete-"+v.ID, tr("Delete"), func() {
			errText.Set("")
			if err := c.DeleteProfile(v.ID); err != nil {
				errText.Set(err.Error())
			}
		}, nil))
	}

	return core.View{
		TestID:    "profile-row-" + v.ID,
		StyleFunc: nswidgets.CardStyle(cx),
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{Width: core.Pt(28), Height: core.Pt(28), FlexShrink: core.NoShrink, CornerRadius: 7, Background: colors.Subtle(), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
					},
					Children: []core.Node{nswidgets.AgentIcon(v.Agent, 16)},
				},
				core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 3}, Children: meta},
			}},
			settingsActions(actions...),
		},
	}
}

func profileForm(cx *core.Scope, c Host, v profile.View, done func()) core.Node {
	colors := nswidgets.ColorsOf(cx)
	agentID := core.NewSignal(cx, textutil.FirstNonEmpty(v.Agent, catalog.Claude))
	name := core.NewSignal(cx, v.Name)
	authMode := core.NewSignal(cx, func() profile.AuthMode {
		if v.AuthMode != "" {
			return v.AuthMode
		}
		return profile.AuthNative
	}())
	providerID := core.NewSignal(cx, v.ProviderID)
	configDir := core.NewSignal(cx, v.ConfigDir)
	command := core.NewSignal(cx, "")
	clearCmd := core.NewSignal(cx, false)
	envLines := core.NewSignal(cx, "")
	replaceEnv := core.NewSignal(cx, false)
	modelSig := core.NewSignal(cx, v.Model)
	effortSig := core.NewSignal(cx, v.Effort)
	errText := core.NewSignal(cx, "")

	title := tr("Add profile")
	if v.ID != "" {
		title = tr("Edit profile")
	}

	save := func() {
		errText.Set("")
		enabled := true
		if v.ID != "" {
			enabled = v.Enabled
		}
		edit := profile.Edit{
			ID:         v.ID,
			Name:       strings.TrimSpace(name.GetUntracked()),
			Agent:      agentID.GetUntracked(),
			Enabled:    &enabled,
			AuthMode:   authMode.GetUntracked(),
			ProviderID: strings.TrimSpace(providerID.GetUntracked()),
			ConfigDir:  strings.TrimSpace(configDir.GetUntracked()),
			Model:      strings.TrimSpace(modelSig.GetUntracked()),
			Effort:     strings.TrimSpace(effortSig.GetUntracked()),
			ReplaceEnv: replaceEnv.GetUntracked(),
		}
		if edit.AuthMode != profile.AuthProvider {
			edit.ProviderID = ""
		}
		if clearCmd.GetUntracked() {
			empty := ""
			edit.Command = &empty
		} else if cmd := strings.TrimSpace(command.GetUntracked()); cmd != "" {
			edit.Command = &cmd
		}
		rawEnv := envLines.GetUntracked()
		if strings.TrimSpace(rawEnv) != "" || edit.ReplaceEnv {
			envMap := map[string]string{}
			for _, line := range strings.Split(rawEnv, "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" {
					continue
				}
				k, val, ok := strings.Cut(trimmed, "=")
				k = strings.TrimSpace(k)
				if !ok || k == "" {
					errText.Set(errors.New(tr("Environment variables must use KEY=VALUE format")).Error())
					return
				}
				envMap[k] = val
			}
			edit.Env = envMap
		}
		if _, err := c.SaveProfile(edit); err != nil {
			errText.Set(err.Error())
			return
		}
		done()
	}

	return autoCard(cx,
		settingsSectionTitle(title),
		core.Dynamic(func(cx *core.Scope) core.Node {
			curAgent := agentID.Get()
			curAuth := authMode.Get()
			providers := Live(c.ProviderViews)()
			var compatible []provider.View
			for _, pv := range providers {
				if provider.Supports(curAgent, pv.Endpoints) {
					compatible = append(compatible, pv)
				}
			}

			var nodes []core.Node
			if v.ID == "" {
				var agentOpts []ui.Option[string]
				for _, id := range catalog.IDs() {
					agentOpts = append(agentOpts, ui.Option[string]{Value: id, Label: model.AgentName(id)})
				}
				nodes = append(nodes, ui.FormRow{
					Title: tr("Agent"),
					Control: settingsSelect{
						TestID:  "profile-agent",
						Label:   tr("Agent"),
						Options: agentOpts,
						Value:   agentID.Get,
						OnChange: func(next string) {
							agentID.Set(next)
							providerID.Set("")
							if !slices.Contains(provider.Agents, next) {
								authMode.Set(profile.AuthNative)
							}
						},
					},
				})
			} else {
				nodes = append(nodes, core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						nswidgets.AgentIcon(curAgent, 16),
						core.Text{Content: model.AgentName(curAgent), StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: colors.Muted()} }},
					},
				})
			}

			nodes = append(nodes, settingsInlineField(tr("Name"), ui.Input{
				TestID: "profile-name", Label: tr("Name"), Placeholder: tr("e.g. Claude Work"),
				Value: name.Get, OnChange: name.Set,
			}))

			if slices.Contains(provider.Agents, curAgent) {
				nodes = append(nodes, ui.FormRow{
					Title: tr("Authentication"),
					Control: settingsSelect{
						TestID: "profile-auth-mode",
						Label:  tr("Authentication"),
						Options: []ui.Option[string]{
							{Value: string(profile.AuthNative), Label: tr("Native sign-in")},
							{Value: string(profile.AuthProvider), Label: tr("Model provider")},
						},
						Value: func() string { return string(authMode.Get()) },
						OnChange: func(next string) {
							m := profile.AuthMode(next)
							authMode.Set(m)
							if m == profile.AuthProvider && providerID.GetUntracked() == "" && len(compatible) > 0 {
								providerID.Set(compatible[0].ID)
							}
						},
					},
				})
				if curAuth == profile.AuthProvider {
					if len(compatible) == 0 {
						nodes = append(nodes, settingsText(cx, func() string {
							return tr("No compatible model provider yet. Add one in Model providers below.")
						}))
					} else {
						var pOpts []ui.Option[string]
						for _, pv := range compatible {
							pOpts = append(pOpts, ui.Option[string]{Value: pv.ID, Label: pv.Name})
						}
						nodes = append(nodes, ui.FormRow{
							Title: tr("Model provider"),
							Control: settingsSelect{
								TestID:   "profile-provider",
								Label:    tr("Model provider"),
								Options:  pOpts,
								Value:    providerID.Get,
								OnChange: providerID.Set,
							},
						})
					}
				}
			}

			if v.ID != "" {
				dir := textutil.FirstNonEmpty(v.EffectiveConfigDir, v.ConfigDir, tr("Default"))
				nodes = append(nodes, settingsField(tr("Config directory"), core.Text{
					Content:    dir,
					Selectable: core.SelectableOn,
					StyleFunc:  func() core.Style { return core.Style{FontSize: 12, Color: colors.Muted()} },
				}))
			} else {
				placeholder := tr("Auto-generated if left blank")
				nodes = append(nodes, settingsField(tr("Config directory"), ui.Input{
					TestID: "profile-config-dir", Label: tr("Config directory"), Placeholder: placeholder,
					Value: configDir.Get, OnChange: configDir.Set,
				}))
			}

			cmdPlaceholder := tr("Optional CLI command override")
			if v.HasCommand {
				cmdPlaceholder = tr("Leave blank to keep existing command")
			}
			nodes = append(nodes, settingsField(tr("Command override"), ui.Input{
				TestID: "profile-command", Label: tr("Command override"), Placeholder: cmdPlaceholder,
				Value: command.Get, OnChange: command.Set,
			}))
			if v.HasCommand {
				nodes = append(nodes, ui.FormRow{
					Title:   tr("Clear saved command"),
					Control: settingsToggle("profile-clear-cmd", tr("Clear saved command"), clearCmd.Get, clearCmd.Set, nil),
				})
			}

			if len(v.EnvKeys) > 0 {
				nodes = append(nodes, settingsText(cx, func() string {
					return fmt.Sprintf(tr("Saved keys (values hidden): %s"), strings.Join(v.EnvKeys, ", "))
				}))
			}
			nodes = append(nodes, settingsField(tr("Environment variables"), ui.Input{
				TestID: "profile-env", Label: tr("Environment variables"), Placeholder: tr("KEY=VALUE, one per line"),
				Multiline: true, Value: envLines.Get, OnChange: envLines.Set,
			}))
			if len(v.EnvKeys) > 0 {
				nodes = append(nodes, ui.FormRow{
					Title:   tr("Replace existing environment variables"),
					Control: settingsToggle("profile-replace-env", tr("Replace existing environment variables"), replaceEnv.Get, replaceEnv.Set, nil),
				})
			}

			modelOpts := profileModelOptions(c, curAgent, curAuth, providerID.Get(), modelSig.Get(), providers)
			effortOpts := profileEffortOptions(c, curAgent, modelSig.Get(), effortSig.Get())
			nodes = append(nodes,
				ui.FormRow{
					Title:   tr("Default model"),
					Control: settingsSelect{TestID: "profile-model", Label: tr("Default model"), Options: modelOpts, Value: modelSig.Get, OnChange: modelSig.Set},
				},
				ui.FormRow{
					Title:   tr("Default effort"),
					Control: settingsSelect{TestID: "profile-effort", Label: tr("Default effort"), Options: effortOpts, Value: effortSig.Get, OnChange: effortSig.Set},
				},
			)
			return settingsColumn(nodes...)
		}),
		core.Show{When: func() bool { return errText.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.Text{ContentFunc: errText.Get, Selectable: core.SelectableOn, StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: colors.Danger()} }}
		}},
		settingsFormActions(
			settingsButton("profile-cancel", tr("Cancel"), done, nil),
			ui.Button{TestID: "profile-save", Text: tr("Save"), OnPress: save},
		),
	)
}

func profileModelOptions(c Host, agentID string, authMode profile.AuthMode, providerID, current string, providers []provider.View) []ui.Option[string] {
	opts := []ui.Option[string]{{Value: "", Label: tr("Default model")}}
	seen := map[string]bool{"": true}
	add := func(val, label string) {
		val = strings.TrimSpace(val)
		if val == "" || seen[val] {
			return
		}
		seen[val] = true
		opts = append(opts, ui.Option[string]{Value: val, Label: textutil.FirstNonEmpty(label, val)})
	}
	if authMode == profile.AuthProvider && providerID != "" {
		for _, pv := range providers {
			if pv.ID == providerID {
				for _, m := range pv.Models {
					add(m, m)
				}
				break
			}
		}
	} else {
		for _, opt := range c.AgentModels(agentID) {
			add(opt.Value, opt.Label)
		}
	}
	if cur := strings.TrimSpace(current); cur != "" {
		add(cur, cur)
	}
	return opts
}

func profileEffortOptions(c Host, agentID, selectedModel, current string) []ui.Option[string] {
	opts := []ui.Option[string]{{Value: "", Label: tr("Default effort")}}
	seen := map[string]bool{"": true}
	add := func(val string) {
		val = strings.TrimSpace(val)
		if val == "" || seen[val] {
			return
		}
		seen[val] = true
		opts = append(opts, ui.Option[string]{Value: val, Label: tr(val)})
	}
	agentModels := c.AgentModels(agentID)
	var picked []string
	for _, opt := range agentModels {
		if opt.Value == selectedModel && len(opt.Efforts) > 1 {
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
	if len(picked) == 0 {
		picked = []string{"low", "medium", "high"}
	}
	for _, eff := range picked {
		add(eff)
	}
	if cur := strings.TrimSpace(current); cur != "" {
		add(cur)
	}
	return opts
}
