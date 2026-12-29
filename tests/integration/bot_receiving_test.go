package integration

import (
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/controller"
	dg "miya/internal/delegation"
	"miya/internal/remote"
	"miya/internal/widgets"
	"miya/locales"
)

func TestBotReceivingControlsInPrivateChat(t *testing.T) {
	t.Cleanup(func() {
		locales.SetCurrent("en")
		widgets.ApplyDesktopPalette(false)
	})
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, desktop := testApp(t)
			defer desktop.Close()
			c := app.C.(*controller.Controller)
			c.InitBots(t.TempDir())
			c.Collaboration = controller.NewCollaboration(c, t.TempDir())
			defer func() { c.Collaboration.Stop(); <-c.Collaboration.Done() }()
			b, err := c.CreateBot(bot.CreateInput{Name: "Miya", Agent: model.AgentCodex})
			if err != nil {
				t.Fatal(err)
			}
			project := c.Cwd
			now := time.Now().UnixMilli()
			th := model.Thread{ID: 10, Agent: model.AgentCodex, ProfileID: "codex-default", ServerID: "bot-home", Title: "检查同步结果", HistoryLoaded: true, Loaded: true, Resumed: true, CompletedAtMs: now, Messages: []model.Message{
				{ID: 1, Role: "user", Content: "帮我检查一下桌面和手机的同步情况。", SentAtMs: now - 2000},
				{ID: 2, Role: "assistant", Content: "已交给 Antigravity 检查，报告会保存在这里。", Status: "completed", SentAtMs: now - 500, CompletedAtMs: now},
			}}
			c.Cwd, app.Workspace = b.HomePath, b.HomePath
			c.SetStatus("")
			c.SetReady(true)
			c.SetThreads([]model.Thread{th})
			c.ProjectCache = map[string][]model.Thread{b.HomePath: c.Threads()}
			c.SetActive(th.ID)
			from := c.ThreadRef(th).URL()
			manager := c.Collaboration.Manager
			if err := manager.Pause(from, true); err != nil {
				t.Fatal(err)
			}
			report := "手机与桌面收到了同一份记录。" + strings.Repeat("这是本轮独立检查的详细说明。", 24) + "报告结尾。"
			var prev string
			for i, key := range []string{"first", "second"} {
				task, err := manager.Create(dg.StartInput{From: from, RequestID: key, PreviousTaskID: prev, Agent: "antigravity", Workspace: project, Prompt: "check", Title: "检查双端同步", Target: model.ThreadRef{Source: c.ReferenceSource, Backend: "antigravity", ProfileID: "antigravity-default", SessionID: "worker"}.URL(), Notify: true})
				if err != nil {
					t.Fatal(err)
				}
				var result dg.Result
				if i != 0 {
					result.Text = report
				}
				if err := manager.Observe(dg.Event{TaskID: task.ID, State: dg.Completed, Result: result}); err != nil {
					t.Fatal(err)
				}
				if err := manager.Unwatch(from, task.ID); err != nil {
					t.Fatal(err)
				}
				prev = task.ID
			}
			rev := manager.Revision()
			locales.SetCurrent("zh-Hans")
			app.Appearance = theme
			app.ApplyAppearance()
			desktop.SetDark(theme == "dark")
			desktop.SetLocale("zh-Hans")
			app.Refresh()
			check := func(tt *ui.Tester, device string, read func()) {
				t.Helper()
				tt.Advance(time.Second)
				tt.Frame()
				saveMobileNativeSnapshot(t, tt, "receiving-"+device+"-"+theme)
				if !tt.HasText("自动接收已暂停") || !tt.HasText("继续接收结果") || !tt.HasText("查看结果") || tt.HasText("等你回答") {
					t.Fatalf("missing receiving notice: %v", tt.Texts())
				}
				if err := tt.Click("查看结果"); err != nil {
					t.Fatal(err, tt.Texts())
				}
				if read != nil {
					read()
				}
				tt.Advance(time.Second)
				tt.Frame()
				saveMobileNativeSnapshot(t, tt, "receiving-detail-"+device+"-"+theme)
				if !tt.HasText(report) || !tt.HasText("结果通知已取消") {
					t.Fatalf("missing exact saved body: %v", tt.Texts())
				}
				if w, _, paused := manager.Notification(prev, from); !paused || w.State != dg.NotifyCancelled || manager.Revision() != rev {
					t.Fatal("viewing the report changed the database")
				}
			}
			check(desktop, "desktop", nil)
			m := testMobileApp()
			m.PushDisabled = true
			m.ApplyPhoneState(c.PhoneSnapshot())
			m.OpenThread(th)
			m.ShowThread(th)
			a, z := net.Pipe()
			defer a.Close()
			defer z.Close()
			m.Conn = remote.NewPipeConn(a)
			peer := remote.NewPipeConn(z)
			defer m.InterruptCollaborationRequests()
			// Drive the same phone request/reply path through a private pipe.
			serve := func(want string) {
				t.Helper()
				if err := z.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
					t.Fatal(err)
				}
				for {
					var req remote.Request
					if err := peer.Receive(&req); err != nil {
						t.Fatal(want, err)
					}
					if req.Op != "collaboration" {
						continue
					}
					var call appmodel.CollaborationRequest
					if json.Unmarshal(req.Collaboration, &call) != nil || call.Operation != want || call.From != from {
						t.Fatalf("unexpected phone request %s from %s", call.Operation, call.From)
					}
					app.CollaborationCall(call, func(body json.RawMessage, err error) {
						if err != nil {
							t.Fatal(err)
						}
						ack, _ := json.Marshal(map[string]any{"request_id": req.RequestID, "result": body})
						m.ReceiveCollaboration(ack, "")
					})
					return
				}
			}
			mt := ui.NewTester(m.ViewRoot, 390, 844)
			defer mt.Close()
			mt.SetDark(theme == "dark")
			mt.SetScale(2)
			setSafeInsets(mt, safeInsets{Top: 59, Bottom: 34})
			mt.SetLocale("zh-Hans")
			mt.Advance(200 * time.Millisecond)
			serve("list_tasks")
			check(mt, "phone", func() { serve("read_task") })
		})
	}
}

