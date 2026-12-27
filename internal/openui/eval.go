package openui

import (
	"maps"
	"math"
	"time"
)

const (
	maxEvalDepth = 64
	maxLoopItems = 2000
)

// Runtime manages a parsed OpenUI Program, its reactive $variables, and tree evaluation.
type Runtime struct {
	prog     *Program
	defaults map[string]Value
	state    map[string]Value
	dirty    map[string]bool // variables explicitly modified by user input or @Set
	now      func() time.Time
	onChange func()
}

// NewRuntime creates a Runtime initialized from src.
func NewRuntime(src string, streaming bool) *Runtime {
	r := &Runtime{
		defaults: make(map[string]Value),
		state:    make(map[string]Value),
		dirty:    make(map[string]bool),
		now:      time.Now,
	}
	r.SetSource(src, streaming)
	return r
}

// SetOnChange registers a callback invoked whenever $state or the program updates.
func (r *Runtime) SetOnChange(fn func()) {
	r.onChange = fn
}

// SetClock overrides time.Now for deterministic tests of @Today / @Now.
func (r *Runtime) SetClock(now func() time.Time) {
	if now != nil {
		r.now = now
	}
}

func (r *Runtime) notify() {
	if r.onChange != nil {
		r.onChange()
	}
}

// SetSource re-parses src and updates defaults while preserving user-modified $variables.
func (r *Runtime) SetSource(src string, streaming bool) {
	prog := Parse(src, streaming)
	r.UpdateProgram(prog)
}

// UpdateProgram updates the active AST program while preserving dirty $variables.
func (r *Runtime) UpdateProgram(prog *Program) {
	if prog == nil {
		prog = &Program{Defs: make(map[string]Expr)}
	}
	r.prog = prog
	ec := &evalCtx{rt: r, visiting: make(map[string]bool)}
	for _, vd := range prog.Vars {
		defVal := ec.eval(vd.Expr, nil, 0)
		r.defaults[vd.Name] = defVal
		if !r.dirty[vd.Name] {
			r.state[vd.Name] = defVal
		}
	}
	r.notify()
}

// Program returns the currently loaded Program.
func (r *Runtime) Program() *Program { return r.prog }

// Get returns the current value of `$name` (or Null if unset).
func (r *Runtime) Get(name string) Value {
	if v, ok := r.state[name]; ok {
		return v
	}
	if v, ok := r.defaults[name]; ok {
		return v
	}
	return Null()
}

// Set updates `$name` as a user or action mutation and notifies subscribers.
func (r *Runtime) Set(name string, val Value) {
	if name == "" {
		return
	}
	if cur, ok := r.state[name]; ok && cur.Equal(val) && r.dirty[name] {
		return
	}
	r.state[name] = val
	r.dirty[name] = true
	r.notify()
}

// Snapshot returns a copy of all current $variables (used for Form context submission).
func (r *Runtime) Snapshot() map[string]any {
	out := make(map[string]any, len(r.state))
	for k, v := range r.state {
		out[k] = v.ToJSON()
	}
	return out
}

// Root evaluates the `root` entry point into a *Node tree (or nil if root is not ready yet).
func (r *Runtime) Root() *Node {
	if r.prog == nil {
		return nil
	}
	rootExpr, ok := r.prog.Defs["root"]
	if !ok {
		return nil
	}
	ec := &evalCtx{rt: r, visiting: make(map[string]bool)}
	val := ec.eval(rootExpr, nil, 0)
	if val.Kind == KindNode {
		return val.Node
	}
	if nodes := val.AsNodes(); len(nodes) > 0 {
		return &Node{Type: "Col", Args: []Value{val}}
	}
	return nil
}

