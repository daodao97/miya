package integration

import (
	"encoding/json"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/interaction"
	"miya/internal/remote"
	"miya/internal/widgets"
	"miya/locales"
)

func TestApprovalCardDoesNotFlickerOnStateUpdates(t *testing.T) {
	app, tt := testApp(t)
	tt.SetScale(2)
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	c := app.C.(*controller.Controller)
	th := model.Thread{
		ID: 1, Agent: appmodel.AgentCodex, ServerID: "s-1", Title: "Remote deployment",
		Busy: true, StartedAtMs: time.Now().Add(-5 * time.Minute).UnixMilli(),
		LastOutputAtMs: time.Now().UnixMilli(), HistoryLoaded: true, Loaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "Deploy build to mac-mini"},
			{ID: 2, Role: "assistant", Content: "Uploading package parts…", Status: "inProgress"},
		},
	}
	c.SetThreads([]model.Thread{th})
	c.SetActive(th.ID)
	app.Panel().Visible = false

	scope := interaction.ScopeKey("remote_work", th.ID, "ws-mini", "/Users/daodao/Documents/Codex/2026-10-09/go", "write")
	c.AskUserScoped(th, "Remote write on mac-mini",
		"/Users/daodao/Documents/Codex/2026-10-09/go\nProject-relative path: .miya-install-0ff2cf4b.part2\nNew content: 4150000 bytes",
		scope)

	// Let initial Reveal entrance settle completely.
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	allowRect, ok := tt.Find("Allow once")
	if !ok {
		t.Fatalf("missing Allow once button: %q", tt.Texts())
	}
	alwaysRect, ok := tt.Find("Always allow in this conversation")
	if !ok {
		t.Fatalf("missing Always allow in this conversation button: %q", tt.Texts())
	}
	denyRect, ok := tt.Find("Deny")
	if !ok {
		t.Fatalf("missing Deny button: %q", tt.Texts())
	}

	// Capture baseline pixels of the Allow once button after entrance settled.
	baseImg := tt.Image()
	sampleRegion := func(img *image.RGBA, r ui.Rect) []uint8 {
		x0, y0 := int(r.X*2)+4, int(r.Y*2)+4
		x1, y1 := int((r.X+r.W)*2)-4, int((r.Y+r.H)*2)-4
		if x1 <= x0 || y1 <= y0 {
			return nil
		}
		var out []uint8
		for y := y0; y < y1; y += 2 {
			for x := x0; x < x1; x += 2 {
				px := img.RGBAAt(x, y)
				out = append(out, px.R, px.G, px.B, px.A)
			}
		}
		return out
	}
	basePixels := sampleRegion(baseImg, allowRect)
	if len(basePixels) == 0 {
		t.Fatal("empty baseline sample for Allow once button")
	}

	// Simulate streaming updates, 1-second timer ticks, app.Bump(), and
	// repeated SetApprovals slices — previously each Bump replayed Reveal
	// (dropping opacity to ~0 and shifting Y by +6px).
	for i := 0; i < 6; i++ {
		app.Bump()
		curApprovals := append([]interaction.Request(nil), c.Approvals()...)
		c.SetApprovals(curApprovals)
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
		tt.Frame()

		nextAllow, ok := tt.Find("Allow once")
		if !ok {
			t.Fatalf("iteration %d: Allow once disappeared", i)
		}
		nextAlways, ok := tt.Find("Always allow in this conversation")
		if !ok {
			t.Fatalf("iteration %d: Always allow disappeared", i)
		}
		nextDeny, ok := tt.Find("Deny")
		if !ok {
			t.Fatalf("iteration %d: Deny disappeared", i)
		}
		if math.Abs(float64(nextAllow.Y-allowRect.Y)) > 0.5 ||
			math.Abs(float64(nextAlways.Y-alwaysRect.Y)) > 0.5 ||
			math.Abs(float64(nextDeny.Y-denyRect.Y)) > 0.5 {
			t.Fatalf("iteration %d: approval card shifted vertically (flicker): allow=%.2f->%.2f always=%.2f->%.2f deny=%.2f->%.2f",
				i, allowRect.Y, nextAllow.Y, alwaysRect.Y, nextAlways.Y, denyRect.Y, nextDeny.Y)
		}
		nextPixels := sampleRegion(tt.Image(), nextAllow)
		diff := 0
		for j := range basePixels {
			d := int(basePixels[j]) - int(nextPixels[j])
			if d < 0 {
				d = -d
			}
			if d > 2 {
				diff++
			}
		}
		if diff > 0 {
			t.Fatalf("iteration %d: approval button pixels changed (%d/%d channels differed) — card flickered on Bump", i, diff, len(basePixels))
		}
	}
}