func TestBotReceivingChoiceDiscardsStalePageAndNeverAutoRetries(t *testing.T) {
	p := (&widgets.CollaborationUI{}).Pane("origin")
	capability := &model.CollaborationStatus{Version: 1, Revision: 5}
	var list, action func(json.RawMessage, error)
	call := func(r appmodel.CollaborationRequest, done func(json.RawMessage, error)) {
		if r.Operation == "list_tasks" {
			list = done
		} else {
			action = done
		}
	}
	p.Refresh(capability, call, false)
	p.Submit("pause", nil, call)
	action(json.RawMessage(`{"paused":true}`), nil)
	list(json.RawMessage(`{"paused":false,"revision":4}`), nil)
	if p.Hidden() || p.Revision == 4 {
		t.Fatal("old response hid the owner's setting")
	}
	p.Submit("resume", nil, call)
	action(nil, errors.New("disconnected"))
	if p.Pending != nil || p.Hidden() {
		t.Fatal("ambiguous setting must be checked, never replayed")
	}
	p.Refresh(capability, call, false)
	list(json.RawMessage(`{"paused":false,"revision":5}`), nil)
	if !p.Hidden() || p.Revision != 5 {
		t.Fatal("fresh reply did not settle the setting")
	}
}

func TestBotReceivingNarrowResumeAndExpiredResult(t *testing.T) {
	locales.SetCurrent("en")
	p := (&widgets.CollaborationUI{}).Pane("original")
	capability := &model.CollaborationStatus{Version: 1, Operations: []string{"pause", "resume", "read_task"}}
	page := widgets.CollaborationListView{Paused: true}
	var choices []string
	var reads int
	task := widgets.CollaborationTaskView{From: p.From, ID: "expired", Title: "Long-running review", Agent: "antigravity", State: dg.Completed, Availability: dg.ResultAvailable, Notification: string(dg.NotifyExpired), ResultSummary: "Saved report"}
	view := widgets.CollaborationPanelView{Palette: widgets.TaskPalette{Surface: widgets.Panel, Border: widgets.Line, Ink: widgets.Ink, Muted: widgets.Muted}, Capability: capability, From: p.From, Connected: true, BotChat: true}
	view.Call = func(r appmodel.CollaborationRequest, done func(json.RawMessage, error)) {
		switch r.Operation {
		case "list_tasks":
			done(widgets.CollaborationArgsJSON(page), nil)
		case "pause", "resume":
			choices = append(choices, r.Operation)
			page.Paused = r.Operation == "pause"
			page.Revision++
			capability.Revision = page.Revision
			done(widgets.CollaborationArgsJSON(map[string]bool{"paused": page.Paused}), nil)
		case "read_task":
			reads++
			if !strings.Contains(string(r.Arguments), task.ID) {
				t.Fatal("read the wrong attempt")
			}
			detail := task
			detail.Result = dg.Result{Availability: dg.ResultAvailable, Text: "Exact saved report"}
			done(widgets.CollaborationArgsJSON(detail), nil)
		default:
			t.Fatalf("viewing or resuming initiated unexpected operation %s", r.Operation)
		}
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Justify(s.End)).Children(func() { p.Draw(view) })
	}, 320, 720)
	defer tt.Close()
	tt.SetPreferences(ui.Preferences{TextScale: 1.6})
	tt.Advance(time.Second)
	click := func(label string) {
		t.Helper()
		rect, ok := tt.Find(label)
		if !ok || rect.X < 0 || rect.X+rect.W > 320 || rect.Y < 0 || rect.Y+rect.H > 720 {
			t.Fatalf("unreachable %s %v, %v", label, rect, tt.Texts())
		}
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
	}
	if !tt.HasText("Auto-receive paused") {
		t.Fatal("paused chat with no pending tasks lost resume control")
	}
	saveMobileNativeSnapshot(t, tt, "receiving-compact-empty")
	click("Resume receiving results")
	if !p.Hidden() || len(choices) != 1 || choices[0] != "resume" {
		t.Fatal("explicit resume did not settle")
	}
	page.Revision++
	page.Tasks = []widgets.CollaborationTaskView{task}
	capability.Revision = page.Revision
	p.Refresh(capability, view.Call, false)
	tt.Advance(time.Second)
	saveMobileNativeSnapshot(t, tt, "receiving-compact-expired")
	click("View result")
	if reads != 1 || !tt.HasText("Exact saved report") || !tt.HasText("Result notification expired") {
		t.Fatal(tt.Texts(), reads)
	}
	click("Pause receiving results")
	if len(choices) != 2 || choices[1] != "pause" || !page.Paused {
		t.Fatal("explicit pause unavailable")
	}
}
