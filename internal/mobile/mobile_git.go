package mobile

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	projectgit "miya/internal/project/git"
	"miya/internal/project/worktree"
	"miya/internal/remote"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

type mobileGitState struct {
	project, link  string
	tab            int
	status         projectgit.RepoStatus
	changes        widgets.GitChangesState
	rows           []worktree.Integration
	worktreeScroll *ui.ScrollState
	worktreesErr   string
	worktreesRead  bool
	action         widgets.GitWorktreeActionState
	pending        map[phoneproto.GitOperation]mobileGitRequest
}

type mobileGitRequest struct {
	id       string
	conn     *remote.Conn
	deadline time.Time
}

func (m *App) openProjectGit(project string) {
	m.Git = &mobileGitState{
		project:        project,
		link:           m.Link,
		pending:        make(map[phoneproto.GitOperation]mobileGitRequest),
		changes:        widgets.GitChangesState{ListScroll: ui.NewScrollState()},
		worktreeScroll: ui.NewScrollState(),
	}
	m.Router().Push("/git")
	m.refreshGitChanges()
	if !m.State.ProjectGitReview && m.State.ProjectGit {
		m.refreshGitWorktrees()
	}
}

func (m *App) sendGit(request phoneproto.ProjectGitRequest) {
	g := m.Git
	if g == nil || g.link != m.Link || !m.Connected || m.Conn == nil {
		m.finishGit(request.Operation, phoneproto.ProjectGitReply{}, tr("Not connected to desktop"))
		return
	}
	// Old services support a worktree/status read with no Git payload.
	var data json.RawMessage
	if m.State.ProjectGitReview {
		data, _ = json.Marshal(request)
	} else if request.Operation != phoneproto.GitWorktrees || !m.State.ProjectGit {
		m.finishGit(request.Operation, phoneproto.ProjectGitReply{}, tr("Update Miya on your desktop first. If the background service is busy, it will update when idle."))
		return
	}
	now := time.Now()
	timeout := 25 * time.Second
	if request.Operation == phoneproto.GitMerge || request.Operation == phoneproto.GitPush {
		timeout = 70 * time.Second
	}
	conn, gen := m.Conn, m.Generation
	id := strconv.FormatInt(now.UnixNano(), 10)
	g.pending[request.Operation] = mobileGitRequest{id: id, conn: conn, deadline: now.Add(timeout)}
	req := remote.Request{Op: "project-git", Project: g.project, RequestID: id, Git: data}
	go func() {
		if err := conn.Send(req); err != nil {
			m.onMain(gen, func() {
				if m.Git == g && m.Conn == conn && g.pending[request.Operation].id == id {
					m.failGitRequest(request.Operation)
				}
			})
		}
	}()
}

func (m *App) refreshGitChanges() {
	defer m.Refresh()
	g := m.Git
	if g.changes.Path == "" {
		delete(g.pending, phoneproto.GitFile)
	}
	g.changes.Busy = true
	m.sendGit(phoneproto.ProjectGitRequest{Operation: phoneproto.GitChanges, Source: g.changes.Source})
}

func (m *App) refreshGitWorktrees() {
	defer m.Refresh()
	g := m.Git
	g.worktreesRead, g.worktreesErr = true, ""
	m.sendGit(phoneproto.ProjectGitRequest{Operation: phoneproto.GitWorktrees})
}

func (m *App) selectGitFile(i int) {
	g := m.Git
	delete(g.pending, phoneproto.GitFile)
	if g.changes.SelectFile(i) {
		m.sendGit(phoneproto.ProjectGitRequest{Operation: phoneproto.GitFile, Source: g.changes.Source, Path: g.changes.Path, Base: g.changes.Snapshot.Base})
	}
}

func (m *App) receiveProjectGit(conn *remote.Conn, data json.RawMessage, message string) {
	g := m.Git
	var reply phoneproto.ProjectGitReply
	if g == nil || conn != m.Conn || g.link != m.Link || json.Unmarshal(data, &reply) != nil || reply.RequestID == "" {
		return
	}
	for op, request := range g.pending {
		if request.id == reply.RequestID && request.conn == conn {
			m.finishGit(op, reply, message)
			return
		}
	}
}

func (m *App) failGitRequest(op phoneproto.GitOperation) {
	message := tr("Could not read Git information. Try again.")
	if op == phoneproto.GitMerge || op == phoneproto.GitPush {
		message = tr("Git action result unconfirmed. Refresh to check the current state.")
	}
	m.finishGit(op, phoneproto.ProjectGitReply{}, message)
}

func (m *App) finishGit(op phoneproto.GitOperation, reply phoneproto.ProjectGitReply, problem string) {
	defer m.Refresh()
	g := m.Git
	if g == nil {
		return
	}
	delete(g.pending, op)
	switch op {
	case phoneproto.GitChanges:
		g.changes.Busy = false
		if reply.Status.IsRepo || problem == "" {
			g.status = reply.Status
		}
		if problem != "" {
			g.changes.SetError(problem)
			return
		}
		if reply.Diff == nil {
			g.changes.SetError(tr("Could not read Git information. Try again."))
			return
		}
		if i := g.changes.SetSnapshot(*reply.Diff); i >= 0 {
			m.selectGitFile(i)
		} else {
			delete(g.pending, phoneproto.GitFile)
		}
	case phoneproto.GitFile:
		g.changes.SideNote = problem
		if problem == "" {
			g.changes.SetSides(reply.Old, reply.New)
		}
	case phoneproto.GitWorktrees:
		g.worktreesErr = problem
		if problem == "" {
			g.status, g.rows = reply.Status, reply.Worktrees
		}
	case phoneproto.GitPatch:
		g.action.Busy = false
		g.action.Patch, g.action.Truncated, g.action.Message = reply.Patch, reply.Truncated, problem
		if problem == "" && reply.Patch == "" {
			g.action.Message = tr("No tracked changes to show.")
		}
	case phoneproto.GitMerge, phoneproto.GitPush:
		g.action = widgets.GitWorktreeActionState{Message: problem}
		if problem == "" {
			g.action.Message = tr("Git action completed.")
			m.refreshGitWorktrees()
			m.refreshGitChanges()
		}
	}
}

