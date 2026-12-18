package printer

import (
	"go/token"

	"goty/internal/syntax/ast"
)

// This file prints goty's own syntax.

// ifExpr prints an if expression: on one line if it is on one line in the
// source, otherwise with each branch on lines of its own, as an if statement.
func (p *printer) ifExpr(x *ast.IfExpr) {
	// save/restore composite literal nesting level
	defer func(level int) {
		p.level = level
	}(p.level)
	p.level = 0

	p.ifExprChain(x, p.lineFor(x.Pos()) == p.lineFor(x.End()))
}

func (p *printer) ifExprChain(x *ast.IfExpr, oneLine bool) {
	p.setPos(x.If)
	p.print(token.IF)
	p.controlClause(false, x.Init, x.Cond, nil)
	p.branch(x.Then, oneLine)
	p.print(blank)
	p.setPos(x.ElsePos)
	p.print(token.ELSE, blank)
	switch e := x.Else.(type) {
	case *ast.IfExpr:
		p.ifExprChain(e, oneLine)
	case *ast.Branch:
		p.branch(e, oneLine)
	default:
		p.expr(e)
	}
}

// branch prints an expression in braces.
func (p *printer) branch(b *ast.Branch, oneLine bool) {
	if !oneLine {
		p.block(&ast.BlockStmt{Lbrace: b.Lbrace, List: []ast.Stmt{&ast.ExprStmt{X: b.X}}, Rbrace: b.Rbrace}, 1)
		return
	}
	p.setPos(b.Lbrace)
	p.print(token.LBRACE, blank)
	p.expr(b.X)
	p.print(blank, noExtraLinebreak)
	p.setPos(b.Rbrace)
	p.print(token.RBRACE, noExtraLinebreak)
}

// matchExpr prints a match expression: on one line if it is on one line in the
// source, otherwise with each arm on a line of its own.
func (p *printer) matchExpr(x *ast.MatchExpr) {
	// save/restore composite literal nesting level
	defer func(level int) {
		p.level = level
	}(p.level)
	p.level = 0

	p.setPos(x.Match)
	p.print("match", blank)
	switch subject := stripParens(x.X); {
	case startsSubject(subject):
		p.expr(subject)
	case subject != x.X: // it had parentheses
		p.expr(&ast.ParenExpr{Lparen: x.X.Pos(), X: subject, Rparen: x.X.End() - 1})
	default:
		if _, ok := subject.(*ast.ParenExpr); ok {
			p.expr(subject)
		} else {
			p.expr(&ast.ParenExpr{X: subject})
		}
	}
	p.print(blank)
	p.setPos(x.Lbrace)
	p.print(token.LBRACE)

	if p.lineFor(x.Match) == p.lineFor(x.Rbrace) {
		for i, a := range x.Arms {
			if i > 0 {
				p.print(token.SEMICOLON)
			}
			p.print(blank)
			p.arm(a)
		}
		if len(x.Arms) > 0 {
			p.print(blank)
		}
		p.print(noExtraLinebreak)
		p.setPos(x.Rbrace)
		p.print(token.RBRACE, noExtraLinebreak)
		return
	}

	p.print(indent)
	var line int
	for i, a := range x.Arms {
		p.linebreak(p.lineFor(a.Pos()), 1, ignore, i == 0 || p.linesFrom(line) > 0)
		p.recordLine(&line)
		p.arm(a)
	}
	p.print(unindent)
	p.linebreak(p.lineFor(x.Rbrace), 1, ignore, true)
	p.setPos(x.Rbrace)
	p.print(token.RBRACE)
}

