package parser

import (
	"go/token"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
)

// This file parses goty's own syntax.

// startsIfExpr reports whether an "if" where Go wants an operand begins an if
// expression. After the semicolon of a line break, as in the second line of
//
//	if x := f()
//	if x > 0 {
//
// it is more likely that the first statement is not finished.
func (p *parser) startsIfExpr() bool { return !p.newLine }

// parseIfExpr parses an if expression:
//
//	"if" [ SimpleStmt ";" ] Expression Branch "else" ( IfExpr | Branch )
//
// The parser calls it where Go wants an operand, so it is never confused with
// an if statement.
func (p *parser) parseIfExpr() *ast.IfExpr {
	defer decNestLev(incNestLev(p))

	if p.trace {
		defer un(trace(p, "IfExpr"))
	}

	p.goty = true
	defer func(lev int) { p.armLev = lev }(p.armLev)
	p.armLev = 0
	x := &ast.IfExpr{If: p.expect(token.IF)}
	x.Init, x.Cond = p.parseIfHeader()
	x.Then = p.parseBranch()

	if p.tok == token.SEMICOLON && p.lit == "\n" && p.elseFollows() {
		p.error(x.Then.End(), "the else of an if expression must be on the line of the } before it")
		p.next()
	}
	if p.tok != token.ELSE {
		p.error(x.Then.End(), "if expression must have an else")
		x.Else = &ast.BadExpr{From: x.Then.End(), To: x.Then.End()}
		return x
	}
	x.ElsePos = p.pos
	p.next()
	switch p.tok {
	case token.IF:
		x.Else = p.parseIfExpr()
	case token.LBRACE:
		x.Else = p.parseBranch()
	default:
		p.errorExpected(p.pos, "if expression or {")
		x.Else = &ast.BadExpr{From: p.pos, To: p.pos}
	}
	return x
}

// elseFollows reports whether the token after the current one is an "else".
func (p *parser) elseFollows() bool {
	for tok := range p.ahead {
		return tok == token.ELSE
	}
	return false
}

// ahead calls yield with the tokens after the current one, without comments,
// until it returns false or the file ends.
func (p *parser) ahead(yield func(tok token.Token, lit string) bool) {
	// Scanning ahead adds errors that the parser will get again.
	defer func(errors scanner.ErrorList) { p.errors = errors }(p.errors)
	s := p.scanner
	for {
		_, tok, lit := s.Scan()
		if tok != token.COMMENT && !yield(tok, lit) || tok == token.EOF {
			return
		}
	}
}

// parseBranch parses an expression in braces.
//
//	Branch = "{" Expression "}"
func (p *parser) parseBranch() *ast.Branch {
	if p.trace {
		defer un(trace(p, "Branch"))
	}

	if p.tok != token.LBRACE {
		p.errorExpected(p.pos, "'{'")
		return &ast.Branch{Lbrace: p.pos, X: &ast.BadExpr{From: p.pos, To: p.pos}}
	}
	b := &ast.Branch{Lbrace: p.pos}
	p.next()
	if p.tok == token.RBRACE {
		p.error(p.pos, "missing expression in {}")
		b.X = &ast.BadExpr{From: p.pos, To: p.pos}
		b.Rbrace = p.pos
		p.next()
		return b
	}

	prevLev := p.exprLev
	p.exprLev = 0 // the braces delimit composite literals too
	b.X = p.parseRhs()
	p.exprLev = prevLev

	if p.tok == token.SEMICOLON && p.lit == "\n" {
		p.next()
	}
	if p.tok != token.RBRACE {
		p.errorExpected(p.pos, "'}' after the expression of the branch")
		p.skipToRbrace()
	}
	if p.tok == token.RBRACE {
		b.Rbrace = p.pos
		p.next()
	}
	return b
}

// skipToRbrace advances to the "}" that closes the block the parser is in, to
// go on after an error in it. It stops before a token that starts a
// declaration at the top level of the file, which the block cannot hold.
func (p *parser) skipToRbrace() {
	depth := 0
	for p.tok != token.EOF {
		switch p.tok {
		case token.LBRACE:
			depth++
		case token.RBRACE:
			if depth == 0 {
				return
			}
			depth--
		default:
			if p.atDecl() {
				return
			}
		}
		p.next()
	}
}

// atDecl reports whether the current token seems to start a declaration at the
// top level of the file, which no expression can hold.
func (p *parser) atDecl() bool {
	switch p.tok {
	case token.FUNC, token.TYPE, token.IMPORT:
		return p.file.PositionFor(p.pos, false).Column == 1
	}
	return false
}

// atNextDecl reports whether the current token seems to start a declaration after
// an enum.
func (p *parser) atNextDecl() bool {
	switch p.tok {
	case token.CONST, token.VAR:
		return p.file.PositionFor(p.pos, false).Column == 1
	case token.IDENT:
		return p.file.PositionFor(p.pos, false).Column == 1 && p.startsEnum()
	case token.ILLEGAL:
		return p.file.PositionFor(p.pos, false).Column == 1 && p.isAttributes()
	}
	return p.atDecl()
}

// nextDecl goes on to the next declaration, after an error in an enum.
func (p *parser) nextDecl() {
	for p.tok != token.EOF && !p.atNextDecl() {
		p.next()
	}
}

// isQuestion reports whether the current token is a "?", for which go/token
// has no token.
func (p *parser) isQuestion() bool { return p.tok == token.ILLEGAL && p.lit == "?" }

// isCoalesce reports whether the current token is a "??", for which go/token
// has no token.
func (p *parser) isCoalesce() bool { return p.tok == token.ILLEGAL && p.lit == "??" }

// coalescePrec is the lowest precedence of the operators that bind more than
// "??", which does more than the comparisons.
const coalescePrec = 4

// parseCoalesce parses what follows x, the left operand of a "??":
//
//	"??" Expression
//
// In a ?? b ?? c, the right operand of the first one is b ?? c.
func (p *parser) parseCoalesce(x ast.Expr) *ast.CoalesceExpr {
	pos := p.pos
	p.next()
	return &ast.CoalesceExpr{X: x, OpPos: pos, Y: p.parseBinaryExpr(nil, coalescePrec)}
}

// isIs reports whether the current token is the operator "is", which is a name for
// go/token. After an operand, nothing in Go begins with a name, but for the
// constraint of a type parameter: see noIs.
func (p *parser) isIs() bool { return p.tok == token.IDENT && p.lit == "is" && p.canBeIs() }

// isIn is isIs for the operator "in".
func (p *parser) isIn() bool { return p.tok == token.IDENT && p.lit == "in" && p.canBeIs() }

// canBeIs reports whether "is" and "in" can be operators here.
func (p *parser) canBeIs() bool { return p.noIs == 0 || p.noIs != p.exprLev }

// startsIs reports whether the current token, where an expression can begin too, is the
// operator "is" or "in": what comes after it, on the same line, cannot be after a name.
func (p *parser) startsIs() bool {
	if p.isIs() || p.isIn() {
		for tok := range p.ahead {
			return tok == token.IDENT || p.lit == "in" && (tok.IsLiteral() || tok == token.LBRACK || startsSubject[tok])
		}
	}
	return false
}

// isPrec is the precedence of "is" and "in", that of the comparisons.
const isPrec = 3

// parseIs parses what follows x, the left operand of "is":
//
//	"is" Pattern
//
// The pattern is that of a variant of an enum.
func (p *parser) parseIs(x ast.Expr) *ast.IsExpr {
	if p.trace {
		defer un(trace(p, "Is"))
	}

	p.goty = true
	e := &ast.IsExpr{X: x, Is: p.pos}
	p.next()
	switch variant := p.look(); {
	case p.tok != token.IDENT && !p.tok.IsLiteral() && p.tok != token.LPAREN && p.tok != token.SUB:
		p.errorExpected(p.pos, "variant of an enum after is")
		e.Pattern = &ast.BadExpr{From: p.pos, To: p.pos}
	case variant.variant() != notTyped:
		e.Pattern = p.parseVariantPattern()
	default:
		e.Pattern = p.parseBinaryExpr(nil, isPrec+1)
	}
	return e
}

