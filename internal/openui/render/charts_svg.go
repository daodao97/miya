package render

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/openui"
	"miya/internal/widgets"
)

type chartSeries struct {
	Name   string
	Values []float64
}

type chartSpec struct {
	Kind       string // "bar", "horizontal-bar", "line", "area", "pie", "donut", "scatter"
	Categories []string
	XNumbers   []float64
	Series     []chartSeries
	Format     string // "number" | "percent"
	Stacked    bool
	Height     float32
}

func extractChartSpec(n *openui.Node) chartSpec {
	spec := chartSpec{
		Kind:   "bar",
		Format: "number",
		Height: 200,
	}
	if n == nil {
		return spec
	}

	// Legacy @openuidev/react-ui aliases: BarChart(labels, [Series(name, vals)...]),
	// LineChart, AreaChart, HorizontalBarChart, PieChart(labels, vals, variant).
	switch n.Type {
	case "BarChart", "LineChart", "AreaChart", "HorizontalBarChart":
		switch n.Type {
		case "LineChart":
			spec.Kind = "line"
		case "AreaChart":
			spec.Kind = "area"
		case "HorizontalBarChart":
			spec.Kind = "horizontal-bar"
		default:
			spec.Kind = "bar"
		}
		if n.Arg(0).Kind == openui.KindArray {
			for _, item := range n.Arg(0).Arr {
				spec.Categories = append(spec.Categories, item.DisplayString())
			}
		}
		for _, sn := range n.Arg(1).AsNodes() {
			if sn.Type == "Series" {
				var vals []float64
				if sn.Arg(1).Kind == openui.KindArray {
					for _, v := range sn.Arg(1).Arr {
						f, _ := v.AsFloat()
						vals = append(vals, f)
					}
				}
				spec.Series = append(spec.Series, chartSeries{
					Name:   sn.Arg(0).DisplayString(),
					Values: vals,
				})
			}
		}
		return spec

	case "PieChart":
		spec.Kind = "pie"
		if strings.EqualFold(n.Arg(2).DisplayString(), "donut") {
			spec.Kind = "donut"
		}
		if n.Arg(0).Kind == openui.KindArray {
			for _, item := range n.Arg(0).Arr {
				spec.Categories = append(spec.Categories, item.DisplayString())
			}
		}
		var vals []float64
		if n.Arg(1).Kind == openui.KindArray {
			for _, v := range n.Arg(1).Arr {
				f, _ := v.AsFloat()
				vals = append(vals, f)
			}
		}
		spec.Series = []chartSeries{{Name: "Value", Values: vals}}
		spec.Format = "percent"
		return spec
	}

	// @openuidev/intelligent-ui-library signature:
	// Chart(type, data: Record<string, string|number>[], x?: string, series?: string[], format?: "number"|"percent", stacked?: boolean, height?: number)
	if k := strings.ToLower(strings.TrimSpace(n.Arg(0).DisplayString())); k != "" {
		spec.Kind = k
	}
	rowsVal := n.Arg(1)
	xKey := n.Arg(2).DisplayString()
	var seriesKeys []string
	if n.Arg(3).Kind == openui.KindArray {
		for _, item := range n.Arg(3).Arr {
			if sk := item.DisplayString(); sk != "" {
				seriesKeys = append(seriesKeys, sk)
			}
		}
	}
	if fmtStr := n.Arg(4).DisplayString(); fmtStr != "" {
		spec.Format = strings.ToLower(fmtStr)
	}
	if st, ok := n.Arg(5).AsBool(); ok {
		spec.Stacked = st
	}
	if h, ok := n.Arg(6).AsFloat(); ok && h >= 80 && h <= 640 {
		spec.Height = float32(h)
	}

	if rowsVal.Kind != openui.KindArray || len(rowsVal.Arr) == 0 {
		return spec
	}

	// Auto-detect xKey (first string/non-number key, or first key for scatter) and seriesKeys (all numeric keys != xKey).
	var firstObj *openui.Object
	for _, r := range rowsVal.Arr {
		if r.Kind == openui.KindObject && r.Obj != nil {
			firstObj = r.Obj
			break
		}
	}
	if firstObj == nil {
		return spec
	}

	if xKey == "" {
		for _, k := range firstObj.Keys {
			v := firstObj.Fields[k]
			if spec.Kind == "scatter" {
				if _, ok := v.StrictFloat(); ok {
					xKey = k
					break
				}
			} else if v.Kind == openui.KindString {
				xKey = k
				break
			}
		}
		if xKey == "" && len(firstObj.Keys) > 0 {
			xKey = firstObj.Keys[0]
		}
	}

	if len(seriesKeys) == 0 {
		for _, k := range firstObj.Keys {
			if k == xKey {
				continue
			}
			for _, r := range rowsVal.Arr {
				if r.Kind == openui.KindObject {
					if fv, ok := r.Obj.Get(k); ok {
						if _, nok := fv.StrictFloat(); nok {
							seriesKeys = append(seriesKeys, k)
							break
						}
					}
				}
			}
		}
	}

	seriesData := make([]chartSeries, len(seriesKeys))
	for i, sk := range seriesKeys {
		seriesData[i].Name = sk
	}

	for idx, r := range rowsVal.Arr {
		if r.Kind != openui.KindObject || r.Obj == nil {
			continue
		}
		xv, _ := r.Obj.Get(xKey)
		label := xv.DisplayString()
		if label == "" {
			label = strconv.Itoa(idx + 1)
		}
		spec.Categories = append(spec.Categories, label)
		xf, _ := xv.AsFloat()
		spec.XNumbers = append(spec.XNumbers, xf)

		for si, sk := range seriesKeys {
			fv, _ := r.Obj.Get(sk)
			f, _ := fv.AsFloat()
			seriesData[si].Values = append(seriesData[si].Values, f)
		}
	}
	spec.Series = seriesData
	return spec
}