// startsSubject reports whether x can come after "match" without parentheses:
// see the method of the parser with this name.
func startsSubject(x ast.Expr) bool {
	for {
		switch e := x.(type) {
		case *ast.BinaryExpr:
			x = e.X
		case *ast.CallExpr:
			x = e.Fun
		case *ast.CompositeLit:
			x = e.Type
		case *ast.IndexExpr:
			x = e.X
		case *ast.IndexListExpr:
			x = e.X
		case *ast.SelectorExpr:
			x = e.X
		case *ast.SliceExpr:
			x = e.X
		case *ast.TryExpr:
			x = e.X
		case *ast.TypeAssertExpr:
			x = e.X
		case *ast.BasicLit, *ast.FuncLit, *ast.FuncType, *ast.Ident, *ast.IfExpr, *ast.InterfaceType, *ast.MapType, *ast.MatchExpr, *ast.StructType:
			return true
		case *ast.ChanType:
			return e.Dir != ast.RECV
		case *ast.UnaryExpr:
			return e.Op == token.NOT
		default:
			return false
		}
	}
}

// arm prints an arm of a match expression.
func (p *printer) arm(a *ast.Arm) {
	size := len(" =>")
	for _, x := range a.Patterns {
		size += p.nodeSize(x, 100) + len(", ")
	}
	p.exprList(a.Pos(), a.Patterns, 1, 0, a.Arrow, false)
	if a.Guard != nil {
		size += p.nodeSize(a.Guard, 100) + len(" if ")
		p.print(blank)
		p.setPos(a.If)
		p.print(token.IF, blank)
		p.expr(a.Guard)
	}
	p.print(blank)
	p.setPos(a.Arrow)
	p.print(arrow{})
	if a.Body != nil {
		p.funcBody(size, blank, a.Body)
		return
	}
	p.print(blank)
	p.exprList(a.Arrow, []ast.Expr{a.X}, 1, 0, token.NoPos, false)
}

// arrow is the token "=>", for which go/token has no token.
type arrow struct{}

// enumDecl prints the declaration of an enum: on one line if it is on one line
// in the source, otherwise with each variant on a line of its own.
func (p *printer) enumDecl(d *ast.EnumDecl) {
	p.setComment(d.Doc)
	p.setPos(d.Enum)
	p.print("enum", blank)
	p.expr(d.Name)
	if d.TypeParams != nil {
		p.parameters(d.TypeParams, typeTParam)
	}
	if d.Type != nil {
		p.print(blank)
		p.expr(d.Type)
	}
	p.print(blank)
	p.setPos(d.Lbrace)
	p.print(token.LBRACE)

	if p.lineFor(d.Enum) == p.lineFor(d.Rbrace) {
		sep := token.COMMA
		if d.HasData() {
			sep = token.SEMICOLON
		}
		for i, v := range d.Variants {
			if i > 0 {
				p.print(sep)
			}
			p.print(blank)
			p.variant(v, blank)
		}
		p.print(blank, noExtraLinebreak)
		p.setPos(d.Rbrace)
		p.print(token.RBRACE, noExtraLinebreak)
		return
	}

	p.print(indent, formfeed)
	var line int
	for i, v := range d.Variants {
		if i > 0 {
			p.linebreak(p.lineFor(v.Pos()), 1, ignore, p.linesFrom(line) > 0)
		}
		p.setComment(v.Doc)
		p.recordLine(&line)
		p.variant(v, vtab)
		if v.Comment != nil {
			if v.Value == nil {
				p.print(vtab)
			}
			p.print(vtab)
			p.setComment(v.Comment)
		}
	}
	p.print(unindent, formfeed)
	p.setPos(d.Rbrace)
	p.print(token.RBRACE)
}

// variant prints a variant of an enum, without its comments. sep is the space
// before the "=", which are aligned if each variant is on its line.
func (p *printer) variant(v *ast.Variant, sep whiteSpace) {
	p.setPos(v.Pos())
	p.expr(v.Name)
	if v.Params != nil {
		p.parameters(v.Params, funcParam)
	}
	if v.Value != nil {
		p.print(sep)
		p.setPos(v.Assign)
		p.print(token.ASSIGN, blank)
		p.expr(v.Value)
	}
}
