package integration

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/memory"
	"miya/internal/mobile"
	phonecache "miya/internal/phone/cache"
	"miya/internal/widgets"
	"miya/locales"
)

// Exercise routes at the regular phone size and with enlarged text on a
// narrow screen. All content is local to the tester, including device names.
func TestMobilePageSnapshots(t *testing.T) {
	if os.Getenv("MIYA_SNAPSHOT") == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	prev := locales.Current()
	t.Cleanup(func() { locales.SetCurrent(prev); widgets.ApplyDesktopPalette(false) })
	for _, appearance := range []string{"light", "dark"} {
		for _, size := range []struct {
			width, scale float32
			locale       string
		}{{390, 1, "zh-Hans"}, {320, 1.8, "en"}} {
			for _, route := range []string{"home", "thread", "pair", "settings", "settings/translation", "settings/language", "settings/voice", "desktops", "desktop/add", "memory", "web", "automation/new", "automations", "bots", "bots/list", "bots/create"} {
				name := fmt.Sprintf("phone-%s-%.0f-%s", route, size.width, appearance)
				t.Run(name, func(t *testing.T) {
					m := mobileHomeFixture()
					m.Desktops.Items = []phonecache.Desktop{{ID: "work", Link: m.Link, Name: "MacBook Pro"}, {ID: "studio", Link: "miya://studio", Name: "Studio · 设计工作室的 Mac mini"}}
					switch route {
					case "home":
					case "thread":
						thread := m.State.Projects[0].Threads[0]
						thread.HistoryLoaded, thread.Loaded = true, true
						thread.Messages = []model.Message{
							{ID: 1, Role: "user", Content: "整理一下项目的快速入门。"},
							{ID: 2, Role: "assistant", Content: "已把安装和启动步骤移到 README 的开头。", Status: "completed"},
						}
						m.OpenThread(thread)
						m.ShowThread(thread)
						m.Draft = "补充一下如何运行测试。"
					case "pair":
						m.Link = ""
					case "memory":
						m.State.Memory = true
						m.Memories = mobile.MobileMemory{Project: "/a", Scope: "project", RequestedAt: time.Now()}
						m.Memories.List.Entries = []memory.Entry{{ID: "1", Version: 1, Content: "新增界面时，检查浅色和深色两种外观。", Kind: "fact", State: "active"}, {ID: "2", Version: 1, Content: "Keep changes focused and run the relevant tests.", Kind: "fact", State: "active"}}
						m.OpenDrawerPage("/memory")
					case "web":
						m.State.WebPorts = true
						m.WebManual, m.WebProject, m.WebPort = true, "/a", "5173"
						m.Router().Push("/web")
					case "automations":
						m.State.Automations, m.State.AutomationCreate = true, true
						m.Autos.Loaded, m.Autos.RequestedAt = true, time.Now()
						m.OpenDrawerPage("/automations")
					case "automation/new":
						m.State.Automations, m.State.AutomationCreate = true, true
						m.OpenAutomationCreate()
						m.Autos.Form.Request = "每天下午 6 点总结仓库变化"
						v := mobileAutomationFixture()
						m.Autos.Form.Draft = &v
					case "bots", "bots/list", "bots/create":
						m.State.BotsSupported = true
						m.Bots.Mode = "messages"
						if route == "bots/list" {
							m.State.Bots = []bot.View{
								{ID: "ops", Name: "Release & Operations", Agent: "codex", HomePath: "/ops", HomeServerID: "approval"},
								{ID: "code", Name: "Code reviewer", Agent: "codex", HomePath: "/code", Paused: true, Purpose: "Review a pending pull request and summarize changes."},
							}
							m.State.BotThreads = map[string][]model.Thread{"/ops": {m.State.Projects[0].Threads[1]}}
						}
						if route == "bots/create" {
							m.Bots.Mode = "create"
							m.Bots.NewAgent = "codex"
						}
						m.OpenDrawerPage("/bots")
					default:
						m.Router().Push("/" + route)
					}
					tt := ui.NewTester(m.ViewRoot, size.width, 844)
					defer tt.Close()
					tt.SetLocale(size.locale)
					tt.SetDark(appearance == "dark")
					tt.SetPreferences(ui.Preferences{TextScale: size.scale})
					setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
					tt.Frame()
					tt.Advance(time.Second)
					saveMobileNativeSnapshot(t, tt, strings.ReplaceAll(name, "/", "-"))
					if route == "pair" {
						tt.SetClipboard("miya://connect/code")
						if err := tt.Click(locales.TextIn(size.locale, "Paste")); err != nil {
							t.Fatal(err)
						}
						tt.Advance(time.Second)
						if m.Paste != "miya://connect/code" {
							t.Fatal("pairing code was not pasted")
						}
						saveMobileNativeSnapshot(t, tt, name+"-pasted")
					}
				})
			}
		}
	}
}