// parseIn parses what follows x, the left operand of "in":
//
//	"in" ( List | Expression )
func (p *parser) parseIn(x ast.Expr) *ast.InExpr {
	if p.trace {
		defer un(trace(p, "In"))
	}

	p.goty = true
	e := &ast.InExpr{X: x, In: p.pos}
	p.next()
	switch {
	case p.tok == token.LBRACK && p.startsList():
		e.Y = p.parseInList()
	case p.tok.IsLiteral() || p.tok == token.LPAREN || startsOperand[p.tok] || startsSubject[p.tok] || p.isString():
		e.Y = p.parseBinaryExpr(nil, isPrec+1)
	default:
		p.errorExpected(p.pos, "list, map, slice or array after in")
		e.Y = &ast.BadExpr{From: p.pos, To: p.pos}
	}
	return e
}

// startsList reports whether the current token, a "[" after "in", begins a list of values,
// and not the type of a composite literal, as []int{1, 2}: no type can come after a list.
func (p *parser) startsList() bool {
	l := p.look()
	depth := 0
	for l.tok != token.EOF {
		switch l.tok {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK, token.RBRACE:
			depth--
		case token.COMMA:
			if depth == 1 {
				return true
			}
		}
		if l.next(); depth == 0 {
			break
		}
	}
	switch l.tok {
	case token.IDENT:
		return l.lit == "is" || l.lit == "in"
	case token.ARROW, token.CHAN, token.FUNC, token.INTERFACE, token.LBRACK, token.LPAREN, token.MAP, token.MUL, token.STRUCT:
		return false
	}
	return true
}

// parseInList parses the values after "in":
//
//	List = "[" Expression { "," Expression } [ "," ] "]"
//
// If nothing closes it, somebody is writing it: it ends with the line.
func (p *parser) parseInList() *ast.ListExpr {
	if p.trace {
		defer un(trace(p, "InList"))
	}

	e := &ast.ListExpr{Lbrack: p.pos}
	isClosed := p.look().group()
	// next goes to the next token, and reports whether it is in the list.
	next := func() bool {
		if l := p.look(); !isClosed {
			if l.next(); l.tok == token.EOF || p.file.Line(l.pos) > p.file.Line(p.pos) {
				if p.tok == token.COMMA {
					e.Comma = p.pos
				}
				p.tok, p.lit = token.SEMICOLON, "\n"
				return false
			}
		}
		p.next()
		return p.tok != token.RBRACK && p.tok != token.EOF
	}

	if isClosed { // otherwise, what comes after it can be a block
		p.exprLev++
		defer func() { p.exprLev-- }()
	}
	for next() {
		e.Elts = append(e.Elts, p.parseRhs())
		if p.tok != token.COMMA && !isClosed || !p.atComma("list", token.RBRACK) {
			break
		}
	}
	if !isClosed && p.tok != token.RBRACK {
		p.errorExpected(p.pos, "']'")
		return e
	}
	if len(e.Elts) == 0 && p.tok == token.RBRACK {
		p.error(e.Lbrack, "the list after in is empty")
	}
	e.Rbrack = p.expectClosing(token.RBRACK, "list")
	return e
}

// endChains says to the TryExprs in x that have a selector after them that they
// skip up to the end of x.
func endChains(chains []*ast.TryExpr, x ast.Expr) {
	if t, ok := x.(*ast.TypeAssertExpr); ok && t.Type == nil {
		x = t.X // the .(type) is of the switch
	}
	for _, t := range chains {
		if x != t { // after a syntax error
			t.Chain = x
		}
	}
}

// checkAssertion reports an error if t, which a type assertion follows, is not
// for the error of a call.
func (p *parser) checkAssertion(t *ast.TryExpr) {
	if _, ok := ast.Unparen(t.X).(*ast.CallExpr); !ok {
		p.error(t.Question, "?. must come before a name, not before a type assertion")
	}
}

// parseTry parses what follows x, a call:
//
//	"?" [ Expression ]
//
// Before a selector, x can be any operand.
//
// The expression is the context. It begins with a name, a literal, "func" or
// "if", so that anything else after the "?" goes on with the expression that
// the call is in, as after any operand: f()?.x, f()? + 1, f()?[i]. The operator "is"
// does too, as in f()? is Shape.Circle: see startsIs.
//
// What begins with "func" is a function literal. The conversion func() string(x)
// cannot be there, because go/printer writes it as (func() string)(x), which would go
// on with the call.
func (p *parser) parseTry(x ast.Expr) *ast.TryExpr {
	if p.trace {
		defer un(trace(p, "Try"))
	}

	t := &ast.TryExpr{X: x, Question: p.pos}
	p.next()
	switch ast.Unparen(x).(type) {
	case *ast.CallExpr, *ast.BadExpr:
	default:
		if p.tok != token.PERIOD {
			p.error(t.Question, "? must come after a function call, or before a selector")
		}
	}
	if (p.tok.IsLiteral() || p.tok == token.FUNC || p.tok == token.IF || p.isString()) && !p.startsIs() {
		t.Context = p.parseExpr()
		if beginsWithFuncType(t.Context) {
			p.error(t.Context.Pos(), "the context of ? cannot begin with a function type")
		}
	}
	return t
}

// beginsWithFuncType reports whether the first token of x is the one of a function
// type that is not in a function literal.
func beginsWithFuncType(x ast.Expr) bool {
	begins := false
	ast.Inspect(x, func(n ast.Node) bool {
		if n == nil || n.Pos() != x.Pos() {
			return false
		}
		switch n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.FuncType:
			begins = true
			return false
		}
		return true
	})
	return begins
}

// isArrow reports whether the current token is a "=>", for which go/token has
// no token.
func (p *parser) isArrow() bool { return p.tok == token.ILLEGAL && p.lit == "=>" }

// startsMatch reports whether the current token, a name, begins a match
// expression. That is so if it is "match" and what follows, on the same line,
// cannot come after a name in Go: another name, a literal, "!" or a keyword.
// After a "(", it looks for a "{" after the ")" that closes it, which is only
// possible in Go in the header of a statement:
//
//	if match(x) {
//
// After a token that can be a binary operator, such as the "*" in
//
//	match *p {
//
// it looks for the arms.
//
// In match is Shape.Circle, and in match in list, it is a variable.
func (p *parser) startsMatch() bool {
	if p.lit != "match" {
		return false
	}
	if l := p.look(); p.canBeIs() {
		if l.next(); l.tok == token.IDENT && (l.lit == "is" || l.lit == "in") {
			isIn := l.lit == "in"
			switch l.next(); {
			case l.tok == token.IDENT, isIn && (l.tok.IsLiteral() || startsSubject[l.tok]):
				return false
			case isIn && (l.tok == token.LPAREN || startsOperand[l.tok]):
				return p.armsFollow()
			}
		}
	}
	for tok, lit := range p.ahead {
		switch {
		case tok.IsLiteral() || startsSubject[tok] || beginsString(tok, lit):
			return true
		case p.exprLev < 0:
			return false
		case tok == token.LPAREN:
			return p.braceFollows() || p.armsFollow()
		case startsOperand[tok]:
			return p.armsFollow()
		}
		return false
	}
	return false
}

// braceFollows reports whether there is a "{" after the parentheses that follow
// the current token.
func (p *parser) braceFollows() bool {
	depth, closed := 0, false
	for tok := range p.ahead {
		switch {
		case tok == token.LPAREN:
			depth++
		case tok == token.RPAREN:
			depth--
			closed = depth == 0
		case closed:
			return tok == token.LBRACE
		}
	}
	return false
}

// armsFollow reports whether there is a "=>" in the braces of an expression
// that follows the current token.
func (p *parser) armsFollow() bool {
	var open []token.Token
	for tok, lit := range p.ahead {
		switch tok {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			open = append(open, tok)
		case token.RPAREN, token.RBRACK, token.RBRACE:
			if len(open) == 0 {
				return false
			}
			open = open[:len(open)-1]
		case token.SEMICOLON, token.COMMA, token.COLON:
			if len(open) == 0 {
				return false
			}
		case token.ILLEGAL:
			switch n := len(open); {
			case lit == "=>" && n == 0:
				return false
			case lit == "=>" && n == 1 && open[0] != token.ILLEGAL:
				return open[0] == token.LBRACE
			case beginsString(tok, lit) && lit[len(lit)-1] == '{':
				open = append(open, tok)
			case n > 0 && open[n-1] == tok && goesOnWithString(tok, lit) && (lit == "" || lit[len(lit)-1] != '{'):
				open = open[:n-1]
			}
		}
	}
	return false
}

