package mobile

import (
	"net"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
)

func TestMobileRetrySwitchKeepsSourceAndWaitsForAcceptance(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	m := NewMobileApp()
	client, server := net.Pipe()
	m.Conn = remote.NewPipeConn(client)
	peer := remote.NewPipeConn(server)
	defer m.Conn.Close()
	defer peer.Close()
	server.SetReadDeadline(time.Now().Add(3 * time.Second))
	cur := model.Thread{ID: 7, ServerID: "pi-session", Agent: catalog.Pi, ProfileID: "pi-work"}
	m.Open, m.Draft = cur.ID, "unsent"
	m.ShowThread(cur)
	options := remote.SendOptions{Model: "fixture", Effort: "high", Policy: "on-request"}
	m.State.Agents = []phoneproto.AgentOptions{{Agent: catalog.Codex, Current: options}}
	retry := func() remote.Request {
		t.Helper()
		m.View.OnRetry(appmodel.RetryRequest{ThreadID: cur.ID, MessageID: 13})
		var r remote.Request
		if err := peer.Receive(&r); err != nil {
			t.Fatal(err)
		}
		if r.Thread != cur.ID || r.Agent != cur.Agent || r.ProfileID != cur.ProfileID || r.ServerID != cur.ServerID || r.MessageID != 13 {
			t.Fatalf("wrong source for retry: %+v", r)
		}
		return r
	}
	if r := retry(); r.Op != "retry" || r.TargetProfileID != "" {
		t.Fatalf("unexpected target without a switch: %+v", r)
	}
	m.SwitchThreadID, m.SwitchAgent, m.SwitchProfileID = cur.ID, catalog.Codex, "codex-work"
	m.View.OnRetry(appmodel.RetryRequest{ThreadID: cur.ID, MessageID: 13})
	if m.SendErr == "" || m.pendingRetry != nil {
		t.Fatal("unsupported desktop received a profile retry")
	}
	m.State.ProfileRetry = true
	r := retry()
	if r.Op != "retry-with-profile" || r.RequestID == "" || r.TargetAgent != catalog.Codex || r.TargetProfileID != "codex-work" || r.Options == nil || *r.Options != options {
		t.Fatalf("wrong retry destination: %+v", r)
	}
	m.View.OnRetry(appmodel.RetryRequest{ThreadID: cur.ID, MessageID: 13})
	if m.pendingRetry == nil || m.pendingRetry.RequestID != r.RequestID {
		t.Fatal("a duplicate tap replaced the pending request")
	}
	m.receiveAction(remote.Frame{RequestID: r.RequestID, Thread: cur.ID, Error: "unavailable"})
	if m.SendErr == "" || m.SwitchProfileID != "codex-work" || m.Viewer.Current().ServerID != cur.ServerID {
		t.Fatal("failed retry cleared the selection or changed the session")
	}
	r = retry()
	m.receiveAction(remote.Frame{RequestID: r.RequestID, Thread: cur.ID})
	target := model.Thread{ID: cur.ID, ServerID: "codex-session", Agent: catalog.Codex, ProfileID: "codex-work", HistoryLoaded: true}
	m.ReceiveThread(cur.ID, phoneproto.ThreadDelta{Thread: target, Reset: true})
	if !samePhoneSession(m.Viewer.Current(), target) || m.SwitchThreadID != 0 || m.Draft != "unsent" || m.SendErr != "" {
		t.Fatal("accepted retry did not follow the new session or altered the draft")
	}
}

