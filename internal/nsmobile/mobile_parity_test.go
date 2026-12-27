package nsmobile

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"miya/internal/agent/profile"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/nswidgets"
	phoneproto "miya/internal/phone/protocol"
	projectgit "miya/internal/project/git"
	"miya/internal/remote"
	"miya/internal/translate"
)

func startMobileParityApp(t *testing.T, m *App) *nsgotest.App {
	t.Helper()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(nswidgets.Theme())
		return m.Render(cx)
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}))
}

func TestMobileSearchableProjectPickerAndTranslationSettings(t *testing.T) {
	m := NewMobileApp()
	m.Loaded = true
	m.Link = "miya://test"
	m.Connected = true
	m.State = phoneproto.State{
		Projects: []model.ProjectSnapshot{
			{Name: "Miya", Path: "/work/miya"},
			{Name: "Kernel", Path: "/work/kernel"},
		},
		Translate:   true,
		Translation: &translate.Settings{Target: "zh-Hans"},
	}
	var sent []remote.Request
	m.SendRequest = func(r remote.Request) error {
		sent = append(sent, r)
		return nil
	}
	app := startMobileParityApp(t, m)

	// Open searchable project picker
	app.Press("id:pick-project")
	app.Settle()
	if !app.Exists("id:project-search") {
		t.Fatal("project-search input missing")
	}
	app.Type("id:project-search", "kern")
	app.Settle()
	if app.Exists("id:select-/work/miya") {
		t.Fatal("Miya should be filtered out by search")
	}
	if !app.Exists("id:select-/work/kernel") {
		t.Fatal("Kernel missing from filtered project picker")
	}
	app.Press("id:select-/work/kernel")
	app.Settle()
	if m.Selected != "/work/kernel" {
		t.Fatalf("Selected = %q, want /work/kernel", m.Selected)
	}

	// Open Settings -> Reply translation and toggle auto-translate
	app.Post(func() { m.pages.Open("translation") })
	app.Settle()
	if !app.Exists("id:tr-auto") {
		t.Fatal("tr-auto row missing in translation settings")
	}
	app.Press("id:tr-auto")
	app.Settle()
	if m.State.Translation == nil || !m.State.Translation.Auto {
		t.Fatalf("Translation.Auto = %+v, want true", m.State.Translation)
	}
}

func TestMobileProfilesRetryWithProfileAndQueueSplit(t *testing.T) {
	m := NewMobileApp()
	m.Loaded = true
	m.Link = "miya://test"
	m.Connected = true
	m.State = phoneproto.State{
		ProfileRetry: true,
		Profiles: []profile.View{
			{ID: "codex-default", Name: "Personal", Agent: model.AgentCodex, Default: true, Enabled: true, Usable: true, Legacy: true},
			{ID: "codex-work", Name: "Work", Agent: model.AgentCodex, Enabled: true, Usable: true},
		},
		Projects: []model.ProjectSnapshot{{Name: "Miya", Path: "/work/miya"}},
	}
	var sent []remote.Request
	m.SendRequest = func(r remote.Request) error {
		sent = append(sent, r)
		return nil
	}
	m.Open = 7
	m.ShowThread(model.Thread{
		ID: 7, Agent: model.AgentCodex, ProfileID: "codex-default", Busy: true,
		Queue: []model.QueuedMessage{{ID: 1, Text: "A"}, {ID: 2, Text: "B"}},
	})
	app := startMobileParityApp(t, m)

	if !app.Exists("id:mobile-queue-mode") {
		t.Fatal("mobile-queue-mode toggle missing")
	}
	app.Press("id:mobile-queue-mode")
	app.Settle()

	m.SelectComposerProfile(model.AgentCodex, "codex-work")
	m.RetryResponse(7, 3)
	app.Settle()

	var sawSplit, sawRetryProfile bool
	for _, r := range sent {
		if r.Op == "split-queue" && r.QueuedID == 1 {
			sawSplit = true
		}
		if r.Op == "retry-with-profile" && r.TargetProfileID == "codex-work" {
			sawRetryProfile = true
		}
	}
	if !sawSplit {
		t.Fatalf("expected split-queue request, got %+v", sent)
	}
	if !sawRetryProfile {
		t.Fatalf("expected retry-with-profile request, got %+v", sent)
	}
}

func TestMobileGitReviewAndFullBotsManagement(t *testing.T) {
	m := NewMobileApp()
	m.Loaded = true
	m.Link = "miya://test"
	m.Connected = true
	m.State = phoneproto.State{
		ProjectGit:       true,
		ProjectGitReview: true,
		BotsSupported:    true,
		Bots:             []bot.View{{ID: "b1", Name: "Helper", Agent: model.AgentCodex, HomePath: "/bots/b1"}},
		Projects:         []model.ProjectSnapshot{{Name: "Miya", Path: "/work/miya"}},
	}
	var sent []remote.Request
	m.SendRequest = func(r remote.Request) error {
		sent = append(sent, r)
		return nil
	}
	app := startMobileParityApp(t, m)

	// Open Git page and verify Changes/Worktrees tabs
	app.Post(func() {
		m.OpenProjectGit("/work/miya")
		m.Git.Status = projectgit.RepoStatus{IsRepo: true, Branch: "nsgo", Unstaged: 1}
		m.Git.DiffBusy = false
		m.Git.Diff = &projectgit.DiffSnapshot{
			Added: 2, Deleted: 1,
			Files: []projectgit.ChangedFile{{Path: "main.go", Added: 2, Deleted: 1}},
		}
		m.Git.SelectedPath = "main.go"
		m.Git.OldText = "old\n"
		m.Git.NewText = "new\n"
		m.Git.SideReady = true
		m.pages.Open("git")
	})
	app.Settle()
	if !app.Exists("id:mobile-git-tabs") || !app.Exists("id:mobile-git-diff") {
		t.Fatal("mobile git diff page missing expected controls")
	}

	// Open Bots page -> Bot profile detail
	app.Post(func() {
		m.pages.Open("bots")
	})
	app.Settle()
	if !app.Exists("id:mobile-bot-new") || !app.Exists("id:mobile-bot-manage-b1") {
		t.Fatal("mobile bots management controls missing")
	}
	app.Press("id:mobile-bot-manage-b1")
	app.Settle()

	raw, _ := json.Marshal(phoneproto.BotReply{
		Action: "detail",
		Detail: &bot.Detail{
			Bot:  m.State.Bots[0],
			Soul: "Be helpful",
		},
	})
	app.Post(func() { m.ReceiveBots(raw, ""); m.change() })
	app.Settle()
	if !app.Exists("id:mbot-detail-tabs") {
		t.Fatal("mobile bot detail tabs missing after detail reply")
	}
	if !strings.Contains(strings.Join(app.Texts(), " "), "Helper") {
		t.Fatalf("bot name missing in detail view")
	}
}
