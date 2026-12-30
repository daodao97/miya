package openui

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type tokKind uint8

const (
	tokEOF tokKind = iota
	tokNewline
	tokIdent
	tokStateIdent // $var
	tokAtIdent    // @Func
	tokNumber
	tokString
	tokLParen
	tokRParen
	tokLBrack
	tokRBrack
	tokLBrace
	tokRBrace
	tokComma
	tokColon
	tokSemi
	tokDot
	tokQuestion
	tokAssign
	tokOp // + - * / % ! == != < <= > >= && ||
)

type token struct {
	kind tokKind
	text string
	num  float64
	line int
}

func stripMarkdownFence(src string) string {
	trimmed := strings.TrimSpace(src)
	if !strings.HasPrefix(trimmed, "```") {
		return src
	}
	firstNL := strings.IndexByte(trimmed, '\n')
	if firstNL < 0 {
		return ""
	}
	body := trimmed[firstNL+1:]
	if idx := strings.LastIndex(body, "```"); idx >= 0 && strings.TrimSpace(body[idx+3:]) == "" {
		body = body[:idx]
	}
	return body
}

func lex(src string, streaming bool) ([]token, []ParseError) {
	var tokens []token
	var errs []ParseError
	line := 1
	i := 0
	n := len(src)

	for i < n {
		ch := src[i]
		if ch == '\r' {
			i++
			continue
		}
		if ch == '\n' {
			tokens = append(tokens, token{kind: tokNewline, text: "\n", line: line})
			line++
			i++
			continue
		}
		if ch == ' ' || ch == '\t' {
			i++
			continue
		}
		// Line comments //
		if ch == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		// Block comments /* ... */
		if ch == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					line++
				}
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			continue
		}

		switch ch {
		case '(':
			tokens = append(tokens, token{kind: tokLParen, text: "(", line: line})
			i++
			continue
		case ')':
			tokens = append(tokens, token{kind: tokRParen, text: ")", line: line})
			i++
			continue
		case '[':
			tokens = append(tokens, token{kind: tokLBrack, text: "[", line: line})
			i++
			continue
		case ']':
			tokens = append(tokens, token{kind: tokRBrack, text: "]", line: line})
			i++
			continue
		case '{':
			tokens = append(tokens, token{kind: tokLBrace, text: "{", line: line})
			i++
			continue
		case '}':
			tokens = append(tokens, token{kind: tokRBrace, text: "}", line: line})
			i++
			continue
		case ',':
			tokens = append(tokens, token{kind: tokComma, text: ",", line: line})
			i++
			continue
		case ':':
			tokens = append(tokens, token{kind: tokColon, text: ":", line: line})
			i++
			continue
		case ';':
			tokens = append(tokens, token{kind: tokSemi, text: ";", line: line})
			i++
			continue
		case '?':
			tokens = append(tokens, token{kind: tokQuestion, text: "?", line: line})
			i++
			continue
		case '.':
			if i+1 < n && src[i+1] >= '0' && src[i+1] <= '9' {
				// Leading-dot number like .5
				break
			}
			tokens = append(tokens, token{kind: tokDot, text: ".", line: line})
			i++
			continue
		}

		// Three-character JS equality operators (normalize === / !== to == / !=)
		if i+2 < n {
			three := src[i : i+3]
			switch three {
			case "===":
				tokens = append(tokens, token{kind: tokOp, text: "==", line: line})
				i += 3
				continue
			case "!==":
				tokens = append(tokens, token{kind: tokOp, text: "!=", line: line})
				i += 3
				continue
			}
		}

		// Two-character operators
		if i+1 < n {
			two := src[i : i+2]
			switch two {
			case "==", "!=", "<=", ">=", "&&", "||":
				tokens = append(tokens, token{kind: tokOp, text: two, line: line})
				i += 2
				continue
			}
		}

		switch ch {
		case '=':
			tokens = append(tokens, token{kind: tokAssign, text: "=", line: line})
			i++
			continue
		case '+', '-', '*', '/', '%', '!', '<', '>':
			tokens = append(tokens, token{kind: tokOp, text: string(ch), line: line})
			i++
			continue
		}

		// Strings ("..." or '...')
		if ch == '"' || ch == '\'' {
			quote := ch
			startLine := line
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				c := src[i]
				if c == quote {
					i++
					closed = true
					break
				}
				if c == '\\' {
					i++
					if i >= n {
						break
					}
					esc := src[i]
					i++
					switch esc {
					case '"', '\'', '\\', '/':
						sb.WriteByte(esc)
					case 'n':
						sb.WriteByte('\n')
					case 'r':
						sb.WriteByte('\r')
					case 't':
						sb.WriteByte('\t')
					case 'b':
						sb.WriteByte('\b')
					case 'f':
						sb.WriteByte('\f')
					case 'u':
						if i+4 <= n {
							if v, err := strconv.ParseUint(src[i:i+4], 16, 32); err == nil {
								sb.WriteRune(rune(v))
								i += 4
								continue
							}
						}
						sb.WriteByte('u')
					default:
						sb.WriteByte(esc)
					}
					continue
				}
				if c == '\n' {
					line++
				}
				r, w := utf8.DecodeRuneInString(src[i:])
				sb.WriteRune(r)
				i += w
			}
			if !closed && !streaming {
				errs = append(errs, ParseError{Line: startLine, Message: "unterminated string literal"})
			}
			tokens = append(tokens, token{kind: tokString, text: sb.String(), line: startLine})
			continue
		}

		// Numbers
		if (ch >= '0' && ch <= '9') || (ch == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
			start := i
			hasDot := false
			for i < n {
				c := src[i]
				if c >= '0' && c <= '9' {
					i++
				} else if c == '.' && !hasDot {
					hasDot = true
					i++
				} else if (c == 'e' || c == 'E') && i > start {
					i++
					if i < n && (src[i] == '+' || src[i] == '-') {
						i++
					}
				} else {
					break
				}
			}
			raw := src[start:i]
			// While streaming, "12." at EOF may not have fractional digits yet.
			rawTrim := strings.TrimRight(raw, "eE+-.")
			if rawTrim == "" {
				rawTrim = "0"
			}
			val, err := strconv.ParseFloat(rawTrim, 64)
			if err != nil {
				errs = append(errs, ParseError{Line: line, Message: "invalid number: " + raw})
			}
			tokens = append(tokens, token{kind: tokNumber, text: raw, num: val, line: line})
			continue
		}

		// $variable or @Function or Identifier
		if ch == '$' || ch == '@' {
			prefix := ch
			i++
			start := i
			for i < n {
				r, w := utf8.DecodeRuneInString(src[i:])
				if isIdentPart(r, i == start) {
					i += w
				} else {
					break
				}
			}
			name := src[start:i]
			if name == "" {
				if !streaming {
					errs = append(errs, ParseError{Line: line, Message: "expected identifier after " + string(prefix)})
				}
				continue
			}
			k := tokStateIdent
			if prefix == '@' {
				k = tokAtIdent
			}
			tokens = append(tokens, token{kind: k, text: name, line: line})
			continue
		}

		r, w := utf8.DecodeRuneInString(src[i:])
		if isIdentPart(r, true) {
			start := i
			i += w
			for i < n {
				r2, w2 := utf8.DecodeRuneInString(src[i:])
				if isIdentPart(r2, false) {
					i += w2
				} else {
					break
				}
			}
			tokens = append(tokens, token{kind: tokIdent, text: src[start:i], line: line})
			continue
		}

		// Skip unexpected byte gracefully so a stray character never wedges streaming.
		errs = append(errs, ParseError{Line: line, Message: "unexpected character: " + string(r)})
		i += w
	}

	tokens = append(tokens, token{kind: tokEOF, line: line})
	return tokens, errs
}

