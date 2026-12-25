package integration

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/controller"
	"miya/internal/memory"
	"miya/internal/memory/extractor/extractortest"
	"miya/internal/memory/manager"
	"miya/internal/mobile"
	phoneproto "miya/internal/phone/protocol"
	desktopui "miya/internal/ui"
)

func TestMemoryManagementPageAndPromotionPreview(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark-%v", dark), func(t *testing.T) {
			app, tt := testApp(t)
			c := app.C.(*controller.Controller)
			attachMemory(t, c)
			if dark {
				app.Appearance = "dark"
			} else {
				app.Appearance = "light"
			}
			e := completeMemory(t, c, "memorySave", manager.Request{Kind: "fact", Content: "本周暂缓手机协议升级"}).(memory.Entry)
			list := completeMemory(t, c, "memoryList", manager.Request{}).(manager.List)
			tt.Frame()
			app.MemoryRevisionSeen = c.MemoryRevision
			app.Section = "Settings"
			app.SettingsTab = desktopui.MemorySettingsTab
			app.Memories = desktopui.MemoryUI{Scope: "project", Project: c.Cwd, List: list, LoadedAt: time.Now()}
			app.Refresh()
			tt.Frame()
			for _, want := range []string{"Shared memory", "Current project", "User preferences", "本周暂缓手机协议升级", "Forget", "Edit", "Promote to project file…", "Use memory tools in this project", "Include user preferences in searches", "Automatically recall relevant memories when sending", "Automatically extract memories after each turn"} {
				if !tt.HasText(want) {
					t.Fatalf("missing %s: %q", want, tt.Texts())
				}
			}
			automationSnapshot(t, tt, fmt.Sprintf("memory-list-dark-%v", dark))
			tt.Scroll(ui.Point{X: 700, Y: 500}, 0, 400)
			tt.Frame()
			if err := tt.Click("Edit"); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"Edit memory", "Save memory", "Cancel"} {
				if !tt.HasText(want) {
					t.Fatalf("missing form %s", want)
				}
			}
			automationSnapshot(t, tt, fmt.Sprintf("memory-form-dark-%v", dark))
			if err := tt.Click("Cancel"); err != nil {
				t.Fatal(err)
			}
			app.Memories.Promotion = &manager.Promotion{File: "AGENTS.md", After: "长期约定\n"}
			app.Memories.Id = e.ID
			app.Memories.Version = e.Version
			app.Memories.Content = e.Content
			app.Memories.File = "AGENTS.md"
			app.Refresh()
			tt.Frame()
			if !tt.HasText("Confirm writing to project file") {
				t.Fatalf("promotion lacked final confirmation: %q", tt.Texts())
			}
			automationSnapshot(t, tt, fmt.Sprintf("memory-promotion-dark-%v", dark))
		})
	}
}

func TestMemoryExtractorPickerSavesAgentWithoutEnablingAutomation(t *testing.T) {
	extractortest.FakeCodex(t)
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	attachMemory(t, c)
	c.ClaudeBinary = "configured-claude"
	d := &testDispatch{}
	c.Run = d.push
	list := completeMemory(t, c, "memoryList", manager.Request{}).(manager.List)
	d.drain()
	app.Section = "Settings"
	app.SettingsTab = desktopui.MemorySettingsTab
	app.MemoryRevisionSeen = c.MemoryRevision
	app.Memories = desktopui.MemoryUI{Scope: "project", Project: c.Cwd, List: list, LoadedAt: time.Now()}
	app.Refresh()
	tt.Frame()
	if err := tt.Click("Memory extraction agent: Codex"); err != nil {
		t.Fatal(err)
	}
	scope, _ := memory.ProjectScope(c.Cwd)
	waitCodexResume(t, c, d, func() bool {
		_, settings, _, err := c.Memories().Store.List(scope)
		return err == nil && settings.ExtractionAgent() == appmodel.AgentCodex && !app.Memories.Busy
	})
	_, settings, _, _ := c.Memories().Store.List(scope)
	if settings.AutoExtract || settings.AutoInject {
		t.Fatal("choosing extractor unexpectedly enabled automation")
	}
	tt.Frame()
	d.drain()
}

func TestMemoryExtractionFailureReasonVisible(t *testing.T) {
	app, tt := testApp(t)
	attachMemory(t, app.C.(*controller.Controller))
	app.Section, app.SettingsTab = "Settings", desktopui.MemorySettingsTab
	app.Memories = desktopui.MemoryUI{Scope: "project", Project: app.C.(*controller.Controller).Cwd, LoadedAt: time.Now(), List: manager.List{
		Extraction: memory.ExtractionStatus{Failed: 1, LastError: "Extraction input exceeds the limit. Skipped this turn."},
	}}
	app.Refresh()
	tt.Frame()
	if !tt.HasText("Latest extraction issue: Extraction input exceeds the limit. Skipped this turn.") {
		t.Fatalf("missing extraction diagnostic: %q", tt.Texts())
	}
}

