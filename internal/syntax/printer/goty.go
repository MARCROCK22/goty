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