func (rs *renderSession) renderChart(store *ui.Store[*openui.Node]) {
	hoverIdx := ui.NewSignal(-1)

	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8)).Children(func() {
		// Legend row when multiple series exist (or pie/donut categories).
		ui.Dynamic(func() {
			spec := extractChartSpec(store.Get())
			dark := rs.isDark()
			if spec.Kind == "pie" || spec.Kind == "donut" {
				if len(spec.Categories) == 0 || len(spec.Series) == 0 {
					return
				}
				vals := spec.Series[0].Values
				tot := 0.0
				for _, v := range vals {
					if v > 0 {
						tot += v
					}
				}
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
					for i, cat := range spec.Categories {
						if i >= len(vals) {
							break
						}
						col := chartSeriesColor(i, dark)
						valStr := formatCompactAxis(vals[i])
						if spec.Format == "percent" && tot > 0 {
							valStr = fmt.Sprintf("%.0f%%", vals[i]/tot*100)
						}
						ui.Row().Key(i).Style(s.Gap(5), s.Align(s.Center)).Children(func() {
							ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(col))
							ui.Text(cat).Style(s.FontSize(12), s.TextColor(widgets.Muted))
							ui.Text(valStr).Style(s.FontSize(12), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(widgets.Ink))
						})
					}
				})
				return
			}

			if len(spec.Series) > 1 {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(12), s.Align(s.Center)).Children(func() {
					for i, ser := range spec.Series {
						col := chartSeriesColor(i, dark)
						ui.Row().Key(i).Style(s.Gap(5), s.Align(s.Center)).Children(func() {
							ui.Box().Style(s.Width(8), s.Height(8), s.Radius(2), s.Background(col))
							ui.Text(ser.Name).Style(s.FontSize(12), s.TextColor(widgets.Muted))
						})
					}
				})
			}
		})

		canvasHeight := func() float32 {
			spec := extractChartSpec(store.Get())
			if spec.Kind == "pie" || spec.Kind == "donut" {
				return 180
			}
			if spec.Kind == "horizontal-bar" {
				return max(120, float32(len(spec.Categories))*30+16)
			}
			return spec.Height
		}

		canvas := ui.Box().Style(s.Width(s.Fill), s.Height(canvasHeight), s.MinWidth(0))
		setHover := func(idx int) {
			if hoverIdx.Peek() != idx {
				hoverIdx.Set(idx)
				canvas.Repaint()
			}
		}
		ui.Watch(func() *openui.Node { return store.Get() }, func(_, _ *openui.Node) {
			canvas.Repaint()
		})
		updateHover := func(x, y float32) {
			spec := extractChartSpec(store.Peek())
			bounds := canvas.LayoutBounds()
			setHover(chartHitIndex(spec, bounds.W, bounds.H, x, y))
		}
		canvas.OnPointerMove(func(x, y float32) {
			updateHover(x, y)
		})
		canvas.OnPointer(func(e ui.PointerEvent) {
			switch e.Kind {
			case ui.PointerPress, ui.PointerMove:
				updateHover(e.X, e.Y)
			case ui.PointerCancel:
				setHover(-1)
			}
		})
		canvas.OnHover(func(in bool) {
			if !in {
				setHover(-1)
			}
		})

		canvas.Draw(func(pt *ui.Painter, r ui.Rect) {
			spec := extractChartSpec(store.Peek())
			hovered := hoverIdx.Peek()
			dark := rs.isDark()
			drawChart(pt, r, spec, hovered, dark)
		})
	})
}

const (
	chartLeftPad   = float32(44)
	chartRightPad  = float32(12)
	chartTopPad    = float32(10)
	chartBottomPad = float32(24)
)

func chartHitIndex(spec chartSpec, w, h, x, y float32) int {
	if w <= 20 || h <= 20 || len(spec.Series) == 0 {
		return -1
	}
	switch spec.Kind {
	case "horizontal-bar":
		n := len(spec.Categories)
		if n <= 0 || y < 0 || y > h || x < 0 || x > w {
			return -1
		}
		rowH := min(32, h/float32(max(1, n)))
		idx := int(y / rowH)
		if idx < 0 || idx >= n {
			return -1
		}
		return idx

	case "pie", "donut":
		vals := spec.Series[0].Values
		total := 0.0
		for _, v := range vals {
			if v > 0 {
				total += v
			}
		}
		if total <= 0 {
			return -1
		}
		cx, cy := w/2, h/2
		rad := min(w, h) * 0.44
		dx, dy := float64(x-cx), float64(y-cy)
		dist := math.Hypot(dx, dy)
		if dist > float64(rad)+6 {
			return -1
		}
		if spec.Kind == "donut" && dist < float64(rad)*0.45 {
			return -1
		}
		ang := math.Atan2(dy, dx) + math.Pi/2
		if ang < 0 {
			ang += 2 * math.Pi
		}
		acc := 0.0
		for i, v := range vals {
			if v <= 0 {
				continue
			}
			acc += (v / total) * 2 * math.Pi
			if ang <= acc {
				return i
			}
		}
		return len(vals) - 1
	}

	nPts := len(spec.Categories)
	for _, ser := range spec.Series {
		if len(ser.Values) > nPts {
			nPts = len(ser.Values)
		}
	}
	if nPts <= 0 {
		return -1
	}
	plotW := w - chartLeftPad - chartRightPad
	plotH := h - chartTopPad - chartBottomPad
	if plotW <= 0 || plotH <= 0 || x < chartLeftPad-6 || x > chartLeftPad+plotW+6 || y < 0 || y > h {
		return -1
	}

	if spec.Kind == "scatter" && len(spec.XNumbers) > 0 {
		minX, maxX := spec.XNumbers[0], spec.XNumbers[0]
		for _, xv := range spec.XNumbers[1:] {
			if xv < minX {
				minX = xv
			}
			if xv > maxX {
				maxX = xv
			}
		}
		if maxX == minX {
			maxX = minX + 1
		}
		minY, maxY := 0.0, 0.0
		firstVal := true
		for _, ser := range spec.Series {
			for _, v := range ser.Values {
				if firstVal {
					minY, maxY = min(0, v), max(0, v)
					firstVal = false
				} else {
					minY = min(minY, v)
					maxY = max(maxY, v)
				}
			}
		}
		if maxY == minY {
			maxY = minY + 1
		}
		bestIdx := -1
		bestDist := float64(36)
		for _, ser := range spec.Series {
			for i, v := range ser.Values {
				px := chartLeftPad + float32((spec.XNumbers[min(i, len(spec.XNumbers)-1)]-minX)/(maxX-minX))*plotW
				py := chartTopPad + plotH - float32((v-minY)/(maxY-minY))*plotH
				d := math.Hypot(float64(x-px), float64(y-py))
				if d < bestDist {
					bestDist = d
					bestIdx = i
				}
			}
		}
		return bestIdx
	}

	if spec.Kind == "bar" || nPts == 1 {
		idx := int((x - chartLeftPad) / plotW * float32(nPts))
		return max(0, min(nPts-1, idx))
	}
	idx := int(math.Round(float64((x - chartLeftPad) / plotW * float32(nPts-1))))
	return max(0, min(nPts-1, idx))
}

