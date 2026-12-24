package integration

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/account"
	"miya/internal/agent/catalog"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	phoneproto "miya/internal/phone/protocol"
	"miya/locales"
)

func TestPhoneQuotasOnlyAccountUsage(t *testing.T) {
	week, short := 10080, 300
	reset := int64(1793244000)
	weekly := &account.QuotaWindow{WindowDurationMins: &week, UsedPercent: 81, ResetsAt: &reset}
	c := &controller.Controller{QuotaLimits: account.Limits{AccountID: "private-account", ByID: map[string]account.QuotaSnapshot{
		"spark": {Primary: weekly},
	}}}
	if len(c.PhoneQuotas()) != 0 {
		t.Fatal("model-only limits must not become agent quota")
	}
	c.QuotaLimits.ByID[appmodel.CodexAccountLimitID] = account.QuotaSnapshot{Primary: weekly, Secondary: &account.QuotaWindow{WindowDurationMins: &short}}
	quotas := c.PhoneQuotas()
	if len(quotas) != 1 || quotas[0].Agent != appmodel.AgentCodex || len(quotas[0].Windows) != 2 {
		t.Fatalf("unexpected quotas: %+v", quotas)
	}
	windows := quotas[0].Windows
	if windows[0].UsedPercent != 0 || windows[0].Label != "5 hours" || windows[1].Label != "7 days" || windows[1].UsedPercent != 81 || windows[1].ResetsAt != reset {
		t.Fatalf("zero usage, ordering or reset lost: %+v", windows)
	}
	b, err := json.Marshal(quotas)
	if err != nil || strings.Contains(string(b), "private-account") {
		t.Fatalf("invalid public quota metadata: %s, %v", b, err)
	}
	// Unknown-duration account windows are still real quota data.
	c.QuotaLimits = account.Limits{RateLimits: &account.QuotaSnapshot{Primary: &account.QuotaWindow{UsedPercent: 120}, Secondary: &account.QuotaWindow{UsedPercent: math.NaN()}}}
	quotas = c.PhoneQuotas()
	if len(quotas) != 1 || len(quotas[0].Windows) != 1 || quotas[0].Windows[0].UsedPercent != 100 {
		t.Fatalf("quota sanitization failed: %+v", quotas)
	}
}

func TestMobileDrawerDisplaysMultipleAgentQuotas(t *testing.T) {
	previous := locales.Current()
	t.Cleanup(func() { locales.SetCurrent(previous) })
	m := testMobileApp()
	m.State.Agent = catalog.Codex
	m.State.Quotas = []phoneproto.AgentQuota{
		{Agent: catalog.Codex, Windows: []phoneproto.QuotaWindow{{Label: "Weekly quota", UsedPercent: 81}}},
		{Agent: catalog.Claude, Windows: []phoneproto.QuotaWindow{{Label: "5 hours", UsedPercent: 25}}},
		{Agent: catalog.Antigravity, Windows: []phoneproto.QuotaWindow{
			{Label: "Gemini · 5 hours", UsedPercent: 36},
			{Label: "Gemini · 7 days", UsedPercent: 48},
		}},
	}
	data, err := json.Marshal(m.State)
	if err != nil {
		t.Fatal(err)
	}
	m.State = phoneproto.State{}
	if err := json.Unmarshal(data, &m.State); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(m.ViewRoot, 320, 750)
	tt.SetLocale("en")
	tt.Frame()
	openMobileDrawer(t, tt)
	var rowY float32
	for i, label := range []string{"Codex quota", "Claude Code quota", "Antigravity quota"} {
		r, ok := tt.Find(label)
		if !ok || r.X < 0 || r.X+r.W > m.DrawerW || r.W < 44 || r.W > 48 || r.H < 44 {
			t.Fatalf("%q is outside the drawer or not a compact icon ring: %v", label, r)
		}
		if i == 0 {
			rowY = r.Y
		} else if math.Abs(float64(r.Y-rowY)) > 1 {
			t.Fatalf("%q wrapped onto another row: y=%.1f, first=%.1f", label, r.Y, rowY)
		}
	}
	if err := tt.Click("Antigravity quota"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Antigravity") {
		t.Fatalf("Antigravity popover is missing agent title: %v", tt.Texts())
	}
	tt.SetLocale("zh-Hans")
	for _, label := range []string{"Gemini · 5 小时", "Gemini · 7 天"} {
		if !tt.HasText(label) {
			t.Fatalf("Antigravity popover is missing %q: %v", label, tt.Texts())
		}
	}
	if m.State.Agent != catalog.Codex {
		t.Fatal("quota inspection switched the active agent")
	}
	m.State.Quotas = m.State.Quotas[:2]
	m.Refresh()
	tt.Frame()
	if m.QuotaOpen || tt.HasText("Gemini · 5 小时") {
		t.Fatal("removed quota left its popover open")
	}
}

