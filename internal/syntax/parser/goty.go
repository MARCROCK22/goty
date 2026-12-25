package parser

import (
	"bytes"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"unicode"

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
	tok, _ := p.peek()
	return tok == token.ELSE
}

// peek returns the token after the current one, without comments.
func (p *parser) peek() (tok token.Token, lit string) {
	// Scanning ahead adds errors that the parser will get again.
	defer func(errors scanner.ErrorList) { p.errors = errors }(p.errors)
	s := p.scanner
	for tok = token.COMMENT; tok == token.COMMENT; {
		_, tok, lit = s.Scan()
	}
	return tok, lit
}

// peek2 is peek for the token after the next one.
func (p *parser) peek2() (tok token.Token, lit string) {
	defer func(errors scanner.ErrorList) { p.errors = errors }(p.errors)
	s := p.scanner
	for range 2 {
		for tok = token.COMMENT; tok == token.COMMENT; {
			_, tok, lit = s.Scan()
		}
	}
	return tok, lit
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
	case token.ILLEGAL:
		return p.file.PositionFor(p.pos, false).Column == 1 && (p.isAttributes() || p.isKeyword("enum"))
	}
	return p.atDecl()
}

// nextDecl goes on to the next declaration, after an error in an enum.
func (p *parser) nextDecl() {
	for p.tok != token.EOF && !p.atNextDecl() {
		p.next()
	}
}

// isKeyword reports whether the current token is word, a keyword of goty, for which go/token
// has no token.
func (p *parser) isKeyword(word string) bool { return p.tok == token.ILLEGAL && p.lit == word }

// atKeyword reports whether the current token is a keyword of goty.
func (p *parser) atKeyword() bool { return p.tok == token.ILLEGAL && scanner.IsKeyword(p.lit) }

// atStart reports whether the current token is a keyword of goty that begins one of the
// things that the tokens of to do, those of advance.
func (p *parser) atStart(to map[token.Token]bool) bool {
	return to[token.TYPE] && p.isKeyword("enum") ||
		to[token.DEFER] && (p.isKeyword("assert") || p.isKeyword("errdefer") || p.isKeyword("match") || p.isKeyword("use"))
}

// isBadName reports whether the current token, which is where a name can be, is a keyword of
// goty. It is an error, after which the token is a name: so the editor still knows the rest.
func (p *parser) isBadName() bool {
	if !p.atKeyword() {
		return false
	}
	msg := p.lit + " is a keyword of goty, so it cannot be a name"
	if tok, _ := p.peek(); tok == token.PERIOD && slices.ContainsFunc(p.imports, func(s *ast.ImportSpec) bool { return s.Name == nil && importName(s) == p.lit }) {
		msg += ": import the package with another one" // as testify's assert
	}
	p.error(p.pos, msg)
	p.tok = token.IDENT
	return true
}

// badName reports that the keyword at pos is not a name.
func (p *parser) badName(pos token.Pos, keyword string) {
	p.error(pos, keyword+" is a keyword of goty, so it cannot be a name")
}

// importName returns the name that the package that s imports seems to have, as goimports
// guesses it: the last element of the path, without a major version (x/in/v2), a prefix
// "go-" or what cannot be in a name (gopkg.in/in.v2).
func importName(s *ast.ImportSpec) string {
	path, _ := strconv.Unquote(s.Path.Value)
	elems := strings.Split(path, "/")
	name := elems[len(elems)-1]
	if _, err := strconv.Atoi(strings.TrimPrefix(name, "v")); err == nil && strings.HasPrefix(name, "v") && len(elems) > 1 {
		name = elems[len(elems)-2]
	}
	name = strings.TrimPrefix(name, "go-")
	if i := strings.IndexFunc(name, func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }); i >= 0 {
		name = name[:i]
	}
	return name
}

// isMisused is isBadName for a keyword that goes before an operand, where there cannot be
// one after it.
func (p *parser) isMisused() bool {
	switch tok, lit := p.peek(); {
	case tok.IsLiteral(), tok == token.LPAREN, startsOperand[tok], startsSubject[tok], beginsString(tok, lit),
		tok == token.LBRACE && p.isKeyword("match") && p.exprLev >= 0:
		return false
	case tok == token.ILLEGAL && (lit == "in" || lit == "is"):
		// An operator, after a name: return match in xs. Unless nothing follows it, as in
		// assert in, where in is the name.
		if tok, lit := p.peek2(); tok == token.SEMICOLON && lit == "\n" || tok == token.RBRACE || tok == token.EOF {
			return false
		}
	case tok == token.ILLEGAL && scanner.IsKeyword(lit):
		return false // match begins an operand; the error of another one is its own: assert enum
	case tok == token.SEMICOLON && lit == "\n", tok == token.RBRACE, tok == token.EOF:
		p.error(p.pos+token.Pos(len(p.lit)), "expected an expression after "+p.lit)
		p.tok = token.IDENT
		return true
	}
	return p.isBadName()
}

// parseKeywordStmt parses the statement that begins with the current token if it is a
// keyword of goty that only begins statements. Otherwise it returns nil, and the statement
// begins with "match" or it is one of Go.
func (p *parser) parseKeywordStmt() ast.Stmt {
	switch {
	case p.isKeyword("enum"):
		if tok, lit := p.peek(); tok == token.IDENT || tok == token.ILLEGAL && scanner.IsKeyword(lit) {
			return p.parseLocalEnum()
		}
	case p.isKeyword("errdefer") && !p.isMisused():
		return p.parseErrdefer()
	case p.isKeyword("assert") && !p.isMisused():
		return p.parseAssert()
	case p.isKeyword("use") && p.startsUse():
		return p.parseUse()
	}
	if !p.isKeyword("match") {
		p.isBadName()
	}
	return nil
}

// isQuestion reports whether the current token is a "?", for which go/token
// has no token.
func (p *parser) isQuestion() bool { return p.tok == token.ILLEGAL && p.lit == "?" }

// isCoalesce reports whether the current token is a "??", for which go/token
// has no token.
func (p *parser) isCoalesce() bool { return p.tok == token.ILLEGAL && p.lit == "??" }

// isCoalesceAssign reports whether the current token is a "??=", for which go/token
// has no token.
func (p *parser) isCoalesceAssign() bool { return p.tok == token.ILLEGAL && p.lit == "??=" }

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

// isPrec is the precedence of "is" and "in", that of the comparisons.
const isPrec = 3

// parseIs parses what follows x, the left operand of "is":
//
//	"is" ( Pattern | Type )
//
// The pattern is that of a variant of an enum, or what errors.Is or errors.As looks
// for in an error. A variable with its type is in parentheses, even with a "*" after
// its name, since a product cannot be what follows "is". A type that is only a name, maybe
// with type arguments, is as an expression here: only its declaration says what it is.
//
// In the header of a statement, the braces of a struct could be those of its block: see
// structInHeader.
func (p *parser) parseIs(x ast.Expr) *ast.IsExpr {
	if p.trace {
		defer un(trace(p, "Is"))
	}

	e := &ast.IsExpr{X: x, Is: p.pos}
	p.next()
	p.joinLine(func(l *lookahead) bool {
		return l.tok == token.LBRACK || beginsString(l.tok, l.lit) || l.tok.IsLiteral() && l.lit != "match" || l.tok == token.LPAREN || l.tok == token.SUB || l.typeAfterIs()
	})
	p.isBadName()
	isStruct, noBlock := false, false
	if p.exprLev < 0 {
		isStruct, noBlock = p.look().structInHeader(p.beforeSemi)
	}
	// A "*" before a struct is an error, which the type checker says how to write.
	isPointer := p.tok == token.MUL && (isStruct || p.exprLev >= 0 && p.look().variant(true) != notTyped)
	switch variant := p.look(); {
	case p.look().typeAfterIs() && !isPointer:
		around := p.afterIs
		p.afterIs = true
		e.Pattern = p.parseType()
		p.afterIs = around
	case p.tok == token.LBRACK:
		e.Pattern = p.parseListPattern()
	case p.isString():
		e.Pattern = p.parseTextPattern()
	case p.tok != token.IDENT && !p.tok.IsLiteral() && p.tok != token.LPAREN && p.tok != token.SUB && !isPointer:
		p.errorExpected(p.pos, "variant of an enum or type after is")
		e.Pattern = &ast.BadExpr{From: p.pos, To: p.pos}
	case isStruct:
		defer func(lev int) { p.exprLev = lev }(p.exprLev)
		p.exprLev = 0
		e.Pattern = p.parseVariantPattern()
		if noBlock {
			p.headerEnd = p.pos
		}
	case variant.variant(p.exprLev >= 0) != notTyped:
		e.Pattern = p.parseVariantPattern()
	case p.tok == token.LPAREN && !p.look().tuple() && p.look().parens() != notTyped:
		e.Pattern = p.parseParenPattern()
	default:
		e.Pattern = p.parseBinaryExpr(nil, isPrec+1)
	}
	return e
}