func isIdentPart(r rune, first bool) bool {
	if r == '_' || unicode.IsLetter(r) {
		return true
	}
	if !first && unicode.IsDigit(r) {
		return true
	}
	return false
}

type parser struct {
	tokens    []token
	pos       int
	streaming bool
	errs      []ParseError
}

// Parse parses an OpenUI Lang 1.0 source string into a Program.
// When streaming is true, incomplete trailing tokens and unclosed delimiters at
// EOF are healed so partial chunks render progressively.
func Parse(src string, streaming bool) *Program {
	clean := stripMarkdownFence(src)
	toks, lexErrs := lex(clean, streaming)
	p := &parser{
		tokens:    toks,
		streaming: streaming,
		errs:      lexErrs,
	}
	prog := &Program{
		Defs:      make(map[string]Expr),
		Streaming: streaming,
	}

	for {
		p.skipSeparators()
		if p.peek().kind == tokEOF {
			break
		}
		stmt, ok := p.parseStmt()
		if !ok {
			// Recover to next top-level line.
			p.recoverLine()
			continue
		}
		prog.Statements = append(prog.Statements, stmt)
		if stmt.IsState {
			prog.Vars = append(prog.Vars, VarDecl{Name: stmt.Name, Expr: stmt.Expr, Line: stmt.Line})
		} else {
			prog.Defs[stmt.Name] = stmt.Expr
		}
	}
	prog.Errors = p.errs
	return prog
}

