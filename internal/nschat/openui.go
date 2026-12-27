package nschat

import (
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/nswidgets"
	"miya/internal/openui"
)

type contentSegment struct {
	openUI    bool
	streaming bool
	text      string
}

// splitOpenUIFences splits Markdown into alternating prose segments and fenced
// ```openui / ```oui / ```openui-lang blocks. When no OpenUI fence is present,
// it returns nil so the caller keeps the fast single-TextView streaming path.
func splitOpenUIFences(src string, msgStreaming bool) []contentSegment {
	if !strings.Contains(src, "```") && !strings.Contains(src, "~~~") {
		return nil
	}
	lines := strings.Split(src, "\n")
	var out []contentSegment
	var mdBuf []string
	found := false

	flushMD := func() {
		if len(mdBuf) == 0 {
			return
		}
		text := strings.Join(mdBuf, "\n")
		mdBuf = nil
		if strings.TrimSpace(text) != "" {
			out = append(out, contentSegment{text: text})
		}
	}

	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimLeft(line, " \t")
		ch, count, lang, ok := parseFenceOpen(trimmed)
		if !ok {
			mdBuf = append(mdBuf, line)
			i++
			continue
		}
		isOpenUI := lang == "openui" || lang == "oui" || lang == "openui-lang"
		if !isOpenUI {
			// Pass non-OpenUI fenced code blocks through verbatim to Markdown.
			mdBuf = append(mdBuf, line)
			i++
			for i < len(lines) {
				mdBuf = append(mdBuf, lines[i])
				if isFenceClose(strings.TrimLeft(lines[i], " \t"), ch, count) {
					i++
					break
				}
				i++
			}
			continue
		}
		found = true
		flushMD()
		i++
		var codeLines []string
		closed := false
		for i < len(lines) {
			if isFenceClose(strings.TrimLeft(lines[i], " \t"), ch, count) {
				closed = true
				i++
				break
			}
			codeLines = append(codeLines, lines[i])
			i++
		}
		out = append(out, contentSegment{
			openUI:    true,
			streaming: !closed && msgStreaming,
			text:      strings.Join(codeLines, "\n"),
		})
	}
	if !found {
		return nil
	}
	flushMD()
	return out
}

func parseFenceOpen(trimmed string) (ch byte, count int, lang string, ok bool) {
	if len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, "", false
	}
	ch = trimmed[0]
	for count < len(trimmed) && trimmed[count] == ch {
		count++
	}
	if count < 3 {
		return 0, 0, "", false
	}
	info := strings.TrimSpace(trimmed[count:])
	if ch == '`' && strings.ContainsRune(info, '`') {
		return 0, 0, "", false
	}
	fields := strings.Fields(info)
	if len(fields) > 0 {
		lang = strings.ToLower(fields[0])
	}
	return ch, count, lang, true
}

func isFenceClose(trimmed string, ch byte, minCount int) bool {
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	return n >= minCount && strings.TrimSpace(trimmed[n:]) == ""
}

type openUIEnv struct {
	cx       *core.Scope
	rt       *openui.Runtime
	rev      *core.Signal[int]
	onLink   func(string)
	onPrompt func(string, any)
}

func (v View) openUIBlock(cx *core.Scope, id string, srcFn func() string, streamingFn func() bool) core.Node {
	rt := openui.NewRuntime(srcFn(), streamingFn())
	rev := core.NewSignal(cx, 0)
	rt.SetOnChange(func() { rev.Update(func(n int) int { return n + 1 }) })
	cx.Effect(func() {
		rt.SetSource(srcFn(), streamingFn())
	})
	env := &openUIEnv{
		cx:       cx,
		rt:       rt,
		rev:      rev,
		onPrompt: v.OnOpenUIPrompt,
		onLink: func(raw string) {
			if v.OnLink != nil {
				v.OnLink(raw)
				return
			}
			cx.OpenURL(raw, nil)
		},
	}
	return core.View{
		TestID: id,
		Style:  core.Style{MinWidth: core.Pt(0), Width: core.Pct(100)},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				rev.Get()
				root := rt.Root()
				if root == nil {
					if streamingFn() {
						return nswidgets.WorkingLabel(cx, "bulb", func() string { return tr("Rendering interactive view…") })
					}
					return nil
				}
				return env.renderNode(cx, root, 0)
			}),
		},
	}
}