func TestMemoryExplicitNoticeContainsScopeAndUndo(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	attachMemory(t, c)
	e := completeMemory(t, c, "memorySave", manager.Request{Scope: "user", Kind: "preference", Content: "偏好中文解释"}).(memory.Entry)
	tt.Frame()
	notice := &model.MemoryNotice{Explicit: true, Scope: "user", ID: e.ID, Version: e.Version}
	c.SetThreads([]model.Thread{{ID: 1, ServerID: "session", HistoryLoaded: true, Messages: []model.Message{{ID: 10, Role: "user", Content: "记住"}, {ID: 11, Role: "tool", Kind: "commandExecution"}, {ID: 12, Role: "tool", Kind: "commandExecution"}, {ID: 13, Role: "memory", Memory: notice}}}})
	c.SetActive(1)
	key := fmt.Sprintf("/%s/%s/%d", notice.Scope, notice.ID, notice.Version)
	app.MemoryRevisionSeen = c.MemoryRevision
	app.MemoryNotes = map[string]*desktopui.MemoryNoticeUI{key: {Entry: e, LoadedAt: time.Now()}}
	tt.Frame()
	for _, want := range []string{"Miya memory · User preferences (across projects)", "偏好中文解释", "Undo memory change"} {
		if !tt.HasText(want) {
			t.Fatalf("notice hidden: %q", tt.Texts())
		}
	}
	automationSnapshot(t, tt, "memory-notice")
	e = completeMemory(t, c, "memoryForget", manager.Request{Scope: "user", ID: e.ID, Version: e.Version}).(memory.Entry)
	tt.Frame()
	app.MemoryRevisionSeen = c.MemoryRevision
	app.MemoryNotes[key] = &desktopui.MemoryNoticeUI{Entry: e, LoadedAt: time.Now()}
	app.Refresh()
	tt.Frame()
	if tt.HasText("偏好中文解释") || tt.HasText("Undo memory change") || !tt.HasText("Forgotten") {
		t.Fatal("forgotten notice retained plaintext")
	}
}

func TestMemoryLegacyAutomaticCardsStayOutOfConversation(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	legacy := model.Message{ID: 12, Role: "memory", Kind: "memory", Memory: &model.MemoryNotice{Scope: "project", ID: "old", Version: 1}}
	c.SetThreads([]model.Thread{{ID: 1, ServerID: "session", HistoryLoaded: true, Messages: []model.Message{
		{ID: 10, Role: "user", Content: "项目背景"}, {ID: 11, Role: "assistant", Content: "正常回答"}, legacy,
	}}})
	c.SetActive(1)
	tt.Frame()
	if !tt.HasText("正常回答") || tt.HasText("Miya memory · Current project") || tt.HasText("Loading memory…") {
		t.Fatalf("legacy automatic card still occupies the timeline: %q", tt.Texts())
	}
	groups := msgfmt.GroupMessages([]model.Message{legacy})
	if len(groups) != 0 {
		t.Fatal("hidden memory created an empty response or activity count")
	}
	if len(c.ThreadWithID(1).Messages) != 3 {
		t.Fatal("presentation filter mutated history")
	}
}

func TestMobileMemoryReadOnlyPageAndDesktopIsolation(t *testing.T) {
	m := testMobileApp()
	m.State.Memory = true
	m.Memories = mobile.MobileMemory{Project: "/a", Scope: "project", RequestedAt: time.Now()}
	at := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	list := manager.List{Entries: []memory.Entry{{ID: "memory", Version: 1, Content: "本周暂缓手机协议升级", Kind: "fact", State: "active", ObservedAt: at}}}
	data, _ := json.Marshal(phoneproto.MemoryResult{Project: "/a", Scope: "project", List: list})
	m.ReceiveMemory(data, "")
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	openMobileDrawer(t, tt)
	if _, ok := tt.Find("Shared memory"); ok {
		t.Fatal("shared memory is still available in the drawer")
	}
	m.OpenDrawerPage("/memory")
	tt.Frame()
	for _, want := range []string{"Shared memory", "本周暂缓手机协议升级", "Current project", "User preferences"} {
		if !tt.HasText(want) {
			t.Fatalf("mobile lacks %s: %q", want, tt.Texts())
		}
	}
	for _, forbidden := range []string{"Edit", "Forget", "Undo memory change", "Save memory"} {
		if _, ok := tt.Find(forbidden); ok {
			t.Fatalf("mobile exposes %s", forbidden)
		}
	}
	automationSnapshot(t, tt, "memory-mobile")
	// A delayed response from another project must not populate this page.
	other, _ := json.Marshal(phoneproto.MemoryResult{Project: "/b", Scope: "project", List: manager.List{}})
	m.ReceiveMemory(other, "")
	if len(m.Memories.List.Entries) != 1 {
		t.Fatal("foreign response changed active page")
	}
	m.ResetDesktopState()
	if len(m.Memories.List.Entries) != 0 {
		t.Fatal("another desktop's memory retained")
	}
}