func formatChartValue(val float64, format string) string {
	txt := formatCompactAxis(val)
	if format == "percent" && !strings.HasSuffix(txt, "%") {
		return txt + "%"
	}
	return txt
}

func drawChart(pt *ui.Painter, r ui.Rect, spec chartSpec, hovered int, dark bool) {
	if r.W <= 20 || r.H <= 20 || len(spec.Series) == 0 {
		return
	}
	muted := s.Hex("#6e727b")
	ink := s.Hex("#1c1d20")
	gridCol := s.Hex("#e6e7eb")
	bgCol := s.Hex("#ffffff")
	tipBg := s.Hex("#ffffff")
	if dark {
		muted = s.Hex("#93969f")
		ink = s.Hex("#ededf0")
		gridCol = s.Hex("#2c2d33")
		bgCol = s.Hex("#1a1a1d")
		tipBg = s.Hex("#24252b")
	}
	labelAttr := s.Of(s.FontSize(11), s.FontFeatures("tnum"))
	hair := float32(1)
	if sc := pt.Scale(); sc > 1 {
		hair = 1 / sc
	}

	switch spec.Kind {
	case "pie", "donut":
		drawPieChart(pt, r, spec, hovered, dark, bgCol, tipBg, gridCol, ink, muted)
		return
	case "horizontal-bar":
		drawHorizontalBarChart(pt, r, spec, hovered, dark, ink, muted, gridCol, labelAttr)
		return
	}

	// Cartesian plot (bar, line, area, scatter)
	leftPad := chartLeftPad
	rightPad := chartRightPad
	topPad := chartTopPad
	bottomPad := chartBottomPad
	plot := ui.Rect{
		X: r.X + leftPad,
		Y: r.Y + topPad,
		W: max(1, r.W-leftPad-rightPad),
		H: max(1, r.H-topPad-bottomPad),
	}

	nPts := len(spec.Categories)
	for _, ser := range spec.Series {
		if len(ser.Values) > nPts {
			nPts = len(ser.Values)
		}
	}
	if nPts == 0 {
		return
	}

	// Compute Y domain
	minY, maxY := 0.0, 0.0
	firstVal := true
	if spec.Stacked && (spec.Kind == "bar" || spec.Kind == "area") {
		for i := 0; i < nPts; i++ {
			posSum, negSum := 0.0, 0.0
			for _, ser := range spec.Series {
				if i < len(ser.Values) {
					v := ser.Values[i]
					if v >= 0 {
						posSum += v
					} else {
						negSum += v
					}
				}
			}
			if posSum > maxY || firstVal {
				maxY = posSum
			}
			if negSum < minY || firstVal {
				minY = negSum
			}
			firstVal = false
		}
	} else {
		for _, ser := range spec.Series {
			for _, v := range ser.Values {
				if firstVal {
					minY, maxY = min(0, v), max(0, v)
					firstVal = false
				} else {
					if v < minY {
						minY = v
					}
					if v > maxY {
						maxY = v
					}
				}
			}
		}
	}
	if maxY == minY {
		maxY = minY + 1
	}
	spanY := maxY - minY
	yOf := func(v float64) float32 {
		norm := (v - minY) / spanY
		return plot.Y + plot.H - float32(norm)*plot.H
	}
	zeroY := yOf(0)

	// Horizontal grid lines (4 steps) & Y-axis labels
	const ticks = 4
	for t := 0; t <= ticks; t++ {
		frac := float64(t) / float64(ticks)
		val := minY + spanY*frac
		yy := plot.Y + plot.H - float32(frac)*plot.H
		pt.Fill(ui.Rect{X: plot.X, Y: yy, W: plot.W, H: hair}, gridCol, 0)
		lbl := pt.ShapeText(formatChartValue(val, spec.Format), labelAttr, leftPad-6)
		pt.Text(lbl, r.X+max(0, leftPad-6-lbl.Width), yy-lbl.Height/2, muted)
	}

	// X-axis labels (skip overlapping ticks automatically)
	maxLabels := max(2, int(plot.W/56))
	step := max(1, (nPts+maxLabels-1)/maxLabels)
	xCenter := func(i int) float32 {
		if spec.Kind == "bar" || nPts == 1 {
			return plot.X + (float32(i)+0.5)*plot.W/float32(nPts)
		}
		return plot.X + float32(i)*plot.W/float32(nPts-1)
	}
	for i := 0; i < nPts; i += step {
		if i < len(spec.Categories) {
			xc := xCenter(i)
			lblCol := muted
			if i == hovered {
				lblCol = ink
			}
			lbl := pt.ShapeText(clipLabel(spec.Categories[i], 10), labelAttr, 64)
			lx := max(plot.X, min(plot.X+plot.W-lbl.Width, xc-lbl.Width/2))
			pt.Text(lbl, lx, plot.Y+plot.H+6, lblCol)
		}
	}

	hasHover := hovered >= 0 && hovered < nPts
	var hoverPointX float32
	var hoverPointTopY float32 = plot.Y + plot.H

	pt.Clip(ui.Rect{X: plot.X - 2, Y: plot.Y - 2, W: plot.W + 4, H: plot.H + 4}, 0, func() {
		switch spec.Kind {
		case "bar":
			slotW := plot.W / float32(nPts)
			if hasHover {
				bandX := plot.X + float32(hovered)*slotW + 2
				bandW := max(4, slotW-4)
				bandAlpha := float32(0.06)
				if dark {
					bandAlpha = 0.08
				}
				pt.Fill(ui.Rect{X: bandX, Y: plot.Y, W: bandW, H: plot.H}, ink.Alpha(bandAlpha), 6)
				hoverPointX = xCenter(hovered)
			}
			groupW := slotW * 0.68
			if spec.Stacked {
				barW := min(36, groupW)
				for i := 0; i < nPts; i++ {
					bx := plot.X + float32(i)*slotW + (slotW-barW)/2
					acc := 0.0
					for si, ser := range spec.Series {
						if i >= len(ser.Values) {
							continue
						}
						v := ser.Values[i]
						if v == 0 {
							continue
						}
						y0 := yOf(acc)
						y1 := yOf(acc + v)
						acc += v
						top, bot := min(y0, y1), max(y0, y1)
						if i == hovered && top < hoverPointTopY {
							hoverPointTopY = top
						}
						rad := float32(0)
						if si == len(spec.Series)-1 {
							rad = min(3, barW/4)
						}
						col := chartSeriesColor(si, dark)
						if hasHover && i != hovered {
							col = col.Alpha(0.42)
						}
						pt.Fill(ui.Rect{X: bx, Y: top, W: barW, H: max(1, bot-top)}, col, rad)
					}
				}
			} else {
				nSer := len(spec.Series)
				gap := float32(2)
				if nSer == 1 {
					gap = 0
				}
				barW := min(32, max(2, (groupW-gap*float32(nSer-1))/float32(nSer)))
				totalGroup := barW*float32(nSer) + gap*float32(nSer-1)
				for i := 0; i < nPts; i++ {
					startX := plot.X + float32(i)*slotW + (slotW-totalGroup)/2
					for si, ser := range spec.Series {
						if i >= len(ser.Values) {
							continue
						}
						v := ser.Values[i]
						y1 := yOf(v)
						top, bot := min(zeroY, y1), max(zeroY, y1)
						if i == hovered && top < hoverPointTopY {
							hoverPointTopY = top
						}
						bx := startX + float32(si)*(barW+gap)
						col := chartSeriesColor(si, dark)
						if hasHover && i != hovered {
							col = col.Alpha(0.42)
						}
						pt.Fill(ui.Rect{X: bx, Y: top, W: barW, H: max(1.5, bot-top)}, col, min(3, barW/3))
					}
				}
			}

		case "line", "area":
			if hasHover {
				hoverPointX = xCenter(hovered)
				pt.Fill(ui.Rect{X: hoverPointX, Y: plot.Y, W: hair, H: plot.H}, muted.Alpha(0.55), 0)
			}
			stackedPrev := make([]float64, nPts)
			for si, ser := range spec.Series {
				col := chartSeriesColor(si, dark)
				var pts [][2]float32
				var basePts [][2]float32
				for i := 0; i < len(ser.Values) && i < nPts; i++ {
					xc := xCenter(i)
					v := ser.Values[i]
					baseV := 0.0
					if spec.Kind == "area" && spec.Stacked {
						baseV = stackedPrev[i]
						v += baseV
						stackedPrev[i] = v
					}
					py := yOf(v)
					if i == hovered && py < hoverPointTopY {
						hoverPointTopY = py
					}
					pts = append(pts, [2]float32{xc, py})
					basePts = append(basePts, [2]float32{xc, yOf(baseV)})
				}
				if len(pts) == 0 {
					continue
				}
				if spec.Kind == "area" && len(pts) >= 2 {
					area := &ui.Path{}
					area.MoveTo(pts[0][0], pts[0][1])
					for _, p := range pts[1:] {
						area.LineTo(p[0], p[1])
					}
					for i := len(basePts) - 1; i >= 0; i-- {
						area.LineTo(basePts[i][0], basePts[i][1])
					}
					area.Close()
					pt.FillPath(area, col.Alpha(0.14))
				}
				if len(pts) >= 2 {
					pt.StrokePolyline(pts, 2, col)
				}
				if len(pts) <= 24 {
					for i, p := range pts {
						if hasHover && i == hovered {
							continue
						}
						dot := &ui.Path{}
						dot.Circle(p[0], p[1], 3)
						pt.FillPath(dot, col)
					}
				}
				if hasHover && hovered < len(pts) {
					hp := pts[hovered]
					halo := &ui.Path{}
					halo.Circle(hp[0], hp[1], 5.5)
					pt.FillPath(halo, bgCol)
					ring := &ui.Path{}
					ring.Circle(hp[0], hp[1], 5.5)
					pt.StrokePath(ring, 1.5, col.Alpha(0.45))
					dot := &ui.Path{}
					dot.Circle(hp[0], hp[1], 3.5)
					pt.FillPath(dot, col)
				}
			}

		case "scatter":
			minX, maxX := 0.0, 1.0
			if len(spec.XNumbers) > 0 {
				minX, maxX = spec.XNumbers[0], spec.XNumbers[0]
				for _, xv := range spec.XNumbers[1:] {
					if xv < minX {
						minX = xv
					}
					if xv > maxX {
						maxX = xv
					}
				}
				if maxX == minX {
					maxX = minX + 1
				}
			}
			for si, ser := range spec.Series {
				col := chartSeriesColor(si, dark)
				for i, v := range ser.Values {
					px := xCenter(i)
					if i < len(spec.XNumbers) {
						px = plot.X + float32((spec.XNumbers[i]-minX)/(maxX-minX))*plot.W
					}
					py := yOf(v)
					if hasHover && i == hovered {
						hoverPointX = px
						if py < hoverPointTopY {
							hoverPointTopY = py
						}
						halo := &ui.Path{}
						halo.Circle(px, py, 6.5)
						pt.FillPath(halo, col.Alpha(0.22))
						dot := &ui.Path{}
						dot.Circle(px, py, 4.5)
						pt.FillPath(dot, col)
					} else {
						alpha := float32(0.82)
						if hasHover {
							alpha = 0.35
						}
						dot := &ui.Path{}
						dot.Circle(px, py, 4)
						pt.FillPath(dot, col.Alpha(alpha))
					}
				}
			}
		}
	})

	// Hover readout pill
	if hasHover {
		xc := hoverPointX
		if xc == 0 {
			xc = xCenter(hovered)
		}
		var parts []string
		if hovered < len(spec.Categories) {
			parts = append(parts, spec.Categories[hovered])
		}
		for _, ser := range spec.Series {
			if hovered < len(ser.Values) {
				valStr := formatChartValue(ser.Values[hovered], spec.Format)
				if len(spec.Series) > 1 {
					parts = append(parts, ser.Name+": "+valStr)
				} else {
					parts = append(parts, valStr)
				}
			}
		}
		tipText := strings.Join(parts, " · ")
		tipLayout := pt.ShapeText(tipText, s.Of(s.FontSize(11.5), s.FontWeight(600), s.FontFeatures("tnum")), plot.W-16)
		tw, th := tipLayout.Width+16, tipLayout.Height+10
		tx := max(plot.X, min(plot.X+plot.W-tw, xc-tw/2))
		ty := max(plot.Y+2, hoverPointTopY-th-8)
		if hoverPointTopY-th-8 < plot.Y+2 {
			// When the hovered bar/point reaches near the top, place the pill beside the bar with a clean gap.
			ty = plot.Y + 4
			sideGap := float32(22)
			if xc+sideGap+tw <= plot.X+plot.W {
				tx = xc + sideGap
			} else if xc-sideGap-tw >= plot.X {
				tx = xc - sideGap - tw
			}
		}
		pill := ui.Rect{X: tx, Y: ty, W: tw, H: th}
		shadow := ui.Rect{X: tx, Y: ty + 1.5, W: tw, H: th}
		pt.Fill(shadow, s.RGBA(0, 0, 0, 0.16), 7)
		pt.Fill(pill, tipBg, 7)
		pt.Border(pill, gridCol, 1, 7)
		pt.Text(tipLayout, tx+8, ty+5, ink)
	}
}

