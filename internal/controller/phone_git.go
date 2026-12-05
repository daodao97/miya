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
	ok, alive := async.OnMain(ps.ctx, ps.c.Dispatch, func() bool {
		return !legacyContactWorkspace(r.Project) && ps.c.hasHostProject(r.Project)
	})
	if !alive {
		return false
	}
	reply := phoneproto.ProjectGitReply{RequestID: r.RequestID}
	var message string
	if !ok {
		message = "Project is no longer on the desktop."
	} else {
		ctx, cancel := context.WithTimeout(ps.ctx, 6*time.Second)
		defer cancel()
		var err error
		reply.Status, err = projectgit.CollectRepoStatus(ctx, r.Project)
		if err == nil && reply.Status.IsRepo {
			reply.Worktrees, err = worktree.InspectIntegration(ctx, r.Project)
			if errors.Is(err, worktree.ErrNotRepository) && ctx.Err() == nil {
				// An initialized repository without a first commit has a
				// branch in status but no worktree history to compare.
				err = nil
			}
		}
		if err != nil || ctx.Err() != nil {
			message = "Could not read Git information. Try again."
		}
	}
	data, _ := json.Marshal(reply)
	return ps.send(remote.Frame{Type: "project-git", Data: data, Error: message})
}