// startsOperand has the tokens that begin an operand, but can come after one
// too.
var startsOperand = map[token.Token]bool{
	token.ADD:    true,
	token.AND:    true,
	token.ARROW:  true,
	token.LBRACK: true,
	token.MUL:    true,
	token.SUB:    true,
	token.XOR:    true,
}

// startsSubject has the tokens, besides names and literals, that begin what is
// after "match" without parentheses.
var startsSubject = map[token.Token]bool{
	token.CHAN:      true,
	token.FUNC:      true,
	token.IF:        true,
	token.INTERFACE: true,
	token.MAP:       true,
	token.NOT:       true,
	token.STRUCT:    true,
}

// parseMatchExpr parses a match expression:
//
//	"match" Expression "{" { Arm ";" } "}"
//
// There can be a comma instead of a semicolon.
func (p *parser) parseMatchExpr() *ast.MatchExpr {
	defer decNestLev(incNestLev(p))

	if p.trace {
		defer un(trace(p, "MatchExpr"))
	}

	p.goty = true
	x := &ast.MatchExpr{Match: p.pos}
	p.next()

	defer func(lev, armLev int) { p.exprLev, p.armLev = lev, armLev }(p.exprLev, p.armLev)
	p.exprLev, p.armLev = -1, 0 // the brace after the expression does not go on with it
	x.X = p.parseRhs()
	if p.tok != token.LBRACE {
		p.errorExpected(p.pos, "'{' after the value to match")
		return x
	}
	x.Lbrace = p.pos
	p.next()

	p.exprLev = 0 // the braces delimit composite literals too
	for p.tok != token.RBRACE && p.tok != token.EOF && !p.atDecl() {
		x.Arms = append(x.Arms, p.parseArm())
	}
	if p.tok != token.RBRACE {
		p.errorExpected(p.pos, "'}' after the arms of match")
		return x
	}
	x.Rbrace = p.pos
	p.next()
	return x
}

// parseArm parses an arm of a match expression, and what separates it from the
// next one:
//
//	Arm = Pattern { "," Pattern } [ "if" Expression ] "=>" ( Expression | Block )
func (p *parser) parseArm() *ast.Arm {
	if p.trace {
		defer un(trace(p, "Arm"))
	}

	defer func(inRhs bool, armLev int) { p.inRhs, p.armLev = inRhs, armLev }(p.inRhs, p.armLev)
	p.inRhs = false
	p.armLev = p.exprLev + 2
	a := new(ast.Arm)
	for {
		if p.isArrow() || p.tok == token.IF || p.tok == token.SEMICOLON || p.tok == token.COMMA || p.tok == token.RBRACE {
			p.errorExpected(p.pos, "pattern")
			a.Patterns = append(a.Patterns, &ast.BadExpr{From: p.pos, To: p.pos})
			if p.tok == token.SEMICOLON || p.tok == token.RBRACE {
				a.X = &ast.BadExpr{From: p.pos, To: p.pos}
				p.endItem()
				return a
			}
		} else {
			a.Patterns = append(a.Patterns, p.parsePattern(len(a.Patterns) == 0))
		}
		if p.tok != token.COMMA {
			break
		}
		p.next()
	}
	if p.tok == token.IF {
		a.If = p.pos
		p.next()
		a.Guard = p.parseRhs()
	}
	if !p.isArrow() {
		p.errorExpected(p.pos, "'=>'")
		a.X = &ast.BadExpr{From: p.pos, To: p.pos}
		p.endItem()
		return a
	}
	a.Arrow = p.pos
	p.armLev = 0
	p.next()

	var took bool
	if a.X, a.Body, took = p.parseResult("an arm of match"); took {
		return a
	}
	if p.tok == token.SEMICOLON || p.tok == token.COMMA {
		p.next()
	} else if p.tok != token.RBRACE {
		p.errorExpected(p.pos, "';', newline or '}' after an arm of match")
		p.endItem()
	}
	return a
}

// parsePattern parses a pattern: an expression, or one in which some variables
// have their type after them, as parameters do:
//
//	Pattern  = Expression | Name "(" Data { "," Data } ")" | "(" Variable ")"
//	Data     = Pattern | Variable
//	Variable = identifier Type
//
// first tells whether it is the first one of its arm.
func (p *parser) parsePattern(first bool) ast.Expr {
	if !p.hasPatternVars(first) {
		return p.parseExpr()
	}
	if p.trace {
		defer un(trace(p, "Pattern"))
	}

	if p.tok != token.LPAREN {
		return p.parseVariantPattern()
	}
	lparen := p.pos
	p.next()
	vars := p.parsePatternData(true)
	rparen := p.expectClosing(token.RPAREN, "pattern")
	if len(vars) > 1 {
		p.error(vars[1].Pos(), "a value can have only one variable in a pattern")
	}
	for _, v := range vars {
		if v, ok := v.(*ast.PatternVar); ok {
			return &ast.ParenExpr{Lparen: lparen, X: v, Rparen: rparen}
		}
	}
	if len(vars) == 1 {
		p.error(lparen, "a variant in a pattern cannot be in parentheses")
	}
	return &ast.BadExpr{From: lparen, To: rparen}
}

// parseVariantPattern parses the name of a variant and its data.
func (p *parser) parseVariantPattern() ast.Expr {
	defer decNestLev(incNestLev(p))

	fun := ast.Expr(p.parseIdent())
	name := fun.(*ast.Ident)
	for p.tok == token.PERIOD || p.tok == token.LBRACK {
		if p.tok == token.LBRACK {
			fun = p.parseIndexOrSliceOrInstance(fun)
			continue
		}
		p.next()
		name = p.parseIdent()
		fun = &ast.SelectorExpr{X: fun, Sel: name}
	}
	if p.tok != token.LPAREN {
		return fun // there is an error between the brackets
	}
	x := &ast.CallExpr{Fun: fun, Lparen: p.pos}
	p.next()
	x.Args = p.parsePatternData(token.IsExported(name.Name))
	x.Rparen = p.expectClosing(token.RPAREN, "pattern")
	return x
}

// parsePatternData parses the data of a variant in a pattern, up to the ")".
// See hasPatternVars for products.
func (p *parser) parsePatternData(products bool) []ast.Expr {
	p.exprLev++
	defer func() { p.exprLev-- }()
	var list []ast.Expr
	for p.tok != token.RPAREN && p.tok != token.EOF {
		variable, variant, inner := p.look(), p.look(), p.look()
		switch {
		case inner.parens() == typed:
			lparen := p.pos
			p.next()
			vars := p.parsePatternData(true)
			p.error(lparen, "a pattern in another cannot be in parentheses")
			p.expectClosing(token.RPAREN, "pattern")
			list = append(list, vars...)
		case variable.variable(products) != notTyped:
			v := &ast.PatternVar{Name: p.parseIdent()}
			v.Type = p.parseType()
			list = append(list, v)
		case variant.variant() != notTyped:
			list = append(list, p.parseVariantPattern())
		default:
			list = append(list, p.parseExpr())
		}
		if p.isArrow() || !p.atComma("pattern", token.RPAREN) {
			break
		}
		p.next()
	}
	return list
}

// A patternVars says whether a pattern has variables with types.
type patternVars int

const (
	notTyped   patternVars = iota
	maybeTyped             // or else they are products of constants
	typed
)

// hasPatternVars reports whether the pattern that begins at the current token
// has variables with types. Those that have a "*" after the name, such as
//
//	Option.Some(p *User) => p.Name
//
// can be products of constants too. They are that if they could not be all the
// patterns that the arm has, or if they are the arguments of something whose
// name is not that of a variant.
func (p *parser) hasPatternVars(first bool) bool {
	l := p.look()
	var vars patternVars
	if l.tok == token.LPAREN {
		vars = l.parens()
	} else {
		vars = l.variant()
	}
	return vars == typed || vars == maybeTyped && first && (l.isArrow() || l.tok == token.IF)
}

