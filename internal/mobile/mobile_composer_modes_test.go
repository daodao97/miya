package mobile

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/imagepicker"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/uiruntime"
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
	m.Router().Transition = ui.PageNone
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

func TestComposerRecentPhotosLoadAndCanBeSelectedInPlace(t *testing.T) {
	m := composerApp(t)
	photo := filepath.Join(t.TempDir(), "photo.png")
	file, err := os.Create(photo)
	if err != nil {
		t.Fatal(err)
	}
	imagePixels := image.NewRGBA(image.Rect(0, 0, 32, 32))
	green := color.RGBA{R: 12, G: 220, B: 44, A: 255}
	draw.Draw(imagePixels, imagePixels.Bounds(), image.NewUniform(green), image.Point{}, draw.Src)
	err = png.Encode(file, imagePixels)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	m.recent.list = func(context.Context, imagepicker.RecentOptions) ([]imagepicker.Item, imagepicker.Access, error) {
		return []imagepicker.Item{{ID: "recent-photo", Thumbnail: photo}}, imagepicker.Full, nil
	}
	m.recent.export = func(_ context.Context, id string) (string, error) {
		if id != "recent-photo" {
			return "", fmt.Errorf("unexpected item ID %q", id)
		}
		file, err := os.CreateTemp(filepath.Dir(photo), "attachment-*.png")
		if err != nil {
			return "", err
		}
		defer file.Close()
		return file.Name(), png.Encode(file, imagePixels)
	}

	posts := make(chan func(), 4)
	previous := uiruntime.RunOnMain
	uiruntime.RunOnMain = func(f func()) { posts <- f }
	t.Cleanup(func() { uiruntime.RunOnMain = previous })
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	apply := func() {
		t.Helper()
		select {
		case f := <-posts:
			f()
			tt.Advance(time.Second)
		case <-time.After(3 * time.Second):
			t.Fatal("photo picker did not deliver its response")
		}
	}
	tap := func(label string) {
		t.Helper()
		bounds, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %q in %q", label, tt.Texts())
		}
		at := bounds.Center()
		tt.FingerDown(at)
		tt.FingerUp(at)
	}
	preview := func(label string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if bounds, ok := tt.Find(label); ok {
				at := bounds.Center()
				if tt.Image().RGBAAt(int(at.X), int(at.Y)) == green {
					return
				}
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("no photo pixels inside %q", label)
	}
	if err := tt.Click(tr("Model settings")); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.Find(tr("Attach photo")); ok {
		t.Fatal("recent photo was already visible before the library responded")
	}
	apply()
	preview(tr("Attach photo"))
	tap(tr("Attach photo"))
	apply()
	if len(m.Images) != 1 || m.compose != composeModels {
		t.Fatalf("tapping the photo did not attach it in place: images=%v mode=%v", m.Images, m.compose)
	}
	selected := fmt.Sprintf(tr("Remove attachment %d"), 1)
	preview(selected)
	tap(selected)
	if _, ok := tt.Find(tr("Attach photo")); !ok || len(m.Images) != 0 {
		t.Fatal("unselecting the photo did not reset its tile")
	}

	tap(tr("Attach photo"))
	apply()
	m.compose = composeText
	m.Refresh()
	tt.Advance(time.Second)
	stack := fmt.Sprintf(tr("%d attachments"), 1)
	preview(stack)

	m.BeginSend(m.ThreadRequest("send", m.Open), m.Images)
	tt.Advance(time.Second)
	if _, ok := tt.Find(stack); ok || len(m.Images) != 0 || len(m.Outbox) != 1 || len(m.Outbox[0].Message.Images) != 1 {
		t.Fatal("sending did not move the photo from the input to the pending message")
	}
	tap(tr("Model settings"))
	tt.Advance(time.Second)
	preview(tr("Attach photo"))
	if _, ok := tt.Find(selected); ok {
		t.Fatal("the sent photo is still selected in the attachment panel")
	}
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
	path := m.Router().Path()
	if err := tt.Click(tr("Model settings")); err != nil {
		t.Fatal(err)
	}
	if m.compose != composeModels || m.Router().Path() != path {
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
	tt.ClickAt(ui.Point{X: track.X + track.W*0.95, Y: track.Y + track.H/2})
	if o := m.SendOptions("claude-code"); o.Effort != "high" {
		t.Fatalf("choosing an effort: %+v", o)
	}
	tt.Advance(time.Second)
	if m.compose != composeText {
		t.Fatalf("the text did not come back after the effort: %v", m.compose)
	}
}

func TestEffortCodesAreDots(t *testing.T) {
	if got := effortCode("persistent"); got != "PERSISTENT" {
		t.Errorf("persistent is abbreviated to %q", got)
	}
	for _, e := range []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent", ""} {
		for _, r := range effortCode(e) {
			if _, ok := dotGlyphs[r]; !ok {
				t.Errorf("effort %q reads %q, and %q has no dots", e, effortCode(e), r)
			}
		}
	}
}

