package render

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/richtext"

	"miya/internal/openui"
	"miya/internal/widgets"
	"miya/locales"
)

func tr(msg string) string { return locales.T(msg) }

// Options configures host integration and device presentation for an OpenUI view.
type Options struct {
	Mobile    bool
	Dark      func() bool
	OnPrompt  func(text string)
	OnOpenURL func(url string)
	OnCopy    func(text string)
	LoadImage func(ctx context.Context, url string) (ui.ImageSource, error)
	Markdown  func(text string)
}

type layoutCtx struct {
	path       string
	cardDepth  int
	isRootCol  bool
	inCardCol  bool
	inGridCell bool
	form       *formScope
}

type formField struct {
	binding string
	label   string
	rules   *openui.Object
}

type formScope struct {
	fields []formField
}

func (f *formScope) register(binding, label string, rulesVal openui.Value) {
	if f == nil || binding == "" {
		return
	}
	var ro *openui.Object
	if rulesVal.Kind == openui.KindObject {
		ro = rulesVal.Obj
	}
	for i := range f.fields {
		if f.fields[i].binding == binding {
			f.fields[i].label = label
			f.fields[i].rules = ro
			return
		}
	}
	f.fields = append(f.fields, formField{binding: binding, label: label, rules: ro})
}

func (f *formScope) bindingNames() []string {
	if f == nil || len(f.fields) == 0 {
		return nil
	}
	out := make([]string, 0, len(f.fields))
	for _, fld := range f.fields {
		if fld.binding != "" && !slices.Contains(out, fld.binding) {
			out = append(out, fld.binding)
		}
	}
	return out
}

type slotItem struct {
	key  slotKey
	node *openui.Node
}

type slotKey struct {
	index   int
	typ     string
	binding string
}

type renderSession struct {
	rt         *openui.Runtime
	opts       Options
	rev        *ui.Signal[uint64]
	syncing    bool
	strSigs    map[string]*ui.Signal[string]
	numSigs    map[string]*ui.Signal[float64]
	boolSigs   map[string]*ui.Signal[bool]
	formErrors map[string]*ui.Signal[string]
	uiFlags    map[string]*ui.Signal[bool]
}

// View mounts a reactive native OpenUI Lang 1.0 component tree that updates
// smoothly across streaming chunks and local $variable interactions without
// remounting active inputs or sliders.
func View(source func() string, streaming func() bool, opts Options) {
	initSrc := ui.Untrack(source)
	initStream := false
	if streaming != nil {
		initStream = ui.Untrack(streaming)
	}

	rs := &renderSession{
		rt:         openui.NewRuntime(initSrc, initStream),
		opts:       opts,
		rev:        ui.NewSignal[uint64](1),
		strSigs:    make(map[string]*ui.Signal[string]),
		numSigs:    make(map[string]*ui.Signal[float64]),
		boolSigs:   make(map[string]*ui.Signal[bool]),
		formErrors: make(map[string]*ui.Signal[string]),
		uiFlags:    make(map[string]*ui.Signal[bool]),
	}

	rs.rt.SetOnChange(func() {
		rs.syncSignalsFromRuntime()
		rs.rev.Update(func(v uint64) uint64 { return v + 1 })
	})

	type srcSnap struct {
		code   string
		stream bool
	}
	ui.Watch(func() srcSnap {
		st := false
		if streaming != nil {
			st = streaming()
		}
		return srcSnap{code: source(), stream: st}
	}, func(cur, prev srcSnap) {
		if cur != prev {
			rs.rt.SetSource(cur.code, cur.stream)
		}
	})

	rootStore := ui.NewMemo(func() *openui.Node {
		_ = rs.rev.Get()
		return rs.rt.Root()
	})

	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(4, 0)).Children(func() {
		ui.Show(func() bool { return rootStore.Get() != nil }, func() {
			rs.renderSlotList(func() []*openui.Node {
				if r := rootStore.Get(); r != nil {
					return []*openui.Node{r}
				}
				return nil
			}, layoutCtx{path: "root", isRootCol: true})
		}, func() {
			ui.Show(func() bool { return streaming != nil && streaming() }, func() {
				widgets.RunningLabel(tr("Loading…"))
			})
		})
	})
}

func (rs *renderSession) isDark() bool {
	if rs.opts.Dark != nil {
		return rs.opts.Dark()
	}
	th := ui.Current().Theme()
	if th == nil {
		return false
	}
	return th.Background.R < 128
}

func (rs *renderSession) strSignal(binding string) *ui.Signal[string] {
	if sig, ok := rs.strSigs[binding]; ok {
		return sig
	}
	sig := ui.NewSignal(rs.rt.Get(binding).DisplayString())
	rs.strSigs[binding] = sig
	return sig
}

func (rs *renderSession) strSignalChoice(binding string, values []string) *ui.Signal[string] {
	if sig, ok := rs.strSigs[binding]; ok {
		return sig
	}
	cur := rs.rt.Get(binding).DisplayString()
	if (cur == "" || !slices.Contains(values, cur)) && len(values) > 0 {
		cur = values[0]
	}
	sig := ui.NewSignal(cur)
	rs.strSigs[binding] = sig
	return sig
}

func (rs *renderSession) numSignal(binding string, fallback float64) *ui.Signal[float64] {
	if sig, ok := rs.numSigs[binding]; ok {
		return sig
	}
	v, ok := rs.rt.Get(binding).AsFloat()
	if !ok {
		v = fallback
	}
	sig := ui.NewSignal(v)
	rs.numSigs[binding] = sig
	return sig
}

func (rs *renderSession) boolSignal(binding string) *ui.Signal[bool] {
	if sig, ok := rs.boolSigs[binding]; ok {
		return sig
	}
	sig := ui.NewSignal(rs.rt.Get(binding).Truthy())
	rs.boolSigs[binding] = sig
	return sig
}

func (rs *renderSession) errSignal(binding string) *ui.Signal[string] {
	if sig, ok := rs.formErrors[binding]; ok {
		return sig
	}
	sig := ui.NewSignal("")
	rs.formErrors[binding] = sig
	return sig
}

func (rs *renderSession) flagSignal(key string, initial bool) *ui.Signal[bool] {
	if sig, ok := rs.uiFlags[key]; ok {
		return sig
	}
	sig := ui.NewSignal(initial)
	rs.uiFlags[key] = sig
	return sig
}

func (rs *renderSession) syncSignalsFromRuntime() {
	if rs.syncing {
		return
	}
	rs.syncing = true
	defer func() { rs.syncing = false }()

	for name, sig := range rs.strSigs {
		v := rs.rt.Get(name)
		want := v.DisplayString()
		cur := sig.Peek()
		if cur == want {
			continue
		}
		// Keep in-progress numeric typing such as "12." or "-0" intact while its numeric value matches.
		if vf, ok := v.StrictFloat(); ok {
			if cf, err := strconv.ParseFloat(strings.TrimSpace(cur), 64); err == nil && cf == vf {
				continue
			}
		}
		sig.Set(want)
	}
	for name, sig := range rs.numSigs {
		if vf, ok := rs.rt.Get(name).AsFloat(); ok && sig.Peek() != vf {
			sig.Set(vf)
		}
	}
	for name, sig := range rs.boolSigs {
		vb := rs.rt.Get(name).Truthy()
		if sig.Peek() != vb {
			sig.Set(vb)
		}
	}
}

func (rs *renderSession) runAction(plan *openui.ActionPlan, fallbackLabel string, lctx layoutCtx) {
	if plan == nil && fallbackLabel != "" {
		plan = &openui.ActionPlan{Steps: []openui.ActionStep{{
			Kind:      openui.ActionToAssistant,
			ValueExpr: openui.StringLit{Value: fallbackLabel},
		}}}
	}
	if plan == nil {
		return
	}

	var formBindings []string
	if lctx.form != nil {
		formBindings = lctx.form.bindingNames()
	}

	playSelectionHaptic(rs.opts.Mobile)
	ctx := ui.Current()
	for _, step := range plan.Steps {
		if step.Kind == openui.ActionToAssistant && lctx.form != nil && !rs.validateForm(lctx.form) {
			return
		}
		effects := rs.rt.Execute(&openui.ActionPlan{Steps: []openui.ActionStep{step}}, formBindings)
		for _, ef := range effects {
			switch ef.Kind {
			case openui.ActionCopyToClipboard:
				if rs.opts.OnCopy != nil {
					rs.opts.OnCopy(ef.Text)
				} else {
					ctx.WriteClipboard(ef.Text)
				}

			case openui.ActionOpenURL:
				safe := sanitizeHTTPURL(ef.Text)
				if safe == "" {
					continue
				}
				if rs.opts.OnOpenURL != nil {
					rs.opts.OnOpenURL(safe)
				}

			case openui.ActionToAssistant:
				prompt := strings.TrimSpace(ef.Text)
				// Prevent UI actions from hijacking local /slash commands.
				if strings.HasPrefix(prompt, "/") {
					prompt = " " + prompt
				}
				if ef.Context != nil {
					if raw, err := json.Marshal(ef.Context); err == nil && string(raw) != "{}" && string(raw) != "null" {
						if prompt != "" {
							prompt += "\n\n```json\n" + string(raw) + "\n```"
						} else {
							prompt = string(raw)
						}
					}
				}
				if strings.TrimSpace(prompt) != "" && rs.opts.OnPrompt != nil {
					rs.opts.OnPrompt(strings.TrimSpace(prompt))
				}
			}
		}
	}
}

func (rs *renderSession) validateForm(f *formScope) bool {
	valid := true
	for _, fld := range f.fields {
		errMsg := validateValueRules(rs.rt.Get(fld.binding), fld.rules)
		rs.errSignal(fld.binding).Set(errMsg)
		if errMsg != "" {
			valid = false
		}
	}
	return valid
}

func validateValueRules(val openui.Value, rules *openui.Object) string {
	if rules == nil {
		return ""
	}
	txt := strings.TrimSpace(val.DisplayString())
	if req, ok := rules.Get("required"); ok && req.Truthy() {
		if val.IsNull() || txt == "" || (val.Kind == openui.KindBool && !val.Bool) {
			return "Required"
		}
	}
	if txt == "" {
		return ""
	}
	if numRule, ok := rules.Get("numeric"); ok && numRule.Truthy() {
		if _, nok := val.AsFloat(); !nok {
			return "Enter a valid number"
		}
	}
	if minV, ok := rules.Get("min"); ok {
		if lo, lok := minV.AsFloat(); lok {
			if vf, vok := val.AsFloat(); !vok || vf < lo {
				return fmt.Sprintf("Minimum is %s", openui.FormatPlainNumber(lo))
			}
		}
	}
	if maxV, ok := rules.Get("max"); ok {
		if hi, hok := maxV.AsFloat(); hok {
			if vf, vok := val.AsFloat(); !vok || vf > hi {
				return fmt.Sprintf("Maximum is %s", openui.FormatPlainNumber(hi))
			}
		}
	}
	if minLen, ok := rules.Get("minLength"); ok {
		if n, nok := minLen.AsInt(); nok && len([]rune(txt)) < n {
			return fmt.Sprintf("At least %d characters", n)
		}
	}
	if maxLen, ok := rules.Get("maxLength"); ok {
		if n, nok := maxLen.AsInt(); nok && len([]rune(txt)) > n {
			return fmt.Sprintf("At most %d characters", n)
		}
	}
	if em, ok := rules.Get("email"); ok && em.Truthy() {
		if _, err := mail.ParseAddress(txt); err != nil {
			return "Enter a valid email"
		}
	}
	if uRule, ok := rules.Get("url"); ok && uRule.Truthy() {
		if sanitizeHTTPURL(txt) == "" {
			return "Enter a valid http(s) URL"
		}
	}
	if pat, ok := rules.Get("pattern"); ok {
		if ps, pok := pat.AsString(); pok && ps != "" {
			if re, err := regexp.Compile(ps); err == nil && !re.MatchString(txt) {
				return "Invalid format"
			}
		}
	}
	return ""
}

func sanitizeHTTPURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return ""
	}
	if u.Host == "" {
		return ""
	}
	return u.String()
}

func (rs *renderSession) renderSlotList(getNodes func() []*openui.Node, lctx layoutCtx) {
	ui.ForStore(func() []slotItem {
		nodes := getNodes()
		out := make([]slotItem, 0, len(nodes))
		for i, n := range nodes {
			if n == nil {
				continue
			}
			out = append(out, slotItem{
				key:  slotKey{index: i, typ: n.Type, binding: n.Binding(0)},
				node: n,
			})
		}
		return out
	}, func(it slotItem) slotKey {
		return it.key
	}, func(item *ui.Store[slotItem]) {
		key := item.Peek().key
		nodeStore := ui.NewMemo(func() *openui.Node { return item.Get().node })
		childCtx := lctx
		childCtx.path = fmt.Sprintf("%s/%d:%s", lctx.path, key.index, key.typ)
		rs.renderNode(key.typ, &storeAdapter{memo: nodeStore}, childCtx)
	})
}

// storeAdapter adapts a Memo[*openui.Node] to the Get/Peek methods used by component renderers.
type storeAdapter struct {
	memo *ui.Memo[*openui.Node]
}

func (a *storeAdapter) Get() *openui.Node  { return a.memo.Get() }
func (a *storeAdapter) Peek() *openui.Node { return a.memo.Peek() }

func (a *storeAdapter) toUIStore() *ui.Store[*openui.Node] {
	// Wrap for charts_svg helpers via ForStore single-element bridge or direct read.
	return nil
}

