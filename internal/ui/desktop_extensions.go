package desktopui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/agent/extensions"
	"miya/internal/widgets"
)

type extensionState struct {
	list           *extensions.List
	busy           bool
	message, query string
	pending        *extensionConfirmation
	deleting       *extensionDeletion
}

type extensionDeletion struct {
	kind     extensions.Kind
	name     string
	targets  []extensions.DeleteTarget
	selected []bool
}

type extensionConfirmation struct {
	kind        extensions.Kind
	name, agent string
	shared      bool
}

func (st *extensionState) invalidate() {
	if !st.busy {
		st.list = nil
		st.deleting = nil
		st.pending = nil
		st.message = ""
	}
}

func (app *App) updateExtensions(change func() error) {
	st := &app.extensions
	if st.busy {
		return
	}
	st.busy = true
	st.deleting = nil
	st.pending = nil
	st.message = ""
	app.Bump()
	go func() {
		err := change()
		list := extensions.Scan()
		app.C.Dispatch(func() {
			st.list = &list
			st.busy = false
			switch {
			case errors.Is(err, extensions.ErrLinkedSkill):
				st.message = tr("Another agent links to this skill. Remove its link first or select both copies.")
			case errors.Is(err, extensions.ErrPartialDelete):
				st.message = tr("Some skills could not be moved to the Trash. Check the refreshed list.")
			case errors.Is(err, extensions.ErrAmbiguous):
				st.message = tr("Agents have different settings for this server. Configure it in the target agent and refresh.")
			case errors.Is(err, extensions.ErrAmbiguousSkill):
				st.message = tr("Multiple sources provide this skill. Install it in the target agent and refresh.")
			case errors.Is(err, extensions.ErrConflict):
				st.message = tr("Configuration changed. Check the refreshed list and try again.")
			case errors.Is(err, extensions.ErrUnsupported):
				st.message = tr("This configuration cannot be changed here.")
			case err != nil:
				st.message = tr("Could not update the extension. Check file permissions and try again.")
			}
			app.Bump()
		})
	}()
}

func (app *App) extensionSettings(onlySkills bool) {
	st := &app.extensions
	if st.list == nil {
		list := extensions.Scan()
		st.list = &list
	}
	list := st.list
	app.extensionDeleteDialog()
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		widgets.SettingsHeader(tr("Local agent extensions"), tr("Changes apply to this computer. Restart open agents to load them."), func() {
			widgets.SmallButton(tr("Refresh"), st.busy).OnClick(func() { st.invalidate(); app.Bump() })
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
			query := ui.NewSignal(st.query)
			ui.TextInput(query).Placeholder(tr("Search by name, plugin, or agent")).Key("extension-search").Label(tr("Search extensions")).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13)).OnChange(func() {
				st.query = query.Peek()
				st.pending = nil
				app.Bump()
			})
			if st.query != "" {
				widgets.ToolButton("x", tr("Clear search")).OnClick(func() {
					st.query = ""
					st.pending = nil
					app.Bump()
				})
			}
		})
		if list.Incomplete {
			ui.Text(tr("Some extension sources could not be read.")).Style(s.FontSize(12), s.TextColor(widgets.WarnInk))
		}
		if len(list.Unreadable) > 0 {
			var names []string
			for _, id := range list.Unreadable {
				names = append(names, catalog.For(id).Name)
			}
			ui.Text(fmt.Sprintf(tr("Could not read settings for %s."), strings.Join(names, ", "))).Style(s.FontSize(12), s.TextColor(widgets.WarnInk))
		}
		if st.message != "" {
			ui.Text(st.message).Style(s.FontSize(12), s.TextColor(widgets.Danger))
		}
	})
	servers, skills := filterExtensions(list.Servers, st.query), filterExtensions(list.Skills, st.query)
	if strings.TrimSpace(st.query) != "" && len(skills) == 0 && (onlySkills || len(servers) == 0) {
		ui.Text(tr("No matching extensions.")).Style(s.FontSize(13), s.TextColor(widgets.Muted))
		return
	}
	if !onlySkills && len(servers) > 0 {
		note := tr("Enabling a server for a new agent copies its connection settings, including credentials.")
		if list.MissingDriver && servers[0].Name == extensions.Cua {
			note = tr("Install Cua Driver and refresh to enable it.") + " " + note
		}
		app.extensionGroup(extensions.MCP, tr("MCP servers"), note, servers)
	}
	if len(skills) > 0 || strings.TrimSpace(st.query) == "" {
		app.extensionGroup(extensions.Skill, tr("Skills"), tr("Disabling a skill keeps its files for later use."), skills)
	}
}