func TestEffortTrackWithSevenLevels(t *testing.T) {
	for _, tc := range []struct {
		name         string
		width, scale float32
		dark         bool
	}{
		{"light", 390, 1, false},
		{"dark", 390, 1, true},
		{"narrow", 360, 1.3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := composerApp(t)
			levels := []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}
			m.State.Agents = []phoneproto.AgentOptions{{
				Agent: catalog.Codex, Current: remote.SendOptions{Model: "gpt-6.3-astra", Effort: "low"},
				Models: []phoneproto.ModelOption{{Value: "gpt-6.3-astra", Efforts: levels, DefaultEffort: "medium"}},
			}}
			m.StartConversation("/p", catalog.Codex)
			tt := ui.NewTester(m.ViewRoot, tc.width, 844)
			defer tt.Close()
			tt.SetLocale("zh-Hans")
			tt.SetDark(tc.dark)
			tt.SetPreferences(ui.Preferences{TextScale: tc.scale})
			tt.SetExtendIntoSafeArea(true)
			tt.SetInsets(59, 0, 34, 0)
			tt.SetScale(3)
			if err := tt.Click(tr("Reasoning effort")); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			track, ok := tt.Find(tr("Reasoning effort"))
			if !ok {
				t.Fatal("no effort track")
			}
			saveVoiceSnapshot(t, tt, "effort-low-"+tc.name)
			step := track.W / float32(len(levels))
			if low := track.X + step/2; low > tc.width/3 {
				t.Errorf("first effort marker at %.1f, want it in the left third", low)
			}
			for i, effort := range levels {
				tt.ClickAt(ui.Point{X: track.X + (float32(i)+0.5)*step, Y: track.Center().Y})
				tt.Advance(32 * time.Millisecond)
				if got := m.SendOptions(catalog.Codex).Effort; got != effort {
					t.Fatalf("marker %d selected %q, want %q", i, got, effort)
				}
				if after, ok := tt.Find(tr("Reasoning effort")); !ok || after != track {
					t.Fatalf("switching to %q moved the track from %v to %v", effort, track, after)
				}
			}
			saveVoiceSnapshot(t, tt, "effort-persistent-"+tc.name)
			tt.Advance(time.Second)
			saveVoiceSnapshot(t, tt, "composer-persistent-"+tc.name)
			label, ok := tt.Find(mobileEffortLabel("persistent"))
			button, found := tt.Find(tr("Reasoning effort"))
			send, _ := tt.Find(tr("Send"))
			editor, _ := tt.Find(tr("Message"))
			if !ok || !found || label.X < button.X || label.X+label.W > button.X+button.W {
				t.Errorf("persistent label %v does not fit its button %v", label, button)
			}
			if editor.W < m.Font(100) || editor.X+editor.W > button.X || button.X+button.W > send.X || send.X+send.W > tc.width {
				t.Errorf("persistent crowds the composer: editor %v, effort %v, send %v", editor, button, send)
			}
		})
	}
}