func drawHorizontalBarChart(pt *ui.Painter, r ui.Rect, spec chartSpec, hovered int, dark bool, ink, muted, gridCol s.Color, labelAttr s.Attr) {
	if len(spec.Series) == 0 || len(spec.Categories) == 0 {
		return
	}
	vals := spec.Series[0].Values
	maxV := 0.0
	for _, v := range vals {
		if v > maxV {
			maxV = v
		}
	}
	if maxV <= 0 {
		maxV = 1
	}
	labelW := min(120, r.W*0.32)
	valW := float32(52)
	barAreaW := max(20, r.W-labelW-valW-16)
	rowH := min(32, r.H/float32(max(1, len(spec.Categories))))
	baseCol := chartSeriesColor(0, dark)
	hasHover := hovered >= 0 && hovered < len(spec.Categories) && hovered < len(vals)

	for i, cat := range spec.Categories {
		if i >= len(vals) {
			break
		}
		ry := r.Y + float32(i)*rowH
		cy := ry + rowH/2
		isHot := hasHover && i == hovered
		if isHot {
			bandAlpha := float32(0.06)
			if dark {
				bandAlpha = 0.09
			}
			pt.Fill(ui.Rect{X: r.X, Y: ry + 1, W: r.W, H: max(16, rowH-2)}, ink.Alpha(bandAlpha), 6)
		}
		lblCol := muted
		if isHot {
			lblCol = ink
		}
		lbl := pt.ShapeText(clipLabel(cat, 18), labelAttr, labelW)
		pt.Text(lbl, r.X+4, cy-lbl.Height/2, lblCol)

		bx := r.X + labelW + 8
		bh := min(14, rowH*0.52)
		pt.Fill(ui.Rect{X: bx, Y: cy - bh/2, W: barAreaW, H: bh}, gridCol.Alpha(0.55), bh/3)
		bw := max(2, float32(vals[i]/maxV)*barAreaW)
		barCol := baseCol
		if hasHover && !isHot {
			barCol = baseCol.Alpha(0.42)
		}
		pt.Fill(ui.Rect{X: bx, Y: cy - bh/2, W: bw, H: bh}, barCol, bh/3)

		valAttr := labelAttr
		if isHot {
			valAttr = s.Of(s.FontSize(11.5), s.FontWeight(600), s.FontFeatures("tnum"))
		}
		vl := pt.ShapeText(formatChartValue(vals[i], spec.Format), valAttr, valW)
		pt.Text(vl, bx+barAreaW+8, cy-vl.Height/2, ink)
	}
}