func sourceLabel(item extensions.Row) string {
	var labels []string
	for _, src := range item.Sources {
		label := src.Name
		if src.Agent != "" {
			label = catalog.For(src.Agent).Name
			if src.Name != "" {
				label += " · " + src.Name
			}
		}
		labels = append(labels, label)
	}
	return strings.Join(labels, ", ")
}

func filterExtensions(items []extensions.Row, query string) []extensions.Row {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return items
	}
	var visible []extensions.Row
	for _, item := range items {
		search := item.Name + " " + sourceLabel(item)
		if item.Name == extensions.Cua {
			search += " Cua Driver"
		}
		for _, id := range extensions.Agents {
			if cell, ok := item.Cells[id]; ok && !cell.Locked {
				search += " " + catalog.For(id).Name
			}
		}
		if strings.Contains(strings.ToLower(search), query) {
			visible = append(visible, item)
		}
	}
	return visible
}

func sourceStatus(state extensions.SourceState) string {
	switch state {
	case extensions.Builtin:
		return tr("Built-in")
	case extensions.Cached:
		return tr("Cached")
	case extensions.Disabled:
		return tr("Disabled")
	case extensions.Project:
		return tr("Project")
	default:
		return tr("Enabled")
	}
}

func (app *App) extensionGroup(kind extensions.Kind, title, note string, items []extensions.Row) {
	if len(items) == 0 {
		widgets.SettingsGroup(title, "", func() { ui.Text(tr("No local skills found.")).Style(s.FontSize(13), s.TextColor(widgets.Muted)) })
		return
	}
	row := func(name, source string, item *extensions.Row, render func(string)) {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				if item == nil {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(name).Style(s.FontSize(13), s.FontWeight(600))
						ui.Text(fmt.Sprint(len(items))).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(widgets.Muted))
					})
				} else {
					ui.Text(name).Style(s.FontSize(13), s.FontWeight(500), s.Width(s.Fill), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).Tooltip(name)
				}
				if source != "" {
					ui.Text(source).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.Width(s.Fill), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).Tooltip(source)
				}
			})
			for _, id := range extensions.Agents {
				ui.Row().Key(id).Style(s.Width(74), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() { render(id) })
			}
			ui.Row().Style(s.Width(30), s.NoShrink(true), s.Justify(s.Center)).Children(func() {
				if item == nil || len(item.Targets) == 0 {
					return
				}
				label := tr("Delete") + " · " + title + " · " + name
				widgets.ToolButton("trash-2", label).Key(label).Style(s.Width(28), s.Height(24)).Disabled(app.extensions.busy).OnClick(func() {
					selected := make([]bool, len(item.Targets))
					selected[0] = len(selected) == 1
					app.extensions.pending = nil
					app.extensions.deleting = &extensionDeletion{kind: kind, name: name, targets: item.Targets, selected: selected}
					app.Bump()
				})
			})
		})
	}
	rows := []func(){func() {
		row(title, "", nil, func(id string) {
			ui.Text(catalog.For(id).Name).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(widgets.Muted), s.SingleLine(true))
		})
	}}
	for _, item := range items {
		rows = append(rows, func() {
			name := item.Name
			if name == extensions.Cua {
				name = "Cua Driver"
			}
			row(name, sourceLabel(item), &item, func(id string) {
				cell := item.Cells[id]
				if cell.Managed != 0 {
					ui.Text(sourceStatus(cell.Managed)).Style(s.FontSize(11), s.TextColor(widgets.Muted)).Tooltip(tr("Managed by the source. Select another agent to copy this extension."))
					return
				}
				sig := ui.NewSignal(cell.On)
				label := title + " · " + name + " · " + catalog.For(id).Name
				ui.Checkbox(sig, "").Key(label).Label(label).Tooltip(label).Style(s.Padding(3, 10)).Disabled(cell.Locked || app.extensions.busy).OnChange(func() {
					if cell.Locked {
						return
					}
					_, exists := item.Cells[id]
					if cell.Shared || !exists && slices.ContainsFunc(item.Sources, func(src extensions.Source) bool { return src.State == extensions.Project }) {
						app.extensions.pending = &extensionConfirmation{kind, item.Name, id, cell.Shared}
						app.Bump()
						return
					}
					on := sig.Peek()
					app.updateExtensions(func() error { return extensions.Set(kind, item.Name, id, on) })
				})
			})
			if pending := app.extensions.pending; pending != nil && pending.kind == kind && pending.name == item.Name {
				id := pending.agent
				prompt := tr("Copy this project extension to %s for all projects? Connection settings may include credentials.")
				change := func() error { return extensions.Set(kind, item.Name, id, true) }
				if pending.shared {
					prompt = tr("Disable for %s? Miya will move this skill out of the shared folder and keep it available to the other agents listed here. Other apps may lose access.")
					change = func() error { return extensions.DisableShared(item.Name, id) }
				}
				ui.Text(fmt.Sprintf(prompt, catalog.For(id).Name)).Style(s.FontSize(12), s.TextColor(widgets.WarnInk), s.LineHeight(1.4))
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
					widgets.SmallButton(tr("Cancel"), false).OnClick(func() { app.extensions.pending = nil; app.Bump() })
					widgets.SmallButton(tr("Confirm"), false).OnClick(func() { app.updateExtensions(change) })
				})
			}
		})
	}
	ui.Column().Key(title).Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() { widgets.SettingsGroup("", note, rows...) })
}

