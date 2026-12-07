package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	conversation "miya/internal/chat/view"
	"miya/internal/remote"
	"miya/internal/widgets"
)

// threadMenu offers conversations and files from the composer's project.
func (m *App) threadMenu(project string) {
	end := len(m.Draft)
	if m.InlineInput.Doc != nil && m.InlineInput.Raw == m.Draft {
		_, caret := m.InlineInput.Doc.Selection()
		end = len(conversation.InlineThreadRaw(m.InlineInput.Doc.Text().Slice(0, caret)))
	}
	token := composer.ComposerTokenAt(m.Draft, end)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if token.Kind == '#' {
		m.clearFileReferences()
		if m.State.Collaboration == nil || m.State.Collaboration.Version < 1 {
			return
		}
		allowed := m.delegationAgents()
		p := m.Pal
		// TODO(mygo 1.0): .Background(p.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		ui.Column().Key("agent-refs").Style(s.Width(s.Fill), s.Background(p.surface), s.Radius(18), s.Padding(6)).Style(widgets.Reveal).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Agents")).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.Padding(8))
			for _, choice := range composer.AgentChoices(token.Query, allowed) {
				// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
				row := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 10)).Label("#" + choice.Name)
				row.Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("#"+choice.Name).Style(s.FontSize(m.Font(14)), s.TextColor(p.ink))
				})
				// TODO(mygo 1.0): this handler changes m.Draft, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				row.OnClick(func() {
					defer m.Refresh()
					m.Draft = composer.InsertAgentReference(m.Draft, token, choice.Agent, choice.Name)
				})
			}
		})
		return
	}
	if token.Kind != '@' || project == "" {
		m.clearFileReferences()
		return
	}
	var agents []model.ComposerChoice
	if m.State.Collaboration != nil && m.State.Collaboration.Version >= 1 {
		agents = composer.AgentChoices(token.Query, m.delegationAgents())
	}
	var shown []appmodel.ThreadReference
	if m.State.ReferenceSource != "" {
		shown = appmodel.MatchingThreadRefs(m.allPhoneProjects(), m.Open, token.Query)
	}
	files := m.SearchFileReferences(project, token.Query)
	p := m.Pal
	// TODO(mygo 1.0): .Background(p.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("thread-refs").Style(s.Width(s.Fill), s.Background(p.surface), s.Radius(18), s.Padding(6)).Style(widgets.Reveal).Children(func() {
		ui.ScrollView().Key("thread-ref-list").Style(s.Width(s.Fill), s.MaxHeight(260)).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				if len(agents) > 0 {
					// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Agents")).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.Padding(8))
				}
				for _, choice := range agents {
					// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
					item := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(0, 10), s.Radius(12)).Label("@" + choice.Name)
					item.Children(func() {
						widgets.AgentIcon(choice.Agent, 20)
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("@"+choice.Name).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"))
							// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(choice.Detail).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.SingleLine(true), s.Ellipsis("…"))
						})
					})
					item.OnClick(func() {
						defer m.Refresh()
						m.Draft = composer.InsertAgentReference(m.Draft, token, choice.Agent, choice.Name)
					})
				}
				if len(shown) > 0 {
					// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Referenced conversation")).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.Padding(8))
				}
				for _, ref := range shown {
					t := ref.Thread
					title := appmodel.ThreadRefTitle(t)
					detail := appmodel.AgentName(model.ThreadAgent(t)) + " · " + ref.ProjectName
					if t.Busy {
						detail += tr(" · Running")
					}
					// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
					item := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(0, 10), s.Radius(12)).Label(title)
					item.Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(title).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"))
							// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(detail).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.SingleLine(true), s.Ellipsis("…"))
						})
					})
					item.OnClick(func() {
						defer m.Refresh()
						ref := model.ThreadRef{Source: m.State.ReferenceSource, Backend: model.ThreadAgent(t), SessionID: t.ServerID}
						m.Draft = composer.InsertThreadReference(m.Draft, token, ref, title)
						if m.Conn != nil {
							m.sendPhoneAction(remote.Request{Op: "prefetch", Reference: ref.URL()})
						}
					})
				}
				// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Reference file")).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.Padding(8))
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case files.Loading:
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Searching project files…")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.Padding(10))
				case files.err != "":
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(files.err).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.Padding(10))
					// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					m.phoneButton().Label(tr("Retry file search")).Children(func() {
						// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(tr("Retry")).Style(s.FontSize(m.Font(13)))
					}).OnClick(func() {
						defer m.Refresh()
						if m.State.FileReferences && m.Connected {
							m.clearFileReferences()
						}
					})
				case len(files.Choices) == 0:
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("No matching files")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.Padding(10))
				}
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, choice := range files.Choices {
					// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
					item := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 10), s.Gap(8), s.Radius(12)).Label(choice.Name)
					item.Children(func() {
						widgets.Icon("file", 18, p.muted)
						// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(choice.Name).Style(s.FontSize(m.Font(14)), s.MinWidth(0), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"))
					})
					item.OnClick(func() {
						defer m.Refresh()
						m.Draft = composer.InsertFileReference(m.Draft, token, choice.Name)
					})
				}
			})
		})
	})
}

// delegationAgents lists the agents the desktop offers for delegation.
func (m *App) delegationAgents() []string {
	allowed := []string{}
	for _, agent := range m.State.Agents {
		allowed = append(allowed, agent.Agent)
	}
	return allowed
}