func drawPieChart(pt *ui.Painter, r ui.Rect, spec chartSpec, hovered int, dark bool, bgCol, tipBg, gridCol, ink, muted s.Color) {
	if len(spec.Series) == 0 {
		return
	}
	vals := spec.Series[0].Values
	total := 0.0
	for _, v := range vals {
		if v > 0 {
			total += v
		}
	}
	if total <= 0 {
		return
	}
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	rad := min(r.W, r.H) * 0.44
	start := -math.Pi / 2
	hasHover := hovered >= 0 && hovered < len(vals) && vals[hovered] > 0

	for i, v := range vals {
		if v <= 0 {
			continue
		}
		sweep := (v / total) * 2 * math.Pi
		steps := max(8, int(math.Ceil(sweep/(math.Pi/18))))
		ox, oy := float32(0), float32(0)
		if hasHover && i == hovered && len(vals) > 1 {
			mid := start + sweep/2
			ox = float32(math.Cos(mid)) * 4
			oy = float32(math.Sin(mid)) * 4
		}
		slice := &ui.Path{}
		slice.MoveTo(cx+ox, cy+oy)
		for k := 0; k <= steps; k++ {
			ang := start + sweep*float64(k)/float64(steps)
			px := cx + ox + float32(math.Cos(ang))*rad
			py := cy + oy + float32(math.Sin(ang))*rad
			slice.LineTo(px, py)
		}
		slice.Close()
		col := chartSeriesColor(i, dark)
		if hasHover && i != hovered {
			col = col.Alpha(0.45)
		}
		pt.FillPath(slice, col)
		if len(vals) > 1 {
			// Crisp separator line between slices
			endX := cx + ox + float32(math.Cos(start))*rad
			endY := cy + oy + float32(math.Sin(start))*rad
			pt.Line(cx+ox, cy+oy, endX, endY, 1.5, bgCol)
		}
		start += sweep
	}

	showTopPill := hasHover
	if spec.Kind == "donut" {
		hole := &ui.Path{}
		hole.Circle(cx, cy, rad*0.56)
		pt.FillPath(hole, bgCol)
		if hasHover && rad >= 44 {
			showTopPill = false
			pctStr := fmt.Sprintf("%.1f%%", vals[hovered]/total*100)
			valLayout := pt.ShapeText(pctStr, s.Of(s.FontSize(13), s.FontWeight(600), s.FontFeatures("tnum")), rad)
			catStr := ""
			if hovered < len(spec.Categories) {
				catStr = clipLabel(spec.Categories[hovered], 10)
			}
			catLayout := pt.ShapeText(catStr, s.Of(s.FontSize(10.5)), rad)
			totalH := valLayout.Height + catLayout.Height + 2
			pt.Text(valLayout, cx-valLayout.Width/2, cy-totalH/2, ink)
			if catStr != "" {
				pt.Text(catLayout, cx-catLayout.Width/2, cy-totalH/2+valLayout.Height+2, muted)
			}
		}
	}

	if showTopPill {
		cat := ""
		if hovered < len(spec.Categories) {
			cat = spec.Categories[hovered]
		}
		pct := vals[hovered] / total * 100
		tipText := fmt.Sprintf("%s · %s (%.1f%%)", cat, formatCompactAxis(vals[hovered]), pct)
		if cat == "" {
			tipText = fmt.Sprintf("%s (%.1f%%)", formatCompactAxis(vals[hovered]), pct)
		}
		tipLayout := pt.ShapeText(tipText, s.Of(s.FontSize(11.5), s.FontWeight(600), s.FontFeatures("tnum")), r.W-16)
		tw, th := tipLayout.Width+16, tipLayout.Height+10
		tx := r.X + max(4, (r.W-tw)/2)
		ty := r.Y + 4
		pill := ui.Rect{X: tx, Y: ty, W: tw, H: th}
		pt.Fill(ui.Rect{X: tx, Y: ty + 1.5, W: tw, H: th}, s.RGBA(0, 0, 0, 0.16), 7)
		pt.Fill(pill, tipBg, 7)
		pt.Border(pill, gridCol, 1, 7)
		pt.Text(tipLayout, tx+8, ty+5, ink)
	}
}

