package parser

import (
	"go/token"

	"goty/internal/syntax/ast"
	"goty/internal/syntax/scanner"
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

// isQuestion reports whether the current token is a "?", for which go/token
// has no token.
func (p *parser) isQuestion() bool { return p.tok == token.ILLEGAL && p.lit == "?" }

// parseTry parses what follows x, a call:
//
//	"?" [ Expression ]
//
// The expression is the context. It begins with a name, a literal, "func" or
// "if", so that anything else after the "?" goes on with the expression that
// the call is in, as after any operand: f()?.x, f()? + 1, f()?[i].
func (p *parser) parseTry(x ast.Expr) *ast.TryExpr {
	if p.trace {
		defer un(trace(p, "Try"))
	}

	switch ast.Unparen(x).(type) {
	case *ast.CallExpr, *ast.BadExpr:
	default:
		p.error(p.pos, "? must come after a function call")
	}
	t := &ast.TryExpr{X: x, Question: p.pos}
	p.next()
	if p.tok.IsLiteral() || p.tok == token.FUNC || p.tok == token.IF {
		t.Context = p.parseExpr()
	}
	return t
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
func (p *parser) startsMatch() bool {
	if p.lit != "match" {
		return false
	}
	for tok := range p.ahead {
		switch {
		case tok.IsLiteral() || startsSubject[tok]:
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
			if lit == "=>" && len(open) <= 1 {
				return len(open) == 1 && open[0] == token.LBRACE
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
//	Arm = Expression { "," Expression } [ "if" Expression ] "=>" ( Expression | Block )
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
			a.Patterns = append(a.Patterns, p.parseExpr())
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

// parseResult parses what is after the arrow of what, an arm of match or a
// lambda: an expression or a block. A statement without braces is an error. The
// statement can take the semicolon after it, which took reports.
func (p *parser) parseResult(what string) (x ast.Expr, body *ast.BlockStmt, took bool) {
	switch p.tok {
	case token.LBRACE:
		return nil, p.parseBlockStmt(), false
	case token.BREAK, token.CONST, token.CONTINUE, token.DEFER, token.FALLTHROUGH, token.FOR, token.GO, token.GOTO,
		token.RETURN, token.SELECT, token.SWITCH, token.TYPE, token.VAR:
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
// of a lambda: whether there is a "=>" after the ")" that closes it. It only
// looks for that if what follows the "(" can be parameters.
func (p *parser) startsLambda() bool {
	if p.inPattern() {
		return false
	}
	n, depth := 0, 1
	for tok, lit := range p.ahead {
		if depth == 0 {
			return tok == token.ILLEGAL && lit == "=>"
		}
		n++
		if n == 1 && tok != token.RPAREN && tok != token.IDENT || n == 2 && !afterParam[tok] {
			return false
		}
		switch tok {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK, token.RBRACE:
			depth--
		}
	}
	return false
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

// parseLambda parses the rest of a lambda with the given parameters, from its
// arrow:
//
//	Lambda = ( identifier | Parameters ) "=>" ( Expression | Block )
func (p *parser) parseLambda(params *ast.FieldList) *ast.LambdaExpr {
	defer decNestLev(incNestLev(p))

	if p.trace {
		defer un(trace(p, "Lambda"))
	}

	p.goty = true
	x := &ast.LambdaExpr{Params: params, Arrow: p.pos}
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

// parseEnumDecl parses the declaration of an enum:
//
//	"enum" identifier [ TypeParameters ] [ Type ] "{" Variant { sep Variant } [ sep ] "}" ";"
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
		p.advance(declStart)
		return d
	}
	d.Lbrace = p.pos
	p.next()
	if p.tok == token.RBRACE {
		p.error(d.Lbrace, "an enum must have variants")
	}
	for p.tok != token.RBRACE && p.tok != token.EOF && !p.atDecl() {
		d.Variants = append(d.Variants, p.parseVariant())
	}
	if p.tok != token.RBRACE {
		p.errorExpected(p.pos, "'}' after the variants")
		p.advance(declStart)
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
//	Variant = identifier [ Parameters | "=" Expression ]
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
		list.List = p.parseParameterList(nil, nil, token.RPAREN, false)
	}
	list.Closing = p.expect(token.RPAREN)
	switch {
	case len(list.List) == 0:
		p.error(list.Opening, "a variant without data cannot have ()")
		return nil
	case list.List[0].Names == nil:
		p.error(list.List[0].Pos(), "the data of a variant must have names")
		return nil
	}
	return list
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

// lambda resolves the names in a lambda.
func (r *resolver) lambda(x *ast.LambdaExpr) {
	r.openScope(x.Pos())
	defer r.closeScope()
	r.resolveList(x.Params)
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