func (rs *renderSession) renderNode(typ string, node *storeAdapter, lctx layoutCtx) {
	childCtx := lctx
	childCtx.isRootCol = false
	childCtx.inCardCol = false
	childCtx.inGridCell = false

	switch typ {
	// --- Layout Primitives ---
	case "Col", "Stack":
		// Stack(children, direction?, gap?, align?, justify?, wrap?) in react-ui vs
		// Col(children, gap?, align?) in intelligent-ui-library.
		n0 := node.Peek()
		isRow := typ == "Stack" && strings.EqualFold(n0.Arg(1).DisplayString(), "row")
		if isRow {
			row := ui.Row().Style(s.Width(s.Fill), s.MinWidth(0))
			row.Style(s.Dynamic(func() s.Attr {
				n := node.Get()
				gap := resolveStackGap(n.Arg(2), 10)
				al := parseAlign(n.Arg(3).DisplayString(), s.Center)
				ju := parseJustify(n.Arg(4).DisplayString(), s.Start)
				wr, _ := n.Arg(5).AsBool()
				return s.Of(s.Gap(gap), s.Align(al), s.Justify(ju), s.Wrap(wr))
			}))
			row.Children(func() {
				rs.renderSlotList(func() []*openui.Node { return node.Get().Arg(0).AsNodes() }, childCtx)
			})
			return
		}

		col := ui.Column().Style(s.Width(s.Fill), s.MinWidth(0))
		defaultGap := float32(10)
		if lctx.isRootCol {
			defaultGap = 16
		} else if lctx.inCardCol {
			defaultGap = 12
		}
		col.Style(s.Dynamic(func() s.Attr {
			n := node.Get()
			gapArg := n.Arg(1)
			alArg := n.Arg(2)
			if typ == "Stack" {
				gapArg = n.Arg(2)
				alArg = n.Arg(3)
			}
			gap := resolveGapSteps(gapArg, defaultGap)
			al := parseAlign(alArg.DisplayString(), s.Stretch)
			return s.Of(s.Gap(gap), s.Align(al))
		}))
		col.Children(func() {
			rs.renderSlotList(func() []*openui.Node { return node.Get().Arg(0).AsNodes() }, childCtx)
		})

	case "Row", "Buttons":
		// Row(children, gap?, align?, justify?, wrap?)
		// Buttons(children, direction?)
		n0 := node.Peek()
		if typ == "Buttons" && strings.EqualFold(n0.Arg(1).DisplayString(), "column") {
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8)).Children(func() {
				rs.renderSlotList(func() []*openui.Node { return node.Get().Arg(0).AsNodes() }, childCtx)
			})
			return
		}
		row := ui.Row().Style(s.Width(s.Fill), s.MinWidth(0))
		row.Style(s.Dynamic(func() s.Attr {
			n := node.Get()
			if typ == "Buttons" {
				return s.Of(s.Gap(8), s.Align(s.Center), s.Wrap(true))
			}
			gap := resolveGapSteps(n.Arg(1), 8)
			al := parseAlign(n.Arg(2).DisplayString(), s.Center)
			ju := parseJustify(n.Arg(3).DisplayString(), s.Start)
			wr, _ := n.Arg(4).AsBool()
			return s.Of(s.Gap(gap), s.Align(al), s.Justify(ju), s.Wrap(wr))
		}))
		row.Children(func() {
			rs.renderSlotList(func() []*openui.Node { return node.Get().Arg(0).AsNodes() }, childCtx)
		})

	case "Box":
		// Box(children?, direction?, gap?, padding?, background?, radius?, border?, width?, height?, flex?, align?, justify?, wrap?)
		box := ui.Column().Style(s.MinWidth(0))
		box.Style(s.Dynamic(func() s.Attr {
			n := node.Get()
			dir := s.Vertical
			defaultAlign := s.Stretch
			if strings.EqualFold(n.Arg(1).DisplayString(), "row") {
				dir = s.Horizontal
				defaultAlign = s.Center
			}
			var attrs []s.Attr
			attrs = append(attrs, s.Direction(dir))
			attrs = append(attrs, s.Gap(resolveGapSteps(n.Arg(2), 0)))
			if pad := resolveGapSteps(n.Arg(3), -1); pad >= 0 {
				attrs = append(attrs, s.Padding(pad))
			}
			if bgStr := n.Arg(4).DisplayString(); bgStr != "" {
				if c, ok := resolveSemanticColor(bgStr, rs.isDark(), true); ok {
					attrs = append(attrs, s.Background(c))
				}
			}
			if rad := parseRadius(n.Arg(5), 0); rad > 0 {
				attrs = append(attrs, s.Radius(rad), s.Overflow(s.Clip))
			}
			if bd, ok := n.Arg(6).AsBool(); ok && bd {
				attrs = append(attrs, s.BorderWidth(1), s.BorderColor(widgets.Line))
			}
			if wAttr, ok := parseLengthAttr(n.Arg(7), true); ok {
				attrs = append(attrs, wAttr)
			} else if n.Arg(9).IsNull() && dir == s.Vertical {
				attrs = append(attrs, s.Width(s.Fill))
			}
			if hAttr, ok := parseLengthAttr(n.Arg(8), false); ok {
				attrs = append(attrs, hAttr)
			}
			if fl, ok := n.Arg(9).AsFloat(); ok && fl > 0 {
				attrs = append(attrs, s.Grow(float32(fl)), s.Basis(0))
			}
			attrs = append(attrs, s.Align(parseAlign(n.Arg(10).DisplayString(), defaultAlign)))
			attrs = append(attrs, s.Justify(parseJustify(n.Arg(11).DisplayString(), s.Start)))
			if wr, ok := n.Arg(12).AsBool(); ok && wr {
				attrs = append(attrs, s.Wrap(true))
			}
			return s.Of(attrs...)
		}))
		box.Children(func() {
			rs.renderSlotList(func() []*openui.Node { return node.Get().Arg(0).AsNodes() }, childCtx)
		})

	case "Grid":
		// Grid(children, columns?: number, minChildWidth?: number, gap?: number)
		grid := ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Wrap(true), s.Align(s.Stretch))
		gridSz := grid.Size()
		grid.Style(s.Dynamic(func() s.Attr {
			gap := resolveGapSteps(node.Get().Arg(3), 10)
			return s.Gap(gap)
		}))
		grid.Children(func() {
			ui.ForStore(func() []slotItem {
				n := node.Get()
				nodes := n.Arg(0).AsNodes()
				out := make([]slotItem, 0, len(nodes))
				for i, ch := range nodes {
					if ch != nil {
						out = append(out, slotItem{
							key:  slotKey{index: i, typ: ch.Type, binding: ch.Binding(0)},
							node: ch,
						})
					}
				}
				return out
			}, func(it slotItem) slotKey { return it.key }, func(item *ui.Store[slotItem]) {
				key := item.Peek().key
				nodeStore := ui.NewMemo(func() *openui.Node { return item.Get().node })
				cell := ui.Column().Style(s.MinWidth(0))
				cell.Style(s.Dynamic(func() s.Attr {
					n := node.Get()
					cols := 2
					if c, ok := n.Arg(1).AsInt(); ok && c >= 1 && c <= 12 {
						cols = c
					}
					minW := float32(140)
					if mw, ok := n.Arg(2).AsFloat(); ok && mw > 40 {
						minW = float32(mw)
					}
					gap := resolveGapSteps(n.Arg(3), 10)
					availW := gridSz.Get().Width
					if availW > 0 {
						fitCols := max(1, int((availW+gap)/(minW+gap)))
						if fitCols < cols {
							cols = fitCols
						}
						cellW := max(min(minW, availW), (availW-gap*float32(cols-1))/float32(cols)-0.5)
						return s.Of(s.Width(cellW))
					}
					if rs.opts.Mobile && cols > 2 {
						cols = 2
					}
					pct := float32(100.0/float64(cols)) - 1.5
					return s.Of(s.Grow(1), s.Basis(s.Percent(max(20, pct))))
				}))
				cell.Children(func() {
					cCtx := childCtx
					cCtx.inGridCell = true
					cCtx.path = fmt.Sprintf("%s/g%d:%s", lctx.path, key.index, key.typ)
					rs.renderNode(key.typ, &storeAdapter{memo: nodeStore}, cCtx)
				})
			})
		})

	case "Card":
		// Card(children, variant?: "outline"|"soft"|"sunk"|"clear", gap?: number, padding?: number)
		// Enforce Miya HIG anti-card-in-card rule: nested cards (cardDepth > 0) never draw outer borders or shadows.
		cardCtx := childCtx
		cardCtx.cardDepth = lctx.cardDepth + 1
		cardCtx.inCardCol = true

		cardRadius := float32(12)
		if rs.opts.Mobile {
			cardRadius = 14
		}
		card := ui.Column().Style(s.Width(s.Fill), s.MinWidth(0))
		if lctx.inGridCell {
			card.Style(s.Grow(1))
		}
		card.Style(s.Dynamic(func() s.Attr {
			n := node.Get()
			variant := strings.ToLower(strings.TrimSpace(n.Arg(1).DisplayString()))
			gap := resolveGapSteps(n.Arg(2), 12)
			defaultPad := float32(16)
			if lctx.cardDepth > 0 || variant == "soft" || variant == "sunk" {
				defaultPad = 12
			}
			pad := resolveGapSteps(n.Arg(3), defaultPad)

			if variant == "clear" {
				return s.Of(s.Gap(gap), s.Padding(0))
			}
			if lctx.cardDepth > 0 || variant == "soft" || variant == "sunk" {
				return s.Of(
					s.Gap(gap),
					s.Padding(pad),
					s.Radius(10),
					s.Background(widgets.Subtle),
				)
			}
			return s.Of(
				s.Gap(gap),
				s.Padding(pad),
				s.Radius(cardRadius),
				s.Background(widgets.Panel),
				s.BorderWidth(1),
				s.BorderColor(widgets.Line),
			)
		}))
		card.Children(func() {
			rs.renderSlotList(func() []*openui.Node { return node.Get().Arg(0).AsNodes() }, cardCtx)
		})

	case "Carousel":
		// Carousel(children, itemWidth?: number, gap?: number)
		sc := ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill), s.MinWidth(0)).Scrollbars(false)
		sc.Children(func() {
			row := ui.Row().Style(s.Align(s.Stretch), s.Padding(2, 0))
			row.Style(s.Dynamic(func() s.Attr {
				return s.Gap(resolveGapSteps(node.Get().Arg(2), 12))
			}))
			row.Children(func() {
				ui.ForStore(func() []slotItem {
					nodes := node.Get().Arg(0).AsNodes()
					out := make([]slotItem, 0, len(nodes))
					for i, ch := range nodes {
						if ch != nil {
							out = append(out, slotItem{
								key:  slotKey{index: i, typ: ch.Type, binding: ch.Binding(0)},
								node: ch,
							})
						}
					}
					return out
				}, func(it slotItem) slotKey { return it.key }, func(item *ui.Store[slotItem]) {
					key := item.Peek().key
					nodeStore := ui.NewMemo(func() *openui.Node { return item.Get().node })
					w := float32(240)
					if iw, ok := node.Peek().Arg(1).AsFloat(); ok && iw >= 100 && iw <= 520 {
						w = float32(iw)
					}
					if rs.opts.Mobile && w > 260 {
						w = 260
					}
					ui.Column().Style(s.Width(w), s.NoShrink(true), s.MinWidth(0)).Children(func() {
						cCtx := childCtx
						cCtx.path = fmt.Sprintf("%s/c%d:%s", lctx.path, key.index, key.typ)
						rs.renderNode(key.typ, &storeAdapter{memo: nodeStore}, cCtx)
					})
				})
			})
		})

	case "Popover":
		// Popover(trigger: string | Node[], content: string | Node[])
		openSig := rs.flagSignal(lctx.path+":pop", false)
		minH := float32(28)
		if rs.opts.Mobile {
			minH = 44
		}
		btn := widgets.Quiet().Style(widgets.HoverColors, s.MinHeight(minH), s.Padding(4, 8), s.Gap(5), s.AlignSelf(s.Start))
		btn.Children(func() {
			n0 := node.Peek()
			if trigNodes := n0.Arg(0).AsNodes(); len(trigNodes) > 0 {
				rs.renderSlotList(func() []*openui.Node { return node.Get().Arg(0).AsNodes() }, childCtx)
			} else {
				ui.Text(func() string { return node.Get().Arg(0).DisplayString() }).Style(s.FontSize(13), s.TextColor(widgets.Accent))
			}
		})
		btn.OnClick(func() {
			openSig.Set(!openSig.Peek())
		})
		ui.PopoverBase(btn, openSig, func(panel ui.Element) {
			widgets.PopupPanel(panel, 280)
			panel.Style(widgets.PopoverMotion)
			if contentNodes := node.Peek().Arg(1).AsNodes(); len(contentNodes) > 0 {
				pCtx := childCtx
				pCtx.cardDepth = 1
				rs.renderSlotList(func() []*openui.Node { return node.Get().Arg(1).AsNodes() }, pCtx)
			} else {
				ui.Text(func() string { return node.Get().Arg(1).DisplayString() }).Style(s.FontSize(13), s.LineHeight(1.45), s.TextColor(widgets.Ink), s.Wrap(true))
			}
		})

	case "Divider", "Separator":
		vertical := strings.EqualFold(node.Peek().Arg(0).DisplayString(), "vertical")
		hairline(vertical)

	case "Spacer":
		ui.Spacer()

	// --- Text & Typography ---
	case "Title", "CardHeader":
		if typ == "CardHeader" {
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Show(func() bool { return node.Get().Arg(0).DisplayString() != "" }, func() {
					ui.Text(func() string { return node.Get().Arg(0).DisplayString() }).
						Style(widgets.SectionTitle(16), s.TextColor(widgets.Ink), s.Wrap(true)).Selectable()
				})
				ui.Show(func() bool { return node.Get().Arg(1).DisplayString() != "" }, func() {
					ui.Text(func() string { return node.Get().Arg(1).DisplayString() }).
						Style(s.FontSize(12), s.TextColor(widgets.Muted), widgets.ProseBody(1.45), s.Wrap(true)).Selectable()
				})
			})
			return
		}
		// Title(text, size?: "sm"|"md"|"lg"|"xl"|"2xl"|"3xl", color?: Color)
		ui.Text(func() string { return node.Get().Arg(0).DisplayString() }).
			Style(s.MinWidth(0), s.Wrap(true), s.Balance(true), s.Dynamic(func() s.Attr {
				n := node.Get()
				sz, wt := float32(16), s.Weight(600)
				switch strings.ToLower(n.Arg(1).DisplayString()) {
				case "sm":
					sz = 14
				case "md", "":
					sz = 16
				case "lg":
					sz = 18
				case "xl":
					sz, wt = 21, 700
				case "2xl":
					sz, wt = 26, 700
				case "3xl":
					sz, wt = 32, 700
				}
				col := widgets.Ink
				if c, ok := resolveSemanticColor(n.Arg(2).DisplayString(), rs.isDark(), false); ok {
					col = c
				}
				lh, ls := float32(1.3), float32(0)
				if sz >= 20 {
					lh, ls = 1.2, -0.02*sz
				} else if sz >= 16 {
					lh, ls = 1.25, -0.01*sz
				}
				return s.Of(s.FontSize(sz), s.FontWeight(wt), s.TextColor(col), s.FontFeatures("tnum"), s.LineHeight(lh), s.LetterSpacing(ls))
			})).Selectable()

	case "Text", "TextContent":
		rs.renderTextNode(typ, node, childCtx)

	case "Caption":
		// Caption(text, color?)
		ui.Text(func() string { return node.Get().Arg(0).DisplayString() }).
			Style(s.FontSize(12), s.FontFeatures("tnum"), s.MinWidth(0), s.Wrap(true), s.Dynamic(func() s.Attr {
				col := widgets.Muted
				if c, ok := resolveSemanticColor(node.Get().Arg(1).DisplayString(), rs.isDark(), false); ok {
					col = c
				}
				return s.TextColor(col)
			})).Selectable()

	case "Label":
		ui.Text(func() string { return node.Get().Arg(0).DisplayString() }).
			Style(s.FontSize(12), s.FontWeight(500), s.TextColor(widgets.Ink), s.MinWidth(0), s.Wrap(true))

	case "Badge":
		// Badge(text, color?: "neutral"|"info"|"success"|"warning"|"danger"|"purple"|"pink", icon?: string)
		pill := ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(4), s.Padding(3, 8), s.Radius(999))
		pill.Style(s.Dynamic(func() s.Attr {
			cName := node.Get().Arg(1).DisplayString()
			if cName == "" {
				cName = "neutral"
			}
			bg, ok := resolveSemanticColor(cName, rs.isDark(), true)
			if !ok {
				bg = widgets.Subtle
			}
			return s.Background(bg)
		}))
		pill.Children(func() {
			ui.Dynamic(func() {
				n := node.Get()
				cName := n.Arg(1).DisplayString()
				if cName == "" {
					cName = "neutral"
				}
				fg, ok := resolveSemanticColor(cName, rs.isDark(), false)
				if !ok {
					fg = widgets.Ink
				}
				if ic := strings.TrimSpace(n.Arg(2).DisplayString()); ic != "" {
					renderSafeIcon(ic, 12, fg)
				}
				ui.Text(n.Arg(0).DisplayString()).Style(s.FontSize(11), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(fg), s.SingleLine(true))
			})
		})

	case "Link":
		// Link(text, url)
		n0 := node.Peek()
		dest := sanitizeHTTPURL(n0.Arg(1).DisplayString())
		labelFn := func() string {
			n := node.Get()
			if t := n.Arg(0).DisplayString(); t != "" {
				return t
			}
			return n.Arg(1).DisplayString()
		}
		lnk := ui.Link(labelFn, dest).Style(s.FontSize(13), s.TextColor(widgets.LinkInk), s.Underline(true))
		lnk.OnClick(func() {
			if u := sanitizeHTTPURL(node.Peek().Arg(1).DisplayString()); u != "" && rs.opts.OnOpenURL != nil {
				rs.opts.OnOpenURL(u)
			}
		})

	case "List", "ListBlock":
		// List(items: (string | ListItem)[], marker?: "bullet"|"number"|"none", timeline?: boolean)
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8)).Children(func() {
			ui.Dynamic(func() {
				n := node.Get()
				itemsVal := n.Arg(0)
				if itemsVal.Kind != openui.KindArray {
					return
				}
				markerMode := strings.ToLower(n.Arg(1).DisplayString())
				if markerMode == "" {
					markerMode = "bullet"
				}
				timeline, _ := n.Arg(2).AsBool()

				for i, item := range itemsVal.Arr {
					idx := i
					isLast := idx == len(itemsVal.Arr)-1
					var title, desc, customMarker string
					var subNodes []*openui.Node
					if item.Kind == openui.KindNode && item.Node != nil && item.Node.Type == "ListItem" {
						li := item.Node
						title = li.Arg(0).DisplayString()
						desc = li.Arg(1).DisplayString()
						customMarker = li.Arg(2).DisplayString()
						subNodes = li.Arg(3).AsNodes()
					} else {
						title = item.DisplayString()
					}

					markerText := customMarker
					if markerText == "" {
						switch markerMode {
						case "number":
							markerText = fmt.Sprintf("%d.", idx+1)
						case "none":
							markerText = ""
						default:
							markerText = "•"
						}
					}

					ui.Row().Key(idx).Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Stretch), s.Gap(10)).Children(func() {
						if markerText != "" || timeline {
							ui.Column().Style(s.Align(s.Center), s.NoShrink(true), s.MinWidth(18), s.Gap(2)).Children(func() {
								if customMarker != "" && isKnownIconName(customMarker) {
									ui.Box().Style(s.Margin(2, 0, 0, 0)).Children(func() {
										renderSafeIcon(customMarker, 14, widgets.Muted)
									})
								} else if markerText != "" {
									ui.Text(markerText).Style(s.FontSize(13), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(widgets.Muted))
								} else {
									ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.Margin(5, 0, 0, 0), s.Background(widgets.Accent))
								}
								if timeline && !isLast {
									ui.Box().Style(s.Width(1.5), s.Grow(1), s.MinHeight(10), s.Background(widgets.Line))
								}
							})
						}
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
							if title != "" {
								wt := s.Weight(400)
								if desc != "" || len(subNodes) > 0 {
									wt = 500
								}
								ui.Text(title).Style(s.FontSize(13), s.FontWeight(wt), s.LineHeight(1.45), s.TextColor(widgets.Ink), s.Wrap(true)).Selectable()
							}
							if desc != "" {
								ui.Text(desc).Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(widgets.Muted), s.Wrap(true)).Selectable()
							}
							if len(subNodes) > 0 {
								fixed := subNodes
								subCtx := childCtx
								subCtx.path = fmt.Sprintf("%s/li%d", lctx.path, idx)
								rs.renderSlotList(func() []*openui.Node { return fixed }, subCtx)
							}
						})
					})
				}
			})
		})

	case "Markdown":
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() {
			if rs.opts.Markdown != nil {
				ui.Dynamic(func() {
					rs.opts.Markdown(node.Get().Arg(0).DisplayString())
				})
			} else {
				markdown.View(func() string { return node.Get().Arg(0).DisplayString() }, nil)
			}
		})

	case "Quote", "Callout":
		if typ == "Callout" {
			// Callout(variant, title, description)
			box := ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(10, 12), s.Radius(10), s.Gap(10), s.Align(s.Start))
			box.Style(s.Dynamic(func() s.Attr {
				v := node.Get().Arg(0).DisplayString()
				bg, ok := resolveSemanticColor(v, rs.isDark(), true)
				if !ok {
					bg = widgets.Subtle
				}
				return s.Background(bg)
			}))
			box.Children(func() {
				ui.Dynamic(func() {
					n := node.Get()
					v := n.Arg(0).DisplayString()
					fg, ok := resolveSemanticColor(v, rs.isDark(), false)
					if !ok {
						fg = widgets.Muted
					}
					ic := "info"
					switch strings.ToLower(v) {
					case "warning", "warn", "error", "danger":
						ic = "alert-circle"
					case "success":
						ic = "check-circle"
					}
					renderSafeIcon(ic, 16, fg).Style(s.Margin(2, 0, 0, 0))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						if t := n.Arg(1).DisplayString(); t != "" {
							ui.Text(t).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(widgets.Ink), s.Wrap(true)).Selectable()
						}
						if d := n.Arg(2).DisplayString(); d != "" {
							ui.Text(d).Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(widgets.Ink), s.Wrap(true)).Selectable()
						}
					})
				})
			})
			return
		}
		// Quote(text, cite?)
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(2, 0, 2, 12), s.BorderWidth(0, 0, 0, 2), s.BorderColor(widgets.Border), s.Gap(4)).Children(func() {
			ui.Text(func() string { return node.Get().Arg(0).DisplayString() }).
				Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(widgets.Ink), s.Wrap(true)).Selectable()
			ui.Show(func() bool { return node.Get().Arg(1).DisplayString() != "" }, func() {
				ui.Text(func() string { return "— " + node.Get().Arg(1).DisplayString() }).
					Style(s.FontSize(12), s.TextColor(widgets.Muted), s.Wrap(true)).Selectable()
			})
		})

	case "Code":
		// Code(code, language?)
		copiedSig := rs.flagSignal(lctx.path+":copied", false)
		c := ui.Current()
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Background(widgets.CodeBg), s.BorderWidth(1), s.BorderColor(widgets.CodeBorder), s.Radius(10), s.Overflow(s.Clip)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(6, 10, 4, 12)).Children(func() {
				ui.Text(func() string {
					if lang := node.Get().Arg(1).DisplayString(); lang != "" {
						return lang
					}
					return "text"
				}).Style(s.FontSize(11), s.TextColor(widgets.Muted))
				ui.Spacer()
				btnSz := float32(26)
				if rs.opts.Mobile {
					btnSz = 44
				}
				cpBtn := widgets.Quiet().Style(widgets.HoverColors, s.Height(btnSz), s.Padding(0, 8), s.Gap(4)).Label(tr("Copy"))
				cpBtn.Children(func() {
					ui.Dynamic(func() {
						if copiedSig.Get() {
							widgets.Icon("check", 13, widgets.Success)
							ui.Text(tr("Copied")).Style(s.FontSize(11), s.TextColor(widgets.Success))
						} else {
							widgets.Icon("copy", 13, widgets.Muted)
							ui.Text(tr("Copy")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
						}
					})
				})
				cpBtn.OnClick(func() {
					code := node.Peek().Arg(0).DisplayString()
					if rs.opts.OnCopy != nil {
						rs.opts.OnCopy(code)
					} else {
						c.WriteClipboard(code)
					}
					copiedSig.Set(true)
					c.After(1500*time.Millisecond, func() { copiedSig.Set(false) })
				})
			})
			ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill)).Scrollbars(false).Children(func() {
				ui.Text(func() string { return strings.TrimRight(node.Get().Arg(0).DisplayString(), "\n") }).
					Style(s.Font(widgets.MonoFont), s.FontSize(12), s.LineHeight(1.5), s.TextColor(widgets.CodeInk), s.Padding(4, 12, 10, 12)).Selectable()
			})
		})

	case "Math":
		// Math(tex, inline?)
		inl, _ := node.Peek().Arg(1).AsBool()
		if inl {
			ui.Text(func() string { return node.Get().Arg(0).DisplayString() }).
				Style(s.Font(widgets.MonoFont), s.FontSize(12.5), s.Background(widgets.Subtle), s.Padding(2, 6), s.Radius(5), s.TextColor(widgets.Ink)).Selectable()
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Padding(10, 14), s.Background(widgets.Subtle), s.Radius(10), s.Justify(s.Center)).Children(func() {
			ui.Text(func() string { return node.Get().Arg(0).DisplayString() }).
				Style(s.Font(widgets.MonoFont), s.FontSize(13), s.TextColor(widgets.Ink), s.Wrap(true)).Selectable()
		})

	// --- Interactive Inputs & Actions ---
	case "Button":
		rs.renderButton(node, lctx)

	case "IconButton":
		// IconButton(icon, action?, label?, variant?: "outline"|"ghost"|"solid")
		sz := float32(32)
		rad := float32(8)
		if rs.opts.Mobile {
			sz = 44
			rad = 12
		}
		lbl := node.Peek().Arg(2).DisplayString()
		if lbl == "" {
			lbl = node.Peek().Arg(0).DisplayString()
		}
		btn := widgets.PressScale(ui.ButtonBase()).Label(lbl).Tooltip(lbl)
		btn.Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.Width(sz), s.Height(sz), s.NoShrink(true), s.Radius(rad), s.Cursor(s.CursorPointer), widgets.HoverColors)
		btn.Style(s.Dynamic(func() s.Attr {
			variant := strings.ToLower(node.Get().Arg(3).DisplayString())
			switch variant {
			case "solid":
				return s.Of(s.Background(widgets.Accent), s.Hover(s.Background(widgets.Accent.Alpha(0.88))))
			case "ghost":
				return s.Of(s.Background(s.Transparent), s.Hover(s.Background(widgets.Hover)), s.Pressed(s.Background(widgets.Pressed)))
			default: // outline
				return s.Of(s.Background(widgets.Canvas), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Hover(s.Background(widgets.Hover)), s.Pressed(s.Background(widgets.Pressed)))
			}
		}))
		btn.Children(func() {
			ui.Dynamic(func() {
				n := node.Get()
				fg := widgets.Ink
				if strings.EqualFold(n.Arg(3).DisplayString(), "solid") {
					fg = s.RGB(255, 255, 255)
				}
				renderSafeIcon(n.Arg(0).DisplayString(), 16, fg)
			})
		})
		btn.OnClick(func() {
			n := node.Peek()
			rs.runAction(n.Arg(1).Action, "", lctx)
		})

	case "Pressable":
		// Pressable(children, action?, selected?, padding?, background?, radius?)
		minH := float32(32)
		if rs.opts.Mobile {
			minH = 44
		}
		btn := widgets.PressScale(ui.ButtonBase()).Style(s.Direction(s.Vertical), s.Align(s.Stretch), s.Width(s.Fill), s.MinWidth(0), s.MinHeight(minH), s.Cursor(s.CursorPointer), widgets.HoverColors)
		btn.Style(s.Dynamic(func() s.Attr {
			n := node.Get()
			sel := n.Arg(2).Truthy()
			pad := resolveGapSteps(n.Arg(3), 8)
			rad := parseRadius(n.Arg(5), 10)
			bg := s.Transparent
			if bgStr := n.Arg(4).DisplayString(); bgStr != "" {
				if c, ok := resolveSemanticColor(bgStr, rs.isDark(), true); ok {
					bg = c
				}
			}
			if sel {
				return s.Of(
					s.Padding(pad), s.Radius(rad),
					s.Background(widgets.Accent.Alpha(0.11)),
					s.BorderWidth(1), s.BorderColor(widgets.Accent),
				)
			}
			return s.Of(
				s.Padding(pad), s.Radius(rad),
				s.Background(bg),
				s.BorderWidth(1), s.BorderColor(s.Transparent),
				s.Hover(s.Background(widgets.Hover)),
				s.Pressed(s.Background(widgets.Pressed)),
			)
		}))
		btn.Children(func() {
			rs.renderSlotList(func() []*openui.Node { return node.Get().Arg(0).AsNodes() }, childCtx)
		})
		btn.OnClick(func() {
			rs.runAction(node.Peek().Arg(1).Action, "", lctx)
		})

	case "Input":
		// Input(value: $binding<string|number>, label?, type?: "text"|"number", placeholder?, rules?)
		n0 := node.Peek()
		binding := n0.Binding(0)
		label := n0.Arg(1).DisplayString()
		isNum := strings.EqualFold(n0.Arg(2).DisplayString(), "number")
		placeholder := n0.Arg(3).DisplayString()
		if lctx.form != nil && binding != "" {
			lctx.form.register(binding, label, n0.Arg(4))
		}
		var sig *ui.Signal[string]
		if binding != "" {
			sig = rs.strSignal(binding)
		} else {
			sig = ui.NewSignal(n0.Arg(0).DisplayString())
		}

		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
			var inp *ui.TextInputElement
			ui.Show(func() bool { return node.Get().Arg(1).DisplayString() != "" }, func() {
				ui.Text(func() string { return node.Get().Arg(1).DisplayString() }).
					Style(s.FontSize(12), s.FontWeight(500), s.TextColor(widgets.Ink), s.Cursor(s.CursorPointer)).
					OnClick(func() {
						if inp != nil {
							inp.Focus()
						}
					})
			})
			inp = ui.TextInput(sig).Placeholder(placeholder)
			if label != "" {
				inp.Label(label)
			}
			if rs.opts.Mobile {
				inp.Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(10, 12), s.FontSize(15), s.Radius(10))
			} else {
				inp.Style(s.Width(s.Fill), s.Radius(8))
			}
			if isNum {
				inp.Style(s.FontFeatures("tnum"))
			}
			inp.OnChange(func() {
				if rs.syncing || binding == "" {
					return
				}
				raw := sig.Peek()
				if rs.formErrors[binding] != nil {
					rs.formErrors[binding].Set("")
				}
				if isNum {
					trimmed := strings.TrimSpace(raw)
					if trimmed == "" {
						rs.rt.Set(binding, openui.Null())
					} else if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
						rs.rt.Set(binding, openui.Number(f))
					}
					return
				}
				rs.rt.Set(binding, openui.String(raw))
			})
			rs.renderFieldError(binding)
		})

	case "TextArea":
		// TextArea(value: $binding<string>, label?, placeholder?, rows?: number, rules?)
		n0 := node.Peek()
		binding := n0.Binding(0)
		label := n0.Arg(1).DisplayString()
		placeholder := n0.Arg(2).DisplayString()
		rows := 3
		if r, ok := n0.Arg(3).AsInt(); ok && r >= 2 && r <= 20 {
			rows = r
		}
		if lctx.form != nil && binding != "" {
			lctx.form.register(binding, label, n0.Arg(4))
		}
		var sig *ui.Signal[string]
		if binding != "" {
			sig = rs.strSignal(binding)
		} else {
			sig = ui.NewSignal(n0.Arg(0).DisplayString())
		}
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
			var ta *ui.TextAreaElement
			ui.Show(func() bool { return node.Get().Arg(1).DisplayString() != "" }, func() {
				ui.Text(func() string { return node.Get().Arg(1).DisplayString() }).
					Style(s.FontSize(12), s.FontWeight(500), s.TextColor(widgets.Ink), s.Cursor(s.CursorPointer)).
					OnClick(func() {
						if ta != nil {
							ta.Focus()
						}
					})
			})
			ta = ui.TextArea(sig).Placeholder(placeholder).Lines(rows, max(rows, 8))
			if label != "" {
				ta.Label(label)
			}
			ta.Style(s.Width(s.Fill), s.Radius(10))
			ta.OnChange(func() {
				if rs.syncing || binding == "" {
					return
				}
				if rs.formErrors[binding] != nil {
					rs.formErrors[binding].Set("")
				}
				rs.rt.Set(binding, openui.String(sig.Peek()))
			})
			rs.renderFieldError(binding)
		})

	case "Select":
		// Select(value: $binding<string>, options: (string | {value, label})[], label?, placeholder?, rules?)
		n0 := node.Peek()
		binding := n0.Binding(0)
		label := n0.Arg(2).DisplayString()
		if lctx.form != nil && binding != "" {
			lctx.form.register(binding, label, n0.Arg(4))
		}
		opts := parseChoiceItems(n0.Arg(1))
		if len(opts) == 0 {
			return
		}
		values := make([]string, len(opts))
		labelMap := make(map[string]string, len(opts))
		for i, o := range opts {
			values[i] = o.value
			labelMap[o.value] = o.label
		}
		var sig *ui.Signal[string]
		if binding != "" {
			sig = rs.strSignalChoice(binding, values)
		} else {
			cur := n0.Arg(0).DisplayString()
			if !slices.Contains(values, cur) {
				cur = values[0]
			}
			sig = ui.NewSignal(cur)
		}
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
			if label != "" {
				ui.Text(label).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(widgets.Ink))
			}
			sel := ui.SelectNamed(sig, values, func(v string) string {
				if l, ok := labelMap[v]; ok {
					return l
				}
				return v
			})
			if label != "" {
				sel.Label(label)
			}
			if rs.opts.Mobile {
				sel.Style(s.Width(s.Fill), s.MinHeight(44))
			} else {
				sel.Style(s.Width(s.Fill))
			}
			sel.OnChange(func() {
				if rs.syncing || binding == "" {
					return
				}
				playSelectionHaptic(rs.opts.Mobile)
				if rs.formErrors[binding] != nil {
					rs.formErrors[binding].Set("")
				}
				rs.rt.Set(binding, openui.String(sig.Peek()))
			})
			rs.renderFieldError(binding)
		})

	case "SegmentedControl":
		// SegmentedControl(value: $binding<string>, options: (string | {value, label})[], block?: boolean, onChange?: Action, label?: string)
		if b0 := node.Peek().Binding(0); lctx.form != nil && b0 != "" {
			lctx.form.register(b0, "", openui.Null())
		}
		ui.Dynamic(func() {
			n := node.Get()
			binding := n.Binding(0)
			opts := parseChoiceItems(n.Arg(1))
			if len(opts) == 0 {
				return
			}
			block, _ := n.Arg(2).AsBool()
			onChangeAct := n.Arg(3)
			groupLabel := n.Arg(4).DisplayString()
			curVal := n.Arg(0).DisplayString()
			if binding != "" {
				curVal = rs.rt.Get(binding).DisplayString()
			}
			row := ui.Row().Style(s.Padding(3), s.Gap(2), s.Radius(10), s.Background(widgets.SegmentedTrack), s.Align(s.Stretch)).Role(ui.RoleRadioGroup)
			if groupLabel != "" {
				row.Label(groupLabel)
			}
			if block || rs.opts.Mobile {
				row.Style(s.Width(s.Fill))
			} else {
				row.Style(s.AlignSelf(s.Start))
			}
			minH := float32(28)
			if rs.opts.Mobile {
				minH = 38
			}
			row.Children(func() {
				for i, opt := range opts {
					item := opt
					active := item.value == curVal || (curVal == "" && i == 0)
					b := ui.ButtonBase().Key(item.value).
						Style(s.MinHeight(minH), s.Padding(5, 12), s.Radius(8), s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), widgets.HoverColors).
						Role(ui.RoleRadio).Checked(active).Label(item.label)
					if block || rs.opts.Mobile {
						b.Style(s.Grow(1), s.Basis(0), s.MinWidth(0))
					}
					wt := s.Weight(500)
					if active {
						wt = 600
						b.Style(s.Background(widgets.SegmentedThumb), s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.12)}))
					}
					b.Children(func() {
						ui.Text(item.label).Style(s.FontSize(12.5), s.FontWeight(wt), s.TextColor(widgets.Ink), s.SingleLine(true), s.Ellipsis("…"))
					})
					b.OnClick(func() {
						prev := curVal
						if binding != "" {
							prev = rs.rt.Get(binding).DisplayString()
						}
						if prev == item.value {
							return
						}
						playSelectionHaptic(rs.opts.Mobile)
						if binding != "" {
							rs.rt.Set(binding, openui.String(item.value))
						}
						if onChangeAct.Kind == openui.KindAction && onChangeAct.Action != nil {
							rs.runAction(onChangeAct.Action, "", lctx)
						}
					})
				}
			})
		})

	case "Slider":
		// Slider(value: $binding<number>, min: number, max: number, step?: number, label?: string, unit?: string, marks?: {value, label}[])
		n0 := node.Peek()
		binding := n0.Binding(0)
		if lctx.form != nil && binding != "" {
			lctx.form.register(binding, n0.Arg(4).DisplayString(), openui.Null())
		}
		lo, lok := n0.Arg(1).AsFloat()
		if !lok {
			lo = 0
		}
		hi, hok := n0.Arg(2).AsFloat()
		if !hok || hi <= lo {
			hi = lo + 100
		}
		step, _ := n0.Arg(3).AsFloat()
		initVal, vok := n0.Arg(0).AsFloat()
		if !vok {
			initVal = lo
		}
		var sig *ui.Signal[float64]
		if binding != "" {
			sig = rs.numSignal(binding, initVal)
		} else {
			sig = ui.NewSignal(initVal)
		}

		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return node.Get().Arg(4).DisplayString() }).
					Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(widgets.Ink), s.Grow(1), s.MinWidth(0))
				ui.Text(func() string {
					v := sig.Get()
					unit := node.Get().Arg(5).DisplayString()
					valStr := openui.FormatPlainNumber(math.Round(v*1000) / 1000)
					if unit == "$" || unit == "¥" || unit == "€" || unit == "£" {
						return unit + valStr
					}
					if unit != "" {
						if unit == "%" || unit == "°" || strings.HasPrefix(unit, "/") {
							return valStr + unit
						}
						return valStr + " " + unit
					}
					return valStr
				}).Style(s.FontSize(12.5), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(widgets.Ink))
			})

			var sl ui.Element
			if step > 0 && (hi-lo)/step <= 200 {
				sl = ui.StepSlider(sig, lo, hi, step)
			} else {
				sl = ui.Slider(sig, lo, hi)
			}
			if lbl := n0.Arg(4).DisplayString(); lbl != "" {
				sl.Label(lbl)
			}
			sl.Style(s.Width(s.Fill)).OnChange(func() {
				if rs.syncing || binding == "" {
					return
				}
				v := sig.Peek()
				if step > 0 {
					v = lo + math.Round((v-lo)/step)*step
					v = math.Max(lo, math.Min(hi, math.Round(v*1e6)/1e6))
				}
				rs.rt.Set(binding, openui.Number(v))
			})

			if n0.Arg(6).Kind == openui.KindArray && len(n0.Arg(6).Arr) > 0 {
				marks := n0.Arg(6).Arr
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween)).Children(func() {
					for i, m := range marks {
						lbl := m.DisplayString()
						if m.Kind == openui.KindObject {
							if lv, ok := m.Obj.Get("label"); ok {
								lbl = lv.DisplayString()
							}
						}
						ui.Text(lbl).Key(i).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(widgets.Muted))
					}
				})
			}
		})

	case "Checkbox":
		// Checkbox(checked: $binding<boolean>, label: string, lineThrough?: boolean, rules?)
		n0 := node.Peek()
		binding := n0.Binding(0)
		if lctx.form != nil && binding != "" {
			lctx.form.register(binding, n0.Arg(1).DisplayString(), n0.Arg(3))
		}
		var sig *ui.Signal[bool]
		if binding != "" {
			sig = rs.boolSignal(binding)
		} else {
			sig = ui.NewSignal(n0.Arg(0).Truthy())
		}
		minH := float32(28)
		if rs.opts.Mobile {
			minH = 44
		}
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(2)).Children(func() {
			row := ui.Row().Style(s.Width(s.Fill), s.MinHeight(minH), s.Align(s.Center), s.Gap(8), s.Cursor(s.CursorPointer))
			row.Children(func() {
				cb := ui.CheckboxBase(sig).Label(n0.Arg(1).DisplayString())
				cb.OnChange(func() {
					if rs.syncing || binding == "" {
						return
					}
					playSelectionHaptic(rs.opts.Mobile)
					if rs.formErrors[binding] != nil {
						rs.formErrors[binding].Set("")
					}
					rs.rt.Set(binding, openui.Bool(sig.Peek()))
				})
				txt := ui.Text(func() string { return node.Get().Arg(1).DisplayString() }).
					Style(s.FontSize(13), s.Grow(1), s.MinWidth(0), s.Wrap(true), s.Dynamic(func() s.Attr {
						strike := sig.Get() && node.Get().Arg(2).Truthy()
						col := widgets.Ink
						if strike {
							col = widgets.Muted
						}
						return s.Of(s.Strikethrough(strike), s.TextColor(col))
					}))
				txt.OnClick(func() {
					next := !sig.Peek()
					sig.Set(next)
					if binding != "" {
						playSelectionHaptic(rs.opts.Mobile)
						if rs.formErrors[binding] != nil {
							rs.formErrors[binding].Set("")
						}
						rs.rt.Set(binding, openui.Bool(next))
					}
				})
			})
			rs.renderFieldError(binding)
		})

	case "RadioGroup":
		// RadioGroup(value: $binding<string>, options: (string|{value,label,description?})[], label?, variant?: "list"|"pills"|"cards", rules?)
		n0 := node.Peek()
		binding := n0.Binding(0)
		if lctx.form != nil && binding != "" {
			lctx.form.register(binding, n0.Arg(2).DisplayString(), n0.Arg(4))
		}
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(func() {
			ui.Show(func() bool { return node.Get().Arg(2).DisplayString() != "" }, func() {
				ui.Text(func() string { return node.Get().Arg(2).DisplayString() }).
					Style(s.FontSize(12), s.FontWeight(500), s.TextColor(widgets.Ink))
			})
			ui.Dynamic(func() {
				n := node.Get()
				opts := parseChoiceItems(n.Arg(1))
				variant := strings.ToLower(n.Arg(3).DisplayString())
				curVal := n.Arg(0).DisplayString()
				if binding != "" {
					curVal = rs.rt.Get(binding).DisplayString()
				}
				choose := func(val string) {
					if binding != "" {
						playSelectionHaptic(rs.opts.Mobile)
						if rs.formErrors[binding] != nil {
							rs.formErrors[binding].Set("")
						}
						rs.rt.Set(binding, openui.String(val))
					}
				}
				minH := float32(32)
				if rs.opts.Mobile {
					minH = 44
				}

				switch variant {
				case "pills":
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Role(ui.RoleRadioGroup).Children(func() {
						for _, opt := range opts {
							item := opt
							active := item.value == curVal
							b := widgets.PressScale(ui.ButtonBase()).Key(item.value).
								Role(ui.RoleRadio).Checked(active).Label(item.label).
								Style(s.Direction(s.Horizontal), s.Align(s.Center), s.MinHeight(minH), s.Padding(6, 14), s.Radius(999), s.Cursor(s.CursorPointer), widgets.HoverColors)
							if active {
								b.Style(s.Background(widgets.Accent), s.TextColor(s.RGB(255, 255, 255)))
							} else {
								b.Style(s.Background(widgets.Subtle), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Hover(s.Background(widgets.Hover)))
							}
							b.Children(func() {
								col := widgets.Ink
								if active {
									col = s.RGB(255, 255, 255)
								}
								ui.Text(item.label).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(col))
							})
							b.OnClick(func() { choose(item.value) })
						}
					})

				case "cards":
					ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Role(ui.RoleRadioGroup).Children(func() {
						for _, opt := range opts {
							item := opt
							active := item.value == curVal
							b := widgets.PressScale(ui.ButtonBase()).Key(item.value).
								Role(ui.RoleRadio).Checked(active).Label(item.label).
								Style(s.Direction(s.Vertical), s.Align(s.Start), s.Width(s.Fill), s.MinHeight(minH), s.Padding(10, 12), s.Radius(10), s.Gap(3), s.Cursor(s.CursorPointer), widgets.HoverColors)
							if active {
								b.Style(s.Background(widgets.Accent.Alpha(0.11)), s.BorderWidth(1), s.BorderColor(widgets.Accent))
							} else {
								b.Style(s.Background(widgets.Subtle), s.BorderWidth(1), s.BorderColor(s.Transparent), s.Hover(s.Background(widgets.Hover)))
							}
							b.Children(func() {
								ui.Text(item.label).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(widgets.Ink))
								if item.desc != "" {
									ui.Text(item.desc).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.Wrap(true))
								}
							})
							b.OnClick(func() { choose(item.value) })
						}
					})

				default: // list
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Role(ui.RoleRadioGroup).Children(func() {
						for _, opt := range opts {
							item := opt
							active := item.value == curVal
							b := ui.ButtonBase().Key(item.value).
								Role(ui.RoleRadio).Checked(active).Label(item.label).
								Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill), s.MinHeight(minH), s.Padding(4, 6), s.Radius(8), s.Gap(8), s.Cursor(s.CursorPointer), widgets.HoverColors, s.Hover(s.Background(widgets.Hover)))
							b.Children(func() {
								ic := "circle"
								col := widgets.Muted
								if active {
									ic = "check-circle"
									col = widgets.Accent
								}
								renderSafeIcon(ic, 16, col)
								ui.Text(item.label).Style(s.FontSize(13), s.TextColor(widgets.Ink), s.Grow(1), s.MinWidth(0), s.Wrap(true))
							})
							b.OnClick(func() { choose(item.value) })
						}
					})
				}
			})
			rs.renderFieldError(binding)
		})

	case "DatePicker":
		// DatePicker(value: $binding<string>, label?, min?, max?, rules?)
		n0 := node.Peek()
		binding := n0.Binding(0)
		label := n0.Arg(1).DisplayString()
		if lctx.form != nil && binding != "" {
			lctx.form.register(binding, label, n0.Arg(4))
		}
		var sig *ui.Signal[string]
		if binding != "" {
			sig = rs.strSignal(binding)
		} else {
			sig = ui.NewSignal(n0.Arg(0).DisplayString())
		}
		stepDay := func(delta int) {
			cur := strings.TrimSpace(sig.Peek())
			tm, err := time.Parse("2006-01-02", cur)
			if err != nil {
				tm = time.Now()
			} else {
				tm = tm.AddDate(0, 0, delta)
			}
			next := tm.Format("2006-01-02")
			if minD := n0.Arg(2).DisplayString(); len(minD) == 10 && next < minD {
				next = minD
			}
			if maxD := n0.Arg(3).DisplayString(); len(maxD) == 10 && next > maxD {
				next = maxD
			}
			sig.Set(next)
			if binding != "" {
				playSelectionHaptic(rs.opts.Mobile)
				rs.rt.Set(binding, openui.String(next))
			}
		}
		btnSz := float32(32)
		if rs.opts.Mobile {
			btnSz = 44
		}
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
			if label != "" {
				ui.Text(label).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(widgets.Ink))
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				inp := ui.TextInput(sig).Placeholder("YYYY-MM-DD").Style(s.Grow(1), s.FontFeatures("tnum"))
				if rs.opts.Mobile {
					inp.Style(s.MinHeight(44))
				}
				inp.OnChange(func() {
					if !rs.syncing && binding != "" {
						rs.rt.Set(binding, openui.String(sig.Peek()))
					}
				})
				prev := widgets.Quiet().Style(widgets.HoverColors, s.Width(btnSz), s.Height(btnSz), s.Justify(s.Center), s.Padding(0)).Label("-1d")
				prev.Children(func() { widgets.Icon("chevron-left", 15, widgets.Muted) })
				prev.OnClick(func() { stepDay(-1) })

				next := widgets.Quiet().Style(widgets.HoverColors, s.Width(btnSz), s.Height(btnSz), s.Justify(s.Center), s.Padding(0)).Label("+1d")
				next.Children(func() { widgets.Icon("chevron-right", 15, widgets.Muted) })
				next.OnClick(func() { stepDay(1) })
			})
			rs.renderFieldError(binding)
		})

	case "Timer":
		// Timer(seconds: $binding<number>, label?)
		n0 := node.Peek()
		binding := n0.Binding(0)
		initialSec := 60.0
		if f, ok := n0.Arg(0).AsFloat(); ok && f >= 0 {
			initialSec = f
		}
		var secSig *ui.Signal[float64]
		if binding != "" {
			secSig = rs.numSignal(binding, initialSec)
		} else {
			secSig = ui.NewSignal(initialSec)
		}
		runningSig := rs.flagSignal(lctx.path+":timer", false)
		c := ui.Current()

		// Bounded 1 Hz ticker ONLY while running (zero idle frame redraws).
		ui.Watch(runningSig.Get, func(running, _ bool) {
			if !running {
				return
			}
			var tick func()
			var cancel func()
			tick = func() {
				if !runningSig.Peek() {
					return
				}
				rem := math.Max(0, secSig.Peek()-1)
				secSig.Set(rem)
				if binding != "" {
					rs.rt.Set(binding, openui.Number(rem))
				}
				if rem <= 0 {
					runningSig.Set(false)
					return
				}
				cancel = c.After(time.Second, tick)
			}
			cancel = c.After(time.Second, tick)
			ui.OnCleanup(func() {
				if cancel != nil {
					cancel()
				}
			})
		})

		btnSz := float32(32)
		if rs.opts.Mobile {
			btnSz = 44
		}
		ui.Row().Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(10), s.Background(widgets.Subtle), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Show(func() bool { return node.Get().Arg(1).DisplayString() != "" }, func() {
					ui.Text(func() string { return node.Get().Arg(1).DisplayString() }).
						Style(s.FontSize(11.5), s.TextColor(widgets.Muted))
				})
				ui.Text(func() string {
					sec := int64(math.Max(0, math.Round(secSig.Get())))
					h, m, sRem := sec/3600, (sec%3600)/60, sec%60
					if h > 0 {
						return fmt.Sprintf("%d:%02d:%02d", h, m, sRem)
					}
					return fmt.Sprintf("%02d:%02d", m, sRem)
				}).Style(s.FontSize(22), s.FontWeight(700), s.FontFeatures("tnum"), s.TextColor(widgets.Ink))
			})
			toggleBtn := widgets.PressScale(widgets.Quiet()).Style(widgets.HoverColors, s.Width(btnSz), s.Height(btnSz), s.Justify(s.Center), s.Padding(0), s.Background(widgets.Accent.Alpha(0.14)), s.Radius(btnSz/2))
			toggleBtn.Children(func() {
				ui.Dynamic(func() {
					ic := "player-play"
					if runningSig.Get() {
						ic = "player-pause"
					}
					widgets.Icon(ic, 15, widgets.Accent)
				})
			})
			toggleBtn.OnClick(func() {
				if !runningSig.Peek() && secSig.Peek() <= 0 {
					secSig.Set(initialSec)
					if binding != "" {
						rs.rt.Set(binding, openui.Number(initialSec))
					}
				}
				runningSig.Set(!runningSig.Peek())
			})

			rstBtn := widgets.Quiet().Style(widgets.HoverColors, s.Width(btnSz), s.Height(btnSz), s.Justify(s.Center), s.Padding(0), s.Radius(btnSz/2))
			rstBtn.Children(func() { widgets.Icon("refresh", 15, widgets.Muted) })
			rstBtn.OnClick(func() {
				runningSig.Set(false)
				secSig.Set(initialSec)
				if binding != "" {
					rs.rt.Set(binding, openui.Number(initialSec))
				}
			})
		})

	case "Form":
		// Form(children) or Form(name, children)
		fCtx := childCtx
		fCtx.form = &formScope{}
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(12)).Role(ui.RoleGroup).Children(func() {
			rs.renderSlotList(func() []*openui.Node {
				n := node.Get()
				if n.Arg(0).Kind == openui.KindString {
					return n.Arg(1).AsNodes()
				}
				return n.Arg(0).AsNodes()
			}, fCtx)
		})

	// --- Data, Media & Visuals ---
	case "Table":
		rs.renderTable(node, childCtx)

	case "Chart", "BarChart", "LineChart", "AreaChart", "PieChart", "HorizontalBarChart":
		// Bridge storeAdapter to ui.Store via single-element ForStore so charts_svg stays cleanly typed.
		ui.ForStore(func() []*openui.Node {
			if n := node.Get(); n != nil {
				return []*openui.Node{n}
			}
			return nil
		}, func(n *openui.Node) string { return n.Type }, func(st *ui.Store[*openui.Node]) {
			rs.renderChart(st)
		})

	case "Svg":
		ui.ForStore(func() []*openui.Node {
			if n := node.Get(); n != nil {
				return []*openui.Node{n}
			}
			return nil
		}, func(n *openui.Node) string { return n.Type }, func(st *ui.Store[*openui.Node]) {
			rs.renderSvg(st)
		})

	case "Icon":
		// Icon(name, size?: "sm"|"md"|"lg"|"xl", color?)
		ui.Dynamic(func() {
			n := node.Get()
			sz := float32(16)
			switch strings.ToLower(n.Arg(1).DisplayString()) {
			case "sm":
				sz = 14
			case "md", "":
				sz = 16
			case "lg":
				sz = 20
			case "xl":
				sz = 24
			}
			col := widgets.Ink
			if c, ok := resolveSemanticColor(n.Arg(2).DisplayString(), rs.isDark(), false); ok {
				col = c
			}
			renderSafeIcon(n.Arg(0).DisplayString(), sz, col)
		})

	case "Image", "Photo", "SearchImage":
		rs.renderImageNode(typ, node)

	case "Flashcard":
		// Flashcard(front, back, hint?)
		flipped := rs.flagSignal(lctx.path+":flip", false)
		card := widgets.PressScale(ui.ButtonBase()).
			Style(s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.SpaceBetween), s.Width(s.Fill), s.MinHeight(120), s.Padding(14, 16), s.Radius(12), s.Background(widgets.Subtle), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Gap(10), s.Cursor(s.CursorPointer), widgets.HoverColors)
		card.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					if flipped.Get() {
						return "BACK"
					}
					return "FRONT"
				}).Style(s.FontSize(10), s.FontWeight(600), s.TextColor(widgets.Accent))
				ui.Spacer()
				widgets.Icon("refresh", 13, widgets.Muted)
			})
			ui.Dynamic(func() {
				n := node.Get()
				idx := 0
				if flipped.Get() {
					idx = 1
				}
				if sub := n.Arg(idx).AsNodes(); len(sub) > 0 {
					fixed := sub
					fCtx := childCtx
					fCtx.cardDepth = 1
					rs.renderSlotList(func() []*openui.Node { return fixed }, fCtx)
				} else {
					ui.Text(n.Arg(idx).DisplayString()).Style(s.FontSize(14), s.FontWeight(500), s.LineHeight(1.45), s.TextColor(widgets.Ink), s.Wrap(true))
				}
			})
			ui.Show(func() bool { return !flipped.Get() && node.Get().Arg(2).DisplayString() != "" }, func() {
				ui.Text(func() string { return node.Get().Arg(2).DisplayString() }).
					Style(s.FontSize(11.5), s.TextColor(widgets.Muted), s.Wrap(true))
			})
		})
		card.OnClick(func() {
			playSelectionHaptic(rs.opts.Mobile)
			flipped.Set(!flipped.Peek())
		})

	case "Celebration":
		// Celebration(when: boolean) — restrained native milestone banner (no infinite redraws).
		ui.Show(func() bool { return node.Get().Arg(0).Truthy() }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Padding(8, 12), s.Radius(10), s.Background(widgets.AddedBg), s.Align(s.Center), s.Gap(8), widgets.Reveal).Children(func() {
				renderSafeIcon("check-circle", 16, widgets.Success)
				ui.Text(tr("Done")).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(widgets.Success))
			})
		})

	default:
		// Unknown component graceful fallback: render any child nodes or string first argument cleanly.
		ui.Dynamic(func() {
			n := node.Get()
			if n == nil {
				return
			}
			if sub := n.Arg(0).AsNodes(); len(sub) > 0 {
				fixed := sub
				rs.renderSlotList(func() []*openui.Node { return fixed }, childCtx)
			} else if txt := n.Arg(0).DisplayString(); txt != "" {
				ui.Text(txt).Style(s.FontSize(13), s.TextColor(widgets.Ink), s.Wrap(true)).Selectable()
			}
		})
	}
}

