package types

import (
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks the operators for values that can be nil: ?. and ??.

// nilSafe type-checks x, the value before a "?.", which is not a call that
// returns an error: if it is nil, the rest of the chain of e is skipped.
func (check *Checker) nilSafe(x *operand, e *ast.TryExpr) {
	check.exclude(x, 1<<novalue|1<<builtin|1<<typexpr)
	check.singleValue(x)
	check.settle(x)
	if !x.isValid() {
		return
	}
	switch {
	case !isValid(x.typ()):
		x.invalidate() // an error was reported, or will be
		return
	case x.isNil():
		check.error(x, UntypedNilUse, "cannot use ?. on nil")
		check.nilOpenExpr(x)
		x.invalidate()
		return
	case !hasNil(x.typ()):
		if _, ok := ast.Unparen(e.X).(*ast.CallExpr); ok {
			check.errorf(x, InvalidCall, "cannot use ? on %s: its last result is not error, and it is never nil", x)
		} else {
			check.errorf(x, InvalidCall, "cannot use ?. on a value that is never nil: %s", x)
		}
		x.invalidate()
		return
	}
	x.mode_ = value // the rest has a copy of it
	if check.chains == nil {
		check.chains = make(map[ast.Expr]bool)
	}
	check.chains[e.Chain] = true
	if check.Chains != nil && !slices.Contains(check.Chains[e.Chain], e) { // some expressions are checked twice
		check.Chains[e.Chain] = append(check.Chains[e.Chain], e)
	}
}

// endChain makes x, the value of an operand with a "?.", the one that it has
// together with the zero value for when the rest was skipped: it is not a
// variable.
func (check *Checker) endChain(x *operand) {
	check.hasCallOrRecv = true // so that it is not a constant, as in len(x?.array)
	if x.isValid() && x.mode() != novalue {
		x.mode_ = value
	}
}

// coalesceExpr type-checks a ?? b. The value has the type of a if b can be
// assigned to it. Otherwise, it has the one of what a points to, if b can be
// assigned to that, or the type of b.
func (check *Checker) coalesceExpr(x *operand, e *ast.CoalesceExpr) {
	check.rawExpr(nil, x, e.X, nil, false)
	inMap := x.mode() == mapindex
	check.exclude(x, 1<<novalue|1<<builtin|1<<typexpr)
	if _, ok := ast.Unparen(e.X).(*ast.GoExpr); ok && x.isValid() {
		check.error(x, InvalidCall, "the left of ?? cannot be go (...): put its results in variables")
		x.invalidate()
	}
	canFail := check.fallible(x)
	check.singleValue(x)
	check.settle(x)
	if x.isValid() && !isValid(x.typ()) {
		x.invalidate() // an error was reported, or will be
	}
	if x.isValid() && !canFail && !check.canBeMissing(x, e, inMap) {
		x.invalidate()
	}

	var y operand
	var T *target
	if x.isValid() {
		typ := x.typ()
		if p, _ := typ.Underlying().(*Pointer); p != nil {
			typ = p.base // there are no functions of type typ
		}
		T = newTarget(typ, "the right of ??")
	}
	check.expr(T, &y, e.Y)
	check.hasCallOrRecv = true // it is never a constant
	if !x.isValid() {
		check.skipOpenExpr(&y)
		return
	}
	if y.isValid() {
		typ := check.coalesceType(x, &y)
		if info := check.openExprOf(y.expr); typ == nil && check.hasNoType(&y) && info.hasBranches() {
			x.invalidate()
			return // the error is that of its branches
		}
		if typ == nil {
			err := check.newError(MismatchedTypes)
			err.addf(e, "the sides of ?? have different types: %s and %s", x.typ(), check.kindOfBranch(&y))
			err.report()
			check.skipOpenExpr(&y)
			x.invalidate()
			return
		}
		check.assignment(&y, typ, "the right of ??")
		x.typ_ = typ
	} else if p, _ := x.typ().Underlying().(*Pointer); p != nil {
		x.invalidate() // the right says if it is the pointer, and there is an error in it
		return
	}
	x.mode_ = value
}

// fallible leaves in x, the left of a "??", the value of a call that says whether it has
// one, and reports whether x was such a call: see Fallible.
func (check *Checker) fallible(x *operand) bool {
	if !x.isValid() {
		return false
	}
	t, ok := x.typ().(*Tuple)
	if !ok {
		return false
	}
	value, _ := Fallible(t)
	if value == nil {
		check.errorf(x, TooManyValues, "the left of ?? can be one value, or one and an error or a bool, but not %s", x)
		x.invalidate()
		return false
	}
	x.typ_ = value
	return true
}

// Fallible returns the types of the two results of a call that says with the last one, an
// error or a bool, whether the first one is there, if t is the type of both. Otherwise it
// returns nil.
func Fallible(t Type) (value, last Type) {
	if t, ok := t.(*Tuple); ok && t.Len() == 2 {
		if last := t.vars[1].typ; isError(last) || isBoolean(last) {
			return t.vars[0].typ, last
		}
	}
	return nil, nil
}

// canBeMissing reports whether x, the left of e, can be missing, so that there
// is a reason for the right. If not, it reports the error.
func (check *Checker) canBeMissing(x *operand, e *ast.CoalesceExpr, inMap bool) bool {
	left := ast.Unparen(e.X)
	if _, ok := left.(*ast.TypeAssertExpr); ok && !check.chains[left] {
		check.errorf(x, InvalidCall, "the left of ?? cannot be a type assertion, which panics if the value has another type: %s", x)
		return false
	}
	_, propagated := left.(*ast.TryExpr)
	switch {
	case x.isNil():
		check.error(x, UntypedNilUse, "the left of ?? is nil")
		check.nilOpenExpr(x)
	case inMap, check.chains[left], hasNil(x.typ()):
		return true
	case propagated:
		check.errorf(x, InvalidCall, "the left of ?? is never missing: %s (the ? returns the error: without it, there is the right of ?? for an error)", x)
	case allBasic(x.typ(), IsConstType):
		check.errorf(x, InvalidCall, "the left of ?? is never missing: %s (for a zero value, there is cmp.Or)", x)
	default:
		check.errorf(x, InvalidCall, "the left of ?? is never missing: %s", x)
	}
	return false
}

// coalesceType returns the type of x ?? y, or nil if there is none.
func (check *Checker) coalesceType(x, y *operand) Type {
	values := []*operand{y}
	if info := check.openExprOf(y.expr); info != nil && info.hasBranches() {
		values = info.leaves(check, nil)
	}
	if check.canAssignAll(values, x.typ()) {
		return x.typ()
	}
	if p, _ := x.typ().Underlying().(*Pointer); p != nil && check.canAssignAll(values, p.base) {
		return p.base
	}
	if isValid(y.typ()) && isTyped(y.typ()) && check.canAssign(x, y.typ()) {
		return y.typ()
	}
	return nil
}

// Dereferences reports whether x ?? y, of type typ where x has type left, is what
// x points to.
func Dereferences(left, typ Type) bool {
	p, _ := left.Underlying().(*Pointer)
	return p != nil && !Identical(left, typ) && Identical(p.base, typ)
}

// isPropagated reports whether the "?" after a call is for its error: x is the
// value of the call.
func isPropagated(x *operand, kind exprKind) bool {
	if !x.isValid() || kind == conversion || x.mode() == novalue {
		return false
	}
	typ := x.typ()
	if t, ok := typ.(*Tuple); ok {
		if t.Len() == 0 {
			return false
		}
		typ = t.vars[t.Len()-1].typ
	}
	return isError(typ)
}

// HasNil reports whether a value of type t can be nil.
func HasNil(t Type) bool { return hasNil(t) }

// IsMap reports whether an index of a value of type t is a key of a map.
func IsMap(t Type) bool {
	u, _ := commonUnder(t, nil)
	_, ok := u.(*Map)
	return ok
}