// joinLine goes to the next line if the current token is the line break after "is" or "in", and
// begins, which is for the token after it, says that the right operand is there: a line can
// end in one of them, as in "==". One that assigns, or that is an arm of a match expression, is
// not the operand, but what comes after something that somebody is writing.
func (p *parser) joinLine(begins func(*lookahead) bool) {
	if p.tok != token.SEMICOLON || p.lit != "\n" {
		return
	}
	if l := p.look(); l.tok != token.EOF {
		level := l.s.ValueLevel()
		l.next()
		line := *l
		if name := l.tok == token.IDENT && l.lit != "match" && scanner.IsKeyword(l.lit); !name && begins(l) && !line.isStmt(level, !p.inPattern()) {
			p.next()
			p.newLine = false
		}
	}
}

// isStmt reports whether the line that begins at the current token is an assignment or, if arm is
// true, an arm of a match expression. It is not true for the condition of one, whose arrow comes
// after it, and then what the arm does. An arrow after a comma can be that of a lambda, the next
// argument. Nor is it for an if expression or a go for, which declare names of their own: they are
// where an operand goes, and the condition of an arm comes after one. level is that of the values of
// strings before the line.
func (l *lookahead) isStmt(level int, arm bool) bool {
	isGuard := !arm
	wantsOperand := false // after the token before
	for depth := 0; l.tok != token.EOF; l.next() {
		if l.s.ValueLevel() != level { // in a value of a string
			wantsOperand = false
			continue
		}
		isExpr := wantsOperand && (l.tok == token.IF || l.tok == token.GO)
		wantsOperand = l.tok == token.COMMA || l.tok.Precedence() > token.LowestPrec || l.tok == token.ILLEGAL && l.lit == "??" ||
			l.isArrow() && l.p.exprLev > 0 // a lambda, as there are no arms in parentheses
		switch l.tok {
		case token.LPAREN, token.LBRACK:
			depth++
		case token.RPAREN, token.RBRACK:
			depth--
		}
		if depth > 0 {
			continue
		}
		switch {
		case depth < 0 || isExpr || isGuard && l.isArrow() || l.tok == token.LBRACE || l.tok == token.RBRACE || l.tok == token.COLON || l.tok == token.SEMICOLON:
			return false
		case l.tok == token.COMMA:
			arm = false
		case l.tok == token.ASSIGN || l.tok == token.DEFINE || token.ADD_ASSIGN <= l.tok && l.tok <= token.AND_NOT_ASSIGN || l.tok == token.INC || l.tok == token.DEC || arm && (l.isArrow() || l.tok == token.IF):
			return true
		}
	}
	return false
}

// typeAfterIs reports whether a type that is not only a name begins at the current token,
// which is after "is", or where another pattern begins. []T and [n]T begin as the pattern of a
// slice, and are a type if there is another one after the "]", on its line.
func (l *lookahead) typeAfterIs() bool {
	switch l.tok {
	case token.LBRACK:
		if several := *l; several.tuple() || !l.group() || scanner.IsKeyword(l.lit) { // s is [] in list
			return false
		}
		return l.tok == token.IDENT || l.tok == token.LPAREN || l.tok == token.LBRACK || startsType[l.tok]
	case token.ARROW:
		l.next()
		return l.tok == token.CHAN
	}
	return startsType[l.tok]
}

// startsType has the tokens, besides names, parentheses and brackets, that begin a type.
var startsType = map[token.Token]bool{
	token.ARROW:     true,
	token.CHAN:      true,
	token.FUNC:      true,
	token.INTERFACE: true,
	token.MAP:       true,
	token.MUL:       true,
	token.STRUCT:    true,
}

