package integration

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/widgets"
)

const pastaOpenUIReply = "已为你生成可交互的采购试算卡：\n\n```openui\n" +
	"root = Card([title, stepper, list, copy])\n" +
	"$guests = 4\n" +
	"$got = []\n" +
	"title = Title(\"意面晚餐 · \" + $guests + \" 人份\", \"lg\")\n" +
	"stepper = Row([IconButton(\"minus\", @Set($guests, @Clamp($guests - 1, 1, 20)), \"减少人数\"), Text($guests + \" 人\", \"md\", null, \"semibold\", false, false, true), IconButton(\"plus\", @Set($guests, @Clamp($guests + 1, 1, 20)), \"增加人数\")], 3)\n" +
	"lines = @Each(base, \"i\", {name: i.name, qty: @Round(i.qty * $guests / 4) + i.unit})\n" +
	"list = Col(@Each(lines, \"l\", Pressable([Row([Icon(@Includes($got, l.name) ? \"check-circle\" : \"circle\", \"sm\"), Text(l.qty + \" \" + l.name, \"sm\", null, null, false, @Includes($got, l.name), true)], 2)], @Set($got, @Toggle($got, l.name)), @Includes($got, l.name), 2)), 1)\n" +
	"copy = Button(\"复制采购清单\", @CopyToClipboard(@Join(@Each(lines, \"l\", l.qty + \" \" + l.name), \"\\n\")), \"outline\", null, \"sm\", \"copy\")\n" +
	"base = [{name: \"意大利面\", qty: 400, unit: \"g\"}, {name: \"番茄\", qty: 8, unit: \"个\"}, {name: \"帕玛森干酪\", qty: 80, unit: \"g\"}]\n" +
	"```"

func TestOpenUIStreamingAndInteractiveControls(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)

	// 1. Start with an in-progress streaming chunk (unclosed ```openui fence & hoisted refs not yet defined).
	partial := "已为你生成可交互的采购试算卡：\n\n```openui\nroot = Card([title, stepper\n$guests = 4\ntitle = Title(\"意面晚餐 · \" + $guests"
	c.SetThreads([]model.Thread{{
		ID: 1, Agent: appmodel.AgentClaude, ServerID: "s1", Title: "采购清单", Busy: true, Loaded: true, HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "帮我算一份 4 人意面晚餐采购清单\n\n```openui\nuser_raw_code = 1\n```"},
			{ID: 2, ItemID: "m2", Role: "assistant", Content: partial, Status: "in_progress"},
		},
	}})
	c.SetActive(1)
	tt.Frame()
	tt.Advance(2 * time.Second) // Advance markdown.Stream's reveal clock
	tt.Frame()
	if !tt.HasText("意面晚餐 · 4") {
		t.Fatalf("expected partial streaming OpenUI title to render immediately, got texts: %v", tt.Texts())
	}
	// User-authored ```openui block must remain literal code text.
	if !tt.HasText("user_raw_code = 1") {
		t.Fatalf("expected user-authored fenced block to stay literal code, got: %v", tt.Texts())
	}

	// 2. Stream completes with full component definitions.
	c.SetThreads([]model.Thread{{
		ID: 1, Agent: appmodel.AgentClaude, ServerID: "s1", Title: "采购清单", Busy: false, Loaded: true, HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "帮我算一份 4 人意面晚餐采购清单\n\n```openui\nuser_raw_code = 1\n```"},
			{ID: 2, ItemID: "m2", Role: "assistant", Content: pastaOpenUIReply, Status: "completed"},
		},
	}})
	tt.Frame()
	for _, want := range []string{"意面晚餐 · 4 人份", "400g 意大利面", "8个 番茄", "80g 帕玛森干酪"} {
		if !tt.HasText(want) {
			t.Fatalf("missing rendered OpenUI text %q in %v", want, tt.Texts())
		}
	}

	// 3. Click "+" twice -> $guests updates locally 4 -> 6 and quantities recompute without model round-trip.
	if err := tt.Click("增加人数"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("增加人数"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"意面晚餐 · 6 人份", "600g 意大利面", "12个 番茄", "120g 帕玛森干酪"} {
		if !tt.HasText(want) {
			t.Fatalf("expected reactive @Set recomputation %q, got %v", want, tt.Texts())
		}
	}
}

