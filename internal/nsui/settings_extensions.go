package nsui

import (
	"os"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/agent/extensions"
	"miya/internal/chat/model"
)

func extensionsSettings(cx *core.Scope) []ui.SettingsGroup {
	list := core.NewSignalFunc(cx, extensions.List{}, nil)
	loaded := core.NewSignal(cx, false)
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")

	scan := func() {
		busy.Set(true)
		errMsg.Set("")
		go func() {
			res := extensions.Scan()
			cx.Post(func() {
				list.Set(res)
				loaded.Set(true)
				busy.Set(false)
			})
		}()
	}
	cx.Post(scan)

	toggle := func(kind extensions.Kind, name, agentID string, on bool) {
		if busy.Get() {
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := extensions.Set(kind, name, agentID, on)
			res := extensions.Scan()
			cx.Post(func() {
				list.Set(res)
				busy.Set(false)
				if err != nil {
					errMsg.Set(err.Error())
				}
			})
		}()
	}

	remove := func(targets []extensions.DeleteTarget) {
		if busy.Get() || len(targets) == 0 {
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := extensions.Delete(targets, os.RemoveAll)
			res := extensions.Scan()
			cx.Post(func() {
				list.Set(res)
				busy.Set(false)
				if err != nil {
					errMsg.Set(err.Error())
				}
			})
		}()
	}

	renderRows := func(kind extensions.Kind, rows []extensions.Row, emptyLabel string) core.Node {
		if !loaded.Get() {
			return ui.Spinner{}
		}
		if len(rows) == 0 {
			return settingsText(cx, func() string { return emptyLabel })
		}
		var items []core.Node
		for _, row := range rows {
			row := row
			var controls []core.Node
			for _, ag := range extensions.Agents {
				ag := ag
				cell := row.Cells[ag]
				controls = append(controls, ui.Button{
					TestID:   "ext-" + row.Name + "-" + ag,
					Text:     model.AgentName(ag),
					Size:     ui.SizeSmall,
					Variant:  boolVariant(cell.On),
					Disabled: func() bool { return busy.Get() || cell.Locked },
					OnPress:  func() { toggle(kind, row.Name, ag, !cell.On) },
				})
			}
			if len(row.Targets) > 0 {
				controls = append(controls, settingsButton("ext-del-"+row.Name, tr("Delete"), func() { remove(row.Targets) }, busy.Get))
			}
			items = append(items, ui.FormRow{
				Title:   row.Name,
				Control: settingsActions(controls...),
			})
		}
		return ui.FormSection{Children: items}
	}

	return []ui.SettingsGroup{
		{
			ID:      "mcp-servers",
			Title:   tr("MCP servers"),
			Actions: []core.Node{settingsButton("extensions-refresh", tr("Refresh"), scan, busy.Get)},
			Items: []ui.SettingsItem{{
				ID: "mcp-list",
				Content: core.Dynamic(func(cx *core.Scope) core.Node {
					return settingsColumn(
						settingsText(cx, errMsg.Get),
						renderRows(extensions.MCP, list.Get().Servers, tr("No MCP servers found")),
					)
				}),
			}},
		},
		{
			ID:    "skills",
			Title: tr("Skills"),
			Items: []ui.SettingsItem{{
				ID: "skills-list",
				Content: core.Dynamic(func(cx *core.Scope) core.Node {
					return renderRows(extensions.Skill, list.Get().Skills, tr("No skills found"))
				}),
			}},
		},
	}
}

func boolVariant(on bool) ui.ButtonVariant {
	if on {
		return ui.ButtonPrimary
	}
	return ui.ButtonSecondary
}
