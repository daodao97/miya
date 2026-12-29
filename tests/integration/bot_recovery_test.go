//go:build !windows

package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"miya/internal/agent/catalog"
	codex "miya/internal/agent/codex/native"
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/bot"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	mcpconfig "miya/internal/mcp/config"
	"miya/internal/remote"
)

// Extend the offline ACP peer with the observed ordering. A missing result
// must not be repaired by sending another prompt to the peer.
const botRecoveryCases = `
      *'"method":"session/prompt"'*'recovery-'*)
        printf 'prompt\n' >> "$MIYA_TEST_PROMPT_LOG"
        chunk() {
          printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"agent_message_chunk","messageId":"%s","content":{"type":"text","text":"%s"}}}}\n' "$1" "$2" "$3"
        }
        case "$line" in
          *recovery-empty*)
            printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking"}}}}'
            printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"tool_call","toolCallId":"test-1","kind":"read","status":"failed"}}}'
            reply '{"stopReason":"end_turn"}'
            ;;
          *recovery-late*)
            reply '{"stopReason":"end_turn"}'
            sleep 0.12
            chunk other-chat other wrong
            chunk fixture-chat new "fixed "
            sleep 0.04
            chunk fixture-chat new report
            ;;
          *recovery-replay*)
            reply '{"stopReason":"end_turn"}'
            sleep 0.08
            chunk fixture-chat ok "second report"
            ;;
          *recovery-no-reason*)
            chunk fixture-chat no-reason "not confirmed"
            reply '{}'
            ;;
          *recovery-progress*)
            chunk fixture-chat progress "Checking files"
            printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"tool_call","toolCallId":"test-2","kind":"read","status":"failed"}}}'
            reply '{"stopReason":"end_turn"}'
            ;;
          *recovery-overtaken*|*recovery-just-tool*)
            case "$line" in
              *recovery-overtaken*) chunk fixture-chat before "Checking files" ;;
              *) chunk fixture-chat working "Working on it" ;;
            esac
            reply '{"stopReason":"end_turn"}'
            sleep 0.05
            printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"tool_call","toolCallId":"test-3","kind":"read","status":"failed"}}}'
            case "$line" in
              *recovery-overtaken*)
                sleep 0.5
                chunk fixture-chat after "late final report"
                ;;
            esac
            ;;
          *recovery-cancel*)
            chunk fixture-chat cancelled "partial"
            reply '{"stopReason":"cancelled"}'
            ;;
          *recovery-waiting*)
            reply '{"stopReason":"waiting"}'
            ;;
          *recovery-normal*)
            chunk fixture-chat ok "second report"
            reply '{"stopReason":"end_turn"}'
            ;;
          *) exit 9 ;;
        esac
        ;;
`

func recoveryFixture(t *testing.T) (*serviceFixture, int, string, string) {
	t.Helper()
	enabled := mcpconfig.Enabled
	mcpconfig.Enabled = true
	t.Cleanup(func() { mcpconfig.Enabled = enabled })
	dir := t.TempDir()
	log := filepath.Join(dir, "prompts")
	t.Setenv("MIYA_TEST_PROMPT_LOG", log)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	const marker = `      *'"method":"session/prompt"'*'"text":"start steering"'*)`
	peer := strings.Replace(fakeACP, marker, botRecoveryCases+marker, 1)
	if peer == fakeACP {
		t.Fatal("missing prompt fixture marker")
	}
	peer = strings.Replace(peer, `"agentCapabilities":{"sessionCapabilities":{`, `"agentInfo":{"version":"1.5.28"},"agentCapabilities":{"sessionCapabilities":{"fork":{},`, 1)
	if err := os.WriteFile(filepath.Join(dir, "agy"), []byte(peer), 0700); err != nil {
		t.Fatal(err)
	}
	f := newServiceFixture(t)
	var id int
	var ref string
	var err error
	f.serv.Do(func() {
		c := f.C
		c.SetAgentEnabled(catalog.Antigravity, true)
		c.InitBots(filepath.Join(dir, "bots"))
		var b bot.View
		b, err = c.CreateBot(bot.CreateInput{Name: "Miya", Agent: model.AgentClaude, Policy: "on-request"})
		if err != nil {
			return
		}
		id = c.NextID()
		th := model.Thread{ID: id, Agent: model.AgentClaude, ProfileID: c.DefaultProfileID(model.AgentClaude), ServerID: "home-chat", Loaded: true, HistoryLoaded: true, Resumed: true}
		c.AddThread(b.HomePath, th)
		ref = c.ThreadRef(th).URL()
	})
	if err != nil || ref == "" {
		t.Fatalf("bot fixture: %v", err)
	}
	return f, id, ref, log
}

