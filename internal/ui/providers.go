package desktopui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"miya/internal/agent/provider"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// providerEditor is the form adding or changing a provider: one switch and
// base URL per API, in provider.APIs' order.
type providerEditor struct {
	open     bool
	id       string // "" adds one
	keyHint  string
	name     string
	on       []bool
	urls     []string
	key      string
	models   string // one per line
	err      string
	note     string
	fetching bool
}

func newProviderEditor(v provider.View) providerEditor {
	e := providerEditor{open: true, id: v.ID, keyHint: v.KeyHint, name: v.Name, models: strings.Join(v.Models, "\n"),
		on: make([]bool, len(provider.APIs)), urls: make([]string, len(provider.APIs))}
	for _, ep := range v.Endpoints {
		if i := slices.Index(provider.APIs, ep.API); i >= 0 {
			e.on[i], e.urls[i] = true, ep.BaseURL
		}
	}
	return e
}

func apiLabel(api provider.API) string {
	switch api {
	case provider.Responses:
		return tr("OpenAI Responses")
	case provider.Chat:
		return tr("OpenAI Chat Completions")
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
	if api == provider.Anthropic {
		return "https://api.example.com/anthropic"
	}
	return "https://api.example.com/v1"
}

// providerSettings lists the providers configured in Miya, each with a
// switch per agent, and the form that adds or edits one.
func (app *App) providerSettings() {

	views := app.C.ProviderViews()
	use := app.C.ProviderUse()
	names := map[string]string{}
	for _, a := range app.C.Agents() {
		names[a.ID] = a.Name
	}
	rows := make([]func(), 0, len(views)+2)
	for _, v := range views {
		v := v
		rows = append(rows, func() {
			// TODO(mygo 1.0): providerRow no longer takes a context: give the key to the element it makes with .Key
			app.providerRow(v, use, names)
		})
	}
	if len(views) == 0 {
		rows = append(rows, func() {
			widgets.MutedText(tr("No providers yet. Add an API key and base URL to use them in Claude Code, Codex or Pi."))
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if msg := app.C.ProviderError(); msg != "" {
		rows = append(rows, func() { ui.Text(msg).Style(s.TextColor(widgets.Danger), s.FontSize(11)).Selectable() })
	}
	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
	widgets.SettingsGroupActions(tr("Model providers"),
		tr("A provider reaches only the agents Miya starts, appended to their launch command; the CLIs' own configuration and sign-in stay as they are. Each agent uses one provider at a time, through an API it speaks: Claude Code Anthropic Messages, Codex OpenAI Responses, Pi the first the provider serves of the three. Changes apply to new turns; Codex restarts once idle."),
		func() {
			widgets.SmallButton(tr("Add provider"), app.providerEdit.open).Key("add").OnClick(func() {
				defer app.Bump()
				app.providerEdit = newProviderEditor(provider.View{})
			})
		}, rows...)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if app.providerEdit.open {
		// The form rises in under the list, without holding up its input.
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		ui.Column().Key("provider-form").Style(s.Width(s.Fill)).Style(widgets.Reveal).Children(func() {
			app.providerForm()
		})
	}
}

func (app *App) providerRow(v provider.View, use map[string]string, names map[string]string) {

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				title := v.Name
				if v.KeyHint != "" {
					title += " · ••••" + v.KeyHint
				}
				ui.Text(title).Style(s.FontSize(13), s.TextColor(widgets.Ink))
				for _, ep := range v.Endpoints {
					ui.Text(apiLabel(ep.API)+" · "+ep.BaseURL).Style(s.TextColor(widgets.Muted), s.FontSize(11), s.Font(widgets.MonoFont), s.SingleLine(true), s.Ellipsis("…")).Selectable()
				}
				if len(v.Models) > 0 {
					ui.Text(strings.Join(v.Models, ", ")).Style(s.TextColor(widgets.Muted), s.FontSize(11), s.SingleLine(true), s.Ellipsis("…"))
				}
			})
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			widgets.SmallButton(tr("Edit"), false).Key("edit").OnClick(func() {
				defer app.Bump()
				app.providerEdit = newProviderEditor(v)
			})
			widgets.SmallButton(tr("Delete"), false).Key("delete").OnClick(func() {
				defer app.Bump()
				if app.providerEdit.id == v.ID {
					app.providerEdit = providerEditor{}
				}
				if err := app.C.DeleteProvider(v.ID); err != nil {
					app.providerEdit.err = err.Error()
				}
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(24), s.Align(s.Center), s.Wrap(true)).Children(func() {
			for _, agent := range provider.Agents {
				agent := agent
				name := names[agent]
				if name == "" {
					name = agent
				}
				supported := provider.Supports(agent, v.Endpoints)
				on := use[agent] == v.ID
				ui.Row().Key("use:"+agent).Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
					// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					ui.Switch(widgets.ValueSignal(&on), "").Key("switch").Label(name).Disabled(!supported).Style(s.NoShrink(true)).OnChange(func() {
						if err := app.C.EnableProvider(agent, v.ID, on); err != nil {
							app.providerEdit.err = err.Error()
						}
					})
					color := widgets.Ink
					if !supported {
						color = widgets.Muted
					}
					ui.Text(name).Style(s.FontSize(12), s.TextColor(color), s.SingleLine(true))
					if !supported {
						ui.Textf(tr("needs %s"), agentAPIList(agent)).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.SingleLine(true))
					}
				})
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if agent := providerWithoutModels(v, use); agent != "" {
			name := names[agent]
			if name == "" {
				name = agent
			}
			ui.Textf(tr("%s uses this provider, which lists no models; add at least one."), name).Style(s.FontSize(11), s.TextColor(widgets.Danger))
		}
	})
}

