package view

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agentui"
	"miya/internal/chat/model"
)

func TestAgentUIReusesPageWhenChangingPlacement(t *testing.T) {
	meta := ui.NewSignal(agentui.Meta{ID: "demo", Item: "call", Version: 1, Status: agentui.Open, Display: "inline", Title: "Lake"})
	requests := make(chan agentui.Request, 8)
	conn := ui.NewSignal(1)
	p := &AgentPages{
		List:       func() []agentui.Meta { return []agentui.Meta{meta.Get()} },
		Window:     func() *mygo.Window { return nil },
		Connection: func() any { return conn.Get() },
		Dark:       func() bool { return false },
		Call: func() PageCall {
			return func(q agentui.Request) (agentui.Reply, error) {
				requests <- q
				return agentui.Reply{}, nil
			}
		},
	}
	host := newSnapshotHost(model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "tool", Kind: "mcpToolCall", ItemID: "call", Status: "completed", Item: &model.Activity{Tool: "show_ui", Server: "miya"}},
	}})
	v := NewConversationView(host)
	v.Pages = p
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Height(s.Fill)).Children(func() { v.MessageList(host.ViewThread) })
			ui.Show(v.AgentPanelVisible, func() {
				ui.Column().Style(s.Width(360), s.Height(s.Fill)).Children(v.AgentPanel)
			})
			v.AgentOverlay()
		})
	}, 1000, 800)
	defer tt.Close()
	mounted := func() *pageSession {
		t.Helper()
		tt.Advance(time.Second)
		if len(p.sessions) != 1 {
			t.Fatalf("expected one live sandbox, got %d", len(p.sessions))
		}
		for _, page := range p.sessions {
			if page.users != 1 {
				t.Fatalf("page attached to %d slots", page.users)
			}
			return page
		}
		return nil
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(tr(label)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	page := mounted()
	page.height.Set(313)
	click("Lake")
	if mounted() != page || p.inlineExpanded(meta.Peek()) || tt.HasText(tr("The browser requires an app window")) {
		t.Fatal("folding should hide the inline view and retain its document")
	}
	click("Lake")
	if mounted() != page || !p.inlineExpanded(meta.Peek()) || !tt.HasText(tr("The browser requires an app window")) {
		t.Fatal("expanding should reveal the same document")
	}
	click("Open")
	click("Lake")
	if mounted() != page || !p.inlineExpanded(meta.Peek()) || v.AgentPanelVisible() {
		t.Fatal("the message title should bring the panel back into the conversation")
	}
	for _, label := range []string{"Open", "Expand", "Show right panel", "Collapse", "Open", "Back to chat"} {
		click(label)
		if got := mounted(); got != page || got.height.Peek() != 313 {
			t.Fatalf("%s reset the document", label)
		}
	}
	if len(requests) != 0 {
		t.Fatalf("navigation sent a request: %+v", <-requests)
	}
	// A data push should keep the DOM. New content or a different
	// connection must never adopt the old document or its callback.
	m := meta.Peek()
	m.Revision++
	meta.Set(m)
	if mounted() != page {
		t.Fatal("data push replaced page")
	}
	m.Version++
	meta.Set(m)
	next := mounted()
	if next == page {
		t.Fatal("new document version reused the old sandbox")
	}
	conn.Set(2)
	if mounted() == next {
		t.Fatal("another connection acquired the old sandbox")
	}
	click("More")
	click("Close page")
	select {
	case q := <-requests:
		if q.Action != "close" || q.ID != m.ID || q.Version != m.Version {
			t.Fatalf("unexpected request %+v", q)
		}
	case <-time.After(time.Second):
		t.Fatal("explicit action did not end the interaction")
	}
	m.Status = agentui.Closed
	meta.Set(m)
	tt.Advance(time.Second)
	if len(p.sessions) != 0 {
		t.Fatal("closed document retained a live sandbox")
	}
	for _, status := range []string{agentui.Closed, agentui.Submitted, agentui.History} {
		m.Status, m.Display = status, "fullscreen"
		meta.Set(m)
		tt.Advance(time.Second)
		if len(p.sessions) != 0 || p.current().ID != "" || tt.HasText(tr("Read only")) {
			t.Fatalf("unexpected state before opening %s page", status)
		}
		click("Lake")
		pending := mounted()
		if p.current().ID != "" || !p.inlineExpanded(m) || p.sessions[pageMount{ID: m.ID, Version: m.Version, Reopen: true, Connection: conn.Peek()}] != pending {
			t.Fatalf("expected an explicit inline reopen for %s", status)
		}
		click("Lake")
		if mounted() != pending || p.inlineExpanded(m) {
			t.Fatal("folding during reopen lost the pending request")
		}
		click("Lake")
		if mounted() != pending || !p.inlineExpanded(m) {
			t.Fatal("expanding again should reuse the pending request")
		}
		m.Version++
		m.Status, m.Display = agentui.Open, "inline"
		meta.Set(m)
		live := mounted()
		if live == pending || !p.inlineExpanded(m) || p.current().ID != "" {
			t.Fatalf("reopened %s page should be interactive inline", status)
		}
		m.Status, m.Display = status, "fullscreen"
		meta.Set(m)
		tt.Advance(time.Second)
		if len(p.sessions) != 0 || p.inlineExpanded(m) {
			t.Fatal("a previous expansion must not reopen a newly finished interaction")
		}
		click("Open")
		waiting := mounted()
		if !v.AgentPanelVisible() || p.current().Reopening != m.Version {
			t.Fatalf("open did not request a new interaction for %s", status)
		}
		// Simulate the metadata published by the service after reopen.
		m.Version++
		m.Status, m.Display = agentui.Open, "inline"
		meta.Set(m)
		reopened := mounted()
		if reopened == waiting || !v.AgentPanelVisible() {
			t.Fatalf("%s did not mount the fresh version in the panel", status)
		}
		click("Collapse")
		if mounted() != reopened {
			t.Fatal("collapsing discarded the reopened page")
		}
		click("Open")
		m.Status = agentui.Submitted
		meta.Set(m)
		tt.Advance(time.Second)
		if len(p.sessions) != 0 || v.AgentPanelVisible() {
			t.Fatal("submitting automatically reopened the page")
		}
	}
}

func TestAgentUIIndependentInlineDisclosures(t *testing.T) {
	a := agentui.Meta{ID: "a", Version: 1, Status: agentui.Open, Display: "panel"}
	b := agentui.Meta{ID: "b", Version: 3, Status: agentui.History, Display: "fullscreen"}
	c := agentui.Meta{ID: "c", Version: 2, Status: agentui.Open, Display: "inline"}
	p := &AgentPages{List: func() []agentui.Meta { return []agentui.Meta{a, b, c} }}
	p.toggleInline(b)
	p.toggleInline(c)
	if p.current().ID != a.ID || p.inlineExpanded(a) || !p.inlineExpanded(b) || p.inlineExpanded(c) {
		t.Fatal("opening an old message or folding a live message disturbed another placement")
	}
	b.Status, b.Display, b.Version = agentui.Open, "inline", b.Version+1
	p.toggleInline(a)
	if p.current().ID != "" || !p.inlineExpanded(a) || !p.inlineExpanded(b) || p.inlineExpanded(c) {
		t.Fatal("bringing a panel inline disturbed other messages")
	}
}

func TestAgentUIInlineKeepsReadingPosition(t *testing.T) {
	for _, tc := range []struct {
		width float32
		last  bool
	}{{744, true}, {744, false}, {320, true}, {320, false}} {
		width := tc.width
		thread := longReplyThread()
		thread.Messages = append(thread.Messages, model.Message{ID: 3, Role: "tool", Kind: "mcpToolCall", ItemID: "call", Status: "completed", Item: &model.Activity{Tool: "show_ui", Server: "miya"}})
		if !tc.last {
			thread.Messages = append(thread.Messages, model.Message{ID: 4, Role: "assistant", Kind: "agentMessage", Status: "completed", Content: "Drag to move the scenery.\n\nAdjust speed.\n\nTap to pause.\n\nTurn on night mode.\n\nEnjoy the ride!"})
		}
		host := newSnapshotHost(thread)
		v := NewConversationView(host)
		v.Mobile = width == 320
		m := agentui.Meta{ID: "ride", Item: "call", Version: 3, Status: agentui.History, Title: "鹈鹕的海岸骑行"}
		v.Pages = &AgentPages{
			List:       func() []agentui.Meta { return []agentui.Meta{m} },
			Window:     func() *mygo.Window { return nil },
			Connection: func() any { return nil },
			Dark:       func() bool { return false },
			Call:       func() PageCall { return nil },
		}
		tt := ui.NewTester(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { v.MessageList(host.ViewThread) })
		}, width, 460)
		tt.Advance(time.Second)
		before, ok := tt.Find(m.Title)
		if !ok {
			t.Fatalf("no page at width %v", width)
		}
		for _, opened := range []bool{true, false} {
			if err := tt.Click(m.Title); err != nil {
				r, _ := tt.Find(tr("↓ Latest"))
				t.Fatalf("width %v, expanding %v, title=%v latest=%v: %v", width, opened, before, r, err)
			}
			tt.Frame()
			tt.Advance(time.Second)
			after, ok := tt.Find(m.Title)
			if !ok || after.Y < 0 || after.Y+after.H > 460 || v.Pages.inlineExpanded(m) != opened {
				t.Fatalf("width %v: missing disclosure, expanded %v, bounds %v", width, opened, after)
			}
			if tc.last && opened {
				if after.Y+after.H > 460-90 {
					t.Fatalf("no room for the start of the page at width %v: %v", width, after)
				}
			} else if after.Y != before.Y {
				t.Fatalf("width %v, expanded %v: disclosure moved from %v to %v", width, opened, before, after)
			}
			if opened {
				for _, page := range v.Pages.sessions {
					page.height.Set(600)
				}
				tt.Advance(time.Second)
				if resized, ok := tt.Find(m.Title); !ok || resized.Y != after.Y {
					t.Fatalf("a document resize moved the disclosure from %v to %v", after, resized)
				}
			}
		}
		tt.Close()
	}
}

