//go:build !windows

package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	pinative "miya/internal/agent/pi/native"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/prefs"
	svcproto "miya/internal/service/protocol"
	desktopui "miya/internal/ui"
)

func editBranchThread(agent string) model.Thread {
	return model.Thread{ID: 1, Agent: agent, ServerID: "source", Title: "Build options", HistoryLoaded: true, Resumed: true, Draft: "unsent", Messages: []model.Message{
		{ID: 10, Role: "user", Content: "Prepare the build"},
		{ID: 11, Role: "assistant", Content: "Ready", Status: "completed"},
		{ID: 12, Role: "user", Content: "Install both"},
		{ID: 13, Role: "assistant", Content: "Installed both", Status: "completed"},
		{ID: 14, Role: "user", Content: "Install both"},
	}}
}

type branchEditorHost struct {
	desktopui.Host
	sent svcproto.Rewind
	err  error
}

func (h *branchEditorHost) EditInBranch(thread, message int, text string) (int, error) {
	h.sent = svcproto.Rewind{Thread: thread, Message: message, Text: text}
	return 2, h.err
}

func (h *branchEditorHost) RestorePreviewFetch(_, _ int) func() svcproto.RestorePreview {
	panic("an edit in a new branch must never prepare a file restore")
}

func TestEditInBranchEditor(t *testing.T) {
	for _, agent := range []string{catalog.Pi, catalog.Antigravity} {
		for _, theme := range []string{"light", "dark"} {
			t.Run(agent+"/"+theme, func(t *testing.T) {
				tools := t.TempDir()
				t.Setenv("PATH", tools)
				if err := os.WriteFile(filepath.Join(tools, "agy"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
					t.Fatal(err)
				}
				app, tt := testApp(t)
				defer tt.Close()
				c := app.C.(*controller.Controller)
				host := &branchEditorHost{Host: app.C}
				app.C = host
				app.Appearance = theme
				tt.SetDark(theme == "dark")
				edit, send := "Edit message", "Send in new branch"
				if agent == catalog.Antigravity {
					tt.SetLocale("zh-Hans")
					defer tt.SetLocale("en")
					edit, send = "编辑消息", "在新分支中发送"
				}
				src := editBranchThread(agent)
				src.Messages = src.Messages[:4]
				c.SetThreads([]model.Thread{src, {ID: 2, Agent: agent, HistoryLoaded: true, Title: "Branch"}})
				c.SetActive(src.ID)
				app.Refresh()
				tt.Frame()
				tt.Advance(time.Second)
				r, ok := tt.Find("Install both")
				if !ok {
					t.Fatal(tt.Texts())
				}
				tt.MoveTo(ui.Point{X: r.X + 4, Y: r.Y + 4})
				tt.Frame()
				saveMobileNativeSnapshot(t, tt, "edit-hover-"+agent+"-"+theme)
				if err := tt.Click(edit); err != nil {
					t.Fatal(err)
				}
				if !tt.Focused(edit) || app.EditText != "Install both" || !tt.HasText(send) {
					t.Fatalf("editor text %q, labels %q", app.EditText, tt.Texts())
				}
				tt.Key(ui.Cmd, ui.KeyA)
				tt.Type("Install desktop")
				tt.Frame()
				saveMobileNativeSnapshot(t, tt, "edit-branch-"+agent+"-"+theme)
				host.err = errors.New("not connected")
				tt.Key(0, ui.KeyEnter)
				tt.Frame()
				if c.Active() != src.ID || app.EditText != "Install desktop" || !tt.HasText(send) || app.Notice != host.err.Error() {
					t.Fatal("failed send lost the edit")
				}
				host.err = nil
				if err := tt.Click(send); err != nil {
					t.Fatal(err)
				}
				if host.sent != (svcproto.Rewind{Thread: 1, Message: 12, Text: "Install desktop"}) || c.Active() != 2 || tt.HasText(send) {
					t.Fatalf("sent %+v, active %d", host.sent, c.Active())
				}
			})
		}
	}
}

func TestEditInBranchAntigravityHistory(t *testing.T) {
	for _, action := range []string{"edit", "fork"} {
		t.Run(action, func(t *testing.T) { checkAntigravityBranch(t, action) })
	}
}

func checkAntigravityBranch(t *testing.T, action string) {
	c, d := antigravityController(t)
	c.Serial = 20
	src := editBranchThread(catalog.Antigravity)
	src.Messages[2].Attachments = []string{filepath.Join(c.Cwd, "notes.txt")}
	src.Messages[2].Content += "\n📎 notes.txt"
	c.SetThreads([]model.Thread{src})
	var id int
	if action == "fork" {
		var err error
		id, err = c.ForkThread(src.ID, 12)
		if err != nil || c.Draft() != "Install both" || c.Current().Busy {
			t.Fatalf("expected an unsent fork draft: %q, %v", c.Draft(), err)
		}
		c.RememberDraft("Install desktop")
		if sent := c.SendDraft(false); sent != id {
			t.Fatalf("draft sent to %d instead of %d: %s", sent, id, c.LastSubmitError)
		}
	} else {
		var err error
		id, err = c.EditInBranch(src.ID, 12, "Install desktop")
		if err != nil {
			t.Fatal(err)
		}
	}
	waitCodexResume(t, c, d, func() bool { return !c.ThreadWithID(id).Busy })
	branch := c.ThreadWithID(id)
	if !reflect.DeepEqual(c.ThreadWithID(src.ID), src) || branch.ServerID != "fixture-chat" || branch.PendingBranch != nil || len(branch.Messages) != 3 || branch.Messages[2].Content != "Install desktop\n📎 notes.txt" {
		t.Fatalf("incorrect branch: %+v", branch)
	}
	sent, err := os.ReadFile(filepath.Join(c.Cwd, "sent"))
	if err != nil || !strings.Contains(string(sent), "Prepare the build") || !strings.Contains(string(sent), "Ready") || !strings.Contains(string(sent), "notes.txt") || strings.Contains(string(sent), "Install both") || strings.Contains(string(sent), "Installed both") {
		t.Fatalf("incorrect context: %s, %v", sent, err)
	}
}

func TestEditInBranchRejectsStaleEdits(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := serverController(t.TempDir(), "")
	c.Serial = 20
	for _, state := range []string{"running", "loading", "read-only", "pending", "missing", "assistant", "empty", "unavailable"} {
		src := editBranchThread(catalog.Pi)
		target, text := 12, "revised"
		switch state {
		case "running":
			src.Busy = true
		case "loading":
			src.Loading = true
		case "read-only":
			src.ReadOnly = true
		case "pending":
			src.TaskPending = true
		case "missing":
			target = 101
		case "assistant":
			target = 11
		case "empty":
			text = "  "
		}
		c.SetThreads([]model.Thread{src})
		if id, err := c.EditInBranch(src.ID, target, text); err == nil || id != 0 || !reflect.DeepEqual(c.Threads(), []model.Thread{src}) {
			t.Fatalf("%s: id %d, error %v, threads %+v", state, id, err, c.Threads())
		}
	}
}

func TestForkDraftBeforeServiceSnapshot(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	f := newServiceFixture(t)
	src := editBranchThread(catalog.Pi)
	path := filepath.Join(f.C.Cwd, "notes.txt")
	src.Messages[0].Content += "\n📎 notes.txt"
	src.Messages[0].Attachments = []string{path}
	f.serv.Do(func() {
		f.C.Serial = 20
		f.C.SetThreads([]model.Thread{src})
	})
	w := f.window()
	defer w.Cancel()
	defer w.Remote.Close()
	var id int
	f.win.Do(func() {
		w.SelectThread(src)
		var err error
		id, err = w.ForkThread(src.ID, src.Messages[0].ID)
		if err != nil {
			t.Error(err)
			return
		}
		// The service can only publish the new thread into this window
		// after this callback returns. Switch away in the meantime.
		if w.Active() != id || w.Draft() != "Prepare the build" || w.Current().ID != 0 || w.SendDraft(false) != 0 {
			t.Error("draft did not wait for the branch metadata")
		}
		w.SelectThread(src)
	})
	if t.Failed() {
		return
	}
	f.waitWindow("branch metadata", func() bool { return w.ThreadWithID(id).ID != 0 })
	f.win.Do(func() {
		w.SelectThread(model.Thread{ID: id})
		if len(w.Threads()) != 2 || len(w.Current().Messages) != 0 || w.Draft() != "Prepare the build" || !reflect.DeepEqual(w.Attachments(), []string{path}) {
			t.Errorf("unexpected draft after switching back: %q, %v", w.Draft(), w.Attachments())
		}
	})
}

func TestEditInBranchService(t *testing.T) {
	for _, mode := range []string{"native", "first", "missing-history", "fork-draft"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
			f := newServiceFixture(t)
			// Keep window actions on the same executor as state pushes. The
			// service needs its own executor to answer synchronous window RPCs.
			prefs.Save("notifications-completion", "off")
			bin := filepath.Join(t.TempDir(), "pi")
			if err := os.WriteFile(bin, []byte(branchPiRPC), 0700); err != nil {
				t.Fatal(err)
			}
			src := editBranchThread(catalog.Pi)
			src.AgentConfig = model.AgentConfig{Set: true, Model: "my-model", Effort: "medium"}
			src.PermissionPolicy = "on-request"
			session := filepath.Join(f.C.Cwd, "source.jsonl")
			if mode != "missing-history" {
				if err := os.WriteFile(session, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			pinative.SaveRecord(src, session)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f.serv.Do(func() {
				f.C.Ctx, f.C.Serial, f.C.Pi.Binary = ctx, 20, bin
				f.C.SetThreads([]model.Thread{src})
			})
			w := f.window()
			defer w.Cancel()
			defer w.Remote.Close()
			f.win.Do(func() { w.SelectThread(src) })
			f.waitWindow("source messages", func() bool { return len(w.Current().Messages) == len(src.Messages) })
			target, wantMessages := 12, 3
			if mode == "first" {
				target, wantMessages = 10, 1
			}
			var id int
			if mode == "fork-draft" {
				var err error
				f.win.Do(func() { id, err = w.ForkThread(src.ID, target) })
				if err != nil {
					t.Fatal(err)
				}
				f.waitWindow("unsent fork in the requesting window", func() bool {
					return w.Active() == id && len(w.Current().Messages) == 2 && w.Draft() == "Install both"
				})
				if _, err := os.Stat(filepath.Join(f.C.Cwd, "sent")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("fork sent a prompt before the user submitted the draft")
				}
				f.win.Do(func() {
					w.RememberDraft("Install desktop")
					if sent := w.SendDraft(false); sent != id {
						t.Errorf("sent to %d, want %d: %s", sent, id, w.LastSubmitError)
					}
				})
				if t.Failed() {
					return
				}
			} else {
				var err error
				f.win.Do(func() { id, err = w.EditInBranch(src.ID, target, "Install desktop") })
				if err != nil {
					t.Fatal(err)
				}
				f.win.Do(func() { w.SelectThread(model.Thread{ID: id}) })
			}
			var branch, source model.Thread
			f.waitWindow("edited branch", func() bool {
				branch = w.Current()
				return branch.ID == id && len(w.Threads()) == 2 && len(branch.Messages) == wantMessages && branch.ServerID != "" && !branch.Busy
			})
			f.serv.Do(func() { source = f.C.ThreadWithID(src.ID) })
			original, err := pinative.LoadRecord("source")
			if err != nil || !reflect.DeepEqual(source, src) || !reflect.DeepEqual(original.Thread, src) || original.SessionFile != session {
				t.Fatalf("source changed: %+v, %v", original, err)
			}
			if id == src.ID || branch.Draft != "" || branch.AgentConfig != src.AgentConfig || branch.PermissionPolicy != src.PermissionPolicy || len(branch.Messages) != wantMessages || branch.Messages[wantMessages-1].Content != "Install desktop" {
				t.Fatalf("unexpected branch: %+v", branch)
			}
			if wantMessages > 1 && (branch.Messages[0].ID == 10 || branch.Messages[1].Content != "Ready") {
				t.Fatalf("incorrect prefix: %+v", branch.Messages)
			}
			sent, err := os.ReadFile(filepath.Join(f.C.Cwd, "sent"))
			if err != nil || !strings.Contains(string(sent), "Install desktop") || strings.Contains(string(sent), "Install both") || strings.Contains(string(sent), "Installed both") {
				t.Fatalf("sent %s, %v", sent, err)
			}
			if (branch.ServerID == "native-branch") != (mode == "native" || mode == "fork-draft") || strings.Contains(string(sent), "Prepare the build") != (mode == "missing-history") {
				t.Fatalf("session %q, sent %s", branch.ServerID, sent)
			}
		})
	}
}

const branchPiRPC = `#!/bin/sh
session=fresh
case "$*" in *"--session "*source.jsonl*) session=source ;; esac
while IFS= read -r line; do
  id=${line#*'"id":"'}
  id=${id%%'"'*}
  case "$line" in
    *'"type":"get_state"'*) data='{"sessionId":"'"$session"'","sessionFile":"'"$session"'.jsonl"}' ;;
    *'"type":"get_fork_messages"'*)
      data='{"messages":[{"entryId":"u1","text":"Prepare the build"},{"entryId":"u2","text":"Install both"},{"entryId":"u3","text":"Install both"}]}' ;;
    *'"entryId":"u2"'*'"type":"fork"'*)
      test "$session" = source || exit 1
      echo '{"type":"session_start"}'
      session=native-branch
      data='{"cancelled":false}' ;;
    *'"type":"prompt"'*)
      test "$session" != source || exit 2
      echo "$line" >sent
      echo '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"stop"}]}'
      data='{}' ;;
    *) exit 3 ;;
  esac
  printf '{"id":"%s","type":"response","success":true,"data":%s}\n' "$id" "$data"
done
`