// Execute runs an ActionPlan at interaction time, mutating $variables for @Set/@Reset
// and returning external host effects (@ToAssistant, @OpenUrl, @CopyToClipboard).
func (r *Runtime) Execute(plan *ActionPlan, formBindings []string) []HostEffect {
	if plan == nil || len(plan.Steps) == 0 {
		return nil
	}
	var effects []HostEffect
	stateChanged := false

	for _, step := range plan.Steps {
		ec := &evalCtx{rt: r, visiting: make(map[string]bool)}
		switch step.Kind {
		case ActionSet:
			if step.TargetVar == "" {
				continue
			}
			val := Null()
			if step.ValueExpr != nil {
				val = ec.eval(step.ValueExpr, step.Scope, 0)
			}
			r.state[step.TargetVar] = val
			r.dirty[step.TargetVar] = true
			stateChanged = true

		case ActionReset:
			if len(step.ResetVars) == 0 {
				for k, def := range r.defaults {
					r.state[k] = def
					delete(r.dirty, k)
				}
				stateChanged = true
			} else {
				for _, name := range step.ResetVars {
					if def, ok := r.defaults[name]; ok {
						r.state[name] = def
					} else {
						r.state[name] = Null()
					}
					delete(r.dirty, name)
					stateChanged = true
				}
			}

		case ActionToAssistant:
			msg := ""
			if step.ValueExpr != nil {
				msg = ec.eval(step.ValueExpr, step.Scope, 0).DisplayString()
			}
			var ctxData any
			if step.SecondExpr != nil {
				v := ec.eval(step.SecondExpr, step.Scope, 0)
				if !v.IsNull() {
					ctxData = v.ToJSON()
				}
			}
			if len(formBindings) > 0 {
				formMap := make(map[string]any, len(formBindings))
				for _, b := range formBindings {
					formMap[b] = r.Get(b).ToJSON()
				}
				if ctxData == nil {
					ctxData = formMap
				} else if existing, ok := ctxData.(map[string]any); ok {
					merged := make(map[string]any, len(existing)+len(formMap))
					maps.Copy(merged, formMap)
					maps.Copy(merged, existing)
					ctxData = merged
				} else {
					ctxData = map[string]any{"context": ctxData, "form": formMap}
				}
			}
			effects = append(effects, HostEffect{Kind: ActionToAssistant, Text: msg, Context: ctxData})

		case ActionOpenURL:
			if step.ValueExpr != nil {
				u := ec.eval(step.ValueExpr, step.Scope, 0).DisplayString()
				if u != "" {
					effects = append(effects, HostEffect{Kind: ActionOpenURL, Text: u})
				}
			}

		case ActionCopyToClipboard:
			if step.ValueExpr != nil {
				txt := ec.eval(step.ValueExpr, step.Scope, 0).DisplayString()
				effects = append(effects, HostEffect{Kind: ActionCopyToClipboard, Text: txt})
			}
		}
	}

	if stateChanged {
		r.notify()
	}
	return effects
}

type evalCtx struct {
	rt       *Runtime
	visiting map[string]bool
}