func (rs *renderSession) renderFieldError(binding string) {
	if binding == "" {
		return
	}
	errSig := rs.errSignal(binding)
	ui.Show(func() bool {
		return errSig.Get() != ""
	}, func() {
		ui.Text(errSig.Get).
			Style(s.FontSize(11.5), s.TextColor(widgets.Danger), s.Wrap(true))
	})
}

func (rs *renderSession) renderButton(node *storeAdapter, lctx layoutCtx) {
	// Button(label, action?, variant?: "solid"|"outline"|"soft"|"ghost"|"primary"|"secondary"|"tertiary",
	//        color?: "primary"|"danger"|"success"|"destructive"|"normal", size?: "sm"|"md"|"lg", icon?, disabled?, block?)
	btn := widgets.PressScale(ui.ButtonBase()).
		Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.Gap(6), s.Cursor(s.CursorPointer), widgets.HoverColors)

	btn.Label(func() string { return node.Get().Arg(0).DisplayString() })
	btn.Disabled(func() bool { return node.Get().Arg(6).Truthy() })

	btn.Style(s.Dynamic(func() s.Attr {
		n := node.Get()
		variant := strings.ToLower(strings.TrimSpace(n.Arg(2).DisplayString()))
		switch variant {
		case "", "primary":
			variant = "solid"
		case "secondary":
			variant = "outline"
		case "tertiary":
			variant = "ghost"
		}
		colorKind := strings.ToLower(strings.TrimSpace(n.Arg(3).DisplayString()))
		sizeKind := strings.ToLower(strings.TrimSpace(n.Arg(4).DisplayString()))
		disabled := n.Arg(6).Truthy()
		block := n.Arg(7).Truthy()

		h := float32(32)
		px := float32(13)
		rad := float32(8)
		switch sizeKind {
		case "sm", "small", "extra-small":
			h, px, rad = 28, 10, 7
		case "lg", "large":
			h, px, rad = 38, 16, 10
		}
		if rs.opts.Mobile {
			h = max(44, h+8)
			rad = 12
		}

		var base s.Color
		switch colorKind {
		case "danger", "destructive":
			base = widgets.Danger
		case "success":
			base = widgets.Success
		default:
			base = widgets.Accent
		}

		var attrs []s.Attr
		attrs = append(attrs, s.MinHeight(h), s.Padding(0, px), s.Radius(rad))
		if block {
			attrs = append(attrs, s.Width(s.Fill))
		} else {
			attrs = append(attrs, s.AlignSelf(s.Start))
		}

		if disabled {
			attrs = append(attrs, s.Opacity(0.45), s.Cursor(s.CursorDefault))
		}

		switch variant {
		case "solid":
			attrs = append(attrs,
				s.Background(base),
				s.Hover(s.Background(base.Alpha(0.88))),
				s.Pressed(s.Background(base.Alpha(0.78))),
			)
		case "soft":
			attrs = append(attrs,
				s.Background(base.Alpha(0.12)),
				s.Hover(s.Background(base.Alpha(0.18))),
				s.Pressed(s.Background(base.Alpha(0.24))),
			)
		case "ghost":
			attrs = append(attrs,
				s.Background(s.Transparent),
				s.Hover(s.Background(widgets.Hover)),
				s.Pressed(s.Background(widgets.Pressed)),
			)
		default: // outline
			attrs = append(attrs,
				s.Background(widgets.Canvas),
				s.BorderWidth(1),
				s.BorderColor(widgets.Border),
				s.Hover(s.Background(widgets.Hover)),
				s.Pressed(s.Background(widgets.Pressed)),
			)
		}
		return s.Of(attrs...)
	}))

	btn.Children(func() {
		ui.Dynamic(func() {
			n := node.Get()
			variant := strings.ToLower(strings.TrimSpace(n.Arg(2).DisplayString()))
			if variant == "" || variant == "primary" {
				variant = "solid"
			}
			colorKind := strings.ToLower(strings.TrimSpace(n.Arg(3).DisplayString()))
			fg := widgets.Ink
			if variant == "solid" {
				fg = s.RGB(255, 255, 255)
			} else if variant == "soft" || colorKind == "danger" || colorKind == "destructive" || colorKind == "success" {
				switch colorKind {
				case "danger", "destructive":
					fg = widgets.Danger
				case "success":
					fg = widgets.Success
				default:
					if variant == "soft" {
						fg = widgets.Accent
					}
				}
			}
			if ic := strings.TrimSpace(n.Arg(5).DisplayString()); ic != "" {
				renderSafeIcon(ic, 15, fg)
			}
			ui.Text(n.Arg(0).DisplayString()).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(fg), s.SingleLine(true), s.Ellipsis("…"))
		})
	})

	btn.OnClick(func() {
		n := node.Peek()
		if n.Arg(6).Truthy() {
			return
		}
		rs.runAction(n.Arg(1).Action, n.Arg(0).DisplayString(), lctx)
	})
}

