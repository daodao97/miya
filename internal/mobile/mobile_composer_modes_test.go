package mobile

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
)

func composerApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	m := NewMobileApp()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	th := model.Thread{ID: 1, ServerID: "one", Agent: "claude-code", HistoryLoaded: true}
	m.State = phoneproto.State{Projects: []model.ProjectSnapshot{{Name: "P", Path: "/p", Current: true, Threads: []model.Thread{th}}},
		Agents: []phoneproto.AgentOptions{{Agent: "claude-code", Current: remote.SendOptions{Policy: "on-request"}, Models: []phoneproto.ModelOption{
			{Value: "", Label: "Default · Opus", DefaultEffort: "medium", Efforts: []string{"low", "medium", "high"}},
			{Value: "sonnet", Label: "Sonnet", DefaultEffort: "low", Efforts: []string{"low", "medium", "high"}},
		}}}}
	m.Router().Transition = ui.TransitionNone
	m.OpenThread(th)
	m.ShowThread(th)
	return m
}

func askCommand(m *App) interaction.Request {
	a := interaction.Request{ID: json.RawMessage(`"a1"`), ThreadID: "one", Method: "item/commandExecution/requestApproval", Category: interaction.Approval, Command: "go test ./..."}
	m.State.Approvals = []interaction.Request{a}
	m.Viewer.setApprovals(m.State.Approvals)
	ts := m.Viewer.threads()
	ts[0].Busy = true
	m.Viewer.SetThreads(ts)
	return a
}

func TestComposerAsksAnApproval(t *testing.T) {
	m := composerApp(t)
	askCommand(m)
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if !tt.HasText(tr("Allow once")) || !tt.HasText(tr("Deny")) || !tt.HasText("go test ./...") {
		t.Fatalf("the composer does not ask the approval: %v", tt.Texts())
	}
	if err := tt.Click(tr("Allow once")); err != nil {
		t.Fatal(err)
	}
	// Without a desktop the answer stops at the transport: it was given.
	if m.FormErrors["\"a1\""] != tr("Not connected to desktop") {
		t.Fatalf("allowing did not answer: %q", m.FormErrors)
	}
}

func TestComposerDeniesAndReplies(t *testing.T) {
	m := composerApp(t)
	askCommand(m)
	m.Draft = "use go vet instead"
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if _, ok := tt.Find(tr("Steer now")); ok {
		t.Fatal("a separate steer button shows while a request is asked")
	}
	if err := tt.Click(tr("Deny and reply")); err != nil {
		t.Fatal(err)
	}
	if m.FormErrors["\"a1\""] != tr("Not connected to desktop") {
		t.Fatalf("replying did not deny the request: %q", m.FormErrors)
	}
	if m.Draft != "" && m.SendErr == "" {
		t.Fatalf("the reply was not sent: draft %q", m.Draft)
	}
}

