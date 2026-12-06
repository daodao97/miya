//go:build !windows

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	phoneproto "miya/internal/phone/protocol"
	projectgit "miya/internal/project/git"
	"miya/internal/project/worktree"
	"miya/internal/remote"
)

func TestPhoneGitUsesDesktopChangesAndWorktreeOperations(t *testing.T) {
	repo := t.TempDir()
	testRepo(t, repo)
	c := serverController(repo, "")
	if !c.PhoneSnapshot().ProjectGitReview {
		t.Fatal("Git review capability is missing")
	}
	conn, _ := serveTestPhone(t, c)
	query := func(project string, req *phoneproto.ProjectGitRequest) (phoneproto.ProjectGitReply, string) {
		t.Helper()
		r := remote.Request{Op: "project-git", RequestID: "test", Project: project}
		if req != nil {
			r.Git, _ = json.Marshal(req)
		}
		conn.requests <- r
		for {
			select {
			case frame := <-conn.frames:
				if frame.Type != r.Op {
					continue
				}
				var reply phoneproto.ProjectGitReply
				if err := json.Unmarshal(frame.Data, &reply); err != nil || reply.RequestID != r.RequestID {
					t.Fatalf("missing correlated Git reply: %v, %+v", err, frame)
				}
				return reply, frame.Error
			case <-conn.ctx.Done():
				t.Fatal("no project Git response")
				return phoneproto.ProjectGitReply{}, ""
			}
		}
	}
	want := phoneproto.ProjectGitRequest{Operation: phoneproto.GitChanges, Source: projectgit.SourceStaged}
	if _, err := query(t.TempDir(), &want); err == "" {
		t.Fatal("accepted a Git request for an unshared project")
	}
	reply, err := query(repo, &want)
	if err != "" || !reply.Status.IsRepo || reply.Diff == nil || len(reply.Diff.Files) != 1 || reply.Diff.Files[0].Path != "a.txt" {
		t.Fatalf("expected desktop staged snapshot, got %+v: %s", reply, err)
	}
	want.Operation, want.Path, want.Base = phoneproto.GitFile, "a.txt", reply.Diff.Base
	reply, err = query(repo, &want)
	if err != "" || reply.Old != "one\n" || reply.New != "one\ntwo\n" {
		t.Fatalf("expected staged diff, got %+v: %s", reply, err)
	}
	want.Path = "../a.txt"
	if _, err := query(repo, &want); err == "" {
		t.Fatal("accepted a path outside the reviewed snapshot")
	}
	legacy, err := query(repo, nil)
	if err != "" || !legacy.Status.IsRepo || len(legacy.Worktrees) != 1 || legacy.Diff != nil {
		t.Fatalf("legacy phone read changed: %+v: %s", legacy, err)
	}

	// Prepare a clean linked worktree whose commit can fast-forward main.
	runGit(t, repo, "reset", "--hard", "HEAD")
	if err := os.Remove(filepath.Join(repo, "c.txt")); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "linked")
	runGit(t, repo, "worktree", "add", "-q", "-b", "feature", linked)
	writeFile(t, filepath.Join(linked, "a.txt"), "linked content\n")
	runGit(t, linked, "commit", "-qam", "linked edit")
	reply, err = query(repo, &phoneproto.ProjectGitRequest{Operation: phoneproto.GitWorktrees})
	if err != "" || len(reply.Worktrees) != 2 {
		t.Fatalf("expected linked worktree: %+v: %s", reply, err)
	}
	var row worktree.Integration
	for _, w := range reply.Worktrees {
		if w.Branch == "feature" {
			row = w
		}
	}
	if row.State != worktree.NeedsMerge {
		t.Fatalf("expected linked worktree to need integration: %+v", row)
	}
	patch, err := query(repo, &phoneproto.ProjectGitRequest{Operation: phoneproto.GitPatch, Worktree: &row})
	if err != "" || patch.Patch == "" {
		t.Fatalf("linked worktree diff missing: %+v: %s", patch, err)
	}
	stale := row
	stale.Head = "old"
	if _, err := query(repo, &phoneproto.ProjectGitRequest{Operation: phoneproto.GitMerge, Worktree: &stale}); err == "" {
		t.Fatal("accepted a stale worktree merge")
	}
	if _, err := query(repo, &phoneproto.ProjectGitRequest{Operation: phoneproto.GitMerge, Worktree: &row}); err != "" {
		t.Fatal(err)
	}
	content, readErr := os.ReadFile(filepath.Join(repo, "a.txt"))
	if readErr != nil || string(content) != "linked content\n" {
		t.Fatalf("desktop target was not fast-forwarded: %q (%v)", content, readErr)
	}
}