func formatCompactAxis(val float64) string {
	abs := math.Abs(val)
	switch {
	case abs >= 1e9:
		return strings.TrimSuffix(strconv.FormatFloat(val/1e9, 'f', 1, 64), ".0") + "B"
	case abs >= 1e6:
		return strings.TrimSuffix(strconv.FormatFloat(val/1e6, 'f', 1, 64), ".0") + "M"
	case abs >= 1e4:
		return strings.TrimSuffix(strconv.FormatFloat(val/1e3, 'f', 1, 64), ".0") + "K"
	case val == math.Trunc(val):
		return strconv.FormatInt(int64(val), 10)
	default:
		return strconv.FormatFloat(math.Round(val*100)/100, 'f', -1, 64)
	}
}

func clipLabel(str string, maxRunes int) string {
	runes := []rune(str)
	if len(runes) <= maxRunes {
		return str
	}
	return string(runes[:maxRunes-1]) + "…"
}

// --- Native Vector Svg Renderer ---

func (rs *renderSession) renderSvg(store *ui.Store[*openui.Node]) {
	// Svg(children, viewBox, label?, width?, height?)
	n0 := store.Peek()
	_, _, vbW, vbH := parseViewBox(n0.Arg(1).DisplayString())
	if vbW <= 0 {
		vbW = 240
	}
	if vbH <= 0 {
		vbH = 160
	}
	aspect := vbW / vbH
	label := n0.Arg(2).DisplayString()

	box := ui.Box().Style(s.Width(s.Fill), s.MinWidth(0))
	if w, ok := n0.Arg(3).AsFloat(); ok && w > 0 {
		box.Style(s.MaxWidth(s.Px(float32(w))))
	}
	if h, ok := n0.Arg(4).AsFloat(); ok && h > 0 {
		box.Style(s.Height(float32(h)))
	} else {
		box.Style(s.AspectRatio(aspect))
	}
	if label != "" {
		box.Role(ui.RoleImage).Label(label)
	}
	ui.Watch(func() *openui.Node { return store.Get() }, func(_, _ *openui.Node) {
		box.Repaint()
	})

	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		node := store.Peek()
		if node == nil || r.W <= 2 || r.H <= 2 {
			return
		}
		vx, vy, vw, vh := parseViewBox(node.Arg(1).DisplayString())
		if vw <= 0 {
			vw = 240
		}
		if vh <= 0 {
			vh = 160
		}
		scale := min(r.W/vw, r.H/vh)
		ox := r.X + (r.W-vw*scale)/2 - vx*scale
		oy := r.Y + (r.H-vh*scale)/2 - vy*scale

		dark := rs.isDark()
		defaultInk, _ := resolveSemanticColor("ink", dark, false)

		pt.Clip(r, 0, func() {
			m := ui.Scaling(scale, scale).Then(ui.Translation(ox, oy))
			pt.Transform(m, func() {
				drawSvgChildren(pt, node.Arg(0).AsNodes(), dark, defaultInk, 1.0)
			})
		})
	})
}