func TestComposerChoosesModelAndEffortInPlace(t *testing.T) {
	m := composerApp(t)
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if err := tt.Click(tr("Model settings")); err != nil {
		t.Fatal(err)
	}
	if m.compose != composeModels || m.Router().Path() == "/options" {
		t.Fatalf("the agent did not open the panel in place: mode %v, page %q", m.compose, m.Router().Path())
	}
	// The panel fades in.
	tt.Advance(time.Second)
	if _, ok := tt.Find(tr("Photo library")); !ok {
		t.Fatal("the panel does not offer the photo library")
	}
	// Tapping a model turns the wheel to it; resting there chooses it, and
	// the text comes back a moment later.
	if err := tt.Click("Sonnet"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if o := m.SendOptions("claude-code"); o.Model != "sonnet" || o.Effort != "low" {
		t.Fatalf("choosing a model: %+v", o)
	}
	tt.Advance(time.Second)
	if m.compose != composeText {
		t.Fatalf("the text did not come back after choosing: %v", m.compose)
	}
	if err := tt.Click(tr("Reasoning effort")); err != nil {
		t.Fatal(err)
	}
	if m.compose != composeEffort {
		t.Fatalf("the effort did not open its bar: %v", m.compose)
	}
	tt.Advance(time.Second)
	// Pressing near the end of the track chooses the highest level.
	track, ok := tt.Find(tr("Reasoning effort"))
	if !ok {
		t.Fatal("no effort track")
	}
	tt.ClickAt(track.X+track.W*0.95, track.Y+track.H/2)
	if o := m.SendOptions("claude-code"); o.Effort != "high" {
		t.Fatalf("choosing an effort: %+v", o)
	}
	tt.Advance(time.Second)
	if m.compose != composeText {
		t.Fatalf("the text did not come back after the effort: %v", m.compose)
	}
}

func TestEffortCodesAreDots(t *testing.T) {
	for _, e := range []string{"minimal", "low", "medium", "high", "xhigh", "max", ""} {
		for _, r := range effortCode(e) {
			if _, ok := dotGlyphs[r]; !ok {
				t.Errorf("effort %q reads %q, and %q has no dots", e, effortCode(e), r)
			}
		}
	}
}

// TestEffortWithTheAgentsDefault checks that an agent that names no default
// level, as Claude Code and pi, still offers its efforts: AUTO until one is
// chosen, then the one chosen.
func TestEffortWithTheAgentsDefault(t *testing.T) {
	m := composerApp(t)
	m.State.Agents = []phoneproto.AgentOptions{{Agent: "claude-code", Current: remote.SendOptions{Policy: "on-request"}, Models: []phoneproto.ModelOption{
		{Value: "claude-opus-5-5", Label: "Opus", Efforts: []string{"", "low", "medium", "high", "xhigh", "max"}},
	}}}
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if !tt.HasText(mobileEffortLabel("")) {
		t.Fatalf("the composer offers no effort for the agent's default: %v", tt.Texts())
	}
	if err := tt.Click(tr("Reasoning effort")); err != nil {
		t.Fatal(err)
	}
	if m.compose != composeEffort || m.effort.level != -1 {
		t.Fatalf("the bar did not open with no level lit: mode %v level %d", m.compose, m.effort.level)
	}
	track, _ := tt.Find(tr("Reasoning effort"))
	tt.ClickAt(track.X+track.W*0.95, track.Y+track.H/2)
	if o := m.SendOptions("claude-code"); o.Effort != "max" {
		t.Fatalf("choosing an effort: %+v", o)
	}
}

// TestEffortTapChoosesLevel checks that tapping the track near a level
// chooses it at once, and that the bar goes a moment after.
func TestEffortTapChoosesLevel(t *testing.T) {
	m := composerApp(t)
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if err := tt.Click(tr("Reasoning effort")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	track, ok := tt.Find(tr("Reasoning effort"))
	if !ok {
		t.Fatal("no track")
	}
	// Near the right of the track is High, of three levels.
	tt.ClickAt(track.X+track.W*0.9, track.Y+track.H/2)
	if o := m.SendOptions("claude-code"); o.Effort != "high" {
		t.Fatalf("tapping near High chose %+v", o)
	}
	tt.Advance(2 * choiceSettle)
	if m.compose != composeText {
		t.Fatalf("the bar did not go after a choice: %v", m.compose)
	}
}

// TestEffortSlidesWithAFinger checks that a finger sliding along the track
// chooses the levels it passes, and that the drawer does not move for it.
func TestEffortSlidesWithAFinger(t *testing.T) {
	m := composerApp(t)
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if err := tt.Click(tr("Reasoning effort")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	track, ok := tt.Find(tr("Reasoning effort"))
	if !ok {
		t.Fatal("no track")
	}
	y := track.Y + track.H/2
	tt.FingerDown(track.X+track.W*0.05, y)
	tt.Advance(120 * time.Millisecond)
	for x := track.X + track.W*0.05; x <= track.X+track.W*0.95; x += 6 {
		tt.FingerMove(x, y)
		tt.Advance(16 * time.Millisecond)
	}
	if m.effort.level != 2 {
		t.Fatalf("sliding to the right reached level %d, want 2", m.effort.level)
	}
	tt.FingerUp(track.X+track.W*0.95, y)
	if o := m.SendOptions("claude-code"); o.Effort != "high" {
		t.Fatalf("releasing chose %+v", o)
	}
	if m.DrawerOffset.X != 0 {
		t.Fatalf("the drawer moved %.1f for a finger on the effort track", m.DrawerOffset.X)
	}
}

// TestEffortHeldAtAnEndStaysOpen checks that a finger holding the track at
// its end, where the head can go no further, keeps the bar open.
func TestEffortHeldAtAnEndStaysOpen(t *testing.T) {
	m := composerApp(t)
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if err := tt.Click(tr("Reasoning effort")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	track, ok := tt.Find(tr("Reasoning effort"))
	if !ok {
		t.Fatal("no track")
	}
	y := track.Y + track.H/2
	x := track.X + track.W*0.05
	tt.FingerDown(x, y)
	tt.Advance(120 * time.Millisecond)
	for ; x <= track.X+track.W*0.98; x += 6 {
		tt.FingerMove(x, y)
		tt.Advance(16 * time.Millisecond)
	}
	// Held at the high end, still.
	for i := 0; i < 120; i++ {
		tt.Advance(16 * time.Millisecond)
	}
	if m.compose != composeEffort {
		t.Fatalf("holding at the end closed the bar: mode %v", m.compose)
	}
	tt.FingerUp(x, y)
}