func TestMobileBotNameEnablesCreate(t *testing.T) {
	m := testMobileApp()
	m.State.BotsSupported = true
	m.Bots.Mode = "messages"
	m.OpenDrawerPage("/bots")
	tt := ui.NewTester(m.ViewRoot, 390, 1600)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("Create bot"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if control, ok := tt.AccessByRole(ui.RoleButton, "Create bot"); !ok || !control.Disabled {
		t.Fatal("empty bot name should disable creation")
	}
	focusBotName(t, tt)
	tt.Type("Scout")
	tt.Frame()
	if control, ok := tt.AccessByRole(ui.RoleButton, "Create bot"); !ok || control.Disabled || m.Bots.NewName != "Scout" {
		t.Fatalf("new bot action did not follow the edited name %q", m.Bots.NewName)
	}
}

func focusBotName(t *testing.T, tt *ui.Tester) {
	t.Helper()
	// The form's visible label and the input have the same name.
	for range tt.AccessAll() {
		if field, ok := tt.AccessByRole(ui.RoleTextField, "Name"); ok && field.Focused {
			return
		}
		tt.Key(0, ui.KeyTab)
	}
	t.Fatal("bot name was not reachable by keyboard")
}

func TestMobileBotTemplatesKeepIdentityVisible(t *testing.T) {
	m := testMobileApp()
	m.State.BotsSupported = true
	m.Bots.Mode, m.Bots.NewAgent = "create", "codex"
	m.OpenDrawerPage("/bots")
	tt := ui.NewTester(m.ViewRoot, 320, 844)
	defer tt.Close()
	tt.SetPreferences(ui.Preferences{TextScale: 1.8})
	setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
	tt.Frame()
	template := widgets.BotRoleTemplates()[0]
	row, ok := tt.AccessByRole(ui.RoleDisclosure, "Starter templates")
	if !ok || row.Expanded || row.Bounds.H < 52 || tt.HasText(template.Purpose) {
		t.Fatal("template chooser should start collapsed")
	}
	if name, ok := tt.AccessByRole(ui.RoleTextField, "Name"); !ok || name.Bounds.H < 44 || name.Bounds.Y+name.Bounds.H > 810 {
		t.Fatal("name field should be reachable on the first screen")
	}
	if err := tt.Click("Starter templates"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	saveMobileNativeSnapshot(t, tt, "bot-templates-expanded")
	if !tt.HasText(template.Purpose) {
		t.Fatal("expanded presets should explain their purpose")
	}
	if err := tt.Click(template.Name); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if m.Bots.NewName != template.Name || m.Bots.NewPurpose != template.Purpose || m.Bots.NewAvatar != template.Avatar {
		t.Fatalf("preset did not fill in the identity: %q, %q, %q", m.Bots.NewName, m.Bots.NewPurpose, m.Bots.NewAvatar)
	}
	if item, ok := tt.AccessByRole(ui.RoleDisclosure, "Starter templates"); !ok || item.Expanded {
		t.Fatal("template selection should show the prefilled fields")
	}
	if button, ok := tt.AccessByRole(ui.RoleButton, "Create bot"); !ok || button.Disabled {
		t.Fatal("preset should enable creation")
	}
	saveMobileNativeSnapshot(t, tt, "bot-templates-selected")
	focusBotName(t, tt)
	if field, ok := tt.AccessByRole(ui.RoleTextField, "Name"); !ok || field.Value != template.Name {
		t.Fatalf("name field did not show the preset: %q", field.Value)
	}
	tt.Key(0, ui.KeyEnd)
	tt.Type(" 2")
	tt.Frame()
	if m.Bots.NewName != template.Name+" 2" || m.Bots.NewPurpose != template.Purpose {
		t.Fatalf("editing prefilled name changed the wrong fields: %q, %q", m.Bots.NewName, m.Bots.NewPurpose)
	}
}