func (rs *renderSession) renderTextNode(typ string, node *storeAdapter, lctx layoutCtx) {
	// TextContent(text, variant?: "small"|"small-heavy"|"large"|"large-heavy")
	// Text(text: string | Node[], size?: "xs"|"sm"|"md"|"lg", color?, weight?: "normal"|"medium"|"semibold", italic?, lineThrough?, tabularNums?, maxLines?)
	ui.Dynamic(func() {
		n := node.Get()
		first := n.Arg(0)

		sz := float32(13.5)
		wt := s.Weight(400)
		col := widgets.Ink
		ital := false
		strike := false
		tnum := false
		maxL := 0

		if typ == "TextContent" {
			switch strings.ToLower(n.Arg(1).DisplayString()) {
			case "small":
				sz, col = 12, widgets.Muted
			case "small-heavy":
				sz, wt = 12, 600
			case "large":
				sz = 16
			case "large-heavy":
				sz, wt, tnum = 20, 700, true
			}
		} else {
			switch strings.ToLower(n.Arg(1).DisplayString()) {
			case "xs":
				sz = 11.5
			case "sm":
				sz = 12.5
			case "md", "":
				sz = 13.5
			case "lg":
				sz = 15.5
			}
			if c, ok := resolveSemanticColor(n.Arg(2).DisplayString(), rs.isDark(), false); ok {
				col = c
			}
			switch strings.ToLower(n.Arg(3).DisplayString()) {
			case "medium":
				wt = 500
			case "semibold", "bold":
				wt = 600
			}
			ital = n.Arg(4).Truthy()
			strike = n.Arg(5).Truthy()
			tnum = n.Arg(6).Truthy()
			if ml, ok := n.Arg(7).AsInt(); ok && ml > 0 {
				maxL = ml
			}
		}

		// Mixed list of strings and inline components: [Icon("clock", "sm"), " 25 min · ", Badge("Easy")]
		if first.Kind == openui.KindArray {
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Wrap(true), s.Align(s.Center), s.Gap(4)).Children(func() {
				for i, part := range first.Arr {
					idx := i
					if part.Kind == openui.KindNode && part.Node != nil {
						sub := part.Node
						fixed := []*openui.Node{sub}
						pCtx := lctx
						pCtx.path = fmt.Sprintf("%s/in%d", lctx.path, idx)
						rs.renderSlotList(func() []*openui.Node { return fixed }, pCtx)
					} else if txt := part.DisplayString(); txt != "" {
						rs.renderInlineMarkdownText(txt, sz, wt, col, ital, strike, tnum, maxL)
					}
				}
			})
			return
		}

		rs.renderInlineMarkdownText(first.DisplayString(), sz, wt, col, ital, strike, tnum, maxL)
	})
}

