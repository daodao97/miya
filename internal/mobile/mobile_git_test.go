package mobile

import (
	"encoding/json"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	phoneproto "miya/internal/phone/protocol"
	projectgit "miya/internal/project/git"
	"miya/internal/project/worktree"
	"miya/internal/remote"
)

func TestMobileGitKeepsListScrollOnRefresh(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			m := NewMobileApp()
			m.Loaded, m.Connected, m.Link = true, true, "desktop"
			m.State.ProjectGitReview = true
			m.Router().Transition = ui.PageNone
			m.openProjectGit("/workspace/alpha")
			diff := &projectgit.DiffSnapshot{}
			var rows []worktree.Integration
			for i := range 20 {
				diff.Files = append(diff.Files, projectgit.ChangedFile{Path: fmt.Sprintf("icons/icon-%02d.png", i), Binary: true})
				rows = append(rows, worktree.Integration{
					Directory: fmt.Sprintf("/workspace/feature-%02d", i), Branch: fmt.Sprintf("feature-%02d", i),
					Head: "123456789", Target: "main", State: worktree.NeedsMerge,
				})
			}
			status := projectgit.RepoStatus{IsRepo: true, Branch: "main"}
			changes := phoneproto.ProjectGitReply{Status: status, Diff: diff}
			worktrees := phoneproto.ProjectGitReply{Status: status, Worktrees: rows}
			m.finishGit(phoneproto.GitChanges, changes, "")
			m.Git.worktreesRead = true
			m.finishGit(phoneproto.GitWorktrees, worktrees, "")
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetDark(theme == "dark")
			tt.SetExtendIntoSafeArea(true)
			tt.SetInsets(59, 0, 34, 0)
			rowY := func(label string) float32 {
				t.Helper()
				row, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing row %q", label)
				}
				return row.Y
			}
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			file := diff.Files[7].Path
			top := rowY(file)
			tt.Scroll(ui.Point{X: 180, Y: rowY(diff.Files[1].Path) + 20}, 0, 270)
			scrolled := rowY(file)
			if scrolled >= top-240 {
				t.Fatalf("files did not scroll: %v -> %v", top, scrolled)
			}
			click(file)
			if m.Git.changes.Path != file || rowY(file) != scrolled {
				t.Errorf("file selection %q moved row from %v to %v", m.Git.changes.Path, scrolled, rowY(file))
			}
			m.finishGit(phoneproto.GitChanges, changes, "")
			tt.Frame()
			if y := rowY(file); y != scrolled {
				t.Errorf("refresh moved file from %v to %v", scrolled, y)
			}
			saveVoiceSnapshot(t, tt, "git-files-scrolled-"+theme)
			click(tr("Review source"))
			click(tr("Staged changes"))
			diff.Source = projectgit.SourceStaged
			m.finishGit(phoneproto.GitChanges, changes, "")
			tt.Frame()
			if m.Git.changes.Source != diff.Source || rowY(file) != top {
				t.Errorf("switching review source kept the previous scroll position: %v, want %v", rowY(file), top)
			}

			click(tr("Worktrees"))
			dir := rows[4].Directory
			top = rowY(dir)
			tt.Scroll(ui.Point{X: 180, Y: 490}, 0, 320)
			scrolled = rowY(dir)
			if scrolled >= top-250 {
				t.Fatalf("worktrees did not scroll: %v -> %v", top, scrolled)
			}
			m.finishGit(phoneproto.GitWorktrees, worktrees, "")
			tt.Frame()
			if y := rowY(dir); y != scrolled {
				t.Errorf("refresh moved worktree from %v to %v", scrolled, y)
			}
			saveVoiceSnapshot(t, tt, "git-worktrees-scrolled-"+theme)
			tt.Resize(320, 844)
			tt.SetPreferences(ui.Preferences{TextScale: 1.8})
			tt.Advance(time.Second)
			saveVoiceSnapshot(t, tt, "git-worktrees-large-"+theme)
			click(tr("Changes"))
			tt.Advance(time.Second)
			for _, label := range []string{tr("Refresh"), tr("Changes"), tr("Worktrees"), tr("Review source"), diff.Files[0].Path} {
				if box, ok := tt.Find(label); !ok || box.X < 0 || box.X+box.W > 320 || box.H < 44 {
					t.Errorf("small screen Git control %q is clipped or undersized: %v", label, box)
				}
			}
			row, _ := tt.Find(diff.Files[0].Path)
			dirLabel, ok := tt.Find("icons")
			if !ok || dirLabel.Y+dirLabel.H > row.Y+row.H-4 {
				t.Errorf("large directory label %v needs space inside the file row %v", dirLabel, row)
			}
			saveVoiceSnapshot(t, tt, "git-files-large-"+theme)
		})
	}
}

