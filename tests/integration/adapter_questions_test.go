//go:build !windows

package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	codex "miya/internal/agent/codex/native"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/interaction"
	"miya/internal/openui"
	"miya/internal/remote"
	"miya/internal/widgets"
)

func TestCodexDecisionPromptOnStartAndResume(t *testing.T) {
	c, d, log := codexResumeFixture(t)
	id := c.Submit(model.SendRequest{Agent: catalog.Codex, Text: "hello"})
	if id == 0 {
		t.Fatal(c.LastSubmitError)
	}
	waitCodexResume(t, c, d, func() bool { return !c.ThreadWithID(id).Busy })
	sendCodexPhoneMessage(t, c, d, "after restart")
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var started, resumed bool
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var req struct {
			Method string
			Params struct{ DeveloperInstructions string }
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatal(err)
		}
		switch req.Method {
		case "thread/start":
			started = true
		case "thread/resume":
			resumed = true
		default:
			continue
		}
		prompt := req.Params.DeveloperInstructions
		for _, want := range []string{openui.PromptHint, "request_user_input_async", "separate option", "without a follow-up question"} {
			if strings.Count(prompt, want) != 1 {
				t.Errorf("%s: expected one copy of %q in %q", req.Method, want, prompt)
			}
		}
	}
	if !started || !resumed {
		t.Fatalf("missing thread setup: start=%t resume=%t", started, resumed)
	}
}