func TestOpenUIFormValidationAndPromptPreservesDraft(t *testing.T) {
	app, tt := testApp(t)
	var sentPrompts []string
	app.View.OnPrompt = func(text string) {
		sentPrompts = append(sentPrompts, text)
	}
	c := app.C.(*controller.Controller)
	c.RememberDraft("保留未发送草稿")

	formReply := "请确认参数：\n\n```openui\n" +
		"root = Card([Form([Input($email, \"邮箱\", \"text\", \"you@example.com\", {required: true, email: true}), SegmentedControl($plan, [\"Starter\", \"Pro\"], true), Button(\"提交申请\", @ToAssistant(\"开通套餐\"), \"solid\")])])\n" +
		"$email = \"\"\n" +
		"$plan = \"Starter\"\n" +
		"```"

	c.SetThreads([]model.Thread{{
		ID: 1, Agent: appmodel.AgentClaude, ServerID: "s1", Title: "表单校验", Loaded: true, HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "开通账号"},
			{ID: 2, ItemID: "m2", Role: "assistant", Content: formReply, Status: "completed"},
		},
	}})
	c.SetActive(1)
	tt.Frame()

	// Empty required email must fail validation and block @ToAssistant submission.
	if err := tt.Click("提交申请"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(sentPrompts) != 0 || !tt.HasText("Required") {
		t.Fatalf("expected validation error 'Required' and 0 sent prompts, got prompts=%v texts=%v", sentPrompts, tt.Texts())
	}

	// Switch segmented control to "Pro", fill valid email via input, and submit.
	if err := tt.Click("Pro"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("邮箱"); err != nil {
		t.Fatal(err)
	}
	tt.Type("dev@miya.app")
	tt.Frame()
	if err := tt.Click("提交申请"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(sentPrompts) != 1 {
		t.Fatalf("expected 1 submitted prompt, got %v", sentPrompts)
	}
	if !strings.Contains(sentPrompts[0], "开通套餐") || !strings.Contains(sentPrompts[0], `"email":"dev@miya.app"`) || !strings.Contains(sentPrompts[0], `"plan":"Pro"`) {
		t.Fatalf("unexpected formatted prompt with form context: %q", sentPrompts[0])
	}
	if c.State().Draft() != "保留未发送草稿" {
		t.Fatalf("@ToAssistant overwrote unsent composer draft: %q", c.State().Draft())
	}
}

func TestOpenUIUpstreamCompatFormNamedSegmentedOnChangeListIconsAndPhoto(t *testing.T) {
	app, tt := testApp(t)
	var sentPrompts []string
	app.View.OnPrompt = func(text string) {
		sentPrompts = append(sentPrompts, text)
	}
	c := app.C.(*controller.Controller)

	reply := "兼容验证：\n\n```openui\n" +
		"root = Card([form, status, items, pic])\n" +
		"$email = \"init@miya.app\"\n" +
		"$mode = \"fast\"\n" +
		"$switched = \"none\"\n" +
		"form = Form(\"contact\", [Input($email, \"联系邮箱\", \"text\", null, {required: true, email: true}), SegmentedControl($mode, [\"fast\", \"deep\"], false, @Set($switched, \"deep-selected\"), \"模式选择\"), Button(\"清空并提交\", Action([@Set($email, \"\"), @ToAssistant(\"不应发送\")]), \"outline\"), Button(\"直接提交\", @ToAssistant(\"发送表单\"), \"solid\")])\n" +
		"status = Text(\"切换状态: \" + $switched)\n" +
		"items = List([ListItem(\"全球节点\", \"已就绪\", \"globe\"), ListItem(\"例会时间\", \"每日同步\", \"09:00\")])\n" +
		"pic = Photo(\"\", \"架构配图\")\n" +
		"```"

	c.SetThreads([]model.Thread{{
		ID: 1, Agent: appmodel.AgentClaude, ServerID: "s1", Title: "兼容测试", Loaded: true, HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "测试新版原语"},
			{ID: 2, ItemID: "m2", Role: "assistant", Content: reply, Status: "completed"},
		},
	}})
	c.SetActive(1)
	tt.Frame()

	// 1. Named Form("contact", [...]) renders fields & Photo alias renders alt text.
	for _, want := range []string{"联系邮箱", "全球节点", "09:00", "架构配图", "切换状态: none"} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected rendered text %q in %v", want, tt.Texts())
		}
	}
	// Icon marker "globe" renders as an icon, not literal text "globe".
	if tt.HasText("globe") {
		t.Fatalf("expected icon marker 'globe' to render as icon instead of text, got %v", tt.Texts())
	}

	// 2. SegmentedControl 4th arg onChange action runs when switching option.
	if err := tt.Click("deep"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("切换状态: deep-selected") {
		t.Fatalf("SegmentedControl onChange action did not run, got texts: %v", tt.Texts())
	}

	// 3. Action([@Set($email, ""), @ToAssistant(...)]) must be blocked by validation after @Set empties required field.
	if err := tt.Click("清空并提交"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(sentPrompts) != 0 || !tt.HasText("Required") {
		t.Fatalf("expected validation to block @ToAssistant after @Set cleared required field; prompts=%v texts=%v", sentPrompts, tt.Texts())
	}
}

func TestMobileOpenUITouchTargetsAndInteraction(t *testing.T) {
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	m := testMobileApp()
	th := m.State.Projects[0].Threads[0]
	th.Title = "意面采购"
	th.Loaded, th.HistoryLoaded = true, true
	th.Messages = []model.Message{
		{ID: 1, Role: "user", Content: "做一份 4 人意面采购卡"},
		{ID: 2, ItemID: "m2", Role: "assistant", Content: pastaOpenUIReply, Status: "completed"},
	}
	m.State.Projects[0].Threads[0] = th
	m.OpenThread(th)
	m.ShowThread(th)
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	plusRect, ok := tt.Find("增加人数")
	if !ok {
		t.Fatalf("mobile OpenUI missing '增加人数' button: %v", tt.Texts())
	}
	if plusRect.W < 44 || plusRect.H < 44 {
		t.Fatalf("mobile IconButton touch target smaller than 44x44pt: %+v", plusRect)
	}
	copyRect, ok := tt.Find("复制采购清单")
	if !ok || copyRect.H < 44 {
		t.Fatalf("mobile Button touch target height smaller than 44pt: %+v (ok=%v)", copyRect, ok)
	}
	if err := tt.Click("增加人数"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("意面晚餐 · 5 人份") {
		t.Fatalf("mobile @Set click did not update state: %v", tt.Texts())
	}
}

func TestOpenUISnapshots(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	savePNG := func(name string, tt *ui.Tester) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	desktopDashboardReply := "这是按当前参数实时计算的云成本与架构方案：\n\n```openui\n" +
		"root = Grid([summaryCard, tableCard], 2, 300, 3)\n" +
		"$tier = \"Pro\"\n" +
		"$nodes = 6\n" +
		"unitCost = $tier == \"Pro\" ? 45 : 22\n" +
		"monthly = $nodes * unitCost\n" +
		"kpis = Grid([Card([Caption(\"预估月费\"), Title(@Format(monthly, \"currency\", 0, \"USD\"), \"lg\")], \"soft\"), Card([Caption(\"集群吞吐\"), Title(($nodes * 1200) + \" RPS\", \"lg\")], \"soft\"), Card([Caption(\"可用性\"), Title($tier == \"Pro\" ? \"99.95%\" : \"99.5%\", \"lg\", \"success\")], \"soft\")], 3, 92, 2)\n" +
		"controls = Col([Row([SegmentedControl($tier, [\"Starter\", \"Pro\"]), Spacer(), Badge($tier + \" 架构\", \"info\", \"server\")], 2), Slider($nodes, 2, 16, 2, \"节点规模\", \"台\")], 2)\n" +
		"seriesData = @Each(@Range(1, 7), \"m\", {month: m + \"月\", 成本: @Round(monthly * (0.75 + m * 0.08)), 预算: 320})\n" +
		"summaryCard = Card([Title(\"集群容量与预算试算\", \"md\"), controls, kpis, Chart(\"bar\", seriesData, \"month\", [\"成本\", \"预算\"], \"number\", false, 148)])\n" +
		"archSvg = Svg([Rect(12, 20, 58, 36, \"surface\", \"info\", 1.5, 1, 6), SvgText(\"Gateway\", 41, 42, 10, \"info\", \"middle\", \"semibold\"), Line(70, 38, 98, 38, \"muted\", 1.5), Polygon(\"94,34 102,38 94,42\", \"muted\"), Rect(104, 10, 124, 56, \"surface\", \"ink\", 1.5, 1, 8), Circle(124, 28, 4.5, \"success\"), Circle(124, 48, 4.5, \"success\"), SvgText(\"Workers × \" + $nodes, 174, 42, 11, \"ink\", \"middle\", \"semibold\")], \"0 0 240 76\", \"网关与工作节点拓扑\")\n" +
		"tableCard = Card([Row([Title(\"规格明细与拓扑\", \"md\"), Spacer(), Button(\"应用此配置\", @ToAssistant(\"按当前配置生成 Terraform\"), \"solid\", null, \"sm\")], 2), Table([\"组件\", \"规格\", \"月费\"], [[\"计算节点\", $nodes + \" × 4C8G\", @Format(monthly, \"currency\", 0)], [\"负载均衡\", \"多可用区\", \"$18\"]]), archSvg])\n" +
		"```"

	// 1 & 2: Desktop Light + Dark
	app, tt := testApp(t)
	tt.Resize(1180, 820)
	tt.SetScale(2)
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	c := app.C.(*controller.Controller)
	c.SetReady(true)
	c.SetThreads([]model.Thread{{
		ID: 1, Agent: appmodel.AgentClaude, ServerID: "s1", Title: "云集群容量与成本试算", Loaded: true, HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "帮我做一个可调节节点规模的集群容量和月度预算试算器"},
			{ID: 2, ItemID: "m2", Role: "assistant", Content: desktopDashboardReply, Status: "completed", StartedAtMs: 1000, CompletedAtMs: 3600},
		},
	}})
	c.SetActive(1)
	app.Sidebar = false
	app.Appearance = "light"
	app.Refresh()
	tt.Frame()
	tt.Advance(time.Second)
	savePNG("openui-desktop-light.png", tt)

	app.Appearance = "dark"
	app.Refresh()
	tt.Frame()
	tt.Advance(time.Second)
	savePNG("openui-desktop-dark.png", tt)

	// 3 & 4: Mobile (390×844) Light + OLED Dark
	for _, dark := range []bool{false, true} {
		m := testMobileApp()
		th := m.State.Projects[0].Threads[0]
		th.Title = "意面晚餐采购试算"
		th.Loaded, th.HistoryLoaded = true, true
		th.Messages = []model.Message{
			{ID: 1, Role: "user", Content: "帮我算 4 人意面晚餐采购清单"},
			{ID: 2, ItemID: "m2", Role: "assistant", Content: pastaOpenUIReply, Status: "completed"},
		}
		m.State.Projects[0].Threads[0] = th
		m.OpenThread(th)
		m.ShowThread(th)
		mt := ui.NewTester(m.ViewRoot, 390, 844)
		mt.SetScale(2)
		mt.SetDark(dark)
		setSafeInsets(mt, safeInsets{Top: 59, Bottom: 34})
		mt.Frame()
		mt.Advance(time.Second)
		name := "openui-mobile-light.png"
		if dark {
			name = "openui-mobile-dark.png"
		}
		savePNG(name, mt)
	}
}
