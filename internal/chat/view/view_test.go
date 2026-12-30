package view

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/interaction"
)

func TestStreamingReplyRetainsMarkdownSelection(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width float32
		im    bool
	}{{"desktop", 744, false}, {"phone", 390, false}, {"desktop-im", 744, true}, {"phone-im", 390, true}} {
		t.Run(tc.name, func(t *testing.T) {
			const first = "Opening paragraph."
			thread := model.Thread{ID: 1, TurnID: "turn", Busy: true, HistoryLoaded: true, Messages: []model.Message{
				{ID: 1, Role: "user", Content: "Explain the result"},
				{ID: 2, TurnID: "turn", ItemID: "reply", Role: "assistant", Content: first + "\n\nThe reply"},
			}}
			host := newSnapshotHost(thread)
			v := NewConversationView(host)
			v.Mobile = tc.width == 390
			if tc.im {
				v.IMName = func() string { return "Scout" }
			}
			v.Md.Reveal = &markdown.Reveal{Unit: markdown.AtOnce}
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { v.MessageList(host.ViewThread) })
			}, tc.width, 600)
			defer tt.Close()
			tt.Frame()
			if tt.HasText("Scout") != tc.im {
				t.Fatal("wrong sender", tt.Texts())
			}
			opening, ok := tt.Find(first)
			if !ok {
				t.Fatal("missing the opening paragraph")
			}
			tt.ClickAt(ui.Point{X: opening.X + 3, Y: opening.Y + opening.H/2})
			tt.Key(ui.Cmd, ui.KeyA)
			checkSelection := func() {
				t.Helper()
				tt.SetClipboard("selection was lost")
				tt.Key(ui.Cmd, ui.KeyC)
				if got := tt.Clipboard(); !strings.HasPrefix(got, first) {
					t.Fatalf("could not copy the selected Markdown: %q", got)
				}
			}
			checkSelection()
			for _, tail := range []string{"The reply grows", "The reply grows **in place**."} {
				thread.Messages = slices.Clone(thread.Messages)
				thread.Messages[1].Presentation = &model.MessagePresentation{Content: first + "\n\n" + tail}
				host.set(thread)
				tt.Frame()
				if !tt.HasText("The reply grows") {
					t.Fatalf("new text did not appear: %q", tt.Texts())
				}
				checkSelection()
			}
			thread.Messages = append(slices.Clone(thread.Messages),
				model.Message{ID: 3, TurnID: "turn", Role: "tool", Kind: "commandExecution", Status: "completed", Item: &model.Activity{Command: "go test"}},
				model.Message{ID: 4, TurnID: "turn", Role: "assistant", Content: "Tests passed."},
			)
			host.set(thread)
			tt.Frame()
			if !tt.HasText("Tests passed.") || !tt.HasText("in place") {
				t.Fatalf("new activity did not keep both replies: %q", tt.Texts())
			}
			checkSelection()
			thread.Messages = slices.Clone(thread.Messages)
			thread.Messages[1].ID, thread.Messages[1].Status = 10, "completed"
			thread.Busy = false
			host.set(thread)
			tt.Frame()
			if !tt.HasText("in place") {
				t.Fatalf("finished Markdown is missing: %q", tt.Texts())
			}
			checkSelection()
		})
	}
}

type snapshotHost struct {
	thread model.Thread
	sig    *ui.Signal[model.Thread]
	rev    *ui.Signal[int]
}

func newSnapshotHost(t model.Thread) *snapshotHost {
	return &snapshotHost{
		thread: t,
		sig:    ui.NewSignalFunc(t, nil),
		rev:    ui.NewSignal(0),
	}
}

func (h *snapshotHost) set(t model.Thread) {
	h.thread = t
	if h.sig != nil {
		h.sig.Set(t)
	}
	if h.rev != nil {
		h.rev.Update(func(v int) int { return v + 1 })
	}
}

func (h *snapshotHost) bump() {
	h.set(h.thread)
}

func (h *snapshotHost) ViewThread() model.Thread {
	if h.sig != nil {
		return h.sig.Get()
	}
	return h.thread
}

func (h *snapshotHost) ViewRevision() int {
	if h.rev != nil {
		return h.rev.Get()
	}
	return 0
}

func (*snapshotHost) ViewApprovals() []interaction.Request { return nil }
func (h *snapshotHost) ViewSelectThread(t model.Thread)    { h.set(t) }

