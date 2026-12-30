package openui

import (
	"math"
	"testing"
	"time"
)

func TestShoppingListExampleAndActions(t *testing.T) {
	src := `
root = Card([title, stepper, list, copy])
$guests = 4
$got = []
title = Title("Pasta night for " + @Plural($guests, "guest"), "lg")
stepper = Row([IconButton("minus", @Set($guests, @Clamp($guests - 1, 1, 20)), "Fewer"), Text($guests + "", "lg", null, "semibold"), IconButton("plus", @Set($guests, @Clamp($guests + 1, 1, 20)), "More")], 3)
lines = @Each(base, "i", {name: i.name, qty: @Round(i.qty * $guests / 4) + i.unit})
list = Col(@Each(lines, "l", Pressable([Row([Icon(@Includes($got, l.name) ? "check-circle" : "circle", "sm"), Text(l.qty + " " + l.name, "sm", null, null, false, @Includes($got, l.name))], 2)], @Set($got, @Toggle($got, l.name)), @Includes($got, l.name), 2)), 1)
copy = Button("Copy list", @CopyToClipboard(@Join(@Each(lines, "l", l.qty + " " + l.name), "\n")), "outline", null, "sm", "copy")
base = [{name: "spaghetti", qty: 400, unit: " g"}, {name: "tomatoes", qty: 6, unit: ""}, {name: "parmesan", qty: 80, unit: " g"}]
`
	rt := NewRuntime(src, false)
	if len(rt.Program().Errors) != 0 {
		t.Fatalf("unexpected parse errors: %+v", rt.Program().Errors)
	}
	root := rt.Root()
	if root == nil || root.Type != "Card" {
		t.Fatalf("expected root Card, got %+v", root)
	}
	children := root.Arg(0).AsNodes()
	if len(children) != 4 {
		t.Fatalf("expected 4 children, got %d", len(children))
	}
	if got := children[0].Arg(0).DisplayString(); got != "Pasta night for 4 guests" {
		t.Fatalf("unexpected title: %q", got)
	}

	// Click '+' twice -> $guests becomes 6, spaghetti scales 400 -> 600 g.
	plusBtn := children[1].Arg(0).AsNodes()[2]
	rt.Execute(plusBtn.Arg(1).Action, nil)
	rt.Execute(plusBtn.Arg(1).Action, nil)
	if g, _ := rt.Get("guests").AsInt(); g != 6 {
		t.Fatalf("expected $guests=6, got %v", rt.Get("guests"))
	}

	root = rt.Root()
	children = root.Arg(0).AsNodes()
	if got := children[0].Arg(0).DisplayString(); got != "Pasta night for 6 guests" {
		t.Fatalf("unexpected updated title: %q", got)
	}

	// Toggle first shopping list item ("spaghetti") using captured @Each lexical scope!
	firstItem := children[2].Arg(0).AsNodes()[0]
	rt.Execute(firstItem.Arg(1).Action, nil)
	gotList := rt.Get("got")
	if len(gotList.Arr) != 1 || gotList.Arr[0].DisplayString() != "spaghetti" {
		t.Fatalf("expected $got=[\"spaghetti\"], got %+v", gotList)
	}

	// Click "Copy list" -> emits CopyToClipboard with scaled quantities.
	copyBtn := children[3]
	effects := rt.Execute(copyBtn.Arg(1).Action, nil)
	if len(effects) != 1 || effects[0].Kind != ActionCopyToClipboard {
		t.Fatalf("expected CopyToClipboard effect, got %+v", effects)
	}
	wantText := "600 g spaghetti\n9 tomatoes\n120 g parmesan"
	if effects[0].Text != wantText {
		t.Fatalf("clipboard text mismatch:\ngot:  %q\nwant: %q", effects[0].Text, wantText)
	}
}

func TestStreamingProgressiveHealingAndStatePreservation(t *testing.T) {
	full := `root = Col([title, slider, summary])
$amount = 100
title = Title("Loan Calculator", "lg")
slider = Slider($amount, 50, 500, 10, "Principal")
summary = Text("Selected: $" + $amount)`

	rt := NewRuntime("", true)
	// Feed character by character and ensure Parse + Root never panic.
	for i := 1; i <= len(full); i++ {
		chunk := full[:i]
		rt.SetSource(chunk, i < len(full))
		_ = rt.Root()
	}

	// User drags slider to 250 while more statements stream in.
	rt.Set("amount", Number(250))
	if b := rt.Root().Arg(0).AsNodes()[1].Binding(0); b != "amount" {
		t.Fatalf("expected Slider arg 0 binding 'amount', got %q", b)
	}
	rt.SetSource(full+"\nfooter = Caption(\"Done\")", false)
	if got, _ := rt.Get("amount").AsInt(); got != 250 {
		t.Fatalf("expected dirty $amount=250 preserved across streaming update, got %d", got)
	}
}