func (e *openUIEnv) exec(plan *openui.ActionPlan) {
	if plan == nil {
		return
	}
	effects := e.rt.Execute(plan, nil)
	for _, eff := range effects {
		switch eff.Kind {
		case openui.ActionToAssistant:
			if e.onPrompt != nil && strings.TrimSpace(eff.Text) != "" {
				e.onPrompt(eff.Text, eff.Context)
			}
		case openui.ActionOpenURL:
			if e.onLink != nil && strings.TrimSpace(eff.Text) != "" {
				e.onLink(eff.Text)
			}
		case openui.ActionCopyToClipboard:
			if eff.Text != "" {
				e.cx.SetClipboard(eff.Text)
			}
		}
	}
}

func (e *openUIEnv) renderChildren(cx *core.Scope, nodes []*openui.Node, cardDepth int) []core.Node {
	out := make([]core.Node, 0, len(nodes))
	for _, child := range nodes {
		if n := e.renderNode(cx, child, cardDepth); n != nil {
			out = append(out, n)
		}
	}
	return out
}

func (e *openUIEnv) renderNode(cx *core.Scope, n *openui.Node, cardDepth int) core.Node {
	if n == nil {
		return nil
	}
	colors := nswidgets.ColorsOf(cx)
	switch n.Type {
	case "Card":
		variant := strings.ToLower(n.Arg(1).DisplayString())
		gap := openUIGap(n.Arg(2), 10)
		pad := openUIGap(n.Arg(3), 14)
		children := e.renderChildren(cx, n.Arg(0).AsNodes(), cardDepth+1)
		return core.View{
			Style: core.Style{Gap: gap, Padding: core.All(pad), CornerRadius: 12, MinWidth: core.Pt(0), Width: core.Pct(100)},
			StyleFunc: func() core.Style {
				// Enforce Miya HIG: nested cards never draw outer borders.
				if cardDepth > 0 || variant == "clear" {
					return core.Style{Background: colors.Subtle()}
				}
				if variant == "soft" || variant == "sunk" {
					return core.Style{Background: colors.Subtle(), BorderWidth: 1, BorderColor: colors.Line()}
				}
				return core.Style{Background: colors.Panel(), BorderWidth: 1, BorderColor: colors.Line()}
			},
			Children: children,
		}

	case "Col", "Stack":
		dir := core.Column
		gapIdx := 1
		if n.Type == "Stack" && strings.EqualFold(n.Arg(1).DisplayString(), "row") {
			dir = core.Row
			gapIdx = 2
		}
		gap := openUIGap(n.Arg(gapIdx), 8)
		st := core.Style{Direction: dir, Gap: gap, MinWidth: core.Pt(0)}
		if dir == core.Row {
			st.Wrap = core.Wrap
			st.AlignItems = core.AlignCenter
		}
		return core.View{Style: st, Children: e.renderChildren(cx, n.Arg(0).AsNodes(), cardDepth)}

	case "Row", "Buttons":
		dir := core.Row
		if n.Type == "Buttons" && strings.EqualFold(n.Arg(1).DisplayString(), "column") {
			dir = core.Column
		}
		gap := openUIGap(n.Arg(1), 8)
		if n.Type == "Buttons" {
			gap = 8
		}
		st := core.Style{Direction: dir, Gap: gap, AlignItems: core.AlignCenter, Wrap: core.Wrap, MinWidth: core.Pt(0)}
		switch strings.ToLower(n.Arg(3).DisplayString()) {
		case "between", "space-between":
			st.JustifyContent = core.JustifySpaceBetween
		case "center", "middle":
			st.JustifyContent = core.JustifyCenter
		case "end", "right":
			st.JustifyContent = core.JustifyEnd
		}
		return core.View{Style: st, Children: e.renderChildren(cx, n.Arg(0).AsNodes(), cardDepth)}

	case "Grid":
		gap := openUIGap(n.Arg(3), 10)
		cols, _ := n.Arg(1).AsInt()
		children := e.renderChildren(cx, n.Arg(0).AsNodes(), cardDepth)
		if cols <= 1 {
			return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: gap, MinWidth: core.Pt(0)}, Children: children}
		}
		var rows []core.Node
		for i := 0; i < len(children); i += cols {
			end := min(i+cols, len(children))
			rowItems := make([]core.Node, 0, end-i)
			for _, ch := range children[i:end] {
				rowItems = append(rowItems, core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{ch}})
			}
			rows = append(rows, core.View{Style: core.Style{Direction: core.Row, Gap: gap, MinWidth: core.Pt(0)}, Children: rowItems})
		}
		return core.View{Style: core.Style{Gap: gap, MinWidth: core.Pt(0)}, Children: rows}

	case "Box", "Form", "Carousel":
		children := e.renderChildren(cx, n.Arg(0).AsNodes(), cardDepth)
		if n.Type == "Carousel" {
			return core.Scroll{Horizontal: true, Style: core.Style{MinWidth: core.Pt(0)}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, Gap: 10}, Children: children},
			}}
		}
		return core.View{Style: core.Style{Gap: 8, MinWidth: core.Pt(0)}, Children: children}

	case "Spacer":
		return core.Spacer()

	case "Divider", "Separator":
		return core.View{Style: core.Style{Height: core.Pt(1), Width: core.Pct(100), FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} }}

	case "Title", "CardHeader":
		title := n.Arg(0).DisplayString()
		subtitle := n.Arg(1).DisplayString()
		var rows []core.Node
		if title != "" {
			rows = append(rows, core.Text{Content: title, Selectable: core.SelectableOn,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 16, FontWeight: ui.Semibold, Color: colors.Ink()}
				}})
		}
		if subtitle != "" && n.Type == "CardHeader" {
			rows = append(rows, core.Text{Content: subtitle, Selectable: core.SelectableOn,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12, Color: colors.Muted()}
				}})
		}
		return core.View{Style: core.Style{Gap: 3, MinWidth: core.Pt(0)}, Children: rows}

	case "Text", "TextContent", "Label":
		text := n.Arg(0).DisplayString()
		size := core.Points(13)
		weight := core.FontWeight(0)
		colorName := strings.ToLower(n.Arg(2).DisplayString())
		switch strings.ToLower(n.Arg(1).DisplayString()) {
		case "xs", "small":
			size = 11
		case "sm":
			size = 12
		case "lg", "large":
			size = 16
			weight = ui.Semibold
		case "large-heavy", "xl":
			size = 22
			weight = ui.Bold
		case "small-heavy":
			size = 13
			weight = ui.Semibold
		case "semibold", "bold":
			weight = ui.Semibold
		case "medium":
			weight = ui.Medium
		}
		return core.Text{Content: text, Selectable: core.SelectableOn,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: size, FontWeight: weight, Color: openUIColor(colors, colorName)}
			}}

	case "Caption":
		text := n.Arg(0).DisplayString()
		colorName := strings.ToLower(n.Arg(1).DisplayString())
		return core.Text{Content: text, Selectable: core.SelectableOn,
			StyleFunc: func() core.Style {
				c := colors.Muted()
				if colorName != "" {
					c = openUIColor(colors, colorName)
				}
				return core.Style{FontSize: 11, Color: c}
			}}

	case "Markdown":
		return ui.TextView{Markdown: n.Arg(0).DisplayString(), Styles: transcriptMarkdownStyles(cx), Selectable: true, NoCodeBlockScrollbar: true}

	case "Code", "Math":
		return core.View{
			Style: core.Style{Padding: core.All(10), CornerRadius: 8, MinWidth: core.Pt(0)},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Subtle(), BorderWidth: 1, BorderColor: colors.Line()}
			},
			Children: []core.Node{
				core.Text{Content: n.Arg(0).DisplayString(), Selectable: core.SelectableOn,
					StyleFunc: func() core.Style {
						return core.Style{FontFamily: nswidgets.MonoFont, FontSize: 12, Color: colors.Ink()}
					}},
			},
		}

	case "Badge":
		text := n.Arg(0).DisplayString()
		tone := strings.ToLower(n.Arg(1).DisplayString())
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(2, 8), CornerRadius: 999, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				fg := openUIColor(colors, tone)
				if tone == "" || tone == "neutral" {
					return core.Style{Background: colors.Subtle(), BorderWidth: 1, BorderColor: colors.Line()}
				}
				return core.Style{Background: ui.Mix(fg, colors.Panel(), 0.85)}
			},
			Children: []core.Node{
				core.Text{Content: text, StyleFunc: func() core.Style {
					c := colors.Muted()
					if tone != "" && tone != "neutral" {
						c = openUIColor(colors, tone)
					}
					return core.Style{FontSize: 11, FontWeight: ui.Medium, Color: c}
				}},
			},
		}

	case "Quote", "Callout":
		title := n.Arg(0).DisplayString()
		body := n.Arg(1).DisplayString()
		if body == "" {
			body = title
			title = ""
		}
		tone := strings.ToLower(n.Arg(2).DisplayString())
		return core.View{
			Style: core.Style{Padding: core.All(12), CornerRadius: 8, Borders: core.Edges{Left: 3}, Gap: 4, MinWidth: core.Pt(0)},
			StyleFunc: func() core.Style {
				accent := colors.Link()
				if tone != "" {
					accent = openUIColor(colors, tone)
				}
				return core.Style{Background: colors.Subtle(), BorderColors: core.EdgeColors{Left: accent}}
			},
			Children: []core.Node{
				core.Show{When: func() bool { return title != "" }, Then: func(*core.Scope) core.Node {
					return core.Text{Content: title, StyleFunc: func() core.Style { return core.Style{FontSize: 13, FontWeight: ui.Semibold, Color: colors.Ink()} }}
				}},
				core.Text{Content: body, Selectable: core.SelectableOn, StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: colors.Ink()} }},
			},
		}

	case "List", "ListBlock":
		itemsVal := n.Arg(0)
		marker := strings.ToLower(n.Arg(1).DisplayString())
		var rows []core.Node
		if itemsVal.Kind == openui.KindArray {
			for idx, item := range itemsVal.Arr {
				prefix := "•"
				if marker == "number" {
					prefix = strconv.Itoa(idx+1) + "."
				} else if marker == "none" {
					prefix = ""
				}
				if item.Kind == openui.KindNode && item.Node != nil {
					rows = append(rows, e.renderNode(cx, item.Node, cardDepth))
					continue
				}
				label := item.DisplayString()
				detail := ""
				if item.Kind == openui.KindObject && item.Obj != nil {
					if v, ok := item.Obj.Get("title"); ok {
						label = v.DisplayString()
					} else if v, ok := item.Obj.Get("label"); ok {
						label = v.DisplayString()
					}
					if v, ok := item.Obj.Get("subtitle"); ok {
						detail = v.DisplayString()
					} else if v, ok := item.Obj.Get("description"); ok {
						detail = v.DisplayString()
					}
				}
				rowChildren := []core.Node{}
				if prefix != "" {
					rowChildren = append(rowChildren, core.Text{Content: prefix, StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: colors.Muted(), FlexShrink: core.NoShrink} }})
				}
				textCol := []core.Node{core.Text{Content: label, Selectable: core.SelectableOn, StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: colors.Ink()} }}}
				if detail != "" {
					textCol = append(textCol, core.Text{Content: detail, Selectable: core.SelectableOn, StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: colors.Muted()} }})
				}
				rowChildren = append(rowChildren, core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2}, Children: textCol})
				rows = append(rows, core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignStart, MinWidth: core.Pt(0)}, Children: rowChildren})
			}
		}
		return core.View{Style: core.Style{Gap: 6, MinWidth: core.Pt(0)}, Children: rows}

	case "Table":
		return e.renderTable(cx, n, colors)

	case "Button":
		label := n.Arg(0).DisplayString()
		action := n.Arg(1).Action
		variant := ui.ButtonSecondary
		switch strings.ToLower(n.Arg(2).DisplayString()) {
		case "primary", "solid":
			variant = ui.ButtonPrimary
		case "ghost":
			variant = ui.ButtonGhost
		case "danger", "destructive":
			variant = ui.ButtonDanger
		}
		return ui.Button{
			Text:    label,
			Variant: variant,
			Size:    ui.SizeSmall,
			OnPress: func() { e.exec(action) },
		}

	case "IconButton":
		iconName := n.Arg(0).DisplayString()
		action := n.Arg(1).Action
		label := n.Arg(2).DisplayString()
		if label == "" {
			label = iconName
		}
		svgFn := nswidgets.IconOf("bulb")
		if _, ok := nswidgets.LookupSVG(iconName); ok {
			svgFn = nswidgets.IconOf(iconName)
		}
		return ui.IconButton{Icon: svgFn, Label: label, Size: 28, IconSize: 15, OnPress: func() { e.exec(action) }}

	case "Pressable":
		action := n.Arg(1).Action
		return base.Button{
			OnPress:  func(core.PressEvent) { e.exec(action) },
			Style:    core.Style{CornerRadius: 8, MinWidth: core.Pt(0)},
			Children: e.renderChildren(cx, n.Arg(0).AsNodes(), cardDepth),
		}

	case "Link":
		label := n.Arg(0).DisplayString()
		href := n.Arg(1).DisplayString()
		if label == "" {
			label = href
		}
		return ui.Link{Text: label, OnPress: func(core.PressEvent) { e.onLink(href) }}

	case "Input", "TextArea":
		binding := n.Binding(0)
		label := n.Arg(1).DisplayString()
		isNum := n.Type == "Input" && strings.EqualFold(n.Arg(2).DisplayString(), "number")
		placeholder := n.Arg(3).DisplayString()
		if n.Type == "TextArea" {
			placeholder = n.Arg(2).DisplayString()
		}
		cur := n.Arg(0).DisplayString()
		if binding != "" {
			cur = e.rt.Get(binding).DisplayString()
		}
		input := ui.Input{
			Label:       label,
			Placeholder: placeholder,
			Multiline:   n.Type == "TextArea",
			Value:       func() string { return cur },
			OnChange: func(next string) {
				if binding == "" {
					return
				}
				if isNum {
					if f, err := strconv.ParseFloat(strings.TrimSpace(next), 64); err == nil {
						e.rt.Set(binding, openui.Number(f))
						return
					}
				}
				e.rt.Set(binding, openui.String(next))
			},
		}
		if label == "" {
			return input
		}
		return core.View{Style: core.Style{Gap: 4, MinWidth: core.Pt(0)}, Children: []core.Node{
			core.Text{Content: label, StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: colors.Muted()} }},
			input,
		}}

	case "Checkbox":
		binding := n.Binding(0)
		label := n.Arg(1).DisplayString()
		checked := n.Arg(0).Truthy()
		if binding != "" {
			checked = e.rt.Get(binding).Truthy()
		}
		return ui.Checkbox{
			Label:   label,
			Checked: func() bool { return checked },
			OnChange: func(on bool) {
				if binding != "" {
					e.rt.Set(binding, openui.Bool(on))
				}
			},
		}

	case "Select", "SegmentedControl", "RadioGroup":
		binding := n.Binding(0)
		opts := openUIOptions(n.Arg(1))
		label := n.Arg(2).DisplayString()
		cur := n.Arg(0).DisplayString()
		if binding != "" {
			cur = e.rt.Get(binding).DisplayString()
		}
		ctrl := ui.Select[string]{
			Label:   label,
			Options: opts,
			Value:   func() string { return cur },
			OnChange: func(next string) {
				if binding != "" {
					e.rt.Set(binding, openui.String(next))
				}
			},
		}
		if label == "" {
			return ctrl
		}
		return core.View{Style: core.Style{Gap: 4, MinWidth: core.Pt(0)}, Children: []core.Node{
			core.Text{Content: label, StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: colors.Muted()} }},
			ctrl,
		}}

	case "Slider":
		binding := n.Binding(0)
		minVal, _ := n.Arg(1).AsFloat()
		maxVal, ok := n.Arg(2).AsFloat()
		if !ok || maxVal <= minVal {
			maxVal = minVal + 100
		}
		step, _ := n.Arg(3).AsFloat()
		label := n.Arg(4).DisplayString()
		unit := n.Arg(5).DisplayString()
		val, _ := n.Arg(0).AsFloat()
		if binding != "" {
			if f, ok := e.rt.Get(binding).AsFloat(); ok {
				val = f
			}
		}
		slider := ui.Slider{
			Label: label,
			Min:   minVal,
			Max:   maxVal,
			Step:  step,
			Value: func() float64 { return val },
			OnChange: func(next float64) {
				if binding != "" {
					e.rt.Set(binding, openui.Number(next))
				}
			},
		}
		header := fmt.Sprintf("%s %s%s", label, openui.FormatPlainNumber(val), unit)
		return core.View{Style: core.Style{Gap: 4, MinWidth: core.Pt(0)}, Children: []core.Node{
			core.Text{Content: strings.TrimSpace(header), StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: colors.Muted()} }},
			slider,
		}}

	case "Icon":
		name := n.Arg(0).DisplayString()
		size, ok := n.Arg(1).AsFloat()
		if !ok || size <= 0 {
			size = 16
		}
		if _, found := nswidgets.LookupSVG(name); found {
			return nswidgets.Icon(name, core.Points(size), colors.Ink)
		}
		return nil

	case "Image", "SearchImage":
		src := n.Arg(0).DisplayString()
		alt := n.Arg(1).DisplayString()
		if src == "" {
			return nil
		}
		return core.Image{Source: core.Src(imageURI(src)), Label: alt, ResizeMode: core.Contain,
			Style: core.Style{MaxWidth: core.Pct(100), Height: core.Pt(180), CornerRadius: 8}}

	case "Svg":
		return e.renderSVGNode(cx, n, colors)

	case "Chart", "BarChart", "LineChart", "AreaChart", "PieChart", "HorizontalBarChart":
		return e.renderChartNode(cx, n, colors)

	case "Flashcard":
		flipped := core.NewSignal(cx, false)
		front, back := n.Arg(0).DisplayString(), n.Arg(1).DisplayString()
		return base.Button{
			OnPress: func(core.PressEvent) { flipped.Update(func(v bool) bool { return !v }) },
			Style:   core.Style{Padding: core.All(14), CornerRadius: 10, BorderWidth: 1, MinWidth: core.Pt(0)},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Subtle(), BorderColor: colors.Line()}
			},
			Children: []core.Node{
				core.Text{ContentFunc: func() string {
					if flipped.Get() {
						return back
					}
					return front
				}, StyleFunc: func() core.Style { return core.Style{FontSize: 14, Color: colors.Ink()} }},
			},
		}

	default:
		// Graceful fallback: render any child nodes or display text.
		if kids := n.Arg(0).AsNodes(); len(kids) > 0 {
			return core.View{Style: core.Style{Gap: 6, MinWidth: core.Pt(0)}, Children: e.renderChildren(cx, kids, cardDepth)}
		}
		if s := n.Arg(0).DisplayString(); s != "" {
			return core.Text{Content: s, StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: colors.Ink()} }}
		}
		return nil
	}
}

