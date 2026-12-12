package desktopui

import (
	"errors"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/agent/extensions"
	"miya/internal/widgets"
)

type extensionState struct {
	list                    *extensions.List
	busy                    bool
	message                 string
	sharedName, sharedAgent string
}

func (st *extensionState) invalidate() {
	if !st.busy {
		st.list = nil
		st.sharedName, st.sharedAgent = "", ""
		st.message = ""
	}
}

func (app *App) updateExtensions(change func() error) {
	st := &app.extensions
	if st.busy {
		return
	}
	st.busy = true
	st.sharedName, st.sharedAgent = "", ""
	st.message = ""
	app.Bump()
	go func() {
		err := change()
		list := extensions.Scan()
		app.C.Dispatch(func() {
			st.list = &list
			st.busy = false
			switch {
			case errors.Is(err, extensions.ErrAmbiguous):
				st.message = tr("Agents have different settings for this server. Configure it in the target agent and refresh.")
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
	widgets.SettingsHeader(tr("Local agent extensions"), tr("Changes apply to this computer. Restart open agents to load them."), func() {
		widgets.SmallButton(tr("Refresh"), st.busy).OnClick(func() { st.invalidate(); app.Bump() })
	})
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
	if !onlySkills {
		note := tr("Enabling a server for a new agent copies its connection settings, including credentials.")
		if list.MissingDriver {
			note = tr("Install Cua Driver and refresh to enable it.") + " " + note
		}
		app.extensionGroup(extensions.MCP, tr("MCP servers"), note, list.Servers)
	}
	app.extensionGroup(extensions.Skill, tr("Skills"), tr("Disabling a skill keeps its files for later use."), list.Skills)
}

func (app *App) extensionGroup(kind extensions.Kind, title, note string, items []extensions.Row) {
	if len(items) == 0 {
		widgets.SettingsGroup(title, "", func() { ui.Text(tr("No local skills found.")).Style(s.FontSize(13), s.TextColor(widgets.Muted)) })
		return
	}
	row := func(name string, render func(string)) {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center)).Children(func() {
			ui.Text(name).Style(s.FontSize(13), s.FontWeight(500), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).Tooltip(name)
			for _, id := range extensions.Agents {
				ui.Row().Key(id).Style(s.Width(78), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() { render(id) })
			}
		})
	}
	rows := []func(){func() {
		row(title, func(id string) {
			ui.Text(catalog.For(id).Name).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(widgets.Muted), s.SingleLine(true))
		})
	}}
	for _, item := range items {
		rows = append(rows, func() {
			name := item.Name
			if name == extensions.Cua {
				name = "Cua Driver"
			}
			row(name, func(id string) {
				cell := item.Cells[id]
				sig := ui.NewSignal(cell.On)
				label := title + " · " + name + " · " + catalog.For(id).Name
				ui.Checkbox(sig, "").Key(label).Label(label).Style(s.Padding(3, 10)).Disabled(cell.Locked || app.extensions.busy).OnChange(func() {
					if cell.Locked {
						return
					}
					if cell.Shared {
						app.extensions.sharedName, app.extensions.sharedAgent = item.Name, id
						app.Bump()
						return
					}
					on := sig.Peek()
					app.updateExtensions(func() error { return extensions.Set(kind, item.Name, id, on) })
				})
			})
			if st := &app.extensions; kind == extensions.Skill && st.sharedName == item.Name {
				id := st.sharedAgent
				ui.Text(fmt.Sprintf(tr("Disable for %s? Miya will move this skill out of the shared folder and keep it available to the other agents listed here. Other apps may lose access."), catalog.For(id).Name)).Style(s.FontSize(12), s.TextColor(widgets.WarnInk), s.LineHeight(1.4))
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
					widgets.SmallButton(tr("Cancel"), false).OnClick(func() { st.sharedName, st.sharedAgent = "", ""; app.Bump() })
					widgets.SmallButton(tr("Confirm"), false).OnClick(func() { app.updateExtensions(func() error { return extensions.DisableShared(item.Name, id) }) })
				})
			}
		})
	}
	ui.Column().Key(title).Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() { widgets.SettingsGroup("", note, rows...) })
}