func TestCodexAsyncQuestion(t *testing.T) {
	c, d := queueController(t)
	c.SetThreads([]model.Thread{{ID: 1, Agent: catalog.Codex, ServerID: "t1", Resumed: true, HistoryLoaded: true}})
	bin := filepath.Join(c.Cwd, "codex")
	if err := os.WriteFile(bin, []byte(`#!/bin/sh
while IFS= read -r line; do
  id=${line#*'"id":"'}
  id=${id%%'"'*}
  case "$line" in
    *'"method":"initialized"'*) continue ;;
    *'"method":"turn/steer"'*) printf '%s' "$line" > steer.json ;;
  esac
  printf '{"id":"%s","result":{}}\n' "$id"
done
`), 0700); err != nil {
		t.Fatal(err)
	}
	var err error
	c.Client, err = codex.Start(c.Ctx, bin, c.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Client.Close()
	c.Handle(event("turn/started", `{"threadId":"t1","turn":{"id":"turn1"}}`))
	params := `{"threadId":"t1","turnId":"turn1","item":{"id":"ask1","type":"agentMessage","delivery":"async","text":"Publish?\n- Yes\n- No","questions":[{"title":"Publish?","options":["Yes","No"]}]}}`
	c.Handle(event("item/started", params))
	c.Handle(event("item/completed", params))
	c.Handle(event("item/completed", params))
	if len(c.Approvals()) != 1 || c.ThreadAwaitsUser(c.ThreadWithID(1)) {
		t.Fatalf("expected one nonblocking question: %+v", c.Approvals())
	}
	a := c.Approvals()[0]
	if !a.Async || len(a.Questions) != 1 || !a.Questions[0].HasOption("No") {
		t.Fatal(a)
	}
	r := remote.Request{Approval: a.ID, Response: &interaction.Response{Action: interaction.Submit, Answers: map[string]string{"1": "No"}}}
	if err := c.PhoneApprovalResponse(r); err != nil {
		t.Fatal(err)
	}
	waitCodexResume(t, c, d, func() bool { data, _ := os.ReadFile(filepath.Join(c.Cwd, "steer.json")); return json.Valid(data) })
	data, err := os.ReadFile(filepath.Join(c.Cwd, "steer.json"))
	var call struct {
		Method string
		Params struct {
			ThreadID, ExpectedTurnID string
			Input                    []struct{ Text string }
		}
	}
	if err != nil || json.Unmarshal(data, &call) != nil || call.Method != "turn/steer" || call.Params.ExpectedTurnID != "turn1" || call.Params.ThreadID != "t1" || len(call.Params.Input) != 1 || call.Params.Input[0].Text != "No" {
		t.Fatalf("incorrect steer: %s %v", data, err)
	}
	th := c.ThreadWithID(1)
	if len(th.Queue) != 0 || len(c.Approvals()) != 0 || !th.Busy {
		t.Fatalf("answer not delivered: %+v %+v", th.Queue, c.Approvals())
	}
	c.Handle(event("item/completed", params))
	if err := c.PhoneApprovalResponse(r); err == nil || len(c.Approvals()) != 0 {
		t.Fatal("replayed answer")
	}
}

func TestPiDialogRPC(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c, d := queueController(t)
	c.Ctx, c.Cancel = context.WithCancel(context.Background())
	t.Cleanup(c.Cancel)
	c.Pi.Binary = filepath.Join(t.TempDir(), "pi")
	if err := os.WriteFile(c.Pi.Binary, []byte(fakePiDialogs), 0700); err != nil {
		t.Fatal(err)
	}
	c.SetThreads(nil)
	id := c.Submit(model.SendRequest{Agent: catalog.Pi, Text: "test"})
	if id == 0 {
		t.Fatal(c.LastSubmitError)
	}
	for _, method := range []string{"select", "confirm", "input", "editor"} {
		waitCodexResume(t, c, d, func() bool { return len(c.Approvals()) > 0 || !c.ThreadWithID(id).Busy })
		if len(c.Approvals()) != 1 {
			t.Fatalf("%s dialog missing: %+v", method, c.ThreadWithID(id).Messages)
		}
		a := c.Approvals()[0]
		q := a.Questions[0]
		if a.Owner() != catalog.Pi || a.ThreadID != "pi-dialogs" || q.ID != method {
			t.Fatalf("bad dialog %+v", a)
		}
		draft := interaction.NewQuestionDraft(a.Questions)
		switch method {
		case "select":
			if !q.OptionsOnly || !q.HasOption("Local") {
				t.Fatal(q)
			}
			draft.Choose(q, "Local")
		case "confirm":
			if q.Question != "Proceed?" {
				t.Fatal(q)
			}
			draft.Choose(q, q.Options[1].Label)
		case "input":
			draft.Text[q.ID] = "hello"
		case "editor":
			if !q.Multiline || draft.Text[q.ID] != "one\ntwo" {
				t.Fatal(q)
			}
		}
		answer := draft.Response(a.Questions)
		if err := c.PhoneApprovalResponse(remote.Request{Approval: a.ID, Response: &answer}); err != nil {
			t.Fatal(err)
		}
	}
	// Pi doesn't send a close event when a dialog times out. A second
	// dialog on the same run must stay open until we answer it.
	waitCodexResume(t, c, d, func() bool {
		return len(c.Approvals()) == 2 || !c.ThreadWithID(id).Busy
	})
	if len(c.Approvals()) != 2 || c.Approvals()[0].ItemID != "timed" {
		t.Fatal(c.Approvals())
	}
	expired, next := c.Approvals()[0], c.Approvals()[1]
	waitCodexResume(t, c, d, func() bool { return len(c.Approvals()) < 2 })
	skip := &interaction.Response{Action: interaction.Skip}
	if err := c.PhoneApprovalResponse(remote.Request{Approval: expired.ID, Response: skip}); err == nil {
		t.Fatal("timed-out dialog still accepted a response")
	}
	if err := c.PhoneApprovalResponse(remote.Request{Approval: next.ID, Response: skip}); err != nil {
		t.Fatal(err)
	}
	waitCodexResume(t, c, d, func() bool { return !c.ThreadWithID(id).Busy })
	if len(c.Approvals()) != 0 || c.ThreadWithID(id).Status != "" {
		t.Fatal(c.Approvals(), c.ThreadWithID(id).Status)
	}
}

const fakePiDialogs = `#!/bin/sh
while IFS= read -r line; do
  id=${line#*'"id":"'}
  id=${id%%'"'*}
  case "$line" in
    *'"type":"get_state"'*) printf '{"type":"response","command":"get_state","id":"%s","success":true,"data":{"sessionId":"pi-dialogs"}}\n' "$id" ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","command":"prompt","id":"%s","success":true}\n' "$id"
      echo '{"type":"agent_start"}'
      echo '{"type":"extension_ui_request","method":"select","title":"Pick","options":["Local","Remote"],"id":"a"}'
      IFS= read -r r
      case "$r" in *'"id":"a"'*'"value":"Local"'*) ;; *) exit 2 ;; esac
      echo '{"type":"extension_ui_request","method":"confirm","title":"Ready","message":"Proceed?","id":"b"}'
      IFS= read -r r
      case "$r" in *'"confirmed":false'*'"id":"b"'*) ;; *) exit 3 ;; esac
      echo '{"type":"extension_ui_request","method":"input","title":"Note","id":"c"}'
      IFS= read -r r
      case "$r" in *'"id":"c"'*'"value":"hello"'*) ;; *) exit 4 ;; esac
      printf '%s\n' '{"type":"extension_ui_request","method":"editor","title":"Draft","prefill":"one\ntwo","id":"d"}'
      IFS= read -r r
      case "$r" in *'"id":"d"'*'"value":"one\ntwo"'*) ;; *) exit 5 ;; esac
      echo '{"type":"extension_ui_request","method":"input","title":"Temporary","id":"timed","timeout":100}'
      echo '{"type":"extension_ui_request","method":"input","title":"Keep","id":"next"}'
      IFS= read -r r
      case "$r" in *'"cancelled":true'*'"id":"next"'*) ;; *) exit 6 ;; esac
      echo '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"stop"}]}' ;;
  esac
done
`

func TestMultiChoiceQuestions(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, desktop := testApp(t)
			app.Appearance = theme
			app.Refresh()

			c := app.C.(*controller.Controller)
			th := model.Thread{ID: 1, Agent: catalog.Claude, ServerID: "s1", Title: "Release", HistoryLoaded: true, Busy: true}
			c.SetThreads([]model.Thread{th})
			c.SetActive(1)
			var f claude.Frame
			if err := json.Unmarshal([]byte(`{"type":"control_request","request_id":"q1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"Which checks should run?","header":"Validation","multiSelect":true,"options":[{"label":"Unit tests","description":"Check individual functions"},{"label":"Integration tests","description":"Check the full workflow"}]}]}}}`), &f); err != nil {
				t.Fatal(err)
			}
			c.HandleClaude(1, f)
			a := c.Approvals()[0]
			if !a.Questions[0].MultiSelect {
				t.Fatal("lost multiSelect")
			}
			check := func(tt *ui.Tester, name string) {
				t.Helper()
				tt.Frame()
				for _, label := range []string{"Unit tests", "Integration tests", "Unit tests"} {
					if err := tt.Click(label); err != nil {
						t.Fatal(err)
					}
				}
				if b, ok := tt.AccessNamed("Submit answer"); !ok || b.Disabled {
					t.Fatal("toggle dropped the other answer")
				}
				if err := tt.Click("Unit tests"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(time.Second)
				saveMobileNativeSnapshot(t, tt, name+theme)
			}
			check(desktop, "desktop-questions-")
			// The two clients usually run in different processes. The phone
			// installs its own shared widget colors for its lifetime.
			canvas, side, panel, ink, muted, line := widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line
			hover, chosen, bubble, danger := widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger
			t.Cleanup(func() {
				widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line = canvas, side, panel, ink, muted, line
				widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger = hover, chosen, bubble, danger
			})
			m := testMobileApp()
			m.State.Approvals = []interaction.Request{a}
			m.OpenThread(th)
			m.ShowThread(th)
			phone := ui.NewTester(m.ViewRoot, 390, 844)
			setSafeInsets(phone, safeInsets{Top: 59, Bottom: 34})
			phone.SetDark(theme == "dark")
			if err := phone.Click("Enter your answer"); err != nil {
				t.Fatal(err)
			}
			check(phone, "mobile-questions-")
		})
	}
}