func (p *parser) peek() token {
	if p.pos >= len(p.tokens) {
		return token{kind: tokEOF}
	}
	return p.tokens[p.pos]
}

func (p *parser) peekAt(offset int) token {
	idx := p.pos + offset
	if idx < 0 || idx >= len(p.tokens) {
		return token{kind: tokEOF}
	}
	return p.tokens[idx]
}

func (p *parser) next() token {
	t := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return t
}

func (p *parser) skipNewlines() {
	for p.peek().kind == tokNewline {
		p.next()
	}
}

func (p *parser) peekNonNewlineOffset() int {
	off := 0
	for p.peekAt(off).kind == tokNewline {
		off++
	}
	return off
}

func (p *parser) skipSeparators() {
	for p.peek().kind == tokNewline || p.peek().kind == tokSemi {
		p.next()
	}
}

func (p *parser) recoverLine() {
	depth := 0
	for {
		k := p.peek().kind
		if k == tokEOF {
			return
		}
		if k == tokLParen || k == tokLBrack || k == tokLBrace {
			depth++
		} else if k == tokRParen || k == tokRBrack || k == tokRBrace {
			if depth > 0 {
				depth--
			}
		} else if (k == tokNewline || k == tokSemi) && depth == 0 {
			p.next()
			return
		}
		p.next()
	}
}

func (p *parser) errorf(line int, msg string) {
	if p.streaming && p.peek().kind == tokEOF {
		return
	}
	p.errs = append(p.errs, ParseError{Line: line, Message: msg})
}

func (p *parser) parseStmt() (Stmt, bool) {
	tok := p.peek()
	isState := false
	switch tok.kind {
	case tokIdent:
	case tokStateIdent:
		isState = true
	default:
		// If someone wrote a bare Component(...) without `root =`, treat it as `root = ...` if root isn't set yet.
		if tok.kind == tokIdent {
			break
		}
		p.errorf(tok.line, "expected statement assignment")
		return Stmt{}, false
	}

	// Lookahead for `=`
	if p.peekAt(1).kind != tokAssign {
		// Bare top-level component expression e.g. `Col([...])` -> treat as `root = Col([...])`
		if !isState && p.peekAt(1).kind == tokLParen {
			expr, ok := p.parseExpr()
			if !ok {
				return Stmt{}, false
			}
			return Stmt{Name: "root", Expr: expr, Line: tok.line}, true
		}
		if p.streaming && p.peekAt(1).kind == tokEOF {
			p.next()
			return Stmt{}, false
		}
		p.errorf(tok.line, "expected '=' after "+tok.text)
		return Stmt{}, false
	}

	nameTok := p.next()
	p.next() // consume '='

	// Allow multiline RHS (`name =\n  expr`), while keeping incomplete streaming
	// assignments (`title =` at EOF) and broken lines before another assignment safe.
	if off := p.peekNonNewlineOffset(); off > 0 {
		next := p.peekAt(off)
		if next.kind == tokEOF {
			if p.streaming {
				p.skipNewlines()
				return Stmt{}, false
			}
		} else if (next.kind == tokIdent || next.kind == tokStateIdent) && p.peekAt(off+1).kind == tokAssign {
			if p.streaming {
				return Stmt{}, false
			}
		} else {
			p.skipNewlines()
		}
	}

	// In streaming mode, `title =` at EOF has no RHS yet.
	if p.streaming && (p.peek().kind == tokEOF || p.peek().kind == tokNewline) {
		return Stmt{}, false
	}

	expr, ok := p.parseExpr()
	if !ok {
		return Stmt{}, false
	}
	return Stmt{
		Name:    nameTok.text,
		IsState: isState,
		Expr:    expr,
		Line:    nameTok.line,
	}, true
}

func (p *parser) parseExpr() (Expr, bool) {
	return p.parseTernary()
}