func TestMobileUserGroupPreservesTimestampWithoutDesktopHost(t *testing.T) {
	m := model.Message{ID: 1, Role: "user", Content: "A phone message"}
	g := msgfmt.MessageGroup{ID: 1, User: true, Messages: []model.Message{m}, ShowTimestamp: true, Timestamp: time.Now().UnixMilli()}
	v := NewConversationView(newSnapshotHost(model.Thread{ID: 1}))
	v.Mobile = true
	tt := ui.NewTester(func() { v.GroupView(g) }, 390, 400)
	if !tt.HasText(m.Content) || !tt.HasText(msgfmt.FormatMessageTimestamp(g.Timestamp)) {
		t.Fatalf("phone user group lost its message or timestamp: %v", tt.Texts())
	}
	if _, ok := tt.Find("Edit message"); ok {
		t.Fatal("a phone snapshot offered desktop editing")
	}
}

func TestActivityRunsOnlyExpandManually(t *testing.T) {
	for _, mobile := range []bool{false, true} {
		name, width := "desktop", float32(744)
		if mobile {
			name, width = "phone", 390
		}
		t.Run(name, func(t *testing.T) {
			host := newSnapshotHost(model.Thread{ID: 1, Busy: true, TurnID: "live", Messages: []model.Message{
				{ID: 1, Role: "user", Content: "current"},
				{ID: 2, Role: "tool", TurnID: "live", Kind: "commandExecution", Status: "completed", Item: &model.Activity{Command: "first"}},
				{ID: 3, Role: "tool", TurnID: "live", Kind: "commandExecution", Status: "inProgress", Item: &model.Activity{Command: "second"}},
			}})
			v := ui.NewSignal(NewConversationView(host))
			v.Peek().Mobile = mobile
			tt := ui.NewTester(func() {
				ui.Dynamic(func() {
					cur := v.Get()
					th := host.ViewThread()
					for _, g := range msgfmt.ThreadMessageGroups(th, msgfmt.GroupMessages(th.Messages)) {
						g := g
						ui.Column().Key(msgfmt.MessageViewKey(g.Messages[0])).Children(func() {
							cur.GroupView(g)
						})
					}
				})
			}, width, 600)
			assertExpanded := func(want bool) {
				t.Helper()
				if tt.HasText("Ran first") != want {
					t.Fatalf("completed history visible = %v, want %v: %v", !want, want, tt.Texts())
				}
			}
			// Collapsed running run hides completed history while surfacing the live active step.
			assertExpanded(false)
			if !tt.HasText("Running second") {
				t.Fatalf("summary did not surface active step: %v", tt.Texts())
			}
			if err := tt.Click("Running second"); err != nil {
				t.Fatal(err)
			}
			assertExpanded(true)
			// Completion and incoming body text must preserve a manual expansion.
			host.thread.Messages[2].Status = "completed"
			host.thread.Messages = append(host.thread.Messages, model.Message{ID: 4, Role: "assistant", TurnID: "live", Content: "Result"})
			host.bump()
			tt.Frame()
			assertExpanded(true)
			host.thread.Busy = false
			host.bump()
			tt.Frame()
			assertExpanded(true)
			if err := tt.Click("Ran 2 commands"); err != nil {
				t.Fatal(err)
			}
			assertExpanded(false)
			if tt.HasText("Ran second") {
				t.Fatalf("completed step remained visible after collapse: %v", tt.Texts())
			}
			// Running again, including pending sub-agents, never opens a closed batch.
			host.thread.Busy = true
			host.thread.Messages[2].Agents = []model.SubAgent{{ID: "agent", Status: "running"}}
			host.bump()
			tt.Frame()
			assertExpanded(false)
			if err := tt.Click("Ran 2 commands · 1 Running"); err != nil {
				t.Fatal(err)
			}
			assertExpanded(true)
			if err := tt.Click("Ran 2 commands · 1 Running"); err != nil {
				t.Fatal(err)
			}
			assertExpanded(false)
			// Reopened history starts collapsed as well.
			fresh := NewConversationView(host)
			fresh.Mobile = mobile
			v.Set(fresh)
			tt.Frame()
			assertExpanded(false)
		})
	}
}

