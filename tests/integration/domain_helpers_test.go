//go:build !windows

package integration

import (
	"os/exec"
	"path/filepath"
	"testing"

	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
)

func testRepo(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	runGit(t, dir, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(dir, "a.txt"), "one\n")
	runGit(t, dir, "add", "a.txt")
	runGit(t, dir, "commit", "-q", "-m", "initial")
	writeFile(t, filepath.Join(dir, "a.txt"), "one\ntwo\n")
	runGit(t, dir, "add", "a.txt")
	writeFile(t, filepath.Join(dir, "a.txt"), "one\ntwo\nthree\n")
	writeFile(t, filepath.Join(dir, "c.txt"), "new\n")
}

func failedPiThread() model.Thread {
	return model.Thread{ID: 1, Agent: catalog.Pi, ServerID: "pi-old", HistoryLoaded: true, Resumed: true, Title: "Install", Messages: []model.Message{
		{ID: 10, Role: "user", Content: "Prepare the build"},
		{ID: 11, Role: "assistant", Content: "Ready", Status: "completed"},
		{ID: 12, Role: "user", Content: "Install both"},
		{ID: 13, Role: "error", Content: "400 invalid_request_error: unknown thread"},
	}}
}

const fakePiRewind = `#!/bin/sh
session=pi-old
file=original.jsonl
while IFS= read -r line; do
  id=${line#*'"id":"'}
  id=${id%%'"'*}
  case "$line" in
    *'"type":"get_state"'*) data='{"sessionId":"'"$session"'","sessionFile":"'"$file"'"}' ;;
    *'"type":"get_fork_messages"'*)
      text="Install both"
      if [ "$TEST_MODE" = mismatch ]; then text="Different"; fi
      data='{"messages":[{"entryId":"u1","text":"Prepare the build"},{"entryId":"u2","text":"'"$text"'"}]}' ;;
    *'"entryId":"u2"'*'"type":"fork"'*)
      if [ "$TEST_MODE" = cancel ]; then data='{"cancelled":true}'; else
        data='{"cancelled":false}'
        session=pi-new
        file=new.jsonl
      fi ;;
    *'"type":"prompt"'*)
      echo "$line" >sent
      if [ "$TEST_MODE" = billing-error ]; then
        printf '{"id":"%s","type":"response","success":true,"data":{}}\n' "$id"
        echo '{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"402 billing_error"}}'
        echo '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"error"}]}'
        continue
      fi
      test "$session" = pi-new || exit 1
      echo '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"stop"}]}'
      data='{}' ;;
    *) data='{}' ;;
  esac
  printf '{"id":"%s","type":"response","success":true,"data":%s}\n' "$id" "$data"
done
`
