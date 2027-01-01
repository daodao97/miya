//go:build !windows

package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"miya/internal/agent"
	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	"miya/internal/controller"
	dg "miya/internal/delegation"
	"miya/internal/interaction"
	mcpconfig "miya/internal/mcp/config"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
	serviceserver "miya/internal/service/server"
)

func antigravityController(t *testing.T) (*controller.Controller, *testDispatch) {
	t.Helper()
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_TEST_AGY_NEON", "0")
	mcpEnabled := mcpconfig.Enabled
	mcpconfig.Enabled = true
	t.Cleanup(func() { mcpconfig.Enabled = mcpEnabled })
	tools := t.TempDir()
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(tools, "agy"), []byte(fakeACP), 0700); err != nil {
		t.Fatal(err)
	}
	c := serverController(t.TempDir(), "")
	c.Ctx, c.Cancel = context.WithCancel(context.Background())
	t.Cleanup(c.Cancel)
	d := &testDispatch{}
	c.Run = d.push
	c.SetAgentEnabled(catalog.Antigravity, true)
	return c, d
}

func TestAntigravityACPThroughController(t *testing.T) {
	c, d := antigravityController(t)
	backend := c.BackendFor(catalog.Antigravity)
	waitCodexResume(t, c, d, func() bool { return backend.Commands(c.Cwd, false).Known })
	if got := backend.ModelOptions(); len(got) != 2 || got[1].Value != "fixture-model" || got[1].DefaultEffort != "high" {
		t.Fatalf("discovered models = %+v", got)
	}
	if got := backend.Commands(c.Cwd, false); len(got.PhoneChoices) != 1 || got.PhoneChoices[0].Name != "inspect" {
		t.Fatalf("command catalog = %+v", got)
	}
	t.Setenv("MIYA_TEST_AGY_NEON", "1")
	id := c.Submit(model.SendRequest{Agent: backend.ID(), Text: "hello", Model: "fixture-model", Effort: "low"})
	if id == 0 {
		t.Fatalf("submit failed: %s", c.LastSubmitError)
	}
	// The controller has not processed any ACP startup callbacks yet.
	peer := &serviceserver.Peer{}
	update, _ := peer.Diff(c.ConversationThread(id))
	if len(update.Changed) != 1 || update.Changed[0].Role != "user" || update.Changed[0].Content != "hello" {
		t.Fatalf("message stream before ACP startup = %+v", update)
	}
	first := update.Changed[0]
	waitForAnswer := func(legacyPhone bool) {
		t.Helper()
		waitCodexResume(t, c, d, func() bool { return len(c.Approvals()) > 0 })
		request := c.Approvals()[0]
		if request.Owner() != backend.ID() || request.ThreadID != "fixture-chat" || request.Kind() != interaction.Approval {
			t.Fatalf("wrong approval: %+v", request)
		}
		if legacyPhone {
			if err := c.PhoneApprovalResponse(remote.Request{Approval: request.ID, Allow: true}); err != nil {
				t.Fatal(err)
			}
		} else {
			data, err := json.Marshal(svcproto.Answer{ID: request.ID, Response: interaction.Response{Action: interaction.Allow}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.ServiceRequest(svcproto.Request{Op: "answer", Args: data}); err != nil {
				t.Fatal(err)
			}
		}
		waitCodexResume(t, c, d, func() bool { return len(c.Approvals()) > 0 || !c.ThreadWithID(id).Busy })
		if len(c.Approvals()) != 1 {
			t.Fatal("missing ACP questions")
		}
		form := c.Approvals()[0]
		if form.Kind() != interaction.Questions || len(form.Questions) != 2 || !form.Questions[1].MultiSelect {
			t.Fatalf("unexpected ACP questions: %+v", form)
		}
		reply := interaction.Response{Action: interaction.Submit, Answers: map[string]string{"target": "Local"}, MultiAnswers: map[string][]string{"tests": {"Unit", "UI"}}}
		if err := c.PhoneApprovalResponse(remote.Request{Approval: form.ID, Response: &reply}); err != nil {
			t.Fatal(err)
		}
		waitCodexResume(t, c, d, func() bool { return !c.ThreadWithID(id).Busy })
		if len(c.Approvals()) != 0 {
			t.Fatal("answered approval is still visible")
		}
	}
	waitForAnswer(false)
	thread := c.ThreadWithID(id)
	if thread.Agent != backend.ID() || thread.ServerID != "fixture-chat" || thread.LaunchEffort != "low" ||
		len(thread.Messages) != 3 || thread.Messages[0].ID != first.ID || thread.Messages[0].SentAtMs != first.SentAtMs ||
		thread.Messages[1].Role != "answer" || thread.Messages[1].QuestionAnswer == nil || len(thread.Messages[1].QuestionAnswer.Items) != 2 ||
		thread.Messages[2].Content != "ACP OK" || thread.Messages[2].Status != "completed" {
		t.Fatalf("turn projection = %+v", thread)
	}
	if got := backend.ModelChoices(); !slices.Contains(got, "gemini-4-neon") {
		t.Fatalf("model catalog after opening a new ACP session = %v", got)
	}
	const orchestrator = "gemini-pro-orchestrator-neon"
	models := backend.ModelOptions()
	for kind, want := range map[string][]string{"gemini-4-neon": {"", "low", "xhigh"}, orchestrator: {""}} {
		i := slices.IndexFunc(models, func(o agent.ModelOption) bool { return o.Value == kind })
		if i < 0 || !slices.Equal(models[i].Efforts, want) || models[i].DefaultEffort != "" {
			t.Fatalf("efforts for %q = %+v", kind, models)
		}
	}
	backend.SetModel(orchestrator)
	backend.SetEffort("high")
	if backend.Caps().Effort || backend.Effort() != "" {
		t.Fatal("desktop offers an effort for Orchestrator")
	}
	phone := remote.Request{Options: &remote.SendOptions{Model: orchestrator, Effort: "medium", Policy: "on-request"}}
	if req, err := c.PhoneSendRequest(phone, nil, backend.ID()); err != nil || req.Model != orchestrator || req.Effort != "" || !req.ExplicitSettings {
		t.Fatalf("saved phone effort: request=%+v, err=%v", req, err)
	}
	backend.SetModel("")
	backend.SetEffort("")
	if got := c.Submit(model.SendRequest{ThreadID: id, Text: "again", Model: orchestrator, Effort: "high"}); got != id {
		t.Fatalf("resume submit: got thread %d, want %d", got, id)
	}
	waitForAnswer(true)
	thread = c.ThreadWithID(id)
	if thread.LaunchModel != orchestrator || thread.LaunchEffort != "" || len(thread.Messages) != 6 || thread.Messages[4].Role != "answer" || thread.Messages[5].Content != "ACP OK" {
		t.Fatalf("resumed history = %+v", thread.Messages)
	}

	c.Submit(model.SendRequest{ThreadID: id, Text: "cancel this turn"})
	waitCodexResume(t, c, d, func() bool { return len(c.Approvals()) == 1 })
	c.StopThread(id)
	waitCodexResume(t, c, d, func() bool { return !c.ThreadWithID(id).Busy })
	thread = c.ThreadWithID(id)
	if len(c.Approvals()) != 0 || !thread.StoppedByUser() || len(thread.Messages) != 7 {
		t.Fatalf("cancelled turn = %+v, approvals = %+v", thread, c.Approvals())
	}

	for _, stop := range []bool{true, false} {
		var draft string
		var attachments []string
		c.OnDraftReturned = func(threadID int, text string, paths []string) {
			if threadID == id {
				draft, attachments = text, paths
			}
		}
		const text = "return this draft"
		files := []string{filepath.Join(c.Cwd, "fixture.txt")}
		c.Submit(model.SendRequest{ThreadID: id, Text: text, Model: "unavailable-model", Attachments: files})
		if got := c.ThreadWithID(id).Messages; len(got) != 8 || !slices.Equal(got[7].Attachments, files) {
			t.Fatalf("message before submission = %+v", got)
		}
		if stop {
			c.StopThread(id)
		}
		waitCodexResume(t, c, d, func() bool { return !c.ThreadWithID(id).Busy })
		if draft != text || !slices.Equal(attachments, files) {
			t.Fatalf("returned draft after pre-submission stop=%v: %q, %v", stop, draft, attachments)
		}
		got := c.ThreadWithID(id).Messages
		if stop && len(got) != 7 || !stop && (len(got) != 8 || got[7].Role != "error") {
			t.Fatalf("transcript after pre-submission stop=%v: %+v", stop, got)
		}
	}
}

func TestAntigravitySteer(t *testing.T) {
	c, d := antigravityController(t)
	id := c.Submit(model.SendRequest{Agent: catalog.Antigravity, Text: "start steering"})
	thread := func() model.Thread { return c.ThreadWithID(id) }
	waitCodexResume(t, c, d, func() bool { return len(thread().Messages) == 2 })
	turn := thread().TurnID
	files := []string{filepath.Join(c.Cwd, "note.txt")}
	c.Submit(model.SendRequest{ThreadID: id, Text: "queued", Attachments: files})
	c.SetActive(id)
	c.SetDraft("direct")
	if c.SendDraft(true) != id || c.Draft() != "" {
		t.Fatal("steering did not send the draft")
	}
	th := thread()
	if len(th.Queue) != 1 || th.Queue[0].Text != "queued" || !slices.Equal(userTexts(th), []string{"start steering", "direct"}) {
		t.Fatalf("direct steer: queue=%+v messages=%+v", th.Queue, th.Messages)
	}
	// The first prompt returns end_turn before the second one's output.
	waitCodexResume(t, c, d, func() bool { return len(thread().Messages) >= 4 })
	if th = thread(); !th.Busy || th.TurnID != turn || th.Messages[3].Content != "after direct" {
		t.Fatalf("turn ended early or merged chunks across steer: %+v", th.Messages)
	}
	c.SteerQueued(id, th.Queue[0].ID)
	if th = thread(); len(th.Queue) != 0 || len(th.Messages) != 5 || !slices.Equal(th.Messages[4].Attachments, files) {
		t.Fatalf("queued steer: queue=%+v messages=%+v", th.Queue, th.Messages)
	}
	waitCodexResume(t, c, d, func() bool { return !thread().Busy })
	th = thread()
	if len(th.Messages) != 6 || th.Messages[5].Content != "done" || th.Messages[5].Status != "completed" {
		t.Fatalf("steered turn: %+v", th.Messages)
	}
	for _, m := range th.Messages {
		if m.TurnID != turn {
			t.Fatalf("steer started another turn: %+v", m)
		}
	}

	c.Submit(model.SendRequest{ThreadID: id, Text: "start steering"})
	waitCodexResume(t, c, d, func() bool { return len(thread().Messages) == 8 })
	c.Submit(model.SendRequest{ThreadID: id, Text: "reject", Steer: true, Attachments: files})
	waitCodexResume(t, c, d, func() bool { return len(thread().Queue) == 1 })
	if th = thread(); !th.Busy || len(th.Messages) != 9 || th.Messages[8].Content != "still" ||
		th.Queue[0].Steer || th.Queue[0].Text != "reject" || !slices.Equal(th.Queue[0].Attachments, files) {
		t.Fatalf("rejected steer: queue=%+v messages=%+v", th.Queue, th.Messages)
	}
	c.StopThread(id)
	c.Submit(model.SendRequest{ThreadID: id, Text: "after stop", Steer: true})
	waitCodexResume(t, c, d, func() bool { return !thread().Busy })
	if th = thread(); !th.StoppedByUser() || len(th.Queue) != 2 || th.Queue[1].Text != "after stop" ||
		len(th.Messages) != 9 || th.Messages[8].Content != "still running" {
		t.Fatalf("stopped turn: queue=%+v messages=%+v", th.Queue, th.Messages)
	}
}

func TestAntigravitySteerLostReplyIsNotRetried(t *testing.T) {
	c, d := antigravityController(t)
	id := c.Submit(model.SendRequest{Agent: catalog.Antigravity, Text: "start steering"})
	waitCodexResume(t, c, d, func() bool { return len(c.ThreadWithID(id).Messages) == 2 })
	c.Submit(model.SendRequest{ThreadID: id, Text: "lose reply", Steer: true})
	waitCodexResume(t, c, d, func() bool { return !c.ThreadWithID(id).Busy })
	th := c.ThreadWithID(id)
	if len(th.Queue) != 0 || len(th.Messages) != 4 || th.Messages[2].Content != "lose reply" || th.Messages[3].Role != "error" {
		t.Fatalf("unconfirmed steer: queue=%+v messages=%+v", th.Queue, th.Messages)
	}
}

func TestAntigravitySkipAskAndSendMessageContinuesCleanly(t *testing.T) {
	c, d := antigravityController(t)
	thread := func(id int) model.Thread { return c.ThreadWithID(id) }

	// Case 1: User sends a steer message while an ask_question elicitation is
	// waiting, then skips the question. The steer must fall back to the queue
	// and execute cleanly as the next turn without any ACP -32603 error.
	id := c.Submit(model.SendRequest{Agent: catalog.Antigravity, Text: "ask then steer"})
	if id == 0 {
		t.Fatalf("submit failed: %s", c.LastSubmitError)
	}
	waitCodexResume(t, c, d, func() bool { return len(c.Approvals()) == 1 })
	ask := c.Approvals()[0]
	if ask.Kind() != interaction.Questions {
		t.Fatalf("expected Questions approval, got %+v", ask)
	}

	if got := c.Submit(model.SendRequest{ThreadID: id, Text: "follow up while asking", Steer: true}); got != id {
		t.Fatalf("submit during ask returned %d, want %d", got, id)
	}
	if th := thread(id); len(th.Queue) != 1 || th.Queue[0].Text != "follow up while asking" {
		t.Fatalf("expected steer during ask_question to queue: queue=%+v messages=%+v", th.Queue, th.Messages)
	}
	// Clicking "Steer queued message now" while still awaiting the question must keep it queued.
	c.SteerQueued(id, thread(id).Queue[0].ID)
	if th := thread(id); len(th.Queue) != 1 {
		t.Fatalf("SteerQueued moved message while ask_question was pending: queue=%+v", th.Queue)
	}

	skip := interaction.Response{Action: interaction.Skip}
	if err := c.PhoneApprovalResponse(remote.Request{Approval: ask.ID, Response: &skip}); err != nil {
		t.Fatal(err)
	}
	waitCodexResume(t, c, d, func() bool {
		th := thread(id)
		return !th.Busy && len(th.Queue) == 0 && len(th.Messages) >= 5
	})
	th := thread(id)
	for _, m := range th.Messages {
		if m.Role == "error" {
			t.Fatalf("unexpected error after skipping ask + queued follow-up: %+v", th.Messages)
		}
	}
	if len(th.Messages) != 5 ||
		th.Messages[1].Role != "answer" || !th.Messages[1].QuestionAnswer.Skipped ||
		th.Messages[2].Content != "Skipped ok" ||
		th.Messages[3].Role != "user" || th.Messages[3].Content != "follow up while asking" ||
		th.Messages[4].Content != "Follow-up ok" {
		t.Fatalf("unexpected transcript after Case 1: %+v", th.Messages)
	}

	// Case 2: User skips ask_question and immediately steers, hitting the
	// server-side race where agy has not cleared its waiting state yet and
	// rejects the steer with ACP -32603 ("Can't add this prompt to session ...:
	// the running prompt is waiting for a permission or question answer...").
	// Miya must serialize the cancel reply ahead of the steer, recognize the
	// -32603 rejection, move the prompt to the queue without poisoning the turn,
	// and automatically run it once the skipped turn finishes.
	if got := c.Submit(model.SendRequest{ThreadID: id, Text: "ask then race steer"}); got != id {
		t.Fatalf("case 2 submit failed: %s", c.LastSubmitError)
	}
	waitCodexResume(t, c, d, func() bool { return len(c.Approvals()) == 1 })
	ask2 := c.Approvals()[0]
	if err := c.PhoneApprovalResponse(remote.Request{Approval: ask2.ID, Response: &skip}); err != nil {
		t.Fatal(err)
	}
	if got := c.Submit(model.SendRequest{ThreadID: id, Text: "race after skip", Steer: true}); got != id {
		t.Fatalf("immediate steer after skip returned %d, want %d", got, id)
	}
	waitCodexResume(t, c, d, func() bool {
		th := thread(id)
		return !th.Busy && len(th.Queue) == 0 && len(th.Messages) >= 10
	})
	th = thread(id)
	for _, m := range th.Messages {
		if m.Role == "error" {
			t.Fatalf("unexpected error after skip + immediate steer race: %+v", th.Messages)
		}
	}
	tail := th.Messages[5:]
	if len(tail) != 5 ||
		tail[0].Role != "user" || tail[0].Content != "ask then race steer" ||
		tail[1].Role != "answer" || !tail[1].QuestionAnswer.Skipped ||
		tail[2].Content != "Skipped ok" ||
		tail[3].Role != "user" || tail[3].Content != "race after skip" ||
		tail[4].Content != "Follow-up ok" {
		t.Fatalf("unexpected transcript after Case 2: %+v", tail)
	}
}

func TestAntigravityDelegationDrainsQueuedMessageAfterCompletion(t *testing.T) {
	mcpEnabled := mcpconfig.Enabled
	mcpconfig.Enabled = true
	t.Cleanup(func() { mcpconfig.Enabled = mcpEnabled })
	tools := t.TempDir()
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MIYA_TEST_AGY_NEON", "0")
	if err := os.WriteFile(filepath.Join(tools, "agy"), []byte(fakeACP), 0700); err != nil {
		t.Fatal(err)
	}
	f := newServiceFixture(t)
	f.serv.Do(func() { f.C.SetAgentEnabled(catalog.Antigravity, true) })
	caller := collaborationCaller(t, f, catalog.Claude, "initiator")
	started, err := collaborationMCPCall(t, f, caller, "start_task", map[string]any{
		"request_id": "antigravity-queue", "agent": catalog.Antigravity, "task": "Inspect", "notify": "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	taskID := started["task_id"].(string)
	wait := func(description string, check func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var ready bool
			f.serv.Do(func() { ready = check() })
			if ready {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		task, _ := f.C.Collaboration.Manager.Read(taskID)
		t.Fatalf("timed out waiting for %s: task state = %s, error = %q", description, task.State, task.Result.Error)
	}
	answer := func() {
		t.Helper()
		request := f.C.Approvals()[0]
		if err := f.C.PhoneApprovalResponse(remote.Request{Approval: request.ID, Allow: true}); err != nil {
			t.Error(err)
		}
	}
	var threadID int
	wait("the delegated prompt's approval", func() bool {
		run := f.C.Collaboration.Execution(taskID)
		if run == nil || len(f.C.Approvals()) != 1 {
			return false
		}
		threadID = run.Thread
		return true
	})
	const followUp = "Use the newly configured tool"
	f.serv.Do(func() {
		f.C.Submit(model.SendRequest{ThreadID: threadID, Text: followUp})
		if len(f.C.ThreadWithID(threadID).Queue) != 1 {
			t.Error("the follow-up was not queued during delegation")
		}
		answer()
	})
	wait("the queued prompt to start after the delegation released the thread", func() bool {
		thread := f.C.ThreadWithID(threadID)
		return thread.Busy && len(thread.Queue) == 0 && thread.ExecutionID == "" && len(f.C.Approvals()) == 1
	})
	f.serv.Do(answer)
	wait("the queued prompt to finish", func() bool { return !f.C.ThreadWithID(threadID).Busy })
	if task, err := f.C.Collaboration.Manager.Read(taskID); err != nil || task.State != dg.Completed || task.Result.Text != "ACP OK" {
		t.Fatalf("delegated result = %+v, error = %v", task, err)
	}
	f.serv.Do(func() {
		messages := f.C.ThreadWithID(threadID).Messages
		if len(messages) != 4 || messages[2].Content != followUp || messages[3].Content != "ACP OK" {
			t.Errorf("unexpected follow-up transcript: %+v", messages)
		}
	})
}

// This peer uses stdio only and exercises both initial session establishment and
// a new ACP process resuming the same native conversation.
const fakeACP = `#!/bin/sh
[ "$1" = acp ] || exit 1
models='{"value":"fixture-model","name":"Fixture"}'
legacy='[]'
if [ "$MIYA_TEST_AGY_NEON" = 1 ]; then
    models="$models"',{"value":"gemini-4-neon","name":"Gemini 4 Neon"},{"value":"gemini-pro-orchestrator-neon","name":"Orchestrator (Neon)"}'
    legacy='[{"modelId":"gemini-4-neon-low"},{"modelId":"gemini-4-neon-xhigh"},{"modelId":"gemini-pro-orchestrator-neon"}]'
fi
configs='[{"id":"mode","currentValue":"default"},{"id":"model","currentValue":"fixture-model","options":['"$models"']},{"id":"thought_level","currentValue":"high","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}]'
reply() { printf '{"jsonrpc":"2.0","id":%s,"result":%s}\n' "$id" "$1"; }
while IFS= read -r line; do
    id=${line#*'"id":'}
    id=${id%%,*}
    case "$line" in
      *'"method":"initialize"'*)
        case "$line" in *'"elicitation":{"form":{}}'*) ;; *) exit 8 ;; esac
        reply '{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"list":{},"resume":{},"close":{}},"_meta":{"antigravity":{"systemPrompt":{"append":true}}}}}'
        ;;
      *'"method":"session/list"'*)
        reply '{"sessions":[]}'
        ;;
      *'"method":"session/new"'*)
        session=fixture-probe
        case "$line" in
          *'"append":'*)
            session=fixture-chat
            case "$line" in *'"mcpServers":[{'*'"name":"miya"'*'"-mcp"'*) ;; *) exit 6 ;; esac
            ;;
        esac
        reply '{"sessionId":"'"$session"'","configOptions":'"$configs"',"models":{"availableModels":'"$legacy"'}}'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"inspect","description":"Inspect"}]}}}\n' "$session"
        ;;
      *'"method":"session/resume"'*)
        case "$line" in *'"sessionId":"fixture-chat"'*'"mcpServers":[{'*'"name":"miya"'*) ;; *) exit 2 ;; esac
        reply '{"configOptions":'"$configs"',"models":{"availableModels":'"$legacy"'}}'
        ;;
      *'"method":"session/set_config_option"'*)
        case "$line" in
          *'"configId":"thought_level"'*'"value":"low"'*)
            reply '{"configOptions":[{"id":"thought_level","currentValue":"low"}]}'
            ;;
          *'"configId":"model"'*'"value":"unavailable-model"'*)
            printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"model unavailable"}}\n' "$id"
            ;;
          *'"configId":"model"'*'"value":"gemini-pro-orchestrator-neon"'*)
            reply '{"configOptions":[{"id":"model","currentValue":"gemini-pro-orchestrator-neon","options":['"$models"']}]}'
            ;;
          *) exit 3 ;;
        esac
        ;;
      *'"method":"session/prompt"'*'"text":"Install desktop'*'"sessionId":"fixture-chat"'*)
        printf '%s\n' "$line" >sent
        reply '{"stopReason":"end_turn"}'
        ;;
      *'"method":"session/prompt"'*'"text":"start steering"'*)
        active=$id
        chunk() { printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"%s"}}}}\n' "$1"; }
        chunk before
        ;;
      *'"method":"session/prompt"'*'"text":"direct"'*'"sessionId":"fixture-chat"'*)
        next=$id
        id=$active
        reply '{"stopReason":"end_turn"}'
        active=$next
        chunk "after direct"
        ;;
      *'"method":"session/prompt"'*'"text":"queued"'*'Attached file: '*note.txt*'"sessionId":"fixture-chat"'*)
        chunk done
        reply '{"stopReason":"end_turn"}'
        id=$active
        reply '{"stopReason":"end_turn"}'
        ;;
      *'"method":"session/prompt"'*'"text":"lose reply"'*)
        id=$active
        reply '{"stopReason":"end_turn"}'
        exit 0
        ;;
      *'"method":"session/prompt"'*'"text":"reject"'*)
        chunk still
        printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"invalid params"}}\n' "$id"
        ;;
      *'"method":"session/prompt"'*'"text":"ask then steer"'*)
        printf '%s\n' '{"jsonrpc":"2.0","id":"ask-skip","method":"elicitation/create","params":{"sessionId":"fixture-chat","mode":"form","message":"The agent has a question.","requestedSchema":{"type":"object","properties":{"q1":{"type":"string","title":"Next step?","oneOf":[{"const":"fix","title":"Fix it"},{"const":"readonly","title":"Read-only"}]}},"required":["q1"]}}}'
        IFS= read -r answer
        case "$answer" in *'"id":"ask-skip"'*'"action":"cancel"'*) ;; *) exit 10 ;; esac
        printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Skipped ok"}}}}'
        reply '{"stopReason":"end_turn"}'
        ;;
      *'"method":"session/prompt"'*'"text":"ask then race steer"'*)
        active=$id
        printf '%s\n' '{"jsonrpc":"2.0","id":"ask-race","method":"elicitation/create","params":{"sessionId":"fixture-chat","mode":"form","message":"The agent has a question.","requestedSchema":{"type":"object","properties":{"q1":{"type":"string","title":"Next step?","oneOf":[{"const":"fix","title":"Fix it"},{"const":"readonly","title":"Read-only"}]}},"required":["q1"]}}}'
        IFS= read -r answer
        case "$answer" in *'"id":"ask-race"'*'"action":"cancel"'*) ;; *) exit 11 ;; esac
        IFS= read -r steer
        steer_id=${steer#*'"id":'}
        steer_id=${steer_id%%,*}
        case "$steer" in
          *'"method":"session/prompt"'*'"text":"race after skip"'*)
            printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"Can'\''t add this prompt to session fixture-chat: the running prompt is waiting for a permission or question answer; answer it or send session/cancel, then send this prompt again"}}\n' "$steer_id"
            ;;
          *) exit 12 ;;
        esac
        printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Skipped ok"}}}}'
        id=$active
        reply '{"stopReason":"end_turn"}'
        ;;
      *'"method":"session/prompt"'*'"text":"follow up while asking"'*|*'"method":"session/prompt"'*'"text":"race after skip"'*)
        printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Follow-up ok"}}}}'
        reply '{"stopReason":"end_turn"}'
        ;;
      *'"method":"session/cancel"'*)
        chunk " running"
        id=$active
        reply '{"stopReason":"cancelled"}'
        ;;
      *'"method":"session/prompt"'*)
        printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"echo"}}}}'
        printf '%s\n' '{"jsonrpc":"2.0","id":"approve","method":"session/request_permission","params":{"sessionId":"fixture-chat","toolCall":{"toolCallId":"tool-1","title":"Read workspace file","kind":"read"},"options":[{"optionId":"once","kind":"allow_once"}]}}'
        IFS= read -r answer
        case "$answer" in
          *'"method":"session/cancel"'*)
            IFS= read -r cancelled
            case "$cancelled" in *'"id":"approve"'*'"outcome":"cancelled"'*) ;; *) exit 7 ;; esac
            reply '{"stopReason":"cancelled"}'
            continue
            ;;
          *'"id":"approve"'*'"optionId":"once"'*) ;;
          *) exit 4 ;;
        esac
        case "$line" in
          *'"text":"hello"'*|*'"text":"again"'*)
            printf '%s\n' '{"jsonrpc":"2.0","id":"ask","method":"elicitation/create","params":{"sessionId":"fixture-chat","mode":"form","message":"Configure validation","requestedSchema":{"type":"object","properties":{"target":{"type":"string","title":"Target","oneOf":[{"const":"local","title":"Local"}]},"tests":{"type":"array","title":"Tests","items":{"anyOf":[{"const":"unit","title":"Unit"},{"const":"ui","title":"UI"}]}}},"required":["target","tests"]}}}'
            IFS= read -r answer
            case "$answer" in *'"id":"ask"'*'"action":"accept"'*'"target":"local"'*'"tests":["unit","ui"]'*) ;; *) exit 9 ;; esac
            ;;
        esac
        printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ACP "}}}}'
        printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-chat","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"OK"}}}}'
        reply '{"stopReason":"end_turn"}'
        ;;
      *'"method":"session/close"'*)
        reply '{}'
        exit 0
        ;;
      *) exit 5 ;;
    esac
done
`
