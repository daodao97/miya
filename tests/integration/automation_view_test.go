package integration

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/automation"
	"miya/internal/controller"
	"miya/internal/widgets"
)

func automationSnapshot(t *testing.T, tt *ui.Tester, name string) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestAutomationsPage(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.Cwd = t.TempDir()
	c.StartAutomations(filepath.Join(t.TempDir(), "automations.json"), false)
	now := atLocal("2026-11-02 08:30")
	c.Auto.Now = func() time.Time { return now }
	issue, err := c.Auto.Save(automation.Automation{Name: "每日 Issue 分拣", Project: c.Cwd, Agent: appmodel.AgentClaude, Instructions: "查看最近 24 小时新开的 Issue。值得处理的直接修复并补测试，修不了的列出来说明原因。", Request: "每个工作日 9 点看新 Issue，能修就修", Schedule: "0 9 * * 1-5", Check: "go test ./...", Rounds: 3, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	c.Auto.Store.AddRun(issue.ID, automation.Run{Started: atLocal("2026-11-01 09:00"), Finished: atLocal("2026-11-01 09:14"), Round: 2, Rounds: 3, Result: automation.Passed, Summary: "修复 #142 时区判断，补了测试", Thread: 99})
	c.Auto.Store.AddRun(issue.ID, automation.Run{Started: atLocal("2026-10-31 09:00"), Finished: atLocal("2026-10-31 09:31"), Round: 3, Rounds: 3, Result: automation.Failed, Summary: "检查未通过：FAIL demo/auth"})
	if _, err := c.Auto.Save(automation.Automation{Name: "仓库日报", Project: c.Cwd, Agent: appmodel.AgentCodex, Instructions: "写今天的仓库日报", Schedule: "0 18 * * *"}); err != nil {
		t.Fatal(err)
	}
	snapshot := func(name string) {
		if os.Getenv("MIYA_SNAPSHOT") == "" {
			return
		}
		appearance := app.Appearance
		for _, mode := range []string{"light", "dark"} {
			app.Appearance = mode
			app.Refresh()
			tt.Frame()
			tt.Advance(500 * time.Millisecond)
			automationSnapshot(t, tt, name+"-"+mode)
			tt.Resize(780, 700)
			tt.Advance(500 * time.Millisecond)
			automationSnapshot(t, tt, name+"-compact-"+mode)
			tt.Resize(1180, 820)
		}
		app.Appearance = appearance
		app.Refresh()
		tt.Frame()
	}
	app.ShowAutomations()
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"Automations", "每日 Issue 分拣", "Weekdays 9:00", "Failed · 3/3 turns", "仓库日报", "Paused", "New"} {
		if !tt.HasText(want) {
			t.Fatalf("list lacks %q: %q", want, tt.Texts())
		}
	}
	tt.Resize(780, 700)
	tt.Advance(time.Second)
	for _, label := range []string{issue.Name, "Enabled · " + issue.Name, "Run now", "Open last conversation"} {
		if box, ok := tt.Find(label); !ok || box.W < 24 || box.X+box.W > 780 {
			t.Fatalf("compact automation row lost %q: %v", label, box)
		}
	}
	tt.Resize(1180, 820)
	tt.Advance(time.Second)
	snapshot("automations-list")

	app.Autos.Page, app.Autos.Detail = "detail", issue.ID
	app.Refresh()
	tt.Frame()
	for _, want := range []string{"Run history", "Run now", "修复 #142 时区判断，补了测试", "go test ./...", "Last 2 runs"} {
		if !tt.HasText(want) {
			t.Fatalf("detail lacks %q: %q", want, tt.Texts())
		}
	}
	snapshot("automations-detail")

	app.OpenAutomationForm(nil)
	app.Autos.Request = "每个工作日早上 9 点看一下新 Issue，能修的修掉并保证 go test 通过，修不过就多试两次"
	draft := automation.ViewOf(issue, nil, false, now)
	draft.ID = ""
	app.Autos.Draft = &draft
	app.Refresh()
	tt.Frame()
	for _, want := range []string{"New automation", "Generated settings", "Ready", "Up to 3 turns", "0 9 * * 1-5", "Create"} {
		if !tt.HasText(want) {
			t.Fatalf("form lacks %q: %q", want, tt.Texts())
		}
	}
	if tt.HasText("Passed") {
		t.Fatal("the draft must not claim an unexecuted check passed")
	}
	snapshot("automations-form")

	app.Autos.Draft.TimeMissing = true
	app.Refresh()
	tt.Frame()
	if !tt.HasText("Schedule needed") {
		t.Fatalf("missing time not shown: %q", tt.Texts())
	}
	app.Autos.Draft, app.Autos.Drafting = nil, true
	app.Refresh()
	tt.Frame()
	if !tt.HasText("Generating…") {
		t.Fatalf("drafting not shown: %q", tt.Texts())
	}
	snapshot("automations-drafting")
}

func TestAutomationDraftRequiresButton(t *testing.T) {
	app, tt := testApp(t)
	app.ShowAutomations()
	app.OpenAutomationForm(nil)
	tt.Frame()
	if err := tt.Click("Generate settings"); err != nil {
		t.Fatal(err)
	}
	if app.Autos.DraftErr != "" || app.Autos.Drafting {
		t.Fatal("empty input started generation")
	}
	if err := tt.Click("What to do"); err != nil {
		t.Fatal(err)
	}
	tt.Type("每天 14 点清理存储空间")
	tt.Frame()
	if app.Autos.Request == "" {
		t.Fatal("request input was not updated")
	}
	if generate, ok := tt.AccessByRole(ui.RoleButton, "Generate settings"); !ok || generate.Disabled {
		t.Fatal("typing did not enable generation")
	}
	// Wait past the former debounce interval to catch accidental auto-generation.
	time.Sleep(1100 * time.Millisecond)
	tt.Frame()
	if app.Autos.Drafting || app.Autos.Draft != nil || app.Autos.DraftErr != "" {
		t.Fatal("typing started generation")
	}
	if err := tt.Click("Claude Code"); err != nil {
		t.Fatal(err)
	}
	if app.Autos.Agent != appmodel.AgentClaude || app.Autos.Drafting || app.Autos.DraftErr != "" {
		t.Fatal("agent selection started generation")
	}
	if err := tt.Click("Generate settings"); err != nil {
		t.Fatal(err)
	}
	// This controller has no service. Its error proves the button sent a request
	// without launching a real agent in the test.
	if app.Autos.DraftErr != "Automations require the Miya background service" {
		t.Fatalf("button did not request generation: %q", app.Autos.DraftErr)
	}
}

func TestAutomationInputDiscardsOldDraft(t *testing.T) {
	app, tt := testApp(t)
	app.ShowAutomations()
	app.OpenAutomationForm(nil)
	app.Autos.Request = "每天 9 点运行测试"
	app.Autos.Draft = &automation.View{Automation: automation.Automation{Name: "Old settings"}}
	app.Refresh()
	tt.Advance(time.Second)
	if err := tt.Click("What to do"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyEnd)
	tt.Type("，报告")
	tt.Frame()
	tt.Type("失败原因")
	tt.Frame()
	if app.Autos.Request != "每天 9 点运行测试，报告失败原因" {
		t.Fatalf("invalidating a draft lost part of the request: %q", app.Autos.Request)
	}
	if app.Autos.Draft != nil || app.Autos.Drafting || tt.HasText("Ready") {
		t.Fatalf("edited request kept old settings ready to save: request=%q draft=%v drafting=%v", app.Autos.Request, app.Autos.Draft, app.Autos.Drafting)
	}
	// With no settings yet, the form says which triggers a request can ask for.
	if !tt.HasText("Triggers you can ask for") || !tt.HasText("disk_free") || !tt.HasText("memory_free") {
		t.Fatal("the form does not list the ready-made triggers")
	}
	if err := tt.Click("Create"); err != nil {
		t.Fatal(err)
	}
	if app.Autos.Saving || app.Autos.DraftErr != "" {
		t.Fatal("edited request allowed saving old settings")
	}
}

func TestSharedWebhookVisibleWithoutAutomations(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.StartAutomations(filepath.Join(t.TempDir(), "automations.json"), false)
	app.ShowAutomations()
	tt.Frame()
	tt.Frame()
	// The address belongs to Settings; Automations only links to it.
	if !tt.HasText("No automations yet") || tt.HasText("Copy webhook URL") {
		t.Fatalf("automations page should link to the webhook, not show it: %q", tt.Texts())
	}
	if err := tt.Click("Webhook"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if app.Section != "Settings" {
		t.Fatalf("webhook link opened %q", app.Section)
	}
	url := "https://tailcat-webhook.daodao973597.workers.dev/push/tcw_" + strings.Repeat("b", 64)
	app.Webhook.View = &automation.WebhookView{Enabled: true, URL: url, Messages: []automation.WebhookMessage{{ID: "msg", At: time.Now(), Data: "deploy finished", Detail: "No matching automation"}}}
	app.Refresh()
	tt.Frame()
	for _, text := range []string{"Miya webhook", url, "Copy webhook URL", "deploy finished", "No matching automation"} {
		if !tt.HasText(text) {
			t.Fatalf("shared inbox missing %q: %q", text, tt.Texts())
		}
	}
	if err := tt.Click("Copy webhook URL"); err != nil {
		t.Fatal(err)
	}
	if tt.Clipboard() != url {
		t.Fatal("global webhook address was not copied")
	}
	automationSnapshot(t, tt, "desktop-shared-webhook")
}

func TestAutomationsEditProfileSnapshots(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.Cwd = t.TempDir()
	c.ClaudeBinary = "/bin/echo"
	c.Profiles = profile.Config{
		Version: profile.CurrentVersion,
		Defaults: map[string]string{
			appmodel.AgentCodex:  profile.LegacyID(appmodel.AgentCodex),
			appmodel.AgentClaude: profile.LegacyID(appmodel.AgentClaude),
		},
		Profiles: []profile.Profile{
			{
				ID:       profile.LegacyID(appmodel.AgentCodex),
				Agent:    appmodel.AgentCodex,
				Name:     "Codex",
				Legacy:   true,
				Enabled:  true,
				AuthMode: profile.AuthNative,
			},
			{
				ID:       profile.LegacyID(appmodel.AgentClaude),
				Agent:    appmodel.AgentClaude,
				Name:     "Claude Code",
				Legacy:   true,
				Enabled:  true,
				AuthMode: profile.AuthNative,
			},
			{
				ID:        "claude-work",
				Agent:     appmodel.AgentClaude,
				Name:      "Claude Work",
				Enabled:   true,
				AuthMode:  profile.AuthNative,
				ConfigDir: t.TempDir(),
			},
		},
	}
	c.AgentAccounts = map[string]bool{
		appmodel.AgentCodex:  true,
		appmodel.AgentClaude: true,
	}
	c.StartAutomations(filepath.Join(t.TempDir(), "automations.json"), false)
	now := atLocal("2026-11-02 08:30")
	c.Auto.Now = func() time.Time { return now }
	saved, err := c.Auto.Save(automation.Automation{
		Name:         "每日 Issue 巡检",
		Project:      c.Cwd,
		Agent:        appmodel.AgentCodex,
		ProfileID:    profile.LegacyID(appmodel.AgentCodex),
		Request:      "每个工作日早上 9 点检查新 Issue 并运行测试",
		Instructions: "检查最近 24 小时新开的 Issue，能修复的修复并运行 go test ./...",
		Schedule:     "0 9 * * 1-5",
		Check:        "go test ./...",
		Rounds:       3,
		Enabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ev := c.Auto.View(saved, now)
	app.ShowAutomations()
	app.OpenAutomationForm(&ev)
	tt.Frame()
	if err := tt.Click("Claude Code"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Claude Work"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(400 * time.Millisecond)
	if app.Autos.Draft == nil || !tt.HasText("Save and run once") || !tt.HasText("Save") {
		t.Fatalf("expected edit form to keep draft and Save and run once after switching agent/profile: %q", tt.Texts())
	}

	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	app.Appearance = "light"
	app.Refresh()
	tt.Frame()
	automationSnapshot(t, tt, "automations-edit-profile-light")

	app.Appearance = "dark"
	app.Refresh()
	tt.Frame()
	automationSnapshot(t, tt, "automations-edit-profile-dark")

	app.Appearance = "light"
	widgets.ApplyDesktopPalette(false)
}

func TestAcceptAutomationReport(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			app.Appearance = theme
			app.ApplyAppearance()
			tt.Resize(1100, 1350)
			c := app.C.(*controller.Controller)
			c.StartAutomations(filepath.Join(t.TempDir(), "automations.json"), false)
			a, err := c.Auto.Save(automation.Automation{Name: "Release audit", Project: c.Cwd, Agent: appmodel.AgentClaude, Instructions: "Review the release", Schedule: "0 9 * * *"})
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			c.Auto.Store.AddRun(a.ID, automation.Run{Started: now.Add(-time.Minute), Finished: now, Result: automation.Passed, Verdict: automation.VerdictUnchecked, Report: &automation.Report{Summary: "Exported release notes", Artifacts: []string{"release.md"}, Coverage: &automation.Coverage{Expected: 3, Included: 2, Missing: []string{"iOS"}}}})
			app.ShowAutomations()
			tt.Frame()
			tt.Frame()
			app.Autos.Page, app.Autos.Detail = "detail", a.ID
			app.Refresh()
			tt.Advance(time.Second)
			automationSnapshot(t, tt, "accept-"+theme)
			for _, label := range []string{"Accept report", "Undo acceptance"} {
				if err := tt.Click(label); err != nil {
					t.Fatal(err, tt.Texts())
				}
				tt.Advance(time.Second)
				r, _ := c.Auto.Store.LastRun(a.ID)
				if r.AcceptedAt.IsZero() != (label == "Undo acceptance") || r.Verdict != automation.VerdictUnchecked || !r.Handled.IsZero() {
					t.Fatal(r)
				}
			}
		})
	}
}

func TestAutomationsSidebarRepeatedClickDoesNotFlicker(t *testing.T) {
	app, tt := testApp(t)
	defer tt.Close()
	c := app.C.(*controller.Controller)
	c.StartAutomations(filepath.Join(t.TempDir(), "automations.json"), false)
	if _, err := c.Auto.Save(automation.Automation{
		Name:         "Daily smoke check",
		Project:      c.Cwd,
		Agent:        appmodel.AgentCodex,
		Instructions: "Run smoke tests",
		Schedule:     "0 9 * * *",
		Enabled:      true,
	}); err != nil {
		t.Fatal(err)
	}
	// Open Automations via sidebar click.
	if err := tt.Click("Automations"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	before, ok := tt.Find("Daily smoke check")
	if !ok {
		t.Fatalf("automation row not rendered: %q", tt.Texts())
	}

	// Clicking Automations repeatedly while already on the list must not jump
	// layout or stack the row vertically on an intermediate frame.
	for i := 0; i < 4; i++ {
		if err := tt.Click("Automations"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		after, ok := tt.Find("Daily smoke check")
		if !ok {
			t.Fatalf("click %d hid automation row", i)
		}
		if after != before {
			t.Fatalf("click %d shifted automation row (flicker): before=%+v after=%+v", i, before, after)
		}
	}

	// Background thread revision ticks must not rebuild or shift the Automations list.
	for i := 0; i < 4; i++ {
		c.SetRevision(c.Revision() + 1)
		tt.Frame()
		after, ok := tt.Find("Daily smoke check")
		if !ok || after != before {
			t.Fatalf("background revision %d shifted automation row: before=%+v after=%+v", i, before, after)
		}
	}
}
