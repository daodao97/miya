package mobile

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/profile"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/prefs"
	"miya/internal/remote"
	"miya/internal/translate"
	"miya/internal/widgets"
)

func TestPhoneShowsAndKeepsTheDesktopsTranslationSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := NewMobileApp()
	was := widgets.Translation()
	t.Cleanup(func() {
		widgets.SetTranslationSettings(translate.Settings{Off: !was.On, Auto: was.Auto, Target: was.Target.Tag, Agent: was.Agent, ProfileID: was.ProfileID, Model: was.Model})
	})

	desktop := translate.Settings{Auto: true, Target: "ja", Agent: "pi", Model: "sonnet"}
	m.ApplyPhoneState(phoneproto.State{Translate: true, Translation: &desktop})
	if got := widgets.Translation(); !got.Auto || got.Target.Tag != "ja" || got.Agent != "pi" || got.Model != "sonnet" {
		t.Fatalf("phone shows %+v, desktop has %+v", got, desktop)
	}

	// A desktop too old to keep them: the phone keeps its change itself.
	m.State.Translation = nil
	widgets.SetTranslationTarget("ko")
	if got := translate.LoadSettings(prefs.Load); got.Target != "ko" {
		t.Fatalf("phone kept %+v", got)
	}
}

func TestTranslationSettingsPageSwitchesAgentUpdatesUIAndSyncsToDesktop(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	was := widgets.Translation()
	t.Cleanup(func() {
		widgets.SetTranslationSettings(translate.Settings{Off: !was.On, Auto: was.Auto, Target: was.Target.Tag, Agent: was.Agent, ProfileID: was.ProfileID, Model: was.Model})
	})

	m := NewMobileApp()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	initial := translate.Settings{Target: "zh-Hans"}
	m.ApplyPhoneState(phoneproto.State{
		Translate:   true,
		Translation: &initial,
		Agents: []phoneproto.AgentOptions{
			{
				Agent: "codex",
				Models: []phoneproto.ModelOption{
					{Value: "gpt-5.4", Label: "GPT-5.4"},
					{Value: "gpt-5.4-mini", Label: "GPT-5.4 Mini"},
				},
			},
			{
				Agent: "claude-code",
				Models: []phoneproto.ModelOption{
					{Value: "claude-sonnet-4-6", Label: "Claude Sonnet 4.6"},
					{Value: "claude-haiku-4-5", Label: "Claude Haiku 4.5"},
				},
			},
		},
		Profiles: []profile.View{
			{ID: "claude-work", Agent: "claude-code", Name: "Work", Enabled: true, Usable: true},
			{ID: "claude-personal", Agent: "claude-code", Name: "Personal", Enabled: true, Usable: true},
		},
	})

	clientSide, serverSide := net.Pipe()
	client, server := remote.NewPipeConn(clientSide), remote.NewPipeConn(serverSide)
	m.Conn = client
	t.Cleanup(func() { client.Close(); server.Close() })
	sent := make(chan translate.Settings, 8)
	go func() {
		defer close(sent)
		for {
			var r remote.Request
			if server.Receive(&r) != nil {
				return
			}
			if r.Op == "translation-settings" {
				var s translate.Settings
				if json.Unmarshal(r.Translation, &s) == nil {
					sent <- s
				}
			}
		}
	}()
	nextSent := func() translate.Settings {
		t.Helper()
		select {
		case s := <-sent:
			return s
		case <-time.After(time.Second):
			t.Fatal("phone did not send translation-settings to desktop")
			return translate.Settings{}
		}
	}

	m.OpenDrawerPage("/settings")
	tt := ui.NewTester(m.ViewRoot, 390, 2200)
	defer tt.Close()
	tt.Frame()
	tt.Advance(time.Second)

	if err := tt.Click(tr("Reply translation")); err != nil {
		t.Fatalf("failed opening translation settings: %v", err)
	}
	tt.Advance(time.Second)

	assertRadio := func(label string, wantChecked bool) {
		t.Helper()
		node, ok := tt.AccessByRole(ui.RoleRadio, label)
		if !ok {
			t.Fatalf("missing radio %q in %v", label, tt.Texts())
		}
		if node.Checked != wantChecked {
			t.Fatalf("radio %q checked=%v, want %v", label, node.Checked, wantChecked)
		}
	}

	assertRadio(tr("Conversation's agent"), true)
	assertRadio("Claude Code", false)
	if tt.HasText(tr("Translating model")) || tt.HasText(tr("Translating profile")) {
		t.Fatalf("model/profile groups should stay hidden for conversation's agent: %v", tt.Texts())
	}

	// Switching to Claude Code updates the checkmark, reveals profile & model
	// choices, and sends the updated settings to desktop.
	if err := tt.Click("Claude Code"); err != nil {
		t.Fatalf("failed clicking Claude Code: %v", err)
	}
	tt.Frame()
	tt.Advance(time.Second)
	assertRadio(tr("Conversation's agent"), false)
	assertRadio("Claude Code", true)
	if !tt.HasText("Work") || !tt.HasText("Claude Sonnet 4.6") {
		t.Fatalf("switching to Claude Code did not show its profiles/models: %v", tt.Texts())
	}
	if got := nextSent(); got.Agent != "claude-code" || got.ProfileID != "" || got.Model != "" {
		t.Fatalf("unexpected desktop sync after selecting Claude Code: %+v", got)
	}

	// Choosing a profile and model updates both checkmarks.
	if err := tt.Click("Work"); err != nil {
		t.Fatalf("failed clicking Work profile: %v", err)
	}
	tt.Frame()
	assertRadio("Work", true)
	if got := nextSent(); got.Agent != "claude-code" || got.ProfileID != "claude-work" {
		t.Fatalf("unexpected desktop sync after selecting profile: %+v", got)
	}

	if err := tt.Click("Claude Sonnet 4.6"); err != nil {
		t.Fatalf("failed clicking Claude Sonnet 4.6: %v", err)
	}
	tt.Frame()
	assertRadio("Claude Sonnet 4.6", true)
	if got := nextSent(); got.Model != "claude-sonnet-4-6" {
		t.Fatalf("unexpected desktop sync after selecting model: %+v", got)
	}

	// Switching to Codex resets profile & model and swaps to Codex's model list.
	if err := tt.Click("Codex"); err != nil {
		t.Fatalf("failed clicking Codex: %v", err)
	}
	tt.Frame()
	assertRadio("Claude Code", false)
	assertRadio("Codex", true)
	if tt.HasText("Work") || !tt.HasText("GPT-5.4") {
		t.Fatalf("switching to Codex did not refresh profiles/models: %v", tt.Texts())
	}
	if got := nextSent(); got.Agent != "codex" || got.ProfileID != "" || got.Model != "" {
		t.Fatalf("unexpected desktop sync after selecting Codex: %+v", got)
	}

	// Changing target language updates both this page and the /settings summary row.
	if err := tt.Click("日本語"); err != nil {
		t.Fatalf("failed clicking target language: %v", err)
	}
	tt.Frame()
	assertRadio("日本語", true)
	if got := nextSent(); got.Target != "ja" {
		t.Fatalf("unexpected desktop sync after selecting target language: %+v", got)
	}

	m.Router().Back()
	tt.Advance(time.Second)
	if !tt.HasText("日本語") {
		t.Fatalf("settings page summary did not update after changing translation target: %v", tt.Texts())
	}
}

