package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"miya/internal/agent/cli"
	"miya/internal/async"
	"miya/internal/processenv"
	projectfiles "miya/internal/project/files"
	svcproto "miya/internal/service/protocol"
)

func (c *Controller) prepareRemoteWorkRun(peer context.Context, r svcproto.RemoteWorkRun) (async.Reply, error) {
	if peer == nil || !c.hasHostProject(r.Project) {
		return nil, errors.New("Remote command requires a paired connection and a registered project")
	}
	if err := r.ValidateCommand(); err != nil {
		return nil, err
	}
	c.remoteWorkCommands.Add(1)
	return func() (any, error) {
		defer c.remoteWorkCommands.Add(-1)
		ctx, cancel := context.WithTimeout(peer, svcproto.RemoteWorkRunTimeout)
		defer cancel()
		stop := context.AfterFunc(c.Ctx, cancel)
		defer stop()
		return runRemoteWork(ctx, r)
	}, nil
}

func runRemoteWork(ctx context.Context, r svcproto.RemoteWorkRun) (svcproto.RemoteWorkOutput, error) {
	var result svcproto.RemoteWorkOutput
	dir, err := projectfiles.ProjectPath(r.Project, r.Path)
	if err != nil {
		return result, err
	}
	binary := r.Argv[0]
	if filepath.Base(binary) == binary {
		binary, err = processenv.LookPath(binary)
		if err != nil {
			return result, err
		}
	} else if !filepath.IsAbs(binary) {
		binary = filepath.Join(dir, binary)
	}
	cmd := processenv.CommandContext(ctx, binary, r.Argv[1:]...)
	cmd.Dir = dir
	cmd.Env = processenv.Environ(binary)
	cmd.WaitDelay = 2 * time.Second
	cli.IsolateReader(cmd)
	processenv.Prepare(cmd)
	var output remoteWorkBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	result.Output, result.Truncated = output.String(), output.truncated
	if ctx.Err() != nil {
		return result, fmt.Errorf("Remote command ended: %w", ctx.Err())
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		result.ExitCode = exit.ExitCode()
		return result, nil
	}
	return result, err
}

const remoteWorkOutputLimit = 128 << 10

type remoteWorkBuffer struct {
	bytes.Buffer
	truncated bool
}

func (b *remoteWorkBuffer) Write(p []byte) (int, error) {
	size := len(p)
	remaining := remoteWorkOutputLimit - b.Len()
	if size > remaining {
		p = p[:remaining]
		b.truncated = true
	}
	_, _ = b.Buffer.Write(p)
	return size, nil
}
