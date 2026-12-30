package render

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestChartHitIndex(t *testing.T) {
	barSpec := chartSpec{
		Kind:       "bar",
		Categories: []string{"1月", "2月", "3月", "4月"},
		Series:     []chartSeries{{Name: "利润", Values: []float64{30, 40, 74, 76}}},
	}
	// w=456 => plotW = 456 - 44 - 12 = 400 => each bar slot is 100px wide starting at x=44.
	if got := chartHitIndex(barSpec, 456, 200, 90, 100); got != 0 {
		t.Errorf("bar hit slot 0 = %d, want 0", got)
	}
	if got := chartHitIndex(barSpec, 456, 200, 390, 100); got != 3 {
		t.Errorf("bar hit slot 3 = %d, want 3", got)
	}
	if got := chartHitIndex(barSpec, 456, 200, 10, 100); got != -1 {
		t.Errorf("bar hit outside left = %d, want -1", got)
	}

	hbarSpec := chartSpec{
		Kind:       "horizontal-bar",
		Categories: []string{"A", "B", "C"},
		Series:     []chartSeries{{Name: "v", Values: []float64{10, 20, 30}}},
	}
	if got := chartHitIndex(hbarSpec, 300, 96, 150, 48); got != 1 {
		t.Errorf("horizontal-bar hit row 1 = %d, want 1", got)
	}

	pieSpec := chartSpec{
		Kind:       "pie",
		Categories: []string{"East", "West"},
		Series:     []chartSeries{{Name: "v", Values: []float64{50, 50}}},
	}
	// Right half (first slice starting from -pi/2 clockwise) -> 0; left half -> 1.
	if got := chartHitIndex(pieSpec, 200, 180, 130, 90); got != 0 {
		t.Errorf("pie right half = %d, want 0", got)
	}
	if got := chartHitIndex(pieSpec, 200, 180, 70, 90); got != 1 {
		t.Errorf("pie left half = %d, want 1", got)
	}
}

func imagesDiffer(a, b *image.RGBA) bool {
	if a == nil || b == nil || a.Bounds() != b.Bounds() {
		return true
	}
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			return true
		}
	}
	return false
}

func TestChartHoverInteractionAndTooltipRepaint(t *testing.T) {
	src := `root = Card([Title("GPT 月度利润趋势（万美元）", "md"), Chart("bar", data, "m", ["利润"], "number", false, 200)])
data = [{m: "1月", 利润: 30.2}, {m: "2月", 利润: 34.8}, {m: "3月", 利润: 74.1}, {m: "4月", 利润: 75.96}, {m: "5月", 利润: 62.5}, {m: "6月", 利润: 46.8}]`

	renderView := func(dark bool) {
		bg := s.Hex("#ffffff")
		if dark {
			bg = s.Hex("#16171a")
		}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(bg)).Children(func() {
			View(func() string { return src }, func() bool { return false }, Options{
				Dark: func() bool { return dark },
			})
		})
	}

	tt := ui.NewTester(func() { renderView(true) }, 640, 320)
	tt.SetDark(true)
	tt.Frame()
	before := tt.Image()

	// Hover over the 4th bar (4月, 75.96) without pressing any mouse button.
	tt.MoveTo(ui.Point{X: 350, Y: 160})
	tt.Frame()
	during := tt.Image()

	if !imagesDiffer(before, during) {
		t.Fatalf("moving pointer over bar chart produced no visual hover feedback")
	}

	if dir := os.Getenv("MIYA_SNAPSHOT"); dir != "" {
		_ = os.MkdirAll(dir, 0755)
		if f, err := os.Create(filepath.Join(dir, "openui-chart-hover-dark.png")); err == nil {
			_ = png.Encode(f, during)
			_ = f.Close()
		}
	}

	// Moving pointer outside the chart must clear the hover tooltip and restore the initial image.
	tt.MoveTo(ui.Point{X: 4, Y: 4})
	tt.Frame()
	after := tt.Image()
	if imagesDiffer(before, after) {
		t.Fatalf("moving pointer out of bar chart did not clear hover state")
	}
}