func drawSvgChildren(pt *ui.Painter, nodes []*openui.Node, dark bool, defaultInk s.Color, parentOpacity float32) {
	for _, n := range nodes {
		if n == nil {
			continue
		}
		switch n.Type {
		case "G":
			op := parentOpacity
			if o, ok := n.Arg(2).AsFloat(); ok {
				op *= float32(max(0, min(1, o)))
			}
			tfStr := strings.TrimSpace(n.Arg(1).DisplayString())
			if tf, ok := parseSvgTransform(tfStr); ok {
				pt.Transform(tf, func() {
					drawSvgChildren(pt, n.Arg(0).AsNodes(), dark, defaultInk, op)
				})
			} else {
				drawSvgChildren(pt, n.Arg(0).AsNodes(), dark, defaultInk, op)
			}

		case "Rect":
			// Rect(x, y, width, height, fill?, stroke?, strokeWidth?, opacity?, rx?)
			x, _ := n.Arg(0).AsFloat()
			y, _ := n.Arg(1).AsFloat()
			w, _ := n.Arg(2).AsFloat()
			h, _ := n.Arg(3).AsFloat()
			if w <= 0 || h <= 0 {
				continue
			}
			op := svgOpacity(n.Arg(7), parentOpacity)
			rx, _ := n.Arg(8).AsFloat()
			fill, hasFill, stroke, hasStroke, sw := resolveSvgPaint(n.Arg(4), n.Arg(5), n.Arg(6), dark, defaultInk, true)
			rect := ui.Rect{X: float32(x), Y: float32(y), W: float32(w), H: float32(h)}
			if hasFill {
				pt.Fill(rect, applyAlpha(fill, op), float32(rx))
			}
			if hasStroke && sw > 0 {
				pt.Border(rect, applyAlpha(stroke, op), sw, float32(rx))
			}

		case "Circle":
			// Circle(cx, cy, r, fill?, stroke?, strokeWidth?, opacity?)
			cx, _ := n.Arg(0).AsFloat()
			cy, _ := n.Arg(1).AsFloat()
			rad, _ := n.Arg(2).AsFloat()
			if rad <= 0 {
				continue
			}
			op := svgOpacity(n.Arg(6), parentOpacity)
			fill, hasFill, stroke, hasStroke, sw := resolveSvgPaint(n.Arg(3), n.Arg(4), n.Arg(5), dark, defaultInk, true)
			p := &ui.Path{}
			p.Circle(float32(cx), float32(cy), float32(rad))
			if hasFill {
				pt.FillPath(p, applyAlpha(fill, op))
			}
			if hasStroke && sw > 0 {
				pt.StrokePath(p, sw, applyAlpha(stroke, op))
			}

		case "Ellipse":
			// Ellipse(cx, cy, rx, ry, fill?, stroke?, strokeWidth?, opacity?)
			cx, _ := n.Arg(0).AsFloat()
			cy, _ := n.Arg(1).AsFloat()
			rx, _ := n.Arg(2).AsFloat()
			ry, _ := n.Arg(3).AsFloat()
			if rx <= 0 || ry <= 0 {
				continue
			}
			op := svgOpacity(n.Arg(7), parentOpacity)
			fill, hasFill, stroke, hasStroke, sw := resolveSvgPaint(n.Arg(4), n.Arg(5), n.Arg(6), dark, defaultInk, true)
			p := buildEllipsePath(float32(cx), float32(cy), float32(rx), float32(ry))
			if hasFill {
				pt.FillPath(p, applyAlpha(fill, op))
			}
			if hasStroke && sw > 0 {
				pt.StrokePath(p, sw, applyAlpha(stroke, op))
			}

		case "Line":
			// Line(x1, y1, x2, y2, stroke?, strokeWidth?, opacity?)
			x1, _ := n.Arg(0).AsFloat()
			y1, _ := n.Arg(1).AsFloat()
			x2, _ := n.Arg(2).AsFloat()
			y2, _ := n.Arg(3).AsFloat()
			op := svgOpacity(n.Arg(6), parentOpacity)
			stroke := defaultInk
			if c, ok := resolveSvgColor(n.Arg(4).DisplayString(), dark); ok {
				stroke = c
			}
			sw := float32(2)
			if w, ok := n.Arg(5).AsFloat(); ok && w > 0 {
				sw = float32(w)
			}
			pt.Line(float32(x1), float32(y1), float32(x2), float32(y2), sw, applyAlpha(stroke, op))

		case "Path":
			// Path(d, fill?, stroke?, strokeWidth?, opacity?)
			d := strings.TrimSpace(n.Arg(0).DisplayString())
			if d == "" {
				continue
			}
			p, err := ui.ParsePath(d)
			if err != nil {
				continue
			}
			op := svgOpacity(n.Arg(4), parentOpacity)
			fill, hasFill, stroke, hasStroke, sw := resolveSvgPaint(n.Arg(1), n.Arg(2), n.Arg(3), dark, defaultInk, false)
			if hasFill {
				pt.FillPath(p, applyAlpha(fill, op))
			}
			if hasStroke && sw > 0 {
				pt.StrokePath(p, sw, applyAlpha(stroke, op))
			}

		case "Polyline", "Polygon":
			// Polyline/Polygon(points, fill?, stroke?, strokeWidth?, opacity?)
			pts := parseSvgPoints(n.Arg(0).DisplayString())
			if len(pts) < 2 {
				continue
			}
			isPoly := n.Type == "Polygon"
			op := svgOpacity(n.Arg(4), parentOpacity)
			fill, hasFill, stroke, hasStroke, sw := resolveSvgPaint(n.Arg(1), n.Arg(2), n.Arg(3), dark, defaultInk, isPoly)
			p := &ui.Path{}
			p.MoveTo(pts[0][0], pts[0][1])
			for _, pt2 := range pts[1:] {
				p.LineTo(pt2[0], pt2[1])
			}
			if isPoly {
				p.Close()
			}
			if hasFill {
				pt.FillPath(p, applyAlpha(fill, op))
			}
			if hasStroke && sw > 0 {
				pt.StrokePath(p, sw, applyAlpha(stroke, op))
			}

		case "SvgText":
			// SvgText(text, x, y, size?, fill?, anchor?, weight?)
			txt := n.Arg(0).DisplayString()
			if txt == "" {
				continue
			}
			x, _ := n.Arg(1).AsFloat()
			y, _ := n.Arg(2).AsFloat()
			sz := float32(12)
			if f, ok := n.Arg(3).AsFloat(); ok && f > 0 {
				sz = float32(f)
			}
			col := defaultInk
			if c, ok := resolveSvgColor(n.Arg(4).DisplayString(), dark); ok {
				col = c
			}
			anchor := strings.ToLower(n.Arg(5).DisplayString())
			wt := s.Weight(400)
			switch strings.ToLower(n.Arg(6).DisplayString()) {
			case "medium":
				wt = 500
			case "semibold", "bold":
				wt = 600
			}
			layout := pt.ShapeText(txt, s.Of(s.FontSize(sz), s.FontWeight(wt), s.FontFeatures("tnum")), 2000)
			tx := float32(x)
			switch anchor {
			case "middle":
				tx -= layout.Width / 2
			case "end":
				tx -= layout.Width
			}
			// SVG y is baseline (~0.8em down from top of layout box).
			ty := float32(y) - layout.Height*0.78
			pt.Text(layout, tx, ty, applyAlpha(col, parentOpacity))
		}
	}
}