func (m *App) reviewGitWorktree(row worktree.Integration) {
	defer m.Refresh()
	g := m.Git
	if g.action.Directory == row.Directory {
		g.action = widgets.GitWorktreeActionState{}
		return
	}
	g.action = widgets.GitWorktreeActionState{Directory: row.Directory, Busy: true}
	m.sendGit(phoneproto.ProjectGitRequest{Operation: phoneproto.GitPatch, Worktree: &row})
}

func (m *App) confirmGitWorktree(row worktree.Integration, push bool) {
	defer m.Refresh()
	g, conn, gen := m.Git, m.Conn, m.Generation
	g.action = widgets.GitWorktreeActionState{Directory: row.Directory, Busy: true}
	title, message := widgets.GitWorktreeConfirmation(row, push)
	parent := m.win
	go func() {
		choice, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Title: title, Message: message, Buttons: []string{tr("Cancel"), title}})
		uiruntime.RunOnMain(func() {
			defer m.Refresh()
			if m.Git != g {
				return
			}
			if err != nil || choice.Button != 1 || m.Generation != gen || m.Conn != conn || m.Router().Path() != "/git" {
				g.action = widgets.GitWorktreeActionState{}
				return
			}
			op := phoneproto.GitMerge
			if push {
				op = phoneproto.GitPush
			}
			m.sendGit(phoneproto.ProjectGitRequest{Operation: op, Worktree: &row})
		})
	}()
}

func (m *App) recentGitConversation(dir string) func() {
	var recent model.Thread
	for _, p := range m.State.Projects {
		if filepath.Clean(p.Path) == dir {
			for _, t := range p.Threads {
				if t.ID != 0 && t.LastActivityAt >= recent.LastActivityAt {
					recent = t
				}
			}
		}
	}
	if recent.ID != 0 {
		return func() { m.OpenThread(recent) }
	}
	return nil
}

func (m *App) projectGitPage() {
	widgets.TimedView(func() { m.revision().Get() }, func(after func(time.Duration)) {

		g := m.Git
		m.navBar(navBarOptions{Path: "/git", Title: tr("Git"), Trailing: func() {
			if g == nil || g.link != m.Link {
				return
			}
			_, scanning := g.pending[phoneproto.GitWorktrees]
			refresh, busy := m.refreshGitChanges, g.changes.Busy
			if g.tab == 1 {
				refresh, busy = m.refreshGitWorktrees, scanning
			}
			m.navAction("refresh-git", tr("Refresh"), "refresh").Disabled(!m.Connected || busy).OnClick(refresh)
		}})
		if g == nil || g.link != m.Link {
			widgets.MutedText(tr("Not connected to desktop")).Style(mygostyle.Padding(16)).Style(mygostyle.Wrap(true))
			return
		}
		for op, request := range g.pending {
			if wait := time.Until(request.deadline); wait > 0 && m.Connected && request.conn == m.Conn {
				after(wait)
			} else {
				m.failGitRequest(op)
			}
		}
		if !m.Connected {
			widgets.MutedText(tr("Not connected to desktop")).Style(mygostyle.Padding(8, 10)).Style(mygostyle.Wrap(true))
		}
		widgets.GitHeader(g.project, g.status, true)
		_, scanning := g.pending[phoneproto.GitWorktrees]
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 16, 8, 16), mygostyle.NoShrink(true)).Children(func() {
			m.mobileSegmented("git-view", tr("Git"), g.tab, false, func(tab int) {
				g.tab = tab
			}, tr("Changes"), tr("Worktrees"))
		})
		if g.tab == 0 {
			if g.changes.OnSendReview == nil {
				g.changes.OnSendReview = func(prompt string) {
					prompt = strings.TrimSpace(prompt)
					if prompt == "" {
						return
					}
					if existing := strings.TrimSpace(m.Draft); existing != "" {
						m.Draft = existing + "\n\n" + prompt
					} else {
						m.Draft = prompt
					}
					if m.Router().Path() == "/git" {
						m.Router().Back()
					}
					m.restoreComposerFocus = true
					m.Refresh()
				}
			}
			widgets.GitChanges(&g.changes, true, m.refreshGitChanges, m.selectGitFile)
			return
		}
		if !g.worktreesRead && m.Connected {
			ui.Current().After(0, func() {
				if m.Git == g && m.Router().Path() == "/git" && g.tab == 1 && !g.worktreesRead {
					m.refreshGitWorktrees()
				}
			})
		}
		actions := widgets.GitWorktreeActions{Touch: true, Recent: m.recentGitConversation, ListScroll: g.worktreeScroll}
		if m.Connected && m.State.ProjectGitReview {
			actions.Review, actions.Apply = m.reviewGitWorktree, m.confirmGitWorktree
		}
		widgets.GitWorktrees(g.rows, scanning, g.worktreesErr, g.action, actions)
	})
}
