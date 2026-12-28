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