func TestAgentUIInlineHeightFollowsViewport(t *testing.T) {
	for _, mobile := range []bool{false, true} {
		host := newSnapshotHost(model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
			{ID: 1, Role: "tool", Kind: "mcpToolCall", ItemID: "call", Status: "completed", Item: &model.Activity{Tool: "show_ui", Server: "miya"}},
		}})
		v := NewConversationView(host)
		v.Mobile = mobile
		v.Pages = &AgentPages{
			List: func() []agentui.Meta {
				return []agentui.Meta{{ID: "shop", Item: "call", Version: 1, Status: agentui.Open, Display: "inline", Title: "Shop"}}
			},
			Window:     func() *mygo.Window { return nil },
			Connection: func() any { return nil },
			Dark:       func() bool { return false },
			Call:       func() PageCall { return nil },
		}
		inset := ui.NewSignal[float32](0)
		tt := ui.NewTester(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				v.MessageListWithOverlay(host.ViewThread, inset.Get)
			})
		}, 390, 1000)
		tt.Advance(time.Second)
		page := v.Pages.sessions[pageMount{ID: "shop", Version: 1}]
		if page == nil {
			t.Fatal("missing inline page")
		}
		// The headless fallback is centered in the WebView slot, so its
		// distance from the header changes by half the height delta.
		offset := func() float32 {
			t.Helper()
			tt.Advance(time.Second)
			title, ok := tt.Find("Shop")
			body, found := tt.Find(tr("The browser requires an app window"))
			if !ok || !found {
				t.Fatal("missing page controls")
			}
			return body.Y - title.Y
		}
		page.height.Set(80)
		base := offset()
		check := func(want float32) {
			t.Helper()
			if got := 80 + 2*(offset()-base); got < want-2 || got > want+2 {
				t.Fatalf("mobile=%v: inline height = %v, want %v", mobile, got, want)
			}
		}
		page.height.Set(814)
		check(814)
		tt.Resize(390, 720)
		check(720 - v.pageHeaderHeight() - 14)
		inset.Set(112)
		check(720 - 112 - v.pageHeaderHeight() - 14)
		tt.Resize(390, 1100)
		check(814)
		page.height.Set(110)
		check(110)
		page.height.Set(12)
		check(80)
		tt.Close()
	}
}