func TestEffortFlowHeadCurvesWithCapsule(t *testing.T) {
	trackRect := ui.Rect{X: 100, Y: 700, W: 260, H: 44}
	centerY := trackRect.Y + trackRect.H/2
	if got := effortHeadInset(trackRect, centerY); got != 0 {
		t.Fatalf("center inset = %.3f, want 0", got)
	}
	if got := effortHeadInset(ui.Rect{W: 100, H: 0}, 0); got != 0 {
		t.Fatalf("zero-height inset = %.3f, want 0", got)
	}
	prev := float32(0)
	for _, dy := range []float32{4, 10, 16, 19} {
		top := effortHeadInset(trackRect, centerY-dy)
		bot := effortHeadInset(trackRect, centerY+dy)
		if top != bot {
			t.Fatalf("inset at dy=%.1f is asymmetric: top=%.3f bot=%.3f", dy, top, bot)
		}
		if top <= prev || top >= trackRect.H/2 {
			t.Fatalf("inset at dy=%.1f = %.3f, want strictly increasing within (%.3f, %.3f)", dy, top, prev, trackRect.H/2)
		}
		prev = top
	}

	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := composerApp(t)
			m.State.Agents = []phoneproto.AgentOptions{{
				Agent: catalog.Antigravity, Current: remote.SendOptions{Model: "gemini-4-neon", Effort: "medium"},
				Models: []phoneproto.ModelOption{{Value: "gemini-4-neon", Efforts: []string{"low", "medium", "high"}, DefaultEffort: "medium"}},
			}}
			m.StartConversation("/p", catalog.Antigravity)
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetLocale("zh-Hans")
			tt.SetDark(tc.dark)
			tt.SetExtendIntoSafeArea(true)
			tt.SetInsets(59, 0, 34, 0)
			tt.SetScale(3)
			if err := tt.Click(tr("Reasoning effort")); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			saveVoiceSnapshot(t, tt, "effort-medium-"+tc.name)

			track, ok := tt.Find(tr("Reasoning effort"))
			if !ok {
				t.Fatal("no effort track")
			}
			tt.ClickAt(ui.Point{X: track.X + track.W*0.95, Y: track.Center().Y})
			tt.Advance(32 * time.Millisecond)
			saveVoiceSnapshot(t, tt, "effort-high-"+tc.name)

			// Verify the rendered flow's right edge bows outward at the vertical
			// center and pulls back at the top and bottom rows to match the capsule.
			img := tt.Image()
			const scale = 3
			bg := img.RGBAAt(int((track.X+2)*scale), int((track.Y+1)*scale))
			bgLuma := int(bg.R) + int(bg.G) + int(bg.B)
			isInk := func(c color.RGBA) bool {
				luma := int(c.R) + int(c.G) + int(c.B)
				if tc.dark {
					return luma > bgLuma+120
				}
				return luma < bgLuma-120
			}
			rightmost := func(y0, y1 float32) int {
				best := -1
				xMin := int((track.X + track.W*0.5) * scale)
				xMax := int((track.X + track.W) * scale)
				for y := int(y0 * scale); y <= int(y1*scale); y++ {
					for x := xMax; x >= xMin; x-- {
						if isInk(img.RGBAAt(x, y)) {
							if x > best {
								best = x
							}
							break
						}
					}
				}
				return best
			}
			pitch := track.H / 14
			midX := rightmost(track.Center().Y-pitch, track.Center().Y+pitch)
			topX := rightmost(track.Y+pitch*0.7, track.Y+pitch*1.3)
			botX := rightmost(track.Y+track.H-pitch*1.3, track.Y+track.H-pitch*0.7)
			if midX < 0 || topX < 0 || botX < 0 {
				t.Fatalf("missing rendered flow pixels: top=%d mid=%d bot=%d", topX, midX, botX)
			}
			// Top and bottom rows should pull back by ~10pt (~30px at 3x) relative
			// to the center row.
			if midX-topX < 18 || midX-botX < 18 {
				t.Fatalf("effort head is too flat: top=%d mid=%d bot=%d (want top/bot pulled back >= 18px)", topX, midX, botX)
			}
		})
	}
}