func (p *parser) parseTernary() (Expr, bool) {
	cond, ok := p.parseOr()
	if !ok {
		return nil, false
	}
	if off := p.peekNonNewlineOffset(); p.peekAt(off).kind == tokQuestion {
		p.skipNewlines()
		qTok := p.next()
		p.skipNewlines()
		if p.streaming && p.peek().kind == tokEOF {
			return cond, true
		}
		thenExpr, ok := p.parseTernary()
		if !ok {
			if p.streaming {
				return cond, true
			}
			return nil, false
		}
		p.skipNewlines()
		if p.peek().kind != tokColon {
			if p.streaming && p.peek().kind == tokEOF {
				return TernaryExpr{Cond: cond, Then: thenExpr, Else: NullLit{}}, true
			}
			p.errorf(qTok.line, "expected ':' in ternary expression")
			return TernaryExpr{Cond: cond, Then: thenExpr, Else: NullLit{}}, true
		}
		p.next() // ':'
		p.skipNewlines()
		if p.streaming && p.peek().kind == tokEOF {
			return TernaryExpr{Cond: cond, Then: thenExpr, Else: NullLit{}}, true
		}
		elseExpr, ok := p.parseTernary()
		if !ok {
			if p.streaming {
				return TernaryExpr{Cond: cond, Then: thenExpr, Else: NullLit{}}, true
			}
			return nil, false
		}
		return TernaryExpr{Cond: cond, Then: thenExpr, Else: elseExpr}, true
	}
	return cond, true
}

func (p *parser) parseOr() (Expr, bool) {
	left, ok := p.parseAnd()
	if !ok {
		return nil, false
	}
	for {
		off := p.peekNonNewlineOffset()
		if p.peekAt(off).kind != tokOp || p.peekAt(off).text != "||" {
			break
		}
		p.skipNewlines()
		op := p.next().text
		p.skipNewlines()
		if p.streaming && p.peek().kind == tokEOF {
			return left, true
		}
		right, ok := p.parseAnd()
		if !ok {
			if p.streaming {
				return left, true
			}
			return nil, false
		}
		left = BinaryExpr{Op: op, Left: left, Right: right}
	}
	return left, true
}

func (p *parser) parseAnd() (Expr, bool) {
	left, ok := p.parseEquality()
	if !ok {
		return nil, false
	}
	for {
		off := p.peekNonNewlineOffset()
		if p.peekAt(off).kind != tokOp || p.peekAt(off).text != "&&" {
			break
		}
		p.skipNewlines()
		op := p.next().text
		p.skipNewlines()
		if p.streaming && p.peek().kind == tokEOF {
			return left, true
		}
		right, ok := p.parseEquality()
		if !ok {
			if p.streaming {
				return left, true
			}
			return nil, false
		}
		left = BinaryExpr{Op: op, Left: left, Right: right}
	}
	return left, true
}

func (p *parser) parseEquality() (Expr, bool) {
	left, ok := p.parseComparison()
	if !ok {
		return nil, false
	}
	for p.peek().kind == tokOp && (p.peek().text == "==" || p.peek().text == "!=") {
		op := p.next().text
		p.skipNewlines()
		if p.streaming && p.peek().kind == tokEOF {
			return left, true
		}
		right, ok := p.parseComparison()
		if !ok {
			if p.streaming {
				return left, true
			}
			return nil, false
		}
		left = BinaryExpr{Op: op, Left: left, Right: right}
	}
	return left, true
}

func (p *parser) parseComparison() (Expr, bool) {
	left, ok := p.parseAdditive()
	if !ok {
		return nil, false
	}
	for p.peek().kind == tokOp && (p.peek().text == "<" || p.peek().text == "<=" || p.peek().text == ">" || p.peek().text == ">=") {
		op := p.next().text
		p.skipNewlines()
		if p.streaming && p.peek().kind == tokEOF {
			return left, true
		}
		right, ok := p.parseAdditive()
		if !ok {
			if p.streaming {
				return left, true
			}
			return nil, false
		}
		left = BinaryExpr{Op: op, Left: left, Right: right}
	}
	return left, true
}

func (p *parser) parseAdditive() (Expr, bool) {
	left, ok := p.parseMultiplicative()
	if !ok {
		return nil, false
	}
	for p.peek().kind == tokOp && (p.peek().text == "+" || p.peek().text == "-") {
		op := p.next().text
		p.skipNewlines()
		if p.streaming && p.peek().kind == tokEOF {
			return left, true
		}
		right, ok := p.parseMultiplicative()
		if !ok {
			if p.streaming {
				return left, true
			}
			return nil, false
		}
		left = BinaryExpr{Op: op, Left: left, Right: right}
	}
	return left, true
}

