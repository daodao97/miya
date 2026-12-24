package openui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Kind identifies the runtime type of a Value.
type Kind uint8

const (
	KindNull Kind = iota
	KindBool
	KindNumber
	KindString
	KindArray
	KindObject
	KindNode
	KindAction
)

// Value is an immutable evaluated OpenUI runtime value.
type Value struct {
	Kind   Kind
	Bool   bool
	Num    float64
	Str    string
	Arr    []Value
	Obj    *Object
	Node   *Node
	Action *ActionPlan
}

// Object is an insertion-ordered map of field names to Values.
type Object struct {
	Keys   []string
	Fields map[string]Value
}

func NewObject() *Object {
	return &Object{Fields: make(map[string]Value)}
}

func (o *Object) Set(k string, v Value) {
	if o.Fields == nil {
		o.Fields = make(map[string]Value)
	}
	if _, exists := o.Fields[k]; !exists {
		o.Keys = append(o.Keys, k)
	}
	o.Fields[k] = v
}

func (o *Object) Get(k string) (Value, bool) {
	if o == nil || o.Fields == nil {
		return Null(), false
	}
	v, ok := o.Fields[k]
	return v, ok
}

func (o *Object) Clone() *Object {
	if o == nil {
		return NewObject()
	}
	cp := &Object{
		Keys:   append([]string(nil), o.Keys...),
		Fields: make(map[string]Value, len(o.Fields)),
	}
	for k, v := range o.Fields {
		cp.Fields[k] = v
	}
	return cp
}

// Node is an evaluated UI component node in the render tree.
type Node struct {
	Type     string
	Args     []Value
	Bindings map[int]string // positional index -> $variable name (without '$')
}

func (n *Node) Arg(i int) Value {
	if n == nil || i < 0 || i >= len(n.Args) {
		return Null()
	}
	return n.Args[i]
}

func (n *Node) Binding(i int) string {
	if n == nil || n.Bindings == nil {
		return ""
	}
	return n.Bindings[i]
}

// ActionKind identifies an action step inside an ActionPlan.
type ActionKind uint8

const (
	ActionSet ActionKind = iota
	ActionReset
	ActionToAssistant
	ActionOpenURL
	ActionCopyToClipboard
)

// ActionStep is one deferred operation triggered by a user interaction.
// Expressions inside steps are evaluated at click time with captured lexical
// loop variables (Scope) and live $state from the Runtime.
type ActionStep struct {
	Kind       ActionKind
	TargetVar  string
	ResetVars  []string
	ValueExpr  Expr
	SecondExpr Expr
	Scope      map[string]Value
}

// ActionPlan is an ordered sequence of steps executed on click/submit.
type ActionPlan struct {
	Steps []ActionStep
}

// HostEffect is an external side effect emitted after local $state updates run.
type HostEffect struct {
	Kind    ActionKind
	Text    string // prompt message, URL, or clipboard text
	Context any    // optional JSON-compatible context/form data for @ToAssistant
}

func Null() Value                    { return Value{Kind: KindNull} }
func Bool(b bool) Value              { return Value{Kind: KindBool, Bool: b} }
func Number(f float64) Value         { return numberOrNull(f) }
func String(s string) Value          { return Value{Kind: KindString, Str: s} }
func Array(items []Value) Value      { return Value{Kind: KindArray, Arr: items} }
func ObjectVal(o *Object) Value      { return Value{Kind: KindObject, Obj: o} }
func NodeVal(n *Node) Value          { return Value{Kind: KindNode, Node: n} }
func ActionVal(p *ActionPlan) Value  { return Value{Kind: KindAction, Action: p} }

func numberOrNull(f float64) Value {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return Null()
	}
	if f == 0 {
		f = 0 // avoid -0
	}
	return Value{Kind: KindNumber, Num: f}
}

func (v Value) IsNull() bool { return v.Kind == KindNull }