func TestMobileDrawerQuotaInspection(t *testing.T) {
	m := testMobileApp()
	m.State.Agent = appmodel.AgentClaude
	setQuota := func(used float64) {
		m.State.Quotas = []phoneproto.AgentQuota{{
			Agent:   appmodel.AgentCodex,
			Windows: []phoneproto.QuotaWindow{{Label: "Weekly: ", UsedPercent: used}},
		}}
		m.Refresh()
	}
	setQuota(80)
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
	tt.Frame()
	openMobileDrawer(t, tt)
	r, ok := tt.Find("Codex quota")
	if !ok || r.W < 44 || r.W > 48 || r.H < 44 {
		t.Fatalf("quota ring button should be a compact 44x44 icon ring: ok=%v, rect=%v", ok, r)
	}
	if tt.HasText("19") {
		t.Fatalf("collapsed quota ring should show the agent icon instead of percentage text: %v", tt.Texts())
	}
	saveMobileNativeSnapshot(t, tt, "drawer-quota-remaining")
	if _, ok := tt.Find("Claude quota"); ok {
		t.Fatal("missing agent quota must be hidden")
	}
	at := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	tt.FingerDown(at)
	// A quota refresh can arrive while the user's finger is on the icon.
	setQuota(81)
	tt.Frame()
	tt.FingerUp(at)
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Codex") || !tt.HasText("Weekly: ") || !tt.HasText("81% used") {
		t.Fatalf("tap should show agent name and quota details: %v", tt.Texts())
	}
	if m.State.Agent != appmodel.AgentClaude || !m.Menu {
		t.Fatal("inspecting quota changed agent or navigation")
	}
	checkBar := func(want float64) {
		t.Helper()
		bar, ok := tt.AccessByRole(ui.RoleProgress, "Quota progress Weekly: ")
		if !ok || bar.Offscreen || bar.Bounds.Empty() || bar.Bounds.Y < r.Y+r.H || bar.Now != want {
			t.Fatalf("want a visible quota bar below the icon at %v, got %+v", want, bar)
		}
	}
	checkBar(.81)
	setQuota(95)
	tt.Frame()
	if !tt.HasText("95% used") || tt.HasText("81% used") {
		t.Fatalf("open popover did not update with the quota: %v", tt.Texts())
	}
	checkBar(.95)
	tt.FingerDown(at)
	tt.FingerUp(at)
	tt.Advance(time.Second)
	if m.QuotaOpen || tt.HasText("95% used") {
		t.Fatal("tapping the selected agent did not dismiss its popover")
	}
	tt.FingerDown(at)
	tt.FingerUp(at)
	tt.Advance(time.Second)
	checkBar(.95)
	m.State.Quotas = nil
	m.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Codex quota"); ok {
		t.Fatal("unavailable quota must be hidden")
	}
	if m.QuotaOpen || tt.HasText("95% used") {
		t.Fatal("removed quota left its popover open")
	}
}

func TestMobileDrawerQuotaAfterNavigation(t *testing.T) {
	m := testMobileApp()
	m.State.Quotas = []phoneproto.AgentQuota{
		{Agent: catalog.Codex, Windows: []phoneproto.QuotaWindow{{Label: "5 hours", UsedPercent: 45}}},
		{Agent: catalog.Claude, Windows: []phoneproto.QuotaWindow{{Label: "7 days", UsedPercent: 26}}},
	}
	m.Router().Transition = ui.PageSlide
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	defer tt.Close()
	setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
	// Keep an older instance of the same conversation route in the stack.
	for _, destination := range []string{"thread-one", "Settings", "thread-one"} {
		openMobileDrawer(t, tt)
		if err := tt.Click(destination); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
	}
	openMobileDrawer(t, tt)
	tap := func(label string) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %q", label)
		}
		tt.FingerDown(r.Center())
		tt.FingerUp(r.Center())
		// A hidden anchor is dismissed asynchronously after layout.
		tt.Frame()
		tt.Advance(time.Second)
	}
	for range 2 {
		tap("Codex quota")
		if !tt.HasText("45% used") || tt.HasText("26% used") {
			t.Fatalf("Codex quota did not stay open after navigation: %q", tt.Texts())
		}
		tap("Claude Code quota")
		if !tt.HasText("26% used") || tt.HasText("45% used") {
			t.Fatalf("quota did not switch to Claude Code: %q", tt.Texts())
		}
		tap("Claude Code quota")
		if m.QuotaOpen || tt.HasText("26% used") {
			t.Fatal("tapping the selected quota did not dismiss it")
		}
	}
}