// variant goes to the token after the variant of a pattern that begins at the
// current one, and reports whether there are variables with types in its data.
func (l *lookahead) variant() patternVars {
	if l.tok != token.IDENT {
		return notTyped
	}
	name := l.lit
	for l.next(); l.tok == token.PERIOD || l.tok == token.LBRACK; {
		if l.tok == token.LBRACK {
			if !l.group() {
				return notTyped
			}
			continue
		}
		if l.next(); l.tok != token.IDENT {
			return notTyped
		}
		name = l.lit
		l.next()
	}
	if l.tok != token.LPAREN {
		return notTyped
	}
	l.next()
	return l.data(token.IsExported(name))
}

// data goes to the token after the data of a variant that begin at the current
// one, and after the ")" that ends them. It reports whether there are variables
// with types in them.
func (l *lookahead) data(products bool) (vars patternVars) {
	for l.tok != token.RPAREN {
		if l.isArrow() {
			if vars != typed {
				return notTyped
			}
			return typed // somebody is writing it
		}
		start := *l
		v := l.variable(products)
		if v == notTyped {
			*l = start
			if v = l.parens(); v != typed {
				*l = start
				v = l.variant()
			}
			if !l.endsDatum() {
				v = notTyped
				*l = start
				if !l.skip() {
					return notTyped
				}
			}
		}
		if v == maybeTyped && !products {
			v = notTyped
		}
		vars = max(vars, v)
		if l.tok == token.COMMA {
			l.next()
		}
	}
	l.next()
	return vars
}

// parens goes to the token after the data in parentheses that begin at the
// current one, which are an error, and reports whether there are variables with
// types in them.
func (l *lookahead) parens() patternVars {
	if l.tok != token.LPAREN {
		return notTyped
	}
	l.next()
	return l.data(true)
}

// variable goes to the token after the variable with its type that begins at the
// current one, and reports whether there is one.
func (l *lookahead) variable(products bool) patternVars {
	if l.tok != token.IDENT {
		return notTyped
	}
	l.next()
	first := l.tok
	if after := *l; first == token.LPAREN || first == token.LBRACK && after.group() && (after.tok == token.LPAREN || after.tok == token.PERIOD) {
		return notTyped // a conversion, or a variant
	}
	switch {
	case !l.typ() || !l.endsDatum() || first == token.MUL && !products:
		return notTyped
	case first == token.MUL:
		return maybeTyped
	}
	return typed
}

// endsDatum reports whether the current token is after one of the data of a
// variant in a pattern. The arrow is while somebody writes it.
func (l *lookahead) endsDatum() bool {
	return l.tok == token.COMMA || l.tok == token.RPAREN || l.isArrow()
}

// skip goes to the comma or the ")" after the expression that begins at the
// current token. It reports whether there is one.
func (l *lookahead) skip() bool {
	for !l.endsDatum() {
		switch l.tok {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			if !l.group() {
				return false
			}
		case token.SEMICOLON, token.RBRACK, token.RBRACE, token.EOF:
			return false
		default:
			l.next()
		}
	}
	return true
}

// A lookahead goes over the tokens from the current one on, without changing
// where the parser is.
type lookahead struct {
	p        *parser
	s        scanner.Scanner
	pos      token.Pos
	tok      token.Token
	lit      string
	valueEnd bool // as in the parser
}

func (p *parser) look() *lookahead {
	return &lookahead{p, p.scanner, p.pos, p.tok, p.lit, p.valueEnd}
}

// next goes to the next token that is not a comment.
func (l *lookahead) next() {
	// Scanning ahead adds errors that the parser will get again.
	defer func(errors scanner.ErrorList) { l.p.errors = errors }(l.p.errors)
	for !l.valueEnd {
		level := l.s.ValueLevel()
		if l.pos, l.tok, l.lit = l.s.Scan(); l.p.valueLev > 0 && level == l.p.valueLev && goesOnWithString(l.tok, l.lit) {
			l.tok, l.valueEnd = token.EOF, true
		}
		if l.tok != token.COMMENT {
			return
		}
	}
}

func (l *lookahead) isArrow() bool { return l.tok == token.ILLEGAL && l.lit == "=>" }

// group goes to the token after the one that closes the parentheses, brackets
// or braces that the current token opens. It reports whether there is one.
func (l *lookahead) group() bool {
	closing := make([]token.Token, 0, 16)
	for l.tok != token.EOF {
		switch l.tok {
		case token.LPAREN:
			closing = append(closing, token.RPAREN)
		case token.LBRACK:
			closing = append(closing, token.RBRACK)
		case token.LBRACE:
			closing = append(closing, token.RBRACE)
		case token.RPAREN, token.RBRACK, token.RBRACE:
			if l.tok != closing[len(closing)-1] {
				return false
			}
			closing = closing[:len(closing)-1]
		}
		if l.next(); len(closing) == 0 {
			return true
		}
	}
	return false
}

// typ goes to the token after the type that begins at the current one. It
// reports whether there is one.
func (l *lookahead) typ() bool {
	switch tok := l.tok; tok {
	case token.IDENT:
		if l.next(); l.tok == token.PERIOD {
			if l.next(); l.tok != token.IDENT {
				return endsOperand(l.tok) || l.isArrow() // somebody is writing it
			}
			l.next()
		}
		return l.tok != token.LBRACK || l.group()
	case token.MUL:
		l.next()
		return l.typ()
	case token.LPAREN:
		if l.next(); !l.typ() || l.tok != token.RPAREN {
			return false
		}
		l.next()
		return true
	case token.LBRACK:
		return l.group() && l.typ()
	case token.MAP:
		l.next()
		return l.tok == token.LBRACK && l.group() && l.typ()
	case token.ARROW:
		if l.next(); l.tok != token.CHAN {
			return false
		}
		l.next()
		return l.typ()
	case token.CHAN:
		if l.next(); l.tok == token.ARROW {
			l.next()
		}
		return l.typ()
	case token.FUNC:
		if l.next(); l.tok != token.LPAREN || !l.group() {
			return false
		}
		switch l.tok {
		case token.IDENT, token.MUL, token.LPAREN, token.LBRACK, token.MAP, token.ARROW, token.CHAN, token.FUNC, token.STRUCT, token.INTERFACE:
			return l.results()
		}
		return true
	case token.STRUCT, token.INTERFACE:
		l.next()
		return l.tok == token.LBRACE && l.group()
	}
	return false
}

// results is typ for the results of a function, which can be several.
func (l *lookahead) results() bool {
	if l.tok == token.LPAREN {
		return l.group()
	}
	return l.typ()
}

// parseResult parses what is after the arrow of what, an arm of match or a
// lambda: an expression or a block. A statement without braces is an error. The
// statement can take the semicolon after it, which took reports.
func (p *parser) parseResult(what string) (x ast.Expr, body *ast.BlockStmt, took bool) {
	isStmt := false
	switch p.tok {
	case token.LBRACE:
		return nil, p.parseBlockStmt(), false
	case token.BREAK, token.CONST, token.CONTINUE, token.DEFER, token.FALLTHROUGH, token.FOR, token.GO, token.GOTO,
		token.RETURN, token.SELECT, token.SWITCH, token.TYPE, token.VAR:
		isStmt = true
	case token.IDENT:
		isStmt = p.startsErrdefer()
	}
	if isStmt {
		p.error(p.pos, "a statement in "+what+" must be in {}")
		pos := p.pos
		return nil, &ast.BlockStmt{Lbrace: pos, List: []ast.Stmt{p.parseStmt()}}, true
	}
	x = p.parseExpr()
	if s := p.parseRestOfStmt(x); s != nil {
		p.error(x.Pos(), "a statement in "+what+" must be in {}")
		return nil, &ast.BlockStmt{Lbrace: x.Pos(), List: []ast.Stmt{s}}, false
	}
	return x, nil, false
}

// endsOperand reports whether tok is for what there is around an operand, if it
// comes where a part of the operand is missing, as in "f(x => x.)". Somebody is
// writing it, and the editor needs to know the rest. The parser of Go goes on
// after the token.
func endsOperand(tok token.Token) bool {
	switch tok {
	case token.COLON, token.COMMA, token.LBRACE, token.RBRACE, token.RBRACK, token.RPAREN, token.SEMICOLON, token.EOF:
		return true
	}
	return false
}

