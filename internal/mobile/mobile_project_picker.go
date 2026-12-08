package mobile

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/widgets"
)

func (m *App) projectPickerSheet() {
	c := ui.Current()
	ui.Watch(func() bool {
		m.revision().Get()
		path := m.Router().Path()
		return m.Loaded && m.Link != "" && m.Open == 0 && (path == "/" || path == "/thread")
	}, func(allowed, _ bool) {
		if !allowed && m.projectPickerOpen {
			m.projectPickerOpen = false
			m.Refresh()
		}
	})
	p := m.Pal
	title := tr("Select project")
	m.mobileBottomSheet("project-picker", &m.projectPickerOpen, title, func(panel ui.Element) {
		panel.Style(s.Radius(24)).Style(s.Overflow(s.Clip)).Style(s.Background(m.groupedSurface()))
		ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(8), s.Padding(8, 12, 4, 18)).Children(func() {
			ui.Text(title).Style(s.FontSize(m.Font(20)), s.FontWeight(600), s.Grow(1), s.MinWidth(0))
			m.navActionTinted("close-project-picker", tr("Close"), "x", 18, p.muted).OnClick(func() {
				defer m.Refresh()
				c.Blur()
				m.projectPickerOpen = false
			})
		})
		query := widgets.ValueSignal(&m.projectPickerQuery)
		if len(m.State.Projects) > 0 {
			m.projectPickerSearch(query)
		}

		list := ui.ScrollView().Key("project-results").Style(s.Width(s.Fill), s.MinHeight(0), s.MaxHeight(func() float32 {
			return min(420, c.Size().Get().Height/2)
		}), s.Shrink(1))
		widgets.ScrollbarsWhileScrolling(list)
		list.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, 8, 8, 8)).Children(func() {
				type resultsKey struct {
					query    string
					revision uint64
				}
				ui.DynamicOn(func() resultsKey {
					return resultsKey{strings.ToLower(strings.TrimSpace(query.Get())), m.revision().Get()}
				}, func(key resultsKey) {
					selected := m.ComposerProject()
					projects := m.projectsForPicker(key.query, selected)
					if len(projects) == 0 {
						label := tr("No matching projects")
						if len(m.State.Projects) == 0 {
							label = tr("No projects on this desktop yet")
						}
						ui.Text(label).Style(s.Padding(12), s.FontSize(m.Font(14)), s.TextColor(p.muted))
					}
					for _, project := range projects {
						m.projectPickerRow(project, project.Path == selected)
					}
				})
			})
		})
	})
}

func (m *App) projectPickerSearch(query *ui.Signal[string]) {
	c := ui.Current()
	p := m.Pal
	ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(0, 16, 10, 16)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, 4, 0, 12), s.Radius(12), s.Background(m.groupedFieldBackground(true)), s.Gap(8)).Children(func() {
			widgets.Icon("search", 18, p.muted)
			label := tr("Search projects")
			search := ui.TextInputBase(query).Placeholder(label).ReturnKey(ui.ReturnSearch).Capitalize(ui.CapitalizeNone).Autocorrect(false)
			search.Search().Key("project-query").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.Padding(8, 0), s.FontSize(m.Font(16))).Label(label)

			search.OnSubmit(func() {
				c.Blur()
			})
			ui.Show(func() bool { return query.Get() != "" }, func() {
				clear := m.navActionTinted("clear-project-query", tr("Clear search"), "x", 14, p.muted).KeepFocus()
				clear.OnClick(func() { query.Set("") })
			})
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

func (m *App) projectPickerRow(project model.ProjectSnapshot, selected bool) {
	c := ui.Current()
	p := m.Pal
	row := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(48), s.Padding(8, 10), s.Gap(10)).Role(ui.RoleRadio).Checked(selected).Label(project.Name)
	if selected {
		row.Style(s.Background(m.groupedFieldBackground(true)))
	}
	row.Children(func() {
		m.drawProjectIcon(project)
		ui.Text(project.Name).Style(s.Grow(1), s.MinWidth(0), s.MaxLines(2), s.Ellipsis("…"), s.FontSize(m.Font(16)))
		if selected {
			widgets.Icon("check", 18, p.link)
		}
	})
	row.OnClick(func() {
		defer m.Refresh()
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
	})
}
