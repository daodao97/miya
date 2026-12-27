// Package openui parses and evaluates OpenUI Lang 1.0 programs into a
// framework-agnostic component tree with reactive $state and @functions.
package openui

// Program is a parsed OpenUI Lang 1.0 program.
type Program struct {
	Statements []Stmt
	Defs       map[string]Expr
	Vars       []VarDecl
	Streaming  bool
	Errors     []ParseError
}

// Stmt is a top-level assignment (`name = Expr` or `$var = Expr`).
type Stmt struct {
	Name    string
	IsState bool
	Expr    Expr
	Line    int
}

// VarDecl records a declared `$variable = defaultExpr`.
type VarDecl struct {
	Name string
	Expr Expr
	Line int
}

// ParseError describes a non-fatal syntax issue encountered while parsing.
type ParseError struct {
	Line    int
	Message string
}

// Expr is an AST expression node.
type Expr interface {
	exprNode()
}

type NullLit struct{}
type BoolLit struct{ Value bool }
type NumberLit struct{ Value float64 }
type StringLit struct{ Value string }

type ArrayLit struct {
	Items []Expr
}

type ObjectField struct {
	Key   string
	Value Expr
}

type ObjectLit struct {
	Fields []ObjectField
}

// IdentExpr references a hoisted definition or an @Each loop variable.
type IdentExpr struct {
	Name string
}

// StateRefExpr references a reactive `$variable` (Name excludes the leading '$').
type StateRefExpr struct {
	Name string
}

type UnaryExpr struct {
	Op string
	X  Expr
}

type BinaryExpr struct {
	Op          string
	Left, Right Expr
}

type TernaryExpr struct {
	Cond, Then, Else Expr
}

type MemberExpr struct {
	X     Expr
	Field string
}

type IndexExpr struct {
	X, Index Expr
}

// CallExpr is either a component/helper call `TypeName(args...)`
// or a `@FuncName(args...)` builtin/action step when IsAt is true.
type CallExpr struct {
	Name string
	IsAt bool
	Args []Expr
}

func (NullLit) exprNode()      {}
func (BoolLit) exprNode()      {}
func (NumberLit) exprNode()    {}
func (StringLit) exprNode()    {}
func (ArrayLit) exprNode()     {}
func (ObjectLit) exprNode()    {}
func (IdentExpr) exprNode()    {}
func (StateRefExpr) exprNode() {}
func (UnaryExpr) exprNode()    {}
func (BinaryExpr) exprNode()   {}
func (TernaryExpr) exprNode()  {}
func (MemberExpr) exprNode()   {}
func (IndexExpr) exprNode()    {}
func (CallExpr) exprNode()     {}