func (e *openUIEnv) renderTable(cx *core.Scope, n *openui.Node, colors nswidgets.Colors) core.Node {
	colsVal := n.Arg(0)
	rowsVal := n.Arg(1)
	var headers []string
	if colsVal.Kind == openui.KindArray {
		for _, c := range colsVal.Arr {
			if c.Kind == openui.KindObject && c.Obj != nil {
				if lbl, ok := c.Obj.Get("label"); ok {
					headers = append(headers, lbl.DisplayString())
					continue
				}
			}
			headers = append(headers, c.DisplayString())
		}
	}
	var tableRows []core.Node
	if len(headers) > 0 {
		cells := make([]core.Node, 0, len(headers))
		for _, h := range headers {
			cells = append(cells, core.Text{Content: h, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(60), FontSize: 12, FontWeight: ui.Semibold},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }})
		}
		tableRows = append(tableRows, core.View{
			Style:     core.Style{Direction: core.Row, Gap: 8, Padding: core.Symmetric(6, 8), Borders: core.Edges{Bottom: 1}},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
			Children:  cells,
		})
	}
	if rowsVal.Kind == openui.KindArray {
		for _, rv := range rowsVal.Arr {
			if rv.Kind != openui.KindArray {
				continue
			}
			cells := make([]core.Node, 0, len(rv.Arr))
			for _, cell := range rv.Arr {
				cells = append(cells, core.Text{Content: cell.DisplayString(), Selectable: core.SelectableOn,
					Style:     core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(60), FontSize: 12},
					StyleFunc: func() core.Style { return core.Style{Color: colors.Ink()} }})
			}
			tableRows = append(tableRows, core.View{
				Style:     core.Style{Direction: core.Row, Gap: 8, Padding: core.Symmetric(6, 8), Borders: core.Edges{Bottom: 1}},
				StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
				Children:  cells,
			})
		}
	}
	return core.View{
		Style:     core.Style{CornerRadius: 8, BorderWidth: 1, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line()} },
		Children:  tableRows,
	}
}

