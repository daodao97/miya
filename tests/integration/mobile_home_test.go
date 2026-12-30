package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	codex "miya/internal/agent/codex/native"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/mobile"
	"miya/internal/notification"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/locales"
)

func mobileHomeFixture() *mobile.App {
	m := testMobileApp()
	m.State.Projects[0].Threads = []model.Thread{
		{ID: 1, ServerID: "recent", Title: "整理项目文档", LastActivityAt: 500},
		{ID: 2, ServerID: "approval", Title: "更新部署配置", LastActivityAt: 100},
		{ID: 3, ServerID: "older", Title: "修复登录问题", Agent: appmodel.AgentClaude, LastActivityAt: 200},
	}
	m.State.Projects[1].Threads = []model.Thread{
		{ID: 4, ServerID: "busy", Title: "实现手机端对话列表", Busy: true, LastActivityAt: 300},
		{ID: 5, ServerID: "unread", Title: "补充接口测试", Agent: appmodel.AgentClaude, LastActivityAt: 400},
	}
	m.State.Approvals = []codex.Approval{{ID: json.RawMessage(`1`), ThreadID: "approval"}}
	m.State.Notifications.Unread = []notification.Unread{{ServerID: "unread", Agent: appmodel.AgentClaude}}
	return m
}

func TestMobileDrawerGroupsConversationsByProject(t *testing.T) {
	m := mobileHomeFixture()
	m.RecentCollapsed = true
	// Cached sessions should remain visible while reconnecting too.
	m.Connected, m.Status = false, "Connecting to desktop…"
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	openMobileDrawer(t, tt)
	// Activity can show the same title before its project row.
	labels := []string{"Project proj-a", "整理项目文档", "修复登录问题", "更新部署配置", "Project proj-b"}
	for _, label := range tt.Texts() {
		if len(labels) > 0 && label == labels[0] {
			labels = labels[1:]
		}
	}
	if len(labels) > 0 {
		t.Fatalf("conversation %q is missing or out of order", labels[0])
	}
	if m.State.Projects[0].Threads[0].ServerID != "recent" {
		t.Fatal("drawer sorting changed the desktop's thread order")
	}
	if err := tt.Click("Project proj-b"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("补充接口测试") || !tt.HasText("实现手机端对话列表") || tt.HasText("整理项目文档") {
		t.Fatal("the drawer did not show the selected project's cached conversations")
	}
	if err := tt.Click("实现手机端对话列表"); err != nil {
		t.Fatal(err)
	}
	if m.Open != 4 || m.Router().Path() != "/thread" || m.Viewer.Current().ServerID != "busy" {
		t.Fatal("drawer did not open the conversation from the other project")
	}
}

func TestMobileHomeProjectSelectionKeepsDraft(t *testing.T) {
	m := testMobileApp()
	m.State.Projects[1].Threads = nil
	m.ShowProject("/b")
	tt := ui.NewTester(m.ViewRoot, 320, 568)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("Let’s build") || m.ComposerProject() != "/b" || tt.HasText("thread-one") {
		t.Fatal("home should compose in the selected project without showing conversations")
	}
	m.Draft = "保留这条草稿"
	if err := tt.Click("Select project"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if err := tt.Click("proj-a"); err != nil {
		t.Fatal(err)
	}
	if m.ComposerProject() != "/a" || m.Draft != "保留这条草稿" || m.Router().Path() != "/" {
		t.Fatal("changing the draft's project lost the draft or left the composer")
	}
	tt.Advance(time.Second)
	if pick, ok := tt.AccessByRole(ui.RoleButton, "Select project"); !ok || pick.Description != "proj-a" || !tt.HasText("proj-a") || tt.HasText("proj-b") {
		t.Fatalf("the picker still shows the old project after selection: %v", tt.Texts())
	}
	openMobileDrawer(t, tt)
	if err := tt.Click("Project proj-b"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("No conversations yet") || m.Draft != "保留这条草稿" {
		t.Fatal("an empty project should show its state in the drawer and keep the draft")
	}
}

func TestMobileHomeKeepsPickerStableDuringRetry(t *testing.T) {
	const reason = "Unable to connect to the desktop service. Check that your desktop is online."
	const modelID = "gpt-6.3-astra"
	m := testMobileApp()
	m.Connected = false
	m.State.Projects[0].Name = "miya"
	m.State.Agents = []phoneproto.AgentOptions{{
		Agent: appmodel.AgentCodex, Current: remote.SendOptions{Model: modelID, Effort: "persistent"},
		Models: []phoneproto.ModelOption{{Value: modelID, Efforts: []string{"medium", "high", "persistent"}}},
	}}
	tt := ui.NewTester(func() {
		m.RetryAt, m.RetryError = ui.Current().Now().Add(8*time.Second), reason
		m.ViewRoot()
	}, 393, 852)
	defer tt.Close()
	setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
	pick, ok := tt.Find("Select project")
	if !ok || pick.H < 44 || pick.W < 44 {
		t.Fatalf("project picker has no usable touch target: %v", pick)
	}
	if field, ok := tt.AccessByRole(ui.RoleTextField, "Message"); !ok || field.Placeholder != "Message…" {
		t.Fatalf("expected a writing prompt in the new conversation: %q", field.Placeholder)
	}
	if button, ok := tt.AccessByRole(ui.RoleButton, "Model settings"); !ok || button.Description != modelID {
		t.Fatalf("model settings lost the current model: %q", button.Description)
	}
	m.State.Projects[0].Threads[0].Busy = true
	m.State.Projects[0].Threads[0].Title = "检查 iOS 端的项目切换"
	m.Refresh()
	tt.Advance(time.Second)
	if !tt.HasText("Offline · Retrying in 7s") || strings.Contains(strings.Join(tt.Texts(), " "), reason) || !strings.Contains(m.ConnectionLine(), reason) {
		t.Fatalf("expected a short countdown on home and diagnostic detail in Settings: %q / %q", tt.Texts(), m.ConnectionLine())
	}
	if after, ok := tt.Find("Select project"); !ok || pick != after || !tt.HasText("In progress") {
		t.Fatalf("incoming activity moved the project picker: %v -> %v", pick, after)
	}
	if os.Getenv("MIYA_SNAPSHOT") != "" {
		prev := locales.Current()
		defer locales.SetCurrent(prev)
		tt.SetLocale("zh-Hans")
		tt.SetScale(3)
		for _, theme := range []string{"light", "dark"} {
			tt.SetDark(theme == "dark")
			tt.Advance(300 * time.Millisecond)
			saveMobileNativeSnapshot(t, tt, "mobile-home-reconnect-"+theme)
		}
	}
}

func TestMobileHomePromptFitsAfterRotation(t *testing.T) {
	m := testMobileApp()
	tt := ui.NewTester(m.ViewRoot, 844, 390)
	defer tt.Close()
	tt.SetPreferences(ui.Preferences{TextScale: 3})
	setSafeInsets(tt, safeInsets{Left: 59, Right: 59, Bottom: 21})
	tt.Advance(time.Second)
	if err := pressMobileComposer(tt); err != nil {
		t.Fatal(err)
	}
	tt.Resize(320, 568)
	setSafeInsets(tt, safeInsets{Top: 20})
	tt.Advance(time.Second)
	field, ok := tt.Find("Message")
	send, hasSend := tt.Find("Send")
	if !ok || !hasSend || field.Y+field.H > send.Y || field.X+field.W > 320 || !tt.Focused("Message") {
		t.Fatalf("the large prompt should stay focused above its tools after rotation: field=%v send=%v", field, send)
	}
}

func TestMobileHomeActionsFollowProjectSelection(t *testing.T) {
	m := testMobileApp()
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	defer tt.Close()
	for _, label := range []string{"Select project", "proj-b", "More", "Web services"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
	}
	if m.Router().Path() != "/web" || m.WebProject != "/b" {
		t.Fatalf("More used the project from before the switch: path=%q project=%q", m.Router().Path(), m.WebProject)
	}
}

func TestMobileProjectPickerSearchesLongLists(t *testing.T) {
	m := testMobileApp()
	m.ShowProject("/b")
	m.Draft = "保留首页草稿"
	for i := range 24 {
		name := fmt.Sprintf("workspace-%02d", i)
		m.State.Projects = append(m.State.Projects, model.ProjectSnapshot{Name: name, Path: "/" + name})
	}
	const target = "chatgpt-share-server-deploy"
	m.State.Projects = append(m.State.Projects, model.ProjectSnapshot{Name: target, Path: "/shared"})
	tt := ui.NewTester(m.ViewRoot, 320, 568)
	setSafeInsets(tt, safeInsets{Top: 44, Bottom: 34})
	open := func() {
		t.Helper()
		if err := tt.Click("Select project"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
	}
	open()
	search, found := tt.Find("Search projects")
	row, rowFound := tt.Find("proj-a")
	if !found || !rowFound || search.Y < 44 || row.Y+row.H > 534 || row.H < 44 || tt.Focused("Search projects") {
		t.Fatalf("project picker leaves the safe area or takes search focus on open: search=%v row=%v", search, row)
	}
	saveMobileNativeSnapshot(t, tt, "project-picker-light")
	tt.SetDark(true)
	tt.Advance(time.Second)
	row, _ = tt.Find("proj-a")
	saveMobileNativeSnapshot(t, tt, "project-picker-dark")
	tt.Scroll(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2}, 0, 1800)
	tt.Advance(time.Second)
	if last, ok := tt.Find(target); !ok || last.Y+last.H > 534 {
		t.Fatalf("project list did not scroll to its last row: %v", last)
	}
	if err := tt.Click("Search projects"); err != nil {
		t.Fatal(err)
	}
	setSafeInsets(tt, safeInsets{Top: 44, Bottom: 250})
	tt.Type("missing")
	if !tt.HasText("No matching projects") || m.ComposerProject() != "/b" {
		t.Fatal("no-match search changed the selected project or hid its empty state")
	}
	if err := tt.Click("Clear search"); err != nil {
		t.Fatal(err)
	}
	tt.Type("SHARE-SERVER")
	match, ok := tt.Find(target)
	if !ok || tt.HasText("proj-a") || match.Y+match.H > 318 {
		t.Fatalf("search did not present the matching project above the keyboard: match=%v", match)
	}
	if err := tt.Click(target); err != nil {
		t.Fatal(err)
	}
	setSafeInsets(tt, safeInsets{Top: 44, Bottom: 34})
	tt.Advance(time.Second)
	if m.ComposerProject() != "/shared" || m.Draft != "保留首页草稿" || tt.HasText("Search projects") {
		t.Fatal("selecting a search result did not dismiss the picker and keep the draft")
	}
	open()
	if !tt.HasText("proj-a") || tt.HasText("SHARE-SERVER") {
		t.Fatal("reopening the picker retained its previous search")
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if tt.HasText("Search projects") || m.ComposerProject() != "/shared" {
		t.Fatal("closing the picker changed the selected project or left the sheet open")
	}
}

func TestMobileDrawerSwitchesConversations(t *testing.T) {
	m := testMobileApp()
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	openMobileDrawer(t, tt)
	if err := tt.Click("thread-one"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if m.Open != 1 || m.Menu || tt.HasText("Desktop connections") {
		t.Fatal("the conversation should close the drawer and show only the arrow navigation button")
	}
	m.Draft = "当前对话的草稿"
	openMobileDrawer(t, tt)
	if err := tt.Click("thread-one"); err != nil {
		t.Fatal(err)
	}
	if m.Menu || m.Draft != "当前对话的草稿" {
		t.Fatal("selecting the current conversation should only close the drawer")
	}
	tt.Advance(time.Second)
	openMobileDrawer(t, tt)
	if err := tt.Click("Project proj-b"); err != nil {
		t.Fatal(err)
	}
	if m.Open != 1 || m.ComposerProject() != "/a" || m.Draft != "当前对话的草稿" {
		t.Fatal("expanding another project changed the open conversation or its draft")
	}
	// The project's conversations grow open before they can be tapped.
	tt.Advance(time.Second)
	if err := tt.Click("thread-two"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if m.Menu || m.Open != 2 || m.Selected != "/b" || len(m.Router().History()) != 2 {
		t.Fatal("switching conversations should reuse the conversation page and close the drawer")
	}
	openMobileDrawer(t, tt)
	if err := tt.Click("New thread"); err != nil {
		t.Fatal(err)
	}
	if m.Open != 0 || m.Router().Path() != "/" || m.ComposerProject() != "/b" || !tt.HasText("Let’s build") {
		t.Fatal("New thread should return to the home composer in the selected project")
	}
}

func TestMobileDrawerShowsMoreConversations(t *testing.T) {
	m := testMobileApp()
	for i := 2; i <= 8; i++ {
		m.State.Projects[0].Threads = append(m.State.Projects[0].Threads, model.Thread{ID: i + 10, Title: fmt.Sprintf("对话 %d", i), LastActivityAt: int64(i)})
	}
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	openMobileDrawer(t, tt)
	if !tt.HasText("对话 8") || tt.HasText("thread-one") || !tt.HasText("Expand") {
		t.Fatal("the drawer should initially show the five newest conversations")
	}
	if err := tt.Click("Expand"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("thread-one") || !tt.HasText("Collapse") {
		t.Fatal("expanding the list should reveal older conversations")
	}
	if err := tt.Click("Collapse"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("thread-one") || !tt.HasText("Expand") {
		t.Fatal("collapsing the list should restore the compact list")
	}
}

func TestMobileDrawerSearchesCollapsedProjects(t *testing.T) {
	m := mobileHomeFixture()
	m.Draft = "保留首页草稿"
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	openMobileDrawer(t, tt)
	if err := tt.Click(mobileDrawerSearchLabel); err != nil {
		t.Fatal(err)
	}
	// The search field grows open under the button before it takes a tap.
	tt.Advance(time.Second)
	if err := tt.Click(mobileDrawerSearchLabel); err != nil {
		t.Fatal(err)
	}
	tt.Type("不存在的标题")
	if !tt.HasText("No matching projects or conversations") || m.Draft != "保留首页草稿" {
		t.Fatal("search should show an empty state and leave the composer draft alone")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("手机")
	tt.Advance(time.Second) // Let the empty state transition to tappable results.
	// The browse list stays mounted behind the results to preserve its scroll position.
	if _, ok := tt.AccessNamed("实现手机端对话列表"); !ok {
		t.Fatal("search should find conversations in collapsed projects")
	}
	if _, ok := tt.AccessNamed("整理项目文档"); ok {
		t.Fatal("the covered browse list should not expose unrelated conversations")
	}
	saveMobileNativeSnapshot(t, tt, "drawer-search")
	if err := tt.Click("实现手机端对话列表"); err != nil {
		t.Fatal(err)
	}
	if m.Open != 4 || m.Router().Path() != "/thread" || m.Menu || m.DrawerSearch || m.DrawerQuery != "" {
		t.Fatal("selecting a search result should open the conversation and reset search")
	}
}

func TestMobileDrawerSettingsKeepsConnectionControls(t *testing.T) {
	m := testMobileApp()
	m.State.AutomationWebhook = true
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	openMobileDrawer(t, tt)
	if tt.HasText("Reconnect") || tt.HasText("更换桌面端") {
		t.Fatal("connection management should be inside settings")
	}
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	if m.Menu || m.Router().Path() != "/settings" || !tt.HasText("Reconnect") || !tt.HasText("Manage desktops") || !tt.HasText("Add desktop") || !tt.HasText("mac") {
		t.Fatal("settings should preserve the desktop's connection controls")
	}
	for _, label := range []string{"Relay only", "Turn on Relay only if a proxy or firewall drops direct connections.", "Integrations", "Miya webhook"} {
		if tt.HasText(label) {
			t.Errorf("settings still shows %q", label)
		}
	}
}

func TestMobileDrawerFooterAtLargeTextSize(t *testing.T) {
	for _, width := range []int{320, 390} {
		m := mobileHomeFixture()
		tt := ui.NewTester(m.ViewRoot, float32(width), 844)
		setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
		tt.SetPreferences(ui.Preferences{TextScale: 1.8})
		openMobileDrawer(t, tt)
		newThread, newOK := tt.Find("New thread")
		settings, settingsOK := tt.Find("Settings")
		if !newOK || !settingsOK || newThread.W < 44 || newThread.H < 44 || settings.W < 44 || settings.H < 44 || newThread.X+newThread.W > settings.X || settings.X+settings.W > m.DrawerW || settings.Y+settings.H > 810 {
			t.Fatalf("footer controls overlap or leave the safe area at width %d: new=%v settings=%v", width, newThread, settings)
		}
		saveMobileNativeSnapshot(t, tt, fmt.Sprintf("drawer-large-text-%d", width))
	}
}

// MIYA_SNAPSHOT=dir go test ./tests/integration -run TestMobileHomeSnapshot captures both themes.
func TestMobileHomeSnapshot(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	for _, dark := range []bool{false, true} {
		m := mobileHomeFixture()
		tt := ui.NewTester(m.ViewRoot, 390, 844)
		tt.SetDark(dark)
		setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
		tt.Frame()
		name := "mobile-home-light"
		if dark {
			name = "mobile-home-dark"
		}
		saveMobileNativeSnapshot(t, tt, name)
		openMobileDrawer(t, tt)
		saveMobileNativeSnapshot(t, tt, name+"-drawer")
		if err := tt.Click("Settings"); err != nil {
			t.Fatal(err)
		}
		saveMobileNativeSnapshot(t, tt, name+"-settings")
		for _, page := range []struct{ label, name string }{{"Language", "language"}, {"Voice input", "voice"}} {
			if err := tt.Click(page.label); err != nil {
				t.Fatal(err)
			}
			saveMobileNativeSnapshot(t, tt, name+"-settings-"+page.name)
			if err := tt.Click("Back"); err != nil {
				t.Fatal(err)
			}
		}
		tt.SetLocale("zh-Hans")
		saveMobileNativeSnapshot(t, tt, name+"-settings-zh")
		tt.SetLocale("en")
	}
}