func (app *App) extensionDeleteDialog() {
	st := &app.extensions
	app.nativeModalSheet(nativeSheetSpec{
		Key:     "extension-delete",
		Title:   tr("Delete"),
		Width:   430,
		Height:  320,
		Padding: 20,
		Gap:     12,
		Parent:  func() *mygo.Window { return settingsWindow },
		Open:    func() bool { return st.deleting != nil },
		Close:   func() { st.deleting = nil },
		FallbackBox: func(box ui.Element) {
			widgets.PopupPanel(box, 410)
			box.Style(s.Direction(s.Vertical), s.MaxWidth(s.Percent(90)), s.Padding(20), s.Gap(12), s.TextColor(widgets.Ink))
		},
		Content: func(close func()) {
			ui.Dynamic(func() {
				app.track()
				d := st.deleting
				if d == nil {
					return
				}
				title := fmt.Sprintf(tr("Delete MCP server “%s”?"), d.name)
				note := tr("Delete the selected connection settings, including saved credentials. The server program will stay installed.")
				if d.kind == extensions.Skill {
					title = fmt.Sprintf(tr("Delete skill “%s”?"), d.name)
					note = tr("Selected skills will move to the Trash. Deleting a link keeps the original files.")
				}
				ui.Text(title).Style(s.FontSize(15), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…")).Tooltip(title)
				ui.Text(note).Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(widgets.Muted))
				var selected []extensions.DeleteTarget
				shared := false
				ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
					for i, target := range d.targets {
						label := target.Agent
						if agent, ok := catalog.Lookup(target.Agent); ok {
							label = agent.Name
						}
						if target.Shared {
							label = tr("Shared folder")
						}
						if target.Disabled {
							label += " · " + tr("Disabled")
						}
						if target.Link {
							label += " · " + tr("Link")
						}
						if d.selected[i] {
							selected = append(selected, target)
							shared = shared || target.Shared
						}
						sig := ui.NewSignal(d.selected[i])
						ui.Checkbox(sig, label).Label(label).Key(i).Style(s.Padding(3, 0), s.FontSize(13)).OnChange(func() {
							d.selected[i] = sig.Peek()
							app.Bump()
						})
					}
				})
				if shared {
					ui.Text(tr("Deleting the shared skill affects every agent and app that uses this folder.")).Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(widgets.WarnInk))
				}
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
					widgets.SmallButton(tr("Cancel"), false).Key("cancel").OnClick(close)
					widgets.SmallButton(tr("Confirm delete"), len(selected) == 0 || st.busy).Key("confirm-delete").Style(s.TextColor(widgets.Danger)).OnClick(func() {
						if len(selected) == 0 {
							return
						}
						app.updateExtensions(func() error { return extensions.Delete(selected, mygo.Shell.TrashItem) })
					})
				})
			})
		},
	})
}