func (e *openUIEnv) renderSVGNode(cx *core.Scope, n *openui.Node, colors nswidgets.Colors) core.Node {
	markup := strings.TrimSpace(n.Arg(0).DisplayString())
	if markup == "" {
		return nil
	}
	parsed, err := core.ParseSVG([]byte(markup))
	if err != nil {
		return core.Text{Content: tr("Unable to render SVG"), StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: colors.Muted()} }}
	}
	w, h := parsed.Size()
	if reqW, ok := n.Arg(1).AsFloat(); ok && reqW > 0 {
		w = core.Points(reqW)
	}
	if reqH, ok := n.Arg(2).AsFloat(); ok && reqH > 0 {
		h = core.Points(reqH)
	}
	if w <= 0 {
		w = 480
	}
	if h <= 0 {
		h = 220
	}
	return core.SVGView{
		SVG:   parsed,
		Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(w), Height: core.Pt(h), AlignSelf: core.AlignCenter},
	}
}

func (e *openUIEnv) renderChartNode(cx *core.Scope, n *openui.Node, colors nswidgets.Colors) core.Node {
	// Extract labels and numeric series from OpenUI chart args.
	var labels []string
	var values []float64
	rawData := n.Arg(0)
	if rawData.Kind == openui.KindArray {
		for _, item := range rawData.Arr {
			if item.Kind == openui.KindObject && item.Obj != nil {
				lbl := ""
				for _, k := range []string{"label", "name", "x", "category"} {
					if v, ok := item.Obj.Get(k); ok {
						lbl = v.DisplayString()
						break
					}
				}
				var val float64
				for _, k := range []string{"value", "y", "count", "amount"} {
					if v, ok := item.Obj.Get(k); ok {
						if f, ok := v.AsFloat(); ok {
							val = f
							break
						}
					}
				}
				labels = append(labels, lbl)
				values = append(values, val)
			}
		}
	}
	if len(values) == 0 {
		// Alternate positional form: Chart(labels, series)
		if labelsVal := n.Arg(0); labelsVal.Kind == openui.KindArray {
			for _, l := range labelsVal.Arr {
				labels = append(labels, l.DisplayString())
			}
		}
		if seriesVal := n.Arg(1); seriesVal.Kind == openui.KindArray && len(seriesVal.Arr) > 0 {
			first := seriesVal.Arr[0]
			if first.Kind == openui.KindObject && first.Obj != nil {
				if vals, ok := first.Obj.Get("values"); ok && vals.Kind == openui.KindArray {
					for _, v := range vals.Arr {
						f, _ := v.AsFloat()
						values = append(values, f)
					}
				}
			} else if first.Kind == openui.KindNumber {
				for _, v := range seriesVal.Arr {
					f, _ := v.AsFloat()
					values = append(values, f)
				}
			}
		}
	}
	if len(values) == 0 {
		return nil
	}
	const svgW, svgH = 480.0, 180.0
	maxV := 0.0
	for _, v := range values {
		if math.Abs(v) > maxV {
			maxV = math.Abs(v)
		}
	}
	if maxV == 0 {
		maxV = 1
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %.0f %.0f">`, svgW, svgH)
	plotW := svgW - 32
	plotH := svgH - 42
	barStep := plotW / float64(len(values))
	barW := math.Max(8, barStep*0.62)
	for i, v := range values {
		h := (math.Max(0, v) / maxV) * plotH
		x := 16 + float64(i)*barStep + (barStep-barW)/2
		y := 14 + (plotH - h)
		fmt.Fprintf(&sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="4" fill="#007aff" opacity="0.88"/>`, x, y, barW, math.Max(2, h))
		if i < len(labels) && labels[i] != "" {
			fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" font-size="10" text-anchor="middle" fill="#8e8e93">%s</text>`, x+barW/2, svgH-8, html.EscapeString(labels[i]))
		}
	}
	sb.WriteString(`</svg>`)
	parsed, err := core.ParseSVG([]byte(sb.String()))
	if err != nil {
		return nil
	}
	return core.SVGView{
		SVG:   parsed,
		Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(svgW), Height: core.Pt(svgH)},
	}
}