func TestSegmentedControlTabSwitchingUpdatesChartsAndPanels(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "logical-and-in-col",
			src: `root = Card([
  Title("ChatGPT 系列代付 · 近 30 日单量看板", "md"),
  SegmentedControl($tab, [{value: "daily", label: "每日总单量"}, {value: "sku", label: "每日 SKU 拆解"}, {value: "dow", label: "星期规律"}], true),
  Col([
    $tab == "daily" && Col([Caption("视图：每日总单量"), Chart("bar", d1, "d", ["total"], "number", false, 160)]),
    $tab == "sku" && Col([Caption("视图：每日 SKU 拆解"), Chart("bar", d2, "d", ["Plus", "Pro5x"], "number", true, 160)]),
    $tab == "dow" && Col([Caption("视图：星期规律"), Chart("line", d3, "d", ["avg"], "number", false, 160)])
  ]),
  Title("30日 SKU 结构汇总", "sm")
])
$tab = "daily"
d1 = [{d: "12-01", total: 2100}, {d: "12-02", total: 3500}, {d: "12-03", total: 2900}]
d2 = [{d: "12-01", Plus: 1400, Pro5x: 700}, {d: "12-02", Plus: 2400, Pro5x: 1100}, {d: "12-03", Plus: 1900, Pro5x: 1000}]
d3 = [{d: "周一", avg: 3800}, {d: "周三", avg: 3600}, {d: "周六", avg: 2100}]`,
		},
		{
			name: "multiline-ternary-triple-equals-id-options",
			src: `root = Card([
  Title("ChatGPT 系列代付 · 近 30 日单量看板", "md"),
  SegmentedControl($tab, [{id: "daily", label: "每日总单量"}, {id: "sku", label: "每日 SKU 拆解"}, {id: "dow", label: "星期规律"}], true),
  chartPanel,
  Title("30日 SKU 结构汇总", "sm")
])
$tab = "daily"
chartPanel =
  $tab === "daily"
    ? Col([Caption("视图：每日总单量"), Chart("bar", d1, "d", ["total"], "number", false, 160)])
    : $tab === "sku"
      ? Col([Caption("视图：每日 SKU 拆解"), Chart("bar", d2, "d", ["Plus", "Pro5x"], "number", true, 160)])
      : Col([Caption("视图：星期规律"), Chart("line", d3, "d", ["avg"], "number", false, 160)])
d1 = [{d: "12-01", total: 2100}, {d: "12-02", total: 3500}, {d: "12-03", total: 2900}]
d2 = [{d: "12-01", Plus: 1400, Pro5x: 700}, {d: "12-02", Plus: 2400, Pro5x: 1100}, {d: "12-03", Plus: 1900, Pro5x: 1000}]
d3 = [{d: "周一", avg: 3800}, {d: "周三", avg: 3600}, {d: "周六", avg: 2100}]`,
		},
		{
			name: "direct-chart-ternary",
			src: `root = Card([
  Title("ChatGPT 系列代付 · 近 30 日单量看板", "md"),
  SegmentedControl($tab, ["每日总单量", "每日 SKU 拆解", "星期规律"], true),
  Caption("视图：" + $tab),
  $tab == "每日总单量" ? Chart("bar", d1, "d", ["total"], "number", false, 160) : ($tab == "每日 SKU 拆解" ? Chart("bar", d2, "d", ["Plus", "Pro5x"], "number", true, 160) : Chart("line", d3, "d", ["avg"], "number", false, 160)),
  Title("30日 SKU 结构汇总", "sm")
])
$tab = "每日总单量"
d1 = [{d: "12-01", total: 2100}, {d: "12-02", total: 3500}, {d: "12-03", total: 2900}]
d2 = [{d: "12-01", Plus: 1400, Pro5x: 700}, {d: "12-02", Plus: 2400, Pro5x: 1100}, {d: "12-03", Plus: 1900, Pro5x: 1000}]
d3 = [{d: "周一", avg: 3800}, {d: "周三", avg: 3600}, {d: "周六", avg: 2100}]`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.src
			tt := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(s.Hex("#ffffff"))).Children(func() {
					View(func() string { return src }, func() bool { return false }, Options{})
				})
			}, 680, 480)

			tt.Frame()
			if !tt.HasText("视图：每日总单量") {
				t.Fatalf("initial tab content missing: %v", tt.Texts())
			}
			imgDaily := tt.Image()

			if err := tt.Click("每日 SKU 拆解"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("视图：每日 SKU 拆解") || !tt.HasText("Plus") || !tt.HasText("Pro5x") {
				t.Fatalf("expected SKU tab content and legend after click, got: %v", tt.Texts())
			}
			imgSKU := tt.Image()
			if !imagesDiffer(imgDaily, imgSKU) {
				t.Fatalf("switching from daily to sku tab produced identical pixels")
			}

			if err := tt.Click("星期规律"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("视图：星期规律") {
				t.Fatalf("expected dow tab content after click, got: %v", tt.Texts())
			}
			imgDow := tt.Image()
			if !imagesDiffer(imgSKU, imgDow) {
				t.Fatalf("switching from sku to dow tab produced identical pixels")
			}

			if err := tt.Click("每日总单量"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("视图：每日总单量") {
				t.Fatalf("expected daily tab content after switching back, got: %v", tt.Texts())
			}
		})
	}
}