func TestComposerHidesEffortForOrchestratorWithSavedLevel(t *testing.T) {
	m := composerApp(t)
	const orchestrator = "gemini-pro-orchestrator-neon"
	th := m.Viewer.Current()
	th.Agent = catalog.Antigravity
	m.State.Projects[0].Threads[0] = th
	m.Viewer.SetThreads([]model.Thread{th})
	m.State.Agents = []phoneproto.AgentOptions{{Agent: th.Agent, Models: []phoneproto.ModelOption{
		{Value: "gemini-4-neon", Label: "Gemini 4 Neon", Efforts: []string{"", "low", "medium", "high", "xhigh"}},
		{Value: orchestrator, Label: "Orchestrator (Neon)", Efforts: []string{""}},
	}}}
	m.Options = map[string]remote.SendOptions{th.Agent: {Model: orchestrator, Effort: "medium"}}
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if _, ok := tt.Find(tr("Reasoning effort")); ok {
		t.Fatal("composer still offers a reasoning effort for Orchestrator")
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
	tt.ClickAt(ui.Point{X: track.X + track.W*0.95, Y: track.Y + track.H/2})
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
	tt.ClickAt(ui.Point{X: track.X + track.W*0.9, Y: track.Y + track.H/2})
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
	tt.FingerDown(ui.Point{X: track.X + track.W*0.05, Y: y})
	tt.Advance(120 * time.Millisecond)
	for x := track.X + track.W*0.05; x <= track.X+track.W*0.95; x += 6 {
		tt.FingerMove(ui.Point{X: x, Y: y})
		tt.Advance(16 * time.Millisecond)
	}
	if m.effort.level != 2 {
		t.Fatalf("sliding to the right reached level %d, want 2", m.effort.level)
	}
	tt.FingerUp(ui.Point{X: track.X + track.W*0.95, Y: y})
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
	tt.FingerDown(ui.Point{X: x, Y: y})
	tt.Advance(120 * time.Millisecond)
	for ; x <= track.X+track.W*0.98; x += 6 {
		tt.FingerMove(ui.Point{X: x, Y: y})
		tt.Advance(16 * time.Millisecond)
	}
	// Held at the high end, still.
	for i := 0; i < 120; i++ {
		tt.Advance(16 * time.Millisecond)
	}
	if m.compose != composeEffort {
		t.Fatalf("holding at the end closed the bar: mode %v", m.compose)
	}
	tt.FingerUp(ui.Point{X: x, Y: y})
}

// TestEffortFlowPaintsAndAnimates checks that the effort track paints the
// dot-matrix flow, animates across frames, flows faster at higher effort,
// and settles its head onto the chosen level when released.
func TestEffortFlowPaintsAndAnimates(t *testing.T) {
	m := composerApp(t)
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if err := tt.Click(tr("Reasoning effort")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	track, ok := tt.Find(tr("Reasoning effort"))
	if !ok {
		t.Fatal("no track")
	}
	if m.effort.width <= 0 {
		t.Fatalf("effort track did not paint: width=%.1f", m.effort.width)
	}
	if !tt.FrameRequested() {
		t.Fatal("effort flow did not request animation frames")
	}

	// Render and verify pixels inside the track are not all identical background.
	img := tt.Image()
	x0, y0 := int(track.X)+2, int(track.Y)+2
	x1, y1 := int(track.X+track.W)-2, int(track.Y+track.H)-2
	first := img.RGBAAt(x0, y0)
	distinct := false
	for y := y0; y < y1 && !distinct; y++ {
		for x := x0; x < x1; x++ {
			if img.RGBAAt(x, y) != first {
				distinct = true
				break
			}
		}
	}
	if !distinct {
		t.Fatalf("effort track painted uniform color %v with no dots", first)
	}

	// Hold at Low and measure flow travel.
	y := track.Y + track.H/2
	lowX := track.X + track.W*0.1
	tt.FingerDown(ui.Point{X: lowX, Y: y})
	tt.Advance(32 * time.Millisecond)
	t0 := m.effort.travel
	for i := 0; i < 6; i++ {
		tt.Advance(16 * time.Millisecond)
	}
	lowDelta := m.effort.travel - t0
	if lowDelta <= 0 {
		t.Fatalf("effort flow did not advance at low level: delta=%.3f", lowDelta)
	}

	// Drag to High and measure flow travel: higher effort flows faster.
	highX := track.X + track.W*0.95
	tt.FingerMove(ui.Point{X: highX, Y: y})
	tt.Advance(32 * time.Millisecond)
	t1 := m.effort.travel
	for i := 0; i < 6; i++ {
		tt.Advance(16 * time.Millisecond)
	}
	highDelta := m.effort.travel - t1
	if highDelta <= lowDelta*2 {
		t.Fatalf("higher effort did not flow faster: lowDelta=%.3f highDelta=%.3f", lowDelta, highDelta)
	}

	// Drag partway between levels and release: head settles onto the chosen level.
	midOffX := track.X + track.W*0.35
	tt.FingerMove(ui.Point{X: midOffX, Y: y})
	tt.Advance(16 * time.Millisecond)
	tt.FingerUp(ui.Point{X: midOffX, Y: y})
	tt.Advance(16 * time.Millisecond)
	if m.effort.value != float64(m.effort.level) {
		t.Fatalf("released head did not settle onto level %d: value=%.3f", m.effort.level, m.effort.value)
	}
}

func TestModelWheelSnapsAfterTouchDrag(t *testing.T) {
	m := composerApp(t)
	m.State.Agents = []phoneproto.AgentOptions{{Agent: "claude-code", Current: remote.SendOptions{Policy: "on-request"}, Models: []phoneproto.ModelOption{
		{Value: "", Label: "Not set", Efforts: []string{"low", "high"}},
		{Value: "gemini-4-neon", Label: "Gemini 4 Neon", DefaultEffort: "high", Efforts: []string{"low", "medium", "high", "xhigh"}},
		{Value: "gemini-4-carbon", Label: "Gemini 4 Carbon", DefaultEffort: "medium", Efforts: []string{"low", "medium", "high"}},
	}}}
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if err := tt.Click(tr("Model settings")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)

	first, ok := tt.Find("Not set")
	if !ok {
		t.Fatal("missing first model in wheel")
	}
	second, ok := tt.Find("Gemini 4 Neon")
	if !ok {
		t.Fatal("missing second model in wheel")
	}
	step := (second.X + second.W/2) - (first.X + first.W/2)
	if step <= 0 {
		t.Fatalf("unexpected wheel item spacing: %.1f", step)
	}

	// Drag slowly past halfway toward "Gemini 4 Neon" and release without a fling.
	// Account for touchSlop (8 DIP) before panning begins.
	y := first.Y + first.H/2
	x0 := first.X + first.W/2
	tt.FingerDown(ui.Point{X: x0, Y: y})
	tt.Advance(16 * time.Millisecond)
	drag := step*0.65 + 16
	for moved := float32(6); moved <= drag; moved += 6 {
		tt.FingerMove(ui.Point{X: x0 - moved, Y: y})
		tt.Advance(40 * time.Millisecond)
	}
	// Hold briefly before lifting so the release has zero fling velocity.
	tt.Advance(120 * time.Millisecond)
	tt.FingerUp(ui.Point{X: x0 - drag, Y: y})
	// Let the settle delay and snap spring finish, before wheelCloseSettle closes the panel.
	tt.Advance(700 * time.Millisecond)
	chosen, ok := tt.Find("Gemini 4 Neon")
	if !ok {
		t.Fatal("missing snapped model in wheel")
	}
	if center := chosen.X + chosen.W/2; center < 195-3 || center > 195+3 {
		t.Fatalf("snapped model center = %.2f, want ~195 (wheel X = %.2f)", center, m.wheel.scroll.X())
	}
	if o := m.SendOptions("claude-code"); o.Model != "gemini-4-neon" || o.Effort != "high" {
		t.Fatalf("snapped selection = %+v, want gemini-4-neon/high", o)
	}
	// Panel should remain open past the old 900ms pause so the user can keep sliding.
	tt.Advance(time.Second)
	if m.compose != composeModels {
		t.Fatalf("panel closed too quickly after snapping: mode %v", m.compose)
	}
	tt.Advance(wheelCloseSettle)
	if m.compose != composeText {
		t.Fatalf("panel did not return to text after snapping: mode %v", m.compose)
	}
}

func TestModelWheelAllowsContinuingToSlideAfterPause(t *testing.T) {
	m := composerApp(t)
	m.State.Agents = []phoneproto.AgentOptions{{Agent: "claude-code", Current: remote.SendOptions{Policy: "on-request"}, Models: []phoneproto.ModelOption{
		{Value: "", Label: "Not set", Efforts: []string{"low", "high"}},
		{Value: "gemini-4-neon", Label: "Gemini 4 Neon", DefaultEffort: "high", Efforts: []string{"low", "medium", "high", "xhigh"}},
		{Value: "gemini-4-carbon", Label: "Gemini 4 Carbon", DefaultEffort: "medium", Efforts: []string{"low", "medium", "high"}},
	}}}
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if err := tt.Click(tr("Model settings")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)

	first, ok := tt.Find("Not set")
	if !ok {
		t.Fatal("missing first model in wheel")
	}
	second, ok := tt.Find("Gemini 4 Neon")
	if !ok {
		t.Fatal("missing second model in wheel")
	}
	step := (second.X + second.W/2) - (first.X + first.W/2)
	y := first.Y + first.H/2
	dragStep := func(x0 float32) {
		t.Helper()
		tt.FingerDown(ui.Point{X: x0, Y: y})
		tt.Advance(16 * time.Millisecond)
		drag := step*0.65 + 16
		for moved := float32(6); moved <= drag; moved += 6 {
			tt.FingerMove(ui.Point{X: x0 - moved, Y: y})
			tt.Advance(40 * time.Millisecond)
		}
		tt.Advance(120 * time.Millisecond)
		tt.FingerUp(ui.Point{X: x0 - drag, Y: y})
	}

	// First slide to Gemini 4 Neon, then pause ~1.5s as if reading the name.
	dragStep(first.X + first.W/2)
	tt.Advance(700 * time.Millisecond)
	if o := m.SendOptions("claude-code"); o.Model != "gemini-4-neon" {
		t.Fatalf("first slide selected %+v, want gemini-4-neon", o)
	}
	tt.Advance(1500 * time.Millisecond)
	if m.compose != composeModels {
		t.Fatalf("panel closed while pausing before a second slide: mode %v", m.compose)
	}

	// Touching and holding past the original close deadline must cancel auto-close
	// and allow sliding onto Gemini 4 Carbon.
	neon, ok := tt.Find("Gemini 4 Neon")
	if !ok {
		t.Fatal("missing Gemini 4 Neon before second slide")
	}
	x0 := neon.X + neon.W/2
	tt.FingerDown(ui.Point{X: x0, Y: y})
	tt.Advance(1500 * time.Millisecond)
	if m.compose != composeModels {
		t.Fatalf("panel closed while holding the wheel: mode %v", m.compose)
	}
	drag := step*0.65 + 16
	for moved := float32(6); moved <= drag; moved += 6 {
		tt.FingerMove(ui.Point{X: x0 - moved, Y: y})
		tt.Advance(40 * time.Millisecond)
	}
	tt.Advance(120 * time.Millisecond)
	tt.FingerUp(ui.Point{X: x0 - drag, Y: y})
	tt.Advance(700 * time.Millisecond)
	if o := m.SendOptions("claude-code"); o.Model != "gemini-4-carbon" || o.Effort != "medium" {
		t.Fatalf("second slide selected %+v, want gemini-4-carbon/medium", o)
	}
	if m.compose != composeModels {
		t.Fatalf("panel closed immediately after second slide: mode %v", m.compose)
	}
	tt.Advance(wheelCloseSettle + 100*time.Millisecond)
	if m.compose != composeText {
		t.Fatalf("panel did not return to text after wheelCloseSettle: mode %v", m.compose)
	}
}

func TestModelWheelSnapsBackWhenReleasedBeforeHalfway(t *testing.T) {
	m := composerApp(t)
	m.State.Agents = []phoneproto.AgentOptions{{Agent: "claude-code", Current: remote.SendOptions{Policy: "on-request"}, Models: []phoneproto.ModelOption{
		{Value: "", Label: "Not set", Efforts: []string{"low", "high"}},
		{Value: "gemini-4-neon", Label: "Gemini 4 Neon", DefaultEffort: "high", Efforts: []string{"low", "medium", "high", "xhigh"}},
	}}}
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if err := tt.Click(tr("Model settings")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)

	first, ok := tt.Find("Not set")
	if !ok {
		t.Fatal("missing first model in wheel")
	}
	second, ok := tt.Find("Gemini 4 Neon")
	if !ok {
		t.Fatal("missing second model in wheel")
	}
	step := (second.X + second.W/2) - (first.X + first.W/2)
	y := first.Y + first.H/2
	x0 := first.X + first.W/2
	tt.FingerDown(ui.Point{X: x0, Y: y})
	tt.Advance(16 * time.Millisecond)
	drag := step * 0.35
	for moved := float32(6); moved <= drag; moved += 6 {
		tt.FingerMove(ui.Point{X: x0 - moved, Y: y})
		tt.Advance(40 * time.Millisecond)
	}
	// Hold briefly before lifting so the release has zero fling velocity.
	tt.Advance(120 * time.Millisecond)
	tt.FingerUp(ui.Point{X: x0 - drag, Y: y})
	tt.Advance(700 * time.Millisecond)
	if got := m.wheel.scroll.X(); got > 0.5 || got < -0.5 {
		t.Fatalf("wheel stayed off-center at %.2f instead of snapping back to 0", got)
	}
	if o := m.SendOptions("claude-code"); o.Model != "" {
		t.Fatalf("selection changed unexpectedly: %+v", o)
	}
	if m.compose != composeModels {
		t.Fatalf("panel closed when snapping back to the current choice: mode %v", m.compose)
	}
}

func TestModelWheelSnapsAfterTouchFling(t *testing.T) {
	m := composerApp(t)
	m.State.Agents = []phoneproto.AgentOptions{{Agent: "claude-code", Current: remote.SendOptions{Policy: "on-request"}, Models: []phoneproto.ModelOption{
		{Value: "", Label: "Not set", Efforts: []string{"low", "high"}},
		{Value: "gemini-4-neon", Label: "Gemini 4 Neon", DefaultEffort: "high", Efforts: []string{"low", "medium", "high", "xhigh"}},
		{Value: "gemini-4-carbon", Label: "Gemini 4 Carbon", DefaultEffort: "medium", Efforts: []string{"low", "medium", "high"}},
	}}}
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if err := tt.Click(tr("Model settings")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)

	first, ok := tt.Find("Not set")
	if !ok {
		t.Fatal("missing first model in wheel")
	}
	second, ok := tt.Find("Gemini 4 Neon")
	if !ok {
		t.Fatal("missing second model in wheel")
	}
	step := (second.X + second.W/2) - (first.X + first.W/2)
	y := first.Y + first.H/2
	x0 := first.X + first.W/2
	// Flick fast enough to fling past the first item, then let deceleration and snap finish.
	tt.FingerDown(ui.Point{X: x0, Y: y})
	tt.Advance(16 * time.Millisecond)
	for i := 1; i <= 5; i++ {
		tt.FingerMove(ui.Point{X: x0 - float32(i*12), Y: y})
		tt.Advance(16 * time.Millisecond)
	}
	tt.FingerUp(ui.Point{X: x0 - 60, Y: y})
	tt.Advance(wheelCloseSettle + 3*time.Second)
	if m.compose != composeText {
		t.Fatalf("flung wheel never settled and closed: mode %v, X=%.2f (step=%.2f)", m.compose, m.wheel.scroll.X(), step)
	}
	if o := m.SendOptions("claude-code"); o.Model == "" {
		t.Fatalf("flung wheel did not select a model: %+v", o)
	}
	// Verify the final scroll position landed on a choice mark (within 0.5 DIP).
	if m.wheel.scroll.X() < step-0.5 {
		t.Fatalf("flung wheel stopped short at %.2f (step %.2f)", m.wheel.scroll.X(), step)
	}
}

func TestModelWheelResetsWhenSwitchingAgentInPanel(t *testing.T) {
	m := composerApp(t)
	m.Open = 0
	m.NewAgent = "claude-code"
	m.State.Agents = []phoneproto.AgentOptions{
		{Agent: "claude-code", Descriptor: catalog.For("claude-code"), Current: remote.SendOptions{Policy: "on-request"}, Models: []phoneproto.ModelOption{
			{Value: "", Label: "Not set", Efforts: []string{"low", "high"}},
			{Value: "sonnet", Label: "Sonnet", DefaultEffort: "low", Efforts: []string{"low", "high"}},
		}},
		{Agent: catalog.Antigravity, Descriptor: catalog.For(catalog.Antigravity), Current: remote.SendOptions{Model: "gemini-4-neon", Effort: "high", Policy: "on-request"}, Models: []phoneproto.ModelOption{
			{Value: "", Label: "Not set", Efforts: []string{"low", "high"}},
			{Value: "gemini-4-neon", Label: "Gemini 4 Neon", DefaultEffort: "high", Efforts: []string{"low", "medium", "high", "xhigh"}},
		}},
	}
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if err := tt.Click(tr("Model settings")); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)

	// Switch to Antigravity inside the open panel; the wheel should align
	// Antigravity's current model ("Gemini 4 Neon") to the center pointer,
	// not stay at Claude's X=0.
	if err := tt.Click(catalog.For(catalog.Antigravity).Name); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	second, ok := tt.Find("Gemini 4 Neon")
	if !ok {
		t.Fatal("missing Gemini 4 Neon in wheel")
	}
	if m.wheel.scroll.X() <= 0 {
		t.Fatalf("after switching agent, wheel stayed at X = %.2f", m.wheel.scroll.X())
	}
	// The composer is horizontally centered on the 390 DIP screen, so the
	// chosen model's center should sit directly over the center pointer.
	center := second.X + second.W/2
	if center < 195-3 || center > 195+3 {
		t.Fatalf("after switching agent, Gemini 4 Neon center = %.2f, want ~195 (wheel X = %.2f)", center, m.wheel.scroll.X())
	}
}

func TestComposerHidesSteerWhileBlockingQuestionWaits(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := composerApp(t)
			th := m.Viewer.Current()
			th.Agent = catalog.Antigravity
			th.Busy = true
			m.State.Projects[0].Threads[0] = th
			m.Viewer.SetThreads([]model.Thread{th})
			m.Draft = "先帮我核对一下 limit"
			ask := interaction.Request{
				ID:       json.RawMessage(`"antigravity:q1"`),
				Agent:    catalog.Antigravity,
				Category: interaction.Questions,
				Method:   "elicitation/create",
				ThreadID: th.ServerID,
				Message:  "The agent has a question.",
				Questions: []interaction.Question{{
					ID:       "q1",
					Question: "接下来希望怎么处理这个问题？",
					Options:  []interaction.Option{{Label: "只读排查"}, {Label: "直接修复"}},
				}},
			}
			m.State.Approvals = []interaction.Request{ask}
			m.Viewer.setApprovals(m.State.Approvals)

			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetLocale("zh-Hans")
			tt.SetDark(tc.dark)
			tt.SetExtendIntoSafeArea(true)
			tt.SetInsets(59, 0, 34, 0)
			tt.SetScale(3)
			tt.Advance(200 * time.Millisecond)

			saveVoiceSnapshot(t, tt, "composer-blocking-question-"+tc.name)
			if _, ok := tt.Find(tr("Steer now")); ok {
				t.Fatal("Steer button shown while a blocking question is pending")
			}
			if _, ok := tt.Find(tr("Add to queue")); !ok {
				t.Fatalf("Add to queue button missing while blocking question is pending: %v", tt.Texts())
			}

			// Answering/skipping the question restores Steer while still busy.
			m.State.Approvals = nil
			m.Viewer.setApprovals(nil)
			m.Refresh()
			tt.Advance(200 * time.Millisecond)
			if _, ok := tt.Find(tr("Steer now")); !ok {
				t.Fatalf("Steer button did not reappear after clearing blocking question: %v", tt.Texts())
			}

			// Non-blocking async questions must still allow Steer.
			asyncAsk := ask
			asyncAsk.Async = true
			m.State.Approvals = []interaction.Request{asyncAsk}
			m.Viewer.setApprovals(m.State.Approvals)
			m.Refresh()
			tt.Advance(200 * time.Millisecond)
			if _, ok := tt.Find(tr("Steer now")); !ok {
				t.Fatalf("Steer button hidden for non-blocking async question: %v", tt.Texts())
			}
		})
	}
}

func TestDenyAndReplyOrdersRespondBeforeSendOnWire(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	_, _ = runMainPump(t)
	m := composerApp(t)
	askCommand(m)
	m.Draft = "use go vet instead"
	clientSide, serverSide := net.Pipe()
	client, server := remote.NewPipeConn(clientSide), remote.NewPipeConn(serverSide)
	m.Conn = client
	t.Cleanup(func() { client.Close(); server.Close() })

	ops := make(chan string, 4)
	go func() {
		for i := 0; i < 2; i++ {
			var r remote.Request
			if err := server.Receive(&r); err != nil {
				return
			}
			ops <- r.Op
		}
	}()

	tt := ui.NewTester(m.ViewRoot, 390, 750)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click(tr("Deny and reply")); err != nil {
		t.Fatal(err)
	}

	got := make([]string, 0, 2)
	deadline := time.After(2 * time.Second)
	for len(got) < 2 {
		select {
		case op := <-ops:
			got = append(got, op)
		case <-deadline:
			t.Fatalf("timed out waiting for wire requests, got %v", got)
		}
	}
	if got[0] != "respond" || got[1] != "send" {
		t.Fatalf("wire order = %v, want [respond send]", got)
	}
}
