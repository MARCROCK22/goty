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
func (p *parser) startsMatch() bool {
	if p.lit != "match" {
		return false
	}
	depth := 0
	for tok := range p.ahead {
		switch tok {
		case token.LPAREN:
			if p.exprLev < 0 {
				return false
			}
			depth++
			continue
		case token.RPAREN:
			depth--
			continue
		case token.EOF:
			return false
		}
		switch {
		case depth > 0:
		case depth == 0 && tok == token.LBRACE:
			return true
		default:
			return depth == 0 && (tok.IsLiteral() || startsSubject[tok])
		}
	}
	return false
}
