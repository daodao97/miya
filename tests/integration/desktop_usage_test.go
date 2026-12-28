package integration

import (
	"bytes"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/account"
	"miya/internal/agent/catalog"
	agentusage "miya/internal/agent/quota"
	"miya/internal/controller"
	desktopui "miya/internal/ui"
	"miya/internal/widgets"
)

func usageFixture() *desktopui.App {
	return &desktopui.App{Usage: &desktopui.DesktopUsage{Prefs: desktopui.UsagePreferences{Agent: "codex"}, PanelAgent: "codex", Readings: []agentusage.Reading{
		{Agent: "codex", Account: "test@example.com", AccountKey: "test", Home: "/test/codex", Plan: "pro", At: time.Now(), Windows: []agentusage.Window{{Name: "5 hours", Used: 17, Reset: "11-01 19:00"}, {Name: "7 days", Used: 92, Reset: "11-07 09:00"}}},
		{Agent: "claude", At: time.Now(), SignedIn: true, Error: "Subscription quota is unavailable for this account"},
		{Agent: "antigravity", Plan: "Google AI Pro", At: time.Now(), Windows: []agentusage.Window{{Name: "Gemini Models · 7 days", Used: 24, Reset: "11-07 09:00"}, {Name: "Gemini Models · 5 hours", Used: 8}}},
	}}}
}

