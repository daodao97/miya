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
	g := &m.Git
	m.settingsHeader(c, "/git", tr("Git"))
	if g.link != m.Link {
		m.settingsBody(c, func() { ui.Text(c, tr("Not connected to desktop")).Wrap() })
		return
	}
	if g.request != "" {
		if wait := time.Until(g.started.Add(10 * time.Second)); wait > 0 && m.Connected {
			c.After(wait)
		} else {
			g.request, g.err = "", tr("Read timed out. Try again.")
		}
	}
	m.settingsBody(c, func() {
		if m.pill(c, "refresh-git", tr("Refresh"), false).Disabled(!m.Connected || g.request != "").Clicked() {
			m.loadProjectGit()
		}
		if !m.Connected {
			ui.Text(c, tr("Not connected to desktop")).Wrap()
		}
		if g.request != "" {
			ui.Text(c, tr("Loading…")).TextColor(m.Pal.muted)
		}
		if g.err != "" {
			ui.Text(c, g.err).Wrap().TextColor(m.Pal.muted)
		}
		if !g.loaded {
			return
		}
		if !g.reply.Status.IsRepo {
			ui.Text(c, tr("This project has no Git repository.")).Wrap()
			return
		}
		ui.Text(c, widgets.GitSummary(g.reply.Status)).FillWidth().Wrap().Selectable()
		if len(g.reply.Worktrees) == 0 {
			return
		}
		m.settingsGroup(c, tr("Worktrees"), "", func() {
			for _, row := range g.reply.Worktrees {
				ui.Column(c.Key(row.Directory)).FillWidth().Padding(12, 16).Gap(5).Children(func() {
					title := row.Branch
					if title == "" {
						title = row.Head[:min(8, len(row.Head))]
					}
					ui.Text(c, title).FontWeight(600).FillWidth().Wrap()
					ui.Text(c, row.Directory).FontSize(m.Font(11)).FillWidth().Wrap().Selectable().TextColor(m.Pal.muted)
					label := widgets.WorktreeIntegrationLabel(row)
					if row.Error != "" {
						label = tr("Integration status needs review")
					}
					ui.Text(c, label).FillWidth().Wrap().TextColor(m.Pal.muted)
				})
			}
		})
	})
}