func TestTranslationSettingsPreservesScrollOnAgentSwitchAndRefresh(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	was := widgets.Translation()
	t.Cleanup(func() {
		widgets.SetTranslationSettings(translate.Settings{Off: !was.On, Auto: was.Auto, Target: was.Target.Tag, Agent: was.Agent, ProfileID: was.ProfileID, Model: was.Model})
	})

	m := NewMobileApp()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	initial := translate.Settings{Target: "zh-Hans"}
	m.ApplyPhoneState(phoneproto.State{
		Translate:   true,
		Translation: &initial,
		Agents: []phoneproto.AgentOptions{
			{Agent: "codex", Models: []phoneproto.ModelOption{{Value: "gpt-5.4", Label: "GPT-5.4"}}},
		},
	})
	m.Router().Push("/settings/translation")

	tt := ui.NewTester(m.ViewRoot, 390, 844)
	defer tt.Close()
	tt.Frame()
	tt.Advance(time.Second)

	// Scroll down to reach the Translating agent section on a standard phone viewport.
	tt.Scroll(ui.Point{X: 195, Y: 420}, 0, -450)
	tt.Frame()
	codexBefore, ok := tt.Find("Codex")
	if !ok {
		t.Fatalf("Codex row not found after scrolling: %v", tt.Texts())
	}
	if codexBefore.Y < 64 || codexBefore.Y+codexBefore.H > 844 {
		t.Fatalf("Codex row not in viewport after scroll: %+v", codexBefore)
	}

	if err := tt.Click("Codex"); err != nil {
		t.Fatalf("failed clicking Codex after scroll: %v", err)
	}
	tt.Frame()
	// Unrelated refresh ticks must not reset scroll position either.
	m.Refresh()
	tt.Frame()

	codexAfter, ok := tt.Find("Codex")
	if !ok {
		t.Fatalf("Codex row missing after click: %v", tt.Texts())
	}
	if codexAfter.Y != codexBefore.Y {
		t.Fatalf("scroll position jumped after switching translating agent: before=%+v after=%+v", codexBefore, codexAfter)
	}
	if node, ok := tt.AccessByRole(ui.RoleRadio, "Codex"); !ok || !node.Checked {
		t.Fatalf("Codex radio not checked after click: ok=%v checked=%v", ok, node.Checked)
	}
}