func (rs *renderSession) renderInlineMarkdownText(raw string, sz float32, wt s.Weight, col s.Color, ital, strike, tnum bool, maxL int) {
	if raw == "" {
		return
	}
	// Fast path when no inline markdown markers exist.
	if !strings.ContainsAny(raw, "*_`[") {
		attrs := []s.Attr{s.FontSize(sz), s.FontWeight(wt), s.TextColor(col), s.Italic(ital), s.Strikethrough(strike), widgets.ProseBody(1.58), s.MinWidth(0), s.Wrap(true)}
		if tnum {
			attrs = append(attrs, s.FontFeatures("tnum"))
		}
		if maxL > 0 {
			attrs = append(attrs, s.MaxLines(maxL), s.Ellipsis("…"))
		}
		ui.Text(raw).Style(attrs...).Selectable()
		return
	}

	parsed := richtext.ParseMarkdown(raw)
	runs := parsed.Runs(0, parsed.Len())
	ui.Column().Style(s.MinWidth(0)).Selectable().Children(func() {
		rt := ui.RichText(func() {
			for i, run := range runs {
				if run.Text == "" {
					continue
				}
				a := run.Attributes
				rWt := wt
				if a.Weight > int(rWt) {
					rWt = s.Weight(a.Weight)
				}
				attrs := []s.Attr{
					s.FontSize(sz),
					s.FontWeight(rWt),
					s.TextColor(col),
					s.Italic(ital || a.Italic),
					s.Underline(a.Underline),
					s.Strikethrough(strike || a.Strikethrough),
				}
				if tnum {
					attrs = append(attrs, s.FontFeatures("tnum"))
				}
				if a.Code {
					attrs = append(attrs, s.Font(widgets.MonoFont), s.FontSize(sz*0.85), s.Background(widgets.Subtle), s.Radius(4), s.PaddingX(3))
				}
				if dest := sanitizeHTTPURL(a.Link); dest != "" {
					lnk := ui.Link(run.Text, dest).Key(i).Style(s.Of(attrs...), s.TextColor(widgets.LinkInk), s.Underline(true))
					lnk.OnClick(func() {
						if rs.opts.OnOpenURL != nil {
							rs.opts.OnOpenURL(dest)
						}
					})
					continue
				}
				ui.Spans([]ui.Span{{Text: run.Text, Style: s.Of(attrs...)}}).Key(i)
			}
		}).Style(s.MinWidth(0), s.FontSize(sz), widgets.ProseBody(1.58))
		if maxL > 0 {
			rt.Style(s.MaxLines(maxL), s.Ellipsis("…"))
		}
	})
}

