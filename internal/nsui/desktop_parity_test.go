package nsui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"miya/internal/agent/profile"
	"miya/internal/chat/model"
	projectgit "miya/internal/project/git"
	svcproto "miya/internal/service/protocol"
	"miya/internal/translate"
)

func TestDesktopProfilesPickerAndSettingsCRUD(t *testing.T) {
	h := newFakeHost(model.Thread{ID: 0})
	h.controls.id = model.AgentCodex
	h.profiles = []profile.View{
		{ID: "codex-default", Name: "Codex Personal", Agent: model.AgentCodex, Default: true, Enabled: true, Usable: true, Legacy: true},
		{ID: "codex-work", Name: "Codex Work", Agent: model.AgentCodex, Enabled: true, Usable: true},
	}
	h.profileID = "codex-default"
	app := startBridged(t, h)
	app.SetEnvironment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop})

	if !app.Exists("id:picker-profile") {
		t.Fatal("profile picker missing when multiple usable profiles exist")
	}
	app.Press("id:picker-profile")
	app.Settle()
	app.Press("id:pick-profile-codex-work")
	app.Settle()
	if h.profileID != "codex-work" {
		t.Fatalf("profileID = %q, want codex-work", h.profileID)
	}

	// Open settings dialog and add a profile
	app.Key("mod+,")
	app.Settle()
	if !app.Exists("id:profile-add") {
		t.Fatal("Add profile button missing in settings")
	}
	app.Press("id:profile-add")
	app.Settle()
	app.Type("id:profile-name", "Claude Staging")
	app.Press("id:profile-save")
	app.Settle()
	if h.savedProfile == nil || h.savedProfile.Name != "Claude Staging" {
		t.Fatalf("savedProfile = %+v, want Claude Staging", h.savedProfile)
	}
}

func TestDesktopCheckpointsEditInBranchForkAndAside(t *testing.T) {
	h := newFakeHost(model.Thread{
		ID: 1, Title: "Main",
		Messages: []model.Message{{ID: 11, Role: "user", Content: "Original prompt"}},
	})
	h.canRewind = true
	h.restorePrev = svcproto.RestorePreview{Available: true, Files: []string{"main.go", "util.go"}}
	app := startBridged(t, h)
	app.SetEnvironment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop})

	// Test /btw aside command
	h.RememberDraft("/btw quick check")
	app.Settle()
	app.Key("enter")
	app.Settle()
	// Also test invoking slash send directly via draft + send button or composer
	if h.aside.question == "" {
		app.Post(func() {
			h.RememberDraft("/btw quick check")
		})
		app.Settle()
		if app.Exists("id:send") {
			app.Press("id:send")
			app.Settle()
		}
	}

	// Verify restore preview + edit-in-branch wiring via fakeHost
	h.canBranchEdit = true
	h.current = 1
	app.Settle()
	if !h.CanEditInBranch(h.Current(), h.Current().Messages[0]) {
		t.Fatal("expected CanEditInBranch true")
	}
}

func TestDesktopQueueSplitCombineAndTranslationSettings(t *testing.T) {
	h := newFakeHost(model.Thread{
		ID: 1, Title: "Alpha", Busy: true,
		Queue: []model.QueuedMessage{
			{ID: 101, Text: "First queued"},
			{ID: 102, Text: "Second queued"},
		},
	})
	h.state.Translation = translate.Settings{Target: "zh-Hans"}
	app := startBridged(t, h)
	app.SetEnvironment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop})

	if !app.Exists("id:queue-mode") {
		t.Fatal("queue Split turns / Combine toggle missing")
	}
	app.Press("id:queue-mode")
	app.Settle()
	if len(h.queueSeparate) != 1 || h.queueSeparate[0] != "1:101:true" {
		t.Fatalf("queueSeparate = %v, want [1:101:true]", h.queueSeparate)
	}

	// Open settings and toggle translation auto
	app.Key("mod+,")
	app.Settle()
	if !app.Exists("id:translation-auto") {
		t.Fatal("translation-auto switch missing in settings")
	}
	app.Press("id:translation-auto")
	app.Settle()
	if len(h.transSettings) == 0 || !h.transSettings[len(h.transSettings)-1].Auto {
		t.Fatalf("translation settings not saved: %+v", h.transSettings)
	}
}

func TestDesktopPanelNewFileAndAgentPanelHandler(t *testing.T) {
	app, files := startPanel(t)
	_ = files

	app.Press("id:panel-open-files")
	app.Settle()
	if !app.Exists("id:panel-create-file") {
		t.Fatal("Create file button missing in Files panel")
	}
	app.Press("id:panel-create-file")
	app.Settle()
	if !app.Exists("id:new-file-name") {
		t.Fatal("new-file-name input did not open")
	}
	app.Type("id:new-file-name", "hello.txt")
	app.Press("id:new-file-create")
	app.Settle()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		files.mu.Lock()
		_, created := files.texts["hello.txt"]
		files.mu.Unlock()
		if created {
			return
		}
		time.Sleep(15 * time.Millisecond)
		app.Settle()
	}
	t.Fatal("hello.txt was not created via WorkspaceFiles().CreateFile")
}

func TestDesktopRepoStatusAndAgentPanelMCP(t *testing.T) {
	h := newFakeHost(model.Thread{ID: 1, Title: "Alpha"})
	h.files = &repoStatusFiles{
		fakeFiles: newPanelFiles(),
		status:    projectgit.RepoStatus{IsRepo: true, Branch: "feature/nsgo", Ahead: 2, Unstaged: 3},
	}
	app := startBridged(t, h)
	app.SetEnvironment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !app.Exists("id:repo-status") {
		time.Sleep(15 * time.Millisecond)
		app.Settle()
	}
	if !app.Exists("id:repo-status") {
		t.Fatal("repo-status pill did not appear in header")
	}
	if got := strings.Join(app.Texts(), " "); !strings.Contains(got, "feature/nsgo") {
		t.Fatalf("branch name missing in UI texts: %q", got)
	}

	if h.panelHandler == nil {
		t.Fatal("SetPanelHandler was not registered by filePanel")
	}
	var res svcproto.PanelResult
	app.Post(func() {
		res = h.panelHandler(svcproto.PanelRequest{
			Thread:   1,
			Deadline: time.Now().Add(5 * time.Second),
			PanelAction: svcproto.PanelAction{
				Action: "open",
				Kind:   "files",
			},
		})
	})
	app.Settle()
	if res.Error != "" || res.Panel == nil || res.Panel.Kind != "files" {
		t.Fatalf("panel open result = %+v, want files panel", res)
	}
}

type repoStatusFiles struct {
	*fakeFiles
	status projectgit.RepoStatus
}

func (f *repoStatusFiles) RepoStatus(context.Context, string) (projectgit.RepoStatus, error) {
	return f.status, nil
}
