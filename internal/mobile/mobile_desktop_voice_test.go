package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/speech"
	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
)

func desktopVoiceFixture(t *testing.T) (*App, *MobileDesktopPage, *ui.Tester, *[]remote.Request, *sync.Mutex) {
	t.Helper()
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	m := NewMobileApp()
	m.DataDir = t.TempDir()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	m.State = phoneproto.State{DesktopControl: true, DesktopWindows: true, DesktopVoice: true}
	var mu sync.Mutex
	var sent []remote.Request
	m.desktopSend = func(_ *remote.Conn, r remote.Request) error {
		mu.Lock()
		sent = append(sent, r)
		mu.Unlock()
		return nil
	}
	m.desktopClient = func(_ *remote.Conn, tok string) *control.Client {
		return control.NewClient(func(context.Context) (net.Conn, error) { return nil, errors.New("test") }, tok)
	}
	m.Router().Transition = ui.PageNone
	m.Router().Push("/desktop")
	conn := &remote.Conn{}
	p := m.newDesktopPage(conn, "lease-tok")
	t.Cleanup(p.Cancel)
	p.Active, p.Phase, p.Pickable = true, "live", true
	p.Image = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 160, 90)))
	if os.Getenv("MIYA_SNAPSHOT") != "" {
		if raw, err := os.ReadFile("../../assets/readme/hero.png"); err == nil {
			if decoded, err := ui.DecodeImage(raw); err == nil {
				p.Image = decoded
			}
		}
	}
	m.DesktopPage = p
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.SetExtendIntoSafeArea(true)
	tt.SetInsets(47, 0, 34, 0)
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()
	return m, p, tt, &sent, &mu
}

func TestDesktopVoiceButtonHoldSendStopAndPreempt(t *testing.T) {
	m, p, tt, sent, mu := desktopVoiceFixture(t)
	m.Draft = "keep chat draft untouched"

	// Quick tap shows discoverable hold-to-speak hint without starting capture.
	if err := tt.Click(tr("Hold to speak")); err != nil {
		t.Fatalf("missing desktop voice button: %v", err)
	}
	tt.Frame()
	if !tt.HasText(tr("Press and hold to speak a desktop command")) {
		t.Fatal("quick tap did not show hold-to-speak hint")
	}

	// Start a voice capture on /desktop and verify it stays mounted and sends
	// Op:"desktop-voice" on completion without touching m.Draft.
	fv := &fakeVoice{results: make(chan speech.Result, 1)}
	m.voiceStart = func(context.Context) (mobileVoiceSession, error) { return fv, nil }
	m.beginVoice()
	tt.Frame()
	if m.voice == nil || m.voice.desktopToken != "lease-tok" {
		t.Fatalf("desktop voice did not begin cleanly: %+v", m.voice)
	}
	if !tt.HasText(tr("Listening… Release to run")) {
		t.Fatal("missing desktop voice listening label")
	}
	m.endVoice()
	m.finishVoice(m.voice, speech.Result{Text: "打开 Safari", Final: true})
	tt.Frame()
	if m.Draft != "keep chat draft untouched" {
		t.Fatalf("desktop voice modified chat draft: %q", m.Draft)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(*sent)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	if len(*sent) != 1 || (*sent)[0].Op != "desktop-voice" || (*sent)[0].DesktopToken != "lease-tok" || (*sent)[0].Text != "打开 Safari" {
		t.Fatalf("unexpected desktop-voice request: %+v", *sent)
	}
	reqID := (*sent)[0].RequestID
	mu.Unlock()

	// Desktop reports running state -> status banner with Stop button appears.
	raw, _ := json.Marshal(phoneproto.DesktopVoiceState{
		Token:     "lease-tok",
		RequestID: reqID,
		Active:    true,
		Running:   true,
		Status:    "Opening Safari…",
	})
	m.ReceiveDesktopVoice(p.Conn, raw, "")
	tt.Advance(time.Second)
	if p.Voice.Sending || !p.Voice.State.Running {
		t.Fatalf("unexpected voice state after receive: %+v", p.Voice)
	}
	if !tt.HasText("Opening Safari…") || !tt.HasText(tr("Stop")) {
		t.Fatal("running status banner or Stop button missing")
	}
	saveDesktopVoiceSnapshot(t, tt, "running-light")

	// Manual Mac click preempts the running desktop voice turn immediately.
	m.DesktopSend(p, desktop.Input{Kind: "click", X: 0.5, Y: 0.5})
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(*sent)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	if len(*sent) < 2 || (*sent)[1].Op != "desktop-voice-stop" || (*sent)[1].DesktopToken != "lease-tok" {
		t.Fatalf("manual desktop input did not preempt voice turn: %+v", *sent)
	}
	mu.Unlock()
}

func TestDesktopVoiceApprovalReplyAndSnapshots(t *testing.T) {
	m, p, tt, sent, mu := desktopVoiceFixture(t)

	// Inline confirmation card for ephemeral session approval.
	ap := interaction.Request{
		ID:         json.RawMessage(`"ap-9"`),
		ThreadID:   "ephemeral-1",
		Method:     "mcpServer/elicitation/request",
		ServerName: "cua_repl",
		Message:    `Allow Computer Use to use "Safari"?`,
	}
	raw, _ := json.Marshal(phoneproto.DesktopVoiceState{
		Token:    "lease-tok",
		Active:   true,
		Running:  true,
		Approval: &ap,
	})
	m.ReceiveDesktopVoice(p.Conn, raw, "")
	tt.Frame()
	if !tt.HasText(tr("Confirmation needed")) || !tt.HasText(tr("Allow")) || !tt.HasText(tr("Decline")) {
		t.Fatal("inline approval banner missing")
	}
	saveDesktopVoiceSnapshot(t, tt, "approval-light")

	tt.SetDark(true)
	tt.SetLocale("zh-Hans")
	tt.Advance(time.Second)
	saveDesktopVoiceSnapshot(t, tt, "approval-dark-zh")

	if err := tt.Click(tr("Allow")); err != nil {
		t.Fatalf("click Allow: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(*sent)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	if len(*sent) != 1 || (*sent)[0].Op != "respond" || !(*sent)[0].Allow {
		t.Fatalf("unexpected approval response: %+v", *sent)
	}
	mu.Unlock()

	// Reply banner appears when turn completes and can be dismissed.
	raw, _ = json.Marshal(phoneproto.DesktopVoiceState{
		Token:  "lease-tok",
		Active: true,
		Reply:  "已打开 Safari。",
	})
	m.ReceiveDesktopVoice(p.Conn, raw, "")
	tt.Frame()
	saveDesktopVoiceSnapshot(t, tt, "reply-dark-zh")
	if !tt.HasText("已打开 Safari。") {
		t.Fatal("reply banner missing")
	}
	if err := tt.Click(tr("Dismiss")); err != nil {
		t.Fatalf("click Dismiss: %v", err)
	}
	tt.Frame()
	if tt.HasText("已打开 Safari。") {
		t.Fatal("reply banner remained visible after dismiss")
	}
	tt.SetLocale("en")
	tt.SetDark(false)
}

func saveDesktopVoiceSnapshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, "desktop-voice-"+name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, tt.Image()); err != nil {
		t.Fatal(err)
	}
}