// parseRestOfStmt parses what follows x if it is the beginning of a simple
// statement other than x alone. Otherwise it returns nil.
func (p *parser) parseRestOfStmt(x ast.Expr) ast.Stmt {
	pos, tok := p.pos, p.tok
	switch tok {
	case token.INC, token.DEC:
		p.next()
		return &ast.IncDecStmt{X: x, TokPos: pos, Tok: tok}
	case token.ARROW:
		p.next()
		return &ast.SendStmt{Chan: x, Arrow: pos, Value: p.parseRhs()}
	case token.DEFINE, token.ASSIGN, token.ADD_ASSIGN, token.SUB_ASSIGN, token.MUL_ASSIGN, token.QUO_ASSIGN,
		token.REM_ASSIGN, token.AND_ASSIGN, token.OR_ASSIGN, token.XOR_ASSIGN, token.SHL_ASSIGN, token.SHR_ASSIGN,
		token.AND_NOT_ASSIGN:
		p.next()
		return &ast.AssignStmt{Lhs: []ast.Expr{x}, TokPos: pos, Tok: tok, Rhs: []ast.Expr{p.parseRhs()}}
	}
	return nil
}

// endItem goes to the next item of a list in braces whose items end in a
// semicolon or a comma, after an error in one of them.
func (p *parser) endItem() {
	depth := 0
	for p.tok != token.EOF && !p.atDecl() {
		switch p.tok {
		case token.LBRACE, token.LBRACK, token.LPAREN:
			depth++
		case token.RBRACK, token.RPAREN:
			depth--
		case token.RBRACE:
			if depth <= 0 {
				return
			}
			depth--
		case token.SEMICOLON, token.COMMA:
			if depth <= 0 {
				p.next()
				return
			}
		}
		p.next()
	}
}

// inPattern reports whether the parser is in a pattern or the guard of an arm of
// match, where a "=>" ends them instead of being that of a lambda. Between
// parentheses, brackets or braces, where the parser has another exprLev, there
// can be lambdas. armLev is 0 where there is no pattern, and exprLev is at least
// -1.
func (p *parser) inPattern() bool { return p.armLev == p.exprLev+2 }

// startsLambda reports whether the current token, a "(", begins the parameters
// of a lambda: whether there is a "=>" after the ")" that closes it, or after
// the type that follows. It only looks for that if what follows the "(" can be
// parameters.
func (p *parser) startsLambda() bool {
	if p.inPattern() {
		return false
	}
	l := p.look()
	switch l.next(); l.tok {
	case token.RPAREN:
	case token.IDENT:
		if l.next(); !afterParam[l.tok] {
			return false
		}
	default:
		return false
	}
	l = p.look()
	return l.group() && (l.isArrow() || l.results() && l.isArrow())
}

// afterParam has the tokens that can come after the name of the first parameter
// of a lambda.
var afterParam = map[token.Token]bool{
	token.ARROW:     true,
	token.CHAN:      true,
	token.COMMA:     true,
	token.ELLIPSIS:  true,
	token.FUNC:      true,
	token.IDENT:     true,
	token.INTERFACE: true,
	token.LBRACK:    true,
	token.LPAREN:    true,
	token.MAP:       true,
	token.MUL:       true,
	token.RPAREN:    true,
	token.STRUCT:    true,
}

// parseLambdaParams parses the parameters of a lambda between parentheses, which
// can have no types.
func (p *parser) parseLambdaParams() *ast.FieldList {
	list := &ast.FieldList{Opening: p.pos}
	p.next()
	if p.tok != token.RPAREN {
		list.List = p.parseParameterList(nil, nil, token.RPAREN, true)
	}
	list.Closing = p.expect(token.RPAREN)
	for _, f := range list.List {
		if f.Names != nil {
			break // all have
		}
		// What looked like a type is a name.
		name, ok := f.Type.(*ast.Ident)
		if !ok {
			p.error(f.Type.Pos(), "a parameter of a lambda must have a name")
			name = &ast.Ident{NamePos: f.Type.Pos(), Name: "_"}
		}
		f.Names, f.Type = []*ast.Ident{name}, nil
	}
	return list
}

// parseDefault parses the default value of a parameter:
//
//	ParameterDecl = /* those of Go */ | identifier Type "=" Expression
//
// allowed tells whether the parameters can have some, and typed whether this one
// has a name and a type.
func (p *parser) parseDefault(allowed, typed bool) *ast.Default {
	p.goty = true
	d := &ast.Default{Assign: p.pos}
	switch {
	case !allowed:
		p.error(p.pos, "only the parameters of a declared function or method can have default values")
	case !typed:
		p.error(p.pos, "a default value must come after the name and the type of its parameter")
	}
	p.next()
	p.exprLev++
	d.Value = p.parseExpr()
	p.exprLev--
	return d
}

// parseFieldDefault parses the default value of a field with the given names:
//
//	FieldDecl = /* those of Go */ | identifier Type "=" Expression [ Tag ] [ Attributes ]
//
// The value begins on the line of the "=", so that what is on the next one is another
// field while somebody writes it.
func (p *parser) parseFieldDefault(names []*ast.Ident) *ast.Default {
	p.goty = true
	d := &ast.Default{Assign: p.pos}
	switch len(names) {
	case 0:
		p.error(p.pos, "a default value must come after the name and the type of its field")
	case 1:
	default:
		p.error(p.pos, "a default value is for one field, which needs its own type")
	}
	p.next()
	if p.lineFor(p.pos) > p.lineFor(d.Assign) {
		p.error(d.Assign+1, "missing the default value, which must be on the line of the '='")
		switch p.tok {
		case token.INT, token.FLOAT, token.IMAG, token.CHAR, token.STRING, token.ADD, token.SUB, token.NOT, token.XOR:
			// It is there: no field begins with it.
		default:
			end := d.Assign + 1
			for c := p.src[p.file.Offset(end):]; len(c) > 0 && (c[0] == ' ' || c[0] == '\t'); c = c[1:] {
				end++
			}
			d.Value = &ast.BadExpr{From: end, To: end}
			return d
		}
	}
	defer func(lev int, inField bool) { p.exprLev, p.inField = lev, inField }(p.exprLev, p.inField)
	p.exprLev = 0 // the field is in braces
	p.inField = true
	d.Value = p.parseRhs()
	return d
}

// checkFieldEnd reports what follows a field in the wrong order.
func (p *parser) checkFieldEnd(def *ast.Default, tag *ast.BasicLit, attrs *ast.Attributes) {
	switch {
	case p.tok == token.ASSIGN && def == nil && (tag != nil || attrs != nil):
		what := "its tag"
		if attrs != nil {
			what = "its attributes"
		}
		p.error(p.pos, "the default value of a field must come before "+what)
	case p.tok == token.STRING && tag == nil && attrs != nil:
		p.error(p.pos, "the tag of a field must come before its attributes")
	case p.isAttributes():
		p.error(p.pos, "all the attributes of a field must be in one list: @[a, b]")
	default:
		return
	}
	for p.tok != token.SEMICOLON && p.tok != token.RBRACE && p.tok != token.EOF {
		p.next()
	}
}

// isAttributes reports whether the current token begins a list of attributes.
func (p *parser) isAttributes() bool { return p.tok == token.ILLEGAL && p.lit == "@[" }

// attributesPlace tells where attributes have to be.
const attributesPlace = "before an enum, or after a field or a variant, on its line"

// misplacedAttributes parses the lists of attributes that begin at the current token,
// where there cannot be any. where tells where they have to be.
func (p *parser) misplacedAttributes(where string) {
	for p.isAttributes() {
		p.error(p.pos, "attributes must come "+where)
		p.parseAttributes()
		if p.tok == token.SEMICOLON {
			p.next()
		}
	}
}