// providerWithoutModels is an agent that uses v though v lists no model
// and the agent runs only listed ones (provider.NeedsModels).
func providerWithoutModels(v provider.View, use map[string]string) string {
	if len(v.Models) > 0 {
		return ""
	}
	for _, agent := range provider.Agents {
		if provider.NeedsModels(agent) && use[agent] == v.ID {
			return agent
		}
	}
	return ""
}

func (e *providerEditor) edit() provider.Edit {
	var models []string
	for _, line := range strings.FieldsFunc(e.models, func(r rune) bool { return r == '\n' || r == ',' }) {
		if m := strings.TrimSpace(line); m != "" {
			models = append(models, m)
		}
	}
	var eps []provider.Endpoint
	for i, api := range provider.APIs {
		if e.on[i] {
			eps = append(eps, provider.Endpoint{API: api, BaseURL: e.urls[i]})
		}
	}
	return provider.Edit{ID: e.id, Name: e.name, Endpoints: eps, APIKey: e.key, Models: models}
}

func (app *App) providerForm() {
	e := &app.providerEdit
	title := tr("Add provider")
	if e.id != "" {
		title = tr("Edit provider")
	}
	widgets.SettingsGroup(title, "", func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			ui.Field(tr("Name"), func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep e.name in a *ui.Signal and pass it
				ui.TextInput(widgets.ValueSignal(&e.name)).Placeholder(tr("My provider")).Key("name").Style(s.Width(s.Fill))
			})
			widgets.SettingLabel(tr("Base URL"), tr("Turn on each API the provider serves, with its base URL."))
			for i, api := range provider.APIs {
				i, api := i, api
				ui.Column().Key("api:"+string(api)).Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep e.on[i] in a *ui.Signal and pass it
					// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
					ui.Switch(widgets.ValueSignal(&e.on[i]), "").Key("on").Label(apiLabel(api))
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if e.on[i] {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep e.urls[i] in a *ui.Signal and pass it
						ui.TextInput(widgets.ValueSignal(&e.urls[i])).Placeholder(apiPlaceholder(api)).Key("url").Label(apiLabel(api)).Style(s.Font(widgets.MonoFont), s.FontSize(12), s.Width(s.Fill))
					}
				})
			}
			keyHint := tr("API key")
			if e.keyHint != "" {
				keyHint = fmt.Sprintf(tr("Leave blank to keep ••••%s"), e.keyHint)
			}
			ui.Field(tr("API key"), func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep e.key in a *ui.Signal and pass it
				ui.TextInput(widgets.ValueSignal(&e.key)).Password(true).Placeholder(keyHint).Key("key").Style(s.Font(widgets.MonoFont), s.FontSize(12), s.Width(s.Fill))
			})
			ui.Field(tr("Models"), func() {
				// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep e.models in a *ui.Signal and pass it
				ui.TextArea(widgets.ValueSignal(&e.models)).Lines(2, 8).Placeholder(tr("One model ID per line; the first is the default")).Key("models").Style(s.Width(s.Fill)).Label(tr("Models"))
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if e.err != "" {
				ui.Text(e.err).Style(s.TextColor(widgets.Danger), s.FontSize(11)).Selectable()
			} else if e.note != "" {
				ui.Text(e.note).Style(s.TextColor(widgets.Muted), s.FontSize(11))
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				fetchLabel := tr("Fetch models")
				if e.fetching {
					fetchLabel = tr("Fetching…")
				}
				ui.Button(fetchLabel).Key("fetch").Disabled(e.fetching).OnClick(func() {
					defer app.Bump()
					app.fetchProviderModels()
				})
				ui.Box().Style(s.Grow(1))
				// TODO(mygo 1.0): this handler changes app.providerEdit, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(tr("Cancel")).Key("cancel").OnClick(func() {
					defer app.Bump()
					app.providerEdit = providerEditor{}
				})
				ui.PrimaryButton(tr("Save")).Key("save").OnClick(func() {
					defer app.Bump()
					app.saveProvider()
				})
			})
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
