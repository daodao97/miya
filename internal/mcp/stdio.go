package mcp

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	mcpproto "miya/internal/mcp/protocol"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
)

// Run serves MCP on stdio for the workspace named after -mcp, reaching
// the background service that is already running; it never starts one.
func Run() error {
	workspace, _ := os.Getwd()
	if len(os.Args) > 2 {
		workspace = os.Args[2]
	}
	// The service names its socket: agents may not pass MIYA_DIR on.
	sock := svcproto.Socket()
	if len(os.Args) > 3 {
		sock = os.Args[3]
	}
	var mu sync.Mutex
	var cl *svcclient.Client
	call := func(op string, args, out any) error {
		mu.Lock()
		if cl == nil {
			c, err := svcclient.Dial(sock)
			if err != nil {
				mu.Unlock()
				return errors.New("Miya background service is not running. Open Miya first.")
			}
			cl = c
		}
		c := cl
		mu.Unlock()
		err := c.Call(op, args, out)
		if errors.Is(err, svcproto.ErrClosed) {
			mu.Lock()
			cl = nil
			mu.Unlock()
		}
		return err
	}
	s := NewServer(workspace, call, time.Sleep)
	// This tool uses its own connection so cancellation can reach an active
	// approval or remote command without dropping other MCP calls.
	s.remoteWorkCall = func(ctx context.Context, args, out any) error {
		c, err := svcclient.Dial(sock)
		if err != nil {
			return errors.New("Miya background service is not running. Open Miya first.")
		}
		defer c.Close()
		stop := context.AfterFunc(ctx, c.Close)
		defer stop()
		if err := ctx.Err(); err != nil {
			return err
		}
		return c.Call(mcpproto.RemoteWorkOp, args, out)
	}
	return s.serve(os.Stdin, os.Stdout)
}