func (ec *evalCtx) eval(expr Expr, scope map[string]Value, depth int) Value {
	if expr == nil || depth > maxEvalDepth {
		return Null()
	}
	switch e := expr.(type) {
	case NullLit:
		return Null()
	case BoolLit:
		return Bool(e.Value)
	case NumberLit:
		return Number(e.Value)
	case StringLit:
		return String(e.Value)

	case ArrayLit:
		items := make([]Value, 0, len(e.Items))
		for _, item := range e.Items {
			items = append(items, ec.eval(item, scope, depth+1))
		}
		return Array(items)

	case ObjectLit:
		obj := NewObject()
		for _, f := range e.Fields {
			obj.Set(f.Key, ec.eval(f.Value, scope, depth+1))
		}
		return ObjectVal(obj)

	case StateRefExpr:
		return ec.rt.Get(e.Name)

	case IdentExpr:
		if scope != nil {
			if v, ok := scope[e.Name]; ok {
				return v
			}
		}
		if ec.rt.prog == nil {
			return Null()
		}
		def, ok := ec.rt.prog.Defs[e.Name]
		if !ok {
			return Null()
		}
		if ec.visiting[e.Name] {
			return Null() // break cyclic references
		}
		ec.visiting[e.Name] = true
		val := ec.eval(def, nil, depth+1)
		delete(ec.visiting, e.Name)
		return val

	case UnaryExpr:
		x := ec.eval(e.X, scope, depth+1)
		switch e.Op {
		case "!":
			return Bool(!x.Truthy())
		case "-":
			if f, ok := x.StrictFloat(); ok {
				return Number(-f)
			}
			return Null()
		case "+":
			if f, ok := x.StrictFloat(); ok {
				return Number(f)
			}
			return Null()
		}
		return Null()

	case BinaryExpr:
		switch e.Op {
		case "&&":
			l := ec.eval(e.Left, scope, depth+1)
			if !l.Truthy() {
				return Bool(false)
			}
			return Bool(ec.eval(e.Right, scope, depth+1).Truthy())
		case "||":
			l := ec.eval(e.Left, scope, depth+1)
			if l.Truthy() {
				return Bool(true)
			}
			return Bool(ec.eval(e.Right, scope, depth+1).Truthy())
		}
		l := ec.eval(e.Left, scope, depth+1)
		r := ec.eval(e.Right, scope, depth+1)
		return evalBinaryOp(e.Op, l, r)

	case TernaryExpr:
		cond := ec.eval(e.Cond, scope, depth+1)
		if cond.Truthy() {
			return ec.eval(e.Then, scope, depth+1)
		}
		return ec.eval(e.Else, scope, depth+1)

	case MemberExpr:
		target := ec.eval(e.X, scope, depth+1)
		switch target.Kind {
		case KindObject:
			if v, ok := target.Obj.Get(e.Field); ok {
				return v
			}
			return Null()
		case KindArray:
			// OpenUI rule 10: array pluck extracts field from every element.
			out := make([]Value, 0, len(target.Arr))
			for _, elem := range target.Arr {
				if elem.Kind == KindObject {
					if v, ok := elem.Obj.Get(e.Field); ok {
						out = append(out, v)
					} else {
						out = append(out, Null())
					}
				} else {
					out = append(out, Null())
				}
			}
			return Array(out)
		default:
			return Null()
		}

	case IndexExpr:
		target := ec.eval(e.X, scope, depth+1)
		idxVal := ec.eval(e.Index, scope, depth+1)
		switch target.Kind {
		case KindArray:
			idx, ok := idxVal.AsInt()
			if !ok || idx < 0 || idx >= len(target.Arr) {
				return Null()
			}
			return target.Arr[idx]
		case KindObject:
			key := idxVal.DisplayString()
			if v, ok := target.Obj.Get(key); ok {
				return v
			}
			return Null()
		case KindString:
			runes := []rune(target.Str)
			idx, ok := idxVal.AsInt()
			if !ok || idx < 0 || idx >= len(runes) {
				return Null()
			}
			return String(string(runes[idx]))
		default:
			return Null()
		}

	case CallExpr:
		if e.IsAt {
			return ec.evalAtCall(e, scope, depth+1)
		}
		return ec.evalComponentCall(e, scope, depth+1)
	}
	return Null()
}

func evalBinaryOp(op string, l, r Value) Value {
	switch op {
	case "==":
		return Bool(l.Equal(r))
	case "!=":
		return Bool(!l.Equal(r))
	case "+":
		// String concatenation when either side is a string.
		if l.Kind == KindString || r.Kind == KindString {
			return String(l.DisplayString() + r.DisplayString())
		}
		lf, lok := l.StrictFloat()
		rf, rok := r.StrictFloat()
		if !lok || !rok {
			return Null()
		}
		return Number(lf + rf)
	case "-", "*", "/", "%":
		lf, lok := l.StrictFloat()
		rf, rok := r.StrictFloat()
		if !lok || !rok {
			return Null()
		}
		switch op {
		case "-":
			return Number(lf - rf)
		case "*":
			return Number(lf * rf)
		case "/":
			if rf == 0 {
				return Null()
			}
			return Number(lf / rf)
		case "%":
			if rf == 0 {
				return Null()
			}
			return Number(math.Mod(lf, rf))
		}
	case "<", "<=", ">", ">=":
		lf, lok := l.StrictFloat()
		rf, rok := r.StrictFloat()
		if !lok || !rok {
			return Null()
		}
		switch op {
		case "<":
			return Bool(lf < rf)
		case "<=":
			return Bool(lf <= rf)
		case ">":
			return Bool(lf > rf)
		case ">=":
			return Bool(lf >= rf)
		}
	}
	return Null()
}

func cloneScope(scope map[string]Value) map[string]Value {
	if len(scope) == 0 {
		return nil
	}
	cp := make(map[string]Value, len(scope))
	maps.Copy(cp, scope)
	return cp
}

func extractVarName(expr Expr) string {
	switch e := expr.(type) {
	case StateRefExpr:
		return e.Name
	case IdentExpr:
		return e.Name
	case StringLit:
		if len(e.Value) > 0 && e.Value[0] == '$' {
			return e.Value[1:]
		}
		return e.Value
	default:
		return ""
	}
}