// parseAttributes parses a list of attributes:
//
//	Attributes = "@[" Attribute { "," Attribute } [ "," ] "]"
//	Attribute  = identifier [ ":" Expression ]
func (p *parser) parseAttributes() *ast.Attributes {
	if p.trace {
		defer un(trace(p, "Attributes"))
	}

	list := &ast.Attributes{At: p.pos}
	p.next()
	p.exprLev++
	for p.tok == token.IDENT && !p.startsEnum() {
		a := &ast.Attribute{Name: p.parseIdent()}
		list.List = append(list.List, a)
		if p.tok == token.COLON {
			a.Colon = p.pos
			p.next()
			a.Value = p.parseRhs()
		}
		if p.tok != token.COMMA {
			break
		}
		p.next()
	}
	p.exprLev--
	switch {
	case p.tok == token.RBRACK:
		if len(list.List) == 0 {
			p.error(p.pos, "missing the name of an attribute")
		}
	case p.tok == token.SEMICOLON && p.lit == "\n":
		p.error(p.pos, "missing ',' or ] before newline in a list of attributes")
	case len(list.List) == 0:
		p.errorExpected(p.pos, "name of an attribute")
	default:
		p.errorExpected(p.pos, "',' or ] in a list of attributes")
	}
	for p.tok != token.RBRACK {
		if p.tok == token.SEMICOLON || p.tok == token.RBRACE || p.tok == token.EOF || p.tok == token.IDENT && p.startsEnum() {
			return list
		}
		p.next()
	}
	list.Rbrack = p.pos
	p.next()
	return list
}

// parseLambda parses the rest of a lambda with the given parameters:
//
//	Lambda = ( identifier | Parameters [ Result ] ) "=>" ( Expression | Block )
func (p *parser) parseLambda(params *ast.FieldList) *ast.LambdaExpr {
	defer decNestLev(incNestLev(p))

	if p.trace {
		defer un(trace(p, "Lambda"))
	}

	p.goty = true
	x := &ast.LambdaExpr{Params: params}
	if params.Opening.IsValid() && !p.isArrow() {
		x.Results = p.parseParameters(true)
	}
	if r := x.Results; r != nil {
		switch {
		case len(r.List) == 0:
			p.error(r.Opening, "a lambda without results cannot have ()")
			x.Results = nil
		case len(params.List) > 0 && params.List[0].Type == nil:
			p.error(params.List[0].End(), "the parameters of a lambda must have types if its results have")
		}
	}
	x.Arrow = p.pos
	if !p.isArrow() { // after an error in the parameters
		p.errorExpected(p.pos, "'=>'")
		x.X = &ast.BadExpr{From: p.pos, To: p.pos}
		return x
	}
	defer func(inRhs bool) { p.inRhs = inRhs }(p.inRhs)
	p.inRhs = false // for the error of an assignment
	p.next()
	if p.tok == token.LBRACE {
		p.exprLev++
		defer func() { p.exprLev-- }()
	}
	x.X, x.Body, _ = p.parseResult("a lambda")
	return x
}

// parseEnumAttributes parses the attributes at the current token, and the declaration
// of the enum that they are for. It returns nil, after reporting an error, if there is
// none.
func (p *parser) parseEnumAttributes() ast.Decl {
	p.goty = true
	doc := p.leadComment
	attrs := p.parseAttributes()
	for p.isAttributes() || p.tok == token.SEMICOLON && p.lit == "\n" {
		if p.isAttributes() {
			p.error(p.pos, "all the attributes of an enum must be in one list: @[a, b]")
			p.parseAttributes()
			continue
		}
		p.next()
	}
	if p.tok != token.IDENT || p.lit != "enum" {
		p.error(attrs.Pos(), "attributes must come "+attributesPlace)
		if p.tok == token.SEMICOLON {
			p.next()
		}
		return nil
	}
	if doc == nil {
		doc = p.leadComment
	}
	d := p.parseEnumDecl()
	d.Doc = doc
	d.Attrs = attrs
	return d
}

// parseEnumDecl parses the declaration of an enum, after its attributes:
//
//	[ Attributes ] "enum" identifier [ TypeParameters ] [ Type ] "{" Variant { sep Variant } [ sep ] "}" ";"
//
// sep is a comma or a semicolon.
func (p *parser) parseEnumDecl() *ast.EnumDecl {
	if p.trace {
		defer un(trace(p, "EnumDecl"))
	}

	p.goty = true
	d := &ast.EnumDecl{Doc: p.leadComment, Enum: p.pos}
	p.next()
	d.Name = p.parseIdent()
	if p.tok == token.LBRACK {
		d.TypeParams = p.parseTypeParameters()
	}
	if p.tok != token.LBRACE && p.tok != token.SEMICOLON {
		d.Type = p.parseType()
	}
	if p.tok != token.LBRACE {
		p.errorExpected(p.pos, "'{' before the variants")
		p.nextDecl()
		return d
	}
	d.Lbrace = p.pos
	p.next()
	if p.tok == token.RBRACE {
		p.error(d.Lbrace, "an enum must have variants")
	}
	p.misplacedAttributes("after the variant, on its line")
	for p.tok != token.RBRACE && p.tok != token.EOF && !p.atNextDecl() {
		d.Variants = append(d.Variants, p.parseVariant())
		if !p.atNextDecl() {
			p.misplacedAttributes("after the variant, on its line")
		}
	}
	if p.tok != token.RBRACE {
		p.errorExpected(p.pos, "'}' after the variants")
		p.nextDecl()
		return d
	}
	d.Rbrace = p.pos
	p.next()
	p.expectSemi()
	return d
}

// parseVariant parses a variant of an enum, and what separates it from the next
// one:
//
//	Variant = identifier [ Parameters | "=" Expression ] [ Attributes ]
func (p *parser) parseVariant() *ast.Variant {
	if p.trace {
		defer un(trace(p, "Variant"))
	}

	if p.tok == token.IDENT && p.lit == "_" {
		p.error(p.pos, "a variant must have a name")
	}
	v := &ast.Variant{Doc: p.leadComment, Name: p.parseIdent()}
	if p.tok == token.LPAREN {
		v.Params = p.parseData()
	}
	if p.tok == token.ASSIGN {
		v.Assign = p.pos
		p.next()
		v.Value = p.parseRhs()
		if v.Params != nil {
			p.error(v.Assign, "a variant with data cannot have a value")
		}
	}
	if p.isAttributes() {
		v.Attrs = p.parseAttributes()
	}
	switch {
	case p.isAttributes():
		p.error(p.pos, "all the attributes of a variant must be in one list: @[a, b]")
		p.endItem()
		return v
	case p.tok == token.ASSIGN && v.Attrs != nil:
		p.error(p.pos, "the value of a variant must come before its attributes")
		p.endItem()
		return v
	}
	switch p.tok {
	case token.SEMICOLON, token.COMMA:
		// As in expectSemi.
		v.Comment = p.lineComment
		explicit := p.lit != "\n"
		p.next()
		if explicit {
			v.Comment = p.lineComment
		}
	case token.RBRACE:
	default:
		p.errorExpected(p.pos, "',', newline or '}' after a variant")
		p.endItem()
	}
	return v
}

// parseData parses the data of a variant, which looks like the parameters of a
// function but must have names.
func (p *parser) parseData() *ast.FieldList {
	list := &ast.FieldList{Opening: p.pos}
	p.next()
	if p.tok != token.RPAREN {
		p.data = true
		list.List = p.parseParameterList(nil, nil, token.RPAREN, false)
		p.data = false
	}
	if p.dataEnds() {
		p.errorExpected(p.pos, "')' after the data of the variant")
	} else {
		list.Closing = p.expect(token.RPAREN)
	}
	switch {
	case len(list.List) == 0:
		if list.Closing.IsValid() {
			p.error(list.Opening, "a variant without data cannot have ()")
		}
		return nil
	case list.List[0].Names == nil:
		p.error(list.List[0].Pos(), "the data of a variant must have names")
		return nil
	}
	return list
}

// dataEnds reports whether the data of a variant ends before the current token
// without its closing parenthesis. What comes next are the other variants.
func (p *parser) dataEnds() bool {
	if p.tok == token.SEMICOLON && p.lit == "\n" {
		for tok := range p.ahead {
			return tok != token.RPAREN // what is missing there is a comma
		}
	}
	return p.tok == token.RBRACE || p.tok == token.EOF || p.atNextDecl()
}

// startsEnum reports whether the current token, at the beginning of a
// statement, begins the declaration of an enum.
func (p *parser) startsEnum() bool {
	if p.lit != "enum" {
		return false
	}
	for tok := range p.ahead {
		return tok == token.IDENT
	}
	return false
}

