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
	// Scanning ahead adds errors that the parser will get again.
	defer func(errors scanner.ErrorList) { p.errors = errors }(p.errors)
	s := p.scanner
	for {
		_, tok, _ := s.Scan()
		if tok != token.COMMENT {
			return tok == token.ELSE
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
		case token.FUNC, token.TYPE, token.IMPORT:
			if p.file.PositionFor(p.pos, false).Column == 1 {
				return
			}
		}
		p.next()
	}
}