func openUIGap(v openui.Value, fallback core.Points) core.Points {
	if f, ok := v.AsFloat(); ok && f >= 0 {
		return core.Points(f)
	}
	switch strings.ToLower(v.DisplayString()) {
	case "none", "0":
		return 0
	case "xs":
		return 4
	case "s", "sm":
		return 6
	case "m", "md":
		return 10
	case "l", "lg":
		return 14
	case "xl":
		return 20
	}
	return fallback
}

func openUIColor(colors nswidgets.Colors, name string) core.Color {
	switch name {
	case "muted", "secondary":
		return colors.Muted()
	case "success", "green":
		return colors.Success()
	case "warning", "warn", "orange":
		return colors.WarnInk()
	case "danger", "error", "red", "destructive":
		return colors.Danger()
	case "info", "link", "accent", "blue", "primary":
		return colors.Link()
	default:
		return colors.Ink()
	}
}

func openUIOptions(v openui.Value) []ui.Option[string] {
	if v.Kind != openui.KindArray {
		return nil
	}
	out := make([]ui.Option[string], 0, len(v.Arr))
	for _, item := range v.Arr {
		if item.Kind == openui.KindObject && item.Obj != nil {
			val := ""
			lbl := ""
			if fv, ok := item.Obj.Get("value"); ok {
				val = fv.DisplayString()
			}
			if fl, ok := item.Obj.Get("label"); ok {
				lbl = fl.DisplayString()
			}
			if lbl == "" {
				lbl = val
			}
			out = append(out, ui.Option[string]{Value: val, Label: lbl})
			continue
		}
		s := item.DisplayString()
		out = append(out, ui.Option[string]{Value: s, Label: s})
	}
	return out
}