func TestMobileGitPanelUsesSharedRepositoryReview(t *testing.T) {
	phone, desktop := net.Pipe()
	t.Cleanup(func() { _ = phone.Close(); _ = desktop.Close() })
	client, server := remote.NewPipeConn(phone), remote.NewPipeConn(desktop)
	_ = desktop.SetReadDeadline(time.Now().Add(5 * time.Second))
	m := NewMobileApp()
	m.Loaded, m.Connected, m.Link, m.Conn = true, true, "desktop", client
	m.State.ProjectGit, m.State.ProjectGitReview = true, true
	m.Router().Transition = ui.PageNone
	tt := ui.NewTester(m.ViewRoot, 320, 700)
	tt.Frame()
	m.openProjectGit("/workspace/alpha")

	next := func(want phoneproto.GitOperation) (string, phoneproto.ProjectGitRequest) {
		t.Helper()
		var req remote.Request
		if err := server.Receive(&req); err != nil {
			t.Fatal(err)
		}
		var review phoneproto.ProjectGitRequest
		if req.Project != "/workspace/alpha" || json.Unmarshal(req.Git, &review) != nil || review.Operation != want {
			t.Fatalf("unexpected Git request: %+v", req)
		}
		return req.RequestID, review
	}
	answer := func(id string, reply phoneproto.ProjectGitReply) {
		t.Helper()
		reply.RequestID = id
		raw, err := json.Marshal(reply)
		if err != nil {
			t.Fatal(err)
		}
		m.receiveProjectGit(client, raw, "")
		tt.Frame()
	}

	id, _ := next(phoneproto.GitChanges)
	answer(id, phoneproto.ProjectGitReply{
		Status: projectgit.RepoStatus{IsRepo: true, Branch: "main"},
		Diff: &projectgit.DiffSnapshot{Base: "base", Files: []projectgit.ChangedFile{
			{Path: "first.txt", Added: 1}, {Path: "src/second.txt", Deleted: 1},
		}, Added: 1, Deleted: 1},
	})
	first, req := next(phoneproto.GitFile)
	if req.Path != "first.txt" || req.Base != "base" {
		t.Fatalf("first diff was not requested from its snapshot: %+v", req)
	}
	for _, label := range []string{"alpha", "main", "Changes", "Worktrees", "Review source", "2 files"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("Git panel missing %q: %q", label, tt.Texts())
		}
	}
	if r, ok := tt.Find("src/second.txt"); !ok || r.H < 44 || r.X+r.W > 320 {
		t.Fatalf("file row does not fit a narrow phone: %v", r)
	}
	if err := tt.Click("src/second.txt"); err != nil {
		t.Fatal(err)
	}
	second, req := next(phoneproto.GitFile)
	if req.Path != "src/second.txt" {
		t.Fatalf("selected the wrong change: %+v", req)
	}
	answer(first, phoneproto.ProjectGitReply{New: "stale"})
	if m.Git.changes.View != nil {
		t.Fatal("a stale file preview replaced the selection")
	}
	answer(second, phoneproto.ProjectGitReply{Old: "old second file", New: "new second file"})
	if view := m.Git.changes.View; view == nil || view.New.String() != "new second file" {
		t.Fatal("selected file did not show its diff")
	}

	if err := tt.Click("Worktrees"); err != nil {
		t.Fatal(err)
	}
	id, _ = next(phoneproto.GitWorktrees)
	answer(id, phoneproto.ProjectGitReply{
		Status:    projectgit.RepoStatus{IsRepo: true, Branch: "main"},
		Worktrees: []worktree.Integration{{Directory: "/workspace/linked", Branch: "feature", Head: "123456789", Target: "main", State: worktree.NeedsMerge}},
	})
	for _, label := range []string{"Pending integration", "feature · 12345678", "Worktree changes", "Merge worktree"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("shared worktree view missing %q: %q", label, tt.Texts())
		}
	}
	if err := tt.Click("Worktree changes"); err != nil {
		t.Fatal(err)
	}
	id, req = next(phoneproto.GitPatch)
	if req.Worktree == nil || req.Worktree.Directory != "/workspace/linked" {
		t.Fatalf("wrong worktree diff requested: %+v", req)
	}
	answer(id, phoneproto.ProjectGitReply{Patch: "+worktree change"})
	if !tt.HasText("+worktree change") {
		t.Fatal("worktree patch did not render")
	}
}