func TestScopedApprovalAlwaysAllowInThisConversation(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	th1 := model.Thread{ID: 1, Agent: appmodel.AgentCodex, ServerID: "s-1", Title: "Deploy", HistoryLoaded: true, Loaded: true}
	th2 := model.Thread{ID: 2, Agent: appmodel.AgentCodex, ServerID: "s-2", Title: "Other", HistoryLoaded: true, Loaded: true}
	c.SetThreads([]model.Thread{th1, th2})
	c.SetActive(th1.ID)

	writeScope := interaction.ScopeKey("remote_work", th1.ID, "ws-mini", "/proj/go", "write")
	runScope := interaction.ScopeKey("remote_work", th1.ID, "ws-mini", "/proj/go", "run")
	otherThreadScope := interaction.ScopeKey("remote_work", th2.ID, "ws-mini", "/proj/go", "write")

	// 1. Allow once does NOT create a session grant.
	_, ch1 := c.AskUserScoped(th1, "Remote write on mac-mini", "/proj/go\nProject-relative path: part1", writeScope)
	tt.Frame()
	if !tt.HasText("Always allow in this conversation") || !tt.HasText("Allow once") {
		t.Fatalf("missing expected actions: %q", tt.Texts())
	}
	if err := tt.Click("Allow once"); err != nil {
		t.Fatal(err)
	}
	if !<-ch1 {
		t.Fatal("Allow once did not approve request")
	}
	if c.RememberedApprovalScope(writeScope) {
		t.Fatal("Allow once created a session grant")
	}

	// 2. Always allow approves live card, auto-approves queued sibling with
	// same scope, remembers scope, and leaves different-scope cards pending.
	_, ch2 := c.AskUserScoped(th1, "Remote write on mac-mini", "/proj/go\nProject-relative path: part2", writeScope)
	_, ch3 := c.AskUserScoped(th1, "Remote write on mac-mini", "/proj/go\nProject-relative path: part3", writeScope)
	_, chRun := c.AskUserScoped(th1, "Remote run on mac-mini", "/proj/go\nCommand: [\"go\",\"build\"]", runScope)
	tt.Frame()
	if err := tt.Click("Always allow in this conversation"); err != nil {
		t.Fatal(err)
	}
	if !<-ch2 || !<-ch3 {
		t.Fatal("Always allow did not approve both the live request and queued sibling")
	}
	if !c.RememberedApprovalScope(writeScope) {
		t.Fatal("write scope was not remembered")
	}
	if c.RememberedApprovalScope(runScope) || c.RememberedApprovalScope(otherThreadScope) {
		t.Fatal("session grant exceeded its scope")
	}
	if len(c.Approvals()) != 1 || c.Approvals()[0].Reason != "Remote run on mac-mini" {
		t.Fatalf("different-scope run card should remain pending, got: %+v", c.Approvals())
	}
	// Clean up run card via Deny.
	c.Answer(c.Approvals()[0], interaction.Response{Action: interaction.Decline})
	if <-chRun {
		t.Fatal("declined run card was approved")
	}

	// 3. Unscoped AskUser does NOT show Always allow and rejects Remember.
	_, chUnscoped := c.AskUser(th1, "Create automation", "Daily check")
	tt.Frame()
	if tt.HasText("Always allow in this conversation") {
		t.Fatalf("unscoped approval showed Always allow: %q", tt.Texts())
	}
	pending := c.Approvals()[0]
	forged := pending
	forged.AllowSession = true
	c.Answer(forged, interaction.Response{Action: interaction.Allow, Remember: true})
	if len(c.Approvals()) != 1 {
		t.Fatal("forged Remember approved an unscoped request")
	}
	c.Answer(pending, interaction.Response{Action: interaction.Decline})
	if <-chUnscoped {
		t.Fatal("declined unscoped card was approved")
	}
}

func TestPhoneApprovalAlwaysAllowInThisConversation(t *testing.T) {
	c := testController()
	th := model.Thread{ID: 1, Agent: appmodel.AgentCodex, ServerID: "s-1", Title: "Deploy"}
	c.SetThreads([]model.Thread{th})
	scope := interaction.ScopeKey("remote_work", th.ID, "ws-mini", "/proj/go", "write")
	id, ch := c.AskUserScoped(th, "Remote write on mac-mini", "/proj/go\nProject-relative path: part2", scope)

	if err := c.PhoneApprovalResponse(remote.Request{
		Op:       "respond",
		Approval: id,
		Allow:    true,
		Remember: true,
	}); err != nil {
		t.Fatalf("phone remember approval failed: %v", err)
	}
	if !<-ch || !c.RememberedApprovalScope(scope) || len(c.Approvals()) != 0 {
		t.Fatal("phone remember approval did not approve and remember scope")
	}

	// Unscoped request rejects Remember over phone.
	unscopedID, ch2 := c.AskUser(th, "Create automation", "details")
	if err := c.PhoneApprovalResponse(remote.Request{
		Op:       "respond",
		Approval: unscopedID,
		Allow:    true,
		Remember: true,
	}); err == nil {
		t.Fatal("phone remember succeeded on unscoped request")
	}
	c.Answer(c.Approvals()[0], interaction.Response{Action: interaction.Decline})
	<-ch2

	// Mobile composer requestPanel shows Always allow when AllowSession is true.
	m := testMobileApp()
	mth := m.State.Projects[0].Threads[0]
	m.OpenThread(mth)
	m.ShowThread(mth)
	a := interaction.Request{
		ID:           json.RawMessage(`"miya:1:9"`),
		Agent:        "miya",
		Method:       "miya/automation",
		ThreadID:     mth.ServerID,
		Reason:       "Remote write on mac-mini",
		Command:      "/proj/go\nProject-relative path: part2",
		AllowSession: true,
	}
	m.State.Approvals = []interaction.Request{a}
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	for _, label := range []string{"Allow once", "Always allow in this conversation", "Deny"} {
		if !tt.HasText(label) {
			t.Fatalf("mobile composer missing %q: %q", label, tt.Texts())
		}
	}
}

