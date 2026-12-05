package mobile

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/widgets"
)

type mobileGitState struct {
	project string
	link    string
	request string
	started time.Time
	reply   phoneproto.ProjectGitReply
	loaded  bool
	err     string
}

func (m *App) openProjectGit(project string) {
	m.Git = mobileGitState{project: project, link: m.Link}
	m.Router().Push("/git")
	m.loadProjectGit()
}

func (m *App) loadProjectGit() {
	g := &m.Git
	if !m.Connected || m.Conn == nil || g.project == "" || g.link != m.Link || g.request != "" {
		return
	}
	if !m.State.ProjectGit {
		g.err = tr("Update Miya on your desktop first. If the background service is busy, it will update when idle.")
		return
	}
	g.started, g.err = time.Now(), ""
	g.request = strconv.FormatInt(g.started.UnixNano(), 10)
	conn, gen := m.Conn, m.Generation
	req := remote.Request{Op: "project-git", Project: g.project, RequestID: g.request}
	go func() {
		if err := conn.Send(req); err != nil {
			m.onMain(gen, func() {
				if m.Conn == conn && m.Git.request == req.RequestID {
					m.Git.request, m.Git.err = "", tr("Could not read Git information. Try again.")
				}
			})
		}
	}()
}

func (m *App) receiveProjectGit(conn *remote.Conn, data json.RawMessage, message string) {
	g := &m.Git
	var reply phoneproto.ProjectGitReply
	if conn != m.Conn || g.link != m.Link || json.Unmarshal(data, &reply) != nil ||
		g.request == "" || reply.RequestID != g.request {
		return
	}
	g.request = ""
	if message != "" {
		g.err = tr(message)
		return
	}
	g.reply, g.loaded = reply, true
}

func (m *App) projectGitPage(c *ui.Context) {
	g, p := &m.Git, m.Pal
	if g.request != "" && g.link == m.Link {
		if wait := time.Until(g.started.Add(10 * time.Second)); wait > 0 && m.Connected {
			c.After(wait)
		} else {
			g.request, g.err = "", tr("Read timed out. Try again.")
		}
	}
	m.navBar(c, navBarOptions{
		Path:          "/git",
		Title:         tr("Git"),
		TrailingCount: 1,
		Trailing: func() {
			if m.navAction(c, "refresh-git", tr("Refresh"), "refresh").Disabled(!m.Connected || g.request != "" || g.link != m.Link).Clicked() {
				m.loadProjectGit()
			}
		},
	})
	if g.link != m.Link {
		m.settingsBody(c, func() {
			ui.Text(c, tr("Not connected to desktop")).FontSize(m.Font(15)).TextColor(p.muted).PaddingX(16).Wrap()
		})
		return
	}
	m.settingsBody(c, func() {
		if !m.Connected {
			ui.Text(c, tr("Not connected to desktop")).FontSize(m.Font(14)).TextColor(p.muted).PaddingX(16).Wrap()
		}
		if g.request != "" && !g.loaded {
			ui.Row(c).FillWidth().Gap(10).Padding(8, 16).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				ui.Text(c, tr("Loading…")).FontSize(m.Font(15)).TextColor(p.muted)
			})
		}
		if g.err != "" {
			ui.Row(c.Key("git-error")).FillWidth().Gap(8).PaddingX(16).AlignItems(ui.Start).Transition(widgets.Reveal).Children(func() {
				widgets.Icon(c, "alert-circle", 17, p.danger).Margin(2, 0, 0, 0)
				ui.Text(c, g.err).Grow(1).MinWidth(0).FontSize(m.Font(14)).TextColor(p.danger).LineHeight(1.4).Wrap()
			})
		}
		if !g.loaded {
			return
		}
		if !g.reply.Status.IsRepo {
			m.settingsGroup(c.Key("empty"), "", "", func() {
				ui.Column(c).FillWidth().Padding(24, 16).Gap(8).AlignItems(ui.Center).Children(func() {
					widgets.Icon(c, "git-branch", 26, p.muted)
					ui.Text(c, tr("This project has no Git repository.")).FontSize(m.Font(15)).TextColor(p.muted).TextAlign(ui.Center).Wrap()
				})
			})
			return
		}
		projectName := m.project(g.project).Name
		m.settingsGroup(c.Key("status"), projectName, "", func() {
			ui.Row(c).FillWidth().Padding(14, 16).Gap(12).AlignItems(ui.Start).Children(func() {
				widgets.Icon(c, "git-branch", 20, p.link).Margin(2, 0, 0, 0)
				ui.Text(c, widgets.GitSummary(g.reply.Status)).Grow(1).MinWidth(0).FontSize(m.Font(16)).LineHeight(1.45).Wrap().Selectable()
			})
		})
		if len(g.reply.Worktrees) == 0 {
			return
		}
		m.settingsGroup(c.Key("worktrees"), tr("Worktrees"), "", func() {
			for i, row := range g.reply.Worktrees {
				if i > 0 {
					m.settingsSeparator(c.Key(i))
				}
				ui.Column(c.Key(row.Directory)).FillWidth().Padding(12, 16).Gap(4).Children(func() {
					title := row.Branch
					if title == "" {
						title = row.Head[:min(8, len(row.Head))]
					}
					ui.Text(c, title).FontSize(m.Font(16)).FontWeight(600).FillWidth().Wrap()
					label := widgets.WorktreeIntegrationLabel(row)
					labelColor := p.muted
					if row.Error != "" {
						label = tr("Integration status needs review")
						labelColor = p.warn
					}
					ui.Text(c, label).FontSize(m.Font(14)).FillWidth().Wrap().TextColor(labelColor)
					ui.Text(c, row.Directory).FontSize(m.Font(12)).Font(widgets.MonoFont).FillWidth().Wrap().Selectable().TextColor(p.muted)
				})
			}
		})
	})
}