func TestMobileComposerProfileSelectionAndBoundThread(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	m := NewMobileApp()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	m.Router().Transition = ui.PageNone

	profiles := []profile.View{
		{
			ID:       profile.LegacyID(catalog.Claude),
			Agent:    catalog.Claude,
			Name:     "Claude Default",
			AuthMode: profile.AuthNative,
			Enabled:  true,
			Default:  true,
			Legacy:   true,
			Usable:   true,
		},
		{
			ID:           "claude-work",
			Agent:        catalog.Claude,
			Name:         "Claude Work",
			AuthMode:     profile.AuthProvider,
			ProviderID:   "relay-1",
			ProviderName: "Relay Anthropic",
			Enabled:      true,
			Usable:       true,
		},
	}

	boundThread := model.Thread{
		ID:            9,
		ServerID:      "sess-9",
		Title:         "Bound mobile thread",
		Agent:         catalog.Claude,
		ProfileID:     "claude-work",
		HistoryLoaded: true,
	}

	m.State = phoneproto.State{
		Agent: catalog.Claude,
		Projects: []model.ProjectSnapshot{{
			Name:    "Proj",
			Path:    "/tmp/proj",
			Current: true,
			Threads: []model.Thread{boundThread},
		}},
		Agents: []phoneproto.AgentOptions{{
			Agent:   catalog.Claude,
			Current: remote.SendOptions{Policy: "on-request"},
			Models: []phoneproto.ModelOption{
				{Value: "", Label: "Default · Sonnet"},
			},
		}},
		Profiles: profiles,
		ProfileDefaults: map[string]string{
			catalog.Claude: profile.LegacyID(catalog.Claude),
		},
	}

	// 1. New conversation: profile strip appears in composer panel and tapping switches NewProfileID.
	m.StartConversation("/tmp/proj", catalog.Claude)
	m.compose = composeModels
	m.Refresh()

	panelView := ui.NewTester(func() {
		ui.Dynamic(func() {
			m.revision().Get()
			m.composerPanel(catalog.Claude)
		})
	}, 390, 420)
	panelView.Advance(time.Second)

	if !panelView.HasText("Claude Default") || !panelView.HasText("Claude Work") {
		t.Fatalf("expected both Claude profiles in mobile composer panel; texts=%q", panelView.Texts())
	}
	if err := panelView.Click("Claude Work"); err != nil {
		t.Fatalf("tap Claude Work pill: %v (texts=%q)", err, panelView.Texts())
	}
	panelView.Frame()
	panelView.Advance(time.Second)

	if m.NewProfileID != "claude-work" {
		t.Fatalf("expected m.NewProfileID=claude-work, got %q", m.NewProfileID)
	}
	if got := m.composerProfileID(catalog.Claude); got != "claude-work" {
		t.Fatalf("expected composerProfileID=claude-work, got %q", got)
	}

	// Verify sending a new conversation attaches ProfileID to the outbound request.
	m.Draft = "hello from mobile profile"
	m.BeginSend(remote.Request{
		Op:        "send",
		Project:   "/tmp/proj",
		Agent:     catalog.Claude,
		ProfileID: m.composerProfileID(catalog.Claude),
		Text:      m.Draft,
	}, nil)
	if m.sending == nil || m.sending.request.ProfileID != "claude-work" {
		t.Fatalf("expected pending send request ProfileID=claude-work, got %+v", m.sending)
	}

	// 2. Idle existing conversation allows switching profile for follow-up turns.
	m.OpenThread(boundThread)
	m.ShowThread(boundThread)
	m.compose = composeModels
	m.Refresh()
	panelView.Frame()
	panelView.Advance(time.Second)

	if got := m.composerProfileID(catalog.Claude); got != "claude-work" {
		t.Fatalf("expected bound thread composerProfileID=claude-work, got %q", got)
	}
	if err := panelView.Click("Claude Default"); err != nil {
		t.Fatalf("expected idle existing thread to allow selecting Claude Default: %v (texts=%q)", err, panelView.Texts())
	}
	panelView.Frame()
	panelView.Advance(time.Second)
	if got := m.composerProfileID(catalog.Claude); got != profile.LegacyID(catalog.Claude) {
		t.Fatalf("expected switched composerProfileID=%q, got %q", profile.LegacyID(catalog.Claude), got)
	}

	// 3. Busy existing conversation locks profile switching until the turn ends.
	busyThread := boundThread
	busyThread.Busy = true
	m.SwitchThreadID, m.SwitchAgent, m.SwitchProfileID = 0, "", ""
	m.ShowThread(busyThread)
	m.Refresh()
	panelView.Frame()
	panelView.Advance(time.Second)

	if !panelView.HasText(tr("Profile") + ": Claude Work") {
		t.Fatalf("expected read-only bound profile row while busy; texts=%q", panelView.Texts())
	}
	if panelView.HasText("Claude Default") {
		t.Fatalf("busy thread should not offer switching to Claude Default; texts=%q", panelView.Texts())
	}
}