func TestActivitySummaryFitsNarrowConversation(t *testing.T) {
	var changes, exploration model.Activity
	if err := json.Unmarshal([]byte(`{"changes":[{"path":"a.go","diff":"+one\n+two\n+three\n+four\n+five\n+six\n+seven\n+eight"},{"path":"b.go","diff":"-old"}]}`), &changes); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"commandActions":[{"type":"read","path":"a.go"},{"type":"read","path":"b.go"},{"type":"search","query":"TODO"}]}`), &exploration); err != nil {
		t.Fatal(err)
	}
	host := newSnapshotHost(model.Thread{ID: 1})
	v := NewConversationView(host)
	v.Mobile = true
	messages := []model.Message{
		{ID: 1, Role: "assistant", Content: "Checking the files."},
		{ID: 2, Role: "tool", Kind: "fileChange", Status: "completed", Item: &changes},
		{ID: 3, Role: "tool", Kind: "commandExecution", Status: "completed", Item: &exploration},
		{ID: 4, Role: "tool", Kind: "claudeTool", Status: "completed", Content: "Read\n{\"file_path\":\"a.go\"}"},
		{ID: 5, Role: "tool", Kind: "claudeTool", Status: "completed", Content: "Bash\n{\"command\":\"go test\"}"},
		{ID: 6, Role: "assistant", Content: "Tests passed."},
		{ID: 7, Role: "tool", Kind: "diff", Content: "+turn-wide\n+stats"},
	}
	const width = 250
	tt := ui.NewTester(func() { v.GroupView(msgfmt.GroupMessages(messages)[0]) }, width, 400)
	const label = "Edited 2 files · Read 2 files · 1 search · Ran 1 command"
	header, ok := tt.Find(label)
	if !ok || header.H < 44 || header.W > width {
		t.Fatalf("summary does not fit the phone: %v, texts: %v", header, tt.Texts())
	}
	for _, stat := range []string{"+8", "−1"} {
		r, ok := tt.Find(stat)
		if !ok || r.X < 0 || r.X+r.W > width || r.Y < header.Y || r.Y+r.H > header.Y+header.H {
			t.Fatalf("%s outside summary: %v, header: %v", stat, r, header)
		}
	}
	before, _ := tt.Find("Checking the files.")
	after, _ := tt.Find("Tests passed.")
	if before.Y+before.H > header.Y || header.Y+header.H > after.Y || tt.HasText("Ran go test") {
		t.Fatalf("collapsed summary did not stay between replies: %v", tt.Texts())
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Ran go test") {
		t.Fatalf("tool detail did not expand: %v", tt.Texts())
	}
}

func TestActivitySpacingNextToAssistantText(t *testing.T) {
	var edits model.Activity
	if err := json.Unmarshal([]byte(`{"changes":[{"path":"a.go","diff":"+new"},{"path":"b.go","diff":"-old"}]}`), &edits); err != nil {
		t.Fatal(err)
	}
	messages := []model.Message{
		{ID: 1, Role: "assistant", Content: "Checking the files.", StartedAtMs: 1000, CompletedAtMs: 4000},
		{ID: 2, Role: "tool", Kind: "commandExecution", Status: "completed", Item: &model.Activity{Command: "go test"}},
		{ID: 3, Role: "tool", Kind: "commandExecution", Status: "completed", Item: &model.Activity{Command: "git status"}},
		{ID: 4, Role: "assistant", Content: "Tests passed."},
		{ID: 5, Role: "assistant", Content: "The changes are ready."},
		{ID: 6, Role: "tool", Kind: "fileChange", Status: "completed", Item: &edits},
		{ID: 7, Role: "tool", Kind: "fileChange", Status: "completed", Item: &edits},
	}
	group := msgfmt.GroupMessages(messages)[0]
	for _, device := range []struct {
		name   string
		width  float32
		mobile bool
	}{
		{name: "desktop", width: 744},
		{name: "phone", width: 390, mobile: true},
	} {
		t.Run(device.name, func(t *testing.T) {
			v := NewConversationView(newSnapshotHost(model.Thread{}))
			v.Mobile = device.mobile
			tt := ui.NewTester(func() { v.GroupView(group) }, device.width, 400)
			bounds := func(label string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing %q", label)
				}
				return r
			}
			before := bounds("Checking the files.")
			header := bounds("Ran 2 commands")
			after := bounds("Tests passed.")
			next := bounds("The changes are ready.")
			edited := bounds("Edited 2 files")
			files := bounds("2 files changed")
			elapsed := bounds("Worked for 3s")
			activityGap := header.Y - (before.Y + before.H)
			for _, gap := range []float32{
				after.Y - (header.Y + header.H),
				edited.Y - (next.Y + next.H),
				files.Y - (edited.Y + edited.H),
				elapsed.Y + elapsed.H/2 - (files.Y + 1.5*files.H),
			} {
				if gap < activityGap-1 || gap > activityGap+1 {
					t.Errorf("summary spacing = %g, want %g (spacing around command activity)", gap, activityGap)
				}
			}
			if activityGap < 0 || activityGap > 6 {
				t.Errorf("gap between command summary and text = %g, want 0–6", activityGap)
			}
			if gap := next.Y - (after.Y + after.H); gap < 10 {
				t.Errorf("gap between text blocks = %g, want at least 10", gap)
			}
			if device.mobile && min(header.H, edited.H, files.H) < 44 {
				t.Errorf("phone summary touch targets are %g, %g, %g high, want at least 44", header.H, edited.H, files.H)
			}
		})
	}
}

func TestAntigravityActivityHistoryExpands(t *testing.T) {
	for _, activity := range []struct {
		kind, title, icon string
	}{
		{kind: "tool", title: "Ran tests", icon: "terminal"},
		{kind: "reasoning", title: "Thought", icon: "lightbulb"},
		{kind: "tool", title: "Checked status"},
		{kind: "plan", title: "Plan"},
	} {
		t.Run(activity.title, func(t *testing.T) {
			const details = "Activity details"
			messages := []model.Message{
				{ID: 1, Role: "activity", Kind: activity.kind, Status: "completed", Content: details,
					Presentation: &model.MessagePresentation{Title: activity.title, Icon: activity.icon, Content: details, Format: "text"}},
				{ID: 2, Role: "activity", Kind: "tool", Status: "completed",
					Presentation: &model.MessagePresentation{Title: "Read files", Icon: "search"}},
			}
			v := NewConversationView(newSnapshotHost(model.Thread{ID: 1, Agent: "antigravity"}))
			run := msgfmt.ActivityRun{ID: 1, Activity: true, Messages: messages}
			tt := ui.NewTester(func() { v.activityRunView(run, false, nil) }, 744, 400)
			if tt.HasText(activity.title) {
				t.Fatal("activity initially visible")
			}
			if err := tt.Click("2 activities"); err != nil {
				t.Fatal(err)
			}
			if !tt.HasText(activity.title) || !tt.HasText("Read files") {
				t.Fatalf("activities did not expand: %v", tt.Texts())
			}
			if err := tt.Click(activity.title); err != nil {
				t.Fatal(err)
			}
			if !tt.HasText(details) {
				t.Fatalf("activity details did not expand: %v", tt.Texts())
			}
		})
	}
}

func TestReasoningVisibleAndExpandable(t *testing.T) {
	for _, mobile := range []bool{false, true} {
		name, width := "desktop", float32(744)
		if mobile {
			name, width = "phone", 390
		}
		t.Run(name, func(t *testing.T) {
			host := newSnapshotHost(model.Thread{ID: 1, Busy: true, Messages: []model.Message{
				{ID: 1, Role: "activity", Kind: "reasoning", Status: "inProgress", Content: "Checking available libraries."},
			}})
			v := NewConversationView(host)
			v.Mobile = mobile
			tt := ui.NewTester(func() {
				ui.Dynamic(func() {
					for _, g := range msgfmt.GroupMessages(host.ViewThread().Messages) {
						g := g
						ui.Column().Key(msgfmt.MessageViewKey(g.Messages[0])).Children(func() {
							v.GroupView(g)
						})
					}
				})
			}, width, 600)
			if !tt.HasText("Thinking…") {
				t.Fatalf("reasoning hidden: %v", tt.Texts())
			}
			if err := tt.Click("Thinking…"); err != nil {
				t.Fatal(err)
			}
			if !tt.HasText("Checking available libraries.") {
				t.Fatalf("reasoning cannot expand: %v", tt.Texts())
			}
			host.thread.Messages[0].Content += " Found a candidate."
			host.thread.Messages[0].Status = "completed"
			host.bump()
			tt.Frame()
			if !tt.HasText("Thought") || !tt.HasText("Checking available libraries. Found a candidate.") {
				t.Fatalf("completed reasoning lost: %v", tt.Texts())
			}
			if err := tt.Click("Thought"); err != nil {
				t.Fatal(err)
			}
			if tt.HasText("Checking available libraries. Found a candidate.") {
				t.Fatal("reasoning cannot collapse")
			}
		})
	}
}

func TestReasoningWithoutSummaryHasNoExpandablePlaceholder(t *testing.T) {
	for _, mobile := range []bool{false, true} {
		for _, content := range []string{"", "Thinking…", "Thinking...", "思考中…"} {
			msg := ui.NewSignalFunc(model.Message{ID: 1, Role: "activity", Kind: "reasoning", Status: "inProgress", Content: content}, nil)
			v := NewConversationView(newSnapshotHost(model.Thread{ID: 1}))
			v.Mobile = mobile
			// An old view may already have this placeholder expanded.
			v.Open[1] = true
			tt := ui.NewTester(func() {
				ui.Dynamic(func() { v.MessageView(msg.Get(), false) })
			}, 390, 600)
			if !tt.HasText("Thinking…") || tt.HasText("Thinking...") || tt.HasText("思考中…") {
				t.Fatalf("empty live reasoning lost its status or showed a body: %v", tt.Texts())
			}
			m := msg.Peek()
			m.Status = "completed"
			msg.Set(m)
			tt.Frame()
			if !tt.HasText("Thought") || tt.HasText("Thinking") || tt.HasText("思考中") {
				t.Fatalf("completed reasoning retained placeholder: %v", tt.Texts())
			}
			v.setOpen(m.ID, false)
			r, ok := tt.Find("Thought")
			if !ok {
				t.Fatal("completed status disappeared")
			}
			tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
			if v.Open[m.ID] {
				t.Fatal("empty reasoning offered expansion")
			}
			// A summary received later restores the normal disclosure control.
			m = msg.Peek()
			m.Content = "Checked the macOS build flags."
			msg.Set(m)
			tt.Frame()
			if err := tt.Click("Thought"); err != nil {
				t.Fatal(err)
			}
			if !tt.HasText(m.Content) {
				t.Fatal("real summary did not expand")
			}
		}
	}
}

func TestMessageStreamLivePlanFailureFilterAndArchive(t *testing.T) {
	now := time.Now().UnixMilli()
	read := func(id int, path string) model.Message {
		return model.Message{
			ID: id, Role: "activity", Kind: "tool", Status: "completed", TurnID: "t1",
			Presentation: &model.MessagePresentation{Title: "Read " + path, Icon: "file-text", Action: "read", Paths: []string{path}},
		}
	}
	msgs := []model.Message{
		{ID: 1, Role: "user", TurnID: "t1", Content: "Fix the build"},
		{ID: 2, Role: "activity", Kind: "plan", Status: "inProgress", TurnID: "t1",
			Presentation: &model.MessagePresentation{
				Title: "Plan",
				Plan: []model.PresentedPlanStep{
					{Step: "Inspect codebase", Status: "completed"},
					{Step: "Fix failing test", Status: "inProgress"},
					{Step: "Run full suite", Status: "pending"},
				},
			}},
		read(3, "a.go"),
		read(4, "b.go"),
		read(5, "c.go"),
		read(6, "d.go"),
		{ID: 7, Role: "activity", Kind: "tool", Status: "failed", TurnID: "t1",
			Presentation: &model.MessagePresentation{Title: "Ran go test ./...", Icon: "terminal-2", Action: "execute", Content: "FAIL"}},
		read(8, "e.go"),
		read(9, "f.go"),
		{ID: 10, Role: "activity", Kind: "tool", Status: "inProgress", TurnID: "t1", StartedAtMs: now - 5000,
			Presentation: &model.MessagePresentation{Title: "Running go vet ./...", Icon: "terminal-2", Action: "execute"}},
	}
	host := newSnapshotHost(model.Thread{ID: 1, Busy: true, TurnID: "t1", HistoryLoaded: true, Messages: msgs})
	v := NewConversationView(host)
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { v.MessageList(host.ViewThread) })
	}, 744, 700)
	tt.Frame()

	// Live hoisted plan is open by default while streaming.
	for _, want := range []string{"Plan · 1 / 3 completed", "Inspect codebase", "Fix failing test", "Running go vet ./...", "1 failed", "8 activities"} {
		if !tt.HasText(want) {
			t.Fatalf("missing live stream element %q in %v", want, tt.Texts())
		}
	}
	// Completed reads remain folded while running.
	if tt.HasText("Read a.go") {
		t.Fatalf("completed read expanded while collapsed: %v", tt.Texts())
	}

	// Finish the active tool, complete plan, and finish the turn.
	msgs[1].Presentation = &model.MessagePresentation{
		Title: "Plan",
		Plan: []model.PresentedPlanStep{
			{Step: "Inspect codebase", Status: "completed"},
			{Step: "Fix failing test", Status: "completed"},
			{Step: "Run full suite", Status: "completed"},
		},
	}
	msgs[1].Status = "completed"
	msgs[9].Status = "completed"
	msgs[9].Presentation.Title = "Ran go vet ./..."
	msgs = append(msgs, model.Message{ID: 11, Role: "assistant", TurnID: "t1", Status: "completed", Content: "All fixed."})
	host.set(model.Thread{ID: 1, Busy: false, HistoryLoaded: true, Messages: msgs})
	tt.Frame()

	// Plan auto-collapses to a single compact header once finished.
	if !tt.HasText("Plan · 3 / 3 completed") || tt.HasText("Inspect codebase") {
		t.Fatalf("finished plan did not collapse cleanly: %v", tt.Texts())
	}
	// A failure stays on the summary line, and its count opens the filter.
	if !tt.HasExactText("1 failed") || tt.HasText("Ran go test ./...") {
		t.Fatalf("expected only an inline failure count: %v", tt.Texts())
	}
	if err := tt.Click("1 failed"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Failed (1)") || !tt.HasText("All (8)") || !tt.HasText("Ran go test ./...") || tt.HasText("Read a.go") || tt.HasText("Read 4 files") {
		t.Fatalf("failure shortcut did not isolate the failed command: %v", tt.Texts())
	}
	// Switching to All (8) shows the secondary read-only exploration group instead of dumping all reads flat.
	if err := tt.Click("All (8)"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Read 4 files") || tt.HasText("Read a.go") {
		t.Fatalf("secondary exploration group did not collapse 4 consecutive reads: %v", tt.Texts())
	}
	if err := tt.Click("Read 4 files"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Read a.go") {
		t.Fatalf("secondary exploration group did not expand: %v", tt.Texts())
	}

	// Multi-stage completed turn keeps each stage's text and compact activity run directly visible without an outer archive wrapper.
	multiStage := append(slices.Clone(msgs[:len(msgs)-1]),
		model.Message{ID: 11, Role: "assistant", TurnID: "t1", Status: "completed", Content: "Installed macOS desktop, building iOS next."},
		read(12, "ios.py"),
		read(13, "xcode.py"),
		model.Message{ID: 14, Role: "assistant", TurnID: "t1", Status: "completed", Content: "Both platforms installed."},
	)
	fresh := NewConversationView(host)
	host.set(model.Thread{ID: 1, Busy: false, HistoryLoaded: true, Messages: multiStage})
	tt2 := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { fresh.MessageList(host.ViewThread) })
	}, 744, 700)
	tt2.Frame()
	for _, want := range []string{"Read 6 files · Ran 1 command · 1 failed", "Installed macOS desktop, building iOS next.", "Read 2 files", "Both platforms installed."} {
		if !tt2.HasText(want) {
			t.Fatalf("multi-stage turn missing direct stage %q: %v", want, tt2.Texts())
		}
	}
}

func TestActivityGuideLineLeftAlignedWithHeader(t *testing.T) {
	firstNonBgX := func(tt *ui.Tester, x0, x1, y int) (int, bool) {
		img := tt.Image()
		bg := img.RGBAAt(0, 0)
		for x := x0; x <= x1; x++ {
			if img.RGBAAt(x, y) != bg {
				return x, true
			}
		}
		return 0, false
	}

	for _, mobile := range []bool{false, true} {
		name, width := "desktop", float32(744)
		if mobile {
			name, width = "phone", 390
		}
		t.Run(name, func(t *testing.T) {
			msgs := []model.Message{
				{ID: 1, Role: "user", TurnID: "t1", Content: "Check guide line alignment"},
				{ID: 2, Role: "activity", Kind: "tool", Status: "completed", TurnID: "t1",
					Presentation: &model.MessagePresentation{Title: "Read a.go", Icon: "file-text", Action: "read", Paths: []string{"a.go"}}},
				{ID: 3, Role: "activity", Kind: "tool", Status: "failed", TurnID: "t1",
					Presentation: &model.MessagePresentation{Title: "Ran go test ./...", Icon: "terminal-2", Action: "execute", Content: "FAIL"}},
			}
			host := newSnapshotHost(model.Thread{ID: 1, Busy: false, HistoryLoaded: true, Messages: msgs})
			v := NewConversationView(host)
			v.Mobile = mobile
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { v.MessageList(host.ViewThread) })
			}, width, 600)
			tt.Frame()

			header, ok := tt.Find("Read 1 file · 1 failed")
			if !ok {
				t.Fatalf("missing activity run header in %v", tt.Texts())
			}
			cue, ok := tt.Find("1 failed")
			if !ok || cue.Y < header.Y || cue.Y+cue.H > header.Y+header.H || header.H != v.activityRowHeight() {
				t.Fatalf("failure count %v should fit in one header %v: %v", cue, header, tt.Texts())
			}

			// Expand the activity run and verify the expanded details guide line aligns with the header text.
			if err := tt.Click("Read 1 file · 1 failed"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(time.Second)

			header, ok = tt.Find("Read 1 file · 1 failed")
			if !ok {
				t.Fatal("header disappeared after expand")
			}
			child, ok := tt.Find("Read a.go")
			if !ok {
				t.Fatalf("expanded child missing in %v", tt.Texts())
			}
			detailsGuideX, ok := firstNonBgX(tt, int(header.X)-2, int(child.X)-1, int(child.Y+child.H/2))
			if !ok {
				t.Fatalf("expanded details guide line not drawn between x=%d and x=%d at y=%d", int(header.X)-2, int(child.X)-1, int(child.Y+child.H/2))
			}
			if diff := detailsGuideX - int(header.X); diff < -1 || diff > 1 {
				t.Fatalf("expanded details guide line x=%d not aligned with header text x=%.1f", detailsGuideX, header.X)
			}
		})
	}
}

func TestCollapsedActivityKeepsReadingPosition(t *testing.T) {
	for _, mobile := range []bool{false, true} {
		name, width := "desktop", float32(744)
		if mobile {
			name, width = "phone", 390
		}
		t.Run(name, func(t *testing.T) {
			thread := longReplyThread()
			thread.Busy, thread.TurnID = true, "live"
			thread.Messages = append(thread.Messages, model.Message{
				ID: 3, Role: "activity", Kind: "reasoning", TurnID: "live", Status: "inProgress", Content: "A thought preview.",
			})
			host := newSnapshotHost(thread)
			v := NewConversationView(host)
			v.Mobile = mobile
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { v.MessageList(host.ViewThread) })
			}, width, 400)
			tt.Advance(time.Second)
			anchor, ok := tt.Find("Reply ends here.")
			thought, hasThought := tt.Find("Thinking…")
			preview, hasPreview := tt.Find("A thought preview.")
			if !ok || !hasThought || !hasPreview || preview.Y < thought.Y || preview.Y+preview.H > thought.Y+thought.H {
				t.Fatalf("expected one collapsed thought after the reply: %v", tt.Texts())
			}
			check := func(want ...string) {
				t.Helper()
				host.bump()
				tt.Frame()
				for _, d := range []time.Duration{0, 70 * time.Millisecond, time.Second} {
					tt.Advance(d)
					r, ok := tt.Find("Reply ends here.")
					if !ok || r.Y != anchor.Y || !v.ListFor(thread.ID).AtEnd() {
						t.Fatalf("reply moved from %v to %v during %v", anchor, r, want)
					}
				}
				for _, text := range want {
					if !tt.HasExactText(text) {
						t.Fatalf("missing %q: %v", text, tt.Texts())
					}
				}
			}
			host.thread.Messages[2].Status = "completed"
			check("Thought", "A thought preview.")
			command := model.Message{ID: 4, Role: "tool", Kind: "commandExecution", TurnID: "live", Status: "inProgress", Item: &model.Activity{Command: "go test"}}
			host.thread.Messages = append(host.thread.Messages, command)
			check("Running go test", "2 activities")
			command.ID, command.Item = 5, &model.Activity{Command: strings.Repeat("long path ", 30)}
			host.thread.Messages = append(host.thread.Messages, command)
			check("Running "+command.Item.Command, "+1", "3 activities")
			host.thread.Messages[4].Status = "failed"
			check("Running go test", "1 failed")
			host.thread.Messages[3].Status = "completed"
			check("Failed · "+command.Item.Command, "1 failed")
			host.thread.Busy = false
			check("Ran 1 command · 1 other activity", "1 failed")
		})
	}
}

func TestShortActivityTitleDoesNotFlash(t *testing.T) {
	v := NewConversationView(newSnapshotHost(model.Thread{}))
	step := ui.NewSignal("quick")
	start := time.Now().UnixMilli()
	tt := ui.NewTester(func() {
		ui.Dynamic(func() {
			v.activityRunView(msgfmt.ActivityRun{ID: 1, Activity: true, Messages: []model.Message{
				{ID: 1, Role: "tool", Kind: "commandExecution", Status: "completed", Item: &model.Activity{Command: "pwd"}},
				{ID: 2, Role: "tool", Kind: "commandExecution", Status: "inProgress", StartedAtMs: start, Item: &model.Activity{Command: step.Get()}},
			}}, true, nil)
		})
	}, 390, 300)
	if !tt.HasExactText("Ran pwd") || tt.HasText("Running quick") || tt.HasText("Working…") {
		t.Fatalf("brief step flashed: %v", tt.Texts())
	}
	step.Set("slow")
	tt.Frame()
	tt.Advance(350 * time.Millisecond)
	if tt.HasText("Running quick") || !tt.HasText("Running slow") {
		t.Fatalf("delayed title did not follow the latest action: %v", tt.Texts())
	}
}

func TestSingleFailureStaysVisibleAsActivityGroupGrows(t *testing.T) {
	host := newSnapshotHost(model.Thread{ID: 1, Busy: true, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "tool", Kind: "commandExecution", Status: "failed", Item: &model.Activity{Command: "go test"}, Content: "missing file"},
	}})
	v := NewConversationView(host)
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { v.MessageList(host.ViewThread) })
	}, 390, 400)
	if err := tt.Click("1 failed"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("missing file") {
		t.Fatalf("failed output did not open: %v", tt.Texts())
	}
	host.thread.Messages = append(host.thread.Messages, model.Message{ID: 2, Role: "tool", Kind: "commandExecution", Status: "inProgress", Item: &model.Activity{Command: "ls"}})
	host.bump()
	tt.Frame()
	if !tt.HasText("missing file") || !tt.HasText("Running ls") {
		t.Fatalf("opened activity lost on grouping: %v", tt.Texts())
	}
}

func TestBusyTurnPreviewsLastActionUntilNextSummary(t *testing.T) {
	v := NewConversationView(newSnapshotHost(model.Thread{}))
	v.Mobile = true
	messages := []model.Message{
		{ID: 1, Role: "tool", Kind: "commandExecution", Status: "completed", Item: &model.Activity{Command: "pwd"}},
		{ID: 2, Role: "tool", Kind: "commandExecution", Status: "completed", Item: &model.Activity{Command: "go test ./..."}, Content: "private command output"},
		{ID: 3, Role: "tool", Kind: "diff", Content: "private diff"},
	}
	run := ui.NewSignalFunc(messages, nil)
	tt := ui.NewTester(func() {
		ui.Dynamic(func() { v.activityRunView(msgfmt.ActivityRun{ID: 1, Activity: true, Messages: run.Get()}, true, nil) })
	}, 390, 300)
	if !tt.HasExactText("Ran go test ./...") || tt.HasText("Working…") || tt.HasText("private") {
		t.Fatalf("gap should show the last tool title without its raw output: %v", tt.Texts())
	}
	messages = append(messages, model.Message{ID: 4, Role: "activity", Kind: "reasoning", Status: "inProgress"})
	run.Set(messages)
	tt.Frame()
	if !tt.HasExactText("Thinking…") || !tt.HasExactText("Ran go test ./...") {
		t.Fatalf("preview lost before the summary arrives: %v", tt.Texts())
	}
	messages[3].Presentation = &model.MessagePresentation{Content: "## Progress\n- Reviewing **test results**."}
	run.Set(messages)
	tt.Frame()
	if !tt.HasExactText("Reviewing test results.") || tt.HasText("Ran go test ./...") || tt.HasText("Progress") {
		t.Fatalf("latest summary should replace the previous action in place: %v", tt.Texts())
	}
}

func TestLiveActivityHeaderShowsAppLogoWithoutShiftingTitle(t *testing.T) {
	v := NewConversationView(newSnapshotHost(model.Thread{}))
	run := ui.NewSignalFunc([]model.Message{
		{ID: 1, Role: "tool", Kind: "tool", Status: "completed", Presentation: &model.MessagePresentation{Title: "Read a.go", Icon: "file-text", Action: "read"}},
		{ID: 2, Role: "activity", Kind: "reasoning", Status: "inProgress"},
	}, nil)
	tt := ui.NewTester(func() {
		ui.Dynamic(func() { v.activityRunView(msgfmt.ActivityRun{ID: 1, Activity: true, Messages: run.Get()}, true, nil) })
	}, 480, 120)
	defer tt.Close()
	tt.Frame()
	thinkingRect, ok := tt.Find("Thinking…")
	if !ok {
		t.Fatalf("missing Thinking…: %v", tt.Texts())
	}

	run.Set([]model.Message{
		{ID: 1, Role: "tool", Kind: "tool", Status: "completed", Presentation: &model.MessagePresentation{Title: "Read a.go", Icon: "file-text", Action: "read"}},
		{ID: 2, Role: "activity", Kind: "reasoning", Status: "completed"},
		{ID: 3, Role: "tool", Kind: "tool", Status: "inProgress", Presentation: &model.MessagePresentation{
			Title:  "python3 - <<'EOF...",
			Icon:   "terminal-2",
			Action: "execute",
		}},
	})
	tt.Frame()
	tt.Advance(time.Second)
	pyRect, ok := tt.Find("python3 - <<'EOF...")
	if !ok {
		t.Fatalf("missing python3 title: %v", tt.Texts())
	}
	if pyRect.X != thinkingRect.X {
		t.Fatalf("title X shifted when swapping running dot for app logo: thinking=%v python=%v", thinkingRect.X, pyRect.X)
	}
}

func TestRunningActivityHeaderKeepsSemanticIconWithoutDot(t *testing.T) {
	v := NewConversationView(newSnapshotHost(model.Thread{}))
	run := msgfmt.ActivityRun{
		ID:       1,
		Activity: true,
		Messages: []model.Message{
			{ID: 1, Role: "tool", Kind: "tool", Status: "completed", Presentation: &model.MessagePresentation{Title: "Edited a.go", Icon: "edit", Action: "edit"}},
			{ID: 2, Role: "tool", Kind: "tool", Status: "inProgress", Presentation: &model.MessagePresentation{Title: "Running go test ./...", Icon: "terminal-2", Action: "execute"}},
		},
	}
	tt := ui.NewTester(func() { v.activityRunView(run, true, nil) }, 480, 120)
	defer tt.Close()
	tt.Frame()
	if !tt.HasExactText("Running go test ./...") {
		t.Fatalf("missing active command preview: %v", tt.Texts())
	}
	if tt.HasText("Working…") {
		t.Fatalf("running activity should render semantic icon, not generic Working dot: %v", tt.Texts())
	}
}
