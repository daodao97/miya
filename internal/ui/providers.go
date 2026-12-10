package desktopui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/textutil"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// providerEditor is the form adding or changing a provider: one base URL and
// one or more supported API protocols.
type providerEditor struct {
	open     bool
	id       string // "" adds one
	keyHint  string
	name     string
	apis     []bool
	baseURL  string
	key      string
	models   string // one per line
	err      string
	note     string
	fetching bool
}

func newProviderEditor(v provider.View) providerEditor {
	e := providerEditor{
		open:    true,
		id:      v.ID,
		keyHint: v.KeyHint,
		name:    v.Name,
		apis:    make([]bool, len(provider.APIs)),
		models:  strings.Join(v.Models, "\n"),
	}
	if len(v.Endpoints) > 0 {
		e.baseURL = v.Endpoints[0].BaseURL
		for _, ep := range v.Endpoints {
			if i := slices.Index(provider.APIs, ep.API); i >= 0 {
				e.apis[i] = true
			}
		}
	} else if len(e.apis) > 0 {
		e.apis[0] = true
	}
	return e
}

func apiLabel(api provider.API) string {
	switch api {
	case provider.Responses:
		return tr("OpenAI Responses")
	case provider.Chat:
		return tr("OpenAI Chat Completions")
	case provider.Gemini:
		return tr("Google Gemini")
	}
	return tr("Anthropic Messages")
}

// agentAPIList names the APIs agent can reach a provider through.
func agentAPIList(agent string) string {
	var labels []string
	for _, api := range provider.AgentAPIs(agent) {
		labels = append(labels, apiLabel(api))
	}
	return strings.Join(labels, " / ")
}

func apiPlaceholder(api provider.API) string {
	switch api {
	case provider.Anthropic:
		return "https://api.example.com/anthropic"
	case provider.Gemini:
		return "https://generativelanguage.googleapis.com/v1beta"
	}
	return "https://api.example.com/v1"
}

// providerSettings lists the providers configured in Miya and the form that
// adds or edits one. Binding a provider to an agent happens in Agent profiles.
func (app *App) providerSettings() {
	views := app.C.ProviderViews()
	use := app.C.ProviderUse()
	profiles := app.C.ProfileViews()
	names := map[string]string{}
	for _, a := range app.C.Agents() {
		names[a.ID] = a.Name
	}
	rows := make([]func(), 0, len(views)+3)
	for _, v := range views {
		v := v
		rows = append(rows, func() {
			app.providerRow(v, use, names, profiles)
		})
	}
	if len(views) == 0 {
		rows = append(rows, func() {
			widgets.MutedText(tr("No providers yet. Add an API key and base URL to use them in Claude Code, Codex or Pi."))
		})
	}
	if msg := app.C.ProviderError(); msg != "" {
		rows = append(rows, func() { ui.Text(msg).Style(s.TextColor(widgets.Danger), s.FontSize(11)).Selectable() })
	}
	if app.providerRowErr != "" {
		msg := app.providerRowErr
		rows = append(rows, func() { ui.Text(msg).Style(s.TextColor(widgets.Danger), s.FontSize(11)).Selectable() })
	}
	widgets.SettingsGroupActions(tr("Model providers"),
		tr("Providers define reusable API endpoints, keys, and model lists. Bind a provider to a profile in Agent profiles above to write its configuration into that profile's agent home directory. Supported APIs: Claude Code Anthropic Messages, Codex OpenAI Responses, Antigravity Google Gemini, Pi any of the four."),
		func() {
			widgets.SmallButton(tr("Add provider"), app.providerEdit.open).Key("add").OnClick(func() {
				defer app.Bump()
				app.providerRowErr = ""
				app.providerEdit = newProviderEditor(provider.View{})
			})
		}, rows...)
}

