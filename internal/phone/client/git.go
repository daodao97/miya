package client

import (
	"encoding/json"
	"strconv"
	"time"

	phoneproto "miya/internal/phone/protocol"
	projectgit "miya/internal/project/git"
	"miya/internal/project/worktree"
	"miya/internal/remote"
)

type MobileGitState struct {
	Project, Link string
	Tab           int
	Status        projectgit.RepoStatus
	Source        projectgit.DiffSource
	Diff          *projectgit.DiffSnapshot
	DiffBusy      bool
	DiffErr       string
	SelectedPath  string
	OldText       string
	NewText       string
	SideNote      string
	SideReady     bool
	Rows          []worktree.Integration
	WorktreesErr  string
	WorktreesRead bool
	ActionDir     string
	ActionPatch   string
	ActionMsg     string
	ActionBusy    bool
	ActionTrunc   bool
	Pending       map[phoneproto.GitOperation]mobileGitRequest
}

type mobileGitRequest struct {
	id       string
	conn     *remote.Conn
	deadline time.Time
}

func (m *Client) OpenProjectGit(project string) {
	m.Git = &MobileGitState{
		Project: project,
		Link:    m.Link,
		Pending: make(map[phoneproto.GitOperation]mobileGitRequest),
	}
	m.RefreshGitChanges()
	if !m.State.ProjectGitReview && m.State.ProjectGit {
		m.RefreshGitWorktrees()
	}
}

func (m *Client) sendGit(request phoneproto.ProjectGitRequest) {
	g := m.Git
	if g == nil || g.Link != m.Link || !m.Connected || !m.CanSend() {
		m.finishGit(request.Operation, phoneproto.ProjectGitReply{}, tr("Not connected to desktop"))
		return
	}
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
	g.Pending[request.Operation] = mobileGitRequest{id: id, conn: conn, deadline: now.Add(timeout)}
	req := remote.Request{Op: "project-git", Project: g.Project, RequestID: id, Git: data}
	go func() {
		if err := m.write(conn, req); err != nil {
			m.onMain(gen, func() {
				if m.Git == g && m.Conn == conn && g.Pending[request.Operation].id == id {
					m.failGitRequest(request.Operation)
				}
			})
		}
	}()
}

func (m *Client) SetGitSource(src projectgit.DiffSource) {
	if m.Git == nil || m.Git.Source == src {
		return
	}
	m.Git.Source = src
	m.Git.Diff = nil
	m.Git.SelectedPath = ""
	m.Git.OldText, m.Git.NewText, m.Git.SideNote, m.Git.SideReady = "", "", "", false
	m.RefreshGitChanges()
}

func (m *Client) RefreshGitChanges() {
	g := m.Git
	if g == nil {
		return
	}
	if g.SelectedPath == "" {
		delete(g.Pending, phoneproto.GitFile)
	}
	g.DiffBusy = true
	g.DiffErr = ""
	m.sendGit(phoneproto.ProjectGitRequest{Operation: phoneproto.GitChanges, Source: g.Source})
}

func (m *Client) RefreshGitWorktrees() {
	g := m.Git
	if g == nil {
		return
	}
	g.WorktreesRead, g.WorktreesErr = true, ""
	m.sendGit(phoneproto.ProjectGitRequest{Operation: phoneproto.GitWorktrees})
}

func (m *Client) SelectGitFile(index int) {
	g := m.Git
	if g == nil || g.Diff == nil || index < 0 || index >= len(g.Diff.Files) {
		return
	}
	f := g.Diff.Files[index]
	g.SelectedPath = f.Path
	g.OldText, g.NewText, g.SideReady = "", "", false
	delete(g.Pending, phoneproto.GitFile)
	if f.Binary {
		g.SideNote = tr("Binary file; no diff available")
		return
	}
	g.SideNote = ""
	m.sendGit(phoneproto.ProjectGitRequest{
		Operation: phoneproto.GitFile,
		Source:    g.Source,
		Path:      f.Path,
		Base:      g.Diff.Base,
	})
}