func TestBuiltinsArrayPluckDatesAndAnalytics(t *testing.T) {
	src := `
root = Col([kpi, alloc, pay, conv, dates, grp, topRow])
rows = [{dept: "Eng", cost: 120, day: "2026-10-01"}, {dept: "Eng", cost: 180, day: "2026-10-03"}, {dept: "Design", cost: 90, day: "2026-10-05"}]
kpi = Text(@Format(@Sum(rows.cost), "currency", 0, "USD") + " · avg " + @Round(@Avg(rows.cost)))
alloc = Text(@Join(@Allocate(100, [1, 1, 1]), "/"))
pay = Text("" + @Round(@Payment(1200, 0, 12)))
conv = Text("" + @Round(@Convert(100, "c", "f")))
dates = Text(@Today() + " -> " + @AddDays(@Today(), 7) + " (" + @DaysBetween("2026-10-01", "2026-10-08") + "d)")
grouped = @GroupBy(rows, "dept", "cost", "sum")
grp = Text(grouped[0].key + ":" + grouped[0].value + "," + grouped[1].key + ":" + grouped[1].value)
best = @Top(rows, "cost", 1)
topRow = Text(best[0].dept + "=" + best[0].cost)
`
	rt := NewRuntime("", false)
	rt.SetClock(func() time.Time {
		return time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	})
	rt.SetSource(src, false)
	nodes := rt.Root().Arg(0).AsNodes()
	wants := []string{
		"$390 · avg 130",
		"33.34/33.33/33.33",
		"100",
		"212",
		"2026-12-24 -> 2026-12-31 (7d)",
		"Eng:300,Design:90",
		"Eng=180",
	}
	if len(nodes) != len(wants) {
		t.Fatalf("expected %d nodes, got %d", len(wants), len(nodes))
	}
	for i, want := range wants {
		if got := nodes[i].Arg(0).DisplayString(); got != want {
			t.Errorf("node[%d]: got %q, want %q", i, got, want)
		}
	}
}

func TestCycleAndDivideByZeroSafety(t *testing.T) {
	src := `
root = Col([a, divZero])
a = b
b = a
divZero = Text("val=" + @Default(10 / 0, 42))
`
	rt := NewRuntime(src, false)
	root := rt.Root()
	if root == nil {
		t.Fatal("expected root node")
	}
	nodes := root.Arg(0).AsNodes()
	if len(nodes) != 1 || nodes[0].Arg(0).DisplayString() != "val=42" {
		t.Fatalf("unexpected cycle/divZero evaluation: %+v", nodes)
	}
}

func TestFormContextAndResetAction(t *testing.T) {
	src := `
root = Form([Input($name, "Name"), Select($tier, ["Free", "Pro"]), submit, reset])
$name = "Alice"
$tier = "Free"
submit = Button("Save", @ToAssistant("Create account", {source: "onboarding"}))
reset = Button("Reset", @Reset($name, $tier))
`
	rt := NewRuntime(src, false)
	rt.Set("name", String("Bob"))
	rt.Set("tier", String("Pro"))

	form := rt.Root()
	children := form.Arg(0).AsNodes()
	effects := rt.Execute(children[2].Arg(1).Action, []string{"name", "tier"})
	if len(effects) != 1 || effects[0].Kind != ActionToAssistant || effects[0].Text != "Create account" {
		t.Fatalf("unexpected submit effects: %+v", effects)
	}
	ctxMap, ok := effects[0].Context.(map[string]any)
	if !ok || ctxMap["name"] != "Bob" || ctxMap["tier"] != "Pro" || ctxMap["source"] != "onboarding" {
		t.Fatalf("unexpected merged form context: %#v", effects[0].Context)
	}

	rt.Execute(children[3].Arg(1).Action, nil)
	if rt.Get("name").DisplayString() != "Alice" || rt.Get("tier").DisplayString() != "Free" {
		t.Fatalf("@Reset did not restore defaults: name=%v tier=%v", rt.Get("name"), rt.Get("tier"))
	}
	_ = math.Abs(0)
}

