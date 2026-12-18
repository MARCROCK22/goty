package ast

import "go/token"

// This file holds the nodes of goty's own syntax. The parser sets File.Goty in
// files that use it.

// An IfExpr node represents an if expression:
//
//	if Init; Cond { Then } else { Else }
type IfExpr struct {
	If      token.Pos // position of "if" keyword
	Init    Stmt      // initialization statement; or nil
	Cond    Expr      // condition
	Then    *Branch
	ElsePos token.Pos // position of "else" keyword; or token.NoPos if it is missing
	Else    Expr      // *Branch, *IfExpr or *BadExpr
}

// A Branch node represents an expression in braces: a branch of an if
// expression.
type Branch struct {
	Lbrace token.Pos // position of "{"
	X      Expr      // the expression; *BadExpr if it is missing
	Rbrace token.Pos // position of "}", if any (may be missing due to syntax error)
}

func (x *IfExpr) Pos() token.Pos { return x.If }
func (x *Branch) Pos() token.Pos { return x.Lbrace }

func (x *IfExpr) End() token.Pos { return x.Else.End() }
func (x *Branch) End() token.Pos {
	if x.Rbrace.IsValid() {
		return x.Rbrace + 1
	}
	return x.X.End()
}

func (*IfExpr) exprNode() {}
func (*Branch) exprNode() {}

// walkGoty walks the children of a node of goty's syntax. It reports whether
// node is one.
func walkGoty(v Visitor, node Node) bool {
	switch n := node.(type) {
	case *IfExpr:
		if n.Init != nil {
			Walk(v, n.Init)
		}
		Walk(v, n.Cond)
		Walk(v, n.Then)
		Walk(v, n.Else)

	case *Branch:
		Walk(v, n.X)

	default:
		return false
	}
	return true
}
