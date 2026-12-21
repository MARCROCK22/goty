package types

import (
	"go/token"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks x is P, and the scope of the variables of P: where the
// condition holds. In
//
//	if a && x is Shape.Circle(r) && r > 2 {
//		...
//	}
//
// r is in r > 2 and in the block, but not in an "else". So x is P opens a scope, which
// goes on after it: in the operands of && operations that come next, and in what runs
// if the whole condition is true. Anything else, such as a "!", ends it.

// condition type-checks e, the condition of a statement or something like it. The
// scopes that its variables have stay open, until closeScopes.
func (check *Checker) condition(x *operand, e ast.Expr) {
	check.keepVars = true
	check.expr(nil, x, e)
}

// closeScopes closes the scopes that conditions have opened since around was the
// current one. They end at end.
func (check *Checker) closeScopes(around *Scope, end token.Pos) {
	for s := check.scope; s != around; s = s.parent {
		s.end = end
	}
	check.scope = around
}

// declaresVars reports whether e can open a scope that goes on after it.
func declaresVars(e ast.Expr) bool {
	switch e := ast.Unparen(e).(type) {
	case *ast.BinaryExpr:
		return e.Op == token.LAND
	case *ast.IsExpr:
		return true
	}
	return false
}

// isExpr type-checks the expression e.
func (check *Checker) isExpr(x *operand, e *ast.IsExpr) {
	check.expr(nil, x, e.X)
	check.assignment(x, nil, "is")
	check.hasCallOrRecv = true // it is never a constant
	subject := check.subject(*x)
	if subject.valid && subject.enum == nil && !subject.isError() {
		check.errorf(e.X, InvalidPattern, "%s is not of an enum nor an error, so it cannot be one of its variants", x)
		subject.valid = false
	}

	// Its variables are after the pattern, and not in it.
	check.scope = NewScope(check.scope, e.Pattern.End(), e.End(), "is")
	check.recordScope(e, check.scope)
	m := &matcher{check: check, x: subject, arm: &ast.Arm{Patterns: []ast.Expr{e.Pattern}}, is: true}
	var vals *values
	if subject.valid && m.several(e.Pattern) {
		check.errorf(e.Pattern, InvalidPattern, "only one variant can come after is: for others, use another is after ||")
	} else if subject.valid && m.isVariable(e.Pattern, subject) {
		switch name := e.Pattern.(*ast.Ident); {
		case subject.isError():
			check.errorf(name, InvalidPattern, "%s is a name for any value: after is, an error needs a variable or a constant that errors.Is looks for, as in (%s), or a variable of the type that errors.As looks for, as in (e *T)", name.Name, name.Name)
		case name.Name == "_":
			check.errorf(name, InvalidPattern, "a variant of %s must come after is: any value is _", x.typ())
		default:
			m.noVariant(name, subject)
		}
	} else {
		vals = m.pattern(e.Pattern, subject)
	}
	if vals != nil && vals.variant == nil && vals.kind != ErrorPattern && vals.kind != ErrorTypePattern {
		m.noValue(e.Pattern)
		vals = nil
	}
	if vals == nil {
		x.invalidate()
		return
	}
	x.mode_ = value
	x.typ_ = Typ[UntypedBool]
	x.val = nil
}

// noValue reports that p, what is after "is", is a value.
func (m *matcher) noValue(p ast.Expr) {
	if m.x.isError() {
		m.check.errorf(p, InvalidPattern, "an error, or the type that errors.As looks for, must come after is: to compare with %s, use ==", p)
		return
	}
	m.check.errorf(p, InvalidPattern, "a variant of %s must come after is: to compare with %s, use ==", m.x.typ(), p)
}

// several reports whether p is several variants of the enum with "|" between them.
func (m *matcher) several(p ast.Expr) bool {
	b, _ := p.(*ast.BinaryExpr)
	if b == nil || b.Op != token.OR {
		return false
	}
	is := func(p ast.Expr) bool {
		if call, ok := p.(*ast.CallExpr); ok {
			p = call.Fun
		}
		switch p := p.(type) {
		case *ast.Ident:
			return m.x.variant(p.Name) != nil
		case *ast.SelectorExpr:
			return m.check.denotesEnum(p.X) == m.x.enum && !m.x.enum.flag && m.x.variant(p.Sel.Name) != nil
		}
		return false
	}
	return (is(b.X) || m.several(b.X)) && is(b.Y)
}