func TestPaymentRateUnits(t *testing.T) {
	src := `
root = Col([pctDefault, pctExplicit, decMode, zeroRate, badRate])
pctDefault = Text("" + @Round(@Payment(400000, 6.5 / 12, 360), 2))
pctExplicit = Text("" + @Round(@Payment(400000, 6.5 / 12, 360, "percent"), 2))
decMode = Text("" + @Round(@Payment(400000, 0.065 / 12, 360, "decimal"), 2))
zeroRate = Text("" + @Round(@Payment(1200, 0, 12, "decimal"), 2))
badRate = Text(@Default(@Payment(1200, -1, 12, "decimal"), "invalid"))
`
	rt := NewRuntime(src, false)
	nodes := rt.Root().Arg(0).AsNodes()
	wants := []string{"2528.27", "2528.27", "2528.27", "100", "invalid"}
	if len(nodes) != len(wants) {
		t.Fatalf("expected %d nodes, got %d", len(wants), len(nodes))
	}
	for i, want := range wants {
		if got := nodes[i].Arg(0).DisplayString(); got != want {
			t.Errorf("node[%d]: got %q, want %q", i, got, want)
		}
	}
}

func TestConditionalTabRenderingLogicalAndMultilineTernary(t *testing.T) {
	src := `
root = Card([tabs, andPanel, ternaryPanel, strictPanel, fallbackText])
$tab = "daily"
tabs = SegmentedControl($tab, [{value: "daily", label: "每日总单量"}, {value: "sku", label: "每日 SKU 拆解"}, {value: "dow", label: "星期规律"}], true)
andPanel = Col([
  $tab == "daily" && Text("and-daily"),
  $tab == "sku"
    && Text("and-sku"),
  $tab == "dow" && Text("and-dow")
])
ternaryPanel =
  $tab == "daily"
    ? Text("ter-daily")
    : $tab == "sku"
      ? Text("ter-sku")
      : Text("ter-dow")
strictPanel = $tab === "sku" ? Text("strict-sku") : ($tab !== "daily" ? Text("strict-dow") : Text("strict-daily"))
fallbackText = Text(missing || "default-label")
`
	rt := NewRuntime(src, false)
	if len(rt.Program().Errors) != 0 {
		t.Fatalf("unexpected parse errors: %+v", rt.Program().Errors)
	}

	assertTab := func(tab, wantAnd, wantTer, wantStrict string) {
		t.Helper()
		rt.Set("tab", String(tab))
		children := rt.Root().Arg(0).AsNodes()
		if len(children) != 5 {
			t.Fatalf("tab=%s: expected 5 root children, got %d", tab, len(children))
		}
		andNodes := children[1].Arg(0).AsNodes()
		if len(andNodes) != 1 || andNodes[0].Arg(0).DisplayString() != wantAnd {
			t.Fatalf("tab=%s: andPanel=%+v, want %q", tab, andNodes, wantAnd)
		}
		if got := children[2].Arg(0).DisplayString(); got != wantTer {
			t.Fatalf("tab=%s: ternaryPanel=%q, want %q", tab, got, wantTer)
		}
		if got := children[3].Arg(0).DisplayString(); got != wantStrict {
			t.Fatalf("tab=%s: strictPanel=%q, want %q", tab, got, wantStrict)
		}
		if got := children[4].Arg(0).DisplayString(); got != "default-label" {
			t.Fatalf("tab=%s: fallbackText=%q, want %q", tab, got, "default-label")
		}
	}

	assertTab("daily", "and-daily", "ter-daily", "strict-daily")
	assertTab("sku", "and-sku", "ter-sku", "strict-sku")
	assertTab("dow", "and-dow", "ter-dow", "strict-dow")

	// Streaming safety: incomplete assignment ending with newline must not fail or steal next assignment.
	prog := Parse("root = Card([title])\ntitle =\n", true)
	if _, ok := prog.Defs["root"]; !ok {
		t.Fatalf("expected root to parse in streaming mode")
	}
	if _, ok := prog.Defs["title"]; ok {
		t.Fatalf("expected incomplete 'title =' at EOF to remain undefined in streaming mode")
	}
	prog2 := Parse("root = Card([x])\nbroken =\n$tab = \"sku\"\nx = Text($tab)\n", false)
	rt2 := NewRuntime("", false)
	rt2.UpdateProgram(prog2)
	if got := rt2.Get("tab").DisplayString(); got != "sku" {
		t.Fatalf("expected $tab = \"sku\" not to be stolen by preceding broken assignment, got %q", got)
	}
}