func resolveSvgColor(name string, dark bool) (s.Color, bool) {
	n := strings.TrimSpace(strings.ToLower(name))
	if n == "" || n == "none" || n == "transparent" {
		return s.Color{}, false
	}
	if n == "surface" {
		return resolveSemanticColor("surface", dark, true)
	}
	return resolveSemanticColor(n, dark, false)
}

func resolveSvgPaint(fillVal, strokeVal, swVal openui.Value, dark bool, defaultInk s.Color, defaultFilled bool) (fill s.Color, hasFill bool, stroke s.Color, hasStroke bool, sw float32) {
	fillStr := strings.TrimSpace(fillVal.DisplayString())
	strokeStr := strings.TrimSpace(strokeVal.DisplayString())
	if strokeStr != "" && !strings.EqualFold(strokeStr, "none") {
		if c, ok := resolveSvgColor(strokeStr, dark); ok {
			stroke, hasStroke = c, true
		}
	}
	sw = 1.5
	if w, ok := swVal.AsFloat(); ok && w >= 0 {
		sw = float32(w)
	}
	if fillStr != "" && !strings.EqualFold(fillStr, "none") {
		if c, ok := resolveSvgColor(fillStr, dark); ok {
			fill, hasFill = c, true
		}
	} else if fillStr == "" && defaultFilled && !hasStroke {
		fill, hasFill = defaultInk, true
	}
	return
}

func svgOpacity(v openui.Value, parent float32) float32 {
	if f, ok := v.AsFloat(); ok {
		return parent * float32(max(0, min(1, f)))
	}
	return parent
}

func applyAlpha(c s.Color, op float32) s.Color {
	if op >= 0.999 {
		return c
	}
	return c.Alpha(float32(c.A)/255.0 * op)
}

func buildEllipsePath(cx, cy, rx, ry float32) *ui.Path {
	const k = 0.55228475
	ox, oy := rx*k, ry*k
	p := &ui.Path{}
	p.MoveTo(cx-rx, cy)
	p.CubeTo(cx-rx, cy-oy, cx-ox, cy-ry, cx, cy-ry)
	p.CubeTo(cx+ox, cy-ry, cx+rx, cy-oy, cx+rx, cy)
	p.CubeTo(cx+rx, cy+oy, cx+ox, cy+ry, cx, cy+ry)
	p.CubeTo(cx-ox, cy+ry, cx-rx, cy+oy, cx-rx, cy)
	p.Close()
	return p
}

func parseViewBox(raw string) (x, y, w, h float32) {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ' ' || r == ',' || r == '\t'
	})
	if len(fields) != 4 {
		return 0, 0, 240, 160
	}
	fx, _ := strconv.ParseFloat(fields[0], 32)
	fy, _ := strconv.ParseFloat(fields[1], 32)
	fw, _ := strconv.ParseFloat(fields[2], 32)
	fh, _ := strconv.ParseFloat(fields[3], 32)
	return float32(fx), float32(fy), float32(fw), float32(fh)
}

func parseSvgPoints(raw string) [][2]float32 {
	tokens := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ' ' || r == ',' || r == '\t' || r == '\n'
	})
	var out [][2]float32
	for i := 0; i+1 < len(tokens); i += 2 {
		x, err1 := strconv.ParseFloat(tokens[i], 32)
		y, err2 := strconv.ParseFloat(tokens[i+1], 32)
		if err1 == nil && err2 == nil {
			out = append(out, [2]float32{float32(x), float32(y)})
		}
	}
	return out
}

func parseSvgTransform(raw string) (ui.Matrix, bool) {
	if raw == "" {
		return ui.Identity, false
	}
	openIdx := strings.IndexByte(raw, '(')
	closeIdx := strings.IndexByte(raw, ')')
	if openIdx <= 0 || closeIdx <= openIdx {
		return ui.Identity, false
	}
	fn := strings.ToLower(strings.TrimSpace(raw[:openIdx]))
	argsRaw := strings.FieldsFunc(raw[openIdx+1:closeIdx], func(r rune) bool {
		return r == ' ' || r == ',' || r == '\t'
	})
	nums := make([]float32, 0, len(argsRaw))
	for _, a := range argsRaw {
		f, err := strconv.ParseFloat(a, 32)
		if err != nil {
			return ui.Identity, false
		}
		nums = append(nums, float32(f))
	}
	switch fn {
	case "translate":
		if len(nums) == 1 {
			return ui.Translation(nums[0], 0), true
		}
		if len(nums) == 2 {
			return ui.Translation(nums[0], nums[1]), true
		}
	case "scale":
		if len(nums) == 1 {
			return ui.Scaling(nums[0], nums[0]), true
		}
		if len(nums) == 2 {
			return ui.Scaling(nums[0], nums[1]), true
		}
	case "rotate":
		if len(nums) == 1 {
			return ui.Rotation(nums[0]), true
		}
		if len(nums) == 3 {
			return ui.Rotation(nums[0]).Around(nums[1], nums[2]), true
		}
	}
	return ui.Identity, false
}
