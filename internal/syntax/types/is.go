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

// scopeBefore returns a new scope in around for post, the last statement in the header of a loop whose
// condition has opened others. They go on up to the end of the body, but without post, which is in the
// middle. So its own scope is the first one, which is what Innermost finds.
func scopeBefore(around *Scope, post ast.Stmt) *Scope {
	s := NewScope(around, post.Pos(), post.End(), "post")
	list := around.children
	copy(list[1:], list[:len(list)-1])
	list[0] = s
	for i, child := range list {
		child.number = i + 1
	}
	return s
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
	errors := check.errors
	_, list := e.Pattern.(*ast.ListPattern)
	if parts := list || isStructPattern(e.Pattern) || isTextPattern(e.Pattern); subject.valid && !parts && subject.enum == nil && !subject.asksTypes() {
		check.noPattern(e.X, x)
		subject.valid = false
	}

	// Its variables are after the pattern, and not in it.
	check.scope = NewScope(check.scope, e.Pattern.End(), e.End(), "is")
	check.recordScope(e, check.scope)
	m := &matcher{check: check, x: subject, arm: &ast.Arm{Patterns: []ast.Expr{e.Pattern}}, is: true}
	var vals *values
	if subject.valid && m.several(e.Pattern) {
		check.errorf(e.Pattern, InvalidPattern, "only one variant can come after is: for others, use another is after ||")
	} else if T := ast.Unparen(e.Pattern); (isStar(e.Pattern) || check.isType(T)) && !m.isVariant(T) {
		vals = m.typeAlone(e.Pattern, subject)
	} else if subject.valid && m.isVariable(e.Pattern, subject) {
		switch name := e.Pattern.(*ast.Ident); {
		case name.Name != "_" && subject.asksTypes() && check.lookup(name.Name) == nil: // a type or an error with a mistake in its name
			check.errorf(name, UndeclaredName, "undefined: %s", name.Name)
		case name.Name == "_" && subject.isError():
			check.error(name, InvalidPattern, "an error, or the type that errors.As looks for, must come after is: any value is _")
		case subject.isError():
			check.errorf(name, InvalidPattern, "%s is a name for any value: after is, an error needs a variable or a constant that errors.Is looks for, as in (%s), or the type that errors.As looks for, as in *T or (e *T)", name.Name, name.Name)
		case subject.isInterface():
			check.errorf(name, InvalidPattern, "another type than %s must come after is, as in T or (%s T): %s is a name for any value", x.typ(), name.Name, name.Name)
		case name.Name == "_":
			check.errorf(name, InvalidPattern, "a variant of %s must come after is: any value is _", x.typ())
		default:
			m.noVariant(name, subject)
		}
	} else {
		vals = m.pattern(e.Pattern, subject)
		m.declareVars()
		if check.errors > errors {
			m.useVar(e.Pattern)
			vals = nil // the error says what is wrong
		} else if vals != nil && vals.kind == VarPattern {
			m.anyValue(e.Pattern)
			vals = nil
		} else if vals != nil && vals.any() {
			check.errorf(e.Pattern, InvalidPattern, "%s takes any value, so there is nothing to ask", e.Pattern)
			vals = nil
		}
	}
	if vals != nil && vals.kind == ValuePattern && vals.variant == nil {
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

// isStar reports whether e is *T. Right after "is", it is always a type, and in any other
// place it can be the value that a pointer has.
func isStar(e ast.Expr) bool {
	_, ok := e.(*ast.StarExpr)
	return ok
}

// isType reports whether e, a pattern, is a type, by its syntax or by what its name is.
func (check *Checker) isType(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.ArrayType, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType, *ast.StructType:
		return true
	case *ast.StarExpr:
		return check.isType(ast.Unparen(e.X))
	case *ast.Ident:
		_, isType := check.lookup(e.Name).(*TypeName)
		return isType
	case *ast.SelectorExpr:
		if id, ok := e.X.(*ast.Ident); ok {
			if pkg, ok := check.lookup(id.Name).(*PkgName); ok {
				_, isType := check.imported(pkg, e.Sel.Name).(*TypeName)
				return isType
			}
		}
	case *ast.IndexExpr:
		return check.isType(e.X)
	case *ast.IndexListExpr:
		return check.isType(e.X)
	}
	return false
}

// imported returns what name is in the package pkg, or nil.
func (check *Checker) imported(pkg *PkgName, name string) Object {
	if !pkg.imported.cgo {
		return pkg.imported.scope.Lookup(name)
	}
	for _, prefix := range cgoPrefixes { // see selector
		if obj := check.lookup(prefix + name); obj != nil {
			return obj
		}
	}
	return nil
}

// isVariant reports whether p is the name of a variant of the value.
func (m *matcher) isVariant(p ast.Expr) bool {
	id, ok := p.(*ast.Ident)
	return ok && m.x.variant(id.Name) != nil
}

// typeAlone checks p, what is after "is": a type, which the value of x has to have. It is as
// (_ T).
func (m *matcher) typeAlone(p ast.Expr, x *subject) *values {
	check := m.check
	T := check.varType(ast.Unparen(p)) // also for the packages in it, which are not unused
	if !x.valid || !isValid(T) {
		return nil
	}
	if !x.asksTypes() {
		check.errorf(p, InvalidPattern, "a variant of %s must come after is, and %s is a type", x.typ(), ast.Unparen(p))
		return nil
	}
	if _, ok := p.(*ast.ParenExpr); ok {
		check.errorf(p, InvalidPattern, "a type after is has no parentheses: %s is %s", x.expr, ast.Unparen(p))
		return nil
	}
	if !m.asksType(x, T) {
		check.errorf(p, InvalidPattern, "%s has type %s, so there is nothing to ask", x.expr, T)
		return nil
	}
	return m.typed(p, nil, T, x)
}

// noPattern reports that x, the value of e, before "is", has no pattern of the kind that is
// after it.
func (check *Checker) noPattern(e ast.Expr, x *operand) {
	name := func(t Type) string {
		switch t := t.(type) {
		case *Named:
			return t.Origin().obj.name
		case *Alias:
			return t.obj.name
		}
		return "T" // it has no name
	}
	switch u, _ := commonUnder(x.typ(), nil); u := u.(type) {
	case *Slice, *Array:
		check.errorf(e, InvalidPattern, "%s is a slice or an array: after is, it needs a pattern in brackets, as in [x, ...]", e)
		return
	case *Struct:
		check.errorf(e, InvalidPattern, "%s is a struct: after is, it needs a pattern with some of its fields, as in %s{%s}", e, name(x.typ()), fieldsUsage(u))
		return
	case *Pointer:
		if s, ok := u.base.Underlying().(*Struct); ok {
			check.errorf(e, InvalidPattern, "%s is a pointer to a struct: after is, it needs a pattern with some of its fields, as in %s{%s}", e, name(u.base), fieldsUsage(s))
			return
		}
	}
	check.errorf(e, InvalidPattern, "%s is not of an enum nor an interface, so it cannot be one of its variants nor have another type", x)
}

// anyValue reports that p, what is after "is", is a variable with its type, which takes
// any value.
func (m *matcher) anyValue(p ast.Expr) {
	check := m.check
	m.useVar(p)
	if m.x.isError() {
		check.errorf(p, InvalidPattern, "%s takes any value: after is, an error needs a variable or a constant that errors.Is looks for, or another type, which errors.As looks for, as in *T or (e *T)", p)
		return
	}
	if m.x.isInterface() {
		check.errorf(p, InvalidPattern, "another type than %s must come after is: %s takes any value", m.x.typ(), p)
		return
	}
	check.errorf(p, InvalidPattern, "a variant of %s must come after is: %s takes any value", m.x.typ(), p)
}

// useVar marks the variable with its type that p, after "is", can be as used, after an
// error, so that there is no other.
func (m *matcher) useVar(p ast.Expr) {
	if v := m.check.PointerVars[p]; v != nil {
		p = v
	}
	v, _ := p.(*ast.PatternVar)
	if paren, ok := p.(*ast.ParenExpr); ok {
		v, _ = paren.X.(*ast.PatternVar)
	}
	if v == nil {
		return
	}
	if obj, ok := m.check.scope.Lookup(v.Name.Name).(*Var); ok {
		m.check.usedVars[obj] = true
	}
}

// noValue reports that p, what is after "is", is a value.
func (m *matcher) noValue(p ast.Expr) {
	if m.x.isError() {
		m.check.errorf(p, InvalidPattern, "an error, or the type that errors.As looks for, must come after is: to compare with %s, use ==", p)
		return
	}
	if m.x.isInterface() {
		m.check.errorf(p, InvalidPattern, "another type than %s must come after is, as in T or (x T): to compare with %s, use ==", m.x.typ(), p)
		return
	}
	if isTextPattern(p) {
		m.check.errorf(p, InvalidPattern, "%s has no variables: to compare with it, use ==", p)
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
			return m.x.enum != nil && m.check.denotesEnum(p.X) == m.x.enum && !m.x.enum.flag && m.x.variant(p.Sel.Name) != nil
		}
		return false
	}
	return (is(b.X) || m.several(b.X)) && is(b.Y)
}