func (rs *renderSession) renderTable(node *storeAdapter, lctx layoutCtx) {
	// Supports both:
	// 1. Table(columns: string[], rows: any[][]) — @openuidev/intelligent-ui-library
	// 2. Table([Col(header, values, kind?)...]) — @openuidev/react-ui
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(10), s.Overflow(s.Clip)).Children(func() {
		sc := ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill)).Scrollbars(false)
		sc.Children(func() {
			ui.Column().Style(s.MinWidth(s.Percent(100))).Children(func() {
				ui.Dynamic(func() {
					n := node.Get()
					headers, rows, numCols := extractTableData(n)
					if len(headers) == 0 {
						return
					}

					// Header row
					ui.Row().Style(s.Width(s.Fill), s.Background(widgets.Subtle), s.Padding(8, 12), s.Gap(12), s.Align(s.Center)).Children(func() {
						for ci, h := range headers {
							al := s.Start
							if numCols[ci] {
								al = s.End
							}
							ui.Column().Key(ci).Style(s.Grow(1), s.Basis(96), s.MinWidth(72), s.Align(al)).Children(func() {
								ui.Text(h).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
							})
						}
					})

					for ri, r := range rows {
						rIdx := ri
						cells := r
						hairline(false)
						ui.Row().Key(rIdx).Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(12), s.Align(s.Center)).Children(func() {
							for ci := range headers {
								cIdx := ci
								al := s.Start
								if numCols[cIdx] {
									al = s.End
								}
								ui.Column().Key(cIdx).Style(s.Grow(1), s.Basis(96), s.MinWidth(72), s.Align(al)).Children(func() {
									if cIdx >= len(cells) {
										return
									}
									cell := cells[cIdx]
									if sub := cell.AsNodes(); len(sub) > 0 {
										fixed := sub
										cCtx := lctx
										cCtx.cardDepth = 1
										cCtx.path = fmt.Sprintf("%s/t%d_%d", lctx.path, rIdx, cIdx)
										rs.renderSlotList(func() []*openui.Node { return fixed }, cCtx)
									} else {
										ui.Text(cell.DisplayString()).Style(s.FontSize(12.5), s.FontFeatures("tnum"), s.TextColor(widgets.Ink), s.Wrap(true)).Selectable()
									}
								})
							}
						})
					}
				})
			})
		})
	})
}