func TestClaudeMultiSelectReply(t *testing.T) {
	c, d := queueController(t)
	c.SetThreads(nil)
	c.ClaudeBinary = filepath.Join(c.Cwd, "claude")
	if err := os.WriteFile(c.ClaudeBinary, []byte(`#!/bin/sh
read -r init
echo '{"type":"control_response","response":{"subtype":"success","request_id":"initialize"}}'
read -r first
echo '{"type":"control_request","request_id":"q1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","tool_use_id":"tool-1","input":{"questions":[{"question":"Tests?","multiSelect":true,"options":[{"label":"Unit"},{"label":"UI"}]}]}}}'
read -r line
printf '%s' "$line" > reply.json
echo '{"type":"result","subtype":"success","is_error":false}'
`), 0700); err != nil {
		t.Fatal(err)
	}
	c.Submit(model.SendRequest{Agent: catalog.Claude, Text: "check"})
	waitCodexResume(t, c, d, func() bool { return len(c.Approvals()) > 0 })
	a := c.Approvals()[0]
	draft := interaction.NewQuestionDraft(a.Questions)
	for _, v := range []string{"Unit", "UI"} {
		draft.Choose(a.Questions[0], v)
	}
	draft.Text["Tests?"] = "Custom"
	r := draft.Response(a.Questions)
	if err := c.PhoneApprovalResponse(remote.Request{Approval: a.ID, Response: &r}); err != nil {
		t.Fatal(err)
	}
	waitCodexResume(t, c, d, func() bool { data, _ := os.ReadFile(filepath.Join(c.Cwd, "reply.json")); return json.Valid(data) })
	data, _ := os.ReadFile(filepath.Join(c.Cwd, "reply.json"))
	var reply struct {
		Response struct {
			Response struct {
				UpdatedInput struct{ Answers map[string]string }
			}
		}
	}
	if err := json.Unmarshal(data, &reply); err != nil || reply.Response.Response.UpdatedInput.Answers["Tests?"] != "Unit, UI, Custom" {
		t.Fatalf("wrong reply: %s", data)
	}
}