func (app *App) providerRow(v provider.View, use map[string]string, names map[string]string, profiles []profile.View) {
	var activeRefs, archivedRefs []string
	for _, p := range profiles {
		if p.AuthMode != profile.AuthProvider || p.ProviderID != v.ID {
			continue
		}
		label := textutil.FirstNonEmpty(p.Name, p.ID)
		if p.Archived {
			archivedRefs = append(archivedRefs, label)
		} else {
			activeRefs = append(activeRefs, label)
		}
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				title := v.Name
				if v.KeyHint != "" {
					title += " · ••••" + v.KeyHint
				}
				ui.Text(title).Style(s.FontSize(13), s.TextColor(widgets.Ink))
				for _, line := range providerEndpointLines(v.Endpoints) {
					ui.Text(line).Style(s.TextColor(widgets.Muted), s.FontSize(11), s.Font(widgets.MonoFont), s.SingleLine(true), s.Ellipsis("…")).Selectable()
				}
				if len(v.Models) > 0 {
					ui.Text(strings.Join(v.Models, ", ")).Style(s.TextColor(widgets.Muted), s.FontSize(11), s.SingleLine(true), s.Ellipsis("…"))
				}
				if len(activeRefs) > 0 {
					ui.Textf(tr("Used by profiles: %s"), strings.Join(activeRefs, ", ")).Style(s.TextColor(widgets.Muted), s.FontSize(11), s.SingleLine(true), s.Ellipsis("…"))
				}
				if len(archivedRefs) > 0 {
					ui.Textf(tr("Archived profiles: %s"), strings.Join(archivedRefs, ", ")).Style(s.TextColor(widgets.Faint), s.FontSize(11), s.SingleLine(true), s.Ellipsis("…"))
				}
			})
			widgets.SmallButton(tr("Edit"), false).Key("edit").OnClick(func() {
				defer app.Bump()
				app.providerRowErr = ""
				app.providerEdit = newProviderEditor(v)
			})
			widgets.SmallButton(tr("Delete"), false).Key("delete").OnClick(func() {
				defer app.Bump()
				app.providerRowErr = ""
				if err := app.C.DeleteProvider(v.ID); err != nil {
					app.providerRowErr = err.Error()
					return
				}
				if app.providerEdit.id == v.ID {
					app.providerEdit = providerEditor{}
				}
			})
		})
		if target := providerWithoutModels(v, use, names, profiles); target != "" {
			ui.Textf(tr("%s uses this provider, which lists no models; add at least one."), target).Style(s.FontSize(11), s.TextColor(widgets.Danger))
		}
	})
}

// providerWithoutModels returns a profile (or agent when profiles are absent)
// that uses v though v lists no models and the agent runs only listed ones
// (provider.NeedsModels).
func providerWithoutModels(v provider.View, use map[string]string, names map[string]string, profiles []profile.View) string {
	if len(v.Models) > 0 {
		return ""
	}
	if len(profiles) > 0 {
		for _, p := range profiles {
			if !p.Archived && p.Enabled && p.AuthMode == profile.AuthProvider && p.ProviderID == v.ID && provider.NeedsModels(p.Agent) {
				return textutil.FirstNonEmpty(p.Name, p.ID)
			}
		}
		return ""
	}
	for _, agent := range provider.Agents {
		if provider.NeedsModels(agent) && use[agent] == v.ID {
			if name := names[agent]; name != "" {
				return name
			}
			return agent
		}
	}
	return ""
}

// providerEndpointLines groups endpoints sharing the same BaseURL onto a
// single summary line so multi-protocol providers stay compact.
func providerEndpointLines(eps []provider.Endpoint) []string {
	type group struct {
		url    string
		labels []string
	}
	var groups []group
	for _, ep := range eps {
		label := apiLabel(ep.API)
		idx := -1
		for i := range groups {
			if groups[i].url == ep.BaseURL {
				idx = i
				break
			}
		}
		if idx >= 0 {
			groups[idx].labels = append(groups[idx].labels, label)
		} else {
			groups = append(groups, group{url: ep.BaseURL, labels: []string{label}})
		}
	}
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		out = append(out, strings.Join(g.labels, " / ")+" · "+g.url)
	}
	return out
}

func (e *providerEditor) edit() provider.Edit {
	var models []string
	for _, line := range strings.FieldsFunc(e.models, func(r rune) bool { return r == '\n' || r == ',' }) {
		if m := strings.TrimSpace(line); m != "" {
			models = append(models, m)
		}
	}
	var eps []provider.Endpoint
	if u := strings.TrimSpace(e.baseURL); u != "" {
		for i, api := range provider.APIs {
			if i < len(e.apis) && e.apis[i] {
				eps = append(eps, provider.Endpoint{API: api, BaseURL: u})
			}
		}
	}
	return provider.Edit{ID: e.id, Name: e.name, Endpoints: eps, APIKey: e.key, Models: models}
}

func (e *providerEditor) primaryAPI() provider.API {
	for i, api := range provider.APIs {
		if i < len(e.apis) && e.apis[i] {
			return api
		}
	}
	return provider.Anthropic
}

func (app *App) providerDialogView() {
	open := app.boundBool(
		func() bool { return app.providerEdit.open },
		func(v bool) {
			if !v {
				app.providerEdit = providerEditor{}
			}
		},
	)
	ui.DialogBase(open, func(backdrop, box ui.Element) {
		widgets.DialogMotion(backdrop, box)
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, 0.35)))
		box.Key("provider-form").Style(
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
			if !app.providerEdit.open {
				return
			}
			app.providerForm()
		})
	})
}

