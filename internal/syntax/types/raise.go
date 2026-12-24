package types

import (
	"fmt"
	"go/token"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// The "?" after a variant of an enum of errors, which is never nil: the function around always
// returns it. There is no value, and nothing runs after it, as after a call of panic, so both can be
// where the others have the value of an expression:
//
//	item := s.items[id] ?? StoreError.NotFound("item", id)?
//	handle := handlers[name] ?? panic($"no handler {name}")
//
//	price := match kind {
//		"book" => 10,
//		_      => StoreError.NotFound(kind, id)?,
//	}
//
// After another value of the type of the enum, which can be nil, the function goes on if it is.

// IsErrorEnum reports whether t is an enum with data whose values are errors: one of errors, or one
// that declares the method Error. It is an interface, so that a nil one is a nil error too.
func IsErrorEnum(t Type) bool {
	if t == nil {
		return false
	}
	enum := EnumOf(t)
	return enum != nil && enum.HasData() && (enum.IsError() || Implements(t, universeError.Underlying().(*Interface)))
}

// isRaise reports whether e is a variant of an enum of errors with a "?" after it. The variant can
// have errors.
func (check *Checker) isRaise(e ast.Expr) bool {
	try, _ := ast.Unparen(e).(*ast.TryExpr)
	return try != nil && try.Chain == nil && check.isErrorVariant(try.X)
}

// isErrorVariant reports whether e is a variant of an enum of errors: see IsErrorEnum.
func (check *Checker) isErrorVariant(e ast.Expr) bool {
	e = ast.Unparen(e)
	if call, ok := e.(*ast.CallExpr); ok {
		e = call.Fun
	}
	sel, _ := e.(*ast.SelectorExpr)
	if sel == nil {
		return false
	}
	v := check.variantOf(sel)
	return v != nil && IsErrorEnum(v.enum.obj.typ)
}

// neverGoesOn reports whether e, the whole of what gives a value, is a call of panic or the "?"
// that always returns, neither of which has one.
func (check *Checker) neverGoesOn(e ast.Expr) bool { return check.isPanicCall(e) || check.isRaise(e) }

// raise notes that e always returns from the function around.
func (check *Checker) raise(e *ast.TryExpr) {
	check.leaves(e)
	if check.Raises != nil {
		check.Raises[e] = true
	}
}

// leaves notes that e, an expression without a value, is one because nothing runs after it.
func (check *Checker) leaves(e ast.Expr) {
	if check.leaving == nil {
		check.leaving = make(map[ast.Expr]bool)
	}
	check.leaving[e] = true
}

// A branchOf is what an expression is a branch of: another expression, or something with a type
// that is known.
type branchOf struct {
	expr ast.Expr
	typ  Type
}

// branch type-checks e, a branch of an expression, as expr does. It reports whether e never gives
// it a value, because it is the "?" that always returns, a call of panic, or an if or match
// expression without any: the value comes from the others.
func (check *Checker) branch(T *target, x *operand, e ast.Expr, of branchOf) (leaves bool) {
	inner := ast.Unparen(e)
	if check.isPanicCall(inner) {
		check.leaves(inner)
	}
	check.branchExpr = inner
	check.rawExpr(T, x, e, nil, false)
	if x.mode() == novalue && check.leaving[inner] {
		switch inner.(type) {
		case *ast.IfExpr, *ast.MatchExpr:
			if check.noValues == nil {
				check.noValues = make(map[ast.Expr]branchOf)
			}
			check.noValues[inner] = of
		}
		return true
	}
	check.exclude(x, 1<<novalue|1<<builtin|1<<typexpr)
	check.singleValue(x)
	return false
}

// noValue makes x the value of e, an if or match expression whose branches never have one. That is
// an error, unless e is a branch of another expression.
func (check *Checker) noValue(x *operand, e ast.Expr, isBranch bool, code Code, msg string) {
	x.expr = e
	if !isBranch {
		check.error(e, code, msg)
		x.invalidate()
		return
	}
	x.mode_ = novalue
	check.leaves(e)
}

// recordNoValues gives the if and match expressions that have no value the type of the one that they
// are a branch of. A block in one of their arms can be a function literal in the translation, which
// needs it.
func (check *Checker) recordNoValues() {
	for e, of := range check.noValues {
		if check.NoValues != nil {
			check.NoValues[e] = true
		}
		for of.typ == nil {
			outer, ok := check.noValues[ast.Unparen(of.expr)]
			if !ok {
				of.typ = check.Types[of.expr].Type
				break
			}
			of = outer
		}
		if of.typ != nil && isValid(of.typ) {
			check.recordTypeAndValue(e, value, of.typ, nil)
		}
	}
}

// adviceFor returns what a message about values, some of which have another type than the others of
// their expression, adds if one of them is a variant of an enum of errors: most likely, it lacks
// the "?". result is the errorResult of the function around, which has to take it.
func (check *Checker) adviceFor(result Type, values ...*operand) string {
	if result == nil {
		return ""
	}
	for _, v := range values {
		e := ast.Unparen(v.expr)
		if call, ok := e.(*ast.CallExpr); ok {
			e = call.Fun
		}
		// The scope can be another one by now, so variantOf is not for this.
		sel, _ := e.(*ast.SelectorExpr)
		if sel == nil || !IsErrorEnum(v.typ()) || EnumOf(v.typ()).Variant(sel.Sel.Name) == nil || !check.namesType(sel.X) {
			continue
		}
		if !isError(result) && !Identical(result, v.typ()) {
			continue
		}
		without := ""
		if check.returned[v.expr] {
			without = " without the return"
		}
		return fmt.Sprintf(" (to return the error, write %s?%s)", ExprString(ast.Unparen(v.expr)), without)
	}
	return ""
}

// errorResult returns the type of the error that a "?" returns from the function around: that of its
// last result, which is error or an enum of errors, or nil if it is neither. The body of a go for
// gives any error.
func (check *Checker) errorResult() Type {
	switch {
	case check.sig == nil:
	case check.eachOf() != nil:
		return universeError
	default:
		if n := check.sig.results.Len(); n > 0 && endsInError(check.sig.results.vars[n-1].typ) {
			return check.sig.results.vars[n-1].typ
		}
	}
	return nil
}

// givenErrors returns the types of the errors that a "?" after e returns. x is the value of e, with
// them.
func (check *Checker) givenErrors(x *operand, e ast.Expr) (list []Type) {
	if calls, ok := ast.Unparen(e).(*ast.GoExpr); ok {
		for _, g := range check.groups[calls] {
			if n := len(g) - 1; n >= 0 && endsInError(g[n].typ) {
				list = append(list, g[n].typ)
			}
		}
		return list
	}
	t := x.typ()
	if results, ok := t.(*Tuple); ok && results.Len() > 0 {
		t = results.vars[results.Len()-1].typ
	}
	return []Type{t}
}

// InfersFromError reports whether Go infers the type parameters of sig, a function that takes one
// value, in a call with an error: from it, and from targs, the first of its type arguments.
func InfersFromError(sig *Signature, targs []Type) bool {
	if sig.Params().Len() != 1 {
		return false
	}
	check := NewChecker(&Config{Error: func(error) {}}, token.NewFileSet(), NewPackage("", ""), nil)
	tparams, params := check.renameTParams(nopos, sig.TypeParams().list(), sig.params)
	x := &operand{mode_: value, expr: ast.NewIdent("err"), typ_: universeError}
	return check.infer(x, tparams, targs, params.(*Tuple), []*operand{x}, false, check.newError(CannotInferTypeArgs)) != nil
}

// inEnum reports an error if one of the types in given, those of the errors that the "?" of e
// returns, is not enum, the last result of the function around. what is what is before the "?".
func (check *Checker) inEnum(e *ast.TryExpr, what string, given []Type, enum Type) {
	for _, t := range given {
		if isValid(t) && !Identical(t, enum) {
			check.errorf(e.X, IncompatibleAssign, "cannot use ? on %s: the function returns a value of type %s, and not any error (to say which one, write a function after the ?: err => ...)", what, enum)
			return
		}
	}
}

// namesType reports whether e, which was type-checked, is the name of a type, with its type
// arguments or without them.
func (check *Checker) namesType(e ast.Expr) bool {
	switch x := ast.Unparen(e).(type) {
	case *ast.IndexExpr:
		return check.namesType(x.X)
	case *ast.IndexListExpr:
		return check.namesType(x.X)
	case *ast.SelectorExpr:
		return check.namesType(x.Sel)
	case *ast.Ident:
		_, ok := check.Uses[x].(*TypeName)
		return ok
	}
	return false
}