func (p *parser) parseMultiplicative() (Expr, bool) {
	left, ok := p.parseUnary()
	if !ok {
		return nil, false
	}
	for p.peek().kind == tokOp && (p.peek().text == "*" || p.peek().text == "/" || p.peek().text == "%") {
		op := p.next().text
		p.skipNewlines()
		if p.streaming && p.peek().kind == tokEOF {
			return left, true
		}
		right, ok := p.parseUnary()
		if !ok {
			if p.streaming {
				return left, true
			}
			return nil, false
		}
		left = BinaryExpr{Op: op, Left: left, Right: right}
	}
	return left, true
}

func (p *parser) parseUnary() (Expr, bool) {
	if p.peek().kind == tokOp && (p.peek().text == "!" || p.peek().text == "-" || p.peek().text == "+") {
		op := p.next()
		if p.streaming && p.peek().kind == tokEOF {
			return NullLit{}, true
		}
		x, ok := p.parseUnary()
		if !ok {
			return nil, false
		}
		return UnaryExpr{Op: op.text, X: x}, true
	}
	return p.parsePostfix()
}

func (p *parser) parsePostfix() (Expr, bool) {
	expr, ok := p.parsePrimary()
	if !ok {
		return nil, false
	}
	for {
		switch p.peek().kind {
		case tokDot:
			dot := p.next()
			if p.streaming && p.peek().kind == tokEOF {
				return expr, true
			}
			if p.peek().kind != tokIdent {
				p.errorf(dot.line, "expected field name after '.'")
				return expr, true
			}
			field := p.next().text
			expr = MemberExpr{X: expr, Field: field}
		case tokLBrack:
			lb := p.next()
			p.skipNewlines()
			if p.streaming && p.peek().kind == tokEOF {
				return expr, true
			}
			idx, ok := p.parseExpr()
			if !ok {
				if p.streaming {
					return expr, true
				}
				return nil, false
			}
			p.skipNewlines()
			if p.peek().kind == tokRBrack {
				p.next()
			} else if !p.streaming || p.peek().kind != tokEOF {
				p.errorf(lb.line, "expected ']'")
			}
			expr = IndexExpr{X: expr, Index: idx}
		default:
			return expr, true
		}
	}
}

func (p *parser) parsePrimary() (Expr, bool) {
	tok := p.peek()
	switch tok.kind {
	case tokNumber:
		p.next()
		return NumberLit{Value: tok.num}, true
	case tokString:
		p.next()
		return StringLit{Value: tok.text}, true
	case tokStateIdent:
		p.next()
		return StateRefExpr{Name: tok.text}, true
	case tokAtIdent:
		p.next()
		args, ok := p.parseCallArgs(tok.line)
		if !ok {
			return nil, false
		}
		return CallExpr{Name: tok.text, IsAt: true, Args: args}, true
	case tokIdent:
		p.next()
		switch tok.text {
		case "true":
			if p.peek().kind != tokLParen {
				return BoolLit{Value: true}, true
			}
		case "false":
			if p.peek().kind != tokLParen {
				return BoolLit{Value: false}, true
			}
		case "null":
			if p.peek().kind != tokLParen {
				return NullLit{}, true
			}
		}
		if p.peek().kind == tokLParen {
			args, ok := p.parseCallArgs(tok.line)
			if !ok {
				return nil, false
			}
			return CallExpr{Name: tok.text, Args: args}, true
		}
		return IdentExpr{Name: tok.text}, true
	case tokLParen:
		lp := p.next()
		p.skipNewlines()
		if p.streaming && p.peek().kind == tokEOF {
			return NullLit{}, true
		}
		inner, ok := p.parseExpr()
		if !ok {
			return nil, false
		}
		p.skipNewlines()
		if p.peek().kind == tokRParen {
			p.next()
		} else if !p.streaming || p.peek().kind != tokEOF {
			p.errorf(lp.line, "expected ')'")
		}
		return inner, true
	case tokLBrack:
		return p.parseArray()
	case tokLBrace:
		return p.parseObject()
	default:
		p.errorf(tok.line, "unexpected token "+tok.text)
		return nil, false
	}
}

