package integration

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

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
	m.State.Quotas = []phoneproto.AgentQuota{{Agent: appmodel.AgentCodex, Windows: []phoneproto.QuotaWindow{{Label: "Weekly: ", UsedPercent: 81}}}}
	tt := ui.NewTester(m.ViewRoot, 390, 844)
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
	if err := tt.Click("Codex quota"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Codex") || !tt.HasText("Weekly: ") || !tt.HasText("81% used") {
		t.Fatalf("tap should show agent name and quota details: %v", tt.Texts())
	}
	if m.State.Agent != appmodel.AgentClaude || !m.Menu {
		t.Fatal("inspecting quota changed agent or navigation")
	}
	m.State.Quotas = nil
	m.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Codex quota"); ok {
		t.Fatal("unavailable quota must be hidden")
	}
	if m.QuotaOpen || tt.HasText("81% used") {
		t.Fatal("removed quota left its popover open")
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

func TestMobileDrawerRowsStayMountedDuringReplies(t *testing.T) {
	m := testMobileApp()
	project := &m.State.Projects[0]
	project.Threads[0].Busy = true
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	openMobileDrawer(t, tt)
	projectID := sidebarElementID(t, tt, "Project proj-a")
	threadID := sidebarElementID(t, tt, "thread-one")
	for i := 1; i <= 4; i++ {
		project.Threads = append([]model.Thread(nil), project.Threads...)
		project.Threads[0].LastOutputAtMs = int64(i)
		m.Refresh()
		tt.Frame()
		if got := sidebarElementID(t, tt, "Project proj-a"); got != projectID {
			t.Fatalf("reply update replaced the project row: %d → %d", projectID, got)
		}
		if got := sidebarElementID(t, tt, "thread-one"); got != threadID {
			t.Fatalf("reply update replaced the conversation row: %d → %d", threadID, got)
		}
	}
}