// parseIn parses what follows x, the left operand of "in":
//
//	"in" Expression
//
// A list of values in brackets is an error.
func (p *parser) parseIn(x ast.Expr) *ast.InExpr {
	if p.trace {
		defer un(trace(p, "In"))
	}

	e := &ast.InExpr{X: x, In: p.pos}
	p.next()
	p.joinLine(func(l *lookahead) bool {
		return l.tok.IsLiteral() || l.tok == token.LPAREN || startsOperand[l.tok] || startsSubject[l.tok] || beginsString(l.tok, l.lit)
	})
	if !p.isKeyword("match") {
		p.isBadName()
	}
	switch {
	case p.tok == token.LBRACK && p.startsList():
		e.Y = p.parseInList()
	case p.tok.IsLiteral() || p.tok == token.LPAREN || startsOperand[p.tok] || startsSubject[p.tok] || p.isString() || p.isKeyword("match"):
		e.Y = p.parseBinaryExpr(nil, isPrec+1)
	default:
		p.errorExpected(p.pos, "map, slice or array after in")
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

// parseInList parses a list of values after "in", which is not a value in Go, and
// reports it:
//
//	"[" Expression { "," Expression } [ "," ] "]"
//
// If nothing closes it, somebody is writing it: it ends with the line.
func (p *parser) parseInList() *ast.BadExpr {
	if p.trace {
		defer un(trace(p, "InList"))
	}

	e := &ast.BadExpr{From: p.pos, To: p.pos + 1}
	p.error(e.From, "a list after in is not Go: write a slice, as in x in []int{1, 2}")
	isClosed := p.look().group()
	// next goes to the next token, and reports whether it is in the list.
	next := func() bool {
		if l := p.look(); !isClosed {
			if l.next(); l.tok == token.EOF || p.file.Line(l.pos) > p.file.Line(p.pos) {
				e.To = p.pos + 1 // after the "[" or the ","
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
		e.To = p.parseRhs().End()
		if p.tok != token.COMMA && !isClosed || !p.atComma("list", token.RBRACK) {
			break
		}
	}
	if !isClosed && p.tok != token.RBRACK {
		return e
	}
	e.To = p.expectClosing(token.RBRACK, "list") + 1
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

// parseTry parses what follows x, a call or a value that is an error:
//
//	"?" [ Expression ]
//
// Before a selector, x can be any operand. The type checker tells them apart.
//
// The expression is the context. It begins with a name, a literal, "func", "if",
// "match" or the parameters of a lambda, so that anything else after the "?" goes on
// with the expression that the call is in, as after any operand: f()?.x, f()? + 1,
// f()?[i], f()?(x), f()? is Shape.Circle.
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
	if _, isTry := x.(*ast.TryExpr); isTry && p.tok != token.PERIOD { // ?? is another thing
		p.error(t.Question, "a ? after another one needs parentheses: (f()?)?")
	}
	isCall := false
	switch ast.Unparen(x).(type) {
	case *ast.CallExpr, *ast.GoExpr, *ast.GoForExpr, *ast.BadExpr:
		isCall = true
	}
	if p.tok.IsLiteral() || p.tok == token.FUNC || p.tok == token.GO || p.tok == token.IF || p.isString() || p.isKeyword("match") ||
		p.tok == token.LPAREN && p.startsLambda() {
		t.Context = p.parseExpr()
		if beginsWithFuncType(t.Context) {
			p.error(t.Context.Pos(), "the context of ? cannot begin with a function type")
		}
		if p.tok == token.COLON && !isCall { // a case can have a call before the ":", but an error with a "?" has no value
			p.error(t.Question, "there is no operator ?: in goty: write if c { a } else { b }")
		}
	}
	return t
}

// startsGoExpr reports whether the current token, a "go" where a statement begins, is that
// of several calls or of a loop: whether there is a comma in the parentheses after it, or a
// "for" next. Otherwise it is a go statement, which can begin with a parenthesis too: go (f)(x).
func (p *parser) startsGoExpr() bool {
	if p.startsGoFor() {
		return true
	}
	if tok, _ := p.peek(); tok != token.LPAREN {
		return false
	}
	l := p.look()
	l.next()
	return l.tuple()
}

// startsGoFor reports whether the current token, a "go", is that of a loop. Without a limit, the
// "for" is in its line: otherwise, somebody is writing a go statement before a loop.
func (p *parser) startsGoFor() bool {
	l := p.look()
	if l.next(); l.tok == token.FOR {
		return p.line(l.pos) == p.line(p.pos)
	}
	if l.tok != token.LPAREN {
		return false
	}
	// A "for" in the parentheses is that of one whose limit somebody is writing.
	return (l.groupUntil(func() bool { return l.tok == token.FOR }) || p.line(l.pos) == p.line(p.pos)) && l.tok == token.FOR
}

// line returns the line of pos in the file.
func (p *parser) line(pos token.Pos) int { return p.file.PositionFor(pos, false).Line }

// parseGoFor parses a loop that runs its body for all the elements at the same time:
//
//	"go" [ "(" Expression ")" ] "for" [ ExpressionList ":=" ] "range" Expression Block
//
// A block with an expression alone has the value of that one.
func (p *parser) parseGoFor() ast.Expr {
	defer decNestLev(incNestLev(p))

	if p.trace {
		defer un(trace(p, "GoFor"))
	}

	p.goty = true
	x := &ast.GoForExpr{Go: p.pos, Body: &ast.LambdaExpr{Params: new(ast.FieldList)}}
	p.next()
	defer func(lev, armLev int, inRhs bool) {
		p.exprLev, p.armLev, p.inRhs = lev, armLev, inRhs
	}(p.exprLev, p.armLev, p.inRhs)
	around := p.headersAround(x.Go)
	p.exprLev, p.armLev, p.inRhs = 0, 0, false
	if p.tok == token.LPAREN {
		x.Lparen = p.pos
		p.next()
		if p.tok == token.RPAREN {
			p.error(p.pos, "missing limit in go () for: how many elements can run at the same time")
			x.Limit = &ast.BadExpr{From: p.pos, To: p.pos}
		} else {
			x.Limit = p.parseRhs()
		}
		if p.tok != token.RPAREN {
			p.errorExpected(p.pos, "')' after the limit of go for")
			for open := 0; (p.tok != token.RPAREN || open > 0) && p.tok != token.FOR && p.tok != token.EOF; p.next() {
				switch p.tok {
				case token.LPAREN:
					open++
				case token.RPAREN:
					open--
				}
			}
		}
		x.Rparen = p.pos
		if p.tok == token.RPAREN {
			p.next()
		}
	}
	x.For = p.expect(token.FOR)

	p.exprLev = -1 // the brace after the range is not that of a composite literal
	leave := p.enter(goForHeader)
	p.around = around
	isRange := p.parseRange(x)
	leave()
	if !isRange {
		x.X = &ast.BadExpr{From: p.pos, To: p.pos}
	}
	p.exprLev = 0
	if p.tok != token.LBRACE {
		end := x.X.End()
		if isRange {
			p.errorExpected(p.pos, "'{' after the range of go for")
		}
		x.Lbrace, x.Body.X = end, &ast.BadExpr{From: end, To: end}
	} else {
		body := p.parseBody()
		x.Lbrace, x.Rbrace, x.Body.Body = body.Lbrace, body.Rbrace, body
		if len(body.List) == 1 {
			if s, ok := body.List[0].(*ast.ExprStmt); ok {
				x.Body.X, x.Body.Body = s.X, nil
			}
		}
	}
	return x
}

// parseRange parses what the loop x has between its "for" and its body. It reports whether it
// is a range.
func (p *parser) parseRange(x *ast.GoForExpr) bool {
	onlyRange := func() bool {
		p.error(x.For, "go for is only for a loop with range: go for i, x := range list { … }")
		for p.tok != token.LBRACE && p.tok != token.RBRACE && p.tok != token.EOF && !(p.tok == token.SEMICOLON && p.lit == "\n") && !p.atDecl() {
			p.next()
		}
		return false
	}
	switch p.tok {
	case token.RANGE:
		x.Range = p.pos
		p.next()
		x.X = p.parseRhs()
		return true
	case token.LBRACE, token.SEMICOLON:
		return onlyRange()
	}
	s, isRange := p.parseSimpleStmt(rangeOk)
	if !isRange {
		if s, ok := s.(*ast.AssignStmt); ok && s.Tok == token.DEFINE && len(s.Lhs) <= 2 { // the body can have them
			x.TokPos, x.Tok, x.Key = s.TokPos, s.Tok, s.Lhs[0]
			if len(s.Lhs) == 2 {
				x.Value = s.Lhs[1]
			}
		}
		if s, ok := s.(*ast.ExprStmt); ok {
			if in, ok := s.X.(*ast.InExpr); ok && p.tok == token.LBRACE {
				p.error(in.In, "expected range clause (to loop over values, use go for _, x := range)")
				return false
			}
		}
		return onlyRange()
	}
	as := s.(*ast.AssignStmt)
	of := as.Rhs[0].(*ast.UnaryExpr)
	x.TokPos, x.Tok, x.Range, x.X = as.TokPos, as.Tok, of.OpPos, of.X
	x.Key = as.Lhs[0]
	if len(as.Lhs) > 1 {
		x.Value = as.Lhs[1]
	}
	if len(as.Lhs) > 2 {
		p.errorExpected(as.Lhs[2].Pos(), "at most 2 variables")
	}
	if as.Tok == token.ASSIGN {
		p.error(as.TokPos, "each element of go for has its own variables: declare them with :=")
	}
	return true
}

// parseGoExpr parses several calls that run at the same time:
//
//	"go" "(" Call "," Call { "," Call } [ "," ] ")"
func (p *parser) parseGoExpr() ast.Expr {
	if p.trace {
		defer un(trace(p, "GoExpr"))
	}

	p.goty = true
	x := &ast.GoExpr{Go: p.pos}
	p.next()
	x.Lparen = p.pos
	p.next()
	p.exprLev++
	for p.tok != token.RPAREN && p.tok != token.RBRACE && p.tok != token.EOF {
		x.Calls = append(x.Calls, p.parseRhs())
		if p.tok == token.RBRACE || !p.atComma("calls of go", token.RPAREN) {
			break
		}
		p.next()
	}
	p.exprLev--
	if p.tok == token.RPAREN {
		x.Rparen = p.pos
		p.next()
	} else { // somebody is writing it: the rest of the function is still there
		p.errorExpected(p.pos, "')'")
		x.Rparen = p.pos - 1
	}
	if len(x.Calls) < 2 {
		p.error(x.Go, "go (...) is for several calls at the same time: there have to be two at least")
	}
	return x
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
	token.GO:        true, // several calls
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

	x := &ast.MatchExpr{Match: p.pos}
	p.next()

	defer func(lev, armLev int) { p.exprLev, p.armLev = lev, armLev }(p.exprLev, p.armLev)
	around := p.headersAround(x.Match)
	leave := p.enter(matchHeader)
	p.around = around
	p.exprLev, p.armLev = -1, 0 // the brace after the expression does not go on with it
	if p.tok == token.LPAREN && p.look().tuple() {
		x.X = p.parseTuple()
	} else {
		x.X = p.parseRhs()
	}
	leave()
	if p.tok != token.LBRACE {
		if paren, ok := x.X.(*ast.ParenExpr); ok && paren.Lparen == x.Match+token.Pos(len("match")) {
			p.badName(x.Match, "match") // a call, as in Go
		} else if t, ok := x.X.(*ast.TupleExpr); ok && t.Lparen == x.Match+token.Pos(len("match")) {
			p.badName(x.Match, "match") // a call with several arguments
		} else if ok {
			p.errorExpected(p.pos, "'{' after the values to match")
		} else {
			p.errorExpected(p.pos, "'{' after the value to match")
		}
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

// parseTuple parses the values of a match expression on several:
//
//	"(" Expression "," Expression { "," Expression } [ "," ] ")"
func (p *parser) parseTuple() *ast.TupleExpr {
	if p.trace {
		defer un(trace(p, "Tuple"))
	}

	x := &ast.TupleExpr{Lparen: p.pos}
	p.next()
	p.exprLev++
	for p.tok != token.RPAREN && p.tok != token.EOF {
		x.Elts = append(x.Elts, p.parseRhs())
		if !p.atComma("values to match", token.RPAREN) {
			break
		}
		p.next()
	}
	p.exprLev--
	x.Rparen = p.expectClosing(token.RPAREN, "values to match")
	if len(x.Elts) == 1 {
		p.error(x.Lparen, "a match on several values needs two at least: without the comma, it is one")
	}
	return x
}

// parseArm parses an arm of a match expression, and what separates it from the
// next one:
//
//	Arm = Pattern { "," Pattern } [ "if" Expression ] "=>" ( Expression | Block | Statement )
//
// The statement begins with an expression: n++, total += x, last = x, c <- x.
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
		if p.next(); p.isArrow() { // somebody is writing it
			p.errorExpected(p.pos, "condition")
			a.Guard = &ast.BadExpr{From: p.pos, To: p.pos}
		} else {
			a.Guard = p.parseRhs()
		}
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
	if a.X, a.Body, took = p.parseResult("an arm of match", true); took {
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
//	Pattern  = Expression | Name "(" Data { "," Data } ")" | "(" Variable ")" | List | Struct | Text
//	List     = "[" [ Element { "," Element } ] "]"
//	Element  = Data | "..." [ identifier [ Type ] ]
//	Struct   = Name "{" [ identifier ":" Data { "," identifier ":" Data } ] "}"
//	Data     = Pattern | Variable
//	Variable = identifier Type
//
// first tells whether it is the first one of its arm.
func (p *parser) parsePattern(first bool) ast.Expr {
	if p.tok == token.LPAREN && p.look().tuple() {
		t := p.parseTuplePattern()
		if len(t.Elts) == 1 {
			if v, ok := t.Elts[0].(*ast.PatternVar); ok {
				return &ast.ParenExpr{Lparen: t.Lparen, X: v, Rparen: t.Rparen} // (x int,)
			}
			p.error(t.Lparen, "a pattern for several values has two at least: without the comma, it is one")
		}
		return t
	}
	if p.tok == token.LBRACK {
		if p.look().typeAfterIs() { // an error, which the type checker says how to write
			return p.parseType()
		}
		return p.parseListPattern()
	}
	if p.isString() {
		return p.parseTextPattern()
	}
	if !p.hasPatternVars(first) {
		return p.parseExpr()
	}
	if p.trace {
		defer un(trace(p, "Pattern"))
	}

	if p.tok != token.LPAREN {
		return p.parseVariantPattern()
	}
	return p.parseParenPattern()
}

// parseParenPattern parses a variable with its type in parentheses.
func (p *parser) parseParenPattern() ast.Expr {
	lparen := p.pos
	vars, rparen := p.parsePatternData(token.RPAREN, true)
	for _, v := range vars { // there is one at most: with a comma, they are a tuple
		if v, ok := v.(*ast.PatternVar); ok {
			return &ast.ParenExpr{Lparen: lparen, X: v, Rparen: rparen}
		}
	}
	if len(vars) == 1 {
		switch vars[0].(type) {
		case *ast.ListPattern, *ast.CompositeLit, *ast.StringExpr:
			p.error(lparen, "a pattern cannot be in parentheses")
			return vars[0]
		}
		p.error(lparen, "a variant in a pattern cannot be in parentheses")
	}
	if len(vars) > 1 { // ((x, y)), which has its error
		return &ast.TupleExpr{Lparen: lparen, Elts: vars, Rparen: rparen}
	}
	return &ast.BadExpr{From: lparen, To: rparen}
}

// parseTuplePattern parses the patterns for the values of a match expression on
// several. They are as the data of a variant:
//
//	"(" Data { "," Data } [ "," ] ")"
func (p *parser) parseTuplePattern() *ast.TupleExpr {
	if p.trace {
		defer un(trace(p, "TuplePattern"))
	}

	x := &ast.TupleExpr{Lparen: p.pos}
	x.Elts, x.Rparen = p.parsePatternData(token.RPAREN, true)
	return x
}

// parseListPattern parses the pattern for a slice or an array:
//
//	"[" [ Element { "," Element } [ "," ] ] "]"
func (p *parser) parseListPattern() *ast.ListPattern {
	defer decNestLev(incNestLev(p))

	if p.trace {
		defer un(trace(p, "ListPattern"))
	}

	x := &ast.ListPattern{Lbrack: p.pos}
	x.Elts, x.Rbrack = p.parsePatternData(token.RBRACK, true)
	return x
}

// parseStructPattern parses the fields of the pattern for a struct of the given type:
//
//	"{" [ identifier ":" Data { "," identifier ":" Data } [ "," ] ] "}"
func (p *parser) parseStructPattern(typ ast.Expr) *ast.CompositeLit {
	if p.trace {
		defer un(trace(p, "StructPattern"))
	}

	x := &ast.CompositeLit{Type: typ, Lbrace: p.pos}
	x.Rbrace = p.parsePatternList(token.RBRACE, func() {
		var kv *ast.KeyValueExpr
		if tok, _ := p.peek(); p.tok == token.IDENT && tok == token.COLON {
			kv = &ast.KeyValueExpr{Key: p.parseIdent(), Colon: p.pos}
			p.next()
		}
		var elt ast.Expr
		if kv != nil && (p.tok == token.COMMA || p.tok == token.RBRACE || p.tok == token.SEMICOLON || p.isArrow()) {
			p.errorExpected(p.pos, "pattern")
			elt = &ast.BadExpr{From: p.pos, To: p.pos}
		} else {
			list := p.parseDatum(token.RBRACE, true)
			elt = list[0]
		}
		if kv != nil {
			kv.Value = elt
			elt = kv
		}
		x.Elts = append(x.Elts, elt)
	})
	return x
}

// parseRest parses the "..." of a pattern for a slice, and the variable for what is
// there. closing is the token that ends the patterns that it is one of.
func (p *parser) parseRest(closing token.Token) ast.Expr {
	x := &ast.RestPattern{Dots: p.pos}
	p.next()
	if p.tok == token.IDENT || p.atKeyword() {
		x.Name = p.parseIdent()
		if p.tok != token.COMMA && p.tok != closing && p.tok != token.SEMICOLON && p.tok != token.LBRACE && !p.isArrow() {
			x.Type = p.parseType()
		}
	}
	switch closing {
	case token.RBRACK:
		return x
	case token.RBRACE:
		p.error(x.Dots, "a pattern of a struct needs no ...: the fields that are not in it can have any value")
	default:
		p.error(x.Dots, "in a pattern, ... is only for the elements of a slice, in brackets")
	}
	return &ast.BadExpr{From: x.Dots, To: x.End()}
}

// parseVariantPattern parses the name of a variant and its data, or that of a struct and
// its fields. That one can have a "*" before it, for the type checker to say that it has none.
func (p *parser) parseVariantPattern() ast.Expr {
	defer decNestLev(incNestLev(p))

	if p.tok == token.MUL {
		star := p.pos
		p.next()
		x := p.parseVariantPattern()
		if s, ok := x.(*ast.CompositeLit); ok {
			s.Type = &ast.StarExpr{Star: star, X: s.Type}
			return s
		}
		return &ast.StarExpr{Star: star, X: x}
	}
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
	if p.tok == token.LBRACE && p.exprLev >= 0 {
		if _, ok := fun.(*ast.SliceExpr); ok { // no type, as T[1:]{}
			p.errorExpected(fun.Pos(), "type of a struct")
		}
		return p.parseStructPattern(fun)
	}
	if p.tok != token.LPAREN {
		return fun // there is an error between the brackets
	}
	x := &ast.CallExpr{Fun: fun, Lparen: p.pos}
	x.Args, x.Rparen = p.parsePatternData(token.RPAREN, token.IsExported(name.Name))
	return x
}

// parsePatternData parses the data of a variant in a pattern, or the elements of a slice,
// after the current token, which opens them, up to closing, and returns where it is. See
// hasPatternVars for products.
func (p *parser) parsePatternData(closing token.Token, products bool) (list []ast.Expr, end token.Pos) {
	end = p.parsePatternList(closing, func() { list = append(list, p.parseDatum(closing, products)...) })
	return list, end
}

// parsePatternList calls parse for each pattern after the current token, which opens them, up
// to closing, and returns where it is. Without it, somebody is writing them: they end before
// the arrow of the arm, a block or the next line.
func (p *parser) parsePatternList(closing token.Token, parse func()) (end token.Pos) {
	isClosed := p.look().patterns()
	lineEnds := false
	// next goes to the next token, and reports whether there is a pattern.
	next := func() bool {
		if l := p.look(); !isClosed {
			if l.next(); l.tok == token.EOF || p.file.Line(l.pos) > p.file.Line(p.pos) {
				rest := p.src[p.file.Offset(p.pos)+1:] // after a "," or what opens the patterns
				p.pos += token.Pos(1 + len(rest) - len(bytes.TrimLeft(rest, " \t")))
				p.tok, p.lit = token.SEMICOLON, "\n"
				lineEnds = true
				return false
			}
		}
		p.next()
		return p.tok != closing && p.tok != token.EOF && !p.isArrow() && (isClosed || p.tok != token.LBRACE)
	}

	defer func(exprLev, armLev int) { p.exprLev, p.armLev = exprLev, armLev }(p.exprLev, p.armLev)
	if isClosed { // otherwise, what comes after it can be a block
		p.exprLev++
	}
	p.armLev = p.exprLev + 2 // no lambda is a pattern
	for next() {
		parse()
		if p.isArrow() || p.tok != token.COMMA && !isClosed || !p.atComma("pattern", closing) {
			break
		}
	}
	if p.isArrow() || !isClosed && p.tok != closing {
		p.errorExpected(p.pos, "'"+closing.String()+"'")
		if lineEnds || p.tok == token.SEMICOLON && p.lit == "\n" {
			return p.pos - 1 // the pattern does not have the line break
		}
		return p.pos
	}
	return p.expectClosing(closing, "pattern")
}

// parseDatum parses a pattern in another, which closing ends. There can be several if they
// are in parentheses, which is an error.
func (p *parser) parseDatum(closing token.Token, products bool) []ast.Expr {
	variable, variant, inner := p.look(), p.look(), p.look()
	switch {
	case p.tok == token.ELLIPSIS:
		return []ast.Expr{p.parseRest(closing)}
	case p.tok == token.LBRACK && p.look().list() != notTyped:
		return []ast.Expr{p.parseListPattern()}
	case p.isString():
		return []ast.Expr{p.parseTextPattern()}
	case inner.parens() == typed:
		lparen := p.pos
		p.error(lparen, "a pattern in another cannot be in parentheses")
		vars, rparen := p.parsePatternData(token.RPAREN, true)
		if vars == nil {
			vars = append(vars, &ast.BadExpr{From: lparen, To: rparen})
		}
		return vars
	case p.tok == token.LPAREN && p.look().tuple():
		t := p.parseTuplePattern()
		p.error(t.Lparen, "a pattern in another cannot be in parentheses")
		if t.Elts == nil {
			return []ast.Expr{&ast.BadExpr{From: t.Pos(), To: t.End()}}
		}
		return t.Elts
	case variable.variable(products) != notTyped:
		v := &ast.PatternVar{Name: p.parseIdent()}
		v.Type = p.parseType()
		return []ast.Expr{v}
	case variant.variant(p.exprLev >= 0) != notTyped:
		return []ast.Expr{p.parseVariantPattern()}
	}
	return []ast.Expr{p.parseExpr()}
}

// A patternVars says whether a pattern has variables with types.
type patternVars int

const (
	notTyped   patternVars = iota
	maybeTyped             // or else they are products of constants
	typed                  // or it has something else that only a pattern can: a slice, a struct or a text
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
		vars = l.variant(true)
	}
	return vars == typed || vars == maybeTyped && first && (l.isArrow() || l.tok == token.IF)
}

// variant goes to the token after the variant of a pattern that begins at the
// current one, and reports whether there are variables with types in its data. It can be
// a struct too, if structs is set: its braces are not those of a statement.
func (l *lookahead) variant(structs bool) patternVars {
	isPointer := l.stars()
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
	if l.tok == token.LBRACE && structs {
		if l.group() && (l.tok == token.PERIOD || l.tok == token.LBRACK || l.tok == token.LPAREN) {
			return notTyped // a composite literal
		}
		return typed
	}
	if l.tok != token.LPAREN || isPointer {
		return notTyped
	}
	if after := *l; !after.group() { // somebody is writing it
		for l.tok != token.EOF {
			l.next()
		}
		return typed
	}
	l.next()
	return l.data(token.IsExported(name))
}

// stars goes to the token after each "*", and reports whether there is one.
func (l *lookahead) stars() bool {
	found := l.tok == token.MUL
	for l.tok == token.MUL {
		l.next()
	}
	return found
}

// structInHeader reports whether the pattern that begins at the current token, in the
// header of a statement, is a struct, and its braces are not those of the block: they have
// no arms, and after them there is something that cannot follow a block, as others or an
// operator. A ";" can, unless the header has to have one there, which is what beforeSemi
// tells. noBlock reports whether somebody is writing it, and there is no block yet.
func (l *lookahead) structInHeader(beforeSemi bool) (is, noBlock bool) {
	l.stars()
	if l.tok != token.IDENT {
		return false, false
	}
	for l.next(); l.tok == token.PERIOD || l.tok == token.LBRACK; {
		if l.tok == token.LBRACK {
			if !l.group() {
				return false, false
			}
			continue
		}
		if l.next(); l.tok != token.IDENT {
			return false, false
		}
		l.next()
	}
	inside := *l
	if l.tok != token.LBRACE || !l.patterns() {
		return false, false
	}
	switch {
	case l.tok == token.SEMICOLON && l.lit == ";":
		return beforeSemi, false
	case l.tok == token.SEMICOLON || l.tok == token.RBRACE || l.tok == token.EOF:
		noBlock = inside.unusedName(l.pos)
		return noBlock, noBlock
	}
	return l.tok == token.LBRACE || l.tok == token.COMMA || l.tok.Precedence() > token.LowestPrec, false
}

// A header is what there is between the keyword of a statement, or of an expression, and its
// braces.
type header int

const (
	stmtHeader  header = iota
	rangeHeader        // of a for statement with a range, after that word: no ";" can come
	matchHeader        // of a match expression: arms are in the braces
	goForHeader        // of a loop for all the elements at the same time: operators can follow the braces
)

// headers is what follows an expression in headers, one in another, as in
// for _, y := range match x { ... } { ... }
type headers struct {
	braces int  // how many of them have their braces after it, with no ";" before
	first  bool // with them, it begins the header of a statement: it can be the one before a ";"
	arms   int  // which of the braces, from 1 on, are the first ones of a match expression or a statement
	match  bool // of a match expression
}

// enter tells the parser in which header it is, and that it begins at the current token. The function
// that it returns is for the end of the header.
func (p *parser) enter(h header) (leave func()) {
	header, beforeSemi, around, begin := p.header, p.beforeSemi, p.around, p.headerBegin
	p.header, p.beforeSemi, p.around, p.headerBegin = h, false, headers{}, p.pos
	return func() { p.header, p.beforeSemi, p.around, p.headerBegin = header, beforeSemi, around, begin }
}

// headersAround returns the headers that have what begins at pos, without parentheses around it.
func (p *parser) headersAround(pos token.Pos) headers {
	if p.exprLev >= 0 || p.beforeSemi {
		return headers{}
	}
	h := headers{braces: p.around.braces + 1, first: p.around.first, arms: 1}
	switch p.header {
	case stmtHeader, rangeHeader:
		h.first = p.header == stmtHeader && pos == p.headerBegin
	case matchHeader:
		h.match = true
	case goForHeader:
		h.arms, h.match = p.around.arms+1, p.around.match
	}
	return h
}

// literalInHeader reports whether the current token, a "{" after typ in the header of a
// statement, begins a composite literal instead of the block: after its "}" there is something
// that cannot follow a block, as in structInHeader. noBlock is as there too, for a name with a
// capital letter: if ok{x} is more likely to be a block. In a .go file it always is one: nobody
// writes there what goty has.
func (p *parser) literalInHeader(typ ast.Expr) (is, noBlock bool) {
	if p.exprLev >= 0 {
		return false, false
	}
	name := ast.Unparen(typ)
	switch x := name.(type) {
	case *ast.IndexExpr:
		name = x.X
	case *ast.IndexListExpr:
		name = x.X
	}
	if sel, ok := name.(*ast.SelectorExpr); ok {
		name = sel.Sel
	}
	id, ok := name.(*ast.Ident)
	if !ok || ast.Unparen(typ) != typ {
		return false, false
	}

	l := p.look()
	inside := *l
	if !l.groupUntil(func() bool { return l.tok == token.SEMICOLON || p.header == matchHeader && l.isArrow() }) {
		return false, false
	}
	switch {
	case l.tok == token.LBRACE:
		return p.header != goForHeader || !l.follow(p.around), false
	case p.header == goForHeader:
		return false, false
	case l.tok == token.SEMICOLON && l.lit == ";":
		return p.beforeSemi, false
	case l.tok == token.SEMICOLON || l.tok == token.RBRACE || l.tok == token.EOF:
		noBlock = id.IsExported() && !strings.HasSuffix(p.file.Name(), ".go") && inside.unusedName(l.pos)
		return noBlock, noBlock
	case l.tok == token.IDENT:
		return l.lit == "is" || l.lit == "in", false
	case l.tok == token.ILLEGAL:
		return strings.HasPrefix(l.lit, "?"), false
	}
	return l.tok == token.COMMA || l.tok == token.PERIOD || l.tok == token.LBRACK || l.tok.Precedence() > token.LowestPrec, false
}

// follow reports whether the braces from the current token on, a "{" after other braces in the header of
// a go for, are those of the headers around the loop. Then the ones before are its body. If there are more,
// the first ones are its body, and what is before them is a composite literal, unless they are of something
// else in the headers: the ones where those of a match expression are have arms, and the next ones do not.
// An open brace that nothing closes, or that has something wrong, is of somebody who is writing them.
func (l *lookahead) follow(around headers) bool {
	level := l.s.ValueLevel()
	left := around.braces
	hasArms, nextHasArms := false, false
	inLoop := false // between the variables of another go for
	for {
		if l.s.ValueLevel() > level && l.tok != token.EOF { // in a value of a string
			l.next()
			continue
		}
		if l.s.ValueLevel() < level || l.isArrow() {
			return left == 0
		}
		switch l.tok {
		case token.LBRACE, token.LPAREN, token.LBRACK:
			if l.tok == token.LBRACE {
				left--
				switch around.braces - left {
				case around.arms:
					hasArms = l.hasArms(around.match)
				case around.arms + 1:
					nextHasArms = l.hasArms(around.match)
				}
				if left < 0 {
					return around.match && hasArms && !nextHasArms
				}
			}
			if !l.group() {
				return true
			}
			continue
		case token.SEMICOLON:
			return left == 0 && (!around.first || hasArms)
		case token.FOR, token.RANGE:
			inLoop = l.tok == token.FOR
		case token.COMMA:
			if !inLoop {
				return left == 0
			}
		case token.COLON, token.RPAREN, token.RBRACK, token.RBRACE, token.ELSE, token.EOF:
			return left == 0
		}
		l.next()
	}
}

// hasArms reports whether the braces that the current token opens have the arms of a match expression, or
// if match is not set, the cases of a switch statement.
func (l *lookahead) hasArms(match bool) bool {
	inside := *l
	if match {
		return !inside.patterns()
	}
	inside.next()
	return inside.tok == token.CASE || inside.tok == token.DEFAULT
}

// unusedName reports whether the current token, a "{" that ends before end, is right after
// what is before it, as goty fmt does not write a block, and begins with what would be an error
// in one: only a name, or a label that no statement has.
func (l *lookahead) unusedName(end token.Pos) bool {
	if before := l.p.src[l.p.file.Offset(l.pos)-1]; before == ' ' || before == '\t' || before == '/' {
		return false
	}
	l.next()
	name := l.lit
	if l.tok != token.IDENT {
		return false
	}
	if l.next(); l.tok != token.COLON {
		return l.tok == token.RBRACE || l.tok == token.SEMICOLON && l.lit == "\n" && l.closes()
	}
	for l.pos < end && l.tok != token.EOF {
		jumps := l.tok == token.BREAK || l.tok == token.CONTINUE || l.tok == token.GOTO
		if l.next(); jumps && l.tok == token.IDENT && l.lit == name {
			return false
		}
	}
	return true
}

// closes reports whether the token after the current one is a "}".
func (l *lookahead) closes() bool {
	l.next()
	return l.tok == token.RBRACE
}

// list goes to the token after the pattern for a slice that begins at the current one, and
// reports whether there is one, instead of a type.
func (l *lookahead) list() patternVars {
	if l.tok != token.LBRACK {
		return notTyped
	}
	if closed := l.group(); closed && !l.endsDatum() {
		return notTyped
	}
	return typed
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
		if l.tok == token.ELLIPSIS {
			return typed // no expression begins with it: see parseRest
		}
		start := *l
		v := l.variable(products)
		if v == notTyped {
			*l = start
			if l.severalDatums() {
				v = typed
			} else if v = l.parens(); v != typed {
				*l = start
				if v = l.list(); v != typed {
					*l = start
					v = l.variant(true)
				}
				if beginsString(start.tok, start.lit) {
					*l = start
					l.skip()
					v = typed
				}
				if v == typed && l.tok == token.EOF {
					return typed // somebody is writing it
				}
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
		switch l.tok {
		case token.COMMA:
			l.next()
		case token.RBRACK, token.RBRACE:
			return notTyped // it closes nothing
		}
	}
	l.next()
	return vars
}

// severalDatums reports whether there is a pattern for several values at the current token,
// which is an error in another, and goes to the token after it. No expression is like that.
func (l *lookahead) severalDatums() bool {
	after, inner := *l, *l
	if l.tok != token.LPAREN || !inner.tuple() || !after.group() || after.isArrow() || !after.endsDatum() {
		return false // the arrow is that of a lambda: f((a, b) => a)
	}
	*l = after
	return true
}

// tuple reports whether the parentheses that the current token opens have several
// values: a comma that is not in other parentheses, brackets or braces, nor between the
// variables of a loop, (go for i, x := range list { ... }).
func (l *lookahead) tuple() bool {
	depth := 0
	inLoop := false
	for l.tok != token.EOF {
		switch l.tok {
		case token.FOR, token.RANGE:
			if depth == 1 {
				inLoop = l.tok == token.FOR
			}
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK, token.RBRACE:
			if depth--; depth == 0 {
				return false
			}
		case token.COMMA:
			if depth == 1 && !inLoop {
				return true
			}
		case token.SEMICOLON:
			if depth == 1 {
				return false
			}
		}
		l.next()
	}
	return false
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
// current one, and reports whether there is one. With a "*" after it, "_" is one,
// since it cannot be in a product.
func (l *lookahead) variable(products bool) patternVars {
	if l.tok != token.IDENT {
		return notTyped
	}
	blank := l.lit == "_"
	l.next()
	first := l.tok
	if after := *l; !blank && (first == token.LPAREN || first == token.LBRACK && !l.noLength() && after.group() && (after.tok == token.LPAREN || after.tok == token.PERIOD)) {
		return notTyped // a conversion, or a variant
	}
	switch {
	case !l.typ() || !l.endsDatum():
		return notTyped
	case first == token.MUL && blank:
		return typed
	case first == token.MUL && !products:
		return notTyped
	case first == token.MUL:
		return maybeTyped
	}
	return typed
}

// noLength reports whether the brackets that the current token opens have nothing: those of
// the type of a slice.
func (l *lookahead) noLength() bool {
	after := *l
	after.next()
	return after.tok == token.RBRACK
}

// endsDatum reports whether the current token is after one of the data of a
// variant in a pattern, an element of a slice or a field of a struct. The arrow is while
// somebody writes it.
func (l *lookahead) endsDatum() bool {
	switch l.tok {
	case token.COMMA, token.RPAREN, token.RBRACK, token.RBRACE:
		return true
	}
	return l.isArrow()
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
		case token.SEMICOLON, token.EOF:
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
//
// A keyword of goty is like a name: what comes next does not change with that, and then the
// parser gives the error in its place.
func (l *lookahead) next() {
	// Scanning ahead adds errors that the parser will get again.
	defer func(errors scanner.ErrorList) { l.p.errors = errors }(l.p.errors)
	joins := l.tok == token.IDENT && (l.lit == "is" || l.lit == "in") // see joinLine
	for !l.valueEnd {
		level := l.s.ValueLevel()
		if l.pos, l.tok, l.lit = l.s.Scan(); l.p.valueLev > 0 && level == l.p.valueLev && goesOnWithString(l.tok, l.lit) {
			l.tok, l.valueEnd = token.EOF, true
		}
		if l.tok == token.ILLEGAL && scanner.IsKeyword(l.lit) {
			l.tok = token.IDENT
		}
		if l.tok != token.COMMENT && !(joins && l.tok == token.SEMICOLON && l.lit == "\n") {
			return
		}
	}
}

func (l *lookahead) isArrow() bool { return l.tok == token.ILLEGAL && l.lit == "=>" }

// group goes to the token after the one that closes the parentheses, brackets
// or braces that the current token opens. It reports whether there is one.
func (l *lookahead) group() bool { return l.groupUntil(func() bool { return false }) }

// patterns is group for those that have patterns. An arrow in them is that of an arm: what
// closes its match expression, or a block in it, does not close them.
func (l *lookahead) patterns() bool { return l.groupUntil(l.isArrow) }

// groupUntil is group, but there is none if the group has, not in another one nor in a value of
// a string, a token for which isEnd returns true.
func (l *lookahead) groupUntil(isEnd func() bool) bool {
	closing := make([]token.Token, 0, 16)
	level := l.s.ValueLevel()
	for l.tok != token.EOF {
		if len(closing) == 1 && l.s.ValueLevel() == level && isEnd() {
			return false
		}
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
// lambda: an expression or a block. A statement without braces is an error, but for
// one that begins with an expression, as n++, if short is true: it is in a block without
// them. The statement can take the semicolon after it, which took reports.
func (p *parser) parseResult(what string, short bool) (x ast.Expr, body *ast.BlockStmt, took bool) {
	isStmt := false
	switch p.tok {
	case token.LBRACE:
		return nil, p.parseBlockStmt(), false
	case token.BREAK, token.CONST, token.CONTINUE, token.DEFER, token.FALLTHROUGH, token.FOR, token.GOTO,
		token.RETURN, token.SELECT, token.SWITCH, token.TYPE, token.VAR:
		isStmt = true
	case token.GO:
		isStmt = !p.startsGoExpr()
	case token.ILLEGAL:
		isStmt = (p.isKeyword("assert") || p.isKeyword("errdefer")) && !p.isMisused() || p.isKeyword("use") && p.startsUse()
	}
	if isStmt {
		p.error(p.pos, "a statement in "+what+" must be in {}")
		pos := p.pos
		return nil, &ast.BlockStmt{Lbrace: pos, List: []ast.Stmt{p.parseStmt()}}, true
	}
	x = p.parseExpr()
	if s := p.parseRestOfStmt(x); s != nil {
		if a, ok := s.(*ast.AssignStmt); !short || ok && a.Tok == token.DEFINE { // nothing would use the variable
			p.error(x.Pos(), "a statement in "+what+" must be in {}")
		}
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
	if p.isCoalesceAssign() {
		p.next()
		return &ast.AssignStmt{Lhs: []ast.Expr{x}, TokPos: pos, Tok: token.ASSIGN, Rhs: []ast.Expr{p.parseRhs()}, Coalesce: true}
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

// parseOptional parses the "?" after the name of a field that can be absent, if it is there,
// and returns its position:
//
//	FieldDecl = /* those of Go */ | identifier "?" Type [ Tag ]
func (p *parser) parseOptional() token.Pos {
	if !p.isQuestion() {
		return token.NoPos
	}
	p.goty = true
	pos := p.pos
	if !p.optional.IsValid() {
		p.optional = pos
	}
	p.next()
	return pos
}

// endsField reports whether the current token comes after the type of a field, and not before it.
func (p *parser) endsField() bool {
	return p.tok == token.SEMICOLON || p.tok == token.RBRACE || p.tok == token.STRING || p.tok == token.ASSIGN || p.isAttributes()
}

// missingOptionalType reports that a field called name with a "?" has no type.
func (p *parser) missingOptionalType(name *ast.Ident) ast.Expr {
	p.error(p.pos, "expected the type of "+name.Name+" after the ?: an embedded field cannot be absent")
	return &ast.BadExpr{From: p.pos, To: p.pos}
}

// checkOptional reports a "?" that is not between the name of a field and its type: that at
// optional, if any, for several names, or the current token.
func (p *parser) checkOptional(names []*ast.Ident, optional token.Pos) {
	if optional.IsValid() && len(names) > 1 {
		p.error(optional, "a ? is for one field, which needs its own type")
	}
	if !p.isQuestion() {
		return
	}
	switch {
	case names == nil:
		p.error(p.pos, "an embedded field cannot have a ?: only one with a name can be absent")
	case optional.IsValid():
		p.error(p.pos, "a field can only have one ?, after its name")
	default:
		p.error(p.pos, "the ? of a field must come after its name: "+names[0].Name+"? T")
	}
	p.next()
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
const attributesPlace = "before a type or an enum outside functions, or after a field or a variant, on its line"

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
//	Attribute  = identifier [ ":" ( Expression | Type { "," Type } ) ]
//
// The attribute implements is the one with types, and the last one.
func (p *parser) parseAttributes() *ast.Attributes {
	if p.trace {
		defer un(trace(p, "Attributes"))
	}

	list := &ast.Attributes{At: p.pos}
	p.next()
	p.exprLev++
	ok := true
	for p.tok == token.IDENT {
		a := &ast.Attribute{Name: p.parseIdent()}
		list.List = append(list.List, a)
		if p.tok == token.COLON {
			a.Colon = p.pos
			p.next()
			if a.Name.Name == "implements" {
				ok = p.parseImplements(a)
				break
			}
			a.Value = p.parseRhs()
		}
		if p.tok != token.COMMA {
			break
		}
		a.Commas = append(a.Commas, p.pos)
		p.next()
	}
	p.exprLev--
	switch {
	case !ok:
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
		if p.tok == token.SEMICOLON || p.tok == token.RBRACE || p.beginsDecl() {
			return list
		}
		p.next()
	}
	list.Rbrack = p.pos
	p.next()
	return list
}

// parseImplements parses the interfaces of a, the attribute implements, up to the end of the
// list of attributes. It returns false after reporting that something is wrong after them.
func (p *parser) parseImplements(a *ast.Attribute) bool {
	for {
		at := p.pos
		if p.beginsDecl() { // the ] is missing, and what comes next is not a type
			p.errorExpected(at, "type")
			a.Types = append(a.Types, &ast.BadExpr{From: at, To: at})
			return false
		}
		a.Types = append(a.Types, p.parseType())
		if p.tok == token.COLON && len(a.Commas) > 0 {
			p.error(at, "the attribute implements must be the last one, because its types end at the ]")
			return false
		}
		if p.tok != token.COMMA {
			sel, ok := a.Types[len(a.Types)-1].(*ast.SelectorExpr)
			return !ok || sel.Sel.Name != "" // otherwise, the error is that there is no name after the dot
		}
		a.Commas = append(a.Commas, p.pos)
		p.next()
		if p.tok == token.RBRACK {
			return true
		}
	}
}

// beginsDecl reports whether the current token cannot be in a list of attributes, because
// another declaration begins there, or the file ends.
func (p *parser) beginsDecl() bool {
	switch p.tok {
	case token.TYPE, token.VAR, token.CONST, token.IMPORT, token.EOF:
		return true
	}
	return p.isKeyword("enum") || p.atNextDecl()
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
	x.X, x.Body, _ = p.parseResult("a lambda", false)
	return x
}

// parseAttributesBefore parses the attributes at the current token, which are for what comes
// next. doc is the documentation, if it is before them.
func (p *parser) parseAttributesBefore() (attrs *ast.Attributes, doc *ast.CommentGroup) {
	p.goty = true
	doc = p.leadComment
	attrs = p.parseAttributes()
	if !attrs.Rbrack.IsValid() && p.tok == token.SEMICOLON { // the comma of the last line is missing
		if p.next(); p.tok == token.RBRACK {
			attrs.Rbrack = p.pos
			p.next()
		}
	}
	var more []token.Pos
	for p.isAttributes() || p.tok == token.SEMICOLON && p.lit == "\n" {
		if p.isAttributes() {
			more = append(more, p.pos)
			p.parseAttributes()
			continue
		}
		p.next()
	}
	what := "a type"
	if p.isKeyword("enum") {
		what = "an enum"
	}
	for _, pos := range more {
		p.error(pos, "all the attributes of "+what+" must be in one list: @[a, b]")
	}
	return attrs, doc
}

// parseDeclAttributes parses the attributes at the current token, and the declaration
// of the enum or the type that they are for. If there is none, it reports an error, and the
// declaration that it returns is that of a type without a name.
func (p *parser) parseDeclAttributes() ast.Decl {
	attrs, doc := p.parseAttributesBefore()
	switch {
	case p.isKeyword("enum"):
		d := p.parseEnumDecl()
		d.Attrs = attrs
		if doc != nil {
			d.Doc = doc
		}
		return d
	case p.tok == token.TYPE:
		d := p.parseGenDecl(token.TYPE, p.parseTypeSpec)
		if doc != nil {
			d.Doc = doc
		}
		if d.Lparen.IsValid() {
			p.error(attrs.Pos(), "the attributes of a type in a group must come before it, inside the parentheses")
		} else {
			d.Attrs = attrs
		}
		return d
	}
	if attrs.Rbrack.IsValid() { // otherwise, there is an error
		p.error(attrs.Pos(), "attributes must come "+attributesPlace)
	}
	if p.tok == token.SEMICOLON {
		p.next()
	}
	// The type is not there yet, and an editor needs to know what is in the attributes.
	none := &ast.BadExpr{From: p.pos, To: p.pos}
	return &ast.GenDecl{Doc: doc, Attrs: attrs, TokPos: p.pos, Tok: token.TYPE, Specs: []ast.Spec{
		&ast.TypeSpec{Name: &ast.Ident{NamePos: p.pos, Name: "_"}, Type: none},
	}}
}

// checkLocalTypes reports an error if there are attributes in d, a declaration in a function.
func (p *parser) checkLocalTypes(d ast.Decl) {
	if d, ok := d.(*ast.GenDecl); ok {
		for _, s := range d.Specs {
			if s, ok := s.(*ast.TypeSpec); ok && s.Attrs != nil {
				p.error(s.Attrs.Pos(), "attributes must come "+attributesPlace)
			}
		}
	}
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
		d.Variants = append(d.Variants, p.parseVariant(d))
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
//
// In d, if it is an enum of errors, it can have both.
func (p *parser) parseVariant(d *ast.EnumDecl) *ast.Variant {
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
		if v.Params != nil && !d.IsError() {
			if isText(v.Value) {
				p.error(v.Assign, "a variant with data has a message only in an enum of errors: enum "+d.Name.Name+" error {")
			} else {
				p.error(v.Assign, "a variant with data cannot have a value")
			}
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

// isText reports whether e is the literal of a string, maybe with values inside.
func isText(e ast.Expr) bool {
	if lit, ok := e.(*ast.BasicLit); ok {
		return lit.Kind == token.STRING
	}
	_, ok := e.(*ast.StringExpr)
	return ok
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
		tok, _ := p.peek()
		return tok != token.RPAREN // what is missing there is a comma
	}
	return p.tok == token.RBRACE || p.tok == token.EOF || p.atNextDecl()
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
	if p.isKeyword("enum") {
		return p.parseLocalEnum()
	}
	p.error(attrs.Pos(), "attributes must come "+attributesPlace)
	return &ast.BadStmt{From: attrs.Pos(), To: attrs.End()}
}

// goFor resolves the names in a loop that runs at the same time for all the elements.
func (r *resolver) goFor(x *ast.GoForExpr) {
	if x.Limit != nil {
		ast.Walk(r, x.Limit)
	}
	ast.Walk(r, x.X)
	r.openScope(x.Pos())
	defer r.closeScope()
	var vars []ast.Expr
	for _, v := range []ast.Expr{x.Key, x.Value} {
		if v != nil {
			vars = append(vars, v)
		}
	}
	if x.Tok == token.DEFINE {
		r.walkLHS(vars)
		r.shortVarDecl(&ast.AssignStmt{Lhs: vars, Tok: token.DEFINE, TokPos: x.TokPos})
	} else {
		r.walkExprs(vars)
	}
	ast.Walk(r, x.Body)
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
	if d.Attrs != nil {
		ast.Walk(r, d.Attrs)
	}
	for _, v := range d.Variants {
		r.openScope(v.Pos())
		if v.Params != nil {
			r.resolveList(v.Params)
			r.declareList(v.Params, ast.Var) // for the message of an error
		}
		if v.Value != nil {
			ast.Walk(r, v.Value)
		}
		r.closeScope()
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
	if strings.HasPrefix(p.lit, `"""`) {
		return `"""`
	}
	return "'" + p.lit[:1] + "'"
}

// parseString parses a string with values inside:
//
//	String = "$" ( '"' { text | Value } '"' | "`" { text | Value } "`" | `"""` { text | Value } `"""` )
//	Value  = "{" Expression [ ":" format ] "}"
func (p *parser) parseString() *ast.StringExpr { return p.parseText(false) }

// isBlock reports whether the current token is a literal between """.
func (p *parser) isBlock() bool { return p.tok == token.STRING && strings.HasPrefix(p.lit, `"""`) }

// parseBlock completes x, the literal of the current token, if it is between """.
func (p *parser) parseBlock(x *ast.BasicLit) {
	if p.isBlock() {
		x.Block = p.newBlock(x.ValuePos, x.Value, nil)
		x.Value = strconv.Quote(x.Block.Text())
	}
}

// newBlock returns the block of the literal text at pos, and reports what is wrong in it. See
// [ast.NewBlock].
func (p *parser) newBlock(pos token.Pos, text string, values [][2]int) *ast.Block {
	b, errs := ast.NewBlock(text, values)
	for _, err := range errs {
		p.error(pos+token.Pos(err.Offset), err.Msg)
	}
	return b
}

// noBlock reports the literal of the current token if it is between """, where what, which is
// also for the tools of Go, cannot be so. Then it returns its block, and p.lit is its text.
func (p *parser) noBlock(what string) *ast.Block {
	if !p.isBlock() {
		return nil
	}
	p.error(p.pos, what+` cannot be between """`)
	b, _ := ast.NewBlock(p.lit, nil)
	p.lit = strconv.Quote(strings.TrimSpace(b.Text()))
	return b
}

// parseTextPattern parses the pattern for a text, a string whose values are variables:
//
//	Text     = "$" ( '"' { text | "{" TextPart "}" } '"' | ... ) // with the same quotes as String
//	TextPart = identifier [ Type ]
func (p *parser) parseTextPattern() *ast.StringExpr { return p.parseText(true) }

func (p *parser) parseText(pattern bool) *ast.StringExpr {
	defer decNestLev(incNestLev(p))

	if p.trace {
		defer un(trace(p, "String"))
	}

	x := &ast.StringExpr{Dollar: p.pos, Pattern: pattern}
	parse := p.parseRhs
	if pattern {
		parse = p.parseTextPart
	}
	end := p.pos + token.Pos(len(p.lit))
	for p.scanner.OpensValue() {
		v := &ast.StringValue{Lbrace: end - 1}
		v.X = p.parseStringValue(v.Lbrace, parse)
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
				if pattern {
					p.error(v.Colon, "a value in a pattern has no format: its type says how it is read, as in {n int}")
				} else {
					p.checkFormat(v)
				}
			}
		}
		end = p.pos + token.Pos(len(p.lit))
	}
	if p.text == "" {
		p.text = string(p.src) // once, as a string can have many others in it
	}
	x.Text = p.text[p.file.Offset(x.Dollar):p.file.Offset(end)]
	if strings.HasPrefix(x.Text, `$"""`) {
		values := make([][2]int, len(x.Values))
		for i, v := range x.Values {
			values[i] = [2]int{int(v.Lbrace - x.Dollar), int(max(v.Rbrace, v.X.End()) - x.Dollar)}
		}
		x.Block = p.newBlock(x.Dollar, x.Text, values)
	}
	p.next()
	return x
}

// parseTextPart parses the variable that takes a part of a text in a pattern, or anything else
// that is in its place, for the type checker to say what is wrong.
func (p *parser) parseTextPart() ast.Expr {
	if p.tok != token.IDENT && !p.atKeyword() {
		return p.parseRhs()
	}
	l := p.look()
	l.next()
	isType := l.tok == token.IDENT || startsType[l.tok] && l.tok != token.MUL && l.tok != token.ARROW
	switch {
	case l.tok == token.LPAREN: // a call, which the checker rejects
		return p.parseRhs()
	case l.valueEnd:
		return p.parseIdent()
	case isType || l.typ() && l.valueEnd:
		v := &ast.PatternVar{Name: p.parseIdent()}
		v.Type = p.parseType()
		return v
	}
	return p.parseRhs()
}

// parseStringValue parses with parse what is after the brace of a string, and goes to
// the token after it, which goes on with the string.
func (p *parser) parseStringValue(lbrace token.Pos, parse func() ast.Expr) (x ast.Expr) {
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
	} else if x = parse(); !p.valueEnd {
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
	if v.IsArg() {
		return // the type checker sees whether it is in a query
	}
	verb, ok := v.Verb()
	if !ok {
		p.error(v.Colon+1, "the format of a value in a string is as those of package fmt, without the %, such as .2f or 5d")
	} else if strings.HasSuffix(verb, "w") && v.Format != "w" {
		// Only errors.New can have it, which the type checker sees.
		p.error(v.Colon+1, "the format w has no flags, width or precision: it is {err:w}")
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
			names = append(names, nil) // the type checker sees whether the others are in their places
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

// parseErrdefer parses a deferred call for when the function returns an error:
//
//	ErrdeferStmt = "errdefer" Expression
func (p *parser) parseErrdefer() ast.Stmt {
	if p.trace {
		defer un(trace(p, "ErrdeferStmt"))
	}

	pos := p.pos
	p.next()
	call := p.parseCallExpr("errdefer")
	p.expectSemi()
	if call == nil {
		return &ast.BadStmt{From: pos, To: pos + token.Pos(len("errdefer"))}
	}
	return &ast.DeferStmt{Defer: pos, Call: call, OnError: true}
}

// parseAssert parses a condition that has to be true in a test:
//
//	AssertStmt = "assert" Expression [ "," Expression ]
func (p *parser) parseAssert() ast.Stmt {
	if p.trace {
		defer un(trace(p, "AssertStmt"))
	}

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

// startsUse reports whether the current token, "use", begins the statement: there is a name
// after it, or nothing, which is an error.
func (p *parser) startsUse() bool {
	switch tok, lit := p.peek(); {
	case tok == token.IDENT:
		return true
	case tok == token.ILLEGAL && scanner.IsKeyword(lit):
		// Another keyword cannot be the name either, unless it is an operator after this one.
		return lit != "in" && lit != "is"
	case tok == token.SEMICOLON && lit == "\n", tok == token.RBRACE, tok == token.EOF:
		p.error(p.pos+token.Pos(len(p.lit)), "expected a variable after use: "+useExample)
		p.tok = token.IDENT
	}
	return false
}

const useExample = "use f := os.Open(path)?"

// parseUse parses a variable whose value is closed at the end of its block:
//
//	UseStmt = "use" identifier ":=" Expression
func (p *parser) parseUse() ast.Stmt {
	if p.trace {
		defer un(trace(p, "UseStmt"))
	}

	s := &ast.UseStmt{Use: p.pos}
	p.next()
	at := p.pos
	s.Decl, _ = p.parseSimpleStmt(basic)
	switch d, ok := s.Decl.(*ast.AssignStmt); {
	case !ok || d.Tok != token.DEFINE:
		p.error(at, "use declares a variable: "+useExample)
	case len(d.Lhs) != 1:
		p.error(at, "use declares only one variable: "+useExample)
	}
	p.expectSemi()
	return s
}