// parseLocalEnum parses the declaration of an enum inside a function, which is
// an error.
func (p *parser) parseLocalEnum() ast.Stmt {
	p.error(p.pos, "enums can only be declared outside functions")
	d := p.parseEnumDecl()
	return &ast.BadStmt{From: d.Pos(), To: d.End()}
}

// parseLocalAttributes parses attributes at the beginning of a statement, which are an
// error, and the enum that they are for, if there is one.
func (p *parser) parseLocalAttributes() ast.Stmt {
	attrs := p.parseAttributes()
	if p.tok == token.SEMICOLON && p.lit == "\n" {
		p.next()
	}
	if p.tok == token.IDENT && p.startsEnum() {
		return p.parseLocalEnum()
	}
	p.error(attrs.Pos(), "attributes must come "+attributesPlace)
	return &ast.BadStmt{From: attrs.Pos(), To: attrs.End()}
}

// lambda resolves the names in a lambda.
func (r *resolver) lambda(x *ast.LambdaExpr) {
	r.openScope(x.Pos())
	defer r.closeScope()
	r.resolveList(x.Params)
	if x.Results != nil {
		r.resolveList(x.Results)
		r.declareList(x.Results, ast.Var)
	}
	r.declareList(x.Params, ast.Var)
	if x.Body != nil {
		r.walkBody(x.Body)
	} else {
		ast.Walk(r, x.X)
	}
}

// enumDecl resolves the names in the declaration of an enum.
func (r *resolver) enumDecl(d *ast.EnumDecl) {
	r.declare(d, nil, r.topScope, ast.Typ, d.Name)
	r.openScope(d.Pos())
	defer r.closeScope()
	if d.TypeParams != nil {
		r.walkTParams(d.TypeParams)
	}
	if d.Type != nil {
		ast.Walk(r, d.Type)
	}
	for _, v := range d.Variants {
		if v.Params != nil {
			r.resolveList(v.Params)
		}
		if v.Value != nil {
			ast.Walk(r, v.Value)
		}
	}
}

// beginsString reports whether a token is the beginning of a string with values
// inside, or all of it. See package scanner.
func beginsString(tok token.Token, lit string) bool {
	return tok == token.ILLEGAL && len(lit) > 1 && lit[0] == '$'
}

// goesOnWithString reports whether a token is what a string with values inside
// has after one of them.
func goesOnWithString(tok token.Token, lit string) bool {
	return tok == token.ILLEGAL && (lit == "" || lit[0] == '}' || lit[0] == ':' || lit[0] == '"')
}

// isString reports whether a string with values inside begins at the current
// token.
//
// While the parser is in a value of a string, the token after it, which goes on
// with the string, is like the end of the file: p.tok is token.EOF, and stays
// so. Whatever is wrong in the value, the rest of the string is in its place.
// Then p.valueEnd is set. p.valueLev is the level of the value in the scanner, or
// 0 outside strings.
func (p *parser) isString() bool { return beginsString(p.tok, p.lit) }

// foundInString says what the token after a value in a string is.
func (p *parser) foundInString() string {
	if p.lit == "" {
		return "the end of the line"
	}
	return "'" + p.lit[:1] + "'"
}

// parseString parses a string with values inside:
//
//	String = "$" ( '"' { text | Value } '"' | "`" { text | Value } "`" )
//	Value  = "{" Expression [ ":" format ] "}"
func (p *parser) parseString() *ast.StringExpr {
	defer decNestLev(incNestLev(p))

	if p.trace {
		defer un(trace(p, "String"))
	}

	x := &ast.StringExpr{Dollar: p.pos}
	end := p.pos + token.Pos(len(p.lit))
	for p.scanner.OpensValue() {
		v := &ast.StringValue{Lbrace: end - 1}
		v.X = p.parseStringValue(v.Lbrace)
		x.Values = append(x.Values, v)
		switch {
		case strings.HasPrefix(p.lit, "}"):
			v.Rbrace = p.pos
		case strings.HasPrefix(p.lit, ":"):
			v.Colon = p.pos
			v.Format = p.lit[1:]
			if i := strings.IndexByte(p.lit, '}'); i > 0 {
				v.Format = p.lit[1:i]
				v.Rbrace = p.pos + token.Pos(i)
				p.checkFormat(v)
			}
		}
		end = p.pos + token.Pos(len(p.lit))
	}
	if p.text == "" {
		p.text = string(p.src) // once, as a string can have many others in it
	}
	x.Text = p.text[p.file.Offset(x.Dollar):p.file.Offset(end)]
	p.next()
	return x
}

// parseStringValue parses the expression after the brace of a string, and goes to
// the token after it, which goes on with the string.
func (p *parser) parseStringValue(lbrace token.Pos) (x ast.Expr) {
	defer func(exprLev, armLev, valueLev int) {
		p.exprLev, p.armLev, p.valueLev = exprLev, armLev, valueLev
	}(p.exprLev, p.armLev, p.valueLev)
	p.exprLev, p.armLev, p.valueLev = 0, 0, p.scanner.ValueLevel()
	p.next()
	if p.valueEnd {
		if p.lit != "" {
			p.error(lbrace, "expected a value in the braces of a string: a brace is written {{")
		}
		x = &ast.BadExpr{From: p.pos, To: p.pos}
	} else if x = p.parseRhs(); !p.valueEnd {
		p.errorExpected(p.pos, "'}' after a value in a string")
	}
	for !p.valueEnd && p.tok != token.EOF {
		p.next()
	}
	p.tok, p.valueEnd = token.ILLEGAL, false
	return x
}

// checkFormat checks the format of a value in a string.
func (p *parser) checkFormat(v *ast.StringValue) {
	verb, ok := v.Verb()
	if !ok {
		p.error(v.Colon+1, "the format of a value in a string is as those of package fmt, without the %, such as .2f or 5d")
	} else if strings.HasSuffix(verb, "w") {
		p.error(v.Colon+1, "a value in a string cannot have the format w: only fmt.Errorf has it")
	}
}

// parseArgName parses the value of the last argument of list if what there is of it is
// its name:
//
//	ArgName = identifier ":" Expression
//
// names has those of the arguments before it, or nil if they have none. It returns
// them with the one of this argument.
func (p *parser) parseArgName(list []ast.Expr, names []*ast.ArgName) []*ast.ArgName {
	i := len(list) - 1
	if p.tok != token.COLON {
		if names != nil {
			p.error(list[i].Pos(), "an argument without a name cannot come after one with a name")
			names = append(names, nil)
		}
		return names
	}
	p.goty = true
	name, ok := list[i].(*ast.Ident)
	if !ok {
		p.error(list[i].Pos(), "what comes before the : of an argument must be the name of a parameter")
	}
	colon := p.pos
	p.next()
	if p.tok == token.COMMA || p.tok == token.RPAREN {
		p.error(p.pos, "missing the value of the argument")
		list[i] = &ast.BadExpr{From: p.pos, To: p.pos}
	} else {
		list[i] = p.parseRhs()
	}
	if !ok {
		if names != nil {
			names = append(names, nil)
		}
		return names
	}
	for len(names) < i {
		names = append(names, nil)
	}
	return append(names, &ast.ArgName{Name: name, Colon: colon})
}

// startsErrdefer reports whether the current token, a name at the beginning of a
// statement, begins one such as "errdefer f.Close()". After a name, Go has nothing that
// begins with another one, or with "func".
func (p *parser) startsErrdefer() bool {
	if p.lit != errdefer {
		return false
	}
	for tok := range p.ahead {
		switch tok {
		case token.IDENT, token.INT, token.FLOAT, token.IMAG, token.CHAR, token.STRING,
			token.FUNC, token.STRUCT, token.MAP, token.CHAN, token.INTERFACE:
			return true
		}
		return false
	}
	return false
}

const errdefer = "errdefer"

// parseErrdefer parses a deferred call for when the function returns an error:
//
//	ErrdeferStmt = "errdefer" Expression
func (p *parser) parseErrdefer() ast.Stmt {
	if p.trace {
		defer un(trace(p, "ErrdeferStmt"))
	}

	p.goty = true
	pos := p.pos
	p.next()
	call := p.parseCallExpr(errdefer)
	p.expectSemi()
	if call == nil {
		return &ast.BadStmt{From: pos, To: pos + token.Pos(len(errdefer))}
	}
	return &ast.DeferStmt{Defer: pos, Call: call, OnError: true}
}