func TestAsyncQuestionExpiresOnInterrupt(t *testing.T) {
	c := testController()
	c.Handle(event("turn/started", `{"threadId":"t1","turn":{"id":"t"}}`))
	c.Handle(event("item/completed", `{"threadId":"t1","turnId":"t","item":{"id":"regular","type":"agentMessage","text":"Choose one:\n- A\n- B"}}`))
	if len(c.Approvals()) != 0 {
		t.Fatal("invented a question from plain text")
	}
	c.Handle(event("item/completed", `{"threadId":"t1","turnId":"t","item":{"id":"q","type":"agentMessage","delivery":"async","questions":[{"title":"Choose one","options":["A","B"]}]}}`))
	if len(c.Approvals()) != 1 {
		t.Fatal("missing async question")
	}
	c.Handle(event("turn/completed", `{"threadId":"t1","turn":{"id":"t","status":"interrupted"}}`))
	if len(c.Approvals()) != 0 {
		t.Fatal("stale question after interrupt")
	}
}

func TestAntigravityAskQuestionMergesOtherField(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	t.Setenv("MIYA_TEST_AGY_NEON", "0")
	tools := t.TempDir()
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(tools, "agy"), []byte(`#!/bin/sh
[ "$1" = acp ] || exit 1
while IFS= read -r line; do
  id=${line#*'"id":'}
  id=${id%%,*}
  id=${id%%'}'*}
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentInfo":{"version":"1.5.30"},"agentCapabilities":{"sessionCapabilities":{"list":{},"resume":{},"close":{}}}}}\n' "$id"
      ;;
    *'"method":"session/list"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessions":[]}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ag-q1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '%s\n' '{"jsonrpc":"2.0","id":"elicit-1","method":"elicitation/create","params":{"sessionId":"ag-q1","toolCallId":"tc-1","mode":"form","message":"Please answer","requestedSchema":{"type":"object","properties":{"q1":{"type":"string","title":"文件引用的呈现形式选哪种?","oneOf":[{"const":"card","title":"独立段落渲染为文件卡片"},{"const":"chip","title":"轻量行内胶囊"}]},"q1_other":{"type":"string","title":"Other","description":"Optional free-form answer to: 文件引用的呈现形式选哪种?"},"q2":{"type":"string","title":"桌面端点击这类文件产物时的打开方式?","oneOf":[{"const":"ext","title":"二进制产物用系统默认应用打开"},{"const":"panel","title":"保持现有行为"}]},"q2_other":{"type":"string","title":"Other","description":"Optional free-form answer to: 桌面端点击这类文件产物时的打开方式?"}}}}}'
      IFS= read -r reply
      printf '%s' "$reply" > elicit_reply.json
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
    *'"method":"session/close"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      exit 0
      ;;
    *)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
  esac
done
`), 0700); err != nil {
		t.Fatal(err)
	}
	c := serverController(t.TempDir(), "")
	c.Ctx, c.Cancel = context.WithCancel(context.Background())
	t.Cleanup(c.Cancel)
	d := &testDispatch{}
	c.Run = d.push
	c.SetAgentEnabled(catalog.Antigravity, true)
	c.SetThreads(nil)
	id := c.Submit(model.SendRequest{Agent: catalog.Antigravity, Text: "render check"})
	if id == 0 {
		t.Fatal(c.LastSubmitError)
	}
	waitCodexResume(t, c, d, func() bool { return len(c.Approvals()) > 0 || !c.ThreadWithID(id).Busy })
	if len(c.Approvals()) != 1 {
		t.Fatalf("expected 1 approval, got %+v", c.Approvals())
	}
	a := c.Approvals()[0]
	if len(a.Questions) != 2 {
		t.Fatalf("expected 2 merged questions, got %d: %+v", len(a.Questions), a.Questions)
	}

	// Verify mobile UI renders 2 questions (no "Optional free-form answer to:") with inline write-in inputs.
	canvas, side, panel, ink, muted, line := widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line
	hover, chosen, bubble, danger := widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger
	t.Cleanup(func() {
		widgets.Canvas, widgets.Side, widgets.Panel, widgets.Ink, widgets.Muted, widgets.Line = canvas, side, panel, ink, muted, line
		widgets.Hover, widgets.Chosen, widgets.Bubble, widgets.Danger = hover, chosen, bubble, danger
	})
	m := testMobileApp()
	th := c.ThreadWithID(id)
	m.State.Approvals = []interaction.Request{a}
	m.OpenThread(th)
	m.ShowThread(th)
	phone := ui.NewTester(m.ViewRoot, 390, 844)
	setSafeInsets(phone, safeInsets{Top: 59, Bottom: 34})
	phone.SetDark(true)
	if err := phone.Click("Enter your answer"); err != nil {
		t.Fatal(err)
	}
	phone.Frame()
	if phone.HasText("Optional free-form answer to:") {
		t.Fatalf("merged Other field leaked as a separate question: %q", phone.Texts())
	}
	if !phone.HasText("Question 1 of 2") || !phone.HasText("Question 2 of 2") {
		t.Fatalf("expected 2 questions on mobile, got %q", phone.Texts())
	}
	saveMobileNativeSnapshot(t, phone, "antigravity-questions-mobile-dark")

	// Submit predefined option for q1 + custom write-in for q2 and verify wire payload.
	draft := interaction.NewQuestionDraft(a.Questions)
	draft.Choose(a.Questions[0], "独立段落渲染为文件卡片")
	draft.Text[a.Questions[1].ID] = "PDF 用预览打开，其余用面板"
	resp := draft.Response(a.Questions)
	if err := c.PhoneApprovalResponse(remote.Request{Approval: a.ID, Response: &resp}); err != nil {
		t.Fatal(err)
	}
	waitCodexResume(t, c, d, func() bool {
		data, _ := os.ReadFile(filepath.Join(c.Cwd, "elicit_reply.json"))
		return json.Valid(data)
	})
	data, err := os.ReadFile(filepath.Join(c.Cwd, "elicit_reply.json"))
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Result struct {
			Action  string            `json:"action"`
			Content map[string]string `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if wire.Result.Action != "accept" || wire.Result.Content["q1"] != "card" || wire.Result.Content["q2_other"] != "PDF 用预览打开，其余用面板" || wire.Result.Content["q1_other"] != "" || wire.Result.Content["q2"] != "" {
		t.Fatalf("unexpected elicitation reply payload: %s", data)
	}
}