func saveUsageImage(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("MIYA_SNAPSHOT"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}

func assertUsageControls(t *testing.T, tt *ui.Tester, height int) {
	t.Helper()
	for _, label := range []string{"View Codex usage", "View Claude usage", "View Antigravity usage", "Account", "Refresh usage"} {
		r, ok := tt.Find(label)
		if !ok || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > desktopui.UsagePanelWidth || r.Y+r.H > float32(height) {
			t.Fatalf("panel control %q is unreachable: %v", label, r)
		}
	}
}

func TestUsagePanelProviderPreviewAndThemes(t *testing.T) {
	app := usageFixture()
	tt := ui.NewTester(app.UsagePanelView, float32(desktopui.UsagePanelWidth), float32(app.Usage.Height()))
	defer tt.Close()
	for _, text := range []string{"17% used", "92% used", "11-01 19:00 reset", "pro"} {
		if !tt.HasText(text) {
			t.Fatalf("missing %q in %q", text, tt.Texts())
		}
	}
	assertUsageControls(t, tt, app.Usage.Height())
	saveUsageImage(t, tt, "usage-light")
	tt.SetDark(true)
	tt.Advance(time.Second)
	saveUsageImage(t, tt, "usage-dark")
	assertUsageBackground(t, tt, true)
	if err := tt.Click("View Claude usage"); err != nil {
		t.Fatal(err)
	}
	tt.Resize(desktopui.UsagePanelWidth, float32(app.Usage.Height()))
	if app.Usage.PanelAgent != "claude" || app.Usage.Prefs.Agent != "codex" || !tt.HasText("Subscription quota is unavailable for this account") || tt.HasText("17% used") {
		t.Fatalf("provider preview changed the tray source or showed wrong data: %q", tt.Texts())
	}
	assertUsageControls(t, tt, app.Usage.Height())
	saveUsageImage(t, tt, "usage-error")
	tt.Key(0, ui.KeyLeft)
	if app.Usage.PanelAgent != "codex" {
		t.Fatal("provider tabs do not support the keyboard")
	}
	if err := tt.Click("View Antigravity usage"); err != nil {
		t.Fatal(err)
	}
	tt.Resize(desktopui.UsagePanelWidth, float32(app.Usage.Height()))
	for _, text := range []string{"Gemini Models · 7 days", "Gemini Models · 5 hours", "24% used", "8% used", "Google AI Pro"} {
		if !tt.HasText(text) {
			t.Fatalf("missing Antigravity usage %q in %q", text, tt.Texts())
		}
	}
	if app.Usage.PanelAgent != "antigravity" || app.Usage.Prefs.Agent != "codex" {
		t.Fatal("Antigravity preview changed the tray preference")
	}
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText("Gemini Models · 7 天") || !tt.HasText("Gemini Models · 5 小时") {
		t.Fatalf("grouped quota labels were not localized: %q", tt.Texts())
	}
	tt.SetLocale("en")
	tt.Frame()
	if err := tt.Click("Account"); err != nil {
		t.Fatal(err)
	}
	if app.Section != "Settings" || app.SettingsTab != desktopui.AccountSettingsTab {
		t.Fatal("usage panel settings did not open the account tab")
	}
}

func assertUsageBackground(t *testing.T, tt *ui.Tester, dark bool) {
	t.Helper()
	want := widgets.DesktopLight.Canvas
	if dark {
		want = widgets.DesktopDark.Canvas
	}
	if got := tt.Image().RGBAAt(10, desktopui.UsagePanelHeader+3); got.R != want.R || got.G != want.G || got.B != want.B {
		t.Fatalf("usage panel background did not follow appearance, dark=%v: got %v, want %v", dark, got, want)
	}
}

func TestUsagePanelFollowsAppearanceWithoutLosingProvider(t *testing.T) {
	app := usageFixture()
	app.Appearance = "light"
	tt := ui.NewTester(app.UsagePanelView, desktopui.UsagePanelWidth, float32(app.Usage.Height()))
	defer tt.Close()
	if err := tt.Click("View Claude usage"); err != nil {
		t.Fatal(err)
	}
	tt.SetDark(true)
	assertUsageBackground(t, tt, false)
	for _, change := range []struct {
		appearance           string
		systemDark, wantDark bool
	}{{"", true, true}, {"", false, false}, {"dark", false, true}, {"light", true, false}} {
		app.Appearance = change.appearance
		app.Refresh()
		tt.SetDark(change.systemDark)
		tt.Advance(time.Second)
		assertUsageBackground(t, tt, change.wantDark)
		if app.Usage.PanelAgent != "claude" || !tt.Checked("View Claude usage") {
			t.Fatal("changing appearance reset the active provider")
		}
	}
}

type usagePanelHost struct {
	desktopui.Host
	enabled []string
}

func (h *usagePanelHost) EnabledAgents() []string { return h.enabled }

func TestUsagePanelKeepsTabsWithoutQuota(t *testing.T) {
	app := usageFixture()
	host := &usagePanelHost{enabled: []string{catalog.Codex, catalog.Claude, catalog.Antigravity}}
	app.C = host
	d := app.Usage
	d.Readings = []agentusage.Reading{{Agent: "claude", Error: "Sign in to Claude CLI first"}}
	tt := ui.NewTester(app.UsagePanelView, float32(desktopui.UsagePanelWidth), float32(d.Height()))
	assertUsageControls(t, tt, d.Height())
	if !tt.HasText("No quota available") {
		t.Fatalf("missing empty quota state before the first reading: %q", tt.Texts())
	}

	if err := tt.Click("View Claude usage"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("No quota available") || !tt.HasText("Sign in to Claude CLI first") {
		t.Fatalf("missing empty quota state for a signed-out account: %q", tt.Texts())
	}
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText("暂无额度") {
		t.Fatalf("empty quota state was not localized: %q", tt.Texts())
	}

	d.Readings = nil
	app.Refresh()
	tt.Frame()
	if d.PanelAgent != "claude" || !tt.HasText("暂无额度") {
		t.Fatalf("a refresh without readings changed the selected tab: %q", tt.Texts())
	}

	host.enabled = []string{catalog.Codex, catalog.Antigravity, catalog.Pi}
	app.Refresh()
	tt.SetLocale("en")
	tt.Frame()
	for _, label := range []string{"View Claude usage", "View Pi usage"} {
		if _, ok := tt.Find(label); ok {
			t.Fatalf("ineligible usage tab %q is visible: %q", label, tt.Texts())
		}
	}
}

func TestUsagePanelScrollKeepsControlsAvailable(t *testing.T) {
	app := usageFixture()
	r := &app.Usage.Readings[0]
	r.Windows = append(r.Windows, agentusage.Window{Name: "额外周期", Used: 100}, agentusage.Window{Name: "另一个周期", Used: 0, Reset: "11-08 08:00"})
	tt := ui.NewTester(app.UsagePanelView, float32(desktopui.UsagePanelWidth), float32(app.Usage.Height()))
	tt.Scroll(ui.Point{X: 160, Y: 150}, 0, 400)
	last, ok := tt.Find("11-08 08:00 reset")
	if !ok || last.Y < desktopui.UsagePanelHeader || last.Y+last.H > float32(app.Usage.Height()-desktopui.UsagePanelFooter) {
		t.Fatalf("extra periods cannot be read by scrolling: %v", last)
	}
	assertUsageControls(t, tt, app.Usage.Height())
	saveUsageImage(t, tt, "usage-scrolled")
	r.Windows = nil
	r.Error = strings.Repeat("本机账号尚未登录，请先在 CLI 登录后刷新。", 12)
	tt.Resize(desktopui.UsagePanelWidth, float32(app.Usage.Height()))
	tt.Scroll(ui.Point{X: 160, Y: 100}, 0, 500)
	assertUsageControls(t, tt, app.Usage.Height())
	saveUsageImage(t, tt, "usage-long-error")
}

func TestUsagePanelResetRequiresConfirmation(t *testing.T) {
	app := usageFixture()
	expires := time.Now().Add(24 * time.Hour).Unix()
	app.Usage.Readings[0].Resets = &account.ResetCreditsSummary{AvailableCount: 3, Credits: []account.ResetCredit{{ID: "known", ResetType: "codexRateLimits", Status: "available", ExpiresAt: &expires}}}
	tt := ui.NewTester(app.UsagePanelView, float32(desktopui.UsagePanelWidth), float32(app.Usage.Height()))
	if !tt.HasText("3 reset cards") || !tt.HasText("Expiration available for 1 / 3 cards") {
		t.Fatalf("partial reset details are misrepresented: %q", tt.Texts())
	}
	saveUsageImage(t, tt, "usage-reset-cards")
	if err := tt.Click("Use Codex reset"); err != nil {
		t.Fatal(err)
	}
	tt.Resize(desktopui.UsagePanelWidth, float32(app.Usage.Height()))
	d := app.Usage
	if !d.ResetOpen || d.ResetAttempt == nil || d.ResetAttempt.CreditID != "" || d.Resetting || d.Busy || !tt.HasText("Confirm") {
		t.Fatal("using a card skipped confirmation or chose from incomplete details")
	}
	assertUsageControls(t, tt, app.Usage.Height())
	saveUsageImage(t, tt, "usage-reset-confirm")
	if err := tt.Click("Cancel Codex reset"); err != nil {
		t.Fatal(err)
	}
	if d.ResetOpen || d.Busy || d.Resetting {
		t.Fatal("cancel submitted a reset")
	}
}

func TestUsagePanelHidesEmptyResetCardSection(t *testing.T) {
	base := usageFixture()
	baseHeight := base.Usage.Height()

	zero := usageFixture()
	zero.Usage.Readings[0].Resets = &account.ResetCreditsSummary{AvailableCount: 0}
	if got := zero.Usage.Height(); got != baseHeight {
		t.Fatalf("empty reset card summary inflated panel height: got %d, want %d", got, baseHeight)
	}
	tt := ui.NewTester(zero.UsagePanelView, float32(desktopui.UsagePanelWidth), float32(zero.Usage.Height()))
	if tt.HasText("0 reset cards") || tt.HasText("No reset cards available") {
		t.Fatalf("empty reset card section was shown: %q", tt.Texts())
	}
	if _, ok := tt.Find("Use Codex reset"); ok {
		t.Fatalf("reset button was shown without reset cards: %q", tt.Texts())
	}

	now := time.Now()
	multi := &desktopui.App{Usage: &desktopui.DesktopUsage{
		Prefs:      desktopui.UsagePreferences{Agent: "codex"},
		PanelAgent: "codex",
		Readings: []agentusage.Reading{
			{
				Agent: "codex", ProfileID: "codex-default", ProfileName: "Codex",
				Account: "primary@example.com", AccountKey: "id:1", Home: "/test/codex-1", Plan: "prolite", At: now,
				Windows: []agentusage.Window{{Name: "7 days", Used: 52, DurationMins: 10080, Reset: "12-22 09:00", ResetsAt: now.Add(72 * time.Hour).Unix()}},
				Resets:  &account.ResetCreditsSummary{AvailableCount: 0},
			},
			{
				Agent: "codex", ProfileID: "codex-dev1", ProfileName: "dev1",
				Account: "dev1@example.com", AccountKey: "id:2", Home: "/test/codex-2", Plan: "plus", At: now,
				Windows: []agentusage.Window{
					{Name: "5 hours", Used: 0, DurationMins: 300, Reset: "12-18 01:05", ResetsAt: now.Add(4 * time.Hour).Unix()},
					{Name: "7 days", Used: 0, DurationMins: 10080, Reset: "12-23 12:15", ResetsAt: now.Add(120 * time.Hour).Unix()},
				},
				Resets: &account.ResetCreditsSummary{AvailableCount: 0},
			},
			{Agent: "claude", At: now, SignedIn: true, Windows: []agentusage.Window{{Name: "5 hours", Used: 10}}},
			{Agent: "antigravity", At: now, SignedIn: true, Windows: []agentusage.Window{{Name: "7 days", Used: 20}}},
		},
	}}
	for _, tc := range []struct {
		name       string
		appearance string
		dark       bool
	}{
		{name: "usage-zero-reset-cards-light", appearance: "light", dark: false},
		{name: "usage-zero-reset-cards-dark", appearance: "dark", dark: true},
	} {
		multi.Appearance = tc.appearance
		h := multi.Usage.Height()
		mtt := ui.NewTester(multi.UsagePanelView, desktopui.UsagePanelWidth, float32(h))
		mtt.SetDark(tc.dark)
		mtt.Frame()
		assertUsageControls(t, mtt, h)
		mtt.SetLocale("zh-Hans")
		mtt.Frame()
		for _, forbidden := range []string{"0 张重置卡", "暂无可用重置卡", "使用一张…"} {
			if mtt.HasText(forbidden) {
				t.Fatalf("%s: empty reset card text %q is still visible in %q", tc.name, forbidden, mtt.Texts())
			}
		}
		if _, ok := mtt.Find("使用 Codex 重置卡"); ok {
			t.Fatalf("%s: reset button is still visible without cards", tc.name)
		}
		saveUsageImage(t, mtt, tc.name)
		mtt.SetLocale("en")
		mtt.Frame()
	}

	expires := now.Add(24 * time.Hour).Unix()
	multi.Usage.Readings[1].Resets = &account.ResetCreditsSummary{
		AvailableCount: 2,
		Credits:        []account.ResetCredit{{ID: "c1", ResetType: "codexRateLimits", Status: "available", ExpiresAt: &expires}},
	}
	mixedTT := ui.NewTester(multi.UsagePanelView, desktopui.UsagePanelWidth, float32(multi.Usage.Height()))
	if !mixedTT.HasText("2 reset cards") || mixedTT.HasText("0 reset cards") {
		t.Fatalf("mixed reset card visibility mismatch: %q", mixedTT.Texts())
	}
}

func TestUsageSettingsPersistWithoutChangingConversation(t *testing.T) {
	app, tt := testApp(t)
	app.Usage = usageFixture().Usage
	app.Section, app.SettingsTab = "Settings", desktopui.AccountSettingsTab
	app.Refresh()
	tt.Frame()
	if !tt.HasText("Official accounts") || !tt.HasText("Local subscriptions") || !tt.HasText("17% used") || !tt.HasText("Gemini Models · 7 days") || !tt.HasText("24% used") {
		t.Fatalf("account page is missing sign-in overview or usage: %q", tt.Texts())
	}
	if _, ok := tt.Find("Usage"); !ok {
		t.Fatal("usage stats tab missing from settings")
	}
	saveUsageImage(t, tt, "account-subscriptions")
	tt.Scroll(ui.Point{X: 800, Y: 600}, 0, 1200)
	tt.Frame()
	if err := tt.Click("Menu bar usage"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Automatic"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyRight)
	if err := tt.Click("Agent"); err != nil {
		t.Fatal(err)
	}
	p := desktopui.LoadUsagePreferences()
	if !p.Hidden || p.Agent != "claude" || !p.AgentIcon || app.C.(*controller.Controller).Active() != 0 {
		t.Fatalf("usage preferences were not saved independently: %+v", p)
	}
	saveUsageImage(t, tt, "account-menu-bar")
	data := resetTestDisplay(t)
	if err := json.Unmarshal([]byte(`{"credits":{"hasCredits":true,"balance":"12.5"}}`), data.Limits.RateLimits); err != nil {
		t.Fatal(err)
	}
	app.C.(*controller.Controller).AccountState = data
	app.Refresh()
	tt.Frame()
	if !tt.HasText("Extra credits") || !tt.HasText("12.5") || !tt.HasText("4 available") || !tt.HasText("Subscription quota is unavailable for this account") || tt.HasText("17% used") {
		t.Fatalf("account details lost data or duplicated Codex quota: %q", tt.Texts())
	}
}

func TestUsageTraySelectionAndNativeTitle(t *testing.T) {
	readings := []agentusage.Reading{{Agent: "claude", Windows: []agentusage.Window{{Used: 40}}}, {Agent: "codex", Windows: []agentusage.Window{{Used: 0}, {Used: 100}}}}
	if r := agentusage.SelectedUsage(readings, ""); r == nil || r.Agent != "codex" || agentusage.TrayTitle(r) != "100% · 0%" {
		t.Fatal("auto selection does not prefer Codex or inverts remaining quota")
	}
	readings[1].Error = "not available"
	if agentusage.SelectedUsage(readings, "codex") != nil || agentusage.TrayTitle(nil) != "—" || agentusage.SelectedUsage(readings, "").Agent != "claude" {
		t.Fatal("missing fixed account fell back or was shown as zero")
	}
	miyaIcon := desktopui.UsageTrayIconFor("")
	for _, agent := range []string{"", "codex", "claude", "antigravity"} {
		icon := desktopui.UsageTrayIconFor(agent)
		if agent != "" && bytes.Equal(icon, miyaIcon) {
			t.Fatalf("%q tray icon fell back to Miya", agent)
		}
		img, err := png.Decode(bytes.NewReader(icon))
		if err != nil || img.Bounds().Dx() != 36 || img.Bounds().Dy() != 36 {
			t.Fatalf("invalid %q tray icon: %v", agent, err)
		}
		for y := 0; y < 36; y++ {
			for x := 0; x < 36; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				if r != 0 || g != 0 || b != 0 {
					t.Fatal("tray template is not monochrome")
				}
			}
		}
	}
}

func TestUsageStatusDoesNotTreatFailureAsUpdate(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		r    agentusage.Reading
		busy bool
		want string
	}{
		{want: "Not updated yet"}, {busy: true, want: "Updating"},
		{r: agentusage.Reading{At: now, Error: "failed"}, want: "Checked just now"},
		{r: agentusage.Reading{At: now, Windows: []agentusage.Window{{Used: 0}}}, want: "Updated just now"},
	} {
		if got := desktopui.UsagePanelStatus(tc.r, tc.busy, now); got != tc.want {
			t.Fatalf("got %q, want %q", got, tc.want)
		}
	}
}

func TestUsagePanelGroupsMultipleProfilesUnderOneAgentTab(t *testing.T) {
	now := time.Now()
	app := &desktopui.App{Usage: &desktopui.DesktopUsage{
		Prefs:      desktopui.UsagePreferences{Agent: "codex"},
		PanelAgent: "codex",
		Readings: []agentusage.Reading{
			{
				Agent: "codex", ProfileID: "codex-default", ProfileName: "Codex",
				Account: "primary@example.com", Plan: "plus", At: now,
				Windows: []agentusage.Window{
					{Name: "5 hours", Used: 17, Reset: "11-01 19:00"},
					{Name: "7 days", Used: 62, Reset: "11-07 09:00"},
				},
			},
			{
				Agent: "codex", ProfileID: "codex-dev1", ProfileName: "dev1",
				Account: "dev1@example.com", Plan: "pro", At: now,
				Windows: []agentusage.Window{
					{Name: "5 hours", Used: 42, Reset: "11-01 21:00"},
					{Name: "7 days", Used: 85, Reset: "11-08 10:00"},
				},
			},
			{
				Agent: "claude", ProfileID: "claude-code-default", ProfileName: "Claude Code",
				At: now, SignedIn: true,
				Windows: []agentusage.Window{{Name: "5 hours", Used: 25}},
			},
		},
	}}
	for _, tc := range []struct {
		name       string
		appearance string
		dark       bool
	}{
		{name: "usage-multi-codex-light", appearance: "light", dark: false},
		{name: "usage-multi-codex-dark", appearance: "dark", dark: true},
	} {
		app.Appearance = tc.appearance
		h := app.Usage.Height()
		tt := ui.NewTester(app.UsagePanelView, desktopui.UsagePanelWidth, float32(h))
		tt.SetDark(tc.dark)
		tt.Frame()
		for _, want := range []string{"Codex", "dev1", "primary@example.com", "dev1@example.com", "17%", "42%", "plus", "pro"} {
			if !tt.HasText(want) {
				t.Fatalf("%s: missing %q in %q", tc.name, want, tt.Texts())
			}
		}
		if _, ok := tt.Find("View Codex usage"); !ok {
			t.Fatalf("%s: missing single Codex tab", tc.name)
		}
		saveUsageImage(t, tt, tc.name)
	}
}

func TestUsagePanelSingleAntigravityProfile(t *testing.T) {
	r := agentusage.Reading{
		Agent: catalog.Antigravity, ProfileID: "antigravity-default", ProfileName: "Antigravity",
		Account: "demo231@example.com", Plan: "Google AI Pro", SignedIn: true,
		Windows: []agentusage.Window{
			{Name: "Gemini Models · 7 days", Used: 24, DurationMins: 10080, Reset: "12-19 09:00"},
			{Name: "Gemini Models · 5 hours", Used: 8, DurationMins: 300, Reset: "12-16 13:00"},
			{Name: "Claude and GPT models · 7 days", Used: 12, DurationMins: 10080, Reset: "12-19 09:00"},
			{Name: "Claude and GPT models · 5 hours", Used: 0, DurationMins: 300, Reset: "12-16 13:00"},
		},
	}
	app := &desktopui.App{Usage: &desktopui.DesktopUsage{PanelAgent: r.Agent, Readings: []agentusage.Reading{r}}}
	for _, theme := range []string{"light", "dark"} {
		app.Appearance = theme
		h := app.Usage.Height()
		tt := ui.NewTester(func() {
			now := ui.Current().Now()
			app.Usage.Readings[0].At = now
			for i, w := range r.Windows {
				r.Windows[i].ResetsAt = now.Add(time.Duration(w.DurationMins) * time.Minute / 2).Unix()
			}
			app.UsagePanelView()
		}, desktopui.UsagePanelWidth, float32(h))
		tt.SetDark(theme == "dark")
		tt.Frame()
		assertUsageControls(t, tt, h)
		var names, plans int
		for _, text := range tt.Texts() {
			switch text {
			case r.ProfileName:
				names++
			case r.Plan:
				plans++
			}
		}
		if names != 2 || plans != 1 { // The agent tab and profile header share the same name.
			t.Fatalf("%s: expected one profile header and no duplicate plan in %q", theme, tt.Texts())
		}
		first, ok := tt.Find(r.Windows[0].Name)
		if !ok {
			t.Fatalf("%s: missing first quota window in %q", theme, tt.Texts())
		}
		for _, label := range []string{r.Account, r.Plan} {
			rect, ok := tt.Find(label)
			if !ok || rect.W <= 0 || rect.Y < desktopui.UsagePanelHeader || rect.Y+rect.H > first.Y {
				t.Fatalf("%s: %q must be visible above the first quota window: %v", theme, label, rect)
			}
		}
		for _, w := range r.Windows {
			bar, ok := tt.Find("Quota progress " + w.Name)
			if !ok || bar.Y+bar.H > float32(h-desktopui.UsagePanelFooter) {
				t.Fatalf("%s: quota bar %q is missing or clipped: %v", theme, w.Name, bar)
			}
		}
		tt.SetLocale("zh-Hans")
		tt.Frame()
		if !tt.HasText("刚刚更新") {
			t.Fatalf("untranslated update status in %q", tt.Texts())
		}
		saveUsageImage(t, tt, "usage-single-antigravity-"+theme)
		tt.SetLocale("en")
		tt.Frame()
	}
}