func TestMobileProjectTapsLeaveQuotaRingSteady(t *testing.T) {
	m := testMobileApp()
	m.State.Quotas = []phoneproto.AgentQuota{
		{Agent: catalog.Codex, Windows: []phoneproto.QuotaWindow{{Label: "5 hours", UsedPercent: 81}}},
	}
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	openMobileDrawer(t, tt)
	ring, ok := tt.Find("Codex quota")
	if !ok {
		t.Fatal("missing quota ring")
	}
	before := tt.Image()
	for _, project := range []string{"proj-a", "proj-b", "proj-b", "proj-a"} {
		if err := tt.Click(project); err != nil {
			t.Fatal(err)
		}
		r, ok := tt.Find("Codex quota")
		if !ok || r != ring {
			t.Fatalf("quota ring moved or disappeared on %q: %v", project, r)
		}
		after := tt.Image()
		for y := int(ring.Y) + 4; y < int(ring.Y+ring.H)-4; y++ {
			for x := int(ring.X) + 4; x < int(ring.X+ring.W)-4; x++ {
				if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
					t.Fatalf("quota ring flashed on project %q", project)
				}
			}
		}
	}
}

func TestMobileDrawerKeepsAutomationsSteadyWhileOpening(t *testing.T) {
	for _, gesture := range []string{"tap", "swipe"} {
		for _, availability := range []string{"cached", "late"} {
			t.Run(gesture+"/"+availability, func(t *testing.T) {
				m := testMobileApp()
				quotas := []phoneproto.AgentQuota{{
					Agent:   catalog.Codex,
					Windows: []phoneproto.QuotaWindow{{Label: "5 hours", UsedPercent: 81}},
				}}
				setQuotas := func() {
					m.State.Quotas = quotas
					m.Refresh()
				}
				if availability == "cached" {
					setQuotas()
				}
				tt := ui.NewTester(m.ViewRoot, 390, 844)
				setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
				tt.Frame()

				var openingFrames int
				var startY, previousY float32
				checkFrame := func(dragging bool) {
					t.Helper()
					auto, ok := tt.Find("Automations")
					scrim, shown := tt.Find("Close sidebar")
					if !ok || !shown || scrim.X <= 0 {
						return
					}
					if openingFrames == 0 {
						startY, previousY = auto.Y, auto.Y
					}
					if dragging || scrim.X < m.DrawerW-0.5 {
						openingFrames++
						if math.Abs(float64(auto.Y-startY)) > 1 {
							t.Fatalf("Automations shifted from %.1f to %.1f while the drawer slid out", startY, auto.Y)
						}
					}
					if math.Abs(float64(auto.Y-previousY)) > 16 {
						t.Fatalf("Automations jumped from %.1f to %.1f in one frame", previousY, auto.Y)
					}
					previousY = auto.Y
				}

				if gesture == "swipe" {
					at := ui.Point{X: 12, Y: 400}
					tt.FingerDown(at)
					for i := 1; i <= 6; i++ {
						at.X += 38
						tt.FingerMove(at)
						tt.Advance(16 * time.Millisecond)
						checkFrame(true)
						if i == 3 && availability == "late" {
							setQuotas()
						}
					}
					tt.FingerUp(at)
				} else if err := tt.Click("Desktop connections"); err != nil {
					t.Fatal(err)
				}
				for i := 0; i < 60; i++ {
					tt.Advance(16 * time.Millisecond)
					checkFrame(false)
					if gesture == "tap" && i == 4 && availability == "late" {
						setQuotas()
					}
				}
				auto, ok := tt.Find("Automations")
				ring, hasRing := tt.Find("Codex quota")
				if openingFrames < 3 || !m.Menu || !ok || !hasRing || auto.Y < ring.Y+ring.H {
					t.Fatalf("drawer did not settle with the quota above Automations: %d opening frames, quota=%v, Automations=%v", openingFrames, ring, auto)
				}
				if availability == "cached" && math.Abs(float64(auto.Y-startY)) > 1 {
					t.Fatalf("cached quota changed the settled position of Automations: %.1f to %.1f", startY, auto.Y)
				}
				if availability == "late" && auto.Y-startY < 40 {
					t.Fatalf("new quota did not expand the settled drawer: %.1f to %.1f", startY, auto.Y)
				}
			})
		}
	}
}

