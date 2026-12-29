package mobile

import (
	"encoding/json"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/locales"
)

func pairedMobileFixture(t *testing.T) (*App, *ui.Tester, *[]string) {
	t.Helper()
	m := NewMobileApp()
	m.Loaded = true
	m.Link, m.Host, m.Connected = "miya://test-mac", "Mac Studio", true
	m.State = phoneproto.State{
		SendReceipts: true,
		TurnControls: true,
		Projects: []model.ProjectSnapshot{
			{Name: "miya", Path: "/work/miya", Current: true},
			{Name: "docs", Path: "/work/docs"},
		},
		// Intentionally leave local Agents empty to verify remote-only flow works!
		Agents: []phoneproto.AgentOptions{},
		PairedComputers: []phoneproto.PairedComputer{
			{ID: "mac-mini", Name: "Mac mini", AgentOnly: true},
			{ID: "build-mbp", Name: "Work MacBook Pro"},
		},
	}
	var lookups []string
	m.paired.lookup = func(reqID, deviceID string) {
		lookups = append(lookups, reqID+":"+deviceID)
	}
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	t.Cleanup(tt.Close)
	tt.Frame()
	return m, tt, &lookups
}

func TestMobilePairedAgentSelectionAndSend(t *testing.T) {
	m, tt, lookups := pairedMobileFixture(t)

	// Home should show project picker and agent computer selector with >= 44pt target.
	picker, ok := tt.Find(tr("Agent computer"))
	if !ok || picker.H < 44 || picker.W < 44 {
		t.Fatalf("agent computer picker missing or too small: ok=%v rect=%v", ok, picker)
	}
	if !tt.HasText(tr("Run agent on ") + "Mac Studio") {
		t.Fatalf("expected connected desktop agent device text: %q", tt.Texts())
	}

	// Open Agent computer sheet and select Mac mini.
	if err := tt.Click(tr("Agent computer")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("Mac mini") || !tt.HasText("Work MacBook Pro") {
		t.Fatalf("paired computers missing from sheet: %q", tt.Texts())
	}
	if err := tt.Click("Mac mini"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if len(*lookups) != 1 || !tt.HasText(tr("Loading agents…")) {
		t.Fatalf("expected catalog lookup and loading state: lookups=%v texts=%q", *lookups, tt.Texts())
	}

	// Deliver an error first, verify Retry works.
	reqID1 := m.paired.requestID
	errReply, _ := json.Marshal(phoneproto.PairedAgentCatalogReply{RequestID: reqID1, DeviceID: "mac-mini"})
	m.receivePairedAgents(remote.Frame{Type: "paired-agents", RequestID: reqID1, Data: errReply, Error: tr("Cannot reach the agent computer. Check that it is online and paired, then retry.")})
	tt.Advance(time.Second)
	if !tt.HasText(tr("Retry")) {
		t.Fatalf("expected Retry button after catalog error: %q", tt.Texts())
	}
	if err := tt.Click(tr("Retry")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if len(*lookups) != 2 {
		t.Fatalf("Retry did not re-request catalog: %v", *lookups)
	}

	// Deliver catalog options.
	reqID2 := m.paired.requestID
	okReply, _ := json.Marshal(phoneproto.PairedAgentCatalogReply{
		RequestID: reqID2,
		DeviceID:  "mac-mini",
		Options: []phoneproto.PairedAgentOption{
			{
				Agent:       appmodel.AgentCodex,
				ProfileID:   "dev",
				ProfileName: "Studio",
				Model:       "gpt-5.4",
				Effort:      "high",
				Models: []phoneproto.ModelOption{
					{Value: "gpt-5.4", Label: "GPT-5.4", Efforts: []string{"low", "high"}, DefaultEffort: "high"},
					{Value: "gpt-5.4-mini", Label: "GPT-5.4 mini", Efforts: []string{"low"}, DefaultEffort: "low"},
				},
			},
			{Agent: appmodel.AgentClaude, ProfileID: "personal", ProfileName: "Personal"},
		},
	})
	m.receivePairedAgents(remote.Frame{Type: "paired-agents", RequestID: reqID2, Data: okReply})
	tt.Advance(time.Second)
	if !tt.HasText("Codex · Studio") || !tt.HasText("Claude Code · Personal") {
		t.Fatalf("paired agent options not rendered: %q", tt.Texts())
	}

	// Choose Codex · Studio.
	if err := tt.Click("Codex · Studio"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if m.paired.pickerOpen {
		t.Fatal("sheet should close after choosing paired agent")
	}
	if !tt.HasText(tr("Run agent on ") + "Mac mini") {
		t.Fatalf("home picker should reflect selected computer: %q", tt.Texts())
	}
	if m.composerAgent() != appmodel.AgentCodex {
		t.Fatalf("expected composerAgent codex, got %q", m.composerAgent())
	}

	// Open composer model settings panel: should show paired models, paired device info, and hide Photos & Permission mode.
	if err := tt.Click(tr("Model settings")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("GPT-5.4") || !tt.HasText("Mac mini · Studio") {
		t.Fatalf("composer panel missing paired models or computer info: %q", tt.Texts())
	}
	if tt.HasText(tr("Photos")) {
		t.Fatal("photo attachments should be hidden for paired agents")
	}
	if _, ok := tt.Find(tr("Permission mode")); ok {
		t.Fatal("permission mode toggle should be hidden for paired agents")
	}
	if _, ok := tt.Find(tr("Choose files")); ok {
		t.Fatal("file attachment button should be hidden for paired agents")
	}

	// Close composer panel and verify sendDraft transmits the paired request over the wire.
	left, right := net.Pipe()
	t.Cleanup(func() { _ = left.Close(); _ = right.Close() })
	m.Conn = remote.NewPipeConn(left)
	peer := remote.NewPipeConn(right)
	gotReq := make(chan remote.Request, 1)
	go func() {
		var r remote.Request
		if err := peer.Receive(&r); err == nil {
			gotReq <- r
		}
	}()

	m.compose = composeText
	m.Draft = "Run tests on this project"
	m.Refresh()
	tt.Advance(time.Second)
	m.sendDraft(false)
	if m.SendErr != "" {
		t.Fatalf("sendDraft failed: %s", m.SendErr)
	}
	var req remote.Request
	select {
	case req = <-gotReq:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for paired send request")
	}
	if req.Op != "send" || req.AgentDeviceID != "mac-mini" || req.AgentDeviceName != "Mac mini" || req.AgentProfileName != "Studio" ||
		req.Agent != appmodel.AgentCodex || req.ProfileID != "dev" || req.Options == nil || req.Options.Model != "gpt-5.4" || req.Options.Policy != "on-request" {
		t.Fatalf("unexpected paired send request: %+v", req)
	}

	// Unpairing the computer in ApplyPhoneState clears draft selection.
	m.Home()
	nextState := m.State
	nextState.PairedComputers = nil
	m.ApplyPhoneState(nextState)
	if m.paired.selectedDevice.ID != "" {
		t.Fatalf("expected unpaired computer to clear selection, got %+v", m.paired.selectedDevice)
	}
}

func TestMobilePairedAgentOpenThreadHeaderAndSnapshot(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	prev := locales.Current()
	t.Cleanup(func() { locales.SetCurrent(prev) })

	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			m, tt, _ := pairedMobileFixture(t)
			tt.SetDark(theme == "dark")
			tt.SetLocale("zh-Hans")
			tt.Frame()
			save := func(name string) {
				if dir == "" {
					return
				}
				f, err := os.Create(filepath.Join(dir, name+"-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(f, tt.Image())
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			save("mobile-paired-home")

			if err := tt.Click(tr("Agent computer")); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			save("mobile-paired-devices")

			if err := tt.Click("Mac mini"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			reqID := m.paired.requestID
			okReply, _ := json.Marshal(phoneproto.PairedAgentCatalogReply{
				RequestID: reqID,
				DeviceID:  "mac-mini",
				Options: []phoneproto.PairedAgentOption{
					{
						Agent:       appmodel.AgentCodex,
						ProfileID:   "dev",
						ProfileName: "Studio",
						Model:       "gpt-5.4",
						Effort:      "high",
						Models: []phoneproto.ModelOption{
							{Value: "gpt-5.4", Label: "GPT-5.4", Efforts: []string{"low", "high"}, DefaultEffort: "high"},
						},
					},
					{Agent: appmodel.AgentClaude, ProfileID: "personal", ProfileName: "Personal"},
				},
			})
			m.receivePairedAgents(remote.Frame{Type: "paired-agents", RequestID: reqID, Data: okReply})
			tt.Advance(time.Second)
			save("mobile-paired-accounts")

			if err := tt.Click("Codex · Studio"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			save("mobile-paired-selected")

			// Open an existing paired conversation and verify header subtitle shows device name.
			th := model.Thread{
				ID:            42,
				ServerID:      "paired-abc",
				Agent:         appmodel.AgentCodex,
				ProfileID:     "paired-hash",
				AgentDevice:   model.AgentDevice{ID: "mac-mini", Name: "Mac mini", ProfileID: "dev", ProfileName: "Studio"},
				AgentConfig:   model.AgentConfig{Set: true, Model: "gpt-5.4", Effort: "high"},
				Title:         "检查本机项目",
				HistoryLoaded: true,
				Messages: []model.Message{
					{ID: 1, Role: "user", Content: "帮我检查一下最近改动"},
					{ID: 2, Role: "assistant", Content: "我已检查最近改动，测试全部通过。"},
				},
			}
			m.State.Projects[0].Threads = []model.Thread{th}
			m.OpenThread(th)
			tt.Advance(time.Second)
			if !tt.HasText("Codex · Studio · Mac mini · miya") {
				t.Fatalf("expected paired device in thread header subtitle: %q", tt.Texts())
			}
			save("mobile-paired-thread")
		})
	}
}