func extractTableData(n *openui.Node) (headers []string, rows [][]openui.Value, numCols []bool) {
	if n == nil {
		return nil, nil, nil
	}
	// Check legacy Table([Col(header, values, type?)...])
	colNodes := n.Arg(0).AsNodes()
	if len(colNodes) > 0 && colNodes[0].Type == "Col" && n.Arg(1).IsNull() {
		nCols := len(colNodes)
		headers = make([]string, nCols)
		numCols = make([]bool, nCols)
		maxRows := 0
		colArrays := make([][]openui.Value, nCols)
		for i, cn := range colNodes {
			headers[i] = cn.Arg(0).DisplayString()
			if cn.Arg(1).Kind == openui.KindArray {
				colArrays[i] = cn.Arg(1).Arr
				if len(colArrays[i]) > maxRows {
					maxRows = len(colArrays[i])
				}
			}
			numCols[i] = strings.EqualFold(cn.Arg(2).DisplayString(), "number")
		}
		rows = make([][]openui.Value, maxRows)
		for r := 0; r < maxRows; r++ {
			row := make([]openui.Value, nCols)
			for c := 0; c < nCols; c++ {
				if r < len(colArrays[c]) {
					row[c] = colArrays[c][r]
				} else {
					row[c] = openui.Null()
				}
			}
			rows[r] = row
		}
		return headers, rows, numCols
	}

	if n.Arg(0).Kind == openui.KindArray {
		for _, h := range n.Arg(0).Arr {
			headers = append(headers, h.DisplayString())
		}
	}
	if n.Arg(1).Kind == openui.KindArray {
		for _, r := range n.Arg(1).Arr {
			if r.Kind == openui.KindArray {
				rows = append(rows, r.Arr)
			}
		}
	}
	numCols = make([]bool, len(headers))
	for ci := range headers {
		allNum := false
		for _, r := range rows {
			if ci < len(r) && !r[ci].IsNull() {
				if _, ok := r[ci].StrictFloat(); ok || isFormattedNumber(r[ci].DisplayString()) {
					allNum = true
				} else {
					allNum = false
					break
				}
			}
		}
		numCols[ci] = allNum
	}
	return headers, rows, numCols
}

func isFormattedNumber(raw string) bool {
	str := strings.TrimSpace(raw)
	if str == "" {
		return false
	}
	for _, sym := range []string{"$", "¥", "€", "£", "+", "-", "%"} {
		str = strings.TrimPrefix(str, sym)
		str = strings.TrimSuffix(str, sym)
	}
	str = strings.ReplaceAll(strings.TrimSpace(str), ",", "")
	for _, suf := range []string{"K", "M", "B"} {
		str = strings.TrimSuffix(str, suf)
	}
	if str == "" {
		return false
	}
	_, err := strconv.ParseFloat(str, 64)
	return err == nil
}

func (rs *renderSession) renderImageNode(typ string, node *storeAdapter) {
	// Image(src, alt, aspectRatio?, radius?, fit?)
	// SearchImage(query, aspectRatio?, radius?, fit?)
	n0 := node.Peek()
	var src, caption string
	aspectIdx, radIdx := 2, 3
	if typ == "SearchImage" {
		caption = n0.Arg(0).DisplayString()
		aspectIdx, radIdx = 1, 2
	} else {
		src = strings.TrimSpace(n0.Arg(0).DisplayString())
		caption = n0.Arg(1).DisplayString()
	}

	aspect := float32(1.5)
	if ar, ok := n0.Arg(aspectIdx).AsFloat(); ok && ar >= 0.2 && ar <= 5 {
		aspect = float32(ar)
	}
	rad := parseRadius(n0.Arg(radIdx), 10)

	placeholder := func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.AspectRatio(aspect),
			s.MaxHeight(180),
			s.Radius(rad),
			s.Background(widgets.Subtle),
			s.BorderWidth(1),
			s.BorderColor(widgets.Line),
			s.Padding(12),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Gap(6),
		).Role(ui.RoleImage).Label(caption).Children(func() {
			widgets.Icon("photo", 20, widgets.Muted)
			if caption != "" {
				ui.Text(caption).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.TextAlign(s.Center), s.MaxLines(2), s.Ellipsis("…"))
			}
		})
	}

	// Never make external HTTP fetches for images inside offline conversations; only allow local/data sources.
	canLoadLocal := src != "" && !strings.HasPrefix(strings.ToLower(src), "http://") && !strings.HasPrefix(strings.ToLower(src), "https://") && rs.opts.LoadImage != nil
	if !canLoadLocal {
		placeholder()
		return
	}

	load := rs.opts.LoadImage
	asyncImg := ui.NewAsync(nil, func(ctx context.Context, _ string) (ui.ImageSource, error) {
		img, _ := load(ctx, src)
		return img, nil
	})
	ui.Loading(placeholder, func() {
		ui.DynamicOn(asyncImg.Get, func(img ui.ImageSource) {
			if img == nil {
				placeholder()
				return
			}
			fit := ui.Cover
			if strings.EqualFold(node.Peek().Arg(radIdx+1).DisplayString(), "contain") {
				fit = ui.Contain
			}
			ui.Image(func() ui.ImageSource { return img }).Fit(fit).
				Style(s.Width(s.Fill), s.AspectRatio(aspect), s.Radius(rad), s.Overflow(s.Clip)).Label(caption)
		})
	})
}

type choiceItem struct {
	value string
	label string
	desc  string
}

func parseChoiceItems(v openui.Value) []choiceItem {
	if v.Kind != openui.KindArray {
		return nil
	}
	var out []choiceItem
	for _, item := range v.Arr {
		if item.Kind == openui.KindObject && item.Obj != nil {
			valV, _ := item.Obj.Get("value")
			val := valV.DisplayString()
			if val == "" {
				if idV, ok := item.Obj.Get("id"); ok {
					val = idV.DisplayString()
				} else if keyV, ok := item.Obj.Get("key"); ok {
					val = keyV.DisplayString()
				}
			}
			lblV, hasLbl := item.Obj.Get("label")
			lbl := lblV.DisplayString()
			if !hasLbl || lbl == "" {
				if titleV, ok := item.Obj.Get("title"); ok && titleV.DisplayString() != "" {
					lbl = titleV.DisplayString()
				} else {
					lbl = val
				}
			}
			dscV, _ := item.Obj.Get("description")
			if val == "" {
				val = lbl
			}
			if val != "" {
				out = append(out, choiceItem{value: val, label: lbl, desc: dscV.DisplayString()})
			}
		} else if s := item.DisplayString(); s != "" {
			out = append(out, choiceItem{value: s, label: s})
		}
	}
	return out
}

func resolveGapSteps(v openui.Value, fallback float32) float32 {
	if v.IsNull() {
		return fallback
	}
	if f, ok := v.StrictFloat(); ok && f >= 0 {
		return min(24, float32(f)*4)
	}
	return resolveStackGap(v, fallback)
}

func resolveStackGap(v openui.Value, fallback float32) float32 {
	if v.IsNull() {
		return fallback
	}
	if f, ok := v.StrictFloat(); ok && f >= 0 {
		return min(24, float32(f)*4)
	}
	switch strings.ToLower(strings.TrimSpace(v.DisplayString())) {
	case "none", "0":
		return 0
	case "xs":
		return 4
	case "s", "sm":
		return 8
	case "m", "md":
		return 12
	case "l", "lg":
		return 16
	case "xl":
		return 20
	}
	return fallback
}

func parseRadius(v openui.Value, fallback float32) float32 {
	if v.IsNull() {
		return fallback
	}
	if f, ok := v.StrictFloat(); ok && f >= 0 {
		return float32(f)
	}
	switch strings.ToLower(strings.TrimSpace(v.DisplayString())) {
	case "none", "0":
		return 0
	case "sm":
		return 6
	case "md":
		return 10
	case "lg":
		return 12
	case "xl":
		return 16
	case "full":
		return 999
	}
	return fallback
}

func parseAlign(raw string, fallback s.Alignment) s.Alignment {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "start", "left", "top":
		return s.Start
	case "center", "middle":
		return s.Center
	case "end", "right", "bottom":
		return s.End
	case "stretch":
		return s.Stretch
	}
	return fallback
}

func parseJustify(raw string, fallback s.Alignment) s.Alignment {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "start", "left":
		return s.Start
	case "center", "middle":
		return s.Center
	case "end", "right":
		return s.End
	case "between", "space-between":
		return s.SpaceBetween
	}
	return fallback
}

func parseLengthAttr(v openui.Value, isWidth bool) (s.Attr, bool) {
	if v.IsNull() {
		return s.Attr{}, false
	}
	if f, ok := v.StrictFloat(); ok && f > 0 {
		if isWidth {
			return s.Width(float32(f)), true
		}
		return s.Height(float32(f)), true
	}
	str := strings.TrimSpace(v.DisplayString())
	if strings.HasSuffix(str, "%") {
		if p, err := strconv.ParseFloat(strings.TrimSuffix(str, "%"), 32); err == nil && p > 0 {
			if isWidth {
				return s.Width(s.Percent(float32(p))), true
			}
			return s.Height(s.Percent(float32(p))), true
		}
	}
	if strings.HasSuffix(str, "px") {
		if px, err := strconv.ParseFloat(strings.TrimSuffix(str, "px"), 32); err == nil && px > 0 {
			if isWidth {
				return s.Width(float32(px)), true
			}
			return s.Height(float32(px)), true
		}
	}
	return s.Attr{}, false
}
