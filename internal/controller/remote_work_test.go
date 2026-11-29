//go:build darwin || linux

package controller

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	svcproto "miya/internal/service/protocol"
)

func TestRemoteWorkRun(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "app"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app", "input"), []byte("remote fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	req := svcproto.RemoteWorkRun{Project: root, Path: "app", Argv: []string{"/bin/sh", "-c", "cat input; printf 'failed' >&2; exit 7"}}
	result, err := runRemoteWork(t.Context(), req)
	if err != nil || result.ExitCode != 7 || result.Output != "remote fixturefailed" {
		t.Fatalf("remote command = %+v, %v", result, err)
	}
	req.Path = "../"
	if _, err := runRemoteWork(t.Context(), req); err == nil {
		t.Fatal("command accepted a working directory outside the project")
	}
	req.Path = ""
	req.Argv = []string{"/bin/sh", "-c", "sleep 60 & wait"}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := runRemoteWork(ctx, req); !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > time.Second {
		t.Fatalf("cancellation did not promptly stop the process group: %v", err)
	}
}

func TestRemoteWorkLimitsCommandOutput(t *testing.T) {
	var output remoteWorkBuffer
	for _, chunk := range []string{strings.Repeat("x", remoteWorkOutputLimit-1), "yz", "more"} {
		if n, err := output.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("write = %d, %v", n, err)
		}
	}
	if !output.truncated || output.Len() != remoteWorkOutputLimit || !strings.HasSuffix(output.String(), "y") {
		t.Fatal("command output limit was not applied")
	}
}