func (p *parser) parseCallArgs(line int) ([]Expr, bool) {
	if p.peek().kind != tokLParen {
		if p.streaming && p.peek().kind == tokEOF {
			return nil, true
		}
		p.errorf(line, "expected '('")
		return nil, false
	}
	p.next() // '('
	var args []Expr
	for {
		p.skipNewlines()
		k := p.peek().kind
		if k == tokRParen {
			p.next()
			return args, true
		}
		if k == tokEOF {
			if !p.streaming {
				p.errorf(line, "unclosed '(' in call")
			}
			return args, true
		}
		// Gracefully tolerate `argName: expr` if a model slips named syntax.
		if k == tokIdent && p.peekAt(1).kind == tokColon {
			p.next()
			p.next()
			p.skipNewlines()
			if p.streaming && p.peek().kind == tokEOF {
				return args, true
			}
		}
		arg, ok := p.parseExpr()
		if !ok {
			if p.streaming {
				return args, true
			}
			return nil, false
		}
		args = append(args, arg)
		p.skipNewlines()
		if p.peek().kind == tokComma {
			p.next()
			continue
		}
		if p.peek().kind == tokRParen {
			p.next()
			return args, true
		}
		if p.peek().kind == tokEOF {
			if !p.streaming {
				p.errorf(line, "unclosed '(' in call")
			}
			return args, true
		}
		p.errorf(p.peek().line, "expected ',' or ')' in call arguments")
		return args, true
	}
}

func (p *parser) parseArray() (Expr, bool) {
	lb := p.next() // '['
	var items []Expr
	for {
		p.skipNewlines()
		k := p.peek().kind
		if k == tokRBrack {
			p.next()
			return ArrayLit{Items: items}, true
		}
		if k == tokEOF {
			if !p.streaming {
				p.errorf(lb.line, "unclosed '['")
			}
			return ArrayLit{Items: items}, true
		}
		item, ok := p.parseExpr()
		if !ok {
			if p.streaming {
				return ArrayLit{Items: items}, true
			}
			return nil, false
		}
		items = append(items, item)
		p.skipNewlines()
		if p.peek().kind == tokComma {
			p.next()
			continue
		}
		if p.peek().kind == tokRBrack {
			p.next()
			return ArrayLit{Items: items}, true
		}
		if p.peek().kind == tokEOF {
			if !p.streaming {
				p.errorf(lb.line, "unclosed '['")
			}
			return ArrayLit{Items: items}, true
		}
		p.errorf(p.peek().line, "expected ',' or ']' in array")
		return ArrayLit{Items: items}, true
	}
}

func (p *parser) parseObject() (Expr, bool) {
	lb := p.next() // '{'
	var fields []ObjectField
	for {
		p.skipNewlines()
		k := p.peek().kind
		if k == tokRBrace {
			p.next()
			return ObjectLit{Fields: fields}, true
		}
		if k == tokEOF {
			if !p.streaming {
				p.errorf(lb.line, "unclosed '{'")
			}
			return ObjectLit{Fields: fields}, true
		}
		var key string
		switch k {
		case tokIdent, tokString:
			key = p.next().text
		case tokNumber:
			key = p.next().text
		default:
			if p.streaming {
				return ObjectLit{Fields: fields}, true
			}
			p.errorf(p.peek().line, "expected object field name")
			return nil, false
		}
		p.skipNewlines()
		if p.peek().kind != tokColon {
			if p.streaming && p.peek().kind == tokEOF {
				return ObjectLit{Fields: fields}, true
			}
			// Shorthand `{x}` -> `{x: x}`
			fields = append(fields, ObjectField{Key: key, Value: IdentExpr{Name: key}})
		} else {
			p.next() // ':'
			p.skipNewlines()
			if p.streaming && p.peek().kind == tokEOF {
				return ObjectLit{Fields: fields}, true
			}
			val, ok := p.parseExpr()
			if !ok {
				if p.streaming {
					return ObjectLit{Fields: fields}, true
				}
				return nil, false
			}
			fields = append(fields, ObjectField{Key: key, Value: val})
		}
		p.skipNewlines()
		if p.peek().kind == tokComma {
			p.next()
			continue
		}
		if p.peek().kind == tokRBrace {
			p.next()
			return ObjectLit{Fields: fields}, true
		}
		if p.peek().kind == tokEOF {
			if !p.streaming {
				p.errorf(lb.line, "unclosed '{'")
			}
			return ObjectLit{Fields: fields}, true
		}
		p.errorf(p.peek().line, "expected ',' or '}' in object")
		return ObjectLit{Fields: fields}, true
	}
}