func (v Value) Truthy() bool {
	switch v.Kind {
	case KindNull:
		return false
	case KindBool:
		return v.Bool
	case KindNumber:
		return v.Num != 0 && !math.IsNaN(v.Num)
	case KindString:
		return v.Str != ""
	case KindArray:
		return len(v.Arr) > 0
	case KindObject:
		return v.Obj != nil && len(v.Obj.Keys) > 0
	case KindNode:
		return v.Node != nil
	case KindAction:
		return v.Action != nil && len(v.Action.Steps) > 0
	default:
		return false
	}
}

func (v Value) AsFloat() (float64, bool) {
	switch v.Kind {
	case KindNumber:
		if math.IsNaN(v.Num) || math.IsInf(v.Num, 0) {
			return 0, false
		}
		return v.Num, true
	case KindString:
		s := strings.TrimSpace(v.Str)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func (v Value) StrictFloat() (float64, bool) {
	if v.Kind != KindNumber || math.IsNaN(v.Num) || math.IsInf(v.Num, 0) {
		return 0, false
	}
	return v.Num, true
}

func (v Value) AsInt() (int, bool) {
	f, ok := v.AsFloat()
	if !ok {
		return 0, false
	}
	return int(math.Trunc(f)), true
}

func (v Value) AsBool() (bool, bool) {
	if v.Kind == KindBool {
		return v.Bool, true
	}
	return false, false
}

func (v Value) AsString() (string, bool) {
	if v.Kind == KindString {
		return v.Str, true
	}
	return "", false
}

// DisplayString converts primitives into user-facing text (null -> "").
func (v Value) DisplayString() string {
	switch v.Kind {
	case KindNull:
		return ""
	case KindString:
		return v.Str
	case KindBool:
		if v.Bool {
			return "true"
		}
		return "false"
	case KindNumber:
		return FormatPlainNumber(v.Num)
	default:
		return ""
	}
}

func FormatPlainNumber(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return ""
	}
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// AsNodes flattens a single Node or an Array of Nodes (skipping nulls) into a slice.
func (v Value) AsNodes() []*Node {
	switch v.Kind {
	case KindNode:
		if v.Node != nil {
			return []*Node{v.Node}
		}
	case KindArray:
		var out []*Node
		for _, item := range v.Arr {
			out = append(out, item.AsNodes()...)
		}
		return out
	}
	return nil
}

func (v Value) Equal(other Value) bool {
	if v.Kind != other.Kind {
		return false
	}
	switch v.Kind {
	case KindNull:
		return true
	case KindBool:
		return v.Bool == other.Bool
	case KindNumber:
		return v.Num == other.Num
	case KindString:
		return v.Str == other.Str
	case KindArray:
		if len(v.Arr) != len(other.Arr) {
			return false
		}
		for i := range v.Arr {
			if !v.Arr[i].Equal(other.Arr[i]) {
				return false
			}
		}
		return true
	case KindObject:
		if v.Obj == nil || other.Obj == nil {
			return v.Obj == other.Obj
		}
		if len(v.Obj.Keys) != len(other.Obj.Keys) {
			return false
		}
		for _, k := range v.Obj.Keys {
			ov, ok := other.Obj.Get(k)
			if !ok || !v.Obj.Fields[k].Equal(ov) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// ToJSON converts a Value into standard Go types suitable for encoding/json.
func (v Value) ToJSON() any {
	switch v.Kind {
	case KindNull:
		return nil
	case KindBool:
		return v.Bool
	case KindNumber:
		return v.Num
	case KindString:
		return v.Str
	case KindArray:
		out := make([]any, len(v.Arr))
		for i, item := range v.Arr {
			out[i] = item.ToJSON()
		}
		return out
	case KindObject:
		if v.Obj == nil {
			return map[string]any{}
		}
		out := make(map[string]any, len(v.Obj.Keys))
		for _, k := range v.Obj.Keys {
			out[k] = v.Obj.Fields[k].ToJSON()
		}
		return out
	case KindNode:
		if v.Node == nil {
			return nil
		}
		return fmt.Sprintf("<%s>", v.Node.Type)
	default:
		return nil
	}
}
