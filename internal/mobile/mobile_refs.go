package mobile

import (
	"fmt"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	conversation "miya/internal/chat/view"
	"miya/internal/remote"
	"miya/internal/widgets"
)

func (m *App) mentionButton(editor ui.Element) {
	b := m.phoneButton().Key("mention-bot").KeepFocus().Label(tr("Mention assistant")).Style(s.Width(44), s.Height(44), s.Padding(0), s.Justify(s.Center))
	b.Children(func() { ui.Text("@").Style(s.FontSize(21), s.TextColor(m.Pal.ink)) })
	b.OnClick(func() {
		defer m.Refresh()
		editor.Focus()
		m.mentionOnly = true
		// Insert at the caret, preserving inline references and any text
		// after the selection. The regular @ menu owns the completion.
		input := &m.InlineInput
		input.Sync(m.Draft, nil)
		start, end := input.Doc.Selection()
		prefix := conversation.InlineThreadRaw(input.Doc.Text().Slice(0, min(start, end)))
		if start == end && composer.ComposerTokenAt(prefix, len(prefix)).Kind == '@' {
			return
		}
		insert := "@"
		if r, _ := utf8.DecodeLastRuneInString(prefix); prefix != "" && !unicode.IsSpace(r) {
			insert = " @"
		}
		m.Draft = input.InsertText(insert)
	})
}

// threadMenu offers conversations and files from the composer's project.
func (m *App) threadMenu(project string) {
	end := len(m.Draft)
	if m.InlineInput.Doc != nil && m.InlineInput.Raw == m.Draft {
		_, caret := m.InlineInput.Doc.Selection()
		end = len(conversation.InlineThreadRaw(m.InlineInput.Doc.Text().Slice(0, caret)))
	}
	token := composer.ComposerTokenAt(m.Draft, end)
	if token.Kind != '@' || project == "" {
		m.mentionOnly = false
	}
	if token.Kind == '#' {
		m.clearFileReferences()
		if m.State.Collaboration == nil || m.State.Collaboration.Version < 1 {
			return
		}
		allowed := m.delegationAgents()
		p := m.Pal
		ui.Column().Key("agent-refs").Style(s.Width(s.Fill), s.Background(p.surface), s.Radius(18), s.Padding(6)).Style(widgets.Reveal).Children(func() {
			ui.Text(tr("Agents")).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.Padding(8))
			for _, choice := range composer.AgentChoices(token.Query, allowed) {
				row := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 10)).Label("#" + choice.Name)
				row.Children(func() {
					ui.Text("#"+choice.Name).Style(s.FontSize(m.Font(14)), s.TextColor(p.ink))
				})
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
		if m.State.Collaboration.BotGroups && m.chatBot(project).ID != "" {
			agents = composer.BotChoices(m.State.Bots, project, token.Query)
		}
		if !m.mentionOnly {
			agents = append(agents, composer.AgentChoices(token.Query, m.delegationAgents())...)
		}
	}
	var shown []appmodel.ThreadReference
	var files *MobileFileReferences
	if m.mentionOnly {
		// The @ button targets assistants. Only a typed @ searches files
		// and conversations as well.
		m.clearFileReferences()
	} else {
		if m.State.ReferenceSource != "" {
			shown = appmodel.MatchingThreadRefs(m.allPhoneProjects(), m.Open, token.Query)
		}
		files = m.SearchFileReferences(project, token.Query)
	}
	p := m.Pal
	ui.Column().Key("thread-refs").Style(s.Width(s.Fill), s.Background(p.surface), s.Radius(18), s.Padding(6)).Style(widgets.Reveal).Children(func() {
		ui.ScrollView().Key("thread-ref-list").Style(s.Width(s.Fill), s.MaxHeight(260)).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				if len(agents) > 0 {
					ui.Text(tr("Agents")).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.Padding(8))
				}
				for _, choice := range agents {
					item := m.phoneButton().KeepFocus().Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(0, 10), s.Radius(12)).Label("@" + choice.Name)
					item.Children(func() {
						if choice.BotID != "" {
							widgets.BotAvatarBySpec(choice.Avatar, choice.Name, choice.Name, false, false, 30, p.surface, p.ink)
						} else {
							widgets.AgentIcon(choice.Agent, 20)
						}
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text("@"+choice.Name).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"))
							ui.Text(choice.Detail).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.SingleLine(true), s.Ellipsis("…"))
						})
					})
					item.OnClick(func() {
						defer m.Refresh()
						if choice.BotID != "" {
							m.mentionOnly = false
							m.Draft = composer.InsertBotMention(m.Draft, token, choice.Name)
							return
						}
						m.Draft = composer.InsertAgentReference(m.Draft, token, choice.Agent, choice.Name)
					})
				}
				if files == nil {
					if len(agents) == 0 {
						ui.Text(fmt.Sprintf(tr("%d results"), 0)).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.Padding(10))
					}
					return
				}
				if len(shown) > 0 {
					ui.Text(tr("Referenced conversation")).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.Padding(8))
				}
				for _, ref := range shown {
					t := ref.Thread
					title := appmodel.ThreadRefTitle(t)
					detail := appmodel.AgentName(model.ThreadAgent(t)) + " · " + ref.ProjectName
					if t.Busy {
						detail += tr(" · Running")
					}
					item := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(0, 10), s.Radius(12)).Label(title)
					item.Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(title).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"))
							ui.Text(detail).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.SingleLine(true), s.Ellipsis("…"))
						})
					})
					item.OnClick(func() {
						defer m.Refresh()
						ref := model.ThreadRef{Source: m.State.ReferenceSource, Backend: model.ThreadAgent(t), ProfileID: t.ProfileID, SessionID: t.ServerID}
						m.Draft = composer.InsertThreadReference(m.Draft, token, ref, title)
						if m.Conn != nil {
							m.sendPhoneAction(remote.Request{Op: "prefetch", Reference: ref.URL()})
						}
					})
				}
				if !m.State.FileReferences && len(agents) > 0 && agents[0].BotID != "" {
					return
				}
				ui.Text(tr("Reference file")).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.Padding(8))
				switch {
				case files.Loading:
					ui.Text(tr("Searching project files…")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.Padding(10))
				case files.err != "":
					ui.Text(files.err).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.Padding(10))
					m.phoneButton().Label(tr("Retry file search")).Children(func() {
						ui.Text(tr("Retry")).Style(s.FontSize(m.Font(13)))
					}).OnClick(func() {
						defer m.Refresh()
						if m.State.FileReferences && m.Connected {
							m.clearFileReferences()
						}
					})
				case len(files.Choices) == 0:
					ui.Text(tr("No matching files")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.Padding(10))
				}
				for _, choice := range files.Choices {
					item := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 10), s.Gap(8), s.Radius(12)).Label(choice.Name)
					item.Children(func() {
						widgets.Icon("file", 18, p.muted)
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
