package controller

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"miya/internal/async"
	phoneproto "miya/internal/phone/protocol"
	projectgit "miya/internal/project/git"
	"miya/internal/project/worktree"
	"miya/internal/remote"
)

func (ps *phoneSession) onProjectGit(r remote.Request) bool {
	select {
	case ps.gitJobs <- r:
		return true
	default:
		return ps.send(gitReplyFrame(phoneproto.ProjectGitReply{RequestID: r.RequestID}, "Could not read Git information. Try again."))
	}
}

func (ps *phoneSession) projectGitFrame(r remote.Request) remote.Frame {
	reply := phoneproto.ProjectGitReply{RequestID: r.RequestID}
	ok, alive := async.OnMain(ps.ctx, ps.c.Dispatch, func() bool {
		return !ps.c.isInternalWorkspace(r.Project) && ps.c.hasHostProject(r.Project)
	})
	if !alive {
		return gitReplyFrame(reply, "Could not read Git information. Try again.")
	}
	var message string
	if !ok {
		message = "Project is no longer on the desktop."
	} else if len(r.Git) != 0 {
		var request phoneproto.ProjectGitRequest
		if json.Unmarshal(r.Git, &request) != nil {
			message = "Could not read Git information. Try again."
		} else if err := ps.projectGitReview(r.Project, request, &reply); err != nil {
			message = err.Error()
		}
	} else {
		ctx, cancel := context.WithTimeout(ps.ctx, 6*time.Second)
		defer cancel()
		if err := readProjectWorktrees(ctx, r.Project, &reply); err != nil {
			message = "Could not read Git information. Try again."
		}
	}
	return gitReplyFrame(reply, message)
}

func gitReplyFrame(reply phoneproto.ProjectGitReply, message string) remote.Frame {
	data, _ := json.Marshal(reply)
	if len(data) > remote.MaxLine/2 {
		data, _ = json.Marshal(phoneproto.ProjectGitReply{RequestID: reply.RequestID})
		message = "Diff is too large"
	}
	return remote.Frame{Type: "project-git", Data: data, Error: message}
}

func readProjectWorktrees(ctx context.Context, project string, reply *phoneproto.ProjectGitReply) error {
	var err error
	reply.Status, err = projectgit.CollectRepoStatus(ctx, project)
	if err != nil {
		return err
	}
	if reply.Status.IsRepo {
		reply.Worktrees, err = worktree.InspectIntegration(ctx, project)
		// An initialized repo without a first commit has no history to compare.
		if err != nil && !errors.Is(err, worktree.ErrNotRepository) {
			return err
		}
	}
	return ctx.Err()
}

func (ps *phoneSession) projectGitReview(project string, req phoneproto.ProjectGitRequest, reply *phoneproto.ProjectGitReply) error {
	timeout := 20 * time.Second
	if req.Operation == phoneproto.GitMerge || req.Operation == phoneproto.GitPush {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(ps.ctx, timeout)
	defer cancel()
	switch req.Operation {
	case phoneproto.GitWorktrees:
		return readProjectWorktrees(ctx, project, reply)
	case phoneproto.GitChanges:
		if !req.Source.Valid() {
			break
		}
		var err error
		reply.Status, err = projectgit.CollectRepoStatus(ctx, project)
		if err != nil {
			return err
		}
		snap, err := projectgit.CollectDiff(ctx, project, req.Source)
		if err != nil {
			return err
		}
		reply.Diff = &snap
		return nil
	case phoneproto.GitFile:
		if !req.Source.Valid() {
			break
		}
		snap, err := projectgit.CollectDiff(ctx, project, req.Source)
		if err != nil {
			return err
		}
		if snap.Base != req.Base {
			return worktree.ErrIntegrationChanged
		}
		for _, file := range snap.Files {
			if file.Path != req.Path || file.Binary {
				continue
			}
			reply.Old, reply.New = projectgit.FileSides(ctx, project, snap, file)
			const maxDiffText = 1 << 20
			if len(reply.Old)+len(reply.New) > maxDiffText {
				reply.Old, reply.New = "", ""
				return errors.New("Diff is too large")
			}
			return ctx.Err()
		}
		return worktree.ErrIntegrationChanged
	case phoneproto.GitPatch, phoneproto.GitMerge, phoneproto.GitPush:
		if req.Worktree == nil {
			break
		}
		rows, err := worktree.InspectIntegration(ctx, project)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row != *req.Worktree || row.Error != "" {
				continue
			}
			if req.Operation == phoneproto.GitPatch {
				reply.Patch, reply.Truncated, err = worktree.IntegrationDiff(ctx, row)
				return err
			}
			return worktree.ApplyIntegration(ctx, row, req.Operation == phoneproto.GitPush)
		}
		return worktree.ErrIntegrationChanged
	}
	return errors.New("Could not read Git information. Try again.")
}