func TestServiceModeAlwaysAllowForwardsAndRemembers(t *testing.T) {
	f := newServiceFixture(t)
	w := f.window()

	th := model.Thread{ID: 1, Agent: appmodel.AgentCodex, ServerID: "s-1", Title: "Remote deploy"}
	scope := interaction.ScopeKey("remote_work", th.ID, "ws-mini", "/proj/go", "write")
	var ch chan bool
	f.serv.Do(func() {
		f.C.SetThreads([]model.Thread{th})
		_, ch = f.C.AskUserScoped(th, "Remote write on mac-mini", "/proj/go\nProject-relative path: part2", scope)
	})

	// Wait for the mirrored desktop window to receive the scoped approval.
	var card interaction.Request
	f.waitWindow("mirrored scoped approval", func() bool {
		if list := w.Approvals(); len(list) == 1 {
			card = list[0]
			return true
		}
		return false
	})
	if !card.AllowSession {
		t.Fatalf("mirrored approval lost AllowSession flag: %+v", card)
	}

	// Click "Always allow in this conversation" from the mirrored window.
	f.win.Do(func() {
		w.Answer(card, interaction.Response{Action: interaction.Allow, Remember: true})
	})

	select {
	case ok := <-ch:
		if !ok {
			t.Fatal("service did not approve request after window Always allow")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for service approval")
	}

	remembered := false
	f.serv.Do(func() { remembered = f.C.RememberedApprovalScope(scope) })
	if !remembered {
		t.Fatal("service did not record session grant from mirrored window")
	}
}

func TestApprovalAlwaysAllowSnapshots(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prevLocale := locales.Current()
	locales.SetCurrent("zh-Hans")
	t.Cleanup(func() { locales.SetCurrent(prevLocale) })

	app, tt := testApp(t)
	tt.SetScale(2)
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	c := app.C.(*controller.Controller)
	th := model.Thread{
		ID: 1, Agent: appmodel.AgentCodex, ServerID: "s-1", Title: "https://github.com/AkaraChen/agent-share 看看这个...",
		Busy: true, StartedAtMs: time.Now().Add(-13*time.Minute - 6*time.Second).UnixMilli(),
		LastOutputAtMs: time.Now().UnixMilli(), HistoryLoaded: true, Loaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "把构建产物同步到 mac-mini 并部署"},
			{ID: 2, Role: "assistant", Content: "正在分段写入安装包到 mac-mini。", Status: "completed"},
		},
	}
	c.SetThreads([]model.Thread{th})
	c.SetActive(th.ID)
	app.Panel().Visible = false

	scope := interaction.ScopeKey("remote_work", th.ID, "ws-mini", "/Users/daodao/Documents/Codex/2026-10-09/go", "write")
	c.AskUserScoped(th, "Remote write on mac-mini",
		"/Users/daodao/Documents/Codex/2026-10-09/go\nProject-relative path: .miya-install-0ff2cf4b-4a373329e9db.part2\nNew content: 4150000 bytes",
		scope)

	save := func(name string) {
		t.Helper()
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	app.Appearance = "light"
	app.Refresh()
	save("approval-always-allow-desktop-light.png")

	app.Appearance = "dark"
	app.Refresh()
	save("approval-always-allow-desktop-dark.png")

	// Also snapshot mobile composer approval panel with Always allow in both themes.
	m := testMobileApp()
	mth := m.State.Projects[0].Threads[0]
	m.OpenThread(mth)
	m.ShowThread(mth)
	m.State.Approvals = []interaction.Request{{
		ID:           json.RawMessage(`"miya:1:2"`),
		Agent:        "miya",
		Method:       "miya/automation",
		ThreadID:     mth.ServerID,
		Reason:       "Remote write on mac-mini",
		Command:      "/Users/daodao/Documents/Codex/2026-10-09/go\nProject-relative path: .miya-install-0ff2cf4b.part2\nNew content: 4150000 bytes",
		AllowSession: true,
	}}
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"approval-always-allow-mobile-light.png", false},
		{"approval-always-allow-mobile-dark.png", true},
	} {
		mtt := ui.NewTester(m.ViewRoot, 390, 844)
		mtt.SetScale(2)
		mtt.SetDark(tc.dark)
		mtt.Frame()
		mtt.Advance(time.Second)
		mtt.Frame()
		f, err := os.Create(filepath.Join(dir, tc.name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, mtt.Image()); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
	}
}