const assertWord = "assert"

// startsAssert reports whether the current token, a name at the beginning of a
// statement, begins one such as "assert a == b": what comes after it cannot be there in
// Go. See asserted for the others.
func (p *parser) startsAssert() bool {
	if p.lit != assertWord {
		return false
	}
	l := p.look()
	switch l.next(); l.tok {
	case token.IDENT, token.INT, token.FLOAT, token.IMAG, token.CHAR, token.STRING,
		token.FUNC, token.STRUCT, token.MAP, token.CHAN, token.INTERFACE, token.NOT, token.IF:
		return true
	case token.LBRACK: // assert [2]int{1, 2} == a
		array := *l
		if l.next(); l.tok == token.RBRACK || l.tok == token.ELLIPSIS {
			return true
		}
		if !array.group() {
			return false
		}
		switch array.tok { // what comes after an index cannot begin with a name
		case token.IDENT, token.FUNC, token.STRUCT, token.MAP, token.CHAN, token.INTERFACE:
			return true
		}
		return false
	}
	return beginsString(l.tok, l.lit)
}

// parseAssert parses a condition that has to be true in a test:
//
//	AssertStmt = "assert" Expression [ "," Expression ]
func (p *parser) parseAssert() ast.Stmt {
	if p.trace {
		defer un(trace(p, "AssertStmt"))
	}

	p.goty = true
	s := &ast.AssertStmt{Assert: p.pos}
	p.next()
	s.Cond = p.parseRhs()
	if p.tok == token.COMMA {
		p.next()
		s.Message = p.parseRhs()
	}
	p.expectSemi()
	return s
}

// asserted returns the assertion that the expressions of list, parsed as a statement of
// Go, are, or nil. After "assert", a condition that begins with an operator or with a
// parenthesis is an expression for Go's parser too, but its compiler never takes it as a
// statement:
//
//	assert *p == 1           // (assert * p) == 1
//	assert (a || b) && c     // assert(a || b) && c
//	assert (a).b             // assert(a).b
//	assert (a || b), "text"
func (p *parser) asserted(list []ast.Expr) ast.Stmt {
	if len(list) > 2 || p.tok != token.SEMICOLON && p.tok != token.RBRACE && p.tok != token.EOF {
		return nil
	}
	switch list[0].(type) {
	case *ast.BinaryExpr, *ast.IsExpr, *ast.InExpr, *ast.CoalesceExpr, *ast.SelectorExpr, *ast.IndexExpr, *ast.TypeAssertExpr:
	default:
		if len(list) == 1 {
			return nil
		}
	}
	s := &ast.AssertStmt{Assert: list[0].Pos(), Cond: p.without(assertWord, list[0])}
	if s.Cond == nil {
		return nil
	}
	if len(list) == 2 {
		s.Message = list[1]
	}
	p.goty = true
	return s
}

// without returns x without word, the name that it begins with, or nil if it does not or
// the rest is not an expression, as in word(a, b) or word(a,).
func (p *parser) without(word string, x ast.Expr) ast.Expr {
	isWord := func(x ast.Expr) bool {
		id, ok := x.(*ast.Ident)
		return ok && id.Name == word
	}
	set := func(x *ast.Expr) bool {
		y := p.without(word, *x)
		if y != nil {
			*x = y
		}
		return y != nil
	}
	ok := false
	switch e := x.(type) {
	case *ast.BinaryExpr:
		if !isWord(e.X) {
			ok = set(&e.X)
			break
		}
		switch e.Op {
		case token.ADD, token.SUB, token.MUL, token.AND, token.XOR:
			return unary(e.OpPos, e.Op, e.Y)
		}
	case *ast.IsExpr:
		ok = set(&e.X)
	case *ast.InExpr:
		ok = set(&e.X)
	case *ast.CoalesceExpr:
		ok = set(&e.X)
	case *ast.TryExpr:
		ok = set(&e.X)
	case *ast.SelectorExpr:
		ok = set(&e.X)
	case *ast.IndexExpr:
		ok = set(&e.X)
	case *ast.IndexListExpr:
		ok = set(&e.X)
	case *ast.SliceExpr:
		ok = set(&e.X)
	case *ast.TypeAssertExpr:
		ok = set(&e.X)
	case *ast.CallExpr:
		if isWord(e.Fun) {
			if len(e.Args) == 1 && e.Names == nil && !e.Ellipsis.IsValid() && !p.commas[e.Rparen] {
				return &ast.ParenExpr{Lparen: e.Lparen, X: e.Args[0], Rparen: e.Rparen}
			}
			return nil
		}
		ok = set(&e.Fun)
	}
	if !ok {
		return nil
	}
	return x
}

// unsureStmt returns the statement of goty that the expression in list is, after a word
// that can be a name too, or nil. This is also a call in Go:
//
//	errdefer (f)()     // errdefer(f)()
//	assert (a == b)    // assert(a == b)
//	assert (a).b()     // assert(a).b()
//
// What decides is whether something has that name there, so the statement has both.
func (p *parser) unsureStmt(list []ast.Expr) ast.Stmt {
	if len(list) != 1 || p.tok != token.SEMICOLON && p.tok != token.RBRACE && p.tok != token.EOF ||
		strings.HasSuffix(p.file.Name(), ".go") {
		return nil
	}
	x := list[0]
	pos := x.Pos()
	if base := ast.CallOf(errdefer, x); base != nil && !p.commas[base.Rparen] {
		p.unsure = true
		if call, ok := x.(*ast.CallExpr); ok && call != base {
			asGo := &ast.ExprStmt{X: copyTo(base, x)}
			return &ast.DeferStmt{Defer: pos, Call: p.without(errdefer, x).(*ast.CallExpr), OnError: true, AsGo: asGo}
		}
		return nil // the type checker tells what is wrong
	}
	if base := ast.CallOf(assertWord, x); base != nil && !p.commas[base.Rparen] {
		p.unsure = true
		asGo := &ast.ExprStmt{X: copyTo(base, x)}
		return &ast.AssertStmt{Assert: pos, Cond: p.without(assertWord, x), AsGo: asGo}
	}
	return nil
}

// copyTo returns a copy of the expression x that begins with base, with the same arguments.
func copyTo(base *ast.CallExpr, x ast.Expr) ast.Expr {
	copies := make(map[ast.Expr]ast.Expr)
	var tries []*ast.TryExpr
	var visit func(x ast.Expr) ast.Expr
	visit = func(x ast.Expr) ast.Expr {
		y := x
		switch e := x.(type) {
		case *ast.CallExpr:
			c := *e
			if e != base {
				c.Fun = visit(e.Fun)
			}
			y = &c
		case *ast.IndexExpr:
			c := *e
			c.X = visit(e.X)
			y = &c
		case *ast.IndexListExpr:
			c := *e
			c.X = visit(e.X)
			y = &c
		case *ast.SelectorExpr:
			c := *e
			c.X = visit(e.X)
			y = &c
		case *ast.SliceExpr:
			c := *e
			c.X = visit(e.X)
			y = &c
		case *ast.TryExpr:
			c := *e
			c.X = visit(e.X)
			tries = append(tries, &c)
			y = &c
		case *ast.TypeAssertExpr:
			c := *e
			c.X = visit(e.X)
			y = &c
		}
		copies[x] = y
		return y
	}
	y := visit(x)
	for _, t := range tries {
		if c := copies[t.Chain]; c != nil {
			t.Chain = c
		}
	}
	return y
}

// unary returns the expression that begins with the operator op, at pos, and goes on
// with x, whose own operators bind less.
func unary(pos token.Pos, op token.Token, x ast.Expr) ast.Expr {
	if b, ok := x.(*ast.BinaryExpr); ok {
		b.X = unary(pos, op, b.X)
		return b
	}
	if op == token.MUL {
		return &ast.StarExpr{Star: pos, X: x}
	}
	return &ast.UnaryExpr{OpPos: pos, Op: op, X: x}
}