func awaitRecovery(t *testing.T, f *serviceFixture, label string, check func() bool) {
	t.Helper()
	for until := time.Now().Add(8 * time.Second); time.Now().Before(until); {
		ok := false
		f.serv.Do(func() { ok = check() })
		if ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for " + label)
}

func recoveryPrompt(t *testing.T, f *serviceFixture, caller int, previous, kind, notify string) dg.Task {
	t.Helper()
	args := map[string]any{"request_id": kind, "task": "recovery-" + kind, "notify": notify}
	op := "start_task"
	if previous != "" {
		op = "tell_task"
		args["task_id"] = previous
	} else {
		args["agent"] = catalog.Antigravity
		f.serv.Do(func() { args["project"] = f.C.Cwd })
	}
	result, err := collaborationMCPCall(t, f, caller, op, args)
	if err != nil {
		t.Fatal(err)
	}
	task := waitCollaborationTask(t, f, result["task_id"].(string))
	awaitRecovery(t, f, "release", func() bool { return f.C.Collaboration.Execution(task.ID) == nil })
	return task
}

func TestBotRecoveryACPResultBoundToPrompt(t *testing.T) {
	f, id, _, log := recoveryFixture(t)
	prev := ""
	for i, tc := range []struct {
		kind  string
		state dg.State
		text  string
	}{
		{"empty", dg.Failed, ""},
		{"late", dg.Completed, "fixed report"},
		{"normal", dg.Completed, "second report"},
		{"replay", dg.Failed, ""},
		{"no-reason", dg.Failed, ""},
		{"progress", dg.Failed, ""},
		{"overtaken", dg.Completed, "late final report"},
		{"just-tool", dg.Failed, ""},
		{"cancel", dg.Interrupted, ""},
		{"waiting", dg.Failed, ""},
	} {
		task := recoveryPrompt(t, f, id, prev, tc.kind, "none")
		if task.State != tc.state || task.Result.Text != tc.text || task.PreviousTaskID != prev ||
			(tc.text == "" && (task.Result.Availability != dg.ResultUnavailable || task.Result.Error == "")) ||
			(tc.text != "" && task.Result.Availability != dg.ResultAvailable) {
			t.Errorf("%s: state=%s result=%+v", tc.kind, task.State, task.Result)
		}
		var state string
		f.serv.Do(func() {
			worker, _ := f.C.ThreadByReference(task.Target)
			state, _ = f.C.HandoffState(worker.ID)
		})
		if state != string(task.State) {
			t.Errorf("%s: worker status %s disagrees with execution %s", tc.kind, state, task.State)
		}
		if data, err := os.ReadFile(log); err != nil || strings.Count(string(data), "prompt") != i+1 {
			t.Fatalf("unexpected prompt count after %s: %q, %v", tc.kind, data, err)
		}
		prev = task.ID
	}
}

func phoneRecoveryCall(t *testing.T, f *serviceFixture, from, op string, args map[string]any) map[string]any {
	t.Helper()
	got, err := collaborationPhoneCall(t, f, op, from, args)
	if err != nil {
		t.Fatalf("%s: %v", op, err)
	}
	return got
}

func TestBotRecoveryStopDoesNotChangeReceiving(t *testing.T) {
	f, id, ref, _ := recoveryFixture(t)
	for _, busy := range []bool{false, true} {
		f.serv.Do(func() {
			f.C.Update(id, func(th *model.Thread) { th.Busy = busy })
			f.C.StopThread(id)
			f.C.Update(id, func(th *model.Thread) { th.Busy = false })
		})
		list, err := collaborationUserCall(t, f, "list_tasks", ref, nil)
		if err != nil || list["paused"] != false {
			t.Fatalf("stop busy=%v set a permanent pause: %v %v", busy, list, err)
		}
	}
}

func TestBotRecoveryPausedPrivateChatContinuesOnce(t *testing.T) {
	f, id, ref, log := recoveryFixture(t)
	s := f.C.Collaboration
	if got := phoneRecoveryCall(t, f, ref, "pause", nil); got["paused"] != true {
		t.Fatal("phone pause was not committed")
	}
	if _, err := collaborationMCPCall(t, f, id, "resume", map[string]any{}); err == nil {
		t.Fatal("agent changed the receiving setting")
	}
	first := recoveryPrompt(t, f, id, "", "empty", "on_finish")
	if first.State != dg.Failed || first.Result.Text != "" {
		t.Fatal("missing reply was reported as successful")
	}
	if _, err := collaborationMCPCall(t, f, id, "unwatch_task", map[string]any{"request_id": "keep", "task_id": first.ID}); err != nil {
		t.Fatal(err)
	}
	firstRev := first.Revision
	second := recoveryPrompt(t, f, id, first.ID, "late", "on_finish")
	repeated := recoveryPrompt(t, f, id, first.ID, "late", "on_finish")
	if second.ID != repeated.ID || second.Target != first.Target || second.SessionEpoch == first.SessionEpoch || second.Result.Text != "fixed report" {
		t.Fatal("continuation was not bound to one new execution in the existing session")
	}
	// A fresh desktop connection and a phone read must agree, without
	// changing either the watch or the owner's explicit pause.
	list, err := collaborationUserCall(t, f, "list_tasks", ref, map[string]any{})
	if err != nil || list["paused"] != true || len(list["tasks"].([]any)) != 2 {
		t.Fatalf("unexpected list after reconnect: %v", err)
	}
	read := phoneRecoveryCall(t, f, ref, "read_task", map[string]any{"task_id": second.ID})
	if read["notification"] != "pending" || read["receiving_paused"] != true || read["result"].(map[string]any)["text"] != second.Result.Text {
		t.Fatal("phone did not get the saved reply while paused")
	}
	var sent int
	var sendErr string
	send := func(message string) {
		t.Helper()
		f.serv.Do(func() {
			sent = f.C.Submit(model.SendRequest{ThreadID: id, Text: message})
			sendErr = f.C.LastSubmitError
		})
		if sent != id {
			t.Fatalf("lost the private chat on send: id=%d, error=%s", sent, sendErr)
		}
	}
	count := func(prefix string) int {
		n := 0
		for _, m := range f.C.ThreadWithID(id).Messages {
			if m.Role == "user" && strings.HasPrefix(m.Content, prefix) {
				n++
			}
		}
		return n
	}
	tick := func() {
		t.Helper()
		if _, err := s.Call(func() (any, error) { s.Tick(); return nil, nil }); err != nil {
			t.Fatal(err)
		}
	}
	send("private message")
	awaitRecovery(t, f, "ordinary reply during pause", func() bool {
		th := f.C.ThreadWithID(id)
		return !th.Busy && assistantText(th) == "partial done"
	})
	tick()
	if watch, _, paused := s.Manager.Notification(second.ID, ref); !paused || watch.State != dg.NotifyPending {
		t.Fatal("new user message or manual read bypassed automatic pause")
	}
	send("continue this conversation")
	resumed, err := collaborationUserCall(t, f, "resume", ref, nil)
	if err != nil || resumed["paused"] != false {
		t.Fatalf("resume: %v", err)
	}
	tick()
	if watch, _, paused := s.Manager.Notification(second.ID, ref); paused || watch.State != dg.NotifyPending {
		t.Fatal("notice interrupted the busy private chat")
	}
	awaitRecovery(t, f, "idle completion delivery", func() bool {
		w, _, paused := s.Manager.Notification(second.ID, ref)
		return !paused && w.State == dg.NotifyDelivered && !f.C.ThreadWithID(id).Busy && s.Reservation(id) == ""
	})
	for i := 0; i < 2; i++ {
		if _, err := s.Call(func() (any, error) {
			return nil, s.Manager.Observe(dg.Event{TaskID: second.ID, State: dg.Completed, Target: second.Target, SessionEpoch: second.SessionEpoch, Sequence: second.LastSequence + uint64(i+1), Result: dg.Result{Text: "duplicate"}})
		}); err != nil {
			t.Fatal(err)
		}
		phoneRecoveryCall(t, f, ref, "resume", nil)
		tick()
	}
	var notices, prompts, cards int
	var owner bool
	f.serv.Do(func() {
		notices = count(model.DelegationNoticeHeading)
		prompts = count("private message") + count("continue this conversation")
		_, owner = f.C.BotForPath(f.C.ThreadWorkspace(id))
		for _, m := range f.C.ConversationThread(id).Messages {
			for _, card := range m.Delegations {
				if card.TaskID == second.ID && m.Role == "tool" {
					cards++
				}
			}
		}
	})
	if notices != 1 || prompts != 2 || !owner || cards != 2 {
		t.Fatalf("notices=%d, prompts=%d, in Bot=%v, matching tool cards=%d", notices, prompts, owner, cards)
	}
	if saved, _ := s.Manager.Read(second.ID); saved.Result.Text != second.Result.Text || saved.Revision != second.Revision {
		t.Fatal("duplicate receipt changed a fixed reply")
	}
	if saved, _ := s.Manager.Read(first.ID); saved.Revision != firstRev || saved.Result.Text != "" {
		t.Fatal("continuation changed the first execution")
	}
	if data, err := os.ReadFile(log); err != nil || strings.Count(string(data), "prompt") != 2 {
		t.Fatal("replayed a native prompt")
	}
}

func TestBotRecoveryPhoneIgnoresStaleWorkspaceCopy(t *testing.T) {
	c := testController()
	c.Cwd = "/active"
	c.SetThreads([]model.Thread{{ID: 1, ServerID: "current"}})
	c.ProjectCache = map[string][]model.Thread{c.Cwd: {{ID: 2, ServerID: "stale"}}}
	for _, r := range []remote.Request{{Thread: 2}, {Thread: 2, ServerID: "stale", Project: c.Cwd}} {
		if c.PhoneThreadFor(r).Found {
			t.Fatal("phone resolved a removed chat from a stale workspace copy")
		}
	}
}

func TestBotRecoveryCodexPhoneSendAndIdleContinuation(t *testing.T) {
	f, taken, _, log := recoveryFixture(t)
	c := f.C
	var project, home string
	var err error
	f.serv.Do(func() {
		project = c.Cwd
		var b bot.View
		b, err = c.CreateBot(bot.CreateInput{Name: "Codex bot", Agent: model.AgentCodex, Policy: "on-request"})
		home = b.HomePath
	})
	if err != nil {
		t.Fatal(err)
	}
	bin, err := filepath.Abs("testdata/codex-server.py")
	if err != nil {
		t.Fatal(err)
	}
	client, err := codex.Start(context.Background(), bin, home)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var source codex.ThreadResponse
	if err := client.Call(context.Background(), "thread/start", map[string]any{"cwd": home}, &source); err != nil {
		t.Fatal(err)
	}
	var id int
	var ref string
	f.serv.Do(func() {
		c.Client = client
		c.SetReady(true)
		id = c.NextID()
		th := model.Thread{ID: id, Agent: model.AgentCodex, ProfileID: c.DefaultProfileID(model.AgentCodex), ServerID: source.Thread.ID, Title: "Private", Loaded: true, HistoryLoaded: true, Resumed: true}
		c.AddThread(home, th)
		ref = c.ThreadRef(th).URL()
	})
	go func() {
		for event := range client.Events() {
			c.Dispatch(func() { c.Handle(event) })
		}
	}()
	r := remote.Request{Op: "send", Thread: taken, ServerID: source.Thread.ID, Agent: model.AgentCodex, Project: home, Text: "phone after reconnect"}
	var thread int
	var msg, cwd string
	f.serv.Do(func() {
		got := c.PhoneSend(r, nil)
		thread, msg, cwd = got.Thread, got.Err, c.Cwd
	})
	if thread != id || msg != "" || cwd != project {
		t.Fatalf("reconnected phone lost private route or changed desktop workspace: id %d, error %q, changed=%t", thread, msg, cwd != project)
	}
	awaitRecovery(t, f, "Codex phone reply", func() bool {
		th := c.ThreadWithID(id)
		return !th.Busy && strings.Contains(assistantText(th), "final authoritative text")
	})
	first := recoveryPrompt(t, f, id, "", "normal", "on_finish")
	s := c.Collaboration
	awaitRecovery(t, f, "first Codex continuation", func() bool {
		w, _, paused := s.Manager.Notification(first.ID, ref)
		return !paused && w.State == dg.NotifyDelivered && !c.ThreadWithID(id).Busy && s.Reservation(id) == ""
	})
	second := recoveryPrompt(t, f, id, first.ID, "late", "on_finish")
	awaitRecovery(t, f, "second Codex continuation", func() bool {
		w, _, paused := s.Manager.Notification(second.ID, ref)
		return !paused && w.State == dg.NotifyDelivered && !c.ThreadWithID(id).Busy && s.Reservation(id) == ""
	})
	f.serv.Do(func() {
		r.ServerID = "no-longer-listed"
		got := c.PhoneSend(r, nil)
		thread, msg = got.Thread, got.Err
	})
	if thread != 0 || msg == "" {
		t.Fatal("unresolved stable ID silently fell back to a reused number")
	}
	var notices int
	var wrong bool
	f.serv.Do(func() {
		for _, m := range c.ThreadWithID(id).Messages {
			if m.Role == "user" && strings.HasPrefix(m.Content, model.DelegationNoticeHeading) {
				notices++
			}
		}
		wrong = c.Cwd != project || c.ThreadWorkspace(id) != home || len(c.ThreadWithID(taken).Messages) > 0
	})
	if notices != 2 || wrong {
		t.Fatalf("notices=%d, wrong route=%v", notices, wrong)
	}
	if data, err := os.ReadFile(log); err != nil || strings.Count(string(data), "prompt") != 2 {
		t.Fatal("Codex continuation repeated the AGY input")
	}
}

func TestBotRecoveryApprovalAndColdWorkerHistory(t *testing.T) {
	f, id, ref, _ := recoveryFixture(t)
	phoneRecoveryCall(t, f, ref, "pause", nil)
	var project string
	f.serv.Do(func() { project = f.C.Cwd })
	result, err := collaborationMCPCall(t, f, id, "start_task", map[string]any{"agent": catalog.Antigravity, "project": project, "request_id": "approval", "task": "inspect the synthetic fixture", "notify": "on_finish"})
	if err != nil {
		t.Fatal(err)
	}
	taskID := result["task_id"].(string)
	s := f.C.Collaboration
	var target int
	awaitRecovery(t, f, "actual ACP approval", func() bool {
		task, _ := s.Manager.Read(taskID)
		run := s.Execution(task.ID)
		if run == nil {
			return false
		}
		target = run.Thread
		return task.State == dg.Running && task.WaitCause == "approval_or_input" && f.C.ThreadAwaitsUser(f.C.ThreadWithID(target)) && !f.C.ThreadAwaitsUser(f.C.ThreadWithID(id))
	})
	f.serv.Do(func() {
		a := f.C.Approvals()[0]
		if a.ProfileID != f.C.ThreadWithID(target).ProfileID || a.TurnID != f.C.ThreadWithID(target).TurnID {
			err = errors.New("approval lost its execution")
			return
		}
		err = f.C.PhoneApprovalResponse(remote.Request{Approval: a.ID, Allow: true})
	})
	if err != nil {
		t.Fatal(err)
	}
	task := waitCollaborationTask(t, f, taskID)
	if task.Result.Text != "ACP OK" || task.WaitCause != "" {
		t.Fatal("confirmed ACP execution did not settle")
	}
	awaitRecovery(t, f, "release worker", func() bool { return s.Execution(taskID) == nil })
	f.serv.Do(func() {
		f.C.Update(target, func(th *model.Thread) {
			th.Loaded, th.HistoryLoaded, th.Resumed = false, false, false
			th.Messages = nil
		})
	})
	args := map[string]any{"task_id": taskID, "request_id": "normal", "task": "recovery-normal", "notify": "none"}
	if _, err := collaborationMCPCall(t, f, id, "tell_task", args); err == nil || !strings.Contains(err.Error(), "CONTEXT_LOADING") {
		t.Fatalf("cold worker was submitted without its history: %v", err)
	}
	awaitRecovery(t, f, "worker's own saved history", func() bool { return f.C.ThreadWithID(target).HistoryLoaded })
	next := recoveryPrompt(t, f, id, taskID, "normal", "none")
	if next.Result.Text != "second report" || next.Target != task.Target || !s.Manager.Paused(ref) {
		t.Fatal("history recovery changed the target, result, or pause")
	}
}

func TestBotRecoveryReceivingChangesUseControllerOrder(t *testing.T) {
	f, _, ref, _ := recoveryFixture(t)
	for _, options := range [][]string{{"pause", "resume"}, {"resume", "pause"}, {"pause", "resume", "pause"}} {
		var pending []async.Reply
		var err error
		f.serv.Do(func() {
			for _, op := range options {
				var work any
				work, err = f.C.CollaborationUserOp(appmodel.CollaborationRequest{Operation: op, From: ref})
				if err != nil {
					return
				}
				pending = append(pending, work.(async.Reply))
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		for i := len(pending) - 1; i >= 0; i-- {
			if _, err := pending[i](); err != nil {
				t.Fatal(err)
			}
		}
		want := options[len(options)-1] == "pause"
		list, err := collaborationUserCall(t, f, "list_tasks", ref, map[string]any{})
		phone := phoneRecoveryCall(t, f, ref, "list_tasks", map[string]any{})
		if err != nil || list["paused"] != want || phone["paused"] != want || f.C.Collaboration.Manager.Paused(ref) != want {
			t.Fatalf("out-of-order replies undid %v", options)
		}
	}
}