func (app *App) providerForm() {
	e := &app.providerEdit
	if len(e.apis) != len(provider.APIs) {
		next := make([]bool, len(provider.APIs))
		copy(next, e.apis)
		if !slices.Contains(next, true) && len(next) > 0 {
			next[0] = true
		}
		e.apis = next
	}
	title := tr("Add provider")
	if e.id != "" {
		title = tr("Edit provider")
	}

	ui.Row().Style(s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Text(title).Style(s.FontSize(17), s.FontWeight(600), s.Grow(1))
		widgets.ToolButton("x", tr("Close")).Key("provider-close").OnClick(func() {
			defer app.Bump()
			app.providerEdit = providerEditor{}
		})
	})

		ui.ScrollView().Key("provider-form-scroll").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(12), s.Padding(0, 2, 4, 0)).Children(func() {
				ui.Field(tr("Name"), func() {
					ui.TextInput(widgets.ValueSignal(&e.name)).Placeholder(tr("My provider")).Key("name").Style(s.Width(s.Fill))
				})
				ui.Field(tr("API protocol"), func() {
					ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
						for i, api := range provider.APIs {
							i, api := i, api
							selected := e.apis[i]
							label := apiLabel(api)
							if selected {
								label = "✓ " + label
							}
							btn := widgets.SmallButton(label, false).Key("api:" + string(api)).Label(apiLabel(api))
							if selected {
								btn.Style(s.Background(widgets.Accent.Alpha(0.18)), s.BorderColor(widgets.Accent))
							}
							btn.OnClick(func() {
								defer app.Bump()
								e.apis[i] = !e.apis[i]
							})
						}
					})
				})
				ui.Field(tr("Base URL"), func() {
					ui.TextInput(widgets.ValueSignal(&e.baseURL)).Placeholder(apiPlaceholder(e.primaryAPI())).Key("url").Label(tr("Base URL")).Style(s.Font(widgets.MonoFont), s.FontSize(12), s.Width(s.Fill))
				})
				keyHint := tr("API key")
				if e.keyHint != "" {
					keyHint = fmt.Sprintf(tr("Leave blank to keep ••••%s"), e.keyHint)
				}
				ui.Field(tr("API key"), func() {
					ui.TextInput(widgets.ValueSignal(&e.key)).Password(true).Placeholder(keyHint).Key("key").Style(s.Font(widgets.MonoFont), s.FontSize(12), s.Width(s.Fill))
				})
				ui.Field(tr("Models"), func() {
					ui.TextArea(widgets.ValueSignal(&e.models)).Lines(2, 8).Placeholder(tr("One model ID per line; the first is the default")).Key("models").Style(s.Width(s.Fill)).Label(tr("Models"))
				})
				if e.err != "" {
					ui.Text(e.err).Style(s.TextColor(widgets.Danger), s.FontSize(11)).Selectable()
				} else if e.note != "" {
					ui.Text(e.note).Style(s.TextColor(widgets.Muted), s.FontSize(11))
				}
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			fetchLabel := tr("Fetch models")
			if e.fetching {
				fetchLabel = tr("Fetching…")
			}
			ui.Button(fetchLabel).Key("fetch").Disabled(e.fetching).OnClick(func() {
				defer app.Bump()
				app.fetchProviderModels()
			})
			ui.Box().Style(s.Grow(1))
			ui.Button(tr("Cancel")).Key("cancel").OnClick(func() {
				defer app.Bump()
				app.providerEdit = providerEditor{}
			})
			ui.PrimaryButton(tr("Save")).Key("save").OnClick(func() {
				defer app.Bump()
				app.saveProvider()
			})
		})
}

func (app *App) saveProvider() {
	e := &app.providerEdit
	e.err = ""
	if err := app.C.SaveProvider(e.edit()); err != nil {
		e.err = err.Error()
		return
	}
	app.providerEdit = providerEditor{}
}

func (app *App) fetchProviderModels() {
	e := &app.providerEdit
	edit := e.edit()
	e.fetching, e.err, e.note = true, "", ""
	fetch := app.C.ProviderModelsFetch(edit)
	uiruntime.GoAsync(func() {
		models, err := fetch(context.Background())
		app.C.Dispatch(func() {
			f := &app.providerEdit
			f.fetching = false
			if err != nil {
				f.err = err.Error()
				return
			}
			if len(models) == 0 {
				f.note = tr("The provider answered but listed no models; enter them by hand.")
				return
			}
			// the models already entered stay first, in their order
			kept := edit.Models
			for _, m := range models {
				if !slices.Contains(kept, m) {
					kept = append(kept, m)
				}
			}
			f.models = strings.Join(kept, "\n")
			f.note = fmt.Sprintf(tr("Connected. %d models found; remove the ones you don't use."), len(models))
		})
	})
}