func TestMobileMemoryKeepsScrollOnRefresh(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			m := testMobileApp()
			m.State.Memory = true
			m.Memories = mobile.MobileMemory{Project: "/a", Scope: "project", RequestedAt: time.Now()}
			for i := range 12 {
				m.Memories.List.Entries = append(m.Memories.List.Entries, memory.Entry{
					ID: fmt.Sprint(i), Kind: "fact", State: "active", Content: fmt.Sprintf("Project note %d", i),
				})
			}
			m.OpenDrawerPage("/memory")
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			tt.SetDark(dark)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			checkMobileScrollOnRefresh(t, tt, "Project note 3", "Revised note", func() {
				m.Memories.List.Entries[3].Content = "Revised note"
				m.Refresh()
			})
			saveMobileNativeSnapshot(t, tt, fmt.Sprintf("memory-scrolled-dark-%v", dark))
		})
	}
}

func TestMemoryRefreshReplacesOmittedSettingsAndOldEntries(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	attachMemory(t, c)
	callbacks := make(chan func(), 4)
	c.Run = func(f func()) { callbacks <- f }
	app.Memories = desktopui.MemoryUI{Project: c.Cwd, Scope: "project", List: manager.List{Entries: []memory.Entry{{ID: "old", Content: "旧正文"}}, Settings: memory.Settings{UseUserPreferences: true}}}
	app.LoadMemory()
	for app.Memories.Loading || c.Memories().Calls > 0 {
		select {
		case f := <-callbacks:
			f()
		case <-time.After(5 * time.Second):
			t.Fatal("memory refresh did not finish")
		}
	}
	if app.Memories.Err != "" || len(app.Memories.List.Entries) != 0 || app.Memories.List.Settings.UseUserPreferences {
		t.Fatalf("refresh merged obsolete fields: %+v", app.Memories)
	}
}

func TestMemoryProjectSettingsSwitchesSaveAndPersist(t *testing.T) {
	extractortest.FakeCodex(t)
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	attachMemory(t, c)
	c.ClaudeBinary = "configured-claude"
	c.SetThreads([]model.Thread{{ID: 1, ServerID: "s1", HistoryLoaded: true}})
	c.SetActive(1)
	d := &testDispatch{}
	c.Run = d.push

	list := completeMemory(t, c, "memoryList", manager.Request{}).(manager.List)
	d.drain()
	app.Section = "Settings"
	app.SettingsTab = desktopui.MemorySettingsTab
	app.MemoryRevisionSeen = c.MemoryRevision
	app.Memories = desktopui.MemoryUI{Scope: "project", Project: c.Cwd, List: list, LoadedAt: time.Now()}
	app.Refresh()
	tt.Frame()

	scope, _ := memory.ProjectScope(c.Cwd)
	// waitCodexResume drains callbacks before each poll. Render their updates
	// before checking readiness. Draining again after Frame can rebuild the
	// switches without laying them out for the next click.
	renderReady := func() bool {
		tt.Frame()
		return !app.Memories.Busy && !app.Memories.Loading && c.Memories().Calls == 0
	}
	waitSynced := func(check func(memory.Settings) bool) {
		t.Helper()
		waitCodexResume(t, c, d, func() bool {
			if !renderReady() {
				return false
			}
			_, settings, _, err := c.Memories().Store.List(scope)
			return err == nil && check(settings) && check(app.Memories.List.Settings)
		})
	}

	if err := tt.Click("Include user preferences in searches"); err != nil {
		t.Fatal(err)
	}
	waitSynced(func(s memory.Settings) bool { return s.UseUserPreferences })

	if err := tt.Click("Automatically recall relevant memories when sending"); err != nil {
		t.Fatal(err)
	}
	waitSynced(func(s memory.Settings) bool { return s.UseUserPreferences && s.AutoInject })

	if err := tt.Click("Automatically extract memories after each turn"); err != nil {
		t.Fatal(err)
	}
	waitSynced(func(s memory.Settings) bool { return s.UseUserPreferences && s.AutoInject && s.AutoExtract })

	if err := tt.Click("Use automatic memory in this conversation"); err != nil {
		t.Fatal(err)
	}
	waitCodexResume(t, c, d, func() bool {
		return renderReady() && c.ThreadWithID(1).MemoryDisabled
	})

	if err := tt.Click("Use memory tools in this project"); err != nil {
		t.Fatal(err)
	}
	waitSynced(func(s memory.Settings) bool { return s.Disabled })

	if err := tt.Click("Use memory tools in this project"); err != nil {
		t.Fatal(err)
	}
	waitSynced(func(s memory.Settings) bool { return !s.Disabled && s.AutoInject && s.AutoExtract })
}