func (m *Client) ReviewGitWorktree(row worktree.Integration) {
	g := m.Git
	if g == nil {
		return
	}
	if g.ActionDir == row.Directory {
		g.ActionDir, g.ActionPatch, g.ActionMsg, g.ActionBusy, g.ActionTrunc = "", "", "", false, false
		return
	}
	g.ActionDir, g.ActionPatch, g.ActionMsg, g.ActionBusy, g.ActionTrunc = row.Directory, "", "", true, false
	m.sendGit(phoneproto.ProjectGitRequest{Operation: phoneproto.GitPatch, Worktree: &row})
}

func (m *Client) ApplyGitWorktree(row worktree.Integration, push bool) {
	g := m.Git
	if g == nil {
		return
	}
	g.ActionDir, g.ActionBusy = row.Directory, true
	op := phoneproto.GitMerge
	if push {
		op = phoneproto.GitPush
	}
	m.sendGit(phoneproto.ProjectGitRequest{Operation: op, Worktree: &row})
}

func (m *Client) ReceiveProjectGit(conn *remote.Conn, data json.RawMessage, message string) {
	g := m.Git
	var reply phoneproto.ProjectGitReply
	if g == nil || conn != m.Conn || g.Link != m.Link || json.Unmarshal(data, &reply) != nil || reply.RequestID == "" {
		return
	}
	for op, request := range g.Pending {
		if request.id == reply.RequestID && request.conn == conn {
			m.finishGit(op, reply, tr(message))
			return
		}
	}
}

func (m *Client) failGitRequest(op phoneproto.GitOperation) {
	message := tr("Could not read Git information. Try again.")
	if op == phoneproto.GitMerge || op == phoneproto.GitPush {
		message = tr("Git action result unconfirmed. Refresh to check the current state.")
	}
	m.finishGit(op, phoneproto.ProjectGitReply{}, message)
}

func (m *Client) finishGit(op phoneproto.GitOperation, reply phoneproto.ProjectGitReply, problem string) {
	g := m.Git
	if g == nil {
		return
	}
	delete(g.Pending, op)
	switch op {
	case phoneproto.GitChanges:
		g.DiffBusy = false
		if reply.Status.IsRepo || problem == "" {
			g.Status = reply.Status
		}
		if problem != "" {
			g.DiffErr = problem
			return
		}
		if reply.Diff == nil {
			g.DiffErr = tr("Could not read Git information. Try again.")
			return
		}
		snap := *reply.Diff
		g.Diff = &snap
		if len(snap.Files) > 0 {
			pick := 0
			for i, f := range snap.Files {
				if f.Path == g.SelectedPath {
					pick = i
					break
				}
			}
			m.SelectGitFile(pick)
		} else {
			g.SelectedPath = ""
			delete(g.Pending, phoneproto.GitFile)
		}
	case phoneproto.GitFile:
		g.SideNote = problem
		if problem == "" {
			g.OldText, g.NewText, g.SideReady = reply.Old, reply.New, true
		}
	case phoneproto.GitWorktrees:
		g.WorktreesErr = problem
		if problem == "" {
			g.Status, g.Rows = reply.Status, reply.Worktrees
		}
	case phoneproto.GitPatch:
		g.ActionBusy = false
		g.ActionPatch, g.ActionTrunc, g.ActionMsg = reply.Patch, reply.Truncated, problem
		if problem == "" && reply.Patch == "" {
			g.ActionMsg = tr("No tracked changes to show.")
		}
	case phoneproto.GitMerge, phoneproto.GitPush:
		g.ActionDir, g.ActionPatch, g.ActionBusy, g.ActionTrunc = "", "", false, false
		g.ActionMsg = problem
		if problem == "" {
			g.ActionMsg = tr("Git action completed.")
			m.RefreshGitWorktrees()
			m.RefreshGitChanges()
		}
	}
}