func TestMobileDrawerRowsStayMountedDuringReplies(t *testing.T) {
	m := testMobileApp()
	project := &m.State.Projects[0]
	project.Threads[0].Busy = true
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	openMobileDrawer(t, tt)
	if _, ok := tt.AccessNamed("Project proj-a"); !ok {
		t.Fatalf("missing drawer element %q", "Project proj-a")
	}
	if _, ok := tt.AccessNamed("thread-one"); !ok {
		t.Fatalf("missing drawer element %q", "thread-one")
	}
	for i := 1; i <= 4; i++ {
		before := len(tt.Remakes())
		project.Threads = append([]model.Thread(nil), project.Threads...)
		project.Threads[0].LastOutputAtMs = int64(i)
		m.Refresh()
		tt.Frame()
		for _, r := range tt.Remakes()[before:] {
			if r.Remade() && (strings.Contains(r.At, "mobile_home.go") || strings.Contains(r.At, "sidebar")) {
				t.Fatalf("reply update remade drawer rows at %s (%s, made %d)", r.At, r.Cause, r.Made)
			}
		}
		if _, ok := tt.AccessNamed("Project proj-a"); !ok {
			t.Fatalf("missing drawer element %q after reply update", "Project proj-a")
		}
		if _, ok := tt.AccessNamed("thread-one"); !ok {
			t.Fatalf("missing drawer element %q after reply update", "thread-one")
		}
	}
}

func TestMobileDrawerGroupsMultipleProfilesUnderOneAgentRing(t *testing.T) {
	previous := locales.Current()
	t.Cleanup(func() { locales.SetCurrent(previous) })
	locales.SetCurrent("zh-Hans")

	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "mobile-quota-multi-light", dark: false},
		{name: "mobile-quota-multi-dark", dark: true},
	} {
		m := testMobileApp()
		m.State.Agent = catalog.Codex
		m.State.Quotas = []phoneproto.AgentQuota{
			{
				Agent: catalog.Codex,
				Windows: []phoneproto.QuotaWindow{
					{Label: "5 hours", UsedPercent: 17},
					{Label: "7 days", UsedPercent: 62},
				},
				Profiles: []phoneproto.AgentProfileQuota{
					{
						ProfileID:   "codex-default",
						ProfileName: "Codex",
						Plan:        "plus",
						Windows: []phoneproto.QuotaWindow{
							{Label: "5 hours", UsedPercent: 17},
							{Label: "7 days", UsedPercent: 62},
						},
					},
					{
						ProfileID:   "codex-dev1",
						ProfileName: "dev1",
						Plan:        "pro",
						Windows: []phoneproto.QuotaWindow{
							{Label: "5 hours", UsedPercent: 42},
							{Label: "7 days", UsedPercent: 85},
						},
					},
				},
			},
			{
				Agent:   catalog.Claude,
				Windows: []phoneproto.QuotaWindow{{Label: "5 hours", UsedPercent: 25}},
			},
		}
		tt := ui.NewTester(m.ViewRoot, 390, 844)
		tt.SetDark(tc.dark)
		tt.SetLocale("en")
		tt.Frame()
		openMobileDrawer(t, tt)
		tt.SetLocale("zh-Hans")
		tt.Frame()
		r, ok := tt.Find("Codex 额度")
		if !ok || r.W < 44 || r.W > 48 {
			t.Fatalf("%s: Codex quota ring missing or malformed: %v (texts=%q)", tc.name, r, tt.Texts())
		}
		if err := tt.Click("Codex 额度"); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 30; i++ {
			tt.Advance(16 * time.Millisecond)
		}
		for _, want := range []string{"Codex", "dev1", "plus", "pro", "已用 17%", "已用 42%"} {
			if !tt.HasText(want) {
				t.Fatalf("%s: popover missing %q in %q", tc.name, want, tt.Texts())
			}
		}
		saveUsageImage(t, tt, tc.name)
	}
}
