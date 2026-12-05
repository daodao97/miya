package mobile

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/widgets"
)

func (m *App) projectPickerSheet(c *ui.Context) {
	if m.projectPickerOpen {
		path := m.Router().Path()
		if !m.Loaded || m.Link == "" || m.Open != 0 || (path != "/" && path != "/thread") {
			m.projectPickerOpen = false
		}
	}
	p := m.Pal
	title := tr("Select project")
	m.mobileBottomSheet(c, "project-picker", &m.projectPickerOpen, title, func(panel ui.Element) {
		panel.Radius(24).Clip().Background(m.groupedSurface())
		ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(8).Padding(8, 12, 4, 18).Children(func() {
			ui.Text(c, title).FontSize(m.Font(20)).FontWeight(600).Grow(1).MinWidth(0).Wrap()
			if m.navActionTinted(c, "close-project-picker", tr("Close"), "x", 18, p.muted).Clicked() {
				c.Blur()
				m.projectPickerOpen = false
			}
		})
		if len(m.State.Projects) > 0 {
			m.projectPickerSearch(c)
		}
		query := strings.ToLower(strings.TrimSpace(m.projectPickerQuery))
		selected := m.ComposerProject()
		projects := m.projectsForPicker(query, selected)
		_, height := c.Size()
		list := ui.Scroll(c.Key("project-results:" + query)).FillWidth().MinHeight(0).MaxHeight(min(420, height/2)).Shrink(1)
		widgets.ScrollbarsWhileScrolling(c, list)
		list.Children(func() {
			ui.Column(c).FillWidth().Padding(0, 8, 8, 8).Children(func() {
				if len(projects) == 0 {
					label := tr("No matching projects")
					if len(m.State.Projects) == 0 {
						label = tr("No projects on this desktop yet")
					}
					ui.Text(c, label).Padding(12).FontSize(m.Font(14)).TextColor(p.muted).Wrap()
				}
				for _, project := range projects {
					m.projectPickerRow(c.Key(project.Path), project, project.Path == selected)
				}
			})
		})
	})
}

func (m *App) projectPickerSearch(c *ui.Context) {
	p := m.Pal
	ui.Column(c).FillWidth().Shrink(0).Padding(0, 16, 10, 16).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(0, 4, 0, 12).
			Radius(12).Background(m.groupedFieldBackground(true)).Gap(8).Children(func() {
			widgets.Icon(c, "search", 18, p.muted)
			label := tr("Search projects")
			search := ui.TextInputBase(c.Key("project-query"), &m.projectPickerQuery).Grow(1).MinWidth(0).MinHeight(44).Padding(8, 0).
				FontSize(m.Font(16)).Label(label).Placeholder(label).Search().ReturnKey(ui.ReturnSearch).
				Capitalize(ui.CapitalizeNone).Autocorrect(false)
			if search.Submitted() {
				c.Blur()
			}
			if m.projectPickerQuery != "" {
				clear := m.navActionTinted(c, "clear-project-query", tr("Clear search"), "x", 14, p.muted).KeepFocus()
				if clear.Clicked() {
					m.projectPickerQuery = ""
				}
			}
		})
	})
}

func (m *App) projectsForPicker(query, selected string) []model.ProjectSnapshot {
	projects := make([]model.ProjectSnapshot, 0, len(m.State.Projects))
	for _, project := range m.State.Projects {
		if project.Path == selected && strings.Contains(strings.ToLower(project.Name), query) {
			projects = append(projects, project)
			break
		}
	}
	for _, project := range m.State.Projects {
		if project.Path != selected && strings.Contains(strings.ToLower(project.Name), query) {
			projects = append(projects, project)
		}
	}
	return projects
}

func (m *App) projectPickerRow(c *ui.Context, project model.ProjectSnapshot, selected bool) {
	p := m.Pal
	row := m.phoneButton(c).FillWidth().MinHeight(48).Padding(8, 10).Gap(10).Role(ui.RoleRadio).Checked(selected).Label(project.Name)
	if selected {
		row.Background(m.groupedFieldBackground(true))
	}
	row.Children(func() {
		m.drawProjectIcon(c.Key("project-icon"), project)
		ui.Text(c, project.Name).Grow(1).MinWidth(0).MaxLines(2).Ellipsis("…").FontSize(m.Font(16))
		if selected {
			widgets.Icon(c, "check", 18, p.link)
		}
	})
	if row.Clicked() {
		c.Blur()
		m.projectPickerOpen = false
		if !selected {
			mobileFeedback(mygo.Haptics.Selection)
		}
		m.Selected = project.Path
		m.ExpandedProject, m.projectsExpanded = project.Path, true
		if m.NewProject != "" {
			m.NewProject = project.Path
		}
	}
}