func (ec *evalCtx) evalAtCall(e CallExpr, scope map[string]Value, depth int) Value {
	// Action steps return deferred ActionPlans rather than executing during render.
	switch e.Name {
	case "Set":
		if len(e.Args) < 2 {
			return Null()
		}
		target := extractVarName(e.Args[0])
		if target == "" {
			return Null()
		}
		return ActionVal(&ActionPlan{Steps: []ActionStep{{
			Kind:      ActionSet,
			TargetVar: target,
			ValueExpr: e.Args[1],
			Scope:     cloneScope(scope),
		}}})

	case "Reset":
		var vars []string
		for _, a := range e.Args {
			if name := extractVarName(a); name != "" {
				vars = append(vars, name)
			}
		}
		return ActionVal(&ActionPlan{Steps: []ActionStep{{
			Kind:      ActionReset,
			ResetVars: vars,
		}}})

	case "ToAssistant":
		var msgExpr, ctxExpr Expr
		if len(e.Args) >= 1 {
			msgExpr = e.Args[0]
		}
		if len(e.Args) >= 2 {
			ctxExpr = e.Args[1]
		}
		return ActionVal(&ActionPlan{Steps: []ActionStep{{
			Kind:       ActionToAssistant,
			ValueExpr:  msgExpr,
			SecondExpr: ctxExpr,
			Scope:      cloneScope(scope),
		}}})

	case "OpenUrl", "OpenURL":
		var urlExpr Expr
		if len(e.Args) >= 1 {
			urlExpr = e.Args[0]
		}
		return ActionVal(&ActionPlan{Steps: []ActionStep{{
			Kind:      ActionOpenURL,
			ValueExpr: urlExpr,
			Scope:     cloneScope(scope),
		}}})

	case "CopyToClipboard":
		var txtExpr Expr
		if len(e.Args) >= 1 {
			txtExpr = e.Args[0]
		}
		return ActionVal(&ActionPlan{Steps: []ActionStep{{
			Kind:      ActionCopyToClipboard,
			ValueExpr: txtExpr,
			Scope:     cloneScope(scope),
		}}})

	case "Each":
		if len(e.Args) < 3 {
			return Null()
		}
		listVal := ec.eval(e.Args[0], scope, depth+1)
		if listVal.Kind != KindArray {
			return Null()
		}
		var varName string
		switch v := e.Args[1].(type) {
		case StringLit:
			varName = v.Value
		case IdentExpr:
			varName = v.Name
		default:
			varName = ec.eval(e.Args[1], scope, depth+1).DisplayString()
		}
		if varName == "" {
			return Null()
		}
		limit := min(len(listVal.Arr), maxLoopItems)
		out := make([]Value, 0, limit)
		childScope := make(map[string]Value, len(scope)+1)
		maps.Copy(childScope, scope)
		for i := 0; i < limit; i++ {
			childScope[varName] = listVal.Arr[i]
			out = append(out, ec.eval(e.Args[2], childScope, depth+1))
		}
		return Array(out)
	}

	// Standard pure @Function: evaluate arguments eagerly.
	args := make([]Value, len(e.Args))
	for i, a := range e.Args {
		args[i] = ec.eval(a, scope, depth+1)
	}
	return evalBuiltin(e.Name, args, ec.rt.now)
}

func (ec *evalCtx) evalComponentCall(e CallExpr, scope map[string]Value, depth int) Value {
	// Action([...]) composes multiple @steps into one ActionPlan.
	if e.Name == "Action" {
		var steps []ActionStep
		for _, a := range e.Args {
			v := ec.eval(a, scope, depth+1)
			steps = append(steps, collectSteps(v)...)
		}
		return ActionVal(&ActionPlan{Steps: steps})
	}

	args := make([]Value, len(e.Args))
	var bindings map[int]string
	for i, a := range e.Args {
		args[i] = ec.eval(a, scope, depth+1)
		if sr, ok := a.(StateRefExpr); ok {
			if bindings == nil {
				bindings = make(map[int]string, 1)
			}
			bindings[i] = sr.Name
		}
	}
	return NodeVal(&Node{
		Type:     e.Name,
		Args:     args,
		Bindings: bindings,
	})
}

func collectSteps(v Value) []ActionStep {
	switch v.Kind {
	case KindAction:
		if v.Action != nil {
			return v.Action.Steps
		}
	case KindArray:
		var out []ActionStep
		for _, item := range v.Arr {
			out = append(out, collectSteps(item)...)
		}
		return out
	}
	return nil
}
